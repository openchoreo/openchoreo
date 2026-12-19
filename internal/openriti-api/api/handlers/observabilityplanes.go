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
	observabilityplanesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/observabilityplane"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
)

// ListObservabilityPlanes returns a paginated list of observability planes within a namespace.
func (h *Handler) ListObservabilityPlanes(
	ctx context.Context,
	request gen.ListObservabilityPlanesRequestObject,
) (gen.ListObservabilityPlanesResponseObject, error) {
	h.logger.Debug("ListObservabilityPlanes called", "namespaceName", request.NamespaceName)

	opts := NormalizeListOptions(request.Params.Limit, request.Params.Cursor, request.Params.LabelSelector)

	result, err := h.services.ObservabilityPlaneService.ListObservabilityPlanes(ctx, request.NamespaceName, opts)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.ListObservabilityPlanes403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			return gen.ListObservabilityPlanes400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to list observability planes", "error", err)
		return gen.ListObservabilityPlanes500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	items, err := convertList[openritiv1alpha1.ObservabilityPlane, gen.ObservabilityPlane](result.Items)
	if err != nil {
		h.logger.Error("Failed to convert observability planes", "error", err)
		return gen.ListObservabilityPlanes500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.ListObservabilityPlanes200JSONResponse{
		Items:      items,
		Pagination: ToPagination(result),
	}, nil
}

// GetObservabilityPlane returns details of a specific observability plane.
func (h *Handler) GetObservabilityPlane(
	ctx context.Context,
	request gen.GetObservabilityPlaneRequestObject,
) (gen.GetObservabilityPlaneResponseObject, error) {
	h.logger.Debug("GetObservabilityPlane called", "namespaceName", request.NamespaceName, "observabilityPlaneName", request.ObservabilityPlaneName)

	op, err := h.services.ObservabilityPlaneService.GetObservabilityPlane(ctx, request.NamespaceName, request.ObservabilityPlaneName)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.GetObservabilityPlane403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, observabilityplanesvc.ErrObservabilityPlaneNotFound) {
			return gen.GetObservabilityPlane404JSONResponse{NotFoundJSONResponse: notFound("ObservabilityPlane")}, nil
		}
		h.logger.Error("Failed to get observability plane", "error", err)
		return gen.GetObservabilityPlane500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	genOP, err := convert[openritiv1alpha1.ObservabilityPlane, gen.ObservabilityPlane](*op)
	if err != nil {
		h.logger.Error("Failed to convert observability plane", "error", err)
		return gen.GetObservabilityPlane500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.GetObservabilityPlane200JSONResponse(genOP), nil
}

// CreateObservabilityPlane creates a new observability plane within a namespace.
func (h *Handler) CreateObservabilityPlane(
	ctx context.Context,
	request gen.CreateObservabilityPlaneRequestObject,
) (gen.CreateObservabilityPlaneResponseObject, error) {
	h.logger.Info("CreateObservabilityPlane called", "namespaceName", request.NamespaceName)

	if request.Body == nil {
		return gen.CreateObservabilityPlane400JSONResponse{BadRequestJSONResponse: badRequest("Request body is required")}, nil
	}

	opCR, err := convert[gen.ObservabilityPlane, openritiv1alpha1.ObservabilityPlane](*request.Body)
	if err != nil {
		h.logger.Error("Failed to convert create request", "error", err)
		return gen.CreateObservabilityPlane400JSONResponse{BadRequestJSONResponse: badRequest("Invalid request body")}, nil
	}
	created, err := h.services.ObservabilityPlaneService.CreateObservabilityPlane(ctx, request.NamespaceName, &opCR)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.CreateObservabilityPlane403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, observabilityplanesvc.ErrObservabilityPlaneAlreadyExists) {
			return gen.CreateObservabilityPlane409JSONResponse{ConflictJSONResponse: conflict("ObservabilityPlane already exists")}, nil
		}
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			if validationErr.StatusCode == http.StatusUnprocessableEntity {
				return gen.CreateObservabilityPlane422JSONResponse{UnprocessableContentJSONResponse: unprocessableContent(validationErr.Msg)}, nil
			}
			return gen.CreateObservabilityPlane400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to create observability plane", "error", err)
		return gen.CreateObservabilityPlane500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	audit.SetResource(ctx, &audit.Resource{Namespace: request.NamespaceName, UID: string(created.UID), Name: created.Name})

	genOP, err := convert[openritiv1alpha1.ObservabilityPlane, gen.ObservabilityPlane](*created)
	if err != nil {
		h.logger.Error("Failed to convert created observability plane", "error", err)
		return gen.CreateObservabilityPlane500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("ObservabilityPlane created successfully", "namespaceName", request.NamespaceName, "observabilityPlane", created.Name)
	return gen.CreateObservabilityPlane201JSONResponse(genOP), nil
}

// UpdateObservabilityPlane replaces an existing observability plane (full update).
func (h *Handler) UpdateObservabilityPlane(
	ctx context.Context,
	request gen.UpdateObservabilityPlaneRequestObject,
) (gen.UpdateObservabilityPlaneResponseObject, error) {
	h.logger.Info("UpdateObservabilityPlane called", "namespaceName", request.NamespaceName, "observabilityPlaneName", request.ObservabilityPlaneName)

	if request.Body == nil {
		return gen.UpdateObservabilityPlane400JSONResponse{BadRequestJSONResponse: badRequest("Request body is required")}, nil
	}

	opCR, err := convert[gen.ObservabilityPlane, openritiv1alpha1.ObservabilityPlane](*request.Body)
	if err != nil {
		h.logger.Error("Failed to convert update request", "error", err)
		return gen.UpdateObservabilityPlane400JSONResponse{BadRequestJSONResponse: badRequest("Invalid request body")}, nil
	}
	// Ensure the name from the URL path is used
	opCR.Name = request.ObservabilityPlaneName

	updated, err := h.services.ObservabilityPlaneService.UpdateObservabilityPlane(ctx, request.NamespaceName, &opCR)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.UpdateObservabilityPlane403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, observabilityplanesvc.ErrObservabilityPlaneNotFound) {
			return gen.UpdateObservabilityPlane404JSONResponse{NotFoundJSONResponse: notFound("ObservabilityPlane")}, nil
		}
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			if validationErr.StatusCode == http.StatusUnprocessableEntity {
				return gen.UpdateObservabilityPlane422JSONResponse{UnprocessableContentJSONResponse: unprocessableContent(validationErr.Msg)}, nil
			}
			return gen.UpdateObservabilityPlane400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to update observability plane", "error", err)
		return gen.UpdateObservabilityPlane500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	audit.SetResource(ctx, &audit.Resource{Namespace: request.NamespaceName, UID: string(updated.UID), Name: updated.Name})

	genOP, err := convert[openritiv1alpha1.ObservabilityPlane, gen.ObservabilityPlane](*updated)
	if err != nil {
		h.logger.Error("Failed to convert updated observability plane", "error", err)
		return gen.UpdateObservabilityPlane500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("ObservabilityPlane updated successfully", "namespaceName", request.NamespaceName, "observabilityPlane", updated.Name)
	return gen.UpdateObservabilityPlane200JSONResponse(genOP), nil
}

// DeleteObservabilityPlane deletes an observability plane by name.
func (h *Handler) DeleteObservabilityPlane(
	ctx context.Context,
	request gen.DeleteObservabilityPlaneRequestObject,
) (gen.DeleteObservabilityPlaneResponseObject, error) {
	h.logger.Info("DeleteObservabilityPlane called", "namespaceName", request.NamespaceName, "observabilityPlaneName", request.ObservabilityPlaneName)

	err := h.services.ObservabilityPlaneService.DeleteObservabilityPlane(ctx, request.NamespaceName, request.ObservabilityPlaneName)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.DeleteObservabilityPlane403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, observabilityplanesvc.ErrObservabilityPlaneNotFound) {
			return gen.DeleteObservabilityPlane404JSONResponse{NotFoundJSONResponse: notFound("ObservabilityPlane")}, nil
		}
		h.logger.Error("Failed to delete observability plane", "error", err)
		return gen.DeleteObservabilityPlane500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("ObservabilityPlane deleted successfully", "namespaceName", request.NamespaceName, "observabilityPlane", request.ObservabilityPlaneName)
	return gen.DeleteObservabilityPlane204Response{}, nil
}
