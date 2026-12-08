// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/openchoreo/openchoreo/internal/remoteconnect"
)

// Fallbacks for a control plane that supplies no ResolveResponse.RenewAfterSeconds, and
// bounds on what a misconfigured one can ask for.
const (
	minRenewInterval = 10 * time.Second
	// Share of a capability's remaining life to wait when the server supplied no cadence.
	fallbackRenewFraction = 2
	maxRenewRetryInterval = 60 * time.Second
	// Bound on one sleep, so a wait is re-measured against the wall clock rather than
	// served out by a monotonic timer that stops while the host is suspended.
	maxWaitTick = 30 * time.Second
)

// remoteUnit is one resolved workload within a session: the request that resolved it,
// the capability that authorizes its streams, the tunnels its targets fan out to, and
// which agent serves each target key. A resolve is per workload, so renewal is too.
type remoteUnit struct {
	req  remoteconnect.ResolveRequest
	out  io.Writer
	dial func(ctx context.Context, agent remoteconnect.AgentEndpoint, capability func() string) (tunnel, error)

	mu         sync.RWMutex
	capability string
	expiry     time.Time
	renewAfter time.Duration
	// tunnels and agents are keyed by agent ID (the provider's data-plane namespace).
	tunnels map[string]tunnel
	agents  map[string]remoteconnect.AgentEndpoint
	// bound is the target key -> agent ID map fixed at session start, one entry per key
	// that got a local listener. A listener cannot be added to a running session, so it
	// never changes.
	bound map[string]string
	// live is the target key -> agent ID map from the current capability. A key in bound
	// but not in live has lost its authorization or its resolution.
	live map[string]string
	// warnedUnbound keeps a newly appeared key from being reported on every renewal.
	warnedUnbound map[string]bool
	// retired holds tunnels a renewal replaced. They stay open for the streams already
	// running on them and are closed with the session.
	retired []tunnel
	// links tracks each agent's tunnel through an outage, keyed like tunnels.
	links map[string]*link
	// ctx bounds every redial; close cancels it and sets closed.
	ctx    context.Context
	cancel context.CancelFunc
	closed bool

	// renewStopped is set once the renewal loop returns for good.
	renewStopped bool
	// renewal is the renewal loop's latest outcome.
	renewal renewalState
	// kick asks the renewal loop to renew now. Buffered so a nudge never blocks.
	kick chan struct{}

	// minInterval floors and maxRetry caps every computed wait, waitTick bounds one sleep
	// within it, and now reads the wall clock; all overridable in tests.
	minInterval time.Duration
	maxRetry    time.Duration
	waitTick    time.Duration
	now         func() time.Time
}

// wallClock reads the wall clock, stripping the monotonic reading: Sub and After use the
// monotonic clock when both operands carry one, and it stops while the host is suspended.
func (u *remoteUnit) wallClock() time.Time {
	if u.now == nil {
		return time.Now().Round(0)
	}
	return u.now().Round(0)
}

// tick returns the sleep bound; a non-positive one would spin.
func (u *remoteUnit) tick() time.Duration {
	if u.waitTick <= 0 {
		return maxWaitTick
	}
	return u.waitTick
}

// newRemoteUnit captures the result of a workload's first resolve. Built before the
// tunnels are dialed, because each tunnel needs this unit's capability provider;
// installTunnel then registers them.
func newRemoteUnit(req remoteconnect.ResolveRequest, resp *remoteconnect.ResolveResponse,
	out io.Writer,
	dial func(context.Context, remoteconnect.AgentEndpoint, func() string) (tunnel, error)) *remoteUnit {
	ctx, cancel := context.WithCancel(context.Background())
	u := &remoteUnit{
		ctx:           ctx,
		cancel:        cancel,
		req:           req,
		out:           out,
		dial:          dial,
		minInterval:   minRenewInterval,
		maxRetry:      maxRenewRetryInterval,
		waitTick:      maxWaitTick,
		now:           time.Now,
		capability:    resp.Capability,
		tunnels:       map[string]tunnel{},
		agents:        map[string]remoteconnect.AgentEndpoint{},
		bound:         map[string]string{},
		live:          map[string]string{},
		warnedUnbound: map[string]bool{},
		links:         map[string]*link{},
		kick:          make(chan struct{}, 1),
	}
	for id, a := range resp.Agents {
		u.agents[id] = a
	}
	for _, t := range resp.Targets {
		u.bound[t.Key] = t.AgentID
		u.live[t.Key] = t.AgentID
	}
	u.absorbTiming(resp)
	return u
}

