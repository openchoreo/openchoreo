// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clustertrait

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the cluster trait service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design.
type Service interface {
	CreateClusterTrait(ctx context.Context, ct *openritiv1alpha1.ClusterTrait) (*openritiv1alpha1.ClusterTrait, error)
	UpdateClusterTrait(ctx context.Context, ct *openritiv1alpha1.ClusterTrait) (*openritiv1alpha1.ClusterTrait, error)
	ListClusterTraits(ctx context.Context, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ClusterTrait], error)
	GetClusterTrait(ctx context.Context, clusterTraitName string) (*openritiv1alpha1.ClusterTrait, error)
	DeleteClusterTrait(ctx context.Context, clusterTraitName string) error
	GetClusterTraitSchema(ctx context.Context, clusterTraitName string) (map[string]any, error)
}
