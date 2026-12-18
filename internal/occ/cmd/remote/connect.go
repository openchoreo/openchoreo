// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package remote

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"
	k8syaml "sigs.k8s.io/yaml"

	"github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/releaseline"
	"github.com/openchoreo/openchoreo/internal/remoteconnect"
)

// loopbackHost is where the tunnels listen and what the bindings name unless --bind or
// --advertise-host says otherwise.
const loopbackHost = "127.0.0.1"

// tunnel is one yamux session to a project+env remote-agent; each accepted local
// connection opens a stream on it for a resolved target key.
type tunnel interface {
	// OpenStreamWith authorizes the stream with the given capability rather than the
	// tunnel's current one, so a renewal cannot repoint a stream already being opened.
	OpenStreamWith(key, capability string) (net.Conn, error)
	// Fetch resolves one value-fetch key to the bytes the remote-agent read from its own
	// namespace. Separate from OpenStream because a fetch stream is a single
	// request/response, not a byte pipe.
	Fetch(key string) ([]byte, error)
	// IsClosed reports whether the session has ended, so the tunnel must be redialed.
	IsClosed() bool
	Close() error
}

// Remote implements the `remote` command logic.
type Remote struct {
	resolver Resolver
	// dialTunnel opens one yamux tunnel to a single remote-agent; called once per distinct
	// agent a workload's targets fan out to, and again when a renewal moves a target to a
	// different agent. Overridable in tests.
	dialTunnel func(ctx context.Context, agent remoteconnect.AgentEndpoint, capability func() string) (tunnel, error)
	// runShell spawns the subshell with the given environment; overridable in tests.
	runShell func(ctx context.Context, env []string) error
	// runCommand runs ConnectParams.Command with the given environment in place of the
	// subshell; overridable in tests.
	runCommand func(ctx context.Context, argv, env []string) error
	// confirmSecrets asks whether --print-env may print the named fetched values in
	// full; overridable in tests.
	confirmSecrets func(out io.Writer, names []string) bool
	// statusInterval is how often --status-file is brought up to date; statusInterval
	// when zero. Overridable in tests.
	statusInterval time.Duration
}

// New builds a Remote with production defaults.
func New(resolver Resolver) *Remote {
	return &Remote{
		resolver: resolver,
		dialTunnel: func(ctx context.Context, agent remoteconnect.AgentEndpoint, capability func() string) (tunnel, error) {
			return dialRemoteAgentTunnel(ctx, agent, capability)
		},
		runShell:       runInteractiveShell,
		runCommand:     runSessionCommand,
		confirmSecrets: confirmShowSecrets,
	}
}

// workloadIdentity identifies a workload's owning component and release line within a
// namespace, the key cross-workload dependency matching is done against.
type workloadIdentity struct {
	namespace   string
	project     string
	component   string
	releaseLine string // empty for the component's main line
}

// ref names the identity's component, as component@line for a release line.
func (id workloadIdentity) ref() string {
	return componentRef(id.component, id.releaseLine)
}

// componentRef names a component's release line as component@line, and its main line as the
// component alone. It is the key of --local overrides.
func componentRef(component, releaseLine string) string {
	if releaseLine == "" {
		return component
	}
	return component + "@" + releaseLine
}

// localLink is an endpoint dependency that resolved to another workload passed on the
// same `occ remote` invocation, wired directly to a local host:port instead of being
// tunneled through the control plane.
type localLink struct {
	key         string // remoteconnect.EndpointTargetKey, as the server builds it
	provider    string // provider componentRef; looked up in ConnectParams.LocalOverrides
	envBindings remoteconnect.EndpointEnvBindings
	scheme      string
	basePath    string
	defaultPort int
}

// target is where the link points: the --local override, or the provider's declared
// port on this machine, named by host.
func (l localLink) target(overrides map[string]LocalTarget, host string) (string, int) {
	if t, ok := overrides[l.provider]; ok {
		return t.Host, t.Port
	}
	return host, l.defaultPort
}

func (l localLink) resolvedTarget() remoteconnect.ResolvedTarget {
	return remoteconnect.ResolvedTarget{
		Key:   l.key,
		Proto: "tcp",
		Endpoint: &remoteconnect.EndpointRender{
			Scheme:   l.scheme,
			BasePath: l.basePath,
			Bindings: l.envBindings,
		},
	}
}

