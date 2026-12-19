// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	obsgen "github.com/openriti-platform/openriti/internal/observer/api/gen"
	"github.com/openriti-platform/openriti/internal/observer/service/mocks"
	"github.com/openriti-platform/openriti/internal/observer/types"
)

func TestQueryComponentLogs(t *testing.T) {
	ctx := context.Background()

	t.Run("builds component scope and forwards to logs service", func(t *testing.T) {
		logsSvc := mocks.NewMockLogsQuerier(t)
		logsSvc.EXPECT().
			QueryLogs(mock.Anything, mock.MatchedBy(func(req *types.LogsQueryRequest) bool {
				if req.SearchScope == nil || req.SearchScope.Component == nil {
					return false
				}
				c := req.SearchScope.Component
				return c.Namespace == testNamespace &&
					c.Project == testProject &&
					c.Component == testComponent &&
					c.Environment == testEnvironment &&
					req.StartTime == testStartTime &&
					req.EndTime == testEndTime &&
					req.SearchPhrase == "err" &&
					len(req.LogLevels) == 1 && req.LogLevels[0] == logLevelError &&
					req.Limit == 50 &&
					req.SortOrder == sortOrderAsc
			})).
			Return(&types.LogsQueryResponse{}, nil)

		h := newTestMCPHandler(t, withLogsService(logsSvc))
		_, err := h.QueryComponentLogs(ctx, testNamespace, testProject, testComponent, testEnvironment, "", false,
			testStartTime, testEndTime, "err", []string{logLevelError}, 50, sortOrderAsc)
		require.NoError(t, err)
	})

	t.Run("forwards the release line", func(t *testing.T) {
		logsSvc := mocks.NewMockLogsQuerier(t)
		logsSvc.EXPECT().
			QueryLogs(mock.Anything, mock.MatchedBy(func(req *types.LogsQueryRequest) bool {
				return req.SearchScope.Component.ReleaseLine == "next"
			})).
			Return(&types.LogsQueryResponse{}, nil)

		h := newTestMCPHandler(t, withLogsService(logsSvc))
		_, err := h.QueryComponentLogs(ctx, testNamespace, testProject, testComponent, testEnvironment, "next", false,
			testStartTime, testEndTime, "", nil, 0, "")
		require.NoError(t, err)
	})

	t.Run("zero limit and empty sort use defaults", func(t *testing.T) {
		logsSvc := mocks.NewMockLogsQuerier(t)
		logsSvc.EXPECT().
			QueryLogs(mock.Anything, mock.MatchedBy(func(req *types.LogsQueryRequest) bool {
				return req.Limit == 100 && req.SortOrder == sortOrderDesc && req.LogLevels != nil && len(req.LogLevels) == 0
			})).
			Return(&types.LogsQueryResponse{}, nil)

		h := newTestMCPHandler(t, withLogsService(logsSvc))
		_, err := h.QueryComponentLogs(ctx, testNamespace, "", "", "", "", false, testStartTime, testEndTime, "", nil, 0, "")
		require.NoError(t, err)
	})

	t.Run("logs service error propagated", func(t *testing.T) {
		logsSvc := mocks.NewMockLogsQuerier(t)
		logsSvc.EXPECT().QueryLogs(mock.Anything, mock.Anything).Return(nil, errors.New("backend down"))

		h := newTestMCPHandler(t, withLogsService(logsSvc))
		_, err := h.QueryComponentLogs(ctx, testNamespace, testProject, testComponent, testEnvironment, "", false,
			testStartTime, testEndTime, "", nil, 10, sortOrderDesc)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "backend down")
	})
}

