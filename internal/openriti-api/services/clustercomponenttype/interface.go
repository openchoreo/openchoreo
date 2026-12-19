// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clustercomponenttype

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the cluster component type service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design.
type Service interface {
	CreateClusterComponentType(ctx context.Context, cct *openritiv1alpha1.ClusterComponentType) (*openritiv1alpha1.ClusterComponentType, error)
	UpdateClusterComponentType(ctx context.Context, cct *openritiv1alpha1.ClusterComponentType) (*openritiv1alpha1.ClusterComponentType, error)
	ListClusterComponentTypes(ctx context.Context, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ClusterComponentType], error)
	GetClusterComponentType(ctx context.Context, cctName string) (*openritiv1alpha1.ClusterComponentType, error)
	DeleteClusterComponentType(ctx context.Context, cctName string) error
	GetClusterComponentTypeSchema(ctx context.Context, cctName string) (map[string]any, error)
}