// Connect resolves each workload's dependencies, opens a local listener per tunnellable
// remote target, wires any dependency on another of the given workloads straight to a
// local host:port, renders the merged env bindings, and spawns a subshell (or runs the
// command after --, or prints or writes the bindings). Tunnels live until the subshell or
// command exits or ctx is cancelled.
func (d *Remote) Connect(ctx context.Context, p ConnectParams, out io.Writer) error {
	if len(p.WorkloadPaths) == 0 {
		return fmt.Errorf("at least one workload is required")
	}
	// --dry-run resolves nothing, so it needs no environment.
	if p.Environment == "" && !p.DryRun {
		return fmt.Errorf("--env is required")
	}

	disc, err := discoverWorkloads(p.WorkloadPaths)
	if err != nil {
		return err
	}
	if err := reportDiscovery(out, disc); err != nil {
		return err
	}
	found := disc.workloads

	if err := assignIdentities(found, p.Namespace); err != nil {
		return err
	}
	// A collision is what --dry-run is most often reached for, so print the expansion
	// before reporting it.
	byIdentity, dupErr := indexByIdentity(found)
	if p.DryRun {
		printDiscovered(out, disc.sources, found)
		// byIdentity is nil on a collision, which would understate the links.
		if dupErr == nil {
			printPlannedLinks(out, found, byIdentity, p.LocalOverrides, p.advertiseHost())
			printBindingCollisions(out, found)
			printUnmatchedOverrides(out, found, p.LocalOverrides)
		}
		return dupErr
	}
	if dupErr != nil {
		return dupErr
	}
	printUnmatchedOverrides(out, found, p.LocalOverrides)
	// Announce a set a directory chose; the whole set is treated as running locally.
	if disc.fromDir {
		fmt.Fprintf(out, "%s from %s, all treated as running locally\n",
			countWorkloads(len(found)), strings.Join(disc.sources, ", "))
	}
	if err := preflight(p, out); err != nil {
		return err
	}

	s := &session{
		overrides: map[string]string{},
		sensitive: map[string]bool{},
		files:     newFileStore(),
	}
	// This cleanup runs on every return path — including the ctx-cancelled one that
	// Ctrl-C takes — so credentials written to disk do not outlive the tunnels that
	// fetched them.
	defer s.close()
	if p.StatusFile != "" {
		s.status = &statusFile{path: p.StatusFile, out: out}
		if err := s.status.update(startingStatus(p), time.Now()); err != nil {
			return err
		}
	}

	failures := 0
	var firstErr error
	var firstID workloadIdentity
	for _, f := range found {
		before := len(s.units)
		werr := d.connectWorkload(ctx, p, f, byIdentity, s, out)
		entry := workloadEntry{id: f.id, path: f.path, err: werr}
		if len(s.units) > before {
			entry.unit = s.units[before]
		}
		s.workloads = append(s.workloads, entry)
		if werr == nil {
			continue
		}
		// With a single workload the returned error is the whole report.
		if len(found) > 1 {
			fmt.Fprintf(out, "  ! could not connect %s/%s (%s): %v\n",
				f.id.project, f.id.ref(), f.path, werr)
		}
		failures++
		if firstErr == nil {
			firstErr, firstID = werr, f.id
		}
	}
	if failures == len(found) {
		if len(found) == 1 {
			return firstErr
		}
		return fmt.Errorf("none of the %d workloads could be connected; no session was started (first failure: %s/%s: %w)",
			len(found), firstID.project, firstID.ref(), firstErr)
	}
	if failures > 0 {
		fmt.Fprintf(out, "! %d of %d workloads could not be connected; their dependencies are missing from this session\n",
			failures, len(found))
	}
	if len(s.listeners) == 0 && len(s.overrides) == 0 && declaresDependencies(found) {
		return errors.New("none of the declared dependencies could be connected; no session was started")
	}

	// Started once the workloads are up, so a renewal cannot overlap the resolve that
	// established one.
	renewCtx, stopRenewals := context.WithCancel(ctx)
	defer stopRenewals()
	for _, u := range s.units {
		if !u.needsRenewal() {
			continue
		}
		go u.renew(renewCtx, d.resolver)
	}

	return d.serve(ctx, p, s, out)
}

// preflight runs the checks that can fail before connecting, so a file occ may not
// overwrite or an address it cannot listen on costs no session.
func preflight(p ConnectParams, out io.Writer) error {
	if p.EnvFile != "" {
		if err := checkOwnedFile(envFileFlag, p.EnvFile); err != nil {
			return err
		}
	}
	if p.StatusFile != "" {
		if err := checkOwnedFile(statusFileFlag, p.StatusFile); err != nil {
			return err
		}
		if p.EnvFile != "" && samePath(p.EnvFile, p.StatusFile) {
			return fmt.Errorf("%s and %s must name different files", envFileFlag, statusFileFlag)
		}
	}
	if p.Bind != "" {
		if err := checkBind(p.Bind); err != nil {
			return err
		}
		warnExposedBind(out, p.Bind)
	}
	return nil
}

// serve hands the open session to its consumer: the command after --, the interactive
// subshell, or, for printed or written bindings alone, nothing until ctx ends.
func (d *Remote) serve(ctx context.Context, p ConnectParams, s *session, out io.Writer) error {
	if host := p.advertiseHost(); host != p.listenHost() {
		fmt.Fprintf(out, "Bindings point at %s; the tunnels listen on %s.\n", host, p.listenHost())
	}
	if p.EnvFile != "" {
		if err := s.writeEnvFile(p); err != nil {
			return err
		}
		fmt.Fprintf(out, "Wrote the bindings to %s; it is removed when the session ends.\n", p.EnvFile)
	}
	// After the env file, so a reader that sees the session ready finds the bindings.
	if s.status != nil {
		every := d.statusInterval
		if every <= 0 {
			every = statusInterval
		}
		stop := s.status.watch(every, func(now time.Time) statusDoc { return s.statusDoc(p, now) })
		// Stopped before the renewals, so ending them does not show up as a failure.
		defer stop()
		fmt.Fprintf(out, "Keeping the session's status in %s; it is removed when the session ends.\n", p.StatusFile)
	}
	if p.PrintEnv {
		if err := d.printBindings(p, s, out); err != nil {
			return err
		}
	}
	if p.PrintEnv || len(p.Command) == 0 && p.EnvFile != "" {
		fmt.Fprintln(out, "\nTunnels open. The session renews automatically; press Ctrl-C to disconnect.")
		<-ctx.Done()
		return nil
	}

	env := mergeEnv(os.Environ(), s.overrides)
	if len(p.Command) > 0 {
		fmt.Fprintf(out, "\nTunnels open. The session renews automatically and ends when %s exits.\n", p.Command[0])
		return d.runCommand(ctx, p.Command, env)
	}
	fmt.Fprintln(out, "\nTunnels open. The session renews automatically; exit the shell to disconnect.")
	return d.runShell(ctx, env)
}

