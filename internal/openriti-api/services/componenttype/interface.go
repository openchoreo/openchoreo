// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package componenttype

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the component type service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design (discussion #1716).
type Service interface {
	CreateComponentType(ctx context.Context, namespaceName string, ct *openritiv1alpha1.ComponentType) (*openritiv1alpha1.ComponentType, error)
	UpdateComponentType(ctx context.Context, namespaceName string, ct *openritiv1alpha1.ComponentType) (*openritiv1alpha1.ComponentType, error)
	ListComponentTypes(ctx context.Context, namespaceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ComponentType], error)
	GetComponentType(ctx context.Context, namespaceName, ctName string) (*openritiv1alpha1.ComponentType, error)
	DeleteComponentType(ctx context.Context, namespaceName, ctName string) error
	GetComponentTypeSchema(ctx context.Context, namespaceName, ctName string) (map[string]any, error)
}
