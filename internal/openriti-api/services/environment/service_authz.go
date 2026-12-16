// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package environment

import (
	"context"
	"log/slog"

	"sigs.k8s.io/controller-runtime/pkg/client"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	authz "github.com/openriti-platform/openriti/internal/authz/core"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

const (
	resourceTypeEnvironment = "environment"
)

// environmentServiceWithAuthz wraps a Service and adds authorization checks.
// Handlers should use this. Other services should use the unwrapped Service directly.
type environmentServiceWithAuthz struct {
	internal Service
	authz    *services.AuthzChecker
}

var _ Service = (*environmentServiceWithAuthz)(nil)

// NewServiceWithAuthz creates an environment service with authorization checks.
func NewServiceWithAuthz(k8sClient client.Client, authzPDP authz.PDP, logger *slog.Logger) Service {
	return &environmentServiceWithAuthz{
		internal: NewService(k8sClient, logger),
		authz:    services.NewAuthzChecker(authzPDP, logger),
	}
}

func (s *environmentServiceWithAuthz) ListEnvironments(ctx context.Context, namespaceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.Environment], error) {
	return services.FilteredList(ctx, opts, s.authz,
		func(ctx context.Context, pageOpts services.ListOptions) (*services.ListResult[openritiv1alpha1.Environment], error) {
			return s.internal.ListEnvironments(ctx, namespaceName, pageOpts)
		},
		func(env openritiv1alpha1.Environment) services.CheckRequest {
			return services.CheckRequest{
				Action:       authz.ActionViewEnvironment,
				ResourceType: resourceTypeEnvironment,
				ResourceID:   env.Name,
				Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
			}
		},
	)
}

func (s *environmentServiceWithAuthz) GetEnvironment(ctx context.Context, namespaceName, envName string) (*openritiv1alpha1.Environment, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionViewEnvironment,
		ResourceType: resourceTypeEnvironment,
		ResourceID:   envName,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return nil, err
	}
	return s.internal.GetEnvironment(ctx, namespaceName, envName)
}

func (s *environmentServiceWithAuthz) CreateEnvironment(ctx context.Context, namespaceName string, env *openritiv1alpha1.Environment) (*openritiv1alpha1.Environment, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionCreateEnvironment,
		ResourceType: resourceTypeEnvironment,
		ResourceID:   env.Name,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return nil, err
	}
	return s.internal.CreateEnvironment(ctx, namespaceName, env)
}

// UpdateEnvironment checks authorization and delegates to the internal service.
func (s *environmentServiceWithAuthz) UpdateEnvironment(ctx context.Context, namespaceName string, env *openritiv1alpha1.Environment) (*openritiv1alpha1.Environment, error) {
	if env == nil {
		return nil, ErrEnvironmentNil
	}
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionUpdateEnvironment,
		ResourceType: resourceTypeEnvironment,
		ResourceID:   env.Name,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return nil, err
	}
	return s.internal.UpdateEnvironment(ctx, namespaceName, env)
}

// DeleteEnvironment checks authorization and delegates to the internal service.
func (s *environmentServiceWithAuthz) DeleteEnvironment(ctx context.Context, namespaceName, envName string) error {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionDeleteEnvironment,
		ResourceType: resourceTypeEnvironment,
		ResourceID:   envName,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return err
	}
	return s.internal.DeleteEnvironment(ctx, namespaceName, envName)
}
