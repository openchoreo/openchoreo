// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"context"
	"errors"
	"net/http"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	clusterworkflowsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/clusterworkflow"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
)

// ListClusterWorkflows returns a paginated list of cluster-scoped workflows.
func (h *Handler) ListClusterWorkflows(
	ctx context.Context,
	request gen.ListClusterWorkflowsRequestObject,
) (gen.ListClusterWorkflowsResponseObject, error) {
	h.logger.Debug("ListClusterWorkflows called")

	opts := NormalizeListOptions(request.Params.Limit, request.Params.Cursor, request.Params.LabelSelector)

	result, err := h.services.ClusterWorkflowService.ListClusterWorkflows(ctx, opts)
	if err != nil {
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			return gen.ListClusterWorkflows400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to list cluster workflows", "error", err)
		return gen.ListClusterWorkflows500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	items, err := convertList[openritiv1alpha1.ClusterWorkflow, gen.ClusterWorkflow](result.Items)
	if err != nil {
		h.logger.Error("Failed to convert cluster workflows", "error", err)
		return gen.ListClusterWorkflows500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.ListClusterWorkflows200JSONResponse{
		Items:      items,
		Pagination: ToPagination(result),
	}, nil
}

// CreateClusterWorkflow creates a new cluster-scoped workflow.
func (h *Handler) CreateClusterWorkflow(
	ctx context.Context,
	request gen.CreateClusterWorkflowRequestObject,
) (gen.CreateClusterWorkflowResponseObject, error) {
	h.logger.Info("CreateClusterWorkflow called")

	if request.Body == nil {
		return gen.CreateClusterWorkflow400JSONResponse{BadRequestJSONResponse: badRequest("Request body is required")}, nil
	}

	cwfCR, err := convert[gen.ClusterWorkflow, openritiv1alpha1.ClusterWorkflow](*request.Body)
	if err != nil {
		h.logger.Error("Failed to convert create request", "error", err)
		return gen.CreateClusterWorkflow400JSONResponse{BadRequestJSONResponse: badRequest("Invalid request body")}, nil
	}
	created, err := h.services.ClusterWorkflowService.CreateClusterWorkflow(ctx, &cwfCR)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.CreateClusterWorkflow403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, clusterworkflowsvc.ErrClusterWorkflowAlreadyExists) {
			return gen.CreateClusterWorkflow409JSONResponse{ConflictJSONResponse: conflict("Cluster workflow already exists")}, nil
		}
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			if validationErr.StatusCode == http.StatusUnprocessableEntity {
				return gen.CreateClusterWorkflow422JSONResponse{UnprocessableContentJSONResponse: unprocessableContent(validationErr.Msg)}, nil
			}
			return gen.CreateClusterWorkflow400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to create cluster workflow", "error", err)
		return gen.CreateClusterWorkflow500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	audit.SetResource(ctx, &audit.Resource{UID: string(created.UID), Name: created.Name})

	genCWF, err := convert[openritiv1alpha1.ClusterWorkflow, gen.ClusterWorkflow](*created)
	if err != nil {
		h.logger.Error("Failed to convert created cluster workflow", "error", err)
		return gen.CreateClusterWorkflow500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("Cluster workflow created successfully", "clusterWorkflow", created.Name)
	return gen.CreateClusterWorkflow201JSONResponse(genCWF), nil
}

// UpdateClusterWorkflow replaces an existing cluster-scoped workflow (full update).
func (h *Handler) UpdateClusterWorkflow(
	ctx context.Context,
	request gen.UpdateClusterWorkflowRequestObject,
) (gen.UpdateClusterWorkflowResponseObject, error) {
	h.logger.Info("UpdateClusterWorkflow called", "clusterWorkflowName", request.ClusterWorkflowName)

	if request.Body == nil {
		return gen.UpdateClusterWorkflow400JSONResponse{BadRequestJSONResponse: badRequest("Request body is required")}, nil
	}

	cwfCR, err := convert[gen.ClusterWorkflow, openritiv1alpha1.ClusterWorkflow](*request.Body)
	if err != nil {
		h.logger.Error("Failed to convert update request", "error", err)
		return gen.UpdateClusterWorkflow400JSONResponse{BadRequestJSONResponse: badRequest("Invalid request body")}, nil
	}
	// Ensure the name from the URL path is used
	cwfCR.Name = request.ClusterWorkflowName

	updated, err := h.services.ClusterWorkflowService.UpdateClusterWorkflow(ctx, &cwfCR)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.UpdateClusterWorkflow403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, clusterworkflowsvc.ErrClusterWorkflowNotFound) {
			return gen.UpdateClusterWorkflow404JSONResponse{NotFoundJSONResponse: notFound("ClusterWorkflow")}, nil
		}
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			if validationErr.StatusCode == http.StatusUnprocessableEntity {
				return gen.UpdateClusterWorkflow422JSONResponse{UnprocessableContentJSONResponse: unprocessableContent(validationErr.Msg)}, nil
			}
			return gen.UpdateClusterWorkflow400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to update cluster workflow", "error", err)
		return gen.UpdateClusterWorkflow500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	audit.SetResource(ctx, &audit.Resource{UID: string(updated.UID), Name: updated.Name})

	genCWF, err := convert[openritiv1alpha1.ClusterWorkflow, gen.ClusterWorkflow](*updated)
	if err != nil {
		h.logger.Error("Failed to convert updated cluster workflow", "error", err)
		return gen.UpdateClusterWorkflow500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("Cluster workflow updated successfully", "clusterWorkflow", updated.Name)
	return gen.UpdateClusterWorkflow200JSONResponse(genCWF), nil
}

// GetClusterWorkflow returns details of a specific cluster-scoped workflow.
func (h *Handler) GetClusterWorkflow(
	ctx context.Context,
	request gen.GetClusterWorkflowRequestObject,
) (gen.GetClusterWorkflowResponseObject, error) {
	h.logger.Debug("GetClusterWorkflow called", "clusterWorkflowName", request.ClusterWorkflowName)

	cwf, err := h.services.ClusterWorkflowService.GetClusterWorkflow(ctx, request.ClusterWorkflowName)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.GetClusterWorkflow403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, clusterworkflowsvc.ErrClusterWorkflowNotFound) {
			return gen.GetClusterWorkflow404JSONResponse{NotFoundJSONResponse: notFound("ClusterWorkflow")}, nil
		}
		h.logger.Error("Failed to get cluster workflow", "error", err)
		return gen.GetClusterWorkflow500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	genCWF, err := convert[openritiv1alpha1.ClusterWorkflow, gen.ClusterWorkflow](*cwf)
	if err != nil {
		h.logger.Error("Failed to convert cluster workflow", "error", err)
		return gen.GetClusterWorkflow500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.GetClusterWorkflow200JSONResponse(genCWF), nil
}

// DeleteClusterWorkflow deletes a cluster-scoped workflow by name.
func (h *Handler) DeleteClusterWorkflow(
	ctx context.Context,
	request gen.DeleteClusterWorkflowRequestObject,
) (gen.DeleteClusterWorkflowResponseObject, error) {
	h.logger.Info("DeleteClusterWorkflow called", "clusterWorkflowName", request.ClusterWorkflowName)

	err := h.services.ClusterWorkflowService.DeleteClusterWorkflow(ctx, request.ClusterWorkflowName)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.DeleteClusterWorkflow403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, clusterworkflowsvc.ErrClusterWorkflowNotFound) {
			return gen.DeleteClusterWorkflow404JSONResponse{NotFoundJSONResponse: notFound("ClusterWorkflow")}, nil
		}
		h.logger.Error("Failed to delete cluster workflow", "error", err)
		return gen.DeleteClusterWorkflow500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("ClusterWorkflow deleted successfully", "clusterWorkflow", request.ClusterWorkflowName)
	return gen.DeleteClusterWorkflow204Response{}, nil
}

// GetClusterWorkflowSchema returns the parameter schema for a cluster-scoped workflow.
func (h *Handler) GetClusterWorkflowSchema(
	ctx context.Context,
	request gen.GetClusterWorkflowSchemaRequestObject,
) (gen.GetClusterWorkflowSchemaResponseObject, error) {
	h.logger.Debug("GetClusterWorkflowSchema called", "name", request.ClusterWorkflowName)

	rawSchema, err := h.services.ClusterWorkflowService.GetClusterWorkflowSchema(ctx, request.ClusterWorkflowName)
	if err != nil {
		if errors.Is(err, clusterworkflowsvc.ErrClusterWorkflowNotFound) {
			return gen.GetClusterWorkflowSchema404JSONResponse{NotFoundJSONResponse: notFound("ClusterWorkflow")}, nil
		}
		if errors.Is(err, services.ErrForbidden) {
			return gen.GetClusterWorkflowSchema403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		h.logger.Error("Failed to get cluster workflow schema", "error", err)
		return gen.GetClusterWorkflowSchema500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.GetClusterWorkflowSchema200JSONResponse(rawSchema), nil
}
