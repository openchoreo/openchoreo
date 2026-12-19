// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package mcphandlers

import (
	"context"
	"maps"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/controller"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
	"github.com/openriti-platform/openriti/pkg/mcp/tools"
)

func (h *MCPHandler) ListObservabilityPlanes(ctx context.Context, namespaceName string, opts tools.ListOpts) (any, error) {
	result, err := h.services.ObservabilityPlaneService.ListObservabilityPlanes(ctx, namespaceName, toServiceListOptions(opts))
	if err != nil {
		return nil, err
	}
	return wrapTransformedList("observability_planes", result.Items, result.NextCursor, observabilityPlaneSummary), nil
}

func (h *MCPHandler) GetObservabilityPlane(ctx context.Context, namespaceName, observabilityPlaneName string) (any, error) {
	op, err := h.services.ObservabilityPlaneService.GetObservabilityPlane(ctx, namespaceName, observabilityPlaneName)
	if err != nil {
		return nil, err
	}
	return observabilityPlaneDetail(op), nil
}

func (h *MCPHandler) GetDeploymentPipeline(ctx context.Context, namespaceName, pipelineName string) (any, error) {
	dp, err := h.services.DeploymentPipelineService.GetDeploymentPipeline(ctx, namespaceName, pipelineName)
	if err != nil {
		return nil, err
	}
	return deploymentPipelineDetail(dp), nil
}

func (h *MCPHandler) ListDeploymentPipelines(ctx context.Context, namespaceName string, opts tools.ListOpts) (any, error) {
	result, err := h.services.DeploymentPipelineService.ListDeploymentPipelines(ctx, namespaceName, toServiceListOptions(opts))
	if err != nil {
		return nil, err
	}
	return wrapTransformedList("deployment_pipelines", result.Items, result.NextCursor, deploymentPipelineSummary), nil
}

func (h *MCPHandler) CreateDeploymentPipeline(ctx context.Context, namespaceName string, req *gen.CreateDeploymentPipelineJSONRequestBody) (any, error) {
	annotations := map[string]string{}
	if req.Metadata.Annotations != nil {
		maps.Copy(annotations, *req.Metadata.Annotations)
	}

	dp := &openritiv1alpha1.DeploymentPipeline{
		ObjectMeta: metav1.ObjectMeta{
			Name:        req.Metadata.Name,
			Namespace:   namespaceName,
			Annotations: annotations,
		},
	}

	if req.Spec != nil && req.Spec.PromotionPaths != nil {
		paths := make([]openritiv1alpha1.PromotionPath, 0, len(*req.Spec.PromotionPaths))
		for _, p := range *req.Spec.PromotionPaths {
			targets := make([]openritiv1alpha1.TargetEnvironmentRef, 0, len(p.TargetEnvironmentRefs))
			for _, t := range p.TargetEnvironmentRefs {
				ref := openritiv1alpha1.TargetEnvironmentRef{
					Kind: openritiv1alpha1.EnvironmentRefKindEnvironment,
					Name: t.Name,
				}
				targets = append(targets, ref)
			}
			paths = append(paths, openritiv1alpha1.PromotionPath{
				SourceEnvironmentRef: openritiv1alpha1.EnvironmentRef{
					Name: p.SourceEnvironmentRef.Name,
				},
				TargetEnvironmentRefs: targets,
			})
		}
		dp.Spec.PromotionPaths = paths
	}

	if displayName, ok := dp.Annotations[controller.AnnotationKeyDisplayName]; ok && displayName == "" {
		delete(dp.Annotations, controller.AnnotationKeyDisplayName)
	}
	if description, ok := dp.Annotations[controller.AnnotationKeyDescription]; ok && description == "" {
		delete(dp.Annotations, controller.AnnotationKeyDescription)
	}

	created, err := h.services.DeploymentPipelineService.CreateDeploymentPipeline(ctx, namespaceName, dp)
	if err != nil {
		return nil, err
	}
	setAuditResource(ctx, created)
	return mutationResult(created, "created"), nil
}

