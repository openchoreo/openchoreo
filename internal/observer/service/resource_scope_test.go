// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	authzcore "github.com/openriti-platform/openriti/internal/authz/core"
	coremocks "github.com/openriti-platform/openriti/internal/authz/core/mocks"
	"github.com/openriti-platform/openriti/internal/observer/config"
	"github.com/openriti-platform/openriti/internal/observer/service/mocks"
	"github.com/openriti-platform/openriti/internal/observer/types"
	"github.com/openriti-platform/openriti/pkg/observability"
)

const (
	sampleResourceUID = "c3d4e5f6-a7b8-4c9d-8e0f-2a3b4c5d6e7f"
	// otherProject is a project that does not own the Resource orders-db.
	otherProject    = "payments"
	otherProjectUID = "d4e5f6a7-b8c9-4d0e-9f1a-3b4c5d6e7f80"
)

// newResourceScopeResolver resolves the projects orders and payments, the Resource orders-db
// that orders owns, the Resource blank-owner-db whose owner is whitespace, and the environment
// development, in the namespace acme. Anything else is not found.
func newResourceScopeResolver(t *testing.T) *ResourceUIDResolver {
	t.Helper()
	tokens := newAlwaysOKTokenServer(t)
	t.Cleanup(tokens.Close)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces/acme/projects/orders":
			_, _ = fmt.Fprintf(w, `{"metadata":{"uid":%q}}`, sampleProjectUID)
		case "/api/v1/namespaces/acme/projects/" + otherProject:
			_, _ = fmt.Fprintf(w, `{"metadata":{"uid":%q}}`, otherProjectUID)
		case "/api/v1/namespaces/acme/resources/orders-db":
			_, _ = fmt.Fprintf(w, `{"metadata":{"uid":%q},"spec":{"owner":{"projectName":"orders"}}}`, sampleResourceUID)
		case "/api/v1/namespaces/acme/resources/blank-owner-db":
			_, _ = fmt.Fprintf(w, `{"metadata":{"uid":%q},"spec":{"owner":{"projectName":"   "}}}`, sampleResourceUID)
		case "/api/v1/namespaces/acme/environments/development":
			_, _ = fmt.Fprintf(w, `{"metadata":{"uid":%q}}`, sampleEnvironmentUID)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(api.Close)
	return newTestResolver(t, api, tokens, nil)
}

// requireResourceNotFound asserts that the Resource, not its project, was not found.
func requireResourceNotFound(t *testing.T, err error) {
	t.Helper()
	var notFound *NotFoundError
	require.ErrorAs(t, err, &notFound)
	assert.Equal(t, "resource", notFound.Kind)
}

func ordersDBScope() *types.ResourceSearchScope {
	return &types.ResourceSearchScope{
		Namespace:   "acme",
		Project:     "orders",
		Resource:    "orders-db",
		Environment: "development",
	}
}

func TestResolveResourceScope(t *testing.T) {
	resolver := newResourceScopeResolver(t)

	got, err := resolveResourceScope(context.Background(), resolver, ordersDBScope())
	require.NoError(t, err)
	assert.Equal(t, &resolvedResourceScope{
		NamespaceName:  "acme",
		ProjectUID:     sampleProjectUID,
		ResourceUID:    sampleResourceUID,
		EnvironmentUID: sampleEnvironmentUID,
	}, got)

	t.Run("resource of another project", func(t *testing.T) {
		scope := ordersDBScope()
		scope.Project = otherProject
		_, err := resolveResourceScope(context.Background(), resolver, scope)
		require.ErrorIs(t, err, ErrResourceNotFound)
		requireResourceNotFound(t, err)
	})

	t.Run("resource that does not exist", func(t *testing.T) {
		scope := ordersDBScope()
		scope.Resource = "missing-db"
		_, err := resolveResourceScope(context.Background(), resolver, scope)
		var notFound *NotFoundError
		require.ErrorAs(t, err, &notFound)
		assert.Equal(t, `resource "missing-db" not found`, notFound.Error())
	})

	t.Run("environment that does not exist", func(t *testing.T) {
		scope := ordersDBScope()
		scope.Environment = "staging"
		_, err := resolveResourceScope(context.Background(), resolver, scope)
		var notFound *NotFoundError
		require.ErrorAs(t, err, &notFound)
		assert.Equal(t, "environment", notFound.Kind)
	})

	t.Run("scope without an environment", func(t *testing.T) {
		// An empty UID would widen the adapter query beyond the Resource's environment.
		scope := ordersDBScope()
		scope.Environment = ""
		_, err := resolveResourceScope(context.Background(), resolver, scope)
		require.ErrorContains(t, err, "requires project, resource and environment")
	})

	t.Run("nil resolver", func(t *testing.T) {
		_, err := resolveResourceScope(context.Background(), nil, ordersDBScope())
		require.Error(t, err)
	})
}

