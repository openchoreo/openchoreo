// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package projectreleasebinding

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/bindingrevision"
)

// Service defines the project release binding service interface.
type Service interface {
	CreateProjectReleaseBinding(ctx context.Context, namespaceName string, rb *openritiv1alpha1.ProjectReleaseBinding) (*openritiv1alpha1.ProjectReleaseBinding, error)
	UpdateProjectReleaseBinding(ctx context.Context, namespaceName string, rb *openritiv1alpha1.ProjectReleaseBinding) (*openritiv1alpha1.ProjectReleaseBinding, error)
	ListProjectReleaseBindings(ctx context.Context, namespaceName, projectName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ProjectReleaseBinding], error)
	GetProjectReleaseBinding(ctx context.Context, namespaceName, projectReleaseBindingName string) (*openritiv1alpha1.ProjectReleaseBinding, error)
	DeleteProjectReleaseBinding(ctx context.Context, namespaceName, projectReleaseBindingName string) error

	ListProjectReleaseBindingRevisions(ctx context.Context, namespaceName, projectName, environment, binding string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ProjectReleaseBindingRevision], error)
	GetProjectReleaseBindingRevision(ctx context.Context, namespaceName, revisionName string) (*openritiv1alpha1.ProjectReleaseBindingRevision, error)
	RollbackProjectReleaseBinding(ctx context.Context, namespaceName, bindingName string, req bindingrevision.RollbackRequest) (*bindingrevision.RollbackResult, error)
	DeleteProjectReleaseBindingRevision(ctx context.Context, namespaceName, revisionName string, req bindingrevision.DeleteRequest) (*bindingrevision.DeleteResult, error)
}