// installTunnel registers a freshly dialed tunnel for one agent ID.
func (u *remoteUnit) installTunnel(agentID string, tn tunnel) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.tunnels[agentID] = tn
}

// absorbTiming records the expiry and cadence of the capability in resp. The caller must
// hold the write lock, except during construction.
func (u *remoteUnit) absorbTiming(resp *remoteconnect.ResolveResponse) {
	if exp, ok := remoteconnect.CapabilityExpiry(resp.Capability); ok {
		u.expiry = exp
	}
	if resp.RenewAfterSeconds > 0 {
		u.renewAfter = time.Duration(resp.RenewAfterSeconds) * time.Second
	} else {
		u.renewAfter = 0 // fall back to a fraction of the remaining life
	}
}

// cap is the capability provider handed to every tunnel this unit owns.
func (u *remoteUnit) cap() string {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.capability
}

// expiresAt reports when the current capability stops authorizing new connections.
func (u *remoteUnit) expiresAt() time.Time {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.expiry
}

// lapsed reports whether the current capability has expired, or is about to.
func (u *remoteUnit) lapsed() bool {
	exp := u.expiresAt()
	return !exp.IsZero() && u.wallClock().After(exp.Add(-u.minInterval))
}

// nudge asks the renewal loop to renew now rather than wait out its interval.
func (u *remoteUnit) nudge() {
	select {
	case u.kick <- struct{}{}:
	default: // already pending
	}
}

// renewing reports whether the renewal loop is still trying.
func (u *remoteUnit) renewing() bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return !u.renewStopped
}

// stopRenewing marks the renewal loop as finished.
func (u *remoteUnit) stopRenewing() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.renewStopped = true
}

// giveUpRenewing marks the renewal loop as finished because the control plane refused,
// with the reason.
func (u *remoteUnit) giveUpRenewing(reason string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.renewStopped = true
	u.renewal = renewalState{state: renewalStopped, err: reason}
}

// noteRenewal records the renewal loop's latest outcome and how long it waits before
// the next attempt.
func (u *remoteUnit) noteRenewal(state string, wait time.Duration, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.renewal = renewalState{state: state, nextAt: u.wallClock().Add(wait)}
	if err != nil {
		u.renewal.err = err.Error()
	}
}

// waitFor blocks until d has elapsed on the wall clock, waking every waitTick to
// re-measure it. Reports false if ctx ended first.
//
// A nudge ends the wait early once minInterval has passed and either the capability has
// lapsed or a lost tunnel could not be redialed; it is held until then rather than
// dropped. Callers backing off from a failed renewal pass nudgeable=false, so streams
// refused by the same control plane cannot replace the backoff with a minInterval poll.
func (u *remoteUnit) waitFor(ctx context.Context, d time.Duration, nudgeable bool) bool {
	start := u.wallClock()
	due := start.Add(d)
	kick := u.kick
	if !nudgeable {
		kick = nil // blocks, leaving any nudge buffered for the next wait
	}
	nudged := false
	for {
		elapsed := u.wallClock().Sub(start)
		if nudged && elapsed >= u.minInterval && (u.lapsed() || u.reconnecting()) {
			return true
		}
		remaining := due.Sub(u.wallClock())
		if remaining <= 0 {
			return true
		}
		if bound := u.tick(); remaining > bound {
			remaining = bound
		}
		// Wake when the floor lifts, not at the next full tick.
		if floor := u.minInterval - elapsed; nudged && floor > 0 && floor < remaining {
			remaining = floor
		}
		select {
		case <-ctx.Done():
			return false
		case <-kick:
			nudged = true
		case <-time.After(remaining):
		}
	}
}