func TestGetResourceUIDRejectsAResourceOfAnotherProject(t *testing.T) {
	resolver := newResourceScopeResolver(t)

	_, err := resolver.GetResourceUID(context.Background(), "acme", otherProject, "orders-db")
	require.Error(t, err)
	var notFound *NotFoundError
	require.ErrorAs(t, err, &notFound)
	assert.Equal(t, "resource", notFound.Kind)
	assert.Equal(t, `resource "orders-db" not found`, notFound.Error(), "the client-facing error must not name the owning project; the wrapped error keeps it for operator logs")

	uid, err := resolver.GetResourceUID(context.Background(), "acme", "orders", "")
	require.NoError(t, err)
	assert.Empty(t, uid)

	// A whitespace-only owner is not "no owner": it must not match every project.
	_, err = resolver.GetResourceUID(context.Background(), "acme", "orders", "blank-owner-db")
	requireResourceNotFound(t, err)
}

func TestResourceScopeHTTPError(t *testing.T) {
	for _, tc := range []struct {
		status       int
		notSupported bool
		wantErr      bool
	}{
		{status: http.StatusOK},
		{status: http.StatusNotFound, notSupported: true, wantErr: true},
		{status: http.StatusMethodNotAllowed, notSupported: true, wantErr: true},
		{status: http.StatusNotImplemented, notSupported: true, wantErr: true},
		{status: http.StatusBadRequest, wantErr: true},
		{status: http.StatusInternalServerError, wantErr: true},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			resp := &http.Response{StatusCode: tc.status, Body: io.NopCloser(http.NoBody)}
			err := resourceScopeHTTPError(resp, "logs adapter")
			if !tc.wantErr {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Equal(t, tc.notSupported, errors.Is(err, ErrResourceScopeNotSupported))
			assert.Contains(t, err.Error(), "logs adapter")
		})
	}
}

// fakeResourceLogsAdapter is a logs adapter that can also query the logs of a Resource.
type fakeResourceLogsAdapter struct {
	fakeLogsAdapter
	resourceResult *observability.ResourceLogsResult
	resourceErr    error
	lastResource   observability.ResourceLogsParams
}

func (f *fakeResourceLogsAdapter) GetResourceLogs(_ context.Context,
	params observability.ResourceLogsParams,
) (*observability.ResourceLogsResult, error) {
	f.lastResource = params
	return f.resourceResult, f.resourceErr
}

func newResourceLogsService(t *testing.T, adapter observability.LogsAdapter) *LogsService {
	t.Helper()
	svc, err := NewLogsService(adapter, newResourceScopeResolver(t), &config.Config{}, discardLogger())
	require.NoError(t, err)
	return svc
}

func resourceLogsRequest() *types.LogsQueryRequest {
	return &types.LogsQueryRequest{
		SearchScope:  &types.SearchScope{Resource: ordersDBScope()},
		StartTime:    "2026-11-16T10:00:00Z",
		EndTime:      "2026-11-16T11:00:00Z",
		SearchPhrase: "connection refused",
		LogLevels:    []string{"ERROR"},
		Limit:        50,
		SortOrder:    "asc",
	}
}

