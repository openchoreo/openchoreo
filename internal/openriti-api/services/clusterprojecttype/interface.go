// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clusterprojecttype

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the cluster project type service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design.
type Service interface {
	CreateClusterProjectType(ctx context.Context, cpt *openritiv1alpha1.ClusterProjectType) (*openritiv1alpha1.ClusterProjectType, error)
	UpdateClusterProjectType(ctx context.Context, cpt *openritiv1alpha1.ClusterProjectType) (*openritiv1alpha1.ClusterProjectType, error)
	ListClusterProjectTypes(ctx context.Context, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ClusterProjectType], error)
	GetClusterProjectType(ctx context.Context, cptName string) (*openritiv1alpha1.ClusterProjectType, error)
	DeleteClusterProjectType(ctx context.Context, cptName string) error
	GetClusterProjectTypeSchema(ctx context.Context, cptName string) (map[string]any, error)
}
