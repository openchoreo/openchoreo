// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package remote

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openchoreo/openchoreo/internal/remoteconnect"
)

const statusTestKey = "res/postgres/primary"

// statusTestTargets is the listener unitFixture's unit serves.
func statusTestTargets(u *remoteUnit) []openTarget {
	return []openTarget{{key: statusTestKey, port: 15432, unit: u}}
}

func TestTunnelStatusStates(t *testing.T) {
	cases := []struct {
		name      string
		set       func(u *remoteUnit)
		wantState string
		wantErr   string
	}{
		{name: "up", set: func(*remoteUnit) {}, wantState: tunnelUp},
		{
			name:      "connection closed",
			set:       func(u *remoteUnit) { _ = u.tunnels["dp-a"].Close() },
			wantState: tunnelDisconnected,
		},
		{
			name: "reconnect failed",
			set: func(u *remoteUnit) {
				_ = u.tunnels["dp-a"].Close()
				u.redialFailed("dp-a", errors.New("connection refused"))
			},
			wantState: tunnelReconnecting,
			wantErr:   "connection refused",
		},
		{
			name: "reconnect running",
			set: func(u *remoteUnit) {
				_ = u.tunnels["dp-a"].Close()
				u.linkFor("dp-a").redial = make(chan struct{})
			},
			wantState: tunnelReconnecting,
		},
		{
			name: "expired",
			set: func(u *remoteUnit) {
				_ = u.tunnels["dp-a"].Close()
				u.expiry = time.Now().Add(-time.Minute)
			},
			wantState: tunnelExpired,
			wantErr:   "expired",
		},
		{
			name: "revoked",
			set: func(u *remoteUnit) {
				u.expiry = time.Now().Add(-time.Minute)
				u.live = map[string]string{}
			},
			wantState: tunnelRevoked,
			wantErr:   errRevoked.Error(),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, _ := unitFixture(t, &syncBuf{})
			u.mu.Lock()
			tc.set(u)
			u.mu.Unlock()

			var ws workloadStatus
			well := u.statusInto(&ws, statusTestTargets(u), "host.docker.internal", time.Now())
			if len(ws.Tunnels) != 1 {
				t.Fatalf("tunnels = %+v, want one", ws.Tunnels)
			}
			got := ws.Tunnels[0]
			if got.State != tc.wantState {
				t.Errorf("state = %q, want %q", got.State, tc.wantState)
			}
			if !strings.Contains(got.Error, tc.wantErr) || (tc.wantErr == "" && got.Error != "") {
				t.Errorf("error = %q, want %q", got.Error, tc.wantErr)
			}
			if got.Key != statusTestKey || got.Host != "host.docker.internal" || got.Port != 15432 {
				t.Errorf("tunnel = %+v, want the listener's key, the advertised host and its port", got)
			}
			if well != (tc.wantState == tunnelUp) {
				t.Errorf("statusInto reported well = %v for a %s tunnel", well, got.State)
			}
		})
	}
}

func TestSessionStatusDoc(t *testing.T) {
	u, _ := unitFixture(t, &syncBuf{})
	s := &session{
		targets: statusTestTargets(u),
		workloads: []workloadEntry{
			{id: workloadIdentity{project: "doclet", component: "doc"}, path: "doc/workload.yaml", unit: u},
			{id: workloadIdentity{project: "doclet", component: "web", releaseLine: "v2"}, path: "web/workload.yaml"},
		},
	}
	p := ConnectParams{Environment: "development"}

	doc := s.statusDoc(p, time.Now())
	if doc.State != sessionReady {
		t.Errorf("state = %q, want %q", doc.State, sessionReady)
	}
	if doc.Generator != envFileGenerator || doc.Version != statusVersion || doc.PID != os.Getpid() || doc.Environment != "development" {
		t.Errorf("header = %+v", doc)
	}
	if len(doc.Workloads) != 2 {
		t.Fatalf("workloads = %+v, want both", doc.Workloads)
	}
	doc0 := doc.Workloads[0]
	if doc0.Renewal == nil || doc0.Renewal.State != renewalScheduled || len(doc0.Tunnels) != 1 {
		t.Errorf("connected workload = %+v, want a scheduled renewal and its tunnel", doc0)
	}
	if web := doc.Workloads[1]; web.Component != "web@v2" || web.Renewal != nil || len(web.Tunnels) != 0 || web.Tunnels == nil {
		t.Errorf("workload without tunnels = %+v, want web@v2 with no renewal and an empty tunnel list", web)
	}

	u.noteRenewal(renewalRetrying, time.Minute, errors.New("control plane unavailable"))
	doc = s.statusDoc(p, time.Now())
	r := doc.Workloads[0].Renewal
	if doc.State != sessionDegraded || r.State != renewalRetrying || r.Error != "control plane unavailable" || r.NextAt == nil {
		t.Errorf("after a failed renewal: state %q, renewal %+v", doc.State, r)
	}

	u.noteRenewal(renewalScheduled, time.Minute, nil)
	s.workloads = append(s.workloads, workloadEntry{
		id: workloadIdentity{project: "doclet", component: "api"}, path: "api/workload.yaml",
		err: errors.New("resolve: forbidden"),
	})
	doc = s.statusDoc(p, time.Now())
	if doc.State != sessionDegraded || doc.Workloads[2].Error != "resolve: forbidden" {
		t.Errorf("with a failed workload: state %q, workload %+v", doc.State, doc.Workloads[2])
	}
}

