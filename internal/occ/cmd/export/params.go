// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package export

import (
	"fmt"
	"strings"

	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
)

// Params specifies the destination of the export directory tree.
type Params struct {
	OutputDir string
	// AllReleases includes the complete release history.
	AllReleases bool
	MultiRepo   bool
	MonoRepo    bool
}

func (p Params) validate() error {
	if strings.TrimSpace(p.OutputDir) == "" {
		return fmt.Errorf("output directory is required (use -o or --output)")
	}
	if p.MultiRepo && p.MonoRepo {
		return fmt.Errorf("--multi-repo and --mono-repo cannot be used together")
	}
	return nil
}

// getPageParams supplies the page limit and optional cursor.
func getPageParams(limit int, cursor string) (*gen.LimitParam, *gen.CursorParam) {
	if cursor == "" {
		return &limit, nil
	}
	return &limit, &cursor
}
