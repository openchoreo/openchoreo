// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package typed

import (
	"fmt"

	"github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/pkg/fsindex/index"
)

// Workload wraps v1alpha1.Workload with domain-specific helper methods
type Workload struct {
	*v1alpha1.Workload
}

// NewWorkload creates a Workload wrapper from a ResourceEntry
func NewWorkload(entry *index.ResourceEntry) (*Workload, error) {
	wl, err := FromEntry[v1alpha1.Workload](entry)
	if err != nil {
		return nil, fmt.Errorf("failed to convert to Workload: %w", err)
	}
	return &Workload{Workload: wl}, nil
}
