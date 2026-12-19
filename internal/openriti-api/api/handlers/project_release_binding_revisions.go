// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"context"
	"errors"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/bindingrevision"
	projectreleasebindingsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/projectreleasebinding"
)

// ListProjectReleaseBindingRevisions returns the revision history of a project's release bindings.
func (h *Handler) ListProjectReleaseBindingRevisions(
	ctx context.Context,
	request gen.ListProjectReleaseBindingRevisionsRequestObject,
) (gen.ListProjectReleaseBindingRevisionsResponseObject, error) {
	h.logger.Debug("ListProjectReleaseBindingRevisions called", "namespaceName", request.NamespaceName,
		"project", request.Params.Project)

	environment := ""
	if request.Params.Environment != nil {
		environment = *request.Params.Environment
	}
	opts := NormalizeListOptions(request.Params.Limit, request.Params.Cursor, nil)

	binding := ""
	if request.Params.Binding != nil {
		binding = *request.Params.Binding
	}

	result, err := h.services.ProjectReleaseBindingService.ListProjectReleaseBindingRevisions(ctx, request.NamespaceName,
		request.Params.Project, environment, binding, opts)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.ListProjectReleaseBindingRevisions403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, projectreleasebindingsvc.ErrProjectNotFound) {
			return gen.ListProjectReleaseBindingRevisions404JSONResponse{NotFoundJSONResponse: notFound("Project")}, nil
		}
		if validationErr, ok := errors.AsType[*services.ValidationError](err); ok {
			return gen.ListProjectReleaseBindingRevisions400JSONResponse{BadRequestJSONResponse: badRequest(validationErr.Msg)}, nil
		}
		h.logger.Error("Failed to list project release binding revisions", "error", err)
		return gen.ListProjectReleaseBindingRevisions500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	items, err := convertList[openritiv1alpha1.ProjectReleaseBindingRevision, gen.ProjectReleaseBindingRevision](result.Items)
	if err != nil {
		h.logger.Error("Failed to convert project release binding revisions", "error", err)
		return gen.ListProjectReleaseBindingRevisions500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}
	return gen.ListProjectReleaseBindingRevisions200JSONResponse{Items: items, Pagination: ToPagination(result)}, nil
}