// openStream opens a stream for one target key on whichever tunnel currently serves it.
// The lookup is per call so that a renewal moving a dependency to a different agent, or
// dropping it, takes effect on the next connection. A tunnel whose session ended is
// redialed and the stream tried once more, so the connection waits instead of failing.
func (u *remoteUnit) openStream(key string) (net.Conn, error) {
	conn, agentID, tn, err := u.tryOpen(key)
	// An agent's refusal comes over a working tunnel, so only an ended session is redialed.
	if err == nil || tn == nil || !tn.IsClosed() {
		return conn, err
	}
	if rerr := u.reconnect(agentID, tn); rerr != nil {
		return nil, rerr
	}
	conn, _, _, err = u.tryOpen(key)
	return conn, err
}

// tryOpen opens a stream on the tunnel serving key and returns that tunnel and its agent
// for the caller to redial. It does not try a tunnel whose session already ended.
func (u *remoteUnit) tryOpen(key string) (net.Conn, string, tunnel, error) {
	u.mu.RLock()
	agentID, live := u.live[key]
	tn := u.tunnels[agentID]
	// Read with the tunnel it belongs to, so a renewal cannot repoint the stream.
	capability := u.capability
	u.mu.RUnlock()

	if !live {
		return nil, "", nil, errRevoked
	}
	if tn == nil {
		return nil, "", nil, fmt.Errorf("no remote-agent tunnel for %s", key)
	}
	if tn.IsClosed() {
		return nil, agentID, tn, fmt.Errorf("the connection to the remote-agent serving %s closed", agentID)
	}
	conn, err := tn.OpenStreamWith(key, capability)
	return conn, agentID, tn, err
}

// errRevoked is returned for a key the current capability no longer authorizes.
var errRevoked = errors.New("no longer authorized in this environment")

