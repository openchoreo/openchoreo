// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"context"
	"errors"
	"net/http"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	clustercomponenttypesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/clustercomponenttype"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
)

// ListClusterComponentTypes returns a paginated list of cluster-scoped component types.
func (h *Handler) ListClusterComponentTypes(
	ctx context.Context,
	request gen.ListClusterComponentTypesRequestObject,
) (gen.ListClusterComponentTypesResponseObject, error) {
	h.logger.Debug("ListClusterComponentTypes called")

	opts := NormalizeListOptions(request.Params.Limit, request.Params.Cursor, request.Params.LabelSelector)

	result, err := h.services.ClusterComponentTypeService.ListClusterComponentTypes(ctx, opts)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.ListClusterComponentTypes403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			return gen.ListClusterComponentTypes400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to list cluster component types", "error", err)
		return gen.ListClusterComponentTypes500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	items, err := convertList[openritiv1alpha1.ClusterComponentType, gen.ClusterComponentType](result.Items)
	if err != nil {
		h.logger.Error("Failed to convert cluster component types", "error", err)
		return gen.ListClusterComponentTypes500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.ListClusterComponentTypes200JSONResponse{
		Items:      items,
		Pagination: ToPagination(result),
	}, nil
}

// CreateClusterComponentType creates a new cluster-scoped component type.
func (h *Handler) CreateClusterComponentType(
	ctx context.Context,
	request gen.CreateClusterComponentTypeRequestObject,
) (gen.CreateClusterComponentTypeResponseObject, error) {
	h.logger.Info("CreateClusterComponentType called")

	if request.Body == nil {
		return gen.CreateClusterComponentType400JSONResponse{BadRequestJSONResponse: badRequest("Request body is required")}, nil
	}

	cctCR, err := convert[gen.ClusterComponentType, openritiv1alpha1.ClusterComponentType](*request.Body)
	if err != nil {
		h.logger.Error("Failed to convert create request", "error", err)
		return gen.CreateClusterComponentType400JSONResponse{BadRequestJSONResponse: badRequest("Invalid request body")}, nil
	}
	created, err := h.services.ClusterComponentTypeService.CreateClusterComponentType(ctx, &cctCR)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.CreateClusterComponentType403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, clustercomponenttypesvc.ErrClusterComponentTypeAlreadyExists) {
			return gen.CreateClusterComponentType409JSONResponse{ConflictJSONResponse: conflict("Cluster component type already exists")}, nil
		}
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			if validationErr.StatusCode == http.StatusUnprocessableEntity {
				return gen.CreateClusterComponentType422JSONResponse{UnprocessableContentJSONResponse: unprocessableContent(validationErr.Msg)}, nil
			}
			return gen.CreateClusterComponentType400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to create cluster component type", "error", err)
		return gen.CreateClusterComponentType500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	audit.SetResource(ctx, &audit.Resource{UID: string(created.UID), Name: created.Name})

	genCCT, err := convert[openritiv1alpha1.ClusterComponentType, gen.ClusterComponentType](*created)
	if err != nil {
		h.logger.Error("Failed to convert created cluster component type", "error", err)
		return gen.CreateClusterComponentType500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("Cluster component type created successfully", "clusterComponentType", created.Name)
	return gen.CreateClusterComponentType201JSONResponse(genCCT), nil
}

// UpdateClusterComponentType replaces an existing cluster-scoped component type (full update).
func (h *Handler) UpdateClusterComponentType(
	ctx context.Context,
	request gen.UpdateClusterComponentTypeRequestObject,
) (gen.UpdateClusterComponentTypeResponseObject, error) {
	h.logger.Info("UpdateClusterComponentType called", "cctName", request.CctName)

	if request.Body == nil {
		return gen.UpdateClusterComponentType400JSONResponse{BadRequestJSONResponse: badRequest("Request body is required")}, nil
	}

	cctCR, err := convert[gen.ClusterComponentType, openritiv1alpha1.ClusterComponentType](*request.Body)
	if err != nil {
		h.logger.Error("Failed to convert update request", "error", err)
		return gen.UpdateClusterComponentType400JSONResponse{BadRequestJSONResponse: badRequest("Invalid request body")}, nil
	}
	// Ensure the name from the URL path is used
	cctCR.Name = request.CctName

	updated, err := h.services.ClusterComponentTypeService.UpdateClusterComponentType(ctx, &cctCR)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.UpdateClusterComponentType403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, clustercomponenttypesvc.ErrClusterComponentTypeNotFound) {
			return gen.UpdateClusterComponentType404JSONResponse{NotFoundJSONResponse: notFound("ClusterComponentType")}, nil
		}
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			if validationErr.StatusCode == http.StatusUnprocessableEntity {
				return gen.UpdateClusterComponentType422JSONResponse{UnprocessableContentJSONResponse: unprocessableContent(validationErr.Msg)}, nil
			}
			return gen.UpdateClusterComponentType400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to update cluster component type", "error", err)
		return gen.UpdateClusterComponentType500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	audit.SetResource(ctx, &audit.Resource{UID: string(updated.UID), Name: updated.Name})

	genCCT, err := convert[openritiv1alpha1.ClusterComponentType, gen.ClusterComponentType](*updated)
	if err != nil {
		h.logger.Error("Failed to convert updated cluster component type", "error", err)
		return gen.UpdateClusterComponentType500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("Cluster component type updated successfully", "clusterComponentType", updated.Name)
	return gen.UpdateClusterComponentType200JSONResponse(genCCT), nil
}

// GetClusterComponentType returns details of a specific cluster-scoped component type.
func (h *Handler) GetClusterComponentType(
	ctx context.Context,
	request gen.GetClusterComponentTypeRequestObject,
) (gen.GetClusterComponentTypeResponseObject, error) {
	h.logger.Debug("GetClusterComponentType called", "cctName", request.CctName)

	cct, err := h.services.ClusterComponentTypeService.GetClusterComponentType(ctx, request.CctName)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.GetClusterComponentType403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, clustercomponenttypesvc.ErrClusterComponentTypeNotFound) {
			return gen.GetClusterComponentType404JSONResponse{NotFoundJSONResponse: notFound("ClusterComponentType")}, nil
		}
		h.logger.Error("Failed to get cluster component type", "error", err)
		return gen.GetClusterComponentType500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	genCCT, err := convert[openritiv1alpha1.ClusterComponentType, gen.ClusterComponentType](*cct)
	if err != nil {
		h.logger.Error("Failed to convert cluster component type", "error", err)
		return gen.GetClusterComponentType500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.GetClusterComponentType200JSONResponse(genCCT), nil
}

// DeleteClusterComponentType deletes a cluster-scoped component type by name.
func (h *Handler) DeleteClusterComponentType(
	ctx context.Context,
	request gen.DeleteClusterComponentTypeRequestObject,
) (gen.DeleteClusterComponentTypeResponseObject, error) {
	h.logger.Info("DeleteClusterComponentType called", "cctName", request.CctName)

	err := h.services.ClusterComponentTypeService.DeleteClusterComponentType(ctx, request.CctName)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.DeleteClusterComponentType403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, clustercomponenttypesvc.ErrClusterComponentTypeNotFound) {
			return gen.DeleteClusterComponentType404JSONResponse{NotFoundJSONResponse: notFound("ClusterComponentType")}, nil
		}
		h.logger.Error("Failed to delete cluster component type", "error", err)
		return gen.DeleteClusterComponentType500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("ClusterComponentType deleted successfully", "clusterComponentType", request.CctName)
	return gen.DeleteClusterComponentType204Response{}, nil
}

// GetClusterComponentTypeSchema returns the parameter schema for a cluster-scoped component type.
func (h *Handler) GetClusterComponentTypeSchema(
	ctx context.Context,
	request gen.GetClusterComponentTypeSchemaRequestObject,
) (gen.GetClusterComponentTypeSchemaResponseObject, error) {
	h.logger.Debug("GetClusterComponentTypeSchema called", "name", request.CctName)

	rawSchema, err := h.services.ClusterComponentTypeService.GetClusterComponentTypeSchema(ctx, request.CctName)
	if err != nil {
		if errors.Is(err, clustercomponenttypesvc.ErrClusterComponentTypeNotFound) {
			return gen.GetClusterComponentTypeSchema404JSONResponse{NotFoundJSONResponse: notFound("ClusterComponentType")}, nil
		}
		if errors.Is(err, services.ErrForbidden) {
			return gen.GetClusterComponentTypeSchema403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		h.logger.Error("Failed to get cluster component type schema", "error", err)
		return gen.GetClusterComponentTypeSchema500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.GetClusterComponentTypeSchema200JSONResponse(rawSchema), nil
}
