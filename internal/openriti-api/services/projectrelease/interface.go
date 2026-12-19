// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package projectrelease

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the project release service interface.
type Service interface {
	ListProjectReleases(ctx context.Context, namespaceName, projectName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ProjectRelease], error)
	GetProjectRelease(ctx context.Context, namespaceName, projectReleaseName string) (*openritiv1alpha1.ProjectRelease, error)
	CreateProjectRelease(ctx context.Context, namespaceName string, pr *openritiv1alpha1.ProjectRelease) (*openritiv1alpha1.ProjectRelease, error)
	DeleteProjectRelease(ctx context.Context, namespaceName, projectReleaseName string) error
}