// adopt reconciles a renewal's result into the unit, swaps in the new capability, and
// reports how many agents it could not reach.
//
// Tunnels are dialed before the capability is swapped: the new capability's targets name
// the new agent namespaces, and an agent refuses a target belonging to another
// namespace, so swapping first would break every connection opened in between.
func (u *remoteUnit) adopt(ctx context.Context, resp *remoteconnect.ResolveResponse) int {
	newLive := make(map[string]string, len(resp.Targets))
	for _, t := range resp.Targets {
		newLive[t.Key] = t.AgentID
	}

	// Agents the new target set needs that are not already served by an identical tunnel.
	u.mu.RLock()
	needed := map[string]remoteconnect.AgentEndpoint{}
	for _, agentID := range newLive {
		endpoint, ok := resp.Agents[agentID]
		if !ok {
			continue // resolve named an agent it did not describe; leave the old tunnel
		}
		// A tunnel whose session ended is redialed even at an unchanged endpoint.
		if !u.lost(agentID) && u.agents[agentID] == endpoint {
			continue
		}
		needed[agentID] = endpoint
	}
	u.mu.RUnlock()

	dialed := map[string]tunnel{}
	unreached := 0
	for agentID, endpoint := range needed {
		tn, err := u.dial(ctx, endpoint, u.cap)
		if err == nil {
			dialed[agentID] = tn
			continue
		}
		unreached++
		u.mu.Lock()
		if u.lost(agentID) {
			u.redialFailed(agentID, err)
		} else {
			// Leave the old tunnel in place: a failed re-dial must not take down a
			// session that is otherwise working.
			fmt.Fprintf(u.out, "  ! could not connect the remote-agent serving %s after renewal: %v\n", agentID, err)
		}
		u.mu.Unlock()
	}

	u.mu.Lock()
	if u.closed {
		// The session closed the unit while this renewal dialed, so nothing else would
		// close these.
		u.mu.Unlock()
		for _, tn := range dialed {
			_ = tn.Close()
		}
		return unreached
	}
	defer u.mu.Unlock()

	for agentID, tn := range dialed {
		if old, ok := u.tunnels[agentID]; ok && old != nil && old != tn {
			u.retired = append(u.retired, old)
		}
		u.tunnels[agentID] = tn
		if l := u.links[agentID]; l != nil && l.recovered() {
			fmt.Fprintf(u.out, "  reconnected to the remote-agent serving %s\n", agentID)
		}
	}
	// An endpoint is recorded only once a tunnel serves it, so a failed re-dial still reads
	// as changed and is retried on the next renewal.
	for agentID, endpoint := range resp.Agents {
		if _, wanted := needed[agentID]; wanted {
			if _, ok := dialed[agentID]; !ok {
				continue
			}
		}
		u.agents[agentID] = endpoint
	}

	// A bound key that dropped out of the capability: report it once, on the transition.
	for key := range u.bound {
		_, wasLive := u.live[key]
		_, isLive := newLive[key]
		switch {
		case wasLive && !isLive:
			fmt.Fprintf(u.out, "  ! %s: %v; new connections will be refused\n", key, errRevoked)
		case !wasLive && isLive:
			fmt.Fprintf(u.out, "  %s: authorized again\n", key)
		}
	}
	// A key the capability now carries that no listener stands for.
	for key := range newLive {
		if _, isBound := u.bound[key]; !isBound && !u.warnedUnbound[key] {
			u.warnedUnbound[key] = true
			fmt.Fprintf(u.out, "  ! %s is a new dependency; restart `occ remote` to open a local port for it\n", key)
		}
	}

	u.capability = resp.Capability
	u.live = newLive
	u.absorbTiming(resp)
	return unreached
}

// needsRenewal reports whether this unit owns a listener. A fetch-only workload read its
// values at startup and will never open another stream, so its capability is not renewed.
func (u *remoteUnit) needsRenewal() bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return len(u.bound) > 0
}

// nextInterval is how long to wait before the next renewal attempt.
func (u *remoteUnit) nextInterval() time.Duration {
	u.mu.RLock()
	after, expiry := u.renewAfter, u.expiry
	u.mu.RUnlock()

	remaining := time.Until(expiry)
	if after <= 0 {
		// The server said nothing: wait out a fraction of the remaining life.
		if remaining <= 0 {
			return u.minInterval
		}
		after = remaining / fallbackRenewFraction
	}
	if after < u.minInterval {
		after = u.minInterval
	}
	// A renewal at or after the expiry cannot refresh anything, so the floor and any
	// server cadence both give way to the remaining life.
	if remaining > 0 && after >= remaining {
		after = remaining / fallbackRenewFraction
	}
	return after
}

