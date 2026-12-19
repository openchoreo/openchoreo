// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"context"
	"errors"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
	svcerrors "github.com/openriti-platform/openriti/internal/openriti-api/services"
	componentsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/component"
	workflowrunsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/workflowrun"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
)

// CreateComponentWorkflowRun starts a run of the component's workflow, applying the release
// line's workflow parameter overrides when the component uses release lines.
func (h *Handler) CreateComponentWorkflowRun(
	ctx context.Context,
	request gen.CreateComponentWorkflowRunRequestObject,
) (gen.CreateComponentWorkflowRunResponseObject, error) {
	h.logger.Info("CreateComponentWorkflowRun called", "namespaceName", request.NamespaceName, "component", request.ComponentName)

	var releaseLine, commit string
	if request.Body != nil {
		if request.Body.ReleaseLine != nil {
			releaseLine = *request.Body.ReleaseLine
		}
		if request.Body.Commit != nil {
			commit = *request.Body.Commit
		}
	}

	triggered, err := h.services.WorkflowRunService.TriggerWorkflow(ctx, request.NamespaceName, "", request.ComponentName, commit, releaseLine)
	if err != nil {
		switch {
		case errors.Is(err, svcerrors.ErrForbidden):
			return gen.CreateComponentWorkflowRun403JSONResponse{ForbiddenJSONResponse: forbidden()}, nil
		case errors.Is(err, componentsvc.ErrComponentNotFound):
			return gen.CreateComponentWorkflowRun404JSONResponse{NotFoundJSONResponse: notFound("Component")}, nil
		case errors.Is(err, workflowrunsvc.ErrReleaseLineNotFound):
			return gen.CreateComponentWorkflowRun404JSONResponse{NotFoundJSONResponse: notFound("ReleaseLine")}, nil
		case errors.Is(err, workflowrunsvc.ErrInvalidCommitSHA):
			return gen.CreateComponentWorkflowRun400JSONResponse{BadRequestJSONResponse: badRequest(err.Error())}, nil
		}
		h.logger.Error("Failed to trigger component workflow run", "error", err)
		return gen.CreateComponentWorkflowRun500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	wfRun, err := h.services.WorkflowRunService.GetWorkflowRun(ctx, request.NamespaceName, triggered.Name)
	if err != nil {
		h.logger.Error("Failed to get triggered workflow run", "error", err, "workflowRun", triggered.Name)
		return gen.CreateComponentWorkflowRun500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}

	audit.SetResource(ctx, &audit.Resource{Namespace: request.NamespaceName, UID: string(wfRun.UID), Name: wfRun.Name})

	genWfRun, err := convert[openritiv1alpha1.WorkflowRun, gen.WorkflowRun](*wfRun)
	if err != nil {
		h.logger.Error("Failed to convert workflow run", "error", err)
		return gen.CreateComponentWorkflowRun500JSONResponse{InternalErrorJSONResponse: internalError()}, nil
	}
	return gen.CreateComponentWorkflowRun201JSONResponse(genWfRun), nil
}
