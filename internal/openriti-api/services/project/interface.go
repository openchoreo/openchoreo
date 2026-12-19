// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package project

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the project service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design (discussion #1716).
type Service interface {
	CreateProject(ctx context.Context, namespaceName string, project *openritiv1alpha1.Project) (*openritiv1alpha1.Project, error)
	UpdateProject(ctx context.Context, namespaceName string, project *openritiv1alpha1.Project) (*openritiv1alpha1.Project, error)
	ListProjects(ctx context.Context, namespaceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.Project], error)
	GetProject(ctx context.Context, namespaceName, projectName string) (*openritiv1alpha1.Project, error)
	DeleteProject(ctx context.Context, namespaceName, projectName string) error
}
