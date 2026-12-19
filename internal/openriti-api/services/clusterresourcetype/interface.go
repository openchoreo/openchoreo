// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clusterresourcetype

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the cluster resource type service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design.
type Service interface {
	CreateClusterResourceType(ctx context.Context, crt *openritiv1alpha1.ClusterResourceType) (*openritiv1alpha1.ClusterResourceType, error)
	UpdateClusterResourceType(ctx context.Context, crt *openritiv1alpha1.ClusterResourceType) (*openritiv1alpha1.ClusterResourceType, error)
	ListClusterResourceTypes(ctx context.Context, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ClusterResourceType], error)
	GetClusterResourceType(ctx context.Context, crtName string) (*openritiv1alpha1.ClusterResourceType, error)
	DeleteClusterResourceType(ctx context.Context, crtName string) error
	GetClusterResourceTypeSchema(ctx context.Context, crtName string) (map[string]any, error)
}
