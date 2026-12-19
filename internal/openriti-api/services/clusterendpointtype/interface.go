// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clusterendpointtype

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the cluster endpoint type service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design.
type Service interface {
	CreateClusterEndpointType(ctx context.Context, crt *openritiv1alpha1.ClusterEndpointType) (*openritiv1alpha1.ClusterEndpointType, error)
	UpdateClusterEndpointType(ctx context.Context, crt *openritiv1alpha1.ClusterEndpointType) (*openritiv1alpha1.ClusterEndpointType, error)
	ListClusterEndpointTypes(ctx context.Context, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ClusterEndpointType], error)
	GetClusterEndpointType(ctx context.Context, cetName string) (*openritiv1alpha1.ClusterEndpointType, error)
	DeleteClusterEndpointType(ctx context.Context, cetName string) error
	GetClusterEndpointTypeSchema(ctx context.Context, cetName string) (map[string]any, error)
}
