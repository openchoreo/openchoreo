// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package remote

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// statusVersion is bumped when a field of statusDoc changes meaning. Adding a field does
// not bump it.
const statusVersion = 1

// statusInterval is how often the status file is brought up to date. Much of the state
// changes without an event occ could report, such as a tunnel's connection closing or a
// token expiring, so it is polled.
const statusInterval = time.Second

// The session's states: starting until every workload has been tried, then ready, or
// degraded while any workload, renewal or tunnel is not well.
const (
	sessionStarting = "starting"
	sessionReady    = "ready"
	sessionDegraded = "degraded"
)

// The renewal loop's states.
const (
	renewalScheduled = "scheduled"
	renewalRetrying  = "retrying"
	renewalStopped   = "stopped"
)

// The tunnel states: how a new connection to the listener fares.
const (
	tunnelUp = "up"
	// tunnelDisconnected is a tunnel whose connection to the remote-agent closed. The next
	// connection or renewal reconnects it.
	tunnelDisconnected = "disconnected"
	// tunnelReconnecting is a reconnect that is running, or that failed and is retried.
	tunnelReconnecting = "reconnecting"
	tunnelExpired      = "expired"
	tunnelRevoked      = "revoked"
)

// statusDoc is the JSON form of --status-file.
type statusDoc struct {
	Generator string `json:"generator"`
	Version   int    `json:"version"`
	// PID is occ's process ID. A file whose process is gone was left behind by a crash.
	PID         int    `json:"pid"`
	Environment string `json:"environment"`
	State       string `json:"state"`
	// UpdatedAt is when the content last changed.
	UpdatedAt time.Time        `json:"updatedAt"`
	Workloads []workloadStatus `json:"workloads"`
}

// workloadStatus is one workload of the session.
type workloadStatus struct {
	Project   string `json:"project"`
	Component string `json:"component"`
	Path      string `json:"path"`
	// Error is why the workload could not be connected. Its dependencies are missing
	// from the session.
	Error string `json:"error,omitempty"`
	// ExpiresAt is when the workload's tunnels stop accepting new connections unless a
	// renewal extends the session first.
	ExpiresAt *time.Time     `json:"expiresAt,omitempty"`
	Renewal   *renewalStatus `json:"renewal,omitempty"`
	Tunnels   []tunnelStatus `json:"tunnels"`
}

// renewalStatus is where a workload's renewal loop stands.
type renewalStatus struct {
	State string `json:"state"`
	// NextAt is the latest the next renewal starts. A lost tunnel or a lapsing token can
	// start it sooner.
	NextAt *time.Time `json:"nextAt,omitempty"`
	Error  string     `json:"error,omitempty"`
}