func TestQueryWorkflowLogs(t *testing.T) {
	ctx := context.Background()

	t.Run("builds workflow scope and forwards to logs service", func(t *testing.T) {
		logsSvc := mocks.NewMockLogsQuerier(t)
		logsSvc.EXPECT().
			QueryLogs(mock.Anything, mock.MatchedBy(func(req *types.LogsQueryRequest) bool {
				if req.SearchScope == nil || req.SearchScope.Workflow == nil {
					return false
				}
				w := req.SearchScope.Workflow
				return w.Namespace == testNamespace &&
					w.WorkflowRunName == "run-1" &&
					w.TaskName == "task-a" &&
					req.StartTime == testStartTime &&
					req.EndTime == testEndTime
			})).
			Return(&types.LogsQueryResponse{}, nil)

		h := newTestMCPHandler(t, withLogsService(logsSvc))
		_, err := h.QueryWorkflowLogs(ctx, testNamespace, "run-1", "task-a",
			testStartTime, testEndTime, "", nil, 10, sortOrderDesc)
		require.NoError(t, err)
	})
}

func TestQueryResourceMetrics(t *testing.T) {
	ctx := context.Background()

	t.Run("resource metric type and scope forwarded", func(t *testing.T) {
		metricsSvc := mocks.NewMockMetricsQuerier(t)
		step := "5m"
		metricsSvc.EXPECT().
			QueryMetrics(mock.Anything, mock.MatchedBy(func(req *types.MetricsQueryRequest) bool {
				return req.Metric == types.MetricTypeResource &&
					req.SearchScope.Namespace == testNamespace &&
					req.SearchScope.Project == testProject &&
					req.SearchScope.Component == testComponent &&
					req.SearchScope.Environment == testEnvironment &&
					req.StartTime == testStartTime &&
					req.EndTime == testEndTime &&
					req.Step != nil && *req.Step == step
			})).
			Return(map[string]any{}, nil)

		h := newTestMCPHandler(t, withMetricsService(metricsSvc))
		_, err := h.QueryResourceMetrics(ctx, testNamespace, testProject, testComponent, testEnvironment, "", false,
			testStartTime, testEndTime, &step)
		require.NoError(t, err)
	})

	t.Run("nil step allowed", func(t *testing.T) {
		metricsSvc := mocks.NewMockMetricsQuerier(t)
		metricsSvc.EXPECT().
			QueryMetrics(mock.Anything, mock.MatchedBy(func(req *types.MetricsQueryRequest) bool {
				return req.Step == nil
			})).
			Return(nil, nil)

		h := newTestMCPHandler(t, withMetricsService(metricsSvc))
		_, err := h.QueryResourceMetrics(ctx, testNamespace, "", "", "", "", false, testStartTime, testEndTime, nil)
		require.NoError(t, err)
	})
}

func TestResourceScopeHandlersRejectInvalidArgs(t *testing.T) {
	ctx := context.Background()
	queries := map[string]func(h *MCPHandler, resource, startTime string) error{
		"logs": func(h *MCPHandler, resource, startTime string) error {
			_, err := h.QueryResourceLogs(ctx, testNamespace, testProject, resource, testEnvironment,
				startTime, testEndTime, "", nil, 0, "")
			return err
		},
		"events": func(h *MCPHandler, resource, startTime string) error {
			_, err := h.QueryResourceEvents(ctx, testNamespace, testProject, resource, testEnvironment,
				startTime, testEndTime, 0, "")
			return err
		},
		"metrics": func(h *MCPHandler, resource, startTime string) error {
			_, err := h.QueryResourceScopeMetrics(ctx, testNamespace, testProject, resource, testEnvironment,
				startTime, testEndTime, nil)
			return err
		},
	}

	// The default service mocks fail the test if a query reaches them.
	for name, query := range queries {
		t.Run(name+" rejects a blank resource", func(t *testing.T) {
			err := query(newTestMCPHandler(t), " ", testStartTime)
			assert.ErrorContains(t, err, "resource is required")
		})
		t.Run(name+" rejects an invalid start_time", func(t *testing.T) {
			err := query(newTestMCPHandler(t), testResource, "not-rfc3339")
			assert.ErrorContains(t, err, "invalid start_time")
		})
	}
}

