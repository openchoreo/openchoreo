// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/openriti-platform/openriti/internal/observer/api/gen"
	apihandlers "github.com/openriti-platform/openriti/internal/observer/api/handlers"
	"github.com/openriti-platform/openriti/internal/observer/service"
	"github.com/openriti-platform/openriti/internal/observer/types"
)

type MCPHandler struct {
	healthService           *service.HealthService
	logsService             service.LogsQuerier
	platformLogsService     service.PlatformLogsQuerier
	eventsService           service.EventsQuerier
	metricsService          service.MetricsQuerier
	alertIncidentService    service.AlertIncidentService
	tracesService           service.TracesQuerier
	finopsService           service.FinOpsQuerier
	auditLogsService        service.AuditLogsQuerier
	deliveryInsightsService service.DeliveryInsightsService
	// environments lets the DORA tools default to production; see
	// dora_environments.go. Optional, set through WithEnvironmentLister.
	environments EnvironmentLister
	// authorizer checks the caller before environments are listed. It is set
	// whenever environments is.
	authorizer scopeAuthorizer
	logger     *slog.Logger
}

func NewMCPHandler(
	healthService *service.HealthService,
	logsService service.LogsQuerier,
	platformLogsService service.PlatformLogsQuerier,
	eventsService service.EventsQuerier,
	metricsService service.MetricsQuerier,
	alertIncidentService service.AlertIncidentService,
	tracesService service.TracesQuerier,
	finopsService service.FinOpsQuerier,
	auditLogsService service.AuditLogsQuerier,
	deliveryInsightsService service.DeliveryInsightsService,
	logger *slog.Logger,
) (*MCPHandler, error) {
	if healthService == nil {
		return nil, fmt.Errorf("missing healthService")
	}
	if logsService == nil {
		return nil, fmt.Errorf("missing logsService")
	}
	if platformLogsService == nil {
		return nil, fmt.Errorf("missing platformLogsService")
	}
	if eventsService == nil {
		return nil, fmt.Errorf("missing eventsService")
	}
	if metricsService == nil {
		return nil, fmt.Errorf("missing metricsService")
	}
	if alertIncidentService == nil {
		return nil, fmt.Errorf("missing alertIncidentService")
	}
	if tracesService == nil {
		return nil, fmt.Errorf("missing tracesService")
	}
	if finopsService == nil {
		return nil, fmt.Errorf("missing finopsService")
	}
	if auditLogsService == nil {
		return nil, fmt.Errorf("missing auditLogsService")
	}
	if deliveryInsightsService == nil {
		return nil, fmt.Errorf("missing deliveryInsightsService")
	}
	if logger == nil {
		return nil, fmt.Errorf("missing logger")
	}
	return &MCPHandler{
		healthService:           healthService,
		logsService:             logsService,
		platformLogsService:     platformLogsService,
		eventsService:           eventsService,
		metricsService:          metricsService,
		alertIncidentService:    alertIncidentService,
		tracesService:           tracesService,
		finopsService:           finopsService,
		auditLogsService:        auditLogsService,
		deliveryInsightsService: deliveryInsightsService,
		logger:                  logger,
	}, nil
}

func (h *MCPHandler) QueryComponentLogs(ctx context.Context, namespace, project, component, environment, releaseLine string, allReleaseLines bool,
	startTime, endTime, searchPhrase string, logLevels []string, limit int, sortOrder string) (any, error) {
	limit, sortOrder, logLevels = setDefaults(limit, sortOrder, logLevels)
	if err := validateTimeRange(startTime, endTime); err != nil {
		return nil, err
	}
	req := &types.LogsQueryRequest{
		SearchScope: &types.SearchScope{
			Component: &types.ComponentSearchScope{
				Namespace:       namespace,
				Project:         project,
				Component:       component,
				Environment:     environment,
				ReleaseLine:     releaseLine,
				AllReleaseLines: allReleaseLines,
			},
		},
		StartTime:    startTime,
		EndTime:      endTime,
		SearchPhrase: searchPhrase,
		LogLevels:    logLevels,
		Limit:        limit,
		SortOrder:    sortOrder,
	}
	resp, err := h.logsService.QueryLogs(ctx, req)
	return auditedResult(ctx, resp, err)
}