func TestLogsService_ResourceScope(t *testing.T) {
	ts := time.Date(2026, 11, 16, 10, 30, 0, 0, time.UTC)
	adapter := &fakeResourceLogsAdapter{resourceResult: &observability.ResourceLogsResult{
		Logs: []observability.LogEntry{{
			Timestamp:     ts,
			Log:           "FATAL: password authentication failed",
			LogLevel:      "ERROR",
			ResourceID:    sampleResourceUID,
			ResourceName:  "orders-db",
			ProjectID:     sampleProjectUID,
			ProjectName:   "orders",
			EnvironmentID: sampleEnvironmentUID,
			NamespaceName: "acme",
			PodName:       "orders-db-0",
			ContainerName: "postgres",
		}},
		TotalCount: 1,
		Took:       7,
	}}

	resp, err := newResourceLogsService(t, adapter).QueryLogs(context.Background(), resourceLogsRequest())
	require.NoError(t, err)

	assert.False(t, adapter.componentCalled, "a resource scope must not run a component query")
	assert.Equal(t, observability.ResourceLogsParams{
		ResourceID:    sampleResourceUID,
		EnvironmentID: sampleEnvironmentUID,
		ProjectID:     sampleProjectUID,
		Namespace:     "acme",
		StartTime:     time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC),
		EndTime:       time.Date(2026, 11, 16, 11, 0, 0, 0, time.UTC),
		SearchPhrase:  "connection refused",
		LogLevels:     []string{"ERROR"},
		Limit:         50,
		SortOrder:     "asc",
	}, adapter.lastResource)

	require.Len(t, resp.Logs, 1)
	assert.Equal(t, 1, resp.Total)
	assert.Equal(t, 7, resp.TookMs)
	entry := resp.Logs[0]
	assert.Equal(t, "ERROR", entry.Level)
	require.NotNil(t, entry.Metadata)
	assert.Equal(t, "orders-db", entry.Metadata.ResourceName)
	assert.Equal(t, sampleResourceUID, entry.Metadata.ResourceUID)
	assert.Equal(t, "orders", entry.Metadata.ProjectName)
	assert.Equal(t, "orders-db-0", entry.Metadata.PodName)
	assert.Empty(t, entry.Metadata.ComponentUID)
}

func TestLogsService_ResourceScopeErrors(t *testing.T) {
	t.Run("adapter without resource support", func(t *testing.T) {
		adapter := &fakeLogsAdapter{}
		_, err := newResourceLogsService(t, adapter).QueryLogs(context.Background(), resourceLogsRequest())
		require.ErrorIs(t, err, ErrResourceScopeNotSupported)
		assert.False(t, adapter.componentCalled)
	})

	t.Run("adapter declines the resource scope", func(t *testing.T) {
		adapter := &fakeResourceLogsAdapter{resourceErr: fmt.Errorf("%w: logs adapter", ErrResourceScopeNotSupported)}
		_, err := newResourceLogsService(t, adapter).QueryLogs(context.Background(), resourceLogsRequest())
		require.ErrorIs(t, err, ErrResourceScopeNotSupported)
	})

	t.Run("resource of another project", func(t *testing.T) {
		adapter := &fakeResourceLogsAdapter{}
		req := resourceLogsRequest()
		req.SearchScope.Resource.Project = otherProject
		_, err := newResourceLogsService(t, adapter).QueryLogs(context.Background(), req)
		require.ErrorIs(t, err, ErrResourceNotFound)
		require.ErrorIs(t, err, ErrLogsResolveSearchScope)
		requireResourceNotFound(t, err)
		assert.Empty(t, adapter.lastResource.ResourceID, "the adapter must not be queried")
	})

	t.Run("adapter returns nil", func(t *testing.T) {
		adapter := &fakeResourceLogsAdapter{}
		_, err := newResourceLogsService(t, adapter).QueryLogs(context.Background(), resourceLogsRequest())
		require.ErrorIs(t, err, ErrLogsRetrieval)
	})
}

// fakeResourceEventsAdapter is an events adapter that can also query the events of a Resource.
type fakeResourceEventsAdapter struct {
	fakeEventsAdapter
	resourceResult *observability.ResourceEventsResult
	resourceErr    error
	lastResource   observability.ResourceEventsParams
}

func (f *fakeResourceEventsAdapter) GetResourceEvents(_ context.Context,
	params observability.ResourceEventsParams,
) (*observability.ResourceEventsResult, error) {
	f.lastResource = params
	return f.resourceResult, f.resourceErr
}