// writeEnvFile writes the bindings to --env-file in full, as the subshell would get them,
// and registers the file for removal.
func (s *session) writeEnvFile(p ConnectParams) error {
	format := p.Format
	if format == "" {
		format = formatDotenv
	}
	data, err := s.renderBindings(p, format, nil, true)
	if err != nil {
		return err
	}
	written, err := writeOwnedFile(envFileFlag, p.EnvFile, data)
	if err != nil {
		return err
	}
	s.envFile, s.envFileID = p.EnvFile, written
	return nil
}

// printBindings prints the bindings for --print-env to p.EnvOut, falling back to out.
func (d *Remote) printBindings(p ConnectParams, s *session, out io.Writer) error {
	w := p.EnvOut
	if w == nil {
		w = out
	}
	show := p.ShowSecrets
	if p.Format == "" {
		// Explicit --show-secrets needs no prompt; without it, ask rather than leaving
		// the developer to guess why a resolved binding has no value.
		if names := sortedKeys(s.sensitive); !show && len(names) > 0 {
			show = d.confirmSecrets(out, names)
		}
		printEnvBindings(w, s.overrides, s.sensitive, show)
		return nil
	}
	// A machine-readable format is read by a program, so there is no one to ask.
	var hidden map[string]bool
	if !show {
		hidden = s.sensitive
	}
	data, err := s.renderBindings(p, p.Format, hidden, false)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// declaresDependencies reports whether any of the workloads declares a dependency.
func declaresDependencies(found []discovered) bool {
	for _, f := range found {
		deps := f.wl.Spec.Dependencies
		if deps != nil && (len(deps.Endpoints) > 0 || len(deps.Resources) > 0) {
			return true
		}
	}
	return false
}

// session is the mutable state one invocation accumulates across its workloads.
type session struct {
	overrides map[string]string
	// sensitive names the env vars whose values were fetched from the data plane, so
	// --print-env can redact them rather than writing credentials to the terminal.
	sensitive map[string]bool
	listeners []net.Listener
	tunnels   []tunnel
	files     *fileStore
	// units is one entry per fully connected workload, each holding the capability its
	// streams are authorized by.
	units []*remoteUnit
	// targets is one entry per local listener of a fully connected workload.
	targets []openTarget
	// workloads is every workload the session tried to connect, in discovery order.
	workloads []workloadEntry
	// envFile is the --env-file this session wrote, removed when it ends unless the file
	// is no longer envFileID.
	envFile   string
	envFileID os.FileInfo
	// status is the --status-file, nil without one.
	status *statusFile
}

// openTarget is a remote target served by a local listener, with the bindings it
// rendered, so the machine-readable output can name the env vars that point at it.
type openTarget struct {
	key      string
	port     int
	rendered map[string]string
	// unit serves the target's connections.
	unit *remoteUnit
}

// close ends the session: the files it wrote are removed and its listeners and tunnels
// closed.
func (s *session) close() {
	if s.status != nil {
		s.status.remove()
	}
	if s.envFile != "" {
		removeOwnedFile(s.envFile, s.envFileID)
	}
	for _, ln := range s.listeners {
		_ = ln.Close()
	}
	// Units first, so a tunnel closed here is not taken for a lost one and redialed.
	for _, u := range s.units {
		u.close()
	}
	for _, tn := range s.tunnels {
		_ = tn.Close()
	}
	s.files.cleanup()
}

// workloadEntry is how connecting one workload went.
type workloadEntry struct {
	id   workloadIdentity
	path string
	// unit is nil for a workload with no remote dependencies, or one that failed.
	unit *remoteUnit
	err  error
}

// connectWorkload wires one workload's dependencies into s. A failure here is confined
// to this workload: the caller reports it and moves on to the next.
func (d *Remote) connectWorkload(ctx context.Context, p ConnectParams, f discovered,
	byIdentity map[workloadIdentity]*v1alpha1.Workload, s *session, out io.Writer) error {
	remoteEndpoints, links := splitDependencies(f.wl, f.id.namespace, byIdentity)
	fmt.Fprintf(out, "Connecting to %s/%s (%s)...\n", f.id.project, f.id.ref(), p.Environment)

	err := d.connectRemote(ctx, p, f, remoteEndpoints, s, out)
	// Local links need no control plane, so they hold even when the remote half failed.
	for _, link := range links {
		host, port := link.target(p.LocalOverrides, p.advertiseHost())
		mergeOverrides(s.overrides, out, remoteconnect.RenderEnv(link.resolvedTarget(), host, port))
		fmt.Fprintf(out, "  %-28s -> %s  (local)\n", link.key, net.JoinHostPort(host, strconv.Itoa(port)))
	}
	return err
}

// connectRemote resolves the workload's remaining dependencies and opens a local
// listener for each tunnellable target.
func (d *Remote) connectRemote(ctx context.Context, p ConnectParams, f discovered,
	remoteEndpoints []v1alpha1.WorkloadConnection, s *session, out io.Writer) error {
	wl := f.wl
	hasResources := wl.Spec.Dependencies != nil && len(wl.Spec.Dependencies.Resources) > 0
	if len(remoteEndpoints) == 0 && !hasResources {
		return nil
	}
	req := buildResolveRequest(wl, f.id.namespace, p.Environment, remoteEndpoints)
	req.Purpose = remoteconnect.PurposeConnect
	// A session that will not read values asks for no grants, which keeps it on the full
	// dial TTL (see ResolveRequest.SkipSecrets).
	req.SkipSecrets = p.NoSecrets
	resp, err := d.resolver.Resolve(ctx, req)
	if err != nil {
		return err
	}

	// Staged until the whole workload is up, so one counted as failed contributes
	// nothing and can never overwrite a healthy workload's binding.
	staged := map[string]string{}
	stagedSensitive := map[string]bool{}

	// Per resource, the in-cluster address each of its addresses resolved to and
	// the local listener that now stands in for it.
	localAddrs := map[string][]addrSwap{}
	var opened []openTarget
	host := p.advertiseHost()
	// Hoisted out of the target loop: fetching values needs the same tunnels the
	// listeners use, and a resource with no address at all still needs one.
	// Built before the tunnels, because each tunnel is handed unit.cap.
	unit := newRemoteUnit(req, resp, out, d.dialTunnel)
	// A workload that fails part way is closed here, so its listeners stop serving and
	// its unit cannot redial a tunnel the session would never close.
	var listeners []net.Listener
	up := false
	defer func() {
		if up {
			return
		}
		for _, ln := range listeners {
			_ = ln.Close()
		}
		unit.close()
	}()
	agentTunnels := make(map[string]tunnel, len(resp.Agents))
	for id, agent := range resp.Agents {
		tn, terr := d.dialTunnel(ctx, agent, unit.cap)
		if terr != nil {
			return terr
		}
		s.tunnels = append(s.tunnels, tn)
		agentTunnels[id] = tn
		unit.installTunnel(id, tn)
	}
	if len(resp.Targets) > 0 {
		// Route each target's streams to its own agent; same-namespace dependencies
		// share a tunnel. The unit resolves key -> tunnel per connection, so the
		// listener does not care which agent currently serves it.
		reporter := newStreamErrorReporter(out, unit)
		for _, t := range resp.Targets {
			if _, ok := agentTunnels[t.AgentID]; !ok {
				return fmt.Errorf("resolve returned no remote-agent %q for target %s", t.AgentID, t.Key)
			}

			ln, lerr := net.Listen(listenNetwork(p.listenHost()), net.JoinHostPort(p.listenHost(), "0"))
			if lerr != nil {
				return fmt.Errorf("open local listener for %s: %w", t.Key, lerr)
			}
			listeners = append(listeners, ln)
			port := ln.Addr().(*net.TCPAddr).Port

			key := t.Key
			open := func() (net.Conn, error) { return unit.openStream(key) }
			go forward(ln, key, open, reporter.report)

			rendered := remoteconnect.RenderEnv(t, host, port)
			mergeOverrides(staged, out, rendered)
			opened = append(opened, openTarget{key: t.Key, port: port, rendered: rendered, unit: unit})
			if t.Resource != nil && t.Resource.RemoteAddr != "" {
				localAddrs[t.Resource.Ref] = append(localAddrs[t.Resource.Ref],
					newAddrSwap(t.Resource.RemoteAddr, host, strconv.Itoa(port)))
			}
			fmt.Fprintf(out, "  %-28s -> %s  (%s)\n", t.Key, net.JoinHostPort(p.listenHost(), strconv.Itoa(port)), targetKind(t))
		}
	}
	applyResourceBindings(staged, out, resp, localAddrs)
	// After the tunnels: a fetched value travels over one, so this cannot run
	// before they are up.
	materialized := fetchBindings(staged, stagedSensitive, out, resp, agentTunnels, s.files, localAddrs, p.NoSecrets)
	// After both merges: an env var naming a mount path may have come from
	// StaticEnv or from a fetch, so the repoint must see the finished map.
	repointFilePaths(staged, out, s.files, materialized)
	for _, u := range resp.Unconnectable {
		fmt.Fprintf(out, "  ! %s: %s\n", u.Ref, u.Reason)
	}

	mergeOverrides(s.overrides, out, staged)
	for name := range stagedSensitive {
		s.sensitive[name] = true
	}
	// Registered only once the whole workload is up, so a failed one is never renewed.
	s.units = append(s.units, unit)
	s.listeners = append(s.listeners, listeners...)
	s.targets = append(s.targets, opened...)
	up = true
	return nil
}

// assignIdentities fills in each discovered workload's identity.
func assignIdentities(found []discovered, fallbackNamespace string) error {
	for i := range found {
		wl := found[i].wl
		namespace, err := workloadNamespace(wl, fallbackNamespace)
		if err != nil {
			return fmt.Errorf("%s: %w", found[i].path, err)
		}
		found[i].id = workloadIdentity{
			namespace:   namespace,
			project:     wl.Spec.Owner.ProjectName,
			component:   wl.Spec.Owner.ComponentName,
			releaseLine: releaseline.Normalize(wl.Spec.Owner.ReleaseLine),
		}
	}
	return nil
}

// indexByIdentity indexes the discovered workloads for cross-workload dependency
// matching, rejecting two workloads that claim the same component.
func indexByIdentity(found []discovered) (map[workloadIdentity]*v1alpha1.Workload, error) {
	byIdentity := make(map[workloadIdentity]*v1alpha1.Workload, len(found))
	paths := make(map[workloadIdentity]string, len(found))
	for _, f := range found {
		if existing, dup := paths[f.id]; dup {
			where := fmt.Sprintf("%s and %s", existing, f.path)
			if existing == f.path {
				where = fmt.Sprintf("%s declares it twice", f.path)
			}
			return nil, fmt.Errorf("duplicate workload for %s/%s/%s: %s",
				f.id.namespace, f.id.project, f.id.ref(), where)
		}
		paths[f.id] = f.path
		byIdentity[f.id] = f.wl
	}
	return byIdentity, nil
}

// workloadNamespace resolves a workload's effective namespace: its own
// metadata.namespace if set, else fallback (--namespace).
func workloadNamespace(wl *v1alpha1.Workload, fallback string) (string, error) {
	if wl.Namespace != "" {
		return wl.Namespace, nil
	}
	if fallback != "" {
		return fallback, nil
	}
	return "", fmt.Errorf("namespace is required: set metadata.namespace in the workload file or pass --namespace")
}

// splitDependencies partitions wl's declared endpoint dependencies into those that
// resolve to another workload passed on this invocation (localLinks) and those that
// still need remote resolution against the control plane.
func splitDependencies(wl *v1alpha1.Workload, namespace string, byIdentity map[workloadIdentity]*v1alpha1.Workload) (remote []v1alpha1.WorkloadConnection, links []localLink) {
	deps := wl.Spec.Dependencies
	if deps == nil {
		return nil, nil
	}
	consumerProject := wl.Spec.Owner.ProjectName
	for _, e := range deps.Endpoints {
		providerProject := e.Project
		if providerProject == "" {
			providerProject = consumerProject
		}
		line := releaseline.Normalize(e.ReleaseLine)
		id := workloadIdentity{namespace: namespace, project: providerProject, component: e.Component, releaseLine: line}
		if provider, ok := byIdentity[id]; ok {
			if ep, epOK := provider.Spec.Endpoints[e.Name]; epOK {
				links = append(links, localLink{
					key:      remoteconnect.EndpointTargetKey(providerProject, e.Component, line, e.Name),
					provider: id.ref(),
					envBindings: remoteconnect.EndpointEnvBindings{
						Address:  e.EnvBindings.Address,
						Host:     e.EnvBindings.Host,
						Port:     e.EnvBindings.Port,
						BasePath: e.EnvBindings.BasePath,
					},
					scheme:      schemeForEndpointType(ep.EffectiveProtocol()),
					basePath:    ep.BasePath,
					defaultPort: int(ep.Port),
				})
				continue
			}
			// Matched component but not the named endpoint - fall through to remote
			// resolution, which surfaces a clear "endpoint not found" Unconnectable.
		}
		remote = append(remote, e)
	}
	return remote, links
}

// schemeForEndpointType mirrors the control plane's endpoint-type -> URL scheme
// mapping (internal/controller/releasebinding's schemeForEndpointType) so a local link
// renders an `address` binding identically to what a remote resolve would have produced.
func schemeForEndpointType(t v1alpha1.EndpointProtocol) string {
	switch t {
	case v1alpha1.EndpointProtocolHTTP, v1alpha1.EndpointProtocolGraphQL:
		return "http"
	case v1alpha1.EndpointProtocolWebsocket:
		return "ws"
	case v1alpha1.EndpointProtocolGRPC:
		return "grpc"
	case v1alpha1.EndpointProtocolTCP:
		return "tcp"
	case v1alpha1.EndpointProtocolUDP:
		return "udp"
	default:
		return "http"
	}
}

// mergeOverrides copies src into dst, warning when a key is already set to a different
// value by an earlier workload in this invocation.
func mergeOverrides(dst map[string]string, out io.Writer, src map[string]string) {
	for k, v := range src {
		if existing, ok := dst[k]; ok && existing != v {
			fmt.Fprintf(out, "  ! warning: %s set by multiple workloads (%q vs %q); using %q\n", k, existing, v, v)
		}
		dst[k] = v
	}
}

// forward accepts local connections and pipes each over a fresh yamux stream to the
// remote-agent (opened via open).
func forward(ln net.Listener, key string, open func() (net.Conn, error), report func(string, error)) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return // listener closed
		}
		go func(local net.Conn) {
			stream, serr := open()
			if serr != nil {
				// Without this the app saw only a connection reset, which made an expired
				// session look like the dependency had gone away.
				report(key, serr)
				_ = local.Close()
				return
			}
			remoteconnect.Pipe(local, stream)
		}(conn)
	}
}