func (h *MCPHandler) QueryResourceLogs(ctx context.Context, namespace, project, resource, environment,
	startTime, endTime, searchPhrase string, logLevels []string, limit int, sortOrder string) (any, error) {
	limit, sortOrder, logLevels = setDefaults(limit, sortOrder, logLevels)
	scope, err := newResourceScope(namespace, project, resource, environment)
	if err != nil {
		return nil, err
	}
	if err := validateTimeRange(startTime, endTime); err != nil {
		return nil, err
	}
	req := &types.LogsQueryRequest{
		SearchScope:  &types.SearchScope{Resource: scope},
		StartTime:    startTime,
		EndTime:      endTime,
		SearchPhrase: searchPhrase,
		LogLevels:    logLevels,
		Limit:        limit,
		SortOrder:    sortOrder,
	}
	resp, err := h.logsService.QueryLogs(ctx, req)
	return auditedResult(ctx, resp, err)
}

func (h *MCPHandler) QueryWorkflowLogs(ctx context.Context, namespace, workflowRunName, taskName,
	startTime, endTime, searchPhrase string, logLevels []string, limit int, sortOrder string) (any, error) {
	limit, sortOrder, logLevels = setDefaults(limit, sortOrder, logLevels)
	if err := validateTimeRange(startTime, endTime); err != nil {
		return nil, err
	}
	req := &types.LogsQueryRequest{
		SearchScope: &types.SearchScope{
			Workflow: &types.WorkflowSearchScope{
				Namespace:       namespace,
				WorkflowRunName: workflowRunName,
				TaskName:        taskName,
			},
		},
		StartTime:    startTime,
		EndTime:      endTime,
		SearchPhrase: searchPhrase,
		LogLevels:    logLevels,
		Limit:        limit,
		SortOrder:    sortOrder,
	}
	resp, err := h.logsService.QueryLogs(ctx, req)
	return auditedResult(ctx, resp, err)
}

func (h *MCPHandler) QueryComponentEvents(ctx context.Context, namespace, project, component, environment, releaseLine string, allReleaseLines bool,
	startTime, endTime string, limit int, sortOrder string) (any, error) {
	limit, sortOrder, _ = setDefaults(limit, sortOrder, nil)
	if err := validateTimeRange(startTime, endTime); err != nil {
		return nil, err
	}
	req := &types.EventsQueryRequest{
		SearchScope: &types.SearchScope{
			Component: &types.ComponentSearchScope{
				Namespace:       namespace,
				Project:         project,
				Component:       component,
				Environment:     environment,
				ReleaseLine:     releaseLine,
				AllReleaseLines: allReleaseLines,
			},
		},
		StartTime: startTime,
		EndTime:   endTime,
		Limit:     limit,
		SortOrder: sortOrder,
	}
	return h.eventsService.QueryEvents(ctx, req)
}

func (h *MCPHandler) QueryResourceEvents(ctx context.Context, namespace, project, resource, environment,
	startTime, endTime string, limit int, sortOrder string) (any, error) {
	limit, sortOrder, _ = setDefaults(limit, sortOrder, nil)
	scope, err := newResourceScope(namespace, project, resource, environment)
	if err != nil {
		return nil, err
	}
	if err := validateTimeRange(startTime, endTime); err != nil {
		return nil, err
	}
	req := &types.EventsQueryRequest{
		SearchScope: &types.SearchScope{Resource: scope},
		StartTime:   startTime,
		EndTime:     endTime,
		Limit:       limit,
		SortOrder:   sortOrder,
	}
	return h.eventsService.QueryEvents(ctx, req)
}

func (h *MCPHandler) QueryWorkflowEvents(ctx context.Context, namespace, workflowRunName,
	startTime, endTime string, limit int, sortOrder string) (any, error) {
	limit, sortOrder, _ = setDefaults(limit, sortOrder, nil)
	if err := validateTimeRange(startTime, endTime); err != nil {
		return nil, err
	}
	req := &types.EventsQueryRequest{
		SearchScope: &types.SearchScope{
			Workflow: &types.WorkflowSearchScope{
				Namespace:       namespace,
				WorkflowRunName: workflowRunName,
			},
		},
		StartTime: startTime,
		EndTime:   endTime,
		Limit:     limit,
		SortOrder: sortOrder,
	}
	return h.eventsService.QueryEvents(ctx, req)
}

