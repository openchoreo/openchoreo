// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/openchoreo/openchoreo/internal/observer/service"
	servicemocks "github.com/openchoreo/openchoreo/internal/observer/service/mocks"
	"github.com/openchoreo/openchoreo/internal/observer/types"
	"github.com/openchoreo/openchoreo/pkg/observability"
)

func TestValidateRegexPhrase(t *testing.T) {
	t.Parallel()

	for _, pattern := range []string{
		"connection refused",
		".*timeout.*",
		"(?i)error|warn",
		"^ERROR .*$",
		"^$",
		`\Atrace\z`,
		`\d{3}-\d{4}`,
		"[^a-z]+",
		"(?:GET|POST) /api",
		`\pL+`,
		"a*?b",
		"[(?i)]x",
		"[]a]+",
		"[^]a]",
		"[[:alpha:]]+",
		`\(?\d+\)?`,
		`price: \$`,
		`C:\\$`,
		strings.Repeat("(a)", maxRegexPhraseCaptures),
		strings.Repeat("x", maxRegexPhraseLength),
	} {
		t.Run("accepts "+pattern, func(t *testing.T) {
			t.Parallel()
			assert.NoError(t, validateRegexPhrase(pattern))
		})
	}

	for name, tc := range map[string]struct {
		pattern string
		wantErr string
	}{
		"too long":                 {strings.Repeat("x", maxRegexPhraseLength+1), "cannot exceed 256 characters"},
		"invalid syntax":           {"(", "not a valid regular expression"},
		"control character":        {"a\nb", "control characters"},
		"quoted literal":           {`\Qa.b\E`, `\Q...\E`},
		"flag group mid-pattern":   {"a(?i)b", "flag groups"},
		"scoped flag group":        {"(?i:a)b", "flag groups"},
		"repeated leading flag":    {"(?i)(?i)a", "flag groups"},
		"dot-all flag":             {"(?s)a.b", "flag groups"},
		"multi-line flag":          {"(?m)^a", "flag groups"},
		"anchor mid-pattern":       {"a^b", "only at the start and end"},
		"anchor in an alternation": {"^a|b", "only at the start and end"},
		"word boundary":            {`\bword\b`, `\b or \B`},
		"named group":              {"(?P<level>ERROR)", "named groups"},
		"too many groups":          {strings.Repeat("(a)", maxRegexPhraseCaptures+1), "more than 16 capture groups"},
		"never matches":            {`[^\x00-\x{10FFFF}]`, "never match"},
	} {
		t.Run("rejects "+name, func(t *testing.T) {
			t.Parallel()
			err := validateRegexPhrase(tc.pattern)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestValidateLogsQueryRequest_RegexPhrase(t *testing.T) {
	t.Parallel()

	var invalid *invalidRegexPhraseError

	req := validLogsQueryRequest()
	req.RegexPhrase = "("
	err := ValidateLogsQueryRequest(req)
	require.ErrorContains(t, err, "regexPhrase is not a valid regular expression")
	assert.ErrorAs(t, err, &invalid, "a regexPhrase error is marked as one")

	req = validLogsQueryRequest()
	req.RegexPhrase = ".*(ERROR|WARN).*"
	require.NoError(t, ValidateLogsQueryRequest(req))

	req = validLogsQueryRequest()
	req.RegexPhrase = ".*(ERROR|WARN).*"
	req.SortOrder = "sideways"
	err = ValidateLogsQueryRequest(req)
	require.Error(t, err)
	assert.False(t, errors.As(err, &invalid), "other errors aren't marked as regexPhrase errors")
}

func validLogsQueryRequest() *types.LogsQueryRequest {
	now := time.Now().UTC()
	return &types.LogsQueryRequest{
		SearchScope: &types.SearchScope{Component: &types.ComponentSearchScope{Namespace: "test-ns"}},
		StartTime:   now.Add(-time.Hour).Format(time.RFC3339),
		EndTime:     now.Format(time.RFC3339),
	}
}

// logsRequestBodyWithRegex returns a valid logs query request JSON with a regexPhrase.
func logsRequestBodyWithRegex(t *testing.T, pattern string) io.Reader {
	t.Helper()
	now := time.Now().UTC()
	b, err := json.Marshal(map[string]any{
		"startTime":   now.Add(-time.Hour).Format(time.RFC3339),
		"endTime":     now.Format(time.RFC3339),
		"searchScope": map[string]any{"namespace": "test-ns", "project": "test-project", "component": "test-component"},
		"regexPhrase": pattern,
	})
	require.NoError(t, err)
	return bytes.NewReader(b)
}

func TestQueryLogs_RegexPhrase(t *testing.T) {
	t.Parallel()

	t.Run("passes the pattern to the service", func(t *testing.T) {
		t.Parallel()
		svc := servicemocks.NewMockLogsQuerier(t)
		svc.On("QueryLogs", mock.Anything, mock.MatchedBy(func(req *types.LogsQueryRequest) bool {
			return req.RegexPhrase == "(?i)timeout"
		})).Return(&types.LogsQueryResponse{RegexPhraseApplied: true}, nil)
		h := &Handler{baseHandler: baseHandler{logger: noopLogger()}, logsService: svc}

		rr := serve(t, h, httptest.NewRequest(http.MethodPost, "/api/v1/logs/query", logsRequestBodyWithRegex(t, "(?i)timeout")))

		assert.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, "true", rr.Header().Get(observability.RegexPhraseAppliedHeader))
		assert.NotContains(t, rr.Body.String(), "regexPhraseApplied")
	})

	t.Run("confirms regexPhrase support on a query without a pattern", func(t *testing.T) {
		t.Parallel()
		svc := servicemocks.NewMockLogsQuerier(t)
		svc.On("QueryLogs", mock.Anything, mock.Anything).Return(&types.LogsQueryResponse{RegexPhraseApplied: true}, nil)
		h := &Handler{baseHandler: baseHandler{logger: noopLogger()}, logsService: svc}

		rr := serve(t, h, httptest.NewRequest(http.MethodPost, "/api/v1/logs/query", logsRequestBodyWithRegex(t, "")))

		assert.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, "true", rr.Header().Get(observability.RegexPhraseAppliedHeader))
	})

	t.Run("omits the header when the logs module doesn't support regexPhrase", func(t *testing.T) {
		t.Parallel()
		svc := servicemocks.NewMockLogsQuerier(t)
		svc.On("QueryLogs", mock.Anything, mock.Anything).Return(&types.LogsQueryResponse{}, nil)
		h := &Handler{baseHandler: baseHandler{logger: noopLogger()}, logsService: svc}

		rr := serve(t, h, httptest.NewRequest(http.MethodPost, "/api/v1/logs/query", logsRequestBodyWithRegex(t, "")))

		assert.Equal(t, http.StatusOK, rr.Code)
		assert.Empty(t, rr.Header().Get(observability.RegexPhraseAppliedHeader))
	})

	t.Run("rejects an unportable pattern without querying", func(t *testing.T) {
		t.Parallel()
		h := &Handler{baseHandler: baseHandler{logger: noopLogger()}, logsService: servicemocks.NewMockLogsQuerier(t)}

		rr := serve(t, h, httptest.NewRequest(http.MethodPost, "/api/v1/logs/query", logsRequestBodyWithRegex(t, `\berror\b`)))

		assert.Equal(t, http.StatusBadRequest, rr.Code)
		assert.Contains(t, rr.Body.String(), `regexPhrase cannot use \\b or \\B`)
		assert.Contains(t, rr.Body.String(), `"errorCode":"`+types.ErrorCodeV1LogsInvalidRegexPhrase+`"`)
		assert.Empty(t, rr.Header().Get(observability.RegexPhraseAppliedHeader))
	})

	t.Run("an adapter without support fails with 501", func(t *testing.T) {
		t.Parallel()
		svc := servicemocks.NewMockLogsQuerier(t)
		svc.On("QueryLogs", mock.Anything, mock.Anything).
			Return(nil, fmt.Errorf("%w: logs adapter", service.ErrRegexPhraseNotSupported))
		h := &Handler{baseHandler: baseHandler{logger: noopLogger()}, logsService: svc}

		rr := serve(t, h, httptest.NewRequest(http.MethodPost, "/api/v1/logs/query", logsRequestBodyWithRegex(t, "timeout")))

		assert.Equal(t, http.StatusNotImplemented, rr.Code)
		assert.Contains(t, rr.Body.String(), types.ErrorCodeV1LogsRegexPhraseNotSupported)
	})

	t.Run("a pattern the backend rejects fails with 400", func(t *testing.T) {
		t.Parallel()
		svc := servicemocks.NewMockLogsQuerier(t)
		svc.On("QueryLogs", mock.Anything, mock.Anything).Return(nil, fmt.Errorf("%w: %w", service.ErrLogsRetrieval,
			&service.RegexPhraseRejectedError{Message: "OpenSearch can't run regexPhrase: too complex"}))
		h := &Handler{baseHandler: baseHandler{logger: noopLogger()}, logsService: svc}

		rr := serve(t, h, httptest.NewRequest(http.MethodPost, "/api/v1/logs/query", logsRequestBodyWithRegex(t, "(a|b)*c")))

		assert.Equal(t, http.StatusBadRequest, rr.Code)
		assert.Contains(t, rr.Body.String(), `"message":"OpenSearch can't run regexPhrase: too complex"`)
		assert.Contains(t, rr.Body.String(), `"errorCode":"`+types.ErrorCodeV1LogsInvalidRegexPhrase+`"`)
	})
}