func TestQueryHTTPMetrics(t *testing.T) {
	ctx := context.Background()

	metricsSvc := mocks.NewMockMetricsQuerier(t)
	metricsSvc.EXPECT().
		QueryMetrics(mock.Anything, mock.MatchedBy(func(req *types.MetricsQueryRequest) bool {
			return req.Metric == types.MetricTypeHTTP
		})).
		Return(nil, nil)

	h := newTestMCPHandler(t, withMetricsService(metricsSvc))
	_, err := h.QueryHTTPMetrics(ctx, testNamespace, testProject, testComponent, testEnvironment, "", false,
		testStartTime, testEndTime, nil)
	require.NoError(t, err)
}

func TestQueryTraces(t *testing.T) {
	ctx := context.Background()

	t.Run("forwards the release line", func(t *testing.T) {
		tracesSvc := mocks.NewMockTracesQuerier(t)
		tracesSvc.EXPECT().
			QueryTraces(mock.Anything, mock.MatchedBy(func(req *types.TracesQueryRequest) bool {
				return req.SearchScope.ReleaseLine == "next"
			})).
			Return(&types.TracesQueryResponse{}, nil)

		h := newTestMCPHandler(t, withTracesService(tracesSvc))
		_, err := h.QueryTraces(ctx, testNamespace, testProject, testComponent, testEnvironment, "next", false,
			testStartTime, testEndTime, 0, "")
		require.NoError(t, err)
	})

	t.Run("parses RFC3339 and forwards request", func(t *testing.T) {
		tracesSvc := mocks.NewMockTracesQuerier(t)
		wantStart, _ := time.Parse(time.RFC3339, testStartTime)
		wantEnd, _ := time.Parse(time.RFC3339, testEndTime)
		tracesSvc.EXPECT().
			QueryTraces(mock.Anything, mock.MatchedBy(func(req *types.TracesQueryRequest) bool {
				return req.SearchScope.Namespace == testNamespace &&
					req.SearchScope.Project == testProject &&
					req.Limit == 25 &&
					req.SortOrder == sortOrderAsc &&
					req.StartTime.Equal(wantStart) &&
					req.EndTime.Equal(wantEnd)
			})).
			Return(&types.TracesQueryResponse{}, nil)

		h := newTestMCPHandler(t, withTracesService(tracesSvc))
		_, err := h.QueryTraces(ctx, testNamespace, testProject, testComponent, testEnvironment, "", false,
			testStartTime, testEndTime, 25, sortOrderAsc)
		require.NoError(t, err)
	})

	t.Run("invalid start_time", func(t *testing.T) {
		h := newTestMCPHandler(t)
		_, err := h.QueryTraces(ctx, testNamespace, testProject, testComponent, testEnvironment, "", false,
			"not-rfc3339", testEndTime, 10, sortOrderDesc)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid start_time")
	})

	t.Run("invalid end_time", func(t *testing.T) {
		h := newTestMCPHandler(t)
		_, err := h.QueryTraces(ctx, testNamespace, testProject, testComponent, testEnvironment, "", false,
			testStartTime, "bad", 10, sortOrderDesc)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid end_time")
	})
}

func TestQueryTraceSpans(t *testing.T) {
	ctx := context.Background()

	t.Run("forwards trace id and parsed window", func(t *testing.T) {
		tracesSvc := mocks.NewMockTracesQuerier(t)
		wantStart, _ := time.Parse(time.RFC3339, testStartTime)
		tracesSvc.EXPECT().
			QuerySpans(mock.Anything, testTraceID, mock.MatchedBy(func(req *types.TracesQueryRequest) bool {
				return req.StartTime.Equal(wantStart) && req.Limit == 200
			})).
			Return(&types.SpansQueryResponse{}, nil)

		h := newTestMCPHandler(t, withTracesService(tracesSvc))
		_, err := h.QueryTraceSpans(ctx, testTraceID, testNamespace, testProject, testComponent, testEnvironment, "", false,
			testStartTime, testEndTime, 200, sortOrderDesc)
		require.NoError(t, err)
	})

	t.Run("invalid start_time", func(t *testing.T) {
		h := newTestMCPHandler(t)
		_, err := h.QueryTraceSpans(ctx, testTraceID, testNamespace, "", "", "", "", false,
			"not-a-time", testEndTime, 10, sortOrderDesc)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid start_time")
	})
}

