// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package service

import (
	"context"
	"log/slog"

	authzcore "github.com/openriti-platform/openriti/internal/authz/core"
	observerAuthz "github.com/openriti-platform/openriti/internal/observer/authz"
	"github.com/openriti-platform/openriti/internal/observer/types"
)

// eventsServiceWithAuthz wraps an EventsQuerier and adds authorization checks.
type eventsServiceWithAuthz struct {
	internal EventsQuerier
	pdp      authzcore.PDP
	logger   *slog.Logger
}

var _ EventsQuerier = (*eventsServiceWithAuthz)(nil)

// NewEventsServiceWithAuthz wraps the provided EventsQuerier with authorization checks.
func NewEventsServiceWithAuthz(s EventsQuerier, pdp authzcore.PDP, logger *slog.Logger) EventsQuerier {
	return &eventsServiceWithAuthz{internal: s, pdp: pdp, logger: logger}
}

func (s *eventsServiceWithAuthz) QueryEvents(
	ctx context.Context,
	req *types.EventsQueryRequest,
) (*types.EventsQueryResponse, error) {
	resourceType, resourceName, hierarchy, err := observerAuthz.EventsScopeAuthz(req)
	if err != nil {
		return nil, err
	}
	if err := observerAuthz.CheckAuthorization(
		ctx, s.logger, s.pdp,
		observerAuthz.ActionViewEvents,
		resourceType, resourceName, hierarchy,
		observerAuthz.SearchScopeAuthzContext(req.SearchScope),
	); err != nil {
		return nil, err
	}
	return s.internal.QueryEvents(ctx, req)
}
