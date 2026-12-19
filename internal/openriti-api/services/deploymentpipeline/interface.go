// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package deploymentpipeline

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the deployment pipeline service interface.
type Service interface {
	CreateDeploymentPipeline(ctx context.Context, namespaceName string, dp *openritiv1alpha1.DeploymentPipeline) (*openritiv1alpha1.DeploymentPipeline, error)
	UpdateDeploymentPipeline(ctx context.Context, namespaceName string, dp *openritiv1alpha1.DeploymentPipeline) (*openritiv1alpha1.DeploymentPipeline, error)
	ListDeploymentPipelines(ctx context.Context, namespaceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.DeploymentPipeline], error)
	GetDeploymentPipeline(ctx context.Context, namespaceName, deploymentPipelineName string) (*openritiv1alpha1.DeploymentPipeline, error)
	DeleteDeploymentPipeline(ctx context.Context, namespaceName, deploymentPipelineName string) error
}