func newResourceEventsService(t *testing.T, adapter observability.EventsAdapter) *EventsService {
	t.Helper()
	svc, err := NewEventsService(adapter, newResourceScopeResolver(t), &config.Config{}, discardLogger())
	require.NoError(t, err)
	return svc
}

func resourceEventsRequest() *types.EventsQueryRequest {
	return &types.EventsQueryRequest{
		SearchScope: &types.SearchScope{Resource: ordersDBScope()},
		StartTime:   "2026-11-16T10:00:00Z",
		EndTime:     "2026-11-16T11:00:00Z",
		Limit:       20,
		SortOrder:   "desc",
	}
}

func TestEventsService_ResourceScope(t *testing.T) {
	adapter := &fakeResourceEventsAdapter{resourceResult: &observability.ResourceEventsResult{
		Events: []observability.EventEntry{{
			Timestamp:    time.Date(2026, 11, 16, 10, 5, 0, 0, time.UTC),
			Message:      "create Pod orders-db-0 in StatefulSet orders-db failed",
			Type:         "Warning",
			Reason:       "FailedCreate",
			ResourceID:   sampleResourceUID,
			ResourceName: "orders-db",
			ObjectKind:   "StatefulSet",
			ObjectName:   "orders-db",
		}},
		TotalCount: 1,
	}}

	resp, err := newResourceEventsService(t, adapter).QueryEvents(context.Background(), resourceEventsRequest())
	require.NoError(t, err)

	assert.False(t, adapter.componentCalled, "a resource scope must not run a component query")
	assert.Equal(t, sampleResourceUID, adapter.lastResource.ResourceID)
	assert.Equal(t, sampleProjectUID, adapter.lastResource.ProjectID)
	assert.Equal(t, sampleEnvironmentUID, adapter.lastResource.EnvironmentID)
	assert.Equal(t, "acme", adapter.lastResource.Namespace)
	assert.Equal(t, 20, adapter.lastResource.Limit)
	assert.Equal(t, "desc", adapter.lastResource.SortOrder)

	require.Len(t, resp.Events, 1)
	require.NotNil(t, resp.Events[0].Metadata)
	assert.Equal(t, "orders-db", resp.Events[0].Metadata.ResourceName)
	assert.Equal(t, sampleResourceUID, resp.Events[0].Metadata.ResourceUID)
	assert.Equal(t, "StatefulSet", resp.Events[0].Metadata.ObjectKind)
}

func TestEventsService_ResourceScopeNotSupported(t *testing.T) {
	adapter := &fakeEventsAdapter{}
	_, err := newResourceEventsService(t, adapter).QueryEvents(context.Background(), resourceEventsRequest())
	require.ErrorIs(t, err, ErrResourceScopeNotSupported)
	assert.False(t, adapter.componentCalled)
}

func TestEventsService_ResourceScopeErrors(t *testing.T) {
	t.Run("adapter failure", func(t *testing.T) {
		adapter := &fakeResourceEventsAdapter{resourceErr: errors.New("boom")}
		_, err := newResourceEventsService(t, adapter).QueryEvents(context.Background(), resourceEventsRequest())
		require.ErrorIs(t, err, ErrEventsRetrieval)
	})

	t.Run("adapter returns nil", func(t *testing.T) {
		adapter := &fakeResourceEventsAdapter{}
		_, err := newResourceEventsService(t, adapter).QueryEvents(context.Background(), resourceEventsRequest())
		require.ErrorIs(t, err, ErrEventsRetrieval)
	})
}

const sampleResourceLogsResponse = `{
  "logs": [
    {
      "timestamp": "2026-11-16T10:30:00.123456Z",
      "log": "FATAL: password authentication failed",
      "level": "ERROR",
      "metadata": {
        "resourceName": "orders-db",
        "resourceUid": "c3d4e5f6-a7b8-4c9d-8e0f-2a3b4c5d6e7f",
        "projectName": "orders",
        "projectUid": "5f3d8a1b-2c4e-4d7f-9a6b-1e2c3d4f5a6b",
        "environmentName": "development",
        "environmentUid": "b2c3d4e5-f6a7-4b8c-9d0e-1f2a3b4c5d6e",
        "namespaceName": "acme",
        "podName": "orders-db-0",
        "podNamespace": "dp-acme-orders-development",
        "containerName": "postgres"
      }
    }
  ],
  "total": 1,
  "tookMs": 4
}`