func TestQueryAlerts(t *testing.T) {
	ctx := context.Background()

	t.Run("maps scope and times to gen request", func(t *testing.T) {
		alertsSvc := mocks.NewMockAlertIncidentService(t)
		alertsSvc.EXPECT().
			QueryAlerts(mock.Anything, mock.MatchedBy(func(req obsgen.AlertsQueryRequest) bool {
				if req.SearchScope.Namespace != testNamespace {
					return false
				}
				if req.SearchScope.Project == nil || *req.SearchScope.Project != testProject {
					return false
				}
				if req.Limit == nil || *req.Limit != 30 {
					return false
				}
				if req.SortOrder == nil || string(*req.SortOrder) != sortOrderAsc {
					return false
				}
				wantStart, _ := time.Parse(time.RFC3339, testStartTime)
				wantEnd, _ := time.Parse(time.RFC3339, testEndTime)
				return req.StartTime.Equal(wantStart) && req.EndTime.Equal(wantEnd)
			})).
			Return(&obsgen.AlertsQueryResponse{}, nil)

		h := newTestMCPHandler(t, withAlertIncidentService(alertsSvc))
		_, err := h.QueryAlerts(ctx, testNamespace, testProject, testComponent, testEnvironment, "", false,
			testStartTime, testEndTime, 30, sortOrderAsc)
		require.NoError(t, err)
	})

	t.Run("empty optional strings become nil pointers", func(t *testing.T) {
		alertsSvc := mocks.NewMockAlertIncidentService(t)
		alertsSvc.EXPECT().
			QueryAlerts(mock.Anything, mock.MatchedBy(func(req obsgen.AlertsQueryRequest) bool {
				return req.SearchScope.Project == nil &&
					req.SearchScope.Component == nil &&
					req.SearchScope.Environment == nil
			})).
			Return(&obsgen.AlertsQueryResponse{}, nil)

		h := newTestMCPHandler(t, withAlertIncidentService(alertsSvc))
		_, err := h.QueryAlerts(ctx, testNamespace, "", "", "", "", false,
			testStartTime, testEndTime, 10, sortOrderDesc)
		require.NoError(t, err)
	})

	t.Run("invalid end_time", func(t *testing.T) {
		h := newTestMCPHandler(t)
		_, err := h.QueryAlerts(ctx, testNamespace, testProject, testComponent, testEnvironment, "", false,
			testStartTime, "not-a-time", 10, sortOrderDesc)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid end_time")
	})
}

func TestQueryIncidents(t *testing.T) {
	ctx := context.Background()

	t.Run("maps scope and sort order", func(t *testing.T) {
		incSvc := mocks.NewMockAlertIncidentService(t)
		incSvc.EXPECT().
			QueryIncidents(mock.Anything, mock.MatchedBy(func(req obsgen.IncidentsQueryRequest) bool {
				if req.SearchScope.Namespace != testNamespace {
					return false
				}
				if req.SortOrder == nil || string(*req.SortOrder) != sortOrderDesc {
					return false
				}
				return req.Limit != nil && *req.Limit == 15
			})).
			Return(&obsgen.IncidentsQueryResponse{}, nil)

		h := newTestMCPHandler(t, withAlertIncidentService(incSvc))
		_, err := h.QueryIncidents(ctx, testNamespace, testProject, testComponent, testEnvironment, "", false,
			testStartTime, testEndTime, 15, sortOrderDesc)
		require.NoError(t, err)
	})

	t.Run("invalid start_time", func(t *testing.T) {
		h := newTestMCPHandler(t)
		_, err := h.QueryIncidents(ctx, testNamespace, "", "", "", "", false,
			"bad", testEndTime, 10, sortOrderDesc)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid start_time")
	})
}

