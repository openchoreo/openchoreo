// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package remote

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openriti-platform/openriti/internal/remoteconnect"
)

const redialKey = "res/postgres/primary"

// redialer answers each dial with a new tunnel to addr, or with err while it is set.
// With gate set, every dial waits for it to close.
type redialer struct {
	mu     sync.Mutex
	addr   string
	err    error
	gate   chan struct{}
	calls  int
	dialed []*fakeTunnel
}

func (r *redialer) dial(ctx context.Context, _ remoteconnect.AgentEndpoint, _ func() string) (tunnel, error) {
	r.mu.Lock()
	r.calls++
	gate := r.gate
	r.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	tn := &fakeTunnel{addr: r.addr}
	r.dialed = append(r.dialed, tn)
	return tn, nil
}

func (r *redialer) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

func (r *redialer) fail(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.err = err
}

// redialUnit builds a unit with one target on agent dp-a, served by the returned
// tunnel. Every later dial goes to dial.
func redialUnit(t *testing.T, out *syncBuf,
	dial func(context.Context, remoteconnect.AgentEndpoint, func() string) (tunnel, error)) (*remoteUnit, *fakeTunnel) {
	t.Helper()
	u := newRemoteUnit(remoteconnect.ResolveRequest{Project: "doclet", Component: "doc"},
		redialResponse(initialCapability), out, dial)
	u.minInterval = time.Millisecond
	first := &fakeTunnel{addr: startLocalEcho(t)}
	u.installTunnel("dp-a", first)
	t.Cleanup(u.close)
	return u, first
}

// redialResponse is a resolve that keeps dp-a at the endpoint redialUnit started with.
func redialResponse(capability string) *remoteconnect.ResolveResponse {
	return &remoteconnect.ResolveResponse{
		Capability: capability,
		Targets: []remoteconnect.ResolvedTarget{
			{Key: redialKey, Proto: "tcp", AgentID: "dp-a"},
		},
		Agents:            map[string]remoteconnect.AgentEndpoint{"dp-a": {ServerName: "dp-a.remote-connect"}},
		RenewAfterSeconds: 1200,
	}
}

// servingTunnel is the tunnel currently serving dp-a.
func servingTunnel(u *remoteUnit) tunnel {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.tunnels["dp-a"]
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// An agent restart ends the tunnel's session under a connection being opened. The
// connection waits for a redial and gets its stream instead of a reset.
func TestOpenStreamRedialsATunnelThatClosed(t *testing.T) {
	out := &syncBuf{}
	r := &redialer{addr: startLocalEcho(t)}
	u, first := redialUnit(t, out, r.dial)
	first.onOpen = func(string) { first.closed.Store(true) }
	first.openErr = errors.New("remoteconnect: open stream: session shutdown")

	c, err := u.openStream(redialKey)
	if err != nil {
		t.Fatalf("the connection should get a stream on the redialed tunnel: %v", err)
	}
	_ = c.Close()

	if got := r.count(); got != 1 {
		t.Errorf("dials = %d, want 1", got)
	}
	if servingTunnel(u) == first {
		t.Error("the closed tunnel is still the one serving dp-a")
	}
	got := out.String()
	for _, want := range []string{
		"! lost the connection to the remote-agent serving dp-a, reconnecting",
		"reconnected to the remote-agent serving dp-a",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output %q lacks %q", got, want)
		}
	}
}

// A tunnel already known to be closed is redialed without trying a stream on it first.
func TestOpenStreamSkipsATunnelKnownClosed(t *testing.T) {
	r := &redialer{addr: startLocalEcho(t)}
	u, first := redialUnit(t, &syncBuf{}, r.dial)
	opened := 0
	first.onOpen = func(string) { opened++ }
	_ = first.Close()

	c, err := u.openStream(redialKey)
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	_ = c.Close()
	if opened != 0 {
		t.Errorf("tried %d streams on a closed tunnel", opened)
	}
}

