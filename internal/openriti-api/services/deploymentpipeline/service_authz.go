// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package deploymentpipeline

import (
	"context"
	"log/slog"

	"sigs.k8s.io/controller-runtime/pkg/client"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	authz "github.com/openriti-platform/openriti/internal/authz/core"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

const (
	resourceTypeDeploymentPipeline = "deploymentPipeline"
)

// deploymentPipelineServiceWithAuthz wraps a Service and adds authorization checks.
// Handlers should use this. Other services should use the unwrapped Service directly.
type deploymentPipelineServiceWithAuthz struct {
	internal Service
	authz    *services.AuthzChecker
}

var _ Service = (*deploymentPipelineServiceWithAuthz)(nil)

// NewServiceWithAuthz creates a deployment pipeline service with authorization checks.
func NewServiceWithAuthz(k8sClient client.Client, authzPDP authz.PDP, logger *slog.Logger) Service {
	return &deploymentPipelineServiceWithAuthz{
		internal: NewService(k8sClient, logger),
		authz:    services.NewAuthzChecker(authzPDP, logger),
	}
}

func (s *deploymentPipelineServiceWithAuthz) CreateDeploymentPipeline(ctx context.Context, namespaceName string, dp *openritiv1alpha1.DeploymentPipeline) (*openritiv1alpha1.DeploymentPipeline, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionCreateDeploymentPipeline,
		ResourceType: resourceTypeDeploymentPipeline,
		ResourceID:   dp.Name,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return nil, err
	}
	return s.internal.CreateDeploymentPipeline(ctx, namespaceName, dp)
}

func (s *deploymentPipelineServiceWithAuthz) UpdateDeploymentPipeline(ctx context.Context, namespaceName string, dp *openritiv1alpha1.DeploymentPipeline) (*openritiv1alpha1.DeploymentPipeline, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionUpdateDeploymentPipeline,
		ResourceType: resourceTypeDeploymentPipeline,
		ResourceID:   dp.Name,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return nil, err
	}
	return s.internal.UpdateDeploymentPipeline(ctx, namespaceName, dp)
}

func (s *deploymentPipelineServiceWithAuthz) ListDeploymentPipelines(ctx context.Context, namespaceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.DeploymentPipeline], error) {
	return services.FilteredList(ctx, opts, s.authz,
		func(ctx context.Context, pageOpts services.ListOptions) (*services.ListResult[openritiv1alpha1.DeploymentPipeline], error) {
			return s.internal.ListDeploymentPipelines(ctx, namespaceName, pageOpts)
		},
		func(dp openritiv1alpha1.DeploymentPipeline) services.CheckRequest {
			return services.CheckRequest{
				Action:       authz.ActionViewDeploymentPipeline,
				ResourceType: resourceTypeDeploymentPipeline,
				ResourceID:   dp.Name,
				Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
			}
		},
	)
}

func (s *deploymentPipelineServiceWithAuthz) GetDeploymentPipeline(ctx context.Context, namespaceName, deploymentPipelineName string) (*openritiv1alpha1.DeploymentPipeline, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionViewDeploymentPipeline,
		ResourceType: resourceTypeDeploymentPipeline,
		ResourceID:   deploymentPipelineName,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return nil, err
	}
	return s.internal.GetDeploymentPipeline(ctx, namespaceName, deploymentPipelineName)
}

func (s *deploymentPipelineServiceWithAuthz) DeleteDeploymentPipeline(ctx context.Context, namespaceName, deploymentPipelineName string) error {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionDeleteDeploymentPipeline,
		ResourceType: resourceTypeDeploymentPipeline,
		ResourceID:   deploymentPipelineName,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return err
	}
	return s.internal.DeleteDeploymentPipeline(ctx, namespaceName, deploymentPipelineName)
}