func TestQueryComponentEvents(t *testing.T) {
	ctx := context.Background()

	t.Run("builds component scope and forwards to events service", func(t *testing.T) {
		eventsSvc := mocks.NewMockEventsQuerier(t)
		eventsSvc.EXPECT().
			QueryEvents(mock.Anything, mock.MatchedBy(func(req *types.EventsQueryRequest) bool {
				if req.SearchScope == nil || req.SearchScope.Component == nil {
					return false
				}
				c := req.SearchScope.Component
				return c.Namespace == testNamespace &&
					c.Project == testProject &&
					c.Component == testComponent &&
					c.Environment == testEnvironment &&
					req.StartTime == testStartTime &&
					req.EndTime == testEndTime &&
					req.Limit == 50 &&
					req.SortOrder == sortOrderAsc
			})).
			Return(&types.EventsQueryResponse{}, nil)

		h := newTestMCPHandler(t, withEventsService(eventsSvc))
		_, err := h.QueryComponentEvents(ctx, testNamespace, testProject, testComponent, testEnvironment, "", false,
			testStartTime, testEndTime, 50, sortOrderAsc)
		require.NoError(t, err)
	})

	t.Run("zero limit and empty sort use defaults", func(t *testing.T) {
		eventsSvc := mocks.NewMockEventsQuerier(t)
		eventsSvc.EXPECT().
			QueryEvents(mock.Anything, mock.MatchedBy(func(req *types.EventsQueryRequest) bool {
				return req.Limit == 100 && req.SortOrder == sortOrderDesc
			})).
			Return(&types.EventsQueryResponse{}, nil)

		h := newTestMCPHandler(t, withEventsService(eventsSvc))
		_, err := h.QueryComponentEvents(ctx, testNamespace, "", "", "", "", false, testStartTime, testEndTime, 0, "")
		require.NoError(t, err)
	})

	t.Run("events service error propagated", func(t *testing.T) {
		eventsSvc := mocks.NewMockEventsQuerier(t)
		eventsSvc.EXPECT().QueryEvents(mock.Anything, mock.Anything).Return(nil, errors.New("backend down"))

		h := newTestMCPHandler(t, withEventsService(eventsSvc))
		_, err := h.QueryComponentEvents(ctx, testNamespace, testProject, testComponent, testEnvironment, "", false,
			testStartTime, testEndTime, 10, sortOrderDesc)
		require.Error(t, err)
	})
}

func TestQueryWorkflowEvents(t *testing.T) {
	ctx := context.Background()

	t.Run("builds workflow scope and forwards to events service", func(t *testing.T) {
		eventsSvc := mocks.NewMockEventsQuerier(t)
		eventsSvc.EXPECT().
			QueryEvents(mock.Anything, mock.MatchedBy(func(req *types.EventsQueryRequest) bool {
				if req.SearchScope == nil || req.SearchScope.Workflow == nil {
					return false
				}
				w := req.SearchScope.Workflow
				return w.Namespace == testNamespace &&
					w.WorkflowRunName == "my-run" &&
					req.Limit == 75 &&
					req.SortOrder == sortOrderDesc
			})).
			Return(&types.EventsQueryResponse{}, nil)

		h := newTestMCPHandler(t, withEventsService(eventsSvc))
		_, err := h.QueryWorkflowEvents(ctx, testNamespace, "my-run", testStartTime, testEndTime, 75, sortOrderDesc)
		require.NoError(t, err)
	})
}