// newResourceAdapterServer serves body on path and records the decoded request body.
func newResourceAdapterServer(t *testing.T, path string, status int, body string, gotBody *map[string]any) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != path {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if gotBody != nil {
			require.NoError(t, json.NewDecoder(r.Body).Decode(gotBody))
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestLogsAdapter_GetResourceLogs(t *testing.T) {
	var gotBody map[string]any
	server := newResourceAdapterServer(t, "/api/v1alpha1/resources/logs/query", http.StatusOK,
		sampleResourceLogsResponse, &gotBody)
	adapter, err := NewLogsAdapter(LogsAdapterConfig{BaseURL: server.URL})
	require.NoError(t, err)

	result, err := adapter.GetResourceLogs(context.Background(), observability.ResourceLogsParams{
		ResourceID:    sampleResourceUID,
		EnvironmentID: sampleEnvironmentUID,
		ProjectID:     sampleProjectUID,
		Namespace:     "acme",
		StartTime:     time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC),
		EndTime:       time.Date(2026, 11, 16, 11, 0, 0, 0, time.UTC),
		LogLevels:     []string{"ERROR"},
		Limit:         50,
		SortOrder:     "asc",
	})
	require.NoError(t, err)

	assert.Equal(t, map[string]any{
		"namespace":      "acme",
		"projectUid":     sampleProjectUID,
		"resourceUid":    sampleResourceUID,
		"environmentUid": sampleEnvironmentUID,
	}, gotBody["searchScope"])
	assert.Equal(t, []any{"ERROR"}, gotBody["logLevels"])
	assert.EqualValues(t, 50, gotBody["limit"])
	assert.Equal(t, "asc", gotBody["sortOrder"])
	assert.NotContains(t, gotBody, "searchPhrase", "an empty search phrase is omitted")

	require.Len(t, result.Logs, 1)
	assert.Equal(t, 1, result.TotalCount)
	assert.Equal(t, 4, result.Took)
	entry := result.Logs[0]
	assert.Equal(t, "orders-db", entry.ResourceName)
	assert.Equal(t, sampleResourceUID, entry.ResourceID)
	assert.Equal(t, sampleProjectUID, entry.ProjectID)
	assert.Equal(t, "orders-db-0", entry.PodName)
	assert.Equal(t, "postgres", entry.ContainerName)
	assert.Equal(t, 123456000, entry.Timestamp.Nanosecond())
}

func TestLogsAdapter_GetResourceLogsWithoutResourceSupport(t *testing.T) {
	// An adapter that predates resource scopes has no resource logs endpoint.
	server := newResourceAdapterServer(t, "/api/v1/logs/query", http.StatusOK, `{"logs":[]}`, nil)
	adapter, err := NewLogsAdapter(LogsAdapterConfig{BaseURL: server.URL})
	require.NoError(t, err)

	_, err = adapter.GetResourceLogs(context.Background(), observability.ResourceLogsParams{ResourceID: sampleResourceUID})
	require.ErrorIs(t, err, ErrResourceScopeNotSupported)
}

func TestLogsAdapter_GetResourceEvents(t *testing.T) {
	const body = `{
  "events": [
    {
      "timestamp": "2026-11-16T10:05:00Z",
      "message": "create Pod orders-db-0 in StatefulSet orders-db failed",
      "type": "Warning",
      "reason": "FailedCreate",
      "metadata": {
        "resourceName": "orders-db",
        "resourceUid": "c3d4e5f6-a7b8-4c9d-8e0f-2a3b4c5d6e7f",
        "projectUid": "5f3d8a1b-2c4e-4d7f-9a6b-1e2c3d4f5a6b",
        "objectKind": "StatefulSet",
        "objectName": "orders-db"
      }
    }
  ],
  "total": 1,
  "tookMs": 3
}`
	var gotBody map[string]any
	server := newResourceAdapterServer(t, "/api/v1alpha1/resources/events/query", http.StatusOK, body, &gotBody)
	adapter, err := NewLogsAdapter(LogsAdapterConfig{BaseURL: server.URL})
	require.NoError(t, err)

	result, err := adapter.GetResourceEvents(context.Background(), observability.ResourceEventsParams{
		ResourceID:    sampleResourceUID,
		EnvironmentID: sampleEnvironmentUID,
		ProjectID:     sampleProjectUID,
		Namespace:     "acme",
		StartTime:     time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC),
		EndTime:       time.Date(2026, 11, 16, 11, 0, 0, 0, time.UTC),
	})
	require.NoError(t, err)

	assert.Equal(t, map[string]any{
		"namespace":      "acme",
		"projectUid":     sampleProjectUID,
		"resourceUid":    sampleResourceUID,
		"environmentUid": sampleEnvironmentUID,
	}, gotBody["searchScope"])
	assert.NotContains(t, gotBody, "limit")
	assert.NotContains(t, gotBody, "sortOrder")

	require.Len(t, result.Events, 1)
	assert.Equal(t, 1, result.TotalCount)
	assert.Equal(t, 3, result.Took)
	assert.Equal(t, "orders-db", result.Events[0].ResourceName)
	assert.Equal(t, sampleResourceUID, result.Events[0].ResourceID)
	assert.Equal(t, "FailedCreate", result.Events[0].Reason)
}

