// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package remote

import (
	"context"
	"os"
	"os/exec"
	"time"

	"github.com/openriti-platform/openriti/internal/occ/cmdutil"
)

// commandStopGrace is how long the command's process group gets to exit after SIGTERM,
// before what is left of it is killed.
const commandStopGrace = 10 * time.Second

// runSessionCommand runs argv in place of the subshell, with env and occ's stdio. It is
// started in its own process group, the terminal's foreground group when there is one, so
// keyboard input and Ctrl-C reach it rather than occ. Canceling ctx (occ was asked to
// stop) sends SIGTERM to that group. Once the command exits, whatever it left running in
// the group gets SIGTERM too, since the tunnels close with the session. Anything still in
// the group commandStopGrace after its SIGTERM is killed, and occ waits for that before
// returning. A non-zero exit comes back as a cmdutil.ExitCodeError carrying the command's
// code.
func runSessionCommand(ctx context.Context, argv, env []string) error {
	return runCommandInGroup(ctx, argv, env, commandStopGrace)
}

func runCommandInGroup(ctx context.Context, argv, env []string, grace time.Duration) error {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // argv is the user's own command line
	cmd.Env = env
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	setSubshellProcessGroup(cmd)
	// Cancel runs before Run returns, so killAt is safe to read after it.
	var killAt time.Time
	cmd.Cancel = func() error {
		killAt = time.Now().Add(grace)
		return terminateProcessGroup(cmd)
	}
	cmd.WaitDelay = grace
	err := cmd.Run()
	if cmd.Process != nil {
		if killAt.IsZero() {
			// Usually an empty group by now, and the error says so.
			_ = terminateProcessGroup(cmd)
			killAt = time.Now().Add(grace)
		}
		awaitProcessGroup(cmd, killAt)
	}
	restoreTerminalForeground()
	// Judge by the exit status rather than err: a command that exits 0 after a forwarded
	// SIGTERM makes Run return the context error.
	if cmd.ProcessState == nil {
		return err
	}
	if code := processExitCode(cmd.ProcessState); code != 0 {
		return &cmdutil.ExitCodeError{Code: code}
	}
	return nil
}
