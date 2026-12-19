// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/openriti-platform/openriti/internal/occ/cmdutil"
)

func TestRunSessionCommandExitCodes(t *testing.T) {
	tests := []struct {
		name     string
		script   string
		env      []string
		wantCode int
	}{
		{name: "success", script: "exit 0"},
		{name: "exit status", script: "exit 7", wantCode: 7},
		{name: "killed by signal", script: "kill -KILL $$", wantCode: 128 + 9},
		{name: "gets the session env", script: `test "$DB_HOST" = 127.0.0.1`, env: []string{"DB_HOST=127.0.0.1"}},
		{name: "only the session env", script: `test -z "$DB_HOST"`, env: []string{"OTHER=1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := runSessionCommand(context.Background(), []string{"/bin/sh", "-c", tt.script}, tt.env)
			if got := exitCodeOf(t, err); got != tt.wantCode {
				t.Errorf("exit code = %d, want %d", got, tt.wantCode)
			}
		})
	}
}

func TestRunSessionCommandNotFound(t *testing.T) {
	err := runSessionCommand(context.Background(), []string{"occ-no-such-command"}, nil)
	var exitErr *cmdutil.ExitCodeError
	if err == nil || errors.As(err, &exitErr) {
		t.Fatalf("err = %v, want a start error", err)
	}
}

func TestRunSessionCommandForwardsStop(t *testing.T) {
	tests := []struct {
		name     string
		onTerm   string
		wantCode int
	}{
		{name: "exits non-zero on SIGTERM", onTerm: "exit 42", wantCode: 42},
		// Run reports the context error here, which must not override the clean exit.
		{name: "exits cleanly on SIGTERM", onTerm: "exit 0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ready := filepath.Join(t.TempDir(), "ready")
			script := `trap '` + tt.onTerm + `' TERM; : > "$READY"; while :; do sleep 0.05 & wait; done`

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- runSessionCommand(ctx, []string{"/bin/sh", "-c", script}, []string{"READY=" + ready})
			}()
			waitForFile(t, ready)
			cancel()

			select {
			case err := <-done:
				if got := exitCodeOf(t, err); got != tt.wantCode {
					t.Errorf("exit code = %d, want %d", got, tt.wantCode)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("command did not stop after SIGTERM")
			}
		})
	}
}

func TestRunSessionCommandStopsLeftovers(t *testing.T) {
	dir := t.TempDir()
	ready, stopped := filepath.Join(dir, "ready"), filepath.Join(dir, "stopped")
	// The background job traps SIGTERM before the command exits, and writes its marker
	// only after a slow shutdown, so the marker proves the cleanup reached it and was
	// waited for.
	script := `( trap 'sleep 0.2; : > "$STOPPED"; exit 0' TERM; : > "$READY"; while :; do sleep 0.05 & wait; done ) &
while [ ! -e "$READY" ]; do sleep 0.01; done`
	err := runSessionCommand(context.Background(), []string{"/bin/sh", "-c", script},
		[]string{"READY=" + ready, "STOPPED=" + stopped})
	if err != nil {
		t.Fatalf("runSessionCommand: %v", err)
	}
	if _, err := os.Stat(stopped); err != nil {
		t.Fatalf("returned before the leftover finished stopping: %v", err)
	}
}

func TestRunSessionCommandKillsGroupAfterGrace(t *testing.T) {
	const grace = 300 * time.Millisecond
	// The command and the worker it starts both ignore SIGTERM. The worker's PID is
	// published once it is running.
	worker := `trap '' TERM; ( while :; do sleep 0.05; done ) & echo $! > "$PIDFILE.tmp"; mv "$PIDFILE.tmp" "$PIDFILE"; `
	tests := []struct {
		name     string
		script   string
		cancel   bool
		wantCode int
	}{
		{name: "after occ is asked to stop", script: worker + `while :; do sleep 0.05; done`, cancel: true, wantCode: 128 + 9},
		{name: "after the command exits", script: worker + `exit 3`, wantCode: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "worker.pid")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- runCommandInGroup(ctx, []string{"/bin/sh", "-c", tt.script}, []string{"PIDFILE=" + pidFile}, grace)
			}()
			waitForFile(t, pidFile)
			if tt.cancel {
				cancel()
			}

			select {
			case err := <-done:
				if got := exitCodeOf(t, err); got != tt.wantCode {
					t.Errorf("exit code = %d, want %d", got, tt.wantCode)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("command did not stop")
			}
			waitForExit(t, readPID(t, pidFile))
		})
	}
}

func readPID(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatalf("pid file %s: %v", path, err)
	}
	return pid
}

// waitForExit waits for pid to be gone, allowing for the moment an orphan stays a
// zombie before init reaps it.
func waitForExit(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatalf("process %d is still running", pid)
}

func exitCodeOf(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var exitErr *cmdutil.ExitCodeError
	if !errors.As(err, &exitErr) {
		t.Fatalf("err = %v, want nil or *cmdutil.ExitCodeError", err)
	}
	return exitErr.Code
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s never appeared", path)
}
