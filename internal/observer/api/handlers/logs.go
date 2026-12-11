// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/openchoreo/openchoreo/internal/observer/api/gen"
	observerAuthz "github.com/openchoreo/openchoreo/internal/observer/authz"
	"github.com/openchoreo/openchoreo/internal/observer/service"
	"github.com/openchoreo/openchoreo/internal/observer/types"
	"github.com/openchoreo/openchoreo/pkg/observability"
)

// QueryLogs handles POST /api/v1/logs/query
func (h *Handler) QueryLogs(
	ctx context.Context,
	request gen.QueryLogsRequestObject,
) (gen.QueryLogsResponseObject, error) {
	if request.Body == nil {
		return errorResponse(http.StatusBadRequest, gen.BadRequest, "", "Invalid request format"), nil
	}

	req, err := toTypesLogsQuery(*request.Body)
	if err != nil {
		h.logger.Error("Failed to bind request", "error", err)
		return errorResponse(http.StatusBadRequest, gen.BadRequest, "", "Invalid request format"), nil
	}

	// Validate request
	if err := ValidateLogsQueryRequest(req); err != nil {
		h.logger.Debug("Validation failed", "error", err)
		errorCode := ""
		var invalid *invalidRegexPhraseError
		if errors.As(err, &invalid) {
			errorCode = types.ErrorCodeV1LogsInvalidRegexPhrase
		}
		return errorResponse(http.StatusBadRequest, gen.BadRequest, errorCode, err.Error()), nil
	}

	if h.logsService == nil {
		h.logger.Error("Logs service is not initialized")
		return errorResponse(
			http.StatusInternalServerError,
			gen.InternalServerError,
			types.ErrorCodeV1LogsServiceNotReady,
			"Logs service is not initialized",
		), nil
	}

	result, err := h.logsService.QueryLogs(ctx, req)
	if err != nil {
		if errors.Is(err, observerAuthz.ErrAuthzForbidden) {
			return errorResponse(http.StatusForbidden, gen.Forbidden, "", "Access denied"), nil
		}
		if errors.Is(err, observerAuthz.ErrAuthzUnauthorized) {
			return errorResponse(http.StatusUnauthorized, gen.Unauthorized, "", "Unauthorized"), nil
		}
		if resp, ok := scopeNotFoundResponse(err); ok {
			return resp, nil
		}
		if errors.Is(err, service.ErrReleaseLineNotSupported) {
			return errorResponse(http.StatusNotImplemented, gen.NotImplemented,
				types.ErrorCodeV1LogsReleaseLineNotSupported, err.Error()), nil
		}
		if errors.Is(err, service.ErrResourceScopeNotSupported) {
			return errorResponse(http.StatusNotImplemented, gen.NotImplemented,
				types.ErrorCodeV1LogsResourceScopeNotSupported, err.Error()), nil
		}
		if errors.Is(err, service.ErrRegexPhraseNotSupported) {
			return errorResponse(http.StatusNotImplemented, gen.NotImplemented,
				types.ErrorCodeV1LogsRegexPhraseNotSupported, err.Error()), nil
		}
		var rejected *service.RegexPhraseRejectedError
		if errors.As(err, &rejected) {
			return errorResponse(http.StatusBadRequest, gen.BadRequest,
				types.ErrorCodeV1LogsInvalidRegexPhrase, rejected.Error()), nil
		}
		h.logger.Error("Failed to query logs", "error", err)
		errorCode := types.ErrorCodeV1LogsInternalGeneric
		switch {
		case errors.Is(err, service.ErrScopeAuthFailed):
			return errorResponse(
				http.StatusInternalServerError,
				gen.InternalServerError,
				types.ErrorCodeV1ScopeAuthFailed,
				"",
			), nil
		case errors.Is(err, service.ErrLogsResolveSearchScope):
			errorCode = types.ErrorCodeV1LogsResolverFailed
		case errors.Is(err, service.ErrLogsRetrieval):
			errorCode = types.ErrorCodeV1LogsRetrievalFailed
		}
		return errorResponse(
			http.StatusInternalServerError,
			gen.InternalServerError,
			errorCode,
			"Failed to retrieve logs",
		), nil
	}

	// Adapters with regexPhrase support confirm it on every response, so clients can tell from
	// any query whether this environment's logs module supports regexPhrase.
	resp := jsonResponse(http.StatusOK, result)
	if result.RegexPhraseApplied {
		resp.header = http.Header{}
		resp.header.Set(observability.RegexPhraseAppliedHeader, "true")
	}
	return resp, nil
}