func (h *MCPHandler) QueryResourceMetrics(ctx context.Context, namespace, project, component, environment, releaseLine string, allReleaseLines bool,
	startTime, endTime string, step *string) (any, error) {
	if err := validateTimeRange(startTime, endTime); err != nil {
		return nil, err
	}
	req := &types.MetricsQueryRequest{
		Metric:    types.MetricTypeResource,
		StartTime: startTime,
		EndTime:   endTime,
		Step:      step,
		SearchScope: types.ComponentSearchScope{
			Namespace:       namespace,
			Project:         project,
			Component:       component,
			Environment:     environment,
			ReleaseLine:     releaseLine,
			AllReleaseLines: allReleaseLines,
		},
	}
	return h.metricsService.QueryMetrics(ctx, req)
}

// QueryResourceScopeMetrics queries the CPU and memory metrics of one Resource in one environment.
func (h *MCPHandler) QueryResourceScopeMetrics(ctx context.Context, namespace, project, resource, environment,
	startTime, endTime string, step *string) (any, error) {
	scope, err := newResourceScope(namespace, project, resource, environment)
	if err != nil {
		return nil, err
	}
	if err := validateTimeRange(startTime, endTime); err != nil {
		return nil, err
	}
	req := &types.MetricsQueryRequest{
		Metric:        types.MetricTypeResource,
		StartTime:     startTime,
		EndTime:       endTime,
		Step:          step,
		ResourceScope: scope,
	}
	return h.metricsService.QueryMetrics(ctx, req)
}

func (h *MCPHandler) QueryHTTPMetrics(ctx context.Context, namespace, project, component, environment, releaseLine string, allReleaseLines bool,
	startTime, endTime string, step *string) (any, error) {
	if err := validateTimeRange(startTime, endTime); err != nil {
		return nil, err
	}
	req := &types.MetricsQueryRequest{
		Metric:    types.MetricTypeHTTP,
		StartTime: startTime,
		EndTime:   endTime,
		Step:      step,
		SearchScope: types.ComponentSearchScope{
			Namespace:       namespace,
			Project:         project,
			Component:       component,
			Environment:     environment,
			ReleaseLine:     releaseLine,
			AllReleaseLines: allReleaseLines,
		},
	}
	return h.metricsService.QueryMetrics(ctx, req)
}

func (h *MCPHandler) QueryTraces(ctx context.Context, namespace, project, component, environment, releaseLine string, allReleaseLines bool,
	startTime, endTime string, limit int, sortOrder string) (any, error) {
	limit, sortOrder, _ = setDefaults(limit, sortOrder, nil)
	start, err := parseRFC3339Time(startTime)
	if err != nil {
		return nil, fmt.Errorf("invalid start_time: %w", err)
	}
	end, err := parseRFC3339Time(endTime)
	if err != nil {
		return nil, fmt.Errorf("invalid end_time: %w", err)
	}
	req := &types.TracesQueryRequest{
		StartTime: start,
		EndTime:   end,
		Limit:     limit,
		SortOrder: sortOrder,
		SearchScope: types.ComponentSearchScope{
			Namespace:       namespace,
			Project:         project,
			Component:       component,
			Environment:     environment,
			ReleaseLine:     releaseLine,
			AllReleaseLines: allReleaseLines,
		},
	}
	return h.tracesService.QueryTraces(ctx, req)
}

func (h *MCPHandler) QueryTraceSpans(ctx context.Context, traceID, namespace, project, component, environment, releaseLine string, allReleaseLines bool,
	startTime, endTime string, limit int, sortOrder string) (any, error) {
	limit, sortOrder, _ = setDefaults(limit, sortOrder, nil)
	start, err := parseRFC3339Time(startTime)
	if err != nil {
		return nil, fmt.Errorf("invalid start_time: %w", err)
	}
	end, err := parseRFC3339Time(endTime)
	if err != nil {
		return nil, fmt.Errorf("invalid end_time: %w", err)
	}
	req := &types.TracesQueryRequest{
		StartTime: start,
		EndTime:   end,
		Limit:     limit,
		SortOrder: sortOrder,
		SearchScope: types.ComponentSearchScope{
			Namespace:       namespace,
			Project:         project,
			Component:       component,
			Environment:     environment,
			ReleaseLine:     releaseLine,
			AllReleaseLines: allReleaseLines,
		},
	}
	resp, err := h.tracesService.QuerySpans(ctx, traceID, req)
	return auditedResult(ctx, resp, err)
}

