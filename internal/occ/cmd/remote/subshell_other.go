// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package remote

import (
	"os"
	"os/exec"
	"time"
)

// setSubshellProcessGroup is a no-op on platforms without POSIX process groups.
func setSubshellProcessGroup(_ *exec.Cmd) {}

// restoreTerminalForeground is a no-op on platforms without POSIX job control.
func restoreTerminalForeground() {}

// terminateProcessGroup kills the command; there is no SIGTERM to forward here.
func terminateProcessGroup(cmd *exec.Cmd) error {
	return cmd.Process.Kill()
}

// awaitProcessGroup is a no-op on platforms without POSIX process groups.
func awaitProcessGroup(_ *exec.Cmd, _ time.Time) {}

// processExitCode is the exit code of a finished process.
func processExitCode(ps *os.ProcessState) int {
	return ps.ExitCode()
}
