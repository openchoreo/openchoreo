// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/openchoreo/openchoreo/internal/observer/config"
	"github.com/openchoreo/openchoreo/internal/observer/types"
	"github.com/openchoreo/openchoreo/pkg/observability"
)

// newRegexAdapterServer answers every request with status and body, sets the regexPhrase
// confirmation header when applied is true, and records the decoded request body.
func newRegexAdapterServer(t *testing.T, status int, body string, applied bool, gotBody *map[string]any) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gotBody != nil {
			assert.NoError(t, json.NewDecoder(r.Body).Decode(gotBody))
		}
		if applied {
			w.Header().Set(observability.RegexPhraseAppliedHeader, "true")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func newTestLogsAdapter(t *testing.T, server *httptest.Server) *LogsAdapter {
	t.Helper()
	adapter, err := NewLogsAdapter(LogsAdapterConfig{BaseURL: server.URL})
	require.NoError(t, err)
	return adapter
}

var regexTestWindow = struct{ start, end time.Time }{
	start: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC),
	end:   time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC),
}

func TestLogsAdapter_RegexPhrase(t *testing.T) {
	ctx := context.Background()

	t.Run("component logs send the pattern and read the confirmation", func(t *testing.T) {
		var gotBody map[string]any
		adapter := newTestLogsAdapter(t, newRegexAdapterServer(t, http.StatusOK, `{"logs":[]}`, true, &gotBody))

		result, err := adapter.GetComponentApplicationLogs(ctx, observability.ComponentApplicationLogsParams{
			Namespace: "acme", StartTime: regexTestWindow.start, EndTime: regexTestWindow.end, RegexPhrase: "(?i)timeout",
		})
		require.NoError(t, err)
		assert.Equal(t, "(?i)timeout", gotBody["regexPhrase"])
		assert.True(t, result.RegexPhraseApplied)
	})

	t.Run("workflow logs send the pattern and read the confirmation", func(t *testing.T) {
		var gotBody map[string]any
		adapter := newTestLogsAdapter(t, newRegexAdapterServer(t, http.StatusOK, `{"logs":[]}`, true, &gotBody))

		result, err := adapter.GetWorkflowLogs(ctx, observability.WorkflowLogsParams{
			Namespace: "acme", WorkflowRunName: "build-1", StartTime: regexTestWindow.start, EndTime: regexTestWindow.end,
			RegexPhrase: "exit code [1-9]",
		})
		require.NoError(t, err)
		assert.Equal(t, "exit code [1-9]", gotBody["regexPhrase"])
		assert.True(t, result.RegexPhraseApplied)
	})

	t.Run("resource logs send the pattern and read the confirmation", func(t *testing.T) {
		var gotBody map[string]any
		adapter := newTestLogsAdapter(t, newRegexAdapterServer(t, http.StatusOK, `{"logs":[]}`, true, &gotBody))

		result, err := adapter.GetResourceLogs(ctx, observability.ResourceLogsParams{
			Namespace: "acme", ProjectID: sampleProjectUID, ResourceID: sampleResourceUID, EnvironmentID: sampleEnvironmentUID,
			StartTime: regexTestWindow.start, EndTime: regexTestWindow.end, RegexPhrase: "^FATAL",
		})
		require.NoError(t, err)
		assert.Equal(t, "^FATAL", gotBody["regexPhrase"])
		assert.True(t, result.RegexPhraseApplied)
	})

	t.Run("an adapter without support doesn't confirm", func(t *testing.T) {
		var gotBody map[string]any
		adapter := newTestLogsAdapter(t, newRegexAdapterServer(t, http.StatusOK, `{"logs":[]}`, false, &gotBody))

		result, err := adapter.GetComponentApplicationLogs(ctx, observability.ComponentApplicationLogsParams{
			Namespace: "acme", StartTime: regexTestWindow.start, EndTime: regexTestWindow.end,
		})
		require.NoError(t, err)
		assert.NotContains(t, gotBody, "regexPhrase", "an empty pattern is omitted")
		assert.False(t, result.RegexPhraseApplied)
	})

	t.Run("a 400 with the regexPhrase code is a rejection with the adapter's message", func(t *testing.T) {
		adapter := newTestLogsAdapter(t, newRegexAdapterServer(t, http.StatusBadRequest,
			`{"title":"badRequest","errorCode":"OBS-V1-L-09","message":"OpenSearch can't run regexPhrase: too complex"}`, false, nil))

		_, err := adapter.GetComponentApplicationLogs(ctx, observability.ComponentApplicationLogsParams{
			Namespace: "acme", StartTime: regexTestWindow.start, EndTime: regexTestWindow.end, RegexPhrase: "(a|b)*c",
		})
		var rejected *RegexPhraseRejectedError
		require.ErrorAs(t, err, &rejected)
		assert.Equal(t, "OpenSearch can't run regexPhrase: too complex", rejected.Message)

		_, err = adapter.GetResourceLogs(ctx, observability.ResourceLogsParams{
			Namespace: "acme", ProjectID: sampleProjectUID, ResourceID: sampleResourceUID, EnvironmentID: sampleEnvironmentUID,
			StartTime: regexTestWindow.start, EndTime: regexTestWindow.end, RegexPhrase: "(a|b)*c",
		})
		require.ErrorAs(t, err, &rejected)
	})

	t.Run("a rejection without a message still names the pattern", func(t *testing.T) {
		adapter := newTestLogsAdapter(t, newRegexAdapterServer(t, http.StatusBadRequest, `{"errorCode":"OBS-V1-L-09"}`, false, nil))

		_, err := adapter.GetWorkflowLogs(ctx, observability.WorkflowLogsParams{
			Namespace: "acme", StartTime: regexTestWindow.start, EndTime: regexTestWindow.end, RegexPhrase: "x",
		})
		var rejected *RegexPhraseRejectedError
		require.ErrorAs(t, err, &rejected)
		assert.Equal(t, "the logs backend can't run regexPhrase", rejected.Message)
	})

	t.Run("a 400 without the regexPhrase code stays an adapter failure with its body", func(t *testing.T) {
		for _, body := range []string{`{"title":"badRequest","message":"limit too high"}`, `limit too high`} {
			adapter := newTestLogsAdapter(t, newRegexAdapterServer(t, http.StatusBadRequest, body, false, nil))

			_, err := adapter.GetComponentApplicationLogs(ctx, observability.ComponentApplicationLogsParams{
				Namespace: "acme", StartTime: regexTestWindow.start, EndTime: regexTestWindow.end, RegexPhrase: "x",
			})
			require.ErrorContains(t, err, "limit too high")
			var rejected *RegexPhraseRejectedError
			assert.False(t, errors.As(err, &rejected), body)
		}
	})

	t.Run("a 400 without a pattern stays an adapter failure", func(t *testing.T) {
		adapter := newTestLogsAdapter(t, newRegexAdapterServer(t, http.StatusBadRequest, `{"message":"bad scope"}`, false, nil))

		_, err := adapter.GetComponentApplicationLogs(ctx, observability.ComponentApplicationLogsParams{
			Namespace: "acme", StartTime: regexTestWindow.start, EndTime: regexTestWindow.end,
		})
		require.Error(t, err)
		var rejected *RegexPhraseRejectedError
		assert.False(t, errors.As(err, &rejected))
	})
}

