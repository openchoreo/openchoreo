// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package projecttype

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the project type service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design.
type Service interface {
	CreateProjectType(ctx context.Context, namespaceName string, pt *openritiv1alpha1.ProjectType) (*openritiv1alpha1.ProjectType, error)
	UpdateProjectType(ctx context.Context, namespaceName string, pt *openritiv1alpha1.ProjectType) (*openritiv1alpha1.ProjectType, error)
	ListProjectTypes(ctx context.Context, namespaceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ProjectType], error)
	GetProjectType(ctx context.Context, namespaceName, ptName string) (*openritiv1alpha1.ProjectType, error)
	DeleteProjectType(ctx context.Context, namespaceName, ptName string) error
	GetProjectTypeSchema(ctx context.Context, namespaceName, ptName string) (map[string]any, error)
}