func TestQueryCosts(t *testing.T) {
	ctx := context.Background()

	t.Run("builds cost request and forwards to finops service", func(t *testing.T) {
		finopsSvc := mocks.NewMockFinOpsQuerier(t)
		finopsSvc.EXPECT().
			GetComponentCosts(mock.Anything, mock.MatchedBy(func(req *types.CostQueryRequest) bool {
				return req.Namespace == testNamespace &&
					req.Environment == testEnvironment &&
					req.Project == testProject &&
					req.Component == testComponent &&
					req.StartTime == testStartTime &&
					req.EndTime == testEndTime &&
					req.Granularity == "1d"
			})).
			Return(map[string]any{}, nil)

		h := newTestMCPHandler(t, withFinOpsService(finopsSvc))
		_, err := h.QueryCosts(ctx, testNamespace, testEnvironment, testProject, testComponent, "", false,
			testStartTime, testEndTime, "1d")
		require.NoError(t, err)
	})

	t.Run("missing environment is rejected", func(t *testing.T) {
		h := newTestMCPHandler(t)
		_, err := h.QueryCosts(ctx, testNamespace, "", "", "", "", false, testStartTime, testEndTime, "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "environment is required")
	})

	t.Run("component without project is rejected", func(t *testing.T) {
		h := newTestMCPHandler(t)
		_, err := h.QueryCosts(ctx, testNamespace, testEnvironment, "", testComponent, "", false, testStartTime, testEndTime, "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "project is required")
	})

	t.Run("invalid granularity is rejected", func(t *testing.T) {
		h := newTestMCPHandler(t)
		_, err := h.QueryCosts(ctx, testNamespace, testEnvironment, "", "", "", false, testStartTime, testEndTime, "5x")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "granularity")
	})

	t.Run("finops service error propagated", func(t *testing.T) {
		finopsSvc := mocks.NewMockFinOpsQuerier(t)
		finopsSvc.EXPECT().GetComponentCosts(mock.Anything, mock.Anything).Return(nil, errors.New("backend down"))

		h := newTestMCPHandler(t, withFinOpsService(finopsSvc))
		_, err := h.QueryCosts(ctx, testNamespace, testEnvironment, "", "", "", false, testStartTime, testEndTime, "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "backend down")
	})
}

func TestQueryRecommendations(t *testing.T) {
	ctx := context.Background()

	t.Run("builds recommendation request and forwards to finops service", func(t *testing.T) {
		finopsSvc := mocks.NewMockFinOpsQuerier(t)
		finopsSvc.EXPECT().
			GetRecommendations(mock.Anything, mock.MatchedBy(func(req *types.RecommendationQueryRequest) bool {
				return req.Namespace == testNamespace &&
					req.Environment == testEnvironment &&
					req.Project == testProject &&
					req.Component == testComponent &&
					req.StartTime == testStartTime &&
					req.EndTime == testEndTime
			})).
			Return(map[string]any{}, nil)

		h := newTestMCPHandler(t, withFinOpsService(finopsSvc))
		_, err := h.QueryRecommendations(ctx, testNamespace, testEnvironment, testProject, testComponent, "", false,
			testStartTime, testEndTime)
		require.NoError(t, err)
	})

	t.Run("missing environment is rejected", func(t *testing.T) {
		h := newTestMCPHandler(t)
		_, err := h.QueryRecommendations(ctx, testNamespace, "", "", "", "", false, testStartTime, testEndTime)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "environment is required")
	})

	t.Run("finops service error propagated", func(t *testing.T) {
		finopsSvc := mocks.NewMockFinOpsQuerier(t)
		finopsSvc.EXPECT().GetRecommendations(mock.Anything, mock.Anything).Return(nil, errors.New("backend down"))

		h := newTestMCPHandler(t, withFinOpsService(finopsSvc))
		_, err := h.QueryRecommendations(ctx, testNamespace, testEnvironment, "", "", "", false, testStartTime, testEndTime)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "backend down")
	})
}

