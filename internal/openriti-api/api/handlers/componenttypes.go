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
	componenttypesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/componenttype"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
)

// ListComponentTypes returns a paginated list of component types within a namespace.
func (h *Handler) ListComponentTypes(
	ctx context.Context,
	request gen.ListComponentTypesRequestObject,
) (gen.ListComponentTypesResponseObject, error) {
	h.logger.Debug("ListComponentTypes called", "namespaceName", request.NamespaceName)

	opts := NormalizeListOptions(request.Params.Limit, request.Params.Cursor, request.Params.LabelSelector)

	result, err := h.services.ComponentTypeService.ListComponentTypes(ctx, request.NamespaceName, opts)
	if err != nil {
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			return gen.ListComponentTypes400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to list component types", "error", err)
		return gen.ListComponentTypes500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	items, err := convertList[openritiv1alpha1.ComponentType, gen.ComponentType](result.Items)
	if err != nil {
		h.logger.Error("Failed to convert component types", "error", err)
		return gen.ListComponentTypes500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.ListComponentTypes200JSONResponse{
		Items:      items,
		Pagination: ToPagination(result),
	}, nil
}

// CreateComponentType creates a new component type within a namespace.
func (h *Handler) CreateComponentType(
	ctx context.Context,
	request gen.CreateComponentTypeRequestObject,
) (gen.CreateComponentTypeResponseObject, error) {
	h.logger.Info("CreateComponentType called", "namespaceName", request.NamespaceName)

	if request.Body == nil {
		return gen.CreateComponentType400JSONResponse{BadRequestJSONResponse: badRequest("Request body is required")}, nil
	}

	ctCR, err := convert[gen.ComponentType, openritiv1alpha1.ComponentType](*request.Body)
	if err != nil {
		h.logger.Error("Failed to convert create request", "error", err)
		return gen.CreateComponentType400JSONResponse{BadRequestJSONResponse: badRequest("Invalid request body")}, nil
	}

	created, err := h.services.ComponentTypeService.CreateComponentType(ctx, request.NamespaceName, &ctCR)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.CreateComponentType403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, componenttypesvc.ErrComponentTypeAlreadyExists) {
			return gen.CreateComponentType409JSONResponse{ConflictJSONResponse: conflict("Component type already exists")}, nil
		}
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			if validationErr.StatusCode == http.StatusUnprocessableEntity {
				return gen.CreateComponentType422JSONResponse{UnprocessableContentJSONResponse: unprocessableContent(validationErr.Msg)}, nil
			}
			return gen.CreateComponentType400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to create component type", "error", err)
		return gen.CreateComponentType500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	audit.SetResource(ctx, &audit.Resource{Namespace: request.NamespaceName, UID: string(created.UID), Name: created.Name})

	genCT, err := convert[openritiv1alpha1.ComponentType, gen.ComponentType](*created)
	if err != nil {
		h.logger.Error("Failed to convert created component type", "error", err)
		return gen.CreateComponentType500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("Component type created successfully", "namespaceName", request.NamespaceName, "componentType", created.Name)
	return gen.CreateComponentType201JSONResponse(genCT), nil
}

// GetComponentType returns details of a specific component type.
func (h *Handler) GetComponentType(
	ctx context.Context,
	request gen.GetComponentTypeRequestObject,
) (gen.GetComponentTypeResponseObject, error) {
	h.logger.Debug("GetComponentType called", "namespaceName", request.NamespaceName, "ctName", request.CtName)

	ct, err := h.services.ComponentTypeService.GetComponentType(ctx, request.NamespaceName, request.CtName)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.GetComponentType403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, componenttypesvc.ErrComponentTypeNotFound) {
			return gen.GetComponentType404JSONResponse{NotFoundJSONResponse: notFound("Component type")}, nil
		}
		h.logger.Error("Failed to get component type", "error", err)
		return gen.GetComponentType500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	genCT, err := convert[openritiv1alpha1.ComponentType, gen.ComponentType](*ct)
	if err != nil {
		h.logger.Error("Failed to convert component type", "error", err)
		return gen.GetComponentType500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.GetComponentType200JSONResponse(genCT), nil
}

// UpdateComponentType replaces an existing component type (full update).
func (h *Handler) UpdateComponentType(
	ctx context.Context,
	request gen.UpdateComponentTypeRequestObject,
) (gen.UpdateComponentTypeResponseObject, error) {
	h.logger.Info("UpdateComponentType called", "namespaceName", request.NamespaceName, "ctName", request.CtName)

	if request.Body == nil {
		return gen.UpdateComponentType400JSONResponse{BadRequestJSONResponse: badRequest("Request body is required")}, nil
	}

	ctCR, err := convert[gen.ComponentType, openritiv1alpha1.ComponentType](*request.Body)
	if err != nil {
		h.logger.Error("Failed to convert update request", "error", err)
		return gen.UpdateComponentType400JSONResponse{BadRequestJSONResponse: badRequest("Invalid request body")}, nil
	}

	// Ensure the name from the URL path is used
	ctCR.Name = request.CtName

	updated, err := h.services.ComponentTypeService.UpdateComponentType(ctx, request.NamespaceName, &ctCR)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.UpdateComponentType403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, componenttypesvc.ErrComponentTypeNotFound) {
			return gen.UpdateComponentType404JSONResponse{NotFoundJSONResponse: notFound("Component type")}, nil
		}
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			if validationErr.StatusCode == http.StatusUnprocessableEntity {
				return gen.UpdateComponentType422JSONResponse{UnprocessableContentJSONResponse: unprocessableContent(validationErr.Msg)}, nil
			}
			return gen.UpdateComponentType400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to update component type", "error", err)
		return gen.UpdateComponentType500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	audit.SetResource(ctx, &audit.Resource{Namespace: request.NamespaceName, UID: string(updated.UID), Name: updated.Name})

	genCT, err := convert[openritiv1alpha1.ComponentType, gen.ComponentType](*updated)
	if err != nil {
		h.logger.Error("Failed to convert updated component type", "error", err)
		return gen.UpdateComponentType500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("Component type updated successfully", "namespaceName", request.NamespaceName, "componentType", updated.Name)
	return gen.UpdateComponentType200JSONResponse(genCT), nil
}

// DeleteComponentType deletes a component type by name.
func (h *Handler) DeleteComponentType(
	ctx context.Context,
	request gen.DeleteComponentTypeRequestObject,
) (gen.DeleteComponentTypeResponseObject, error) {
	h.logger.Info("DeleteComponentType called", "namespaceName", request.NamespaceName, "ctName", request.CtName)

	err := h.services.ComponentTypeService.DeleteComponentType(ctx, request.NamespaceName, request.CtName)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.DeleteComponentType403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, componenttypesvc.ErrComponentTypeNotFound) {
			return gen.DeleteComponentType404JSONResponse{NotFoundJSONResponse: notFound("Component type")}, nil
		}
		h.logger.Error("Failed to delete component type", "error", err)
		return gen.DeleteComponentType500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("Component type deleted successfully", "namespaceName", request.NamespaceName, "componentType", request.CtName)
	return gen.DeleteComponentType204Response{}, nil
}

// GetComponentTypeSchema returns the parameter schema for a component type
func (h *Handler) GetComponentTypeSchema(
	ctx context.Context,
	request gen.GetComponentTypeSchemaRequestObject,
) (gen.GetComponentTypeSchemaResponseObject, error) {
	h.logger.Debug("GetComponentTypeSchema called", "namespaceName", request.NamespaceName, "ctName", request.CtName)

	rawSchema, err := h.services.ComponentTypeService.GetComponentTypeSchema(ctx, request.NamespaceName, request.CtName)
	if err != nil {
		if errors.Is(err, componenttypesvc.ErrComponentTypeNotFound) {
			return gen.GetComponentTypeSchema404JSONResponse{NotFoundJSONResponse: notFound("Component type")}, nil
		}
		if errors.Is(err, services.ErrForbidden) {
			return gen.GetComponentTypeSchema403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		h.logger.Error("Failed to get component type schema", "error", err)
		return gen.GetComponentTypeSchema500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.GetComponentTypeSchema200JSONResponse(rawSchema), nil
}