// An agent's refusal comes over a working tunnel, and redialing cannot change it.
func TestOpenStreamDoesNotRedialARefusal(t *testing.T) {
	out := &syncBuf{}
	r := &redialer{addr: startLocalEcho(t)}
	u, first := redialUnit(t, out, r.dial)
	first.openErr = errors.New(`remoteconnect: stream to "res/postgres/primary" rejected: target not authorized`)

	_, err := u.openStream(redialKey)
	if err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("want the refusal, got %v", err)
	}
	if got := r.count(); got != 0 {
		t.Errorf("a refusal was redialed %d times", got)
	}
	if got := out.String(); got != "" {
		t.Errorf("a refusal is the stream reporter's to print, got %q", got)
	}
}

// Every connection an app opens while the tunnel is down waits on the same dial.
func TestConcurrentConnectionsShareOneRedial(t *testing.T) {
	out := &syncBuf{}
	r := &redialer{addr: startLocalEcho(t), gate: make(chan struct{})}
	u, first := redialUnit(t, out, r.dial)
	_ = first.Close()

	const n = 8
	errs := make(chan error, n)
	for range n {
		go func() {
			c, err := u.openStream(redialKey)
			if err == nil {
				_ = c.Close()
			}
			errs <- err
		}()
	}
	eventually(t, "the redial starts", func() bool { return r.count() > 0 })
	time.Sleep(20 * time.Millisecond) // let the others queue behind it
	close(r.gate)

	for range n {
		if err := <-errs; err != nil {
			t.Errorf("open stream: %v", err)
		}
	}
	if got := r.count(); got != 1 {
		t.Errorf("dials = %d, want 1", got)
	}
	if got := strings.Count(out.String(), "lost the connection"); got != 1 {
		t.Errorf("the outage was announced %d times, want once", got)
	}
}

