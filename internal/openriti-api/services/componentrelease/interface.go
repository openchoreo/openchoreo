// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package componentrelease

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the component release service interface.
type Service interface {
	ListComponentReleases(ctx context.Context, namespaceName, componentName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ComponentRelease], error)
	GetComponentRelease(ctx context.Context, namespaceName, componentReleaseName string) (*openritiv1alpha1.ComponentRelease, error)
	CreateComponentRelease(ctx context.Context, namespaceName string, cr *openritiv1alpha1.ComponentRelease) (*openritiv1alpha1.ComponentRelease, error)
	DeleteComponentRelease(ctx context.Context, namespaceName, componentReleaseName string) error
}
