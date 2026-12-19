// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package typed

import (
	"fmt"

	"github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/pkg/fsindex/index"
)

// ClusterTrait wraps v1alpha1.ClusterTrait with domain-specific helper methods
type ClusterTrait struct {
	*v1alpha1.ClusterTrait
}

// NewClusterTrait creates a ClusterTrait wrapper from a ResourceEntry
func NewClusterTrait(entry *index.ResourceEntry) (*ClusterTrait, error) {
	trait, err := FromEntry[v1alpha1.ClusterTrait](entry)
	if err != nil {
		return nil, fmt.Errorf("failed to convert to ClusterTrait: %w", err)
	}
	return &ClusterTrait{ClusterTrait: trait}, nil
}
