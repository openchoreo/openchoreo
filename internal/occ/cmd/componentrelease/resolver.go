// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package componentrelease

import (
	"path/filepath"

	"github.com/openriti-platform/openriti/internal/occ/fsmode"
	"github.com/openriti-platform/openriti/internal/occ/fsmode/output"
)

// buildOutputDirResolver creates an OutputDirResolverFunc that resolves output directories
// for component releases using the filesystem index. This is used when no release-config.yaml
// is present, allowing --all and --project operations to infer output directories.
//
// Resolution priority:
//  1. If existing releases exist for the component in the index, use the same directory.
//  2. Otherwise, use a "releases/" directory alongside the component file.
func buildOutputDirResolver(fsIndex *fsmode.Index, namespace string) output.OutputDirResolverFunc {
	return func(projectName, componentName string) string {
		// Priority 1: Use directory of existing releases of any of the component's lines
		for _, entry := range fsIndex.ListReleases() {
			owner := fsmode.ExtractOwnerRef(entry)
			if owner != nil && owner.ProjectName == projectName && owner.ComponentName == componentName {
				return filepath.Dir(entry.FilePath)
			}
		}

		// Priority 2: Use "releases/" next to the component file
		compEntry, ok := fsIndex.GetComponent(namespace, componentName)
		if !ok {
			return "" // fall through to hardcoded default
		}

		return filepath.Join(filepath.Dir(compEntry.FilePath), "releases")
	}
}
