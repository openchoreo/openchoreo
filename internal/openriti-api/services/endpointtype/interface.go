// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package endpointtype

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the endpoint type service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design.
type Service interface {
	CreateEndpointType(ctx context.Context, namespaceName string, rt *openritiv1alpha1.EndpointType) (*openritiv1alpha1.EndpointType, error)
	UpdateEndpointType(ctx context.Context, namespaceName string, rt *openritiv1alpha1.EndpointType) (*openritiv1alpha1.EndpointType, error)
	ListEndpointTypes(ctx context.Context, namespaceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.EndpointType], error)
	GetEndpointType(ctx context.Context, namespaceName, etName string) (*openritiv1alpha1.EndpointType, error)
	DeleteEndpointType(ctx context.Context, namespaceName, etName string) error
	GetEndpointTypeSchema(ctx context.Context, namespaceName, etName string) (map[string]any, error)
}
