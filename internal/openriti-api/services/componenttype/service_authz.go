// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package componenttype

import (
	"context"
	"log/slog"

	"sigs.k8s.io/controller-runtime/pkg/client"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	authz "github.com/openriti-platform/openriti/internal/authz/core"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

const (
	resourceTypeComponentType = "componenttype"
)

// componentTypeServiceWithAuthz wraps a Service and adds authorization checks.
// Handlers should use this. Other services should use the unwrapped Service directly.
type componentTypeServiceWithAuthz struct {
	internal Service
	authz    *services.AuthzChecker
}

var _ Service = (*componentTypeServiceWithAuthz)(nil)

// NewServiceWithAuthz creates a component type service with authorization checks.
func NewServiceWithAuthz(k8sClient client.Client, authzPDP authz.PDP, logger *slog.Logger) Service {
	return &componentTypeServiceWithAuthz{
		internal: NewService(k8sClient, logger),
		authz:    services.NewAuthzChecker(authzPDP, logger),
	}
}

func (s *componentTypeServiceWithAuthz) CreateComponentType(ctx context.Context, namespaceName string, ct *openritiv1alpha1.ComponentType) (*openritiv1alpha1.ComponentType, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionCreateComponentType,
		ResourceType: resourceTypeComponentType,
		ResourceID:   ct.Name,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return nil, err
	}
	return s.internal.CreateComponentType(ctx, namespaceName, ct)
}

func (s *componentTypeServiceWithAuthz) UpdateComponentType(ctx context.Context, namespaceName string, ct *openritiv1alpha1.ComponentType) (*openritiv1alpha1.ComponentType, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionUpdateComponentType,
		ResourceType: resourceTypeComponentType,
		ResourceID:   ct.Name,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return nil, err
	}
	return s.internal.UpdateComponentType(ctx, namespaceName, ct)
}

func (s *componentTypeServiceWithAuthz) ListComponentTypes(ctx context.Context, namespaceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ComponentType], error) {
	return services.FilteredList(ctx, opts, s.authz,
		func(ctx context.Context, pageOpts services.ListOptions) (*services.ListResult[openritiv1alpha1.ComponentType], error) {
			return s.internal.ListComponentTypes(ctx, namespaceName, pageOpts)
		},
		func(ct openritiv1alpha1.ComponentType) services.CheckRequest {
			return services.CheckRequest{
				Action:       authz.ActionViewComponentType,
				ResourceType: resourceTypeComponentType,
				ResourceID:   ct.Name,
				Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
			}
		},
	)
}

func (s *componentTypeServiceWithAuthz) GetComponentType(ctx context.Context, namespaceName, ctName string) (*openritiv1alpha1.ComponentType, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionViewComponentType,
		ResourceType: resourceTypeComponentType,
		ResourceID:   ctName,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return nil, err
	}
	return s.internal.GetComponentType(ctx, namespaceName, ctName)
}

func (s *componentTypeServiceWithAuthz) DeleteComponentType(ctx context.Context, namespaceName, ctName string) error {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionDeleteComponentType,
		ResourceType: resourceTypeComponentType,
		ResourceID:   ctName,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return err
	}
	return s.internal.DeleteComponentType(ctx, namespaceName, ctName)
}

func (s *componentTypeServiceWithAuthz) GetComponentTypeSchema(ctx context.Context, namespaceName, ctName string) (map[string]any, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionViewComponentType,
		ResourceType: resourceTypeComponentType,
		ResourceID:   ctName,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return nil, err
	}
	return s.internal.GetComponentTypeSchema(ctx, namespaceName, ctName)
}
