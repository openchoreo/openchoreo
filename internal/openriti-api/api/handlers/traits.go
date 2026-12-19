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
	traitsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/trait"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
)

// ListTraits returns a paginated list of traits within a namespace.
func (h *Handler) ListTraits(
	ctx context.Context,
	request gen.ListTraitsRequestObject,
) (gen.ListTraitsResponseObject, error) {
	h.logger.Debug("ListTraits called", "namespaceName", request.NamespaceName)

	opts := NormalizeListOptions(request.Params.Limit, request.Params.Cursor, request.Params.LabelSelector)

	result, err := h.services.TraitService.ListTraits(ctx, request.NamespaceName, opts)
	if err != nil {
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			return gen.ListTraits400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to list traits", "error", err)
		return gen.ListTraits500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	items, err := convertList[openritiv1alpha1.Trait, gen.Trait](result.Items)
	if err != nil {
		h.logger.Error("Failed to convert traits", "error", err)
		return gen.ListTraits500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.ListTraits200JSONResponse{
		Items:      items,
		Pagination: ToPagination(result),
	}, nil
}

// CreateTrait creates a new trait within a namespace.
func (h *Handler) CreateTrait(
	ctx context.Context,
	request gen.CreateTraitRequestObject,
) (gen.CreateTraitResponseObject, error) {
	h.logger.Info("CreateTrait called", "namespaceName", request.NamespaceName)

	if request.Body == nil {
		return gen.CreateTrait400JSONResponse{BadRequestJSONResponse: badRequest("Request body is required")}, nil
	}

	tCR, err := convert[gen.Trait, openritiv1alpha1.Trait](*request.Body)
	if err != nil {
		h.logger.Error("Failed to convert create request", "error", err)
		return gen.CreateTrait400JSONResponse{BadRequestJSONResponse: badRequest("Invalid request body")}, nil
	}

	created, err := h.services.TraitService.CreateTrait(ctx, request.NamespaceName, &tCR)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.CreateTrait403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, traitsvc.ErrTraitAlreadyExists) {
			return gen.CreateTrait409JSONResponse{ConflictJSONResponse: conflict("Trait already exists")}, nil
		}
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			if validationErr.StatusCode == http.StatusUnprocessableEntity {
				return gen.CreateTrait422JSONResponse{UnprocessableContentJSONResponse: unprocessableContent(validationErr.Msg)}, nil
			}
			return gen.CreateTrait400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to create trait", "error", err)
		return gen.CreateTrait500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	audit.SetResource(ctx, &audit.Resource{Namespace: request.NamespaceName, UID: string(created.UID), Name: created.Name})

	genTrait, err := convert[openritiv1alpha1.Trait, gen.Trait](*created)
	if err != nil {
		h.logger.Error("Failed to convert created trait", "error", err)
		return gen.CreateTrait500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("Trait created successfully", "namespaceName", request.NamespaceName, "trait", created.Name)
	return gen.CreateTrait201JSONResponse(genTrait), nil
}

// GetTrait returns details of a specific trait.
func (h *Handler) GetTrait(
	ctx context.Context,
	request gen.GetTraitRequestObject,
) (gen.GetTraitResponseObject, error) {
	h.logger.Debug("GetTrait called", "namespaceName", request.NamespaceName, "traitName", request.TraitName)

	t, err := h.services.TraitService.GetTrait(ctx, request.NamespaceName, request.TraitName)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.GetTrait403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, traitsvc.ErrTraitNotFound) {
			return gen.GetTrait404JSONResponse{NotFoundJSONResponse: notFound("Trait")}, nil
		}
		h.logger.Error("Failed to get trait", "error", err)
		return gen.GetTrait500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	genTrait, err := convert[openritiv1alpha1.Trait, gen.Trait](*t)
	if err != nil {
		h.logger.Error("Failed to convert trait", "error", err)
		return gen.GetTrait500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.GetTrait200JSONResponse(genTrait), nil
}

// UpdateTrait replaces an existing trait (full update).
func (h *Handler) UpdateTrait(
	ctx context.Context,
	request gen.UpdateTraitRequestObject,
) (gen.UpdateTraitResponseObject, error) {
	h.logger.Info("UpdateTrait called", "namespaceName", request.NamespaceName, "traitName", request.TraitName)

	if request.Body == nil {
		return gen.UpdateTrait400JSONResponse{BadRequestJSONResponse: badRequest("Request body is required")}, nil
	}

	tCR, err := convert[gen.Trait, openritiv1alpha1.Trait](*request.Body)
	if err != nil {
		h.logger.Error("Failed to convert update request", "error", err)
		return gen.UpdateTrait400JSONResponse{BadRequestJSONResponse: badRequest("Invalid request body")}, nil
	}

	// Ensure the name from the URL path is used
	tCR.Name = request.TraitName

	updated, err := h.services.TraitService.UpdateTrait(ctx, request.NamespaceName, &tCR)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.UpdateTrait403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, traitsvc.ErrTraitNotFound) {
			return gen.UpdateTrait404JSONResponse{NotFoundJSONResponse: notFound("Trait")}, nil
		}
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			if validationErr.StatusCode == http.StatusUnprocessableEntity {
				return gen.UpdateTrait422JSONResponse{UnprocessableContentJSONResponse: unprocessableContent(validationErr.Msg)}, nil
			}
			return gen.UpdateTrait400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to update trait", "error", err)
		return gen.UpdateTrait500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	audit.SetResource(ctx, &audit.Resource{Namespace: request.NamespaceName, UID: string(updated.UID), Name: updated.Name})

	genTrait, err := convert[openritiv1alpha1.Trait, gen.Trait](*updated)
	if err != nil {
		h.logger.Error("Failed to convert updated trait", "error", err)
		return gen.UpdateTrait500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("Trait updated successfully", "namespaceName", request.NamespaceName, "trait", updated.Name)
	return gen.UpdateTrait200JSONResponse(genTrait), nil
}

// DeleteTrait deletes a trait by name.
func (h *Handler) DeleteTrait(
	ctx context.Context,
	request gen.DeleteTraitRequestObject,
) (gen.DeleteTraitResponseObject, error) {
	h.logger.Info("DeleteTrait called", "namespaceName", request.NamespaceName, "traitName", request.TraitName)

	err := h.services.TraitService.DeleteTrait(ctx, request.NamespaceName, request.TraitName)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.DeleteTrait403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, traitsvc.ErrTraitNotFound) {
			return gen.DeleteTrait404JSONResponse{NotFoundJSONResponse: notFound("Trait")}, nil
		}
		h.logger.Error("Failed to delete trait", "error", err)
		return gen.DeleteTrait500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	h.logger.Info("Trait deleted successfully", "namespaceName", request.NamespaceName, "trait", request.TraitName)
	return gen.DeleteTrait204Response{}, nil
}

// GetTraitSchema returns the parameter schema for a trait
func (h *Handler) GetTraitSchema(
	ctx context.Context,
	request gen.GetTraitSchemaRequestObject,
) (gen.GetTraitSchemaResponseObject, error) {
	h.logger.Debug("GetTraitSchema called", "namespaceName", request.NamespaceName, "traitName", request.TraitName)

	rawSchema, err := h.services.TraitService.GetTraitSchema(ctx, request.NamespaceName, request.TraitName)
	if err != nil {
		if errors.Is(err, traitsvc.ErrTraitNotFound) {
			return gen.GetTraitSchema404JSONResponse{NotFoundJSONResponse: notFound("Trait")}, nil
		}
		if errors.Is(err, services.ErrForbidden) {
			return gen.GetTraitSchema403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		h.logger.Error("Failed to get trait schema", "error", err)
		return gen.GetTraitSchema500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.GetTraitSchema200JSONResponse(rawSchema), nil
}