func (h *MCPHandler) UpdateDeploymentPipeline(ctx context.Context, namespaceName string, req *gen.UpdateDeploymentPipelineJSONRequestBody) (any, error) {
	existing, err := h.services.DeploymentPipelineService.GetDeploymentPipeline(ctx, namespaceName, req.Metadata.Name)
	if err != nil {
		return nil, err
	}

	if req.Metadata.Annotations != nil {
		if existing.Annotations == nil {
			existing.Annotations = map[string]string{}
		}
		maps.Copy(existing.Annotations, *req.Metadata.Annotations)
	}
	if req.Spec != nil && req.Spec.PromotionPaths != nil {
		paths := make([]openritiv1alpha1.PromotionPath, 0, len(*req.Spec.PromotionPaths))
		for _, p := range *req.Spec.PromotionPaths {
			targets := make([]openritiv1alpha1.TargetEnvironmentRef, 0, len(p.TargetEnvironmentRefs))
			for _, t := range p.TargetEnvironmentRefs {
				ref := openritiv1alpha1.TargetEnvironmentRef{Name: t.Name}
				targets = append(targets, ref)
			}
			paths = append(paths, openritiv1alpha1.PromotionPath{
				SourceEnvironmentRef: openritiv1alpha1.EnvironmentRef{
					Name: p.SourceEnvironmentRef.Name,
				},
				TargetEnvironmentRefs: targets,
			})
		}
		existing.Spec.PromotionPaths = paths
	}

	updated, err := h.services.DeploymentPipelineService.UpdateDeploymentPipeline(ctx, namespaceName, existing)
	if err != nil {
		return nil, err
	}
	setAuditResource(ctx, updated)
	return mutationResult(updated, "updated"), nil
}

func (h *MCPHandler) DeleteDeploymentPipeline(ctx context.Context, namespaceName, dpName string) (any, error) {
	if err := h.services.DeploymentPipelineService.DeleteDeploymentPipeline(ctx, namespaceName, dpName); err != nil {
		return nil, err
	}
	return map[string]any{
		"name":      dpName,
		"namespace": namespaceName,
		"action":    "deleted",
	}, nil
}

func (h *MCPHandler) ListWorkflowPlanes(ctx context.Context, namespaceName string, opts tools.ListOpts) (any, error) {
	result, err := h.services.WorkflowPlaneService.ListWorkflowPlanes(ctx, namespaceName, toServiceListOptions(opts))
	if err != nil {
		return nil, err
	}
	return wrapTransformedList("workflow_planes", result.Items, result.NextCursor, workflowPlaneSummary), nil
}

func (h *MCPHandler) GetWorkflowPlane(ctx context.Context, namespaceName, workflowPlaneName string) (any, error) {
	wp, err := h.services.WorkflowPlaneService.GetWorkflowPlane(ctx, namespaceName, workflowPlaneName)
	if err != nil {
		return nil, err
	}
	return workflowPlaneDetail(wp), nil
}

func (h *MCPHandler) GetResourceTree(ctx context.Context, namespaceName, releaseBindingName string) (any, error) {
	result, err := h.services.K8sResourcesService.GetResourceTree(ctx, namespaceName, releaseBindingName)
	if err != nil {
		return nil, err
	}
	return resourceTreeDetail(result), nil
}

func (h *MCPHandler) GetResourceEvents(ctx context.Context, namespaceName, releaseBindingName, group, version, kind, name string) (any, error) {
	result, err := h.services.K8sResourcesService.GetResourceEvents(ctx, namespaceName, releaseBindingName, group, version, kind, name)
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (h *MCPHandler) GetResourceLogs(ctx context.Context, namespaceName, releaseBindingName, podName, container string, sinceSeconds *int64) (any, error) {
	result, err := h.services.K8sResourcesService.GetResourceLogs(ctx, namespaceName, releaseBindingName, podName, container, sinceSeconds)
	if err != nil {
		return nil, err
	}
	return result, nil
}
