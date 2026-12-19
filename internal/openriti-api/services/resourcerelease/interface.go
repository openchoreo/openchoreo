// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package resourcerelease

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the resource release service interface.
type Service interface {
	ListResourceReleases(ctx context.Context, namespaceName, resourceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ResourceRelease], error)
	GetResourceRelease(ctx context.Context, namespaceName, resourceReleaseName string) (*openritiv1alpha1.ResourceRelease, error)
	CreateResourceRelease(ctx context.Context, namespaceName string, rr *openritiv1alpha1.ResourceRelease) (*openritiv1alpha1.ResourceRelease, error)
	DeleteResourceRelease(ctx context.Context, namespaceName, resourceReleaseName string) error
}
