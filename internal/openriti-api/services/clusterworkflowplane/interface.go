// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clusterworkflowplane

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the cluster workflow plane service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design.
type Service interface {
	ListClusterWorkflowPlanes(ctx context.Context, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ClusterWorkflowPlane], error)
	GetClusterWorkflowPlane(ctx context.Context, clusterWorkflowPlaneName string) (*openritiv1alpha1.ClusterWorkflowPlane, error)
	CreateClusterWorkflowPlane(ctx context.Context, cwp *openritiv1alpha1.ClusterWorkflowPlane) (*openritiv1alpha1.ClusterWorkflowPlane, error)
	UpdateClusterWorkflowPlane(ctx context.Context, cwp *openritiv1alpha1.ClusterWorkflowPlane) (*openritiv1alpha1.ClusterWorkflowPlane, error)
	DeleteClusterWorkflowPlane(ctx context.Context, clusterWorkflowPlaneName string) error
}
