// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package cmdutil

import "fmt"

// ExitCodeError asks occ to exit with Code without printing an error, for a command
// whose outcome is another process's exit status.
type ExitCodeError struct {
	Code int
}

func (e *ExitCodeError) Error() string {
	return fmt.Sprintf("exit status %d", e.Code)
}
