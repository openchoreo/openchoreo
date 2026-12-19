// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clustertrait

import (
	"context"
	"log/slog"

	"sigs.k8s.io/controller-runtime/pkg/client"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	authz "github.com/openriti-platform/openriti/internal/authz/core"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

const (
	resourceTypeClusterTrait = "clusterTrait"
)

// clusterTraitServiceWithAuthz wraps a Service and adds authorization checks.
// Handlers should use this. Other services should use the unwrapped Service directly.
type clusterTraitServiceWithAuthz struct {
	internal Service
	authz    *services.AuthzChecker
}

var _ Service = (*clusterTraitServiceWithAuthz)(nil)

// NewServiceWithAuthz creates a cluster trait service with authorization checks.
func NewServiceWithAuthz(k8sClient client.Client, authzPDP authz.PDP, logger *slog.Logger) Service {
	return &clusterTraitServiceWithAuthz{
		internal: NewService(k8sClient, logger),
		authz:    services.NewAuthzChecker(authzPDP, logger),
	}
}

func (s *clusterTraitServiceWithAuthz) CreateClusterTrait(ctx context.Context, ct *openritiv1alpha1.ClusterTrait) (*openritiv1alpha1.ClusterTrait, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionCreateClusterTrait,
		ResourceType: resourceTypeClusterTrait,
		ResourceID:   ct.Name,
		Hierarchy:    authz.ResourceHierarchy{},
	}); err != nil {
		return nil, err
	}
	return s.internal.CreateClusterTrait(ctx, ct)
}

func (s *clusterTraitServiceWithAuthz) UpdateClusterTrait(ctx context.Context, ct *openritiv1alpha1.ClusterTrait) (*openritiv1alpha1.ClusterTrait, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionUpdateClusterTrait,
		ResourceType: resourceTypeClusterTrait,
		ResourceID:   ct.Name,
		Hierarchy:    authz.ResourceHierarchy{},
	}); err != nil {
		return nil, err
	}
	return s.internal.UpdateClusterTrait(ctx, ct)
}

func (s *clusterTraitServiceWithAuthz) ListClusterTraits(ctx context.Context, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ClusterTrait], error) {
	return services.FilteredList(ctx, opts, s.authz,
		func(ctx context.Context, pageOpts services.ListOptions) (*services.ListResult[openritiv1alpha1.ClusterTrait], error) {
			return s.internal.ListClusterTraits(ctx, pageOpts)
		},
		func(ct openritiv1alpha1.ClusterTrait) services.CheckRequest {
			return services.CheckRequest{
				Action:       authz.ActionViewClusterTrait,
				ResourceType: resourceTypeClusterTrait,
				ResourceID:   ct.Name,
				Hierarchy:    authz.ResourceHierarchy{},
			}
		},
	)
}

// DeleteClusterTrait checks delete authorization before delegating to the internal service.
func (s *clusterTraitServiceWithAuthz) DeleteClusterTrait(ctx context.Context, clusterTraitName string) error {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionDeleteClusterTrait,
		ResourceType: resourceTypeClusterTrait,
		ResourceID:   clusterTraitName,
		Hierarchy:    authz.ResourceHierarchy{},
	}); err != nil {
		return err
	}
	return s.internal.DeleteClusterTrait(ctx, clusterTraitName)
}

func (s *clusterTraitServiceWithAuthz) GetClusterTrait(ctx context.Context, clusterTraitName string) (*openritiv1alpha1.ClusterTrait, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionViewClusterTrait,
		ResourceType: resourceTypeClusterTrait,
		ResourceID:   clusterTraitName,
		Hierarchy:    authz.ResourceHierarchy{},
	}); err != nil {
		return nil, err
	}
	return s.internal.GetClusterTrait(ctx, clusterTraitName)
}

func (s *clusterTraitServiceWithAuthz) GetClusterTraitSchema(ctx context.Context, clusterTraitName string) (map[string]any, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionViewClusterTrait,
		ResourceType: resourceTypeClusterTrait,
		ResourceID:   clusterTraitName,
		Hierarchy:    authz.ResourceHierarchy{},
	}); err != nil {
		return nil, err
	}
	return s.internal.GetClusterTraitSchema(ctx, clusterTraitName)
}
