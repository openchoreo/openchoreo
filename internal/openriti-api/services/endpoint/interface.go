// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package endpoint

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the endpoint service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design.
type Service interface {
	CreateEndpoint(ctx context.Context, namespaceName string, endpoint *openritiv1alpha1.Endpoint) (*openritiv1alpha1.Endpoint, error)
	UpdateEndpoint(ctx context.Context, namespaceName string, endpoint *openritiv1alpha1.Endpoint) (*openritiv1alpha1.Endpoint, error)
	ListEndpoints(ctx context.Context, namespaceName, projectName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.Endpoint], error)
	GetEndpoint(ctx context.Context, namespaceName, endpointName string) (*openritiv1alpha1.Endpoint, error)
	DeleteEndpoint(ctx context.Context, namespaceName, endpointName string) error
}
