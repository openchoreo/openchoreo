// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package endpointrelease

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the endpoint release service interface.
type Service interface {
	ListEndpointReleases(ctx context.Context, namespaceName, endpointName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.EndpointRelease], error)
	GetEndpointRelease(ctx context.Context, namespaceName, endpointReleaseName string) (*openritiv1alpha1.EndpointRelease, error)
	DeleteEndpointRelease(ctx context.Context, namespaceName, endpointReleaseName string) error
}