func readStatus(t *testing.T, path string) statusDoc {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read status file: %v", err)
	}
	var doc statusDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("status file is not JSON: %v\n%s", err, data)
	}
	return doc
}

func TestStatusFileWritesOnlyChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	f := &statusFile{path: path, out: io.Discard}
	doc := startingStatus(ConnectParams{Environment: "development"})
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

	if err := f.update(doc, t0); err != nil {
		t.Fatalf("first write: %v", err)
	}
	first, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && first.Mode().Perm() != secretFileMode {
		t.Errorf("mode = %o, want %o", first.Mode().Perm(), secretFileMode)
	}

	if err := f.update(doc, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	again, _ := os.Stat(path)
	if !os.SameFile(first, again) {
		t.Error("an unchanged status was written again")
	}
	if got := readStatus(t, path); !got.UpdatedAt.Equal(t0) {
		t.Errorf("updatedAt = %v, want the time of the last change, %v", got.UpdatedAt, t0)
	}

	doc.State = sessionReady
	if err := f.update(doc, t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := readStatus(t, path); got.State != sessionReady || !got.UpdatedAt.Equal(t0.Add(2*time.Minute)) {
		t.Errorf("after a change: %+v", got)
	}

	f.remove()
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("status file outlived remove: %v", err)
	}
}

func TestStatusFileRefusesAForeignFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	if err := os.WriteFile(path, []byte(`{"mine": true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	err := preflight(ConnectParams{StatusFile: path}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), statusFileFlag) {
		t.Errorf("preflight = %v, want a refusal naming %s", err, statusFileFlag)
	}
}

func TestPreflightRefusesOneFileForBoth(t *testing.T) {
	cases := []struct {
		name    string
		status  string // joined uncleaned to the env file's directory, or to a symlink to it
		alias   bool
		written bool // the env file holds an earlier session's bindings
	}{
		{name: "same path", status: "occ.json"},
		{name: "dot segment", status: "./occ.json"},
		{name: "other case", status: "OCC.json"},
		{name: "symlinked directory", status: "occ.json", alias: true},
		{name: "symlinked directory, file written", status: "occ.json", alias: true, written: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			envFile := filepath.Join(dir, "occ.json")
			if tc.written {
				if err := os.WriteFile(envFile, []byte(envFileMarker+"\nA=1\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			base := dir
			if tc.alias {
				base = filepath.Join(t.TempDir(), "alias")
				if err := os.Symlink(dir, base); err != nil {
					t.Skipf("symlink: %v", err)
				}
			}
			status := base + string(filepath.Separator) + tc.status
			err := preflight(ConnectParams{EnvFile: envFile, StatusFile: status}, io.Discard)
			if err == nil || !strings.Contains(err.Error(), "different files") {
				t.Errorf("preflight = %v, want a refusal of one file for both", err)
			}
		})
	}
}

func TestPreflightAllowsTwoFiles(t *testing.T) {
	dir := t.TempDir()
	err := preflight(ConnectParams{
		EnvFile:    filepath.Join(dir, "bindings.json"),
		StatusFile: filepath.Join(dir, "status.json"),
	}, io.Discard)
	if err != nil {
		t.Errorf("preflight = %v, want two files allowed", err)
	}
}

func TestConnectKeepsStatusFile(t *testing.T) {
	d := bindingsTestRemote(t)
	statusPath := filepath.Join(t.TempDir(), "status.json")

	dial := d.dialTunnel
	var duringConnect statusDoc
	d.dialTunnel = func(ctx context.Context, agent remoteconnect.AgentEndpoint, capability func() string) (tunnel, error) {
		duringConnect = readStatus(t, statusPath)
		return dial(ctx, agent, capability)
	}
	var duringCommand statusDoc
	var dbPort string
	d.runCommand = func(_ context.Context, _, env []string) error {
		duringCommand = readStatus(t, statusPath)
		dbPort = envToMap(env)["DB_PORT"]
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := bindingsTestParams(t)
	p.Command = []string{"aspire", "run"}
	p.StatusFile = statusPath
	if err := d.Connect(ctx, p, io.Discard); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	if duringConnect.State != sessionStarting || duringConnect.PID != os.Getpid() {
		t.Errorf("status while connecting = %+v, want starting with occ's pid", duringConnect)
	}
	if duringCommand.State != sessionReady || len(duringCommand.Workloads) != 1 {
		t.Fatalf("status while the command ran = %+v, want ready with one workload", duringCommand)
	}
	w := duringCommand.Workloads[0]
	if w.Renewal == nil || len(w.Tunnels) != 1 {
		t.Fatalf("workload = %+v, want a renewal and one tunnel", w)
	}
	if tn := w.Tunnels[0]; tn.State != tunnelUp || tn.Host != loopbackHost || strconv.Itoa(tn.Port) != dbPort {
		t.Errorf("tunnel = %+v, want up on %s:%s", tn, loopbackHost, dbPort)
	}
	if _, err := os.Stat(statusPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("status file outlived the session: %v", err)
	}
}

func TestConnectStatusFileShowsAClosedTunnel(t *testing.T) {
	d := bindingsTestRemote(t)
	d.statusInterval = 10 * time.Millisecond
	dial := d.dialTunnel
	var dialed atomic.Pointer[tunnel]
	d.dialTunnel = func(ctx context.Context, agent remoteconnect.AgentEndpoint, capability func() string) (tunnel, error) {
		tn, err := dial(ctx, agent, capability)
		if err == nil {
			dialed.Store(&tn)
		}
		return tn, err
	}
	statusPath := filepath.Join(t.TempDir(), "status.json")
	var seen statusDoc
	d.runCommand = func(ctx context.Context, _, _ []string) error {
		_ = (*dialed.Load()).Close()
		for ctx.Err() == nil {
			seen = readStatus(t, statusPath)
			if seen.State == sessionDegraded {
				return nil
			}
			time.Sleep(10 * time.Millisecond)
		}
		return ctx.Err()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := bindingsTestParams(t)
	p.Command = []string{"aspire", "run"}
	p.StatusFile = statusPath
	if err := d.Connect(ctx, p, io.Discard); err != nil {
		t.Fatalf("Connect: %v (last status %+v)", err, seen)
	}
	if got := seen.Workloads[0].Tunnels[0].State; got != tunnelDisconnected {
		t.Errorf("tunnel state = %q, want %q", got, tunnelDisconnected)
	}
}

// resolverFunc answers each Resolve with a function, so a test can look at the unit
// between renewals.
type resolverFunc func(ctx context.Context, req remoteconnect.ResolveRequest) (*remoteconnect.ResolveResponse, error)

func (f resolverFunc) Resolve(ctx context.Context, req remoteconnect.ResolveRequest) (*remoteconnect.ResolveResponse, error) {
	return f(ctx, req)
}

func TestRenewRecordsItsState(t *testing.T) {
	u, _ := unitFixture(t, &syncBuf{})
	u.renewAfter = time.Millisecond
	u.maxRetry = time.Millisecond // the backoff is not under test here

	renewed := &remoteconnect.ResolveResponse{
		Capability: "capability-2",
		Targets:    []remoteconnect.ResolvedTarget{{Key: statusTestKey, Proto: "tcp", AgentID: "dp-a"}},
		Agents:     map[string]remoteconnect.AgentEndpoint{"dp-a": {ServerName: "dp-a.remote-connect"}},
	}
	var seen []renewalState
	call := 0
	r := resolverFunc(func(context.Context, remoteconnect.ResolveRequest) (*remoteconnect.ResolveResponse, error) {
		u.mu.RLock()
		seen = append(seen, u.renewal)
		u.mu.RUnlock()
		call++
		switch call {
		case 1:
			return nil, errors.New("control plane unavailable")
		case 2:
			return renewed, nil
		default:
			return nil, &resolveStatusError{status: http.StatusUnauthorized}
		}
	})
	u.renew(t.Context(), r)

	if len(seen) != 3 {
		t.Fatalf("renewals = %d, want 3", len(seen))
	}
	if seen[0].state != renewalScheduled || seen[0].nextAt.IsZero() {
		t.Errorf("before the first renewal: %+v, want scheduled with a time", seen[0])
	}
	if seen[1].state != renewalRetrying || seen[1].err != "control plane unavailable" {
		t.Errorf("after a failure: %+v, want retrying with its error", seen[1])
	}
	if seen[2].state != renewalScheduled || seen[2].err != "" {
		t.Errorf("after a success: %+v, want scheduled with no error", seen[2])
	}
	u.mu.RLock()
	final := u.renewal
	u.mu.RUnlock()
	if final.state != renewalStopped || !strings.Contains(final.err, "occ login") {
		t.Errorf("after a terminal refusal: %+v, want stopped with the reason", final)
	}
}