// renewable is the part of a remoteUnit a reporter consults.
type renewable interface {
	expiresAt() time.Time
	renewing() bool
	nudge()
}

// streamErrorReporter prints the first failure for each dependency. A dependency that
// fails once usually fails for every subsequent connection, so repeating it would bury
// the session in noise.
type streamErrorReporter struct {
	out io.Writer
	// unit is read per failure rather than captured, because renewal moves the expiry.
	unit    renewable
	mu      sync.Mutex
	printed map[string]bool
}

func newStreamErrorReporter(out io.Writer, unit renewable) *streamErrorReporter {
	return &streamErrorReporter{out: out, unit: unit, printed: map[string]bool{}}
}

func (r *streamErrorReporter) report(key string, err error) {
	// Every failure nudges, not only the first one printed; the renewal loop decides
	// whether the capability is what is failing.
	r.unit.nudge()
	// The unit reports a lost tunnel once for every dependency it serves.
	var down *tunnelDownError
	if errors.As(err, &down) {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.printed[key] {
		return
	}
	r.printed[key] = true
	// The renewal that dropped the key already reported the reason.
	if errors.Is(err, errRevoked) {
		fmt.Fprintf(r.out, "  ! %s: %v\n", key, err)
		return
	}
	if exp := r.unit.expiresAt(); !exp.IsZero() && time.Now().After(exp) {
		// A lapsed capability with a renewal still pending needs no action.
		if r.unit.renewing() {
			fmt.Fprintf(r.out, "  ! %s: the session expired at %s and is being renewed now — "+
				"retry in a moment\n", key, exp.Local().Format(time.Kitchen))
			return
		}
		fmt.Fprintf(r.out, "  ! %s: the session expired at %s and is no longer being renewed — "+
			"exit and re-run `occ remote` to reconnect\n", key, exp.Local().Format(time.Kitchen))
		return
	}
	fmt.Fprintf(r.out, "  ! %s: %v\n", key, err)
}

func targetKind(t remoteconnect.ResolvedTarget) string {
	if t.Resource != nil {
		return "resource/" + t.Resource.Address
	}
	return "endpoint"
}

// applyResourceBindings merges the env each resource dependency contributes directly:
// values the control plane resolved itself, re-pointed at the local listeners where they
// embed a tunneled address, plus a report of the bindings that could not be resolved at
// all. Values behind a Secret/ConfigMap reference are not here — they are fetched over
// the tunnel by fetchBindings. Resources with no address at all are included, which is
// what lets a dependency with nothing to dial still supply its configuration.
func applyResourceBindings(
	overrides map[string]string,
	out io.Writer,
	resp *remoteconnect.ResolveResponse,
	localAddrs map[string][]addrSwap,
) {
	tunneledRefs := make(map[string]bool, len(resp.Targets))
	for _, t := range resp.Targets {
		if t.Resource != nil {
			tunneledRefs[t.Resource.Ref] = true
		}
	}
	for _, rb := range resp.Resources {
		mergeOverrides(overrides, out, rewriteAddrs(rb.StaticEnv, localAddrs[rb.Ref],
			remoteconnect.ResourceRefKey(rb.Ref), out))
		if !tunneledRefs[rb.Ref] {
			// Either the type declares nothing dialable, or the binding is still pinned
			// to a ResourceRelease cut before it did. Either way the addresses below are
			// the in-cluster ones as published, which this machine may not resolve.
			fmt.Fprintf(out, "  %-28s (no address tunneled; %d binding(s) resolved as published in-cluster)\n",
				remoteconnect.ResourceRefKey(rb.Ref), len(rb.StaticEnv))
		}
		for _, om := range rb.OmittedSecretEnv {
			what := "value"
			if om.File {
				what = "file"
			}
			fmt.Fprintf(out, "  ! %s: %s %s not resolved (%s)\n",
				remoteconnect.ResourceRefKey(rb.Ref), om.Target, what, om.Reason)
		}
	}
}

// addrSwap pairs the in-cluster address a declared address resolved to with the local
// listener that replaces it, split into parts so a composed value carrying the host
// and port at separate positions can be re-pointed too.
type addrSwap struct {
	remote     string // in-cluster "host:port"
	local      string // "<advertised host>:<local port>"
	host       string // the advertised host
	remoteHost string
	remotePort string
	localPort  string
}

// newAddrSwap splits an in-cluster address so both the fused pair and its
// parts can be substituted. A remote address that will not split yields a swap that
// only ever matches as a whole.
func newAddrSwap(remote, host, localPort string) addrSwap {
	sw := addrSwap{
		remote:    remote,
		local:     net.JoinHostPort(host, localPort),
		host:      host,
		localPort: localPort,
	}
	if host, port, err := net.SplitHostPort(remote); err == nil {
		sw.remoteHost, sw.remotePort = host, port
	}
	return sw
}

// splittable reports whether this swap can be applied to a host and a port held at
// separate positions in one value.
func (s addrSwap) splittable() bool {
	return s.remoteHost != "" && s.remotePort != ""
}

// rewriteAddrs re-points a resource's composed bindings at its tunnels, so a connection
// URL or driver connection string resolved for the cluster works from the developer's
// machine. Two shapes are handled, in order:
//
// Fused -- "redis://SVC:6379" -- has the host and port adjacent, so the pair is
// substituted as one string. Being that specific is what keeps the rewrite safe: it
// cannot match a host named with some other port, nor a bare hostname.
//
// Split -- "host=SVC,port=6379,password=x" -- holds the two apart, so they are
// substituted individually. That is only attempted for an address whose fused pair is
// absent from the value, and only when the value carries both the host AND that
// address's port as a delimited token. A value naming the host alone (a TLS server
// name) or with a different port (an admin URL) satisfies neither condition and is left
// as resolved, and reported. Each split rewrite is reported too, since substituting a
// bare host is the weaker inference of the two.
func rewriteAddrs(env map[string]string, swaps []addrSwap, ref string, out io.Writer) map[string]string {
	if len(env) == 0 || len(swaps) == 0 {
		return env
	}
	// Local listener ports, so a split rewrite never consumes a port an earlier rewrite
	// just produced. Ephemeral ports are assigned by the OS and could coincide with
	// another address's in-cluster port; substituting into that would silently undo the
	// earlier one's rewrite.
	localPorts := make(map[string]bool, len(swaps))
	for _, sw := range swaps {
		localPorts[sw.localPort] = true
	}

	rewritten := make(map[string]string, len(env))
	for k, v := range env {
		got := v
		for _, sw := range swaps {
			got = strings.ReplaceAll(got, sw.remote, sw.local)
		}
		// Decided against the original value, not the partially rewritten one: several
		// addresses of a resource share a host output, so the first rewrite would
		// otherwise hide the host from the addresses still to be applied.
		for _, sw := range swaps {
			if !sw.splittable() || strings.Contains(v, sw.remote) {
				continue
			}
			if !strings.Contains(v, sw.remoteHost) || !containsPortToken(v, sw.remotePort) {
				continue
			}
			if localPorts[sw.remotePort] {
				// This in-cluster port is some address's local port, so a
				// substitution here cannot be told apart from one already applied. Left
				// alone, and reported below as still pointing into the cluster.
				continue
			}
			got = replaceHost(got, sw.remoteHost, sw.host)
			got = replacePortToken(got, sw.remotePort, sw.localPort)
			fmt.Fprintf(out, "  ~ %s: %s had its host and port re-pointed separately\n", ref, k)
		}
		if got == v {
			// Unchanged, but mentions a tunneled host: the value embeds the host with
			// some other port, so it still points into the cluster.
			for _, sw := range swaps {
				if sw.remoteHost != "" && strings.Contains(v, sw.remoteHost) {
					fmt.Fprintf(out, "  ! %s: %s still points at %s and was not re-pointed at a tunnel\n", ref, k, sw.remoteHost)
					break
				}
			}
		}
		rewritten[k] = got
	}
	return rewritten
}

// replaceHost replaces every occurrence of old in s with host. An IPv6 host is
// bracketed inside a URI authority, including after userinfo or in a host list.
// Elsewhere, as in a keyword value, it goes in bare.
func replaceHost(s, old, host string) string {
	if !strings.Contains(host, ":") {
		return strings.ReplaceAll(s, old, host)
	}
	var b strings.Builder
	for i := 0; ; {
		j := strings.Index(s[i:], old)
		if j < 0 {
			b.WriteString(s[i:])
			return b.String()
		}
		j += i
		b.WriteString(s[i:j])
		if inAuthority(s, j) && s[j-1] != '[' {
			b.WriteString("[" + host + "]")
		} else {
			b.WriteString(host)
		}
		i = j + len(old)
	}
}

// inAuthority reports whether s[i] lies in the authority of the first URI in s: after
// its "://", with no path, query, fragment or space in between. A "//" later on, as in
// a query value, does not start another.
func inAuthority(s string, i int) bool {
	k := strings.Index(s, "://")
	return k >= 0 && i >= k+3 && !strings.ContainsAny(s[k+3:i], "/?# ")
}

// containsPortToken reports whether port appears in s as a standalone token.
func containsPortToken(s, port string) bool {
	return findPortToken(s, port, 0) >= 0
}

// replacePortToken replaces every standalone occurrence of port in s with local.
func replacePortToken(s, port, local string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		j := findPortToken(s, port, i)
		if j < 0 {
			b.WriteString(s[i:])
			break
		}
		b.WriteString(s[i:j])
		b.WriteString(local)
		i = j + len(port)
	}
	return b.String()
}

