// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/openriti-platform/openriti/internal/observer/service"
	servicemocks "github.com/openriti-platform/openriti/internal/observer/service/mocks"
	"github.com/openriti-platform/openriti/internal/observer/types"
)

const resourceScopeJSON = `{"namespace":"acme","project":"orders","resource":"orders-db","environment":"development"}`

func resourceScopeBody(scope string, extra string) *strings.Reader {
	return strings.NewReader(fmt.Sprintf(
		`{"startTime":"2026-11-16T10:00:00Z","endTime":"2026-11-16T11:00:00Z","searchScope":%s%s}`, scope, extra))
}

func wantOrdersDB() *types.ResourceSearchScope {
	return &types.ResourceSearchScope{Namespace: "acme", Project: "orders", Resource: "orders-db", Environment: "development"}
}

func TestQueryLogs_ResourceScope(t *testing.T) {
	t.Parallel()

	svc := servicemocks.NewMockLogsQuerier(t)
	svc.On("QueryLogs", mock.Anything, mock.MatchedBy(func(r *types.LogsQueryRequest) bool {
		return r.SearchScope != nil && r.SearchScope.Component == nil && assert.ObjectsAreEqual(wantOrdersDB(), r.SearchScope.Resource)
	})).Return(&types.LogsQueryResponse{
		Logs: []types.LogEntry{{
			Timestamp: "2026-11-16T10:30:00Z",
			Log:       "FATAL: password authentication failed",
			Metadata:  &types.LogMetadata{ResourceName: "orders-db", ResourceUID: "c3d4e5f6-a7b8-4c9d-8e0f-2a3b4c5d6e7f"},
		}},
		Total: 1,
	}, nil)

	h := &Handler{baseHandler: baseHandler{logger: noopLogger()}, logsService: svc}
	rr := serve(t, h, httptest.NewRequest(http.MethodPost, "/api/v1/logs/query", resourceScopeBody(resourceScopeJSON, "")))

	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assert.Contains(t, rr.Body.String(), `"resourceName":"orders-db"`)
	assert.Contains(t, rr.Body.String(), `"resourceUid":"c3d4e5f6-a7b8-4c9d-8e0f-2a3b4c5d6e7f"`)
}

func TestQueryEvents_ResourceScope(t *testing.T) {
	t.Parallel()

	svc := servicemocks.NewMockEventsQuerier(t)
	svc.On("QueryEvents", mock.Anything, mock.MatchedBy(func(r *types.EventsQueryRequest) bool {
		return r.SearchScope != nil && assert.ObjectsAreEqual(wantOrdersDB(), r.SearchScope.Resource)
	})).Return(&types.EventsQueryResponse{Events: []types.EventEntry{}}, nil)

	h := &Handler{baseHandler: baseHandler{logger: noopLogger()}, eventsService: svc}
	rr := serve(t, h, httptest.NewRequest(http.MethodPost, "/api/v1/events/query", resourceScopeBody(resourceScopeJSON, "")))

	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
}

func TestQueryMetrics_ResourceScope(t *testing.T) {
	t.Parallel()

	svc := servicemocks.NewMockMetricsQuerier(t)
	svc.On("QueryMetrics", mock.Anything, mock.MatchedBy(func(r *types.MetricsQueryRequest) bool {
		return assert.ObjectsAreEqual(wantOrdersDB(), r.ResourceScope) && r.SearchScope == (types.ComponentSearchScope{})
	})).Return(json.RawMessage(`{"cpuUsage":[]}`), nil)

	h := &Handler{baseHandler: baseHandler{logger: noopLogger()}, metricsService: svc}
	rr := serve(t, h, httptest.NewRequest(http.MethodPost, "/api/v1/metrics/query",
		resourceScopeBody(resourceScopeJSON, `,"metric":"resource"`)))

	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
}

