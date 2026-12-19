// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package projectreleasebinding

import (
	"context"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services/bindingrevision"
)

// Service defines the project release binding service interface.
type Service interface {
	CreateProjectReleaseBinding(ctx context.Context, namespaceName string, rb *openchoreov1alpha1.ProjectReleaseBinding) (*openchoreov1alpha1.ProjectReleaseBinding, error)
	UpdateProjectReleaseBinding(ctx context.Context, namespaceName string, rb *openchoreov1alpha1.ProjectReleaseBinding) (*openchoreov1alpha1.ProjectReleaseBinding, error)
	ListProjectReleaseBindings(ctx context.Context, namespaceName, projectName string, opts services.ListOptions) (*services.ListResult[openchoreov1alpha1.ProjectReleaseBinding], error)
	GetProjectReleaseBinding(ctx context.Context, namespaceName, projectReleaseBindingName string) (*openchoreov1alpha1.ProjectReleaseBinding, error)
	DeleteProjectReleaseBinding(ctx context.Context, namespaceName, projectReleaseBindingName string) error

	ListProjectReleaseBindingRevisions(ctx context.Context, namespaceName, projectName, environment, binding string, opts services.ListOptions) (*services.ListResult[openchoreov1alpha1.ProjectReleaseBindingRevision], error)
	GetProjectReleaseBindingRevision(ctx context.Context, namespaceName, revisionName string) (*openchoreov1alpha1.ProjectReleaseBindingRevision, error)
	RollbackProjectReleaseBinding(ctx context.Context, namespaceName, bindingName string, req bindingrevision.RollbackRequest) (*bindingrevision.RollbackResult, error)
	DeleteProjectReleaseBindingRevision(ctx context.Context, namespaceName, revisionName string, req bindingrevision.DeleteRequest) (*bindingrevision.DeleteResult, error)
}