// While the agent stays unreachable, connections fail fast instead of each dialing,
// the outage is printed once, and the renewal loop is asked to step in even though the
// capability is still good.
func TestFailedRedialBacksOff(t *testing.T) {
	out := &syncBuf{}
	clock := &fakeClock{now: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	r := &redialer{addr: startLocalEcho(t), err: errors.New("connection refused")}
	u, first := redialUnit(t, out, r.dial)
	u.now = clock.Now
	_ = first.Close()

	var down *tunnelDownError
	if _, err := u.openStream(redialKey); !errors.As(err, &down) {
		t.Fatalf("want a tunnelDownError, got %v", err)
	}
	if !u.reconnecting() {
		t.Error("the unit should report a tunnel it cannot redial")
	}
	select {
	case <-u.kick:
	default:
		t.Error("a failed redial should nudge the renewal loop")
	}

	if _, err := u.openStream(redialKey); !errors.As(err, &down) {
		t.Fatalf("inside the backoff, want a tunnelDownError, got %v", err)
	}
	if got := r.count(); got != 1 {
		t.Errorf("dials inside the backoff = %d, want 1", got)
	}

	clock.advance(reconnectBackoff)
	r.fail(nil)
	c, err := u.openStream(redialKey)
	if err != nil {
		t.Fatalf("after the backoff the next connection should redial: %v", err)
	}
	_ = c.Close()
	if got := r.count(); got != 2 {
		t.Errorf("dials = %d, want 2", got)
	}
	if u.reconnecting() {
		t.Error("a redial that succeeded should end the outage")
	}
	got := out.String()
	if n := strings.Count(got, "could not reconnect"); n != 1 {
		t.Errorf("the failure was printed %d times, want once: %q", n, got)
	}
	if !strings.Contains(got, "reconnected to the remote-agent serving dp-a") {
		t.Errorf("the recovery should be reported, got %q", got)
	}
}

func TestReconnectWaitDoublesUpToTheRetryCap(t *testing.T) {
	for failures, want := range map[int]time.Duration{
		1:  5 * time.Second,
		2:  10 * time.Second,
		4:  40 * time.Second,
		5:  maxRenewRetryInterval,
		40: maxRenewRetryInterval,
	} {
		if got := reconnectWait(failures); got != want {
			t.Errorf("reconnectWait(%d) = %s, want %s", failures, got, want)
		}
	}
}

// A redial that fails hands over to a renewal, whose adopt redials the tunnel again. A
// renewal re-provisions an agent that was removed, which a redial cannot.
func TestRenewalHealsATunnelARedialCouldNot(t *testing.T) {
	out := &syncBuf{}
	r := &redialer{addr: startLocalEcho(t), err: errors.New("connection refused")}
	u, first := redialUnit(t, out, r.dial)
	_ = first.Close()

	if _, err := u.openStream(redialKey); err == nil {
		t.Fatal("the redial was scripted to fail")
	}
	r.fail(nil)

	resolver := &scriptedResolver{steps: []resolveStep{{resp: redialResponse("capability-2")}}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go u.renew(ctx, resolver)

	eventually(t, "a renewal replaces the tunnel", func() bool { return !u.reconnecting() })
	if got := len(resolver.requests()); got != 1 {
		t.Errorf("renewals = %d, want 1 (the capability itself was still good)", got)
	}
	c, err := u.openStream(redialKey)
	if err != nil {
		t.Fatalf("open stream after the renewal: %v", err)
	}
	_ = c.Close()
	if got := r.count(); got != 2 {
		t.Errorf("dials = %d, want the failed redial and the renewal's", got)
	}
	if !strings.Contains(out.String(), "reconnected to the remote-agent serving dp-a") {
		t.Errorf("the recovery should be reported, got %q", out.String())
	}
}

// A renewal that replaced the tunnel while a redial was running keeps its tunnel; the
// redial's is closed.
func TestRedialYieldsToARenewal(t *testing.T) {
	out := &syncBuf{}
	echo := startLocalEcho(t)
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	made := map[int]*fakeTunnel{}
	dial := func(_ context.Context, _ remoteconnect.AgentEndpoint, _ func() string) (tunnel, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			<-release // the connection's redial outlasts the renewal
		}
		tn := &fakeTunnel{addr: echo}
		mu.Lock()
		made[n] = tn
		mu.Unlock()
		return tn, nil
	}
	u, first := redialUnit(t, out, dial)
	_ = first.Close()

	done := make(chan error, 1)
	go func() {
		c, err := u.openStream(redialKey)
		if err == nil {
			_ = c.Close()
		}
		done <- err
	}()
	eventually(t, "the redial starts", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return calls == 1
	})
	u.adopt(t.Context(), redialResponse("capability-2"))
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("open stream: %v", err)
	}

	mu.Lock()
	renewed, late := made[2], made[1]
	mu.Unlock()
	if servingTunnel(u) != renewed {
		t.Error("the redial displaced the tunnel the renewal installed")
	}
	if !late.IsClosed() {
		t.Error("the redial's unused tunnel was left open")
	}
	if n := strings.Count(out.String(), "reconnected"); n != 1 {
		t.Errorf("the recovery was reported %d times, want once: %q", n, out.String())
	}
}

// A redial that fails after a renewal already replaced the tunnel must not report an
// outage, or the unit would keep renewing early with a healthy tunnel in place.
func TestRedialFailureAfterARenewalLeavesTheTunnelUp(t *testing.T) {
	out := &syncBuf{}
	echo := startLocalEcho(t)
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	dial := func(_ context.Context, _ remoteconnect.AgentEndpoint, _ func() string) (tunnel, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			<-release // the connection's redial, at the endpoint the agent no longer has
			return nil, errors.New("x509: certificate signed by unknown authority")
		}
		return &fakeTunnel{addr: echo}, nil
	}
	u, first := redialUnit(t, out, dial)
	_ = first.Close()

	done := make(chan error, 1)
	go func() {
		c, err := u.openStream(redialKey)
		if err == nil {
			_ = c.Close()
		}
		done <- err
	}()
	eventually(t, "the redial starts", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return calls == 1
	})
	u.adopt(t.Context(), redialResponse("capability-2"))
	close(release)

	if err := <-done; err != nil {
		t.Fatalf("the connection should get a stream on the renewed tunnel: %v", err)
	}
	if u.reconnecting() {
		t.Error("a stale redial failure marked a healthy tunnel as down")
	}
	if strings.Contains(out.String(), "could not reconnect") {
		t.Errorf("a stale redial failure was reported: %q", out.String())
	}
}