func (h *MCPHandler) GetSpanDetails(ctx context.Context, traceID, spanID string) (any, error) {
	span, err := h.tracesService.GetSpanDetails(ctx, traceID, spanID)
	return auditedResult(ctx, span, err)
}

func (h *MCPHandler) QueryAlerts(ctx context.Context, namespace, project, component, environment, releaseLine string, allReleaseLines bool,
	startTime, endTime string, limit int, sortOrder string) (any, error) {
	limit, sortOrder, _ = setDefaults(limit, sortOrder, nil)
	start, err := parseRFC3339Time(startTime)
	if err != nil {
		return nil, fmt.Errorf("invalid start_time: %w", err)
	}
	end, err := parseRFC3339Time(endTime)
	if err != nil {
		return nil, fmt.Errorf("invalid end_time: %w", err)
	}
	sortOrderTyped := gen.AlertsQueryRequestSortOrder(sortOrder)
	req := gen.AlertsQueryRequest{
		StartTime: start,
		EndTime:   end,
		Limit:     &limit,
		SortOrder: &sortOrderTyped,
		SearchScope: gen.ComponentSearchScope{
			Namespace:       namespace,
			Project:         strPtr(project),
			Component:       strPtr(component),
			Environment:     strPtr(environment),
			ReleaseLine:     strPtr(releaseLine),
			AllReleaseLines: truePtr(allReleaseLines),
		},
	}
	return h.alertIncidentService.QueryAlerts(ctx, req)
}

func (h *MCPHandler) QueryIncidents(ctx context.Context, namespace, project, component, environment, releaseLine string, allReleaseLines bool,
	startTime, endTime string, limit int, sortOrder string) (any, error) {
	limit, sortOrder, _ = setDefaults(limit, sortOrder, nil)
	start, err := parseRFC3339Time(startTime)
	if err != nil {
		return nil, fmt.Errorf("invalid start_time: %w", err)
	}
	end, err := parseRFC3339Time(endTime)
	if err != nil {
		return nil, fmt.Errorf("invalid end_time: %w", err)
	}
	sortOrderTyped := gen.IncidentsQueryRequestSortOrder(sortOrder)
	req := gen.IncidentsQueryRequest{
		StartTime: start,
		EndTime:   end,
		Limit:     &limit,
		SortOrder: &sortOrderTyped,
		SearchScope: gen.ComponentSearchScope{
			Namespace:       namespace,
			Project:         strPtr(project),
			Component:       strPtr(component),
			Environment:     strPtr(environment),
			ReleaseLine:     strPtr(releaseLine),
			AllReleaseLines: truePtr(allReleaseLines),
		},
	}
	return h.alertIncidentService.QueryIncidents(ctx, req)
}

func (h *MCPHandler) QueryCosts(ctx context.Context, namespace, environment, project, component, releaseLine string, allReleaseLines bool,
	startTime, endTime, granularity string) (any, error) {
	if err := validateFinOpsScope(namespace, environment, project, component); err != nil {
		return nil, err
	}
	if err := validateAllReleaseLines(releaseLine, allReleaseLines); err != nil {
		return nil, err
	}
	if releaseLine != "" && component == "" {
		return nil, invalidArgument(fmt.Errorf("component is required when release_line is provided"))
	}
	if err := validateGranularity(granularity); err != nil {
		return nil, err
	}
	req := &types.CostQueryRequest{
		Namespace:       namespace,
		Environment:     environment,
		Project:         project,
		Component:       component,
		ReleaseLine:     releaseLine,
		AllReleaseLines: allReleaseLines,
		StartTime:       startTime,
		EndTime:         endTime,
		Granularity:     granularity,
	}
	return h.finopsService.GetComponentCosts(ctx, req)
}

func (h *MCPHandler) QueryRecommendations(ctx context.Context, namespace, environment, project, component, releaseLine string, allReleaseLines bool,
	startTime, endTime string) (any, error) {
	if err := validateFinOpsScope(namespace, environment, project, component); err != nil {
		return nil, err
	}
	if err := validateAllReleaseLines(releaseLine, allReleaseLines); err != nil {
		return nil, err
	}
	if releaseLine != "" && component == "" {
		return nil, invalidArgument(fmt.Errorf("component is required when release_line is provided"))
	}
	req := &types.RecommendationQueryRequest{
		Namespace:       namespace,
		Environment:     environment,
		Project:         project,
		Component:       component,
		ReleaseLine:     releaseLine,
		AllReleaseLines: allReleaseLines,
		StartTime:       startTime,
		EndTime:         endTime,
	}
	return h.finopsService.GetRecommendations(ctx, req)
}