// findPortToken returns the index of the first standalone occurrence of port in s at or
// after from, or -1. Standalone means not flanked by a character that could belong to a
// hostname or a longer number, so the 6379 in "cache6379.ns" or "63790" is not a match.
func findPortToken(s, port string, from int) int {
	for i := from; ; {
		j := strings.Index(s[i:], port)
		if j < 0 {
			return -1
		}
		j += i
		if !isAddrChar(s, j-1) && !isAddrChar(s, j+len(port)) {
			return j
		}
		i = j + 1
	}
}

// isAddrChar reports whether s[i] is a character a hostname or number can be made of.
// An index outside s is a delimiter, not a character.
func isAddrChar(s string, i int) bool {
	if i < 0 || i >= len(s) {
		return false
	}
	c := s[i]
	return c == '.' || c == '-' || c == '_' ||
		('0' <= c && c <= '9') || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// loadedFile is what one YAML file yielded. problems describes documents that mean to
// be OpenChoreo Workloads but cannot be used; their siblings in the same file are still
// returned.
type loadedFile struct {
	workloads []*v1alpha1.Workload
	problems  []string
}

// loadWorkloadsFromFile returns every usable OpenChoreo Workload document in a YAML
// file. A document belonging to another API group, or none at all, is not ours and is
// passed over in silence. When the file yields no usable Workload the error either
// names the problems found or is errNoWorkloadDoc.
func loadWorkloadsFromFile(path string) (loadedFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return loadedFile{}, reasonOnly(err)
	}
	var lf loadedFile
	for _, doc := range splitYAMLDocs(data) {
		var probe struct {
			APIVersion string `json:"apiVersion"`
			Kind       string `json:"kind"`
		}
		if err := k8syaml.Unmarshal(doc, &probe); err != nil {
			// Unparseable, so its kind is unknown. Reported only when the text means to
			// be a Workload, which keeps templated YAML from filling the output.
			if bytes.Contains(doc, []byte("kind: Workload")) {
				lf.problems = append(lf.problems, fmt.Sprintf("a document does not parse: %v", err))
			}
			continue
		}
		if probe.Kind != "Workload" {
			continue
		}
		switch group, version, qualified := strings.Cut(probe.APIVersion, "/"); {
		case probe.APIVersion == "":
			lf.problems = append(lf.problems, fmt.Sprintf("Workload %q has no apiVersion", docName(doc)))
			continue
		case !qualified:
			lf.problems = append(lf.problems, fmt.Sprintf("Workload %q has unsupported apiVersion %s",
				docName(doc), probe.APIVersion))
			continue
		case group != v1alpha1.GroupVersion.Group:
			// Several other ecosystems define a Workload kind; theirs are not ours.
			continue
		case version != v1alpha1.GroupVersion.Version:
			lf.problems = append(lf.problems, fmt.Sprintf("Workload %q has unsupported apiVersion %s",
				docName(doc), probe.APIVersion))
			continue
		}
		var wl v1alpha1.Workload
		if err := k8syaml.Unmarshal(doc, &wl); err != nil {
			lf.problems = append(lf.problems, fmt.Sprintf("Workload %q does not parse: %v", docName(doc), err))
			continue
		}
		if wl.Spec.Owner.ProjectName == "" || wl.Spec.Owner.ComponentName == "" {
			lf.problems = append(lf.problems,
				fmt.Sprintf("Workload %q has no spec.owner.projectName or spec.owner.componentName", wl.Name))
			continue
		}
		lf.workloads = append(lf.workloads, &wl)
	}
	if len(lf.workloads) == 0 {
		if len(lf.problems) > 0 {
			return loadedFile{}, errors.New(strings.Join(lf.problems, "; "))
		}
		return loadedFile{}, errNoWorkloadDoc
	}
	return lf, nil
}

