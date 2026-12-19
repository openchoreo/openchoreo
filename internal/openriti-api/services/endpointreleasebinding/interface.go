// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package endpointreleasebinding

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the endpoint release binding service interface.
type Service interface {
	CreateEndpointReleaseBinding(ctx context.Context, namespaceName string, rb *openritiv1alpha1.EndpointReleaseBinding) (*openritiv1alpha1.EndpointReleaseBinding, error)
	UpdateEndpointReleaseBinding(ctx context.Context, namespaceName string, rb *openritiv1alpha1.EndpointReleaseBinding) (*openritiv1alpha1.EndpointReleaseBinding, error)
	ListEndpointReleaseBindings(ctx context.Context, namespaceName, endpointName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.EndpointReleaseBinding], error)
	GetEndpointReleaseBinding(ctx context.Context, namespaceName, endpointReleaseBindingName string) (*openritiv1alpha1.EndpointReleaseBinding, error)
	DeleteEndpointReleaseBinding(ctx context.Context, namespaceName, endpointReleaseBindingName string) error
}