// renew keeps this unit's capability current until ctx is done or the control plane
// refuses in a way that retrying cannot fix. Renewal is a resolve, so it re-runs every
// authorization check the original connect ran: the capability's expiry is the session's
// revocation window rather than its length.
func (u *remoteUnit) renew(ctx context.Context, resolver Resolver) {
	req := u.req
	req.Purpose = remoteconnect.PurposeRenew
	// Values were fetched once at session start and are already in the subshell's
	// environment, so renewals ask for no grants (see ResolveRequest.SkipSecrets).
	req.SkipSecrets = true

	wait := u.nextInterval()
	u.noteRenewal(renewalScheduled, wait, nil)
	failures := 0
	for {
		if !u.waitFor(ctx, wait, failures == 0) {
			u.stopRenewing()
			return
		}

		req.PreviousCapability = u.cap()
		resp, err := resolver.Resolve(ctx, req)
		if err != nil {
			if ctx.Err() != nil {
				u.stopRenewing()
				return
			}
			var statusErr *resolveStatusError
			if errors.As(err, &statusErr) && statusErr.terminal() {
				reason := terminalReason(statusErr)
				fmt.Fprintf(u.out, "  ! session ended for %s/%s: %s\n",
					u.req.Project, u.req.Component, reason)
				u.giveUpRenewing(reason)
				return
			}
			failures++
			wait = u.retryInterval(failures)
			u.noteRenewal(renewalRetrying, wait, err)
			fmt.Fprintf(u.out, "  ! could not renew the session for %s/%s: %v\n%s\n",
				u.req.Project, u.req.Component, err, u.renewalDeadlineNote(wait))
			continue
		}

		if resp.Capability == "" {
			// Adopting it would leave every subsequent stream presenting nothing, which
			// the agent refuses. Keep the capability we have and retry.
			failures++
			wait = u.retryInterval(failures)
			u.noteRenewal(renewalRetrying, wait, errNoCapability)
			fmt.Fprintf(u.out, "  ! renewal for %s/%s returned no capability\n%s\n",
				u.req.Project, u.req.Component, u.renewalDeadlineNote(wait))
			continue
		}

		// An unreached agent cannot serve its keys, so retry on the error cadence instead
		// of waiting out a full renewal interval.
		if unreached := u.adopt(ctx, resp); unreached > 0 {
			failures++
			wait = u.retryInterval(failures)
			u.noteRenewal(renewalRetrying, wait, unreachedError(unreached))
			continue
		}
		failures = 0
		wait = u.nextInterval()
		u.noteRenewal(renewalScheduled, wait, nil)
	}
}

// errNoCapability is a renewal that answered without a capability.
var errNoCapability = errors.New("the renewal returned no capability")

// unreachedError is a renewal that left n remote-agents without a tunnel.
func unreachedError(n int) error {
	if n == 1 {
		return errors.New("could not connect a remote-agent after the renewal")
	}
	return fmt.Errorf("could not connect %d remote-agents after the renewal", n)
}

// retryInterval backs off after a failed renewal, bounded so a recovered control plane
// is noticed promptly.
func (u *remoteUnit) retryInterval(failures int) time.Duration {
	wait := time.Duration(failures) * 10 * time.Second
	if wait > u.maxRetry {
		wait = u.maxRetry
	}
	if wait < u.minInterval {
		wait = u.minInterval
	}
	// A retry has to land before new connections start failing.
	if remaining := time.Until(u.expiresAt()); remaining > 0 && wait >= remaining {
		wait = remaining / fallbackRenewFraction
	}
	return wait
}

// renewalDeadlineNote says what the developer loses, and when, if the retries keep
// failing.
func (u *remoteUnit) renewalDeadlineNote(retryIn time.Duration) string {
	expiry := u.expiresAt()
	if expiry.IsZero() {
		return fmt.Sprintf("    retrying in %s", retryIn.Truncate(time.Second))
	}
	if remaining := time.Until(expiry); remaining > 0 {
		return fmt.Sprintf("    retrying in %s; new connections stop working at %s (in %s)",
			retryIn.Truncate(time.Second), expiry.Local().Format(time.Kitchen), remaining.Truncate(time.Second))
	}
	return fmt.Sprintf("    retrying in %s; new connections are already being refused, "+
		"established ones are unaffected", retryIn.Truncate(time.Second))
}

// terminalReason turns a refusal into the developer's next step.
func terminalReason(err *resolveStatusError) string {
	switch err.status {
	case http.StatusUnauthorized:
		return "your login is no longer valid — run `occ login`, then restart `occ remote`"
	case http.StatusForbidden:
		body := err.body
		if body == "" {
			body = "the control plane refused to renew it"
		}
		return body + " — restart `occ remote` to start a new session"
	default:
		return err.Error()
	}
}
