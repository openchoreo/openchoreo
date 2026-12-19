// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package componentrelease

import (
	"context"
	"log/slog"

	"sigs.k8s.io/controller-runtime/pkg/client"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	authz "github.com/openriti-platform/openriti/internal/authz/core"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

const (
	resourceTypeComponentRelease = "componentrelease"
)

// componentReleaseServiceWithAuthz wraps a Service and adds authorization checks.
// Handlers should use this. Other services should use the unwrapped Service directly.
type componentReleaseServiceWithAuthz struct {
	internal  Service
	k8sClient client.Client
	authz     *services.AuthzChecker
}

var _ Service = (*componentReleaseServiceWithAuthz)(nil)

// NewServiceWithAuthz creates a component release service with authorization checks.
func NewServiceWithAuthz(k8sClient client.Client, authzPDP authz.PDP, logger *slog.Logger) Service {
	return &componentReleaseServiceWithAuthz{
		internal:  NewService(k8sClient, logger),
		k8sClient: k8sClient,
		authz:     services.NewAuthzChecker(authzPDP, logger),
	}
}

func (s *componentReleaseServiceWithAuthz) ListComponentReleases(ctx context.Context, namespaceName, componentName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ComponentRelease], error) {
	return services.FilteredList(ctx, opts, s.authz,
		func(ctx context.Context, pageOpts services.ListOptions) (*services.ListResult[openritiv1alpha1.ComponentRelease], error) {
			return s.internal.ListComponentReleases(ctx, namespaceName, componentName, pageOpts)
		},
		func(cr openritiv1alpha1.ComponentRelease) services.CheckRequest {
			return services.CheckRequest{
				Action:       authz.ActionViewComponentRelease,
				ResourceType: resourceTypeComponentRelease,
				ResourceID:   cr.Name,
				Hierarchy: authz.ResourceHierarchy{
					Namespace: namespaceName,
					Project:   cr.Spec.Owner.ProjectName,
					Component: cr.Spec.Owner.ComponentName,
				},
				Context: authz.Context{Resource: authz.ResourceAttribute{ReleaseLine: cr.Spec.Owner.ReleaseLine}},
			}
		},
	)
}

func (s *componentReleaseServiceWithAuthz) GetComponentRelease(ctx context.Context, namespaceName, componentReleaseName string) (*openritiv1alpha1.ComponentRelease, error) {
	// Fetch the component release first to get owner info for authz
	cr, err := s.internal.GetComponentRelease(ctx, namespaceName, componentReleaseName)
	if err != nil {
		return nil, err
	}

	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionViewComponentRelease,
		ResourceType: resourceTypeComponentRelease,
		ResourceID:   componentReleaseName,
		Hierarchy: authz.ResourceHierarchy{
			Namespace: namespaceName,
			Project:   cr.Spec.Owner.ProjectName,
			Component: cr.Spec.Owner.ComponentName,
		},
		Context: authz.Context{Resource: authz.ResourceAttribute{ReleaseLine: cr.Spec.Owner.ReleaseLine}},
	}); err != nil {
		return nil, err
	}
	return cr, nil
}

func (s *componentReleaseServiceWithAuthz) CreateComponentRelease(ctx context.Context, namespaceName string, cr *openritiv1alpha1.ComponentRelease) (*openritiv1alpha1.ComponentRelease, error) {
	if cr == nil {
		return nil, ErrComponentReleaseNil
	}
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionCreateComponentRelease,
		ResourceType: resourceTypeComponentRelease,
		ResourceID:   cr.Name,
		Hierarchy: authz.ResourceHierarchy{
			Namespace: namespaceName,
			Project:   cr.Spec.Owner.ProjectName,
			Component: cr.Spec.Owner.ComponentName,
		},
		Context: authz.Context{Resource: authz.ResourceAttribute{ReleaseLine: cr.Spec.Owner.ReleaseLine}},
	}); err != nil {
		return nil, err
	}
	return s.internal.CreateComponentRelease(ctx, namespaceName, cr)
}

func (s *componentReleaseServiceWithAuthz) DeleteComponentRelease(ctx context.Context, namespaceName, componentReleaseName string) error {
	// Fetch first to get owner info for authz
	cr, err := s.internal.GetComponentRelease(ctx, namespaceName, componentReleaseName)
	if err != nil {
		return err
	}

	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionDeleteComponentRelease,
		ResourceType: resourceTypeComponentRelease,
		ResourceID:   componentReleaseName,
		Hierarchy: authz.ResourceHierarchy{
			Namespace: namespaceName,
			Project:   cr.Spec.Owner.ProjectName,
			Component: cr.Spec.Owner.ComponentName,
		},
		Context: authz.Context{Resource: authz.ResourceAttribute{ReleaseLine: cr.Spec.Owner.ReleaseLine}},
	}); err != nil {
		return err
	}
	return s.internal.DeleteComponentRelease(ctx, namespaceName, componentReleaseName)
}