// docName reads a document's metadata.name for a problem report, since a document that
// does not parse into a Workload still usually names itself.
func docName(doc []byte) string {
	var probe struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
	}
	if err := k8syaml.Unmarshal(doc, &probe); err == nil && probe.Metadata.Name != "" {
		return probe.Metadata.Name
	}
	return "(unnamed)"
}

// splitYAMLDocs splits a multi-document YAML byte slice on `---` separators.
func splitYAMLDocs(data []byte) [][]byte {
	var docs [][]byte
	for part := range bytes.SplitSeq(data, []byte("\n---")) {
		if trimmed := bytes.TrimSpace(part); len(trimmed) > 0 {
			docs = append(docs, trimmed)
		}
	}
	return docs
}

// buildResolveRequest maps a Workload's declared dependencies into a ResolveRequest.
// endpoints is the subset of the workload's declared endpoint dependencies that still
// need remote resolution (cross-linked ones are excluded by the caller).
func buildResolveRequest(wl *v1alpha1.Workload, namespace, env string, endpoints []v1alpha1.WorkloadConnection) remoteconnect.ResolveRequest {
	req := remoteconnect.ResolveRequest{
		Namespace:   namespace,
		Project:     wl.Spec.Owner.ProjectName,
		Component:   wl.Spec.Owner.ComponentName,
		Environment: env,
	}
	for _, e := range endpoints {
		req.Endpoints = append(req.Endpoints, remoteconnect.EndpointDep{
			Project:     e.Project,
			Component:   e.Component,
			ReleaseLine: releaseline.Normalize(e.ReleaseLine),
			Name:        e.Name,
			Visibility:  e.Visibility,
			EnvBindings: remoteconnect.EndpointEnvBindings{
				Address:  e.EnvBindings.Address,
				Host:     e.EnvBindings.Host,
				Port:     e.EnvBindings.Port,
				BasePath: e.EnvBindings.BasePath,
			},
		})
	}
	if wl.Spec.Dependencies != nil {
		for _, r := range wl.Spec.Dependencies.Resources {
			req.Resources = append(req.Resources, remoteconnect.ResourceDep{
				Ref:          r.Ref,
				EnvBindings:  r.EnvBindings,
				FileBindings: r.FileBindings,
			})
		}
	}
	return req
}

