// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package resourcetype

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the resource type service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design.
type Service interface {
	CreateResourceType(ctx context.Context, namespaceName string, rt *openritiv1alpha1.ResourceType) (*openritiv1alpha1.ResourceType, error)
	UpdateResourceType(ctx context.Context, namespaceName string, rt *openritiv1alpha1.ResourceType) (*openritiv1alpha1.ResourceType, error)
	ListResourceTypes(ctx context.Context, namespaceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ResourceType], error)
	GetResourceType(ctx context.Context, namespaceName, rtName string) (*openritiv1alpha1.ResourceType, error)
	DeleteResourceType(ctx context.Context, namespaceName, rtName string) error
	GetResourceTypeSchema(ctx context.Context, namespaceName, rtName string) (map[string]any, error)
}
