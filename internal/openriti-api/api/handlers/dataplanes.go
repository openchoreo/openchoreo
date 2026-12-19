// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	dataplanesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/dataplane"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
)

// ListDataPlanes returns a paginated list of data planes within a namespace.
func (h *Handler) ListDataPlanes(
	ctx context.Context,
	request gen.ListDataPlanesRequestObject,
) (gen.ListDataPlanesResponseObject, error) {
	h.logger.Debug("ListDataPlanes called", "namespaceName", request.NamespaceName)

	opts := NormalizeListOptions(request.Params.Limit, request.Params.Cursor, request.Params.LabelSelector)

	result, err := h.services.DataPlaneService.ListDataPlanes(ctx, request.NamespaceName, opts)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.ListDataPlanes403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			return gen.ListDataPlanes400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to list data planes", "error", err)
		return gen.ListDataPlanes500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	items, err := convertList[openritiv1alpha1.DataPlane, gen.DataPlane](result.Items)
	if err != nil {
		h.logger.Error("Failed to convert data planes", "error", err)
		return gen.ListDataPlanes500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.ListDataPlanes200JSONResponse{
		Items:      items,
		Pagination: ToPagination(result),
	}, nil
}

// CreateDataPlane creates a new data plane within a namespace.
func (h *Handler) CreateDataPlane(
	ctx context.Context,
	request gen.CreateDataPlaneRequestObject,
) (gen.CreateDataPlaneResponseObject, error) {
	h.logger.Info("CreateDataPlane called", "namespaceName", request.NamespaceName)

	if request.Body == nil {
		return gen.CreateDataPlane400JSONResponse{BadRequestJSONResponse: badRequest("Request body is required")}, nil
	}

	if strings.TrimSpace(request.Body.Metadata.Name) == "" {
		return gen.CreateDataPlane400JSONResponse{BadRequestJSONResponse: badRequest("metadata.name is required")}, nil
	}

	dpCR, err := convert[gen.DataPlane, openritiv1alpha1.DataPlane](*request.Body)
	if err != nil {
		h.logger.Error("Failed to convert create request", "error", err)
		return gen.CreateDataPlane400JSONResponse{BadRequestJSONResponse: badRequest("Invalid request body")}, nil
	}
	created, err := h.services.DataPlaneService.CreateDataPlane(ctx, request.NamespaceName, &dpCR)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.CreateDataPlane403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, dataplanesvc.ErrDataPlaneAlreadyExists) {
			return gen.CreateDataPlane409JSONResponse{ConflictJSONResponse: conflict("DataPlane already exists")}, nil
		}
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			if validationErr.StatusCode == http.StatusUnprocessableEntity {
				return gen.CreateDataPlane422JSONResponse{UnprocessableContentJSONResponse: unprocessableContent(validationErr.Msg)}, nil
			}
			return gen.CreateDataPlane400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to create data plane", "error", err)
		return gen.CreateDataPlane500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	audit.SetResource(ctx, &audit.Resource{Namespace: request.NamespaceName, UID: string(created.UID), Name: created.Name})

	genDP, err := convert[openritiv1alpha1.DataPlane, gen.DataPlane](*created)
	if err != nil {
		h.logger.Error("Failed to convert created data plane", "error", err)
		return gen.CreateDataPlane500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("DataPlane created successfully", "namespaceName", request.NamespaceName, "dataPlane", created.Name)
	return gen.CreateDataPlane201JSONResponse(genDP), nil
}

// GetDataPlane returns details of a specific data plane.
func (h *Handler) GetDataPlane(
	ctx context.Context,
	request gen.GetDataPlaneRequestObject,
) (gen.GetDataPlaneResponseObject, error) {
	h.logger.Debug("GetDataPlane called", "namespaceName", request.NamespaceName, "dpName", request.DpName)

	dataPlane, err := h.services.DataPlaneService.GetDataPlane(ctx, request.NamespaceName, request.DpName)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.GetDataPlane403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, dataplanesvc.ErrDataPlaneNotFound) {
			return gen.GetDataPlane404JSONResponse{NotFoundJSONResponse: notFound("DataPlane")}, nil
		}
		h.logger.Error("Failed to get data plane", "error", err)
		return gen.GetDataPlane500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	genDP, err := convert[openritiv1alpha1.DataPlane, gen.DataPlane](*dataPlane)
	if err != nil {
		h.logger.Error("Failed to convert data plane", "error", err)
		return gen.GetDataPlane500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.GetDataPlane200JSONResponse(genDP), nil
}

// UpdateDataPlane replaces an existing data plane (full update).
func (h *Handler) UpdateDataPlane(
	ctx context.Context,
	request gen.UpdateDataPlaneRequestObject,
) (gen.UpdateDataPlaneResponseObject, error) {
	h.logger.Info("UpdateDataPlane called", "namespaceName", request.NamespaceName, "dpName", request.DpName)

	if request.Body == nil {
		return gen.UpdateDataPlane400JSONResponse{BadRequestJSONResponse: badRequest("Request body is required")}, nil
	}

	dpCR, err := convert[gen.DataPlane, openritiv1alpha1.DataPlane](*request.Body)
	if err != nil {
		h.logger.Error("Failed to convert update request", "error", err)
		return gen.UpdateDataPlane400JSONResponse{BadRequestJSONResponse: badRequest("Invalid request body")}, nil
	}
	// Ensure the name from the URL path is used
	dpCR.Name = request.DpName

	updated, err := h.services.DataPlaneService.UpdateDataPlane(ctx, request.NamespaceName, &dpCR)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.UpdateDataPlane403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, dataplanesvc.ErrDataPlaneNotFound) {
			return gen.UpdateDataPlane404JSONResponse{NotFoundJSONResponse: notFound("DataPlane")}, nil
		}
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			if validationErr.StatusCode == http.StatusUnprocessableEntity {
				return gen.UpdateDataPlane422JSONResponse{UnprocessableContentJSONResponse: unprocessableContent(validationErr.Msg)}, nil
			}
			return gen.UpdateDataPlane400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to update data plane", "error", err)
		return gen.UpdateDataPlane500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	audit.SetResource(ctx, &audit.Resource{Namespace: request.NamespaceName, UID: string(updated.UID), Name: updated.Name})

	genDP, err := convert[openritiv1alpha1.DataPlane, gen.DataPlane](*updated)
	if err != nil {
		h.logger.Error("Failed to convert updated data plane", "error", err)
		return gen.UpdateDataPlane500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("DataPlane updated successfully", "namespaceName", request.NamespaceName, "dataPlane", updated.Name)
	return gen.UpdateDataPlane200JSONResponse(genDP), nil
}

// DeleteDataPlane deletes a data plane by name.
func (h *Handler) DeleteDataPlane(
	ctx context.Context,
	request gen.DeleteDataPlaneRequestObject,
) (gen.DeleteDataPlaneResponseObject, error) {
	h.logger.Info("DeleteDataPlane called", "namespaceName", request.NamespaceName, "dpName", request.DpName)

	err := h.services.DataPlaneService.DeleteDataPlane(ctx, request.NamespaceName, request.DpName)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.DeleteDataPlane403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, dataplanesvc.ErrDataPlaneNotFound) {
			return gen.DeleteDataPlane404JSONResponse{NotFoundJSONResponse: notFound("DataPlane")}, nil
		}
		h.logger.Error("Failed to delete data plane", "error", err)
		return gen.DeleteDataPlane500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	// No UID here: DataPlaneService.DeleteDataPlane returns only an error, not the
	// deleted object, so the identifier that survives the deletion is the name.
	audit.SetResource(ctx, &audit.Resource{Namespace: request.NamespaceName, Name: request.DpName})

	h.logger.Info("DataPlane deleted successfully", "namespaceName", request.NamespaceName, "dataPlane", request.DpName)
	return gen.DeleteDataPlane204Response{}, nil
}