// tunnelStatus is one local listener.
type tunnelStatus struct {
	Key   string `json:"key"`
	Host  string `json:"host"`
	Port  int    `json:"port"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// renewalState is the renewal loop's latest outcome.
type renewalState struct {
	state  string
	nextAt time.Time
	err    string
}

// startingStatus is the status written before any workload is connected.
func startingStatus(p ConnectParams) statusDoc {
	return statusDoc{
		Generator:   envFileGenerator,
		Version:     statusVersion,
		PID:         os.Getpid(),
		Environment: p.Environment,
		State:       sessionStarting,
		Workloads:   []workloadStatus{},
	}
}

// statusDoc reports the connected session as of now.
func (s *session) statusDoc(p ConnectParams, now time.Time) statusDoc {
	doc := startingStatus(p)
	doc.State = sessionReady
	host := p.advertiseHost()
	for _, w := range s.workloads {
		ws := workloadStatus{
			Project: w.id.project, Component: w.id.ref(), Path: w.path, Tunnels: []tunnelStatus{},
		}
		if w.err != nil {
			ws.Error = w.err.Error()
			doc.State = sessionDegraded
		}
		if w.unit != nil {
			if !w.unit.statusInto(&ws, s.targetsOf(w.unit), host, now) {
				doc.State = sessionDegraded
			}
		}
		doc.Workloads = append(doc.Workloads, ws)
	}
	return doc
}

// targetsOf returns the listeners serving u, sorted by key.
func (s *session) targetsOf(u *remoteUnit) []openTarget {
	var out []openTarget
	for _, t := range s.targets {
		if t.unit == u {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b openTarget) int { return strings.Compare(a.key, b.key) })
	return out
}

// statusInto fills in ws's renewal and its tunnels as of now, and reports whether all of
// them are well. A unit with no listeners renews nothing and has nothing to report.
func (u *remoteUnit) statusInto(ws *workloadStatus, targets []openTarget, host string, now time.Time) bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	if len(u.bound) == 0 {
		return true
	}
	well := true
	if !u.expiry.IsZero() {
		exp := u.expiry.UTC().Truncate(time.Second)
		ws.ExpiresAt = &exp
	}
	r := u.renewal
	if r.state == "" {
		r.state = renewalScheduled // the loop has not recorded its first wait yet
	}
	ws.Renewal = &renewalStatus{State: r.state, Error: r.err}
	if !r.nextAt.IsZero() {
		next := r.nextAt.UTC().Truncate(time.Second)
		ws.Renewal.NextAt = &next
	}
	if r.state != renewalScheduled {
		well = false
	}
	expired := !u.expiry.IsZero() && !now.Before(u.expiry)
	for _, t := range targets {
		ts := u.tunnelStatus(t.key, expired)
		ts.Key, ts.Host, ts.Port = t.key, host, t.port
		if ts.State != tunnelUp {
			well = false
		}
		ws.Tunnels = append(ws.Tunnels, ts)
	}
	return well
}

// tunnelStatus reports how a new connection to key fares. The caller must hold the lock.
func (u *remoteUnit) tunnelStatus(key string, expired bool) tunnelStatus {
	agentID, live := u.live[key]
	switch {
	case !live:
		return tunnelStatus{State: tunnelRevoked, Error: errRevoked.Error()}
	case expired:
		return tunnelStatus{State: tunnelExpired, Error: "the session expired"}
	}
	if l := u.links[agentID]; l != nil {
		if l.err != nil {
			return tunnelStatus{State: tunnelReconnecting, Error: l.err.Error()}
		}
		if l.redial != nil {
			return tunnelStatus{State: tunnelReconnecting}
		}
	}
	if u.lost(agentID) {
		return tunnelStatus{State: tunnelDisconnected}
	}
	return tunnelStatus{State: tunnelUp}
}

// statusFile is a session's --status-file.
type statusFile struct {
	path string
	out  io.Writer

	mu sync.Mutex
	// written is the file last written, for remove.
	written os.FileInfo
	// last is the content last written, without its time, so an unchanged state is not
	// written again.
	last   []byte
	warned bool
}

// update writes doc unless its content is what was last written.
func (f *statusFile) update(doc statusDoc, now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	doc.UpdatedAt = time.Time{}
	key, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if bytes.Equal(key, f.last) {
		return nil
	}
	doc.UpdatedAt = now.UTC().Truncate(time.Second)
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return err
	}
	written, err := writeOwnedFile(statusFileFlag, f.path, b.Bytes())
	if err != nil {
		return err
	}
	f.written, f.last = written, key
	return nil
}

// watch writes the status at once and then every interval, until the returned stop is
// called. A failed write is reported once and retried.
func (f *statusFile) watch(every time.Duration, status func(now time.Time) statusDoc) (stop func()) {
	refresh := func() {
		now := time.Now()
		err := f.update(status(now), now)
		f.mu.Lock()
		defer f.mu.Unlock()
		if err != nil && !f.warned {
			f.warned = true
			fmt.Fprintf(f.out, "  ! could not update %s: %v\n", f.path, err)
		}
	}
	refresh()
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-quit:
				return
			case <-tick.C:
				refresh()
			}
		}
	}()
	return func() {
		close(quit)
		<-done
	}
}

// remove deletes the file this session last wrote.
func (f *statusFile) remove() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.written != nil {
		removeOwnedFile(f.path, f.written)
	}
}

// samePath reports whether a and b name the same file, however they are spelled: through
// a symlinked directory, or in another case on a case-insensitive file system.
func samePath(a, b string) bool {
	if fa, err := os.Stat(a); err == nil {
		if fb, err := os.Stat(b); err == nil {
			return os.SameFile(fa, fb)
		}
	}
	// A file not written yet is named by its directory and a name the file system may
	// match in any case.
	da, errA := os.Stat(filepath.Dir(a))
	db, errB := os.Stat(filepath.Dir(b))
	if errA == nil && errB == nil {
		return os.SameFile(da, db) && strings.EqualFold(filepath.Base(a), filepath.Base(b))
	}
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return absA == absB
}
