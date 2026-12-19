// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clusterdataplane

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the cluster data plane service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design.
type Service interface {
	ListClusterDataPlanes(ctx context.Context, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ClusterDataPlane], error)
	GetClusterDataPlane(ctx context.Context, name string) (*openritiv1alpha1.ClusterDataPlane, error)
	CreateClusterDataPlane(ctx context.Context, cdp *openritiv1alpha1.ClusterDataPlane) (*openritiv1alpha1.ClusterDataPlane, error)
	UpdateClusterDataPlane(ctx context.Context, cdp *openritiv1alpha1.ClusterDataPlane) (*openritiv1alpha1.ClusterDataPlane, error)
	DeleteClusterDataPlane(ctx context.Context, name string) error
}
