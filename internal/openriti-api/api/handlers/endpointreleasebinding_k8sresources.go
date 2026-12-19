// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"context"
	"errors"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
	"github.com/openriti-platform/openriti/internal/openriti-api/models"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	k8sresourcessvc "github.com/openriti-platform/openriti/internal/openriti-api/services/k8sresources"
)

// GetEndpointReleaseBindingK8sResourceTree returns all live Kubernetes resources deployed by the
// releases owned by an endpoint release binding.
func (h *Handler) GetEndpointReleaseBindingK8sResourceTree(
	ctx context.Context,
	request gen.GetEndpointReleaseBindingK8sResourceTreeRequestObject,
) (gen.GetEndpointReleaseBindingK8sResourceTreeResponseObject, error) {
	h.logger.Debug("GetEndpointReleaseBindingK8sResourceTree called",
		"namespace", request.NamespaceName,
		"endpointReleaseBinding", request.EndpointReleaseBindingName)

	result, err := h.services.K8sResourcesService.GetEndpointResourceTree(ctx, request.NamespaceName, request.EndpointReleaseBindingName)
	if err != nil {
		return h.handleEndpointK8sResourceTreeError(err)
	}

	genReleases := make([]gen.ReleaseResourceTree, 0, len(result.RenderedReleases))
	for _, r := range result.RenderedReleases {
		nodes, err := convertList[models.ResourceNode, gen.ResourceNode](r.Nodes)
		if err != nil {
			h.logger.Error("Failed to convert resource nodes", "error", err)
			return gen.GetEndpointReleaseBindingK8sResourceTree500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
		}
		entry := gen.ReleaseResourceTree{
			Name:        r.Name,
			TargetPlane: gen.ReleaseResourceTreeTargetPlane(r.TargetPlane),
			Nodes:       nodes,
		}

		if r.Release != nil {
			genRelease, err := convert[openritiv1alpha1.RenderedRelease, gen.RenderedRelease](*r.Release)
			if err != nil {
				h.logger.Error("Failed to convert rendered release", "error", err)
				return gen.GetEndpointReleaseBindingK8sResourceTree500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
			}
			entry.RenderedRelease = &genRelease
		}

		genReleases = append(genReleases, entry)
	}

	return gen.GetEndpointReleaseBindingK8sResourceTree200JSONResponse{
		RenderedReleases: genReleases,
	}, nil
}

// GetEndpointReleaseBindingK8sResourceEvents returns Kubernetes events for a specific resource
// in the endpoint release binding's resource tree.
func (h *Handler) GetEndpointReleaseBindingK8sResourceEvents(
	ctx context.Context,
	request gen.GetEndpointReleaseBindingK8sResourceEventsRequestObject,
) (gen.GetEndpointReleaseBindingK8sResourceEventsResponseObject, error) {
	h.logger.Debug("GetEndpointReleaseBindingK8sResourceEvents called",
		"namespace", request.NamespaceName,
		"endpointReleaseBinding", request.EndpointReleaseBindingName,
		"kind", request.Params.Kind,
		"name", request.Params.Name)

	group := ""
	if request.Params.Group != nil {
		group = *request.Params.Group
	}

	resp, err := h.services.K8sResourcesService.GetEndpointResourceEvents(
		ctx,
		request.NamespaceName,
		request.EndpointReleaseBindingName,
		group,
		request.Params.Version,
		request.Params.Kind,
		request.Params.Name,
	)
	if err != nil {
		return h.handleEndpointK8sResourceEventsError(err)
	}

	result, err := convert[models.ResourceEventsResponse, gen.ResourceEventsResponse](*resp)
	if err != nil {
		h.logger.Error("Failed to convert resource events response", "error", err)
		return gen.GetEndpointReleaseBindingK8sResourceEvents500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	return gen.GetEndpointReleaseBindingK8sResourceEvents200JSONResponse(result), nil
}

func (h *Handler) handleEndpointK8sResourceTreeError(err error) (gen.GetEndpointReleaseBindingK8sResourceTreeResponseObject, error) {
	if errors.Is(err, services.ErrForbidden) {
		return gen.GetEndpointReleaseBindingK8sResourceTree403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
	}
	if errors.Is(err, k8sresourcessvc.ErrEndpointReleaseBindingNotFound) {
		return gen.GetEndpointReleaseBindingK8sResourceTree404JSONResponse{NotFoundJSONResponse: notFound("EndpointReleaseBinding")}, nil
	}
	if errors.Is(err, k8sresourcessvc.ErrEnvironmentNotFound) {
		return gen.GetEndpointReleaseBindingK8sResourceTree404JSONResponse{NotFoundJSONResponse: notFound("Environment")}, nil
	}
	h.logger.Error("Failed to get endpoint k8s resource tree", "error", err)
	return gen.GetEndpointReleaseBindingK8sResourceTree500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
}

func (h *Handler) handleEndpointK8sResourceEventsError(err error) (gen.GetEndpointReleaseBindingK8sResourceEventsResponseObject, error) {
	if errors.Is(err, services.ErrForbidden) {
		return gen.GetEndpointReleaseBindingK8sResourceEvents403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
	}
	if errors.Is(err, k8sresourcessvc.ErrEndpointReleaseBindingNotFound) {
		return gen.GetEndpointReleaseBindingK8sResourceEvents404JSONResponse{NotFoundJSONResponse: notFound("EndpointReleaseBinding")}, nil
	}
	if errors.Is(err, k8sresourcessvc.ErrEnvironmentNotFound) {
		return gen.GetEndpointReleaseBindingK8sResourceEvents404JSONResponse{NotFoundJSONResponse: notFound("Environment")}, nil
	}
	if errors.Is(err, k8sresourcessvc.ErrResourceNotFound) {
		return gen.GetEndpointReleaseBindingK8sResourceEvents404JSONResponse{NotFoundJSONResponse: notFound("Resource")}, nil
	}
	// An incomplete tree walk or an ambiguous identity is not a "resource does not
	// exist": report a server error, never a 404.
	if errors.Is(err, k8sresourcessvc.ErrResourceTreeIncomplete) || errors.Is(err, k8sresourcessvc.ErrResourceMatchAmbiguous) {
		h.logger.Warn("Cannot resolve endpoint resource for events", "error", err)
		return gen.GetEndpointReleaseBindingK8sResourceEvents500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}
	h.logger.Error("Failed to get endpoint k8s resource events", "error", err)
	return gen.GetEndpointReleaseBindingK8sResourceEvents500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
}