// mergeEnv overlays overrides onto a base environment ("KEY=VALUE" slice).
func mergeEnv(base []string, overrides map[string]string) []string {
	merged := make(map[string]string, len(base)+len(overrides))
	for _, kv := range base {
		if k, v, ok := strings.Cut(kv, "="); ok {
			merged[k] = v
		}
	}
	maps.Copy(merged, overrides)
	out := make([]string, 0, len(merged))
	for k, v := range merged {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// printEnvBindings lists the resolved bindings for --print-env. Values fetched from the
// data plane are redacted unless showSecrets: they are the same credentials the cluster
// keeps in a Secret, and this output lands in a terminal, scrollback, and often a pasted
// bug report. A redacted binding still shows its name, so the developer can see it
// resolved.
func printEnvBindings(out io.Writer, env map[string]string, sensitive map[string]bool, showSecrets bool) {
	fmt.Fprintln(out, "\nEnvironment bindings:")
	for _, k := range sortedKeys(env) {
		if sensitive[k] && !showSecrets {
			fmt.Fprintf(out, "  export %s=<hidden; pass --show-secrets to print it>\n", k)
			continue
		}
		fmt.Fprintf(out, "  export %s=%s\n", k, env[k])
	}
}

// confirmShowSecrets asks whether to print the named fetched values in full. It answers
// no unless stdin is a terminal: --print-env is routinely piped, and a pipe must not
// block on a prompt nothing will answer.
func confirmShowSecrets(out io.Writer, names []string) bool {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return false
	}
	fmt.Fprintf(out, "\nRead from a Secret or ConfigMap: %s\n", strings.Join(names, ", "))
	fmt.Fprint(out, "Print these values in full? They stay in this terminal's scrollback. [y/N]: ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// sortedKeys returns m's keys in sorted order, so printed output is stable.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func runInteractiveShell(ctx context.Context, env []string) error {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	cmd := exec.CommandContext(ctx, shell)
	cmd.Env = env
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	// Put the shell in its own process group and make it the terminal's foreground group
	// (Unix) so it can read stdin without blocking on SIGTTIN. occ does not reap the
	// shell's background jobs — that lifecycle belongs to the shell, which warns on exit
	// if jobs are still running and SIGHUPs them.
	setSubshellProcessGroup(cmd)
	err := cmd.Run()
	// The subshell held the terminal foreground; reclaim it before occ returns so the
	// parent shell isn't handed a background terminal. Background jobs the user started
	// are the shell's to manage — zsh/bash SIGHUP their jobs on exit.
	restoreTerminalForeground()
	return err
}