func TestQueryDoraMetrics(t *testing.T) {
	ctx := context.Background()

	t.Run("maps scope, granularity, and metrics to gen request", func(t *testing.T) {
		deliveryInsightsSvc := mocks.NewMockDeliveryInsightsService(t)
		deliveryInsightsSvc.EXPECT().
			QueryDoraMetrics(mock.Anything, mock.MatchedBy(func(req obsgen.DoraMetricsQueryRequest) bool {
				if req.SearchScope.Namespace != testNamespace {
					return false
				}
				if req.SearchScope.Project == nil || *req.SearchScope.Project != testProject {
					return false
				}
				if req.Granularity == nil || string(*req.Granularity) != "weekly" {
					return false
				}
				if req.Metrics == nil || len(*req.Metrics) != 1 || string((*req.Metrics)[0]) != "leadTime" {
					return false
				}
				wantStart, _ := time.Parse(time.RFC3339, testStartTime)
				wantEnd, _ := time.Parse(time.RFC3339, testEndTime)
				return req.StartTime.Equal(wantStart) && req.EndTime.Equal(wantEnd)
			})).
			Return(&obsgen.DoraMetricsQueryResponse{}, nil)

		h := newTestMCPHandler(t, withDeliveryInsightsService(deliveryInsightsSvc))
		_, err := h.QueryDoraMetrics(ctx, testNamespace, testProject, testComponent, testEnvironment, "", false, false, false,
			"weekly", testStartTime, testEndTime, []string{"leadTime"})
		require.NoError(t, err)
	})

	t.Run("empty optional strings become nil pointers, no granularity or metrics filter", func(t *testing.T) {
		deliveryInsightsSvc := mocks.NewMockDeliveryInsightsService(t)
		deliveryInsightsSvc.EXPECT().
			QueryDoraMetrics(mock.Anything, mock.MatchedBy(func(req obsgen.DoraMetricsQueryRequest) bool {
				return req.SearchScope.Project == nil &&
					req.SearchScope.Component == nil &&
					req.SearchScope.Environment == nil &&
					req.Granularity == nil &&
					req.Metrics == nil
			})).
			Return(&obsgen.DoraMetricsQueryResponse{}, nil)

		h := newTestMCPHandler(t, withDeliveryInsightsService(deliveryInsightsSvc))
		_, err := h.QueryDoraMetrics(ctx, testNamespace, "", "", "", "", false, false, false,
			"", testStartTime, testEndTime, nil)
		require.NoError(t, err)
	})

	t.Run("invalid start_time", func(t *testing.T) {
		h := newTestMCPHandler(t)
		_, err := h.QueryDoraMetrics(ctx, testNamespace, "", "", "", "", false, false, false,
			"", "not-a-time", testEndTime, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid start_time")
	})

	t.Run("invalid end_time", func(t *testing.T) {
		h := newTestMCPHandler(t)
		_, err := h.QueryDoraMetrics(ctx, testNamespace, "", "", "", "", false, false, false,
			"", testStartTime, "not-a-time", nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid end_time")
	})
}

// TestQueryDoraMetricsEnforcesHTTPValidation pins that the MCP path runs the same
// request validation as the HTTP path.
//
// It previously ran only validateComponentScope, so an MCP caller faced no
// 400-day window cap, no endTime > startTime check, and no granularity or metrics
// enum check. An unbounded window mattered most: buildFrequencySeries emits one
// point per bucket from the window start to endTime with no bound, and the payload
// is JSON round-tripped, so a far-future end_time at daily granularity builds
// millions of points twice over.
//
// The mocks carry no expectations on purpose: the service must never be reached.
func TestQueryDoraMetricsEnforcesHTTPValidation(t *testing.T) {
	ctx := context.Background()

	for _, tc := range []struct {
		name        string
		granularity string
		start, end  string
		metrics     []string
		wantErr     string
	}{
		{
			name:  "window beyond the cap is rejected",
			start: "2020-01-01T00:00:00Z", end: "9999-01-01T00:00:00Z",
			wantErr: "query time range cannot exceed",
		},
		{
			name:  "end before start is rejected",
			start: testEndTime, end: testStartTime,
			wantErr: "endTime must be after startTime",
		},
		{
			name:        "unknown granularity is rejected",
			granularity: "hourly",
			start:       testStartTime, end: testEndTime,
			wantErr: "granularity must be one of",
		},
		{
			name:  "unknown metric is rejected",
			start: testStartTime, end: testEndTime,
			metrics: []string{"notAMetric"},
			wantErr: "metrics must be a subset of",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestMCPHandler(t, withDeliveryInsightsService(mocks.NewMockDeliveryInsightsService(t)))
			_, err := h.QueryDoraMetrics(ctx, testNamespace, "", "", "", "", false, false, false,
				tc.granularity, tc.start, tc.end, tc.metrics)
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.wantErr)
		})
	}
}