// GetProjectReleaseBindingRevision returns one project release binding revision.
func (h *Handler) GetProjectReleaseBindingRevision(
	ctx context.Context,
	request gen.GetProjectReleaseBindingRevisionRequestObject,
) (gen.GetProjectReleaseBindingRevisionResponseObject, error) {
	h.logger.Debug("GetProjectReleaseBindingRevision called", "namespaceName", request.NamespaceName,
		"revision", request.ProjectReleaseBindingRevisionName)

	rev, err := h.services.ProjectReleaseBindingService.GetProjectReleaseBindingRevision(ctx, request.NamespaceName,
		request.ProjectReleaseBindingRevisionName)
	if err != nil {
		if errors.Is(err, services.ErrForbidden) {
			return gen.GetProjectReleaseBindingRevision403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		}
		if errors.Is(err, bindingrevision.ErrRevisionNotFound) {
			return gen.GetProjectReleaseBindingRevision404JSONResponse{NotFoundJSONResponse: notFound("Project release binding revision")}, nil
		}
		h.logger.Error("Failed to get project release binding revision", "error", err)
		return gen.GetProjectReleaseBindingRevision500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	genRev, err := convert[openritiv1alpha1.ProjectReleaseBindingRevision, gen.ProjectReleaseBindingRevision](*rev)
	if err != nil {
		h.logger.Error("Failed to convert project release binding revision", "error", err)
		return gen.GetProjectReleaseBindingRevision500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}
	return gen.GetProjectReleaseBindingRevision200JSONResponse(genRev), nil
}

// RollbackProjectReleaseBinding restores the binding spec recorded by an earlier revision.
func (h *Handler) RollbackProjectReleaseBinding(
	ctx context.Context,
	request gen.RollbackProjectReleaseBindingRequestObject,
) (gen.RollbackProjectReleaseBindingResponseObject, error) {
	h.logger.Info("RollbackProjectReleaseBinding called", "namespaceName", request.NamespaceName,
		"resourceReleaseBindingName", request.ProjectReleaseBindingName)

	req, invalid := toRollbackRequest(request.Body)
	// Audited before validation, so a rejected call is marked with its dryRun too.
	setRollbackAuditResource(ctx, request.NamespaceName, request.ProjectReleaseBindingName, req)
	if invalid != "" {
		return gen.RollbackProjectReleaseBinding400JSONResponse{BadRequestJSONResponse: badRequest(invalid)}, nil
	}

	result, err := h.services.ProjectReleaseBindingService.RollbackProjectReleaseBinding(ctx, request.NamespaceName,
		request.ProjectReleaseBindingName, req)
	if err != nil {
		outcome, body, msg := classifyRollbackError(err, projectreleasebindingsvc.ErrProjectReleaseBindingNotFound)
		switch outcome {
		case rollbackForbidden:
			return gen.RollbackProjectReleaseBinding403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		case rollbackNotFound:
			return gen.RollbackProjectReleaseBinding404JSONResponse{RollbackNotFoundJSONResponse: gen.RollbackNotFoundJSONResponse(body)}, nil
		case rollbackConflict:
			return gen.RollbackProjectReleaseBinding409JSONResponse{RollbackConflictJSONResponse: gen.RollbackConflictJSONResponse(body)}, nil
		case rollbackBadRequest:
			return gen.RollbackProjectReleaseBinding400JSONResponse{BadRequestJSONResponse: badRequest(msg)}, nil
		default:
			h.logger.Error("Failed to roll back project release binding", "error", err)
			return gen.RollbackProjectReleaseBinding500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
		}
	}

	setRollbackAuditResult(ctx, request.NamespaceName, request.ProjectReleaseBindingName, req, result)
	return gen.RollbackProjectReleaseBinding200JSONResponse(toRollbackResponse(result)), nil
}

// DeleteProjectReleaseBindingRevision deletes one inactive revision from a binding's history.
func (h *Handler) DeleteProjectReleaseBindingRevision(
	ctx context.Context,
	request gen.DeleteProjectReleaseBindingRevisionRequestObject,
) (gen.DeleteProjectReleaseBindingRevisionResponseObject, error) {
	h.logger.Info("DeleteProjectReleaseBindingRevision called", "namespaceName", request.NamespaceName,
		"revision", request.ProjectReleaseBindingRevisionName)

	req := bindingrevision.DeleteRequest{}
	if request.Params.Binding != nil {
		req.Binding = *request.Params.Binding
	}
	if request.Params.DryRun != nil {
		req.DryRun = *request.Params.DryRun
	}
	setDryRunAuditResource(ctx, request.NamespaceName, request.ProjectReleaseBindingRevisionName, req.DryRun)

	result, err := h.services.ProjectReleaseBindingService.DeleteProjectReleaseBindingRevision(ctx, request.NamespaceName,
		request.ProjectReleaseBindingRevisionName, req)
	if err != nil {
		outcome, body := classifyDeleteRevisionError(err, projectreleasebindingsvc.ErrProjectReleaseBindingNotFound)
		switch outcome {
		case rollbackForbidden:
			return gen.DeleteProjectReleaseBindingRevision403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		case rollbackNotFound:
			return gen.DeleteProjectReleaseBindingRevision404JSONResponse{NotFoundJSONResponse: gen.NotFoundJSONResponse(body)}, nil
		case rollbackConflict:
			return gen.DeleteProjectReleaseBindingRevision409JSONResponse{RevisionDeleteConflictJSONResponse: gen.RevisionDeleteConflictJSONResponse(body)}, nil
		default:
			h.logger.Error("Failed to delete project release binding revision", "error", err)
			return gen.DeleteProjectReleaseBindingRevision500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
		}
	}

	return gen.DeleteProjectReleaseBindingRevision200JSONResponse(toDeleteRevisionResponse(result)), nil
}
