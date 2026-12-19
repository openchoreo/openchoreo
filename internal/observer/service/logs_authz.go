// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package service

import (
	"context"
	"log/slog"

	authzcore "github.com/openriti-platform/openriti/internal/authz/core"
	observerAuthz "github.com/openriti-platform/openriti/internal/observer/authz"
	"github.com/openriti-platform/openriti/internal/observer/types"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
)

// logsServiceWithAuthz wraps a LogsQuerier and adds authorization checks.
// Both the HTTP handlers and the MCP handler should use this via NewLogsServiceWithAuthz.
// Other services that call LogsQuerier internally should use the unwrapped service directly.
type logsServiceWithAuthz struct {
	internal LogsQuerier
	pdp      authzcore.PDP
	logger   *slog.Logger
}

var _ LogsQuerier = (*logsServiceWithAuthz)(nil)

// NewLogsServiceWithAuthz wraps the provided LogsQuerier with authorization checks.
func NewLogsServiceWithAuthz(s LogsQuerier, pdp authzcore.PDP, logger *slog.Logger) LogsQuerier {
	return &logsServiceWithAuthz{internal: s, pdp: pdp, logger: logger}
}

func (s *logsServiceWithAuthz) QueryLogs(ctx context.Context, req *types.LogsQueryRequest) (*types.LogsQueryResponse, error) {
	audit.SetRequest(ctx, logsQueryParameters(req))
	resourceType, resourceName, hierarchy, err := observerAuthz.LogsScopeAuthz(req)
	if err != nil {
		return nil, err
	}
	if err := observerAuthz.CheckAuthorization(
		ctx, s.logger, s.pdp,
		observerAuthz.ActionViewLogs,
		resourceType, resourceName, hierarchy,
		observerAuthz.SearchScopeAuthzContext(req.SearchScope),
	); err != nil {
		return nil, err
	}
	resp, err := s.internal.QueryLogs(ctx, req)
	if err != nil {
		return nil, err
	}
	audit.SetReturned(ctx, audit.Returned{Count: len(resp.Logs)})
	return resp, nil
}