func workflowRegexRequest(pattern string) *types.LogsQueryRequest {
	return &types.LogsQueryRequest{
		SearchScope: &types.SearchScope{Workflow: &types.WorkflowSearchScope{Namespace: "ns", WorkflowRunName: "wf"}},
		StartTime:   "2026-12-07T10:00:00Z",
		EndTime:     "2026-12-07T11:00:00Z",
		RegexPhrase: pattern,
	}
}

func TestLogsService_RegexPhrase(t *testing.T) {
	ctx := context.Background()

	t.Run("an applied pattern returns the logs", func(t *testing.T) {
		adapter := &fakeLogsAdapter{workflowResult: &observability.WorkflowLogsResult{RegexPhraseApplied: true}}

		resp, err := newLogsServiceForTest(t, adapter).QueryLogs(ctx, workflowRegexRequest("exit code [1-9]"))
		require.NoError(t, err)
		assert.Equal(t, "exit code [1-9]", adapter.lastWorkflow.RegexPhrase)
		assert.True(t, resp.RegexPhraseApplied)
	})

	t.Run("an unconfirmed pattern fails the query", func(t *testing.T) {
		adapter := &fakeLogsAdapter{workflowResult: &observability.WorkflowLogsResult{}}

		_, err := newLogsServiceForTest(t, adapter).QueryLogs(ctx, workflowRegexRequest("exit code [1-9]"))
		require.ErrorIs(t, err, ErrRegexPhraseNotSupported)
	})

	t.Run("no pattern needs no confirmation", func(t *testing.T) {
		adapter := &fakeLogsAdapter{workflowResult: &observability.WorkflowLogsResult{}}

		resp, err := newLogsServiceForTest(t, adapter).QueryLogs(ctx, workflowRegexRequest(""))
		require.NoError(t, err)
		assert.False(t, resp.RegexPhraseApplied)
	})

	t.Run("a component query without a pattern reports the adapter's support", func(t *testing.T) {
		adapter := &fakeLogsAdapter{componentResult: &observability.ComponentApplicationLogsResult{RegexPhraseApplied: true}}
		svc, err := NewLogsService(adapter, newReleaseLineResolver(t), &config.Config{}, discardLogger())
		require.NoError(t, err)
		scope := lineScope()
		scope.ReleaseLine = ""

		resp, err := svc.QueryLogs(ctx, &types.LogsQueryRequest{
			SearchScope: &types.SearchScope{Component: &scope},
			StartTime:   "2026-12-07T10:00:00Z",
			EndTime:     "2026-12-07T11:00:00Z",
		})
		require.NoError(t, err)
		assert.True(t, resp.RegexPhraseApplied)
	})

	t.Run("a resource query without a pattern reports the adapter's support", func(t *testing.T) {
		adapter := &fakeResourceLogsAdapter{resourceResult: &observability.ResourceLogsResult{RegexPhraseApplied: true}}

		resp, err := newResourceLogsService(t, adapter).QueryLogs(ctx, resourceLogsRequest())
		require.NoError(t, err)
		assert.True(t, resp.RegexPhraseApplied)
	})

	t.Run("an unconfirmed pattern fails a component query", func(t *testing.T) {
		adapter := &fakeLogsAdapter{componentResult: &observability.ComponentApplicationLogsResult{}}
		svc, err := NewLogsService(adapter, newReleaseLineResolver(t), &config.Config{}, discardLogger())
		require.NoError(t, err)
		scope := lineScope()
		scope.ReleaseLine = ""

		_, err = svc.QueryLogs(ctx, &types.LogsQueryRequest{
			SearchScope: &types.SearchScope{Component: &scope},
			StartTime:   "2026-12-07T10:00:00Z",
			EndTime:     "2026-12-07T11:00:00Z",
			RegexPhrase: "(?i)timeout",
		})
		require.ErrorIs(t, err, ErrRegexPhraseNotSupported)
		assert.Equal(t, "(?i)timeout", adapter.lastComponent.RegexPhrase)
	})

	t.Run("an unconfirmed pattern fails a resource query", func(t *testing.T) {
		adapter := &fakeResourceLogsAdapter{resourceResult: &observability.ResourceLogsResult{}}
		req := resourceLogsRequest()
		req.RegexPhrase = "^FATAL"

		_, err := newResourceLogsService(t, adapter).QueryLogs(ctx, req)
		require.ErrorIs(t, err, ErrRegexPhraseNotSupported)
		assert.Equal(t, "^FATAL", adapter.lastResource.RegexPhrase)
	})

	t.Run("a rejected pattern keeps its rejection", func(t *testing.T) {
		adapter := &fakeLogsAdapter{workflowErr: &RegexPhraseRejectedError{Message: "too complex"}}

		_, err := newLogsServiceForTest(t, adapter).QueryLogs(ctx, workflowRegexRequest("(a|b)*c"))
		var rejected *RegexPhraseRejectedError
		require.ErrorAs(t, err, &rejected)
		assert.ErrorIs(t, err, ErrLogsRetrieval)
	})
}
