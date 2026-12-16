// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package remote

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/openriti-platform/openriti/internal/remoteconnect"
)

const (
	// reconnectTimeout bounds a redial made while a connection waits on it, so it is
	// shorter than dialRetryTimeout. A renewal redials with the full budget.
	reconnectTimeout = 10 * time.Second
	// reconnectBackoff is the pause after a failed redial, doubled per failure up to
	// maxRenewRetryInterval. Connections fail fast during it.
	reconnectBackoff = 5 * time.Second
)

// errUnitClosed refuses a redial once the session has closed the unit's tunnels.
var errUnitClosed = errors.New("the session is closing")

// tunnelDownError is why a connection was refused while its agent's tunnel is down. The
// unit reports the outage once, so the per-dependency stream reporter stays quiet.
type tunnelDownError struct {
	agentID string
	err     error
}

func (e *tunnelDownError) Error() string {
	return fmt.Sprintf("could not reconnect to the remote-agent serving %s: %v", e.agentID, e.err)
}

func (e *tunnelDownError) Unwrap() error { return e.err }

// link is the health of one agent's tunnel. An outage starts when the tunnel's session
// is found ended and lasts until a dial replaces it.
type link struct {
	// down is set for the length of an outage, so it is announced once.
	down bool
	// redial is closed when the running redial ends; nil when none runs.
	redial chan struct{}
	// err is why the last redial failed. Connections fail with it until retryAt.
	err      error
	failures int
	retryAt  time.Time
}

// recovered ends an outage and reports whether one was in progress.
func (l *link) recovered() bool {
	was := l.down
	l.down, l.err, l.failures, l.retryAt = false, nil, 0, time.Time{}
	return was
}

// linkFor returns agentID's link, creating it. The caller must hold the write lock.
func (u *remoteUnit) linkFor(agentID string) *link {
	if u.links == nil {
		u.links = map[string]*link{}
	}
	l := u.links[agentID]
	if l == nil {
		l = &link{}
		u.links[agentID] = l
	}
	return l
}

// reconnecting reports whether a lost tunnel could not be redialed. A renewal may fix
// that: it re-provisions an agent that was removed and returns its current endpoint.
func (u *remoteUnit) reconnecting() bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	for _, l := range u.links {
		if l.err != nil {
			return true
		}
	}
	return false
}

// reconnect replaces dead, the tunnel serving agentID whose session ended, with a new
// dial to the endpoint it was dialed at. Concurrent callers share one dial. After a
// failure, callers fail fast until the backoff ends, and the renewal loop is nudged.
func (u *remoteUnit) reconnect(agentID string, dead tunnel) error {
	for {
		u.mu.Lock()
		if u.closed {
			u.mu.Unlock()
			return errUnitClosed
		}
		if u.tunnels[agentID] != dead {
			u.mu.Unlock()
			return nil // replaced meanwhile, by another connection or a renewal
		}
		l := u.linkFor(agentID)
		if done := l.redial; done != nil {
			u.mu.Unlock()
			<-done
			continue
		}
		if l.err != nil && u.wallClock().Before(l.retryAt) {
			err := l.err
			u.mu.Unlock()
			return err
		}
		done := make(chan struct{})
		l.redial = done
		announce := !l.down
		l.down = true
		endpoint := u.agents[agentID]
		u.mu.Unlock()

		if announce {
			fmt.Fprintf(u.out, "  ! lost the connection to the remote-agent serving %s, reconnecting\n", agentID)
		}
		err := u.redial(agentID, dead, endpoint)
		close(done)
		return err
	}
}

// redial dials agentID's endpoint again and swaps the new tunnel in for dead, unless a
// renewal replaced dead first or the session ended meanwhile.
func (u *remoteUnit) redial(agentID string, dead tunnel, endpoint remoteconnect.AgentEndpoint) error {
	ctx, cancel := context.WithTimeout(u.ctx, reconnectTimeout)
	tn, err := u.dial(ctx, endpoint, u.cap)
	cancel()

	u.mu.Lock()
	// Cleared together with recording the outcome, so a caller arriving in between
	// cannot start a second dial.
	u.linkFor(agentID).redial = nil
	switch {
	case err != nil && u.ctx.Err() != nil:
		u.mu.Unlock()
		return errUnitClosed
	case u.closed || u.tunnels[agentID] != dead:
		// Whatever this dial's outcome, the tunnel it was replacing is gone.
		u.mu.Unlock()
		if err == nil {
			_ = tn.Close()
		}
		return nil
	case err != nil:
		u.redialFailed(agentID, err)
		failure := u.links[agentID].err
		u.mu.Unlock()
		// A renewal re-provisions an agent that was removed and redials it.
		u.nudge()
		return failure
	}
	u.tunnels[agentID] = tn
	u.linkFor(agentID).recovered()
	u.mu.Unlock()

	_ = dead.Close()
	fmt.Fprintf(u.out, "  reconnected to the remote-agent serving %s\n", agentID)
	return nil
}

// redialFailed records a failed attempt to replace agentID's lost tunnel. Connections fail
// with it until the backoff ends. Only the first failure of an outage is printed. The
// caller must hold the write lock.
func (u *remoteUnit) redialFailed(agentID string, err error) {
	l := u.linkFor(agentID)
	l.down = true
	l.failures++
	l.err = &tunnelDownError{agentID: agentID, err: err}
	l.retryAt = u.wallClock().Add(reconnectWait(l.failures))
	if l.failures == 1 {
		fmt.Fprintf(u.out, "  ! %v; retrying\n", l.err)
	}
}

// reconnectWait is how long connections fail fast after the given number of failed
// redials.
func reconnectWait(failures int) time.Duration {
	wait := reconnectBackoff
	for i := 1; i < failures && wait < maxRenewRetryInterval; i++ {
		wait *= 2
	}
	return min(wait, maxRenewRetryInterval)
}

// lost reports whether agentID has no working tunnel. The caller must hold the lock.
func (u *remoteUnit) lost(agentID string) bool {
	tn := u.tunnels[agentID]
	return tn == nil || tn.IsClosed()
}

// close ends the unit with its session: a redial still running is abandoned, none
// starts after it, and every tunnel the unit holds is closed.
func (u *remoteUnit) close() {
	u.mu.Lock()
	u.closed = true
	tunnels := make([]tunnel, 0, len(u.tunnels)+len(u.retired))
	for _, tn := range u.tunnels {
		if tn != nil {
			tunnels = append(tunnels, tn)
		}
	}
	tunnels = append(tunnels, u.retired...)
	u.mu.Unlock()

	if u.cancel != nil {
		u.cancel()
	}
	for _, tn := range tunnels {
		_ = tn.Close()
	}
}
