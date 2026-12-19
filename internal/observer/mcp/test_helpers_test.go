// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/openriti-platform/openriti/internal/observer/service"
	servicemocks "github.com/openriti-platform/openriti/internal/observer/service/mocks"
)

// handlerTestDeps holds dependencies for building an MCPHandler in unit tests.
type handlerTestDeps struct {
	logs         service.LogsQuerier
	platformLogs service.PlatformLogsQuerier
	events       service.EventsQuerier
	metrics      service.MetricsQuerier
	alerts       service.AlertIncidentService
	traces       service.TracesQuerier
	finops       service.FinOpsQuerier
	auditLogs    service.AuditLogsQuerier
	insights     service.DeliveryInsightsService
}

// newTestMCPHandler builds an MCPHandler with mockery mocks by default; options override individual deps.
func newTestMCPHandler(t *testing.T, opts ...func(*handlerTestDeps)) *MCPHandler {
	t.Helper()

	d := handlerTestDeps{
		logs:         servicemocks.NewMockLogsQuerier(t),
		platformLogs: servicemocks.NewMockPlatformLogsQuerier(t),
		events:       servicemocks.NewMockEventsQuerier(t),
		metrics:      servicemocks.NewMockMetricsQuerier(t),
		alerts:       servicemocks.NewMockAlertIncidentService(t),
		traces:       servicemocks.NewMockTracesQuerier(t),
		finops:       servicemocks.NewMockFinOpsQuerier(t),
		auditLogs:    servicemocks.NewMockAuditLogsQuerier(t),
		insights:     servicemocks.NewMockDeliveryInsightsService(t),
	}
	for _, o := range opts {
		o(&d)
	}

	logger := slog.Default()
	healthSvc, err := service.NewHealthService(logger)
	require.NoError(t, err)

	h, err := NewMCPHandler(healthSvc, d.logs, d.platformLogs, d.events, d.metrics, d.alerts, d.traces,
		d.finops, d.auditLogs, d.insights, logger)
	require.NoError(t, err)
	return h
}

func withLogsService(s service.LogsQuerier) func(*handlerTestDeps) {
	return func(d *handlerTestDeps) { d.logs = s }
}

func withPlatformLogsService(s service.PlatformLogsQuerier) func(*handlerTestDeps) {
	return func(d *handlerTestDeps) { d.platformLogs = s }
}

func withEventsService(s service.EventsQuerier) func(*handlerTestDeps) {
	return func(d *handlerTestDeps) { d.events = s }
}

func withMetricsService(s service.MetricsQuerier) func(*handlerTestDeps) {
	return func(d *handlerTestDeps) { d.metrics = s }
}

func withAlertIncidentService(s service.AlertIncidentService) func(*handlerTestDeps) {
	return func(d *handlerTestDeps) { d.alerts = s }
}

func withTracesService(s service.TracesQuerier) func(*handlerTestDeps) {
	return func(d *handlerTestDeps) { d.traces = s }
}

func withFinOpsService(s service.FinOpsQuerier) func(*handlerTestDeps) {
	return func(d *handlerTestDeps) { d.finops = s }
}

func withAuditLogsService(s service.AuditLogsQuerier) func(*handlerTestDeps) {
	return func(d *handlerTestDeps) { d.auditLogs = s }
}

func withDeliveryInsightsService(s service.DeliveryInsightsService) func(*handlerTestDeps) {
	return func(d *handlerTestDeps) { d.insights = s }
}