func TestLogsAdapter_GetResourceEventsLimitAndSortOrder(t *testing.T) {
	var gotBody map[string]any
	server := newResourceAdapterServer(t, "/api/v1alpha1/resources/events/query", http.StatusOK,
		`{"events":[],"total":0}`, &gotBody)
	adapter, err := NewLogsAdapter(LogsAdapterConfig{BaseURL: server.URL})
	require.NoError(t, err)

	result, err := adapter.GetResourceEvents(context.Background(), observability.ResourceEventsParams{
		ResourceID: sampleResourceUID,
		Limit:      20,
		SortOrder:  "desc",
	})
	require.NoError(t, err)
	assert.EqualValues(t, 20, gotBody["limit"])
	assert.Equal(t, "desc", gotBody["sortOrder"])
	assert.Empty(t, result.Events)
	assert.Zero(t, result.Took, "a response without tookMs reports zero")
}

// droppingServerURL returns the URL of a server that closes every connection
// without a response. It holds its port for the whole test, so another
// listener can't take the port and answer instead, as with a closed server.
func droppingServerURL(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestLogsAdapter_ResourceQueryFailures(t *testing.T) {
	logsParams := observability.ResourceLogsParams{ResourceID: sampleResourceUID}
	eventsParams := observability.ResourceEventsParams{ResourceID: sampleResourceUID}

	t.Run("adapter unreachable", func(t *testing.T) {
		adapter, err := NewLogsAdapter(LogsAdapterConfig{BaseURL: droppingServerURL(t)})
		require.NoError(t, err)
		_, err = adapter.GetResourceLogs(context.Background(), logsParams)
		require.ErrorContains(t, err, "query resource logs")
		_, err = adapter.GetResourceEvents(context.Background(), eventsParams)
		require.ErrorContains(t, err, "query resource events")
	})

	t.Run("undecodable logs response", func(t *testing.T) {
		server := newResourceAdapterServer(t, "/api/v1alpha1/resources/logs/query", http.StatusOK, `not json`, nil)
		adapter, err := NewLogsAdapter(LogsAdapterConfig{BaseURL: server.URL})
		require.NoError(t, err)
		_, err = adapter.GetResourceLogs(context.Background(), logsParams)
		require.ErrorContains(t, err, "failed to decode")
	})

	t.Run("undecodable events response", func(t *testing.T) {
		server := newResourceAdapterServer(t, "/api/v1alpha1/resources/events/query", http.StatusOK, `not json`, nil)
		adapter, err := NewLogsAdapter(LogsAdapterConfig{BaseURL: server.URL})
		require.NoError(t, err)
		_, err = adapter.GetResourceEvents(context.Background(), eventsParams)
		require.ErrorContains(t, err, "failed to decode")
	})
}

func TestLogsAdapter_GetResourceEventsNotImplemented(t *testing.T) {
	server := newResourceAdapterServer(t, "/api/v1alpha1/resources/events/query", http.StatusNotImplemented, `{}`, nil)
	adapter, err := NewLogsAdapter(LogsAdapterConfig{BaseURL: server.URL})
	require.NoError(t, err)

	_, err = adapter.GetResourceEvents(context.Background(), observability.ResourceEventsParams{ResourceID: sampleResourceUID})
	require.ErrorIs(t, err, ErrResourceScopeNotSupported)
	assert.False(t, errors.Is(err, ErrEventsNotImplemented),
		"a declined resource scope is not the adapter lacking events altogether")
}

func resourceMetricsRequest() *types.MetricsQueryRequest {
	step := "5m"
	return &types.MetricsQueryRequest{
		Metric:        types.MetricTypeResource,
		StartTime:     "2026-11-16T10:00:00Z",
		EndTime:       "2026-11-16T11:00:00Z",
		Step:          &step,
		ResourceScope: ordersDBScope(),
	}
}

func TestMetricsAdapter_ResourceScope(t *testing.T) {
	var gotBody map[string]any
	server := newResourceAdapterServer(t, "/api/v1alpha1/resources/metrics/query", http.StatusOK,
		`{"cpuUsage":[{"timestamp":"2026-11-16T10:00:00Z","value":0.25}]}`, &gotBody)
	adapter := NewMetricsAdapter(server.URL, 5*time.Second, newResourceScopeResolver(t), discardLogger())

	result, err := adapter.QueryMetrics(context.Background(), resourceMetricsRequest())
	require.NoError(t, err)

	assert.Equal(t, map[string]any{
		"metric":    "resource",
		"startTime": "2026-11-16T10:00:00Z",
		"endTime":   "2026-11-16T11:00:00Z",
		"step":      "5m",
		"searchScope": map[string]any{
			"namespace":      "acme",
			"projectUid":     sampleProjectUID,
			"resourceUid":    sampleResourceUID,
			"environmentUid": sampleEnvironmentUID,
		},
	}, gotBody)
	assert.JSONEq(t, `{"cpuUsage":[{"timestamp":"2026-11-16T10:00:00Z","value":0.25}]}`,
		string(result.(json.RawMessage)))
}

func TestMetricsAdapter_ResourceScopeErrors(t *testing.T) {
	t.Run("adapter without resource support", func(t *testing.T) {
		server := newResourceAdapterServer(t, "/api/v1/metrics/query", http.StatusOK, `{}`, nil)
		adapter := NewMetricsAdapter(server.URL, 5*time.Second, newResourceScopeResolver(t), discardLogger())
		_, err := adapter.QueryMetrics(context.Background(), resourceMetricsRequest())
		require.ErrorIs(t, err, ErrResourceScopeNotSupported)
	})

	t.Run("adapter failure", func(t *testing.T) {
		server := newResourceAdapterServer(t, "/api/v1alpha1/resources/metrics/query",
			http.StatusInternalServerError, `{"message":"boom"}`, nil)
		adapter := NewMetricsAdapter(server.URL, 5*time.Second, newResourceScopeResolver(t), discardLogger())
		_, err := adapter.QueryMetrics(context.Background(), resourceMetricsRequest())
		require.ErrorIs(t, err, ErrMetricsRetrieval)
		assert.False(t, errors.Is(err, ErrResourceScopeNotSupported))
	})

	t.Run("adapter unreachable", func(t *testing.T) {
		adapter := NewMetricsAdapter(droppingServerURL(t), 5*time.Second, newResourceScopeResolver(t), discardLogger())
		_, err := adapter.QueryMetrics(context.Background(), resourceMetricsRequest())
		require.ErrorIs(t, err, ErrMetricsRetrieval)
	})

	t.Run("undecodable response", func(t *testing.T) {
		server := newResourceAdapterServer(t, "/api/v1alpha1/resources/metrics/query", http.StatusOK, `not json`, nil)
		adapter := NewMetricsAdapter(server.URL, 5*time.Second, newResourceScopeResolver(t), discardLogger())
		_, err := adapter.QueryMetrics(context.Background(), resourceMetricsRequest())
		require.ErrorIs(t, err, ErrMetricsRetrieval)
	})

	t.Run("http metrics", func(t *testing.T) {
		adapter := NewMetricsAdapter("http://unused", 5*time.Second, newResourceScopeResolver(t), discardLogger())
		req := resourceMetricsRequest()
		req.Metric = types.MetricTypeHTTP
		_, err := adapter.QueryMetrics(context.Background(), req)
		require.ErrorIs(t, err, ErrMetricsInvalidRequest)
	})

	t.Run("resource of another project", func(t *testing.T) {
		adapter := NewMetricsAdapter("http://unused", 5*time.Second, newResourceScopeResolver(t), discardLogger())
		req := resourceMetricsRequest()
		req.ResourceScope.Project = otherProject
		_, err := adapter.QueryMetrics(context.Background(), req)
		require.ErrorIs(t, err, ErrResourceNotFound)
		require.ErrorIs(t, err, ErrMetricsResolveSearchScope)
		requireResourceNotFound(t, err)
	})
}

// capturePDP allows every request and records the last one.
func capturePDP(t *testing.T, got **authzcore.EvaluateRequest) *coremocks.MockPDP {
	t.Helper()
	pdp := coremocks.NewMockPDP(t)
	pdp.EXPECT().Evaluate(mock.Anything, mock.Anything).
		Run(func(_ context.Context, req *authzcore.EvaluateRequest) { *got = req }).
		Return(&authzcore.Decision{Decision: true}, nil).Once()
	return pdp
}

func assertResourceAuthz(t *testing.T, got *authzcore.EvaluateRequest, action string) {
	t.Helper()
	require.NotNil(t, got)
	assert.Equal(t, action, got.Action)
	assert.Equal(t, "resource", got.Resource.Type)
	assert.Equal(t, "orders-db", got.Resource.ID)
	assert.Equal(t, authzcore.ResourceHierarchy{
		Namespace: "acme", Project: "orders", Resource: "orders-db",
	}, got.Resource.Hierarchy)
	assert.Equal(t, "acme/development", got.Context.Resource.Environment)
}

func TestResourceScopeAuthz(t *testing.T) {
	t.Run("logs", func(t *testing.T) {
		inner := mocks.NewMockLogsQuerier(t)
		inner.EXPECT().QueryLogs(mock.Anything, mock.Anything).Return(&types.LogsQueryResponse{}, nil)
		var got *authzcore.EvaluateRequest
		_, err := NewLogsServiceWithAuthz(inner, capturePDP(t, &got), testLogger()).
			QueryLogs(authedCtx(), resourceLogsRequest())
		require.NoError(t, err)
		assertResourceAuthz(t, got, "logs:view")
	})

	t.Run("events", func(t *testing.T) {
		inner := mocks.NewMockEventsQuerier(t)
		inner.EXPECT().QueryEvents(mock.Anything, mock.Anything).Return(&types.EventsQueryResponse{}, nil)
		var got *authzcore.EvaluateRequest
		_, err := NewEventsServiceWithAuthz(inner, capturePDP(t, &got), testLogger()).
			QueryEvents(authedCtx(), resourceEventsRequest())
		require.NoError(t, err)
		assertResourceAuthz(t, got, "events:view")
	})

	t.Run("metrics", func(t *testing.T) {
		inner := mocks.NewMockMetricsQuerier(t)
		inner.EXPECT().QueryMetrics(mock.Anything, mock.Anything).Return(json.RawMessage(`{}`), nil)
		var got *authzcore.EvaluateRequest
		_, err := NewMetricsServiceWithAuthz(inner, capturePDP(t, &got), testLogger()).
			QueryMetrics(authedCtx(), resourceMetricsRequest())
		require.NoError(t, err)
		assertResourceAuthz(t, got, "metrics:view")
	})

	t.Run("denied", func(t *testing.T) {
		inner := mocks.NewMockLogsQuerier(t)
		_, err := NewLogsServiceWithAuthz(inner, mockPDPDeny(t), testLogger()).
			QueryLogs(authedCtx(), resourceLogsRequest())
		require.Error(t, err)
	})
}

func TestLogsQueryParametersResourceScope(t *testing.T) {
	params := logsQueryParameters(resourceLogsRequest())
	assert.Equal(t, map[string]any{
		"namespace":   "acme",
		"project":     "orders",
		"resource":    "orders-db",
		"environment": "development",
	}, params["searchScope"])
}