func TestResourceScope_NotSupportedByAdapter(t *testing.T) {
	t.Parallel()

	notSupported := fmt.Errorf("%w: logs adapter", service.ErrResourceScopeNotSupported)

	t.Run("logs", func(t *testing.T) {
		t.Parallel()
		svc := servicemocks.NewMockLogsQuerier(t)
		svc.On("QueryLogs", mock.Anything, mock.Anything).Return(nil, fmt.Errorf("%w: %w", service.ErrLogsRetrieval, notSupported))
		h := &Handler{baseHandler: baseHandler{logger: noopLogger()}, logsService: svc}
		rr := serve(t, h, httptest.NewRequest(http.MethodPost, "/api/v1/logs/query", resourceScopeBody(resourceScopeJSON, "")))
		require.Equal(t, http.StatusNotImplemented, rr.Code)
		assert.Contains(t, rr.Body.String(), types.ErrorCodeV1LogsResourceScopeNotSupported)
		assert.Contains(t, rr.Body.String(), "does not support resource scopes")
	})

	t.Run("events", func(t *testing.T) {
		t.Parallel()
		svc := servicemocks.NewMockEventsQuerier(t)
		svc.On("QueryEvents", mock.Anything, mock.Anything).Return(nil, fmt.Errorf("%w: %w", service.ErrEventsRetrieval, notSupported))
		h := &Handler{baseHandler: baseHandler{logger: noopLogger()}, eventsService: svc}
		rr := serve(t, h, httptest.NewRequest(http.MethodPost, "/api/v1/events/query", resourceScopeBody(resourceScopeJSON, "")))
		require.Equal(t, http.StatusNotImplemented, rr.Code)
		assert.Contains(t, rr.Body.String(), types.ErrorCodeV1EventsResourceScopeNotSupported)
	})

	t.Run("metrics", func(t *testing.T) {
		t.Parallel()
		svc := servicemocks.NewMockMetricsQuerier(t)
		svc.On("QueryMetrics", mock.Anything, mock.Anything).Return(nil,
			fmt.Errorf("%w: metrics adapter", service.ErrResourceScopeNotSupported))
		h := &Handler{baseHandler: baseHandler{logger: noopLogger()}, metricsService: svc}
		rr := serve(t, h, httptest.NewRequest(http.MethodPost, "/api/v1/metrics/query",
			resourceScopeBody(resourceScopeJSON, `,"metric":"resource"`)))
		require.Equal(t, http.StatusNotImplemented, rr.Code)
		assert.Contains(t, rr.Body.String(), types.ErrorCodeV1MetricsResourceScopeNotSupported)
	})
}

func TestResourceScope_InvalidRequests(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		path    string
		scope   string
		extra   string
		wantMsg string
	}{
		{
			name:  "logs scope mixes resource and component",
			path:  "/api/v1/logs/query",
			scope: `{"namespace":"acme","project":"orders","resource":"orders-db","component":"api","environment":"development"}`,
		},
		{
			name:  "events scope mixes resource and workflowRunName",
			path:  "/api/v1/events/query",
			scope: `{"namespace":"acme","resource":"orders-db","workflowRunName":"run-1"}`,
		},
		{
			name:  "metrics scope mixes resource and releaseLine",
			path:  "/api/v1/metrics/query",
			scope: `{"namespace":"acme","project":"orders","resource":"orders-db","environment":"development","releaseLine":"v2"}`,
			extra: `,"metric":"resource"`,
		},
		{
			name:    "logs scope without environment",
			path:    "/api/v1/logs/query",
			scope:   `{"namespace":"acme","project":"orders","resource":"orders-db"}`,
			wantMsg: "searchScope.environment is required",
		},
		{
			name:    "events scope without project",
			path:    "/api/v1/events/query",
			scope:   `{"namespace":"acme","resource":"orders-db","environment":"development"}`,
			wantMsg: "searchScope.project is required",
		},
		{
			name:    "metrics scope with a blank resource",
			path:    "/api/v1/metrics/query",
			scope:   `{"namespace":"acme","project":"orders","resource":"  ","environment":"development"}`,
			extra:   `,"metric":"resource"`,
			wantMsg: "searchScope.resource is required",
		},
		{
			name:    "http metrics of a resource",
			path:    "/api/v1/metrics/query",
			scope:   resourceScopeJSON,
			extra:   `,"metric":"http"`,
			wantMsg: "a resource searchScope supports only metric resource",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// The mocks carry no expectations, so a request that reaches a service fails the test.
			h := &Handler{
				baseHandler:    baseHandler{logger: noopLogger()},
				logsService:    servicemocks.NewMockLogsQuerier(t),
				eventsService:  servicemocks.NewMockEventsQuerier(t),
				metricsService: servicemocks.NewMockMetricsQuerier(t),
			}
			rr := serve(t, h, httptest.NewRequest(http.MethodPost, tc.path, resourceScopeBody(tc.scope, tc.extra)))
			require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
			if tc.wantMsg != "" {
				assert.Contains(t, rr.Body.String(), tc.wantMsg)
			}
		})
	}
}