// The session closes its own tunnels on the way out, and that is not an outage.
func TestCloseStopsRedials(t *testing.T) {
	out := &syncBuf{}
	r := &redialer{addr: startLocalEcho(t)}
	u, first := redialUnit(t, out, r.dial)
	u.adopt(t.Context(), &remoteconnect.ResolveResponse{
		Capability: "capability-2",
		Targets: []remoteconnect.ResolvedTarget{
			{Key: redialKey, Proto: "tcp", AgentID: "dp-a"},
		},
		Agents: map[string]remoteconnect.AgentEndpoint{"dp-a": {ServerName: "dp-a2.remote-connect"}},
	})
	moved := servingTunnel(u)

	u.close()
	if !first.IsClosed() || !moved.IsClosed() {
		t.Error("close should close the current tunnel and the one a renewal retired")
	}
	if _, err := u.openStream(redialKey); !errors.Is(err, errUnitClosed) {
		t.Errorf("want errUnitClosed, got %v", err)
	}
	if got := r.count(); got != 1 {
		t.Errorf("dials = %d, want only the renewal's", got)
	}
	if strings.Contains(out.String(), "lost the connection") {
		t.Errorf("closing the session is not an outage: %q", out.String())
	}
}

// A renewal whose dial lands after the session closed the unit closes what it dialed
// instead of installing a tunnel nothing would close.
func TestRenewalAfterCloseClosesItsTunnel(t *testing.T) {
	out := &syncBuf{}
	r := &redialer{addr: startLocalEcho(t), gate: make(chan struct{})}
	u, first := redialUnit(t, out, r.dial)
	_ = first.Close() // lost, so the renewal redials it

	adopted := make(chan struct{})
	go func() {
		defer close(adopted)
		u.adopt(t.Context(), redialResponse("capability-2"))
	}()
	eventually(t, "the renewal dials", func() bool { return r.count() == 1 })
	u.close()
	close(r.gate)
	<-adopted

	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.dialed) != 1 || !r.dialed[0].IsClosed() {
		t.Fatal("the renewal's tunnel was left open after the unit closed")
	}
	if servingTunnel(u) != first {
		t.Error("the renewal installed a tunnel after the unit closed")
	}
}

// A lost tunnel is reported by the unit, once for every dependency it serves.
func TestStreamReporterLeavesTunnelOutagesToTheUnit(t *testing.T) {
	out := &syncBuf{}
	u := &remoteUnit{kick: make(chan struct{}, 1)}
	r := newStreamErrorReporter(out, u)

	r.report(redialKey, &tunnelDownError{agentID: "dp-a", err: errors.New("connection refused")})
	if got := out.String(); got != "" {
		t.Errorf("the reporter repeated an outage the unit reports: %q", got)
	}
	select {
	case <-u.kick:
	default:
		t.Error("the failure should still nudge the renewal loop")
	}
	r.report(redialKey, errors.New("stream refused"))
	if got := out.String(); !strings.Contains(got, "stream refused") {
		t.Errorf("an outage must not use up the dependency's one report, got %q", got)
	}
}

// A nudge renews early when a lost tunnel cannot be redialed, though the capability is
// still good.
func TestWaitForNudgeRenewsWhenATunnelCannotReconnect(t *testing.T) {
	u := &remoteUnit{
		kick:        make(chan struct{}, 1),
		minInterval: time.Millisecond,
		waitTick:    10 * time.Millisecond,
		expiry:      time.Now().Add(time.Hour),
		links:       map[string]*link{"dp-a": {down: true, err: errors.New("connection refused")}},
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	u.nudge()
	if !u.waitFor(ctx, time.Hour, true) {
		t.Error("the nudge did not cut the wait short")
	}
}
