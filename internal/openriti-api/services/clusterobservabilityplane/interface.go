// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clusterobservabilityplane

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the cluster observability plane service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design.
type Service interface {
	ListClusterObservabilityPlanes(ctx context.Context, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ClusterObservabilityPlane], error)
	GetClusterObservabilityPlane(ctx context.Context, clusterObservabilityPlaneName string) (*openritiv1alpha1.ClusterObservabilityPlane, error)
	CreateClusterObservabilityPlane(ctx context.Context, cop *openritiv1alpha1.ClusterObservabilityPlane) (*openritiv1alpha1.ClusterObservabilityPlane, error)
	UpdateClusterObservabilityPlane(ctx context.Context, cop *openritiv1alpha1.ClusterObservabilityPlane) (*openritiv1alpha1.ClusterObservabilityPlane, error)
	DeleteClusterObservabilityPlane(ctx context.Context, clusterObservabilityPlaneName string) error
}