func (h *MCPHandler) QueryDoraMetrics(ctx context.Context, namespace, project, component, environment, releaseLine string, allReleaseLines bool,
	allEnvironments, byEnvironment bool, granularity, startTime, endTime string, metrics []string) (any, error) {
	if environment != "" && (allEnvironments || byEnvironment) {
		return nil, invalidArgument(fmt.Errorf("environment can't be combined with all_environments or by_environment"))
	}
	if allEnvironments && byEnvironment {
		return nil, invalidArgument(fmt.Errorf("all_environments and by_environment can't be combined"))
	}

	start, err := parseRFC3339Time(startTime)
	if err != nil {
		return nil, fmt.Errorf("invalid start_time: %w", err)
	}
	end, err := parseRFC3339Time(endTime)
	if err != nil {
		return nil, fmt.Errorf("invalid end_time: %w", err)
	}

	req := gen.DoraMetricsQueryRequest{
		StartTime: start,
		EndTime:   end,
		SearchScope: gen.ComponentSearchScope{
			Namespace:       namespace,
			Project:         strPtr(project),
			Component:       strPtr(component),
			Environment:     strPtr(environment),
			ReleaseLine:     strPtr(releaseLine),
			AllReleaseLines: truePtr(allReleaseLines),
		},
	}
	if granularity != "" {
		g := gen.DoraMetricsQueryRequestGranularity(granularity)
		req.Granularity = &g
	}
	if len(metrics) > 0 {
		typed := make([]gen.DoraMetricsQueryRequestMetrics, len(metrics))
		for i, m := range metrics {
			typed[i] = gen.DoraMetricsQueryRequestMetrics(m)
		}
		req.Metrics = &typed
	}

	// The same validator the HTTP path runs. Without it this path had no 400-day
	// window cap, no endTime > startTime check and no granularity/metrics enum
	// check, so an unbounded window reached buildFrequencySeries and produced one
	// point per bucket to the requested end -- twice over, since the payload is
	// JSON round-tripped.
	if err := apihandlers.ValidateDoraMetricsQueryRequest(&req); err != nil {
		return nil, invalidArgument(err)
	}

	if environment == "" {
		return h.doraMetricsForEnvironments(ctx, req, allEnvironments, byEnvironment)
	}
	return h.deliveryInsightsService.QueryDoraMetrics(ctx, req)
}

// QueryDoraDeployments lists the individual deployments behind the DORA numbers:
// the rollouts themselves, with their outcome, lead time and commit. It is what
// turns "change failure rate is 25%" into which four rollouts failed.
func (h *MCPHandler) QueryDoraDeployments(ctx context.Context, namespace, project, component, environment, releaseLine string, allReleaseLines bool,
	startTime, endTime, sortOrder string, limit int) (any, error) {
	start, err := parseRFC3339Time(startTime)
	if err != nil {
		return nil, fmt.Errorf("invalid start_time: %w", err)
	}
	end, err := parseRFC3339Time(endTime)
	if err != nil {
		return nil, fmt.Errorf("invalid end_time: %w", err)
	}

	req := gen.DoraDeploymentsQueryRequest{
		StartTime: start,
		EndTime:   end,
		SearchScope: gen.ComponentSearchScope{
			Namespace:       namespace,
			Project:         strPtr(project),
			Component:       strPtr(component),
			Environment:     strPtr(environment),
			ReleaseLine:     strPtr(releaseLine),
			AllReleaseLines: truePtr(allReleaseLines),
		},
	}
	if limit > 0 {
		req.Limit = &limit
	}
	if sortOrder != "" {
		o := gen.DoraDeploymentsQueryRequestSortOrder(sortOrder)
		req.SortOrder = &o
	}

	// The same validator the HTTP path runs, for the same reason the metrics tool
	// runs its own: this path would otherwise have no window cap, no ordering
	// check and no limit bound.
	if err := apihandlers.ValidateDoraDeploymentsQueryRequest(&req); err != nil {
		return nil, invalidArgument(err)
	}

	return h.deliveryInsightsService.QueryDoraDeployments(ctx, req)
}
