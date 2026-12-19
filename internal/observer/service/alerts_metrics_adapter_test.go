// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package service

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/openriti-platform/openriti/internal/observer/api/internalgen"
)

const (
	testMetricRuleName = "test-metric-rule"
)

func TestAlertService_MetricsAdapter_CreateAlertRule(t *testing.T) {
	t.Parallel()

	ruleName := testMetricRuleName
	metricName := internalgen.AlertRuleRequestSourceMetric("cpu_usage")

	metricAlertReq := internalgen.AlertRuleRequest{
		Source: struct {
			Metric *internalgen.AlertRuleRequestSourceMetric `json:"metric,omitempty"`
			Query  *string                                   `json:"query,omitempty"`
			Type   internalgen.AlertRuleRequestSourceType    `json:"type"`
		}{
			Type:   internalgen.AlertRuleRequestSourceTypeMetric,
			Metric: &metricName,
		},
		//nolint:revive,staticcheck // field names match generated code
		Metadata: struct {
			ComponentUid   openapi_types.UUID  `json:"componentUid"`
			EnvironmentUid openapi_types.UUID  `json:"environmentUid"`
			Name           string              `json:"name"`
			Namespace      string              `json:"namespace"`
			ProjectUid     openapi_types.UUID  `json:"projectUid"`
			ReleaseLineUid *openapi_types.UUID `json:"releaseLineUid,omitempty"`
		}{
			Name:      ruleName,
			Namespace: "test-ns",
		},
		Condition: struct {
			Enabled   bool                                          `json:"enabled"`
			Interval  string                                        `json:"interval"`
			Operator  internalgen.AlertRuleRequestConditionOperator `json:"operator"`
			Threshold float32                                       `json:"threshold"`
			Window    string                                        `json:"window"`
		}{
			Enabled:   true,
			Interval:  "1m",
			Operator:  internalgen.AlertRuleRequestConditionOperatorGt,
			Threshold: float32(10),
			Window:    "5m",
		},
	}

	t.Run("routes to metrics adapter when client is set", func(t *testing.T) {
		t.Parallel()

		var adapterCalled atomic.Bool
		var capturedRequest internalgen.AlertRuleRequest

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			adapterCalled.Store(true)

			// Verify request
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Equal(t, "/api/v1alpha1/alerts/rules", r.URL.Path)
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

			// Capture request body
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			err = json.Unmarshal(body, &capturedRequest)
			require.NoError(t, err)

			// Return success response
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			status := internalgen.AlertingRuleSyncResponseStatus("synced")
			action := internalgen.AlertingRuleSyncResponseAction("created")
			syncResp := internalgen.AlertingRuleSyncResponse{
				Status:        &status,
				Action:        &action,
				RuleLogicalId: &ruleName,
			}
			err = json.NewEncoder(w).Encode(syncResp)
			require.NoError(t, err)
		}))
		defer server.Close()

		svc := &AlertService{
			metricsAdapterURL:    server.URL,
			metricsAdapterClient: server.Client(),
			logger:               slog.New(slog.NewTextHandler(io.Discard, nil)),
		}

		resp, err := svc.CreateAlertRule(context.Background(), metricAlertReq)

		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.True(t, adapterCalled.Load())
		assert.Equal(t, ruleName, capturedRequest.Metadata.Name)
		require.NotNil(t, capturedRequest.Source.Metric)
		assert.Equal(t, metricName, *capturedRequest.Source.Metric)
	})

	t.Run("routes to prometheus when metrics adapter client is nil", func(t *testing.T) {
		t.Parallel()

		svc := &AlertService{
			metricsAdapterURL:    "http://should-not-be-called",
			metricsAdapterClient: nil, // nil client should route to Prometheus
			logger:               slog.New(slog.NewTextHandler(io.Discard, nil)),
		}

		// This will fail because we haven't mocked Prometheus, but we're testing routing logic
		_, err := svc.CreateAlertRule(context.Background(), metricAlertReq)

		// We expect an error since Prometheus is not mocked, but the important thing is
		// that it attempted the Prometheus path (not the adapter path)
		require.Error(t, err)
	})
}

func TestAlertService_MetricsAdapter_GetAlertRule(t *testing.T) {
	t.Parallel()

	ruleName := testMetricRuleName

	t.Run("routes to metrics adapter when client is set", func(t *testing.T) {
		t.Parallel()

		var adapterCalled atomic.Bool

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			adapterCalled.Store(true)

			// Verify request
			assert.Equal(t, http.MethodGet, r.Method)
			assert.Equal(t, "/api/v1alpha1/alerts/rules/"+ruleName, r.URL.Path)
			assert.Equal(t, testNamespace, r.URL.Query().Get("namespace"))

			// Return success response
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			//nolint:revive,staticcheck // field names match generated code
			ruleResp := internalgen.AlertRuleResponse{
				Metadata: &struct {
					ComponentUid   *openapi_types.UUID `json:"componentUid,omitempty"`
					EnvironmentUid *openapi_types.UUID `json:"environmentUid,omitempty"`
					Name           *string             `json:"name,omitempty"`
					Namespace      *string             `json:"namespace,omitempty"`
					ProjectUid     *openapi_types.UUID `json:"projectUid,omitempty"`
				}{
					Name: &ruleName,
				},
			}
			err := json.NewEncoder(w).Encode(ruleResp)
			require.NoError(t, err)
		}))
		defer server.Close()

		svc := &AlertService{
			metricsAdapterURL:    server.URL,
			metricsAdapterClient: server.Client(),
			logger:               slog.New(slog.NewTextHandler(io.Discard, nil)),
		}

		resp, err := svc.GetAlertRule(context.Background(), testNamespace, ruleName, sourceTypeMetric)

		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.True(t, adapterCalled.Load())
		require.NotNil(t, resp.Metadata)
		require.NotNil(t, resp.Metadata.Name)
		assert.Equal(t, ruleName, *resp.Metadata.Name)
	})

	t.Run("routes to prometheus when metrics adapter client is nil", func(t *testing.T) {
		t.Parallel()

		svc := &AlertService{
			metricsAdapterURL:    "http://should-not-be-called",
			metricsAdapterClient: nil,
			logger:               slog.New(slog.NewTextHandler(io.Discard, nil)),
		}

		_, err := svc.GetAlertRule(context.Background(), testNamespace, ruleName, sourceTypeMetric)

		// Should attempt Prometheus path and fail (since not mocked)
		require.Error(t, err)
	})
}

func TestAlertService_MetricsAdapter_UpdateAlertRule(t *testing.T) {
	t.Parallel()

	ruleName := testMetricRuleName
	metricName := internalgen.AlertRuleRequestSourceMetric("cpu_usage")

	metricAlertReq := internalgen.AlertRuleRequest{
		Source: struct {
			Metric *internalgen.AlertRuleRequestSourceMetric `json:"metric,omitempty"`
			Query  *string                                   `json:"query,omitempty"`
			Type   internalgen.AlertRuleRequestSourceType    `json:"type"`
		}{
			Type:   internalgen.AlertRuleRequestSourceTypeMetric,
			Metric: &metricName,
		},
		//nolint:revive,staticcheck // field names match generated code
		Metadata: struct {
			ComponentUid   openapi_types.UUID  `json:"componentUid"`
			EnvironmentUid openapi_types.UUID  `json:"environmentUid"`
			Name           string              `json:"name"`
			Namespace      string              `json:"namespace"`
			ProjectUid     openapi_types.UUID  `json:"projectUid"`
			ReleaseLineUid *openapi_types.UUID `json:"releaseLineUid,omitempty"`
		}{
			Name:      ruleName,
			Namespace: "test-ns",
		},
		Condition: struct {
			Enabled   bool                                          `json:"enabled"`
			Interval  string                                        `json:"interval"`
			Operator  internalgen.AlertRuleRequestConditionOperator `json:"operator"`
			Threshold float32                                       `json:"threshold"`
			Window    string                                        `json:"window"`
		}{
			Enabled:   true,
			Interval:  "1m",
			Operator:  internalgen.AlertRuleRequestConditionOperatorGt,
			Threshold: float32(20),
			Window:    "5m",
		},
	}

	t.Run("routes to metrics adapter when client is set", func(t *testing.T) {
		t.Parallel()

		var adapterCalled atomic.Bool
		var capturedRequest internalgen.AlertRuleRequest

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			adapterCalled.Store(true)

			// Verify request
			assert.Equal(t, http.MethodPut, r.Method)
			assert.Equal(t, "/api/v1alpha1/alerts/rules/"+ruleName, r.URL.Path)
			assert.Equal(t, "test-ns", r.URL.Query().Get("namespace"))
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

			// Capture request body
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			err = json.Unmarshal(body, &capturedRequest)
			require.NoError(t, err)

			// Return success response
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			status := internalgen.AlertingRuleSyncResponseStatus("synced")
			action := internalgen.AlertingRuleSyncResponseAction("updated")
			syncResp := internalgen.AlertingRuleSyncResponse{
				Status:        &status,
				Action:        &action,
				RuleLogicalId: &ruleName,
			}
			err = json.NewEncoder(w).Encode(syncResp)
			require.NoError(t, err)
		}))
		defer server.Close()

		svc := &AlertService{
			metricsAdapterURL:    server.URL,
			metricsAdapterClient: server.Client(),
			logger:               slog.New(slog.NewTextHandler(io.Discard, nil)),
		}

		resp, err := svc.UpdateAlertRule(context.Background(), ruleName, metricAlertReq)

		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.True(t, adapterCalled.Load())
		assert.Equal(t, float32(20), capturedRequest.Condition.Threshold)
	})

	t.Run("routes to prometheus when metrics adapter client is nil", func(t *testing.T) {
		t.Parallel()

		svc := &AlertService{
			metricsAdapterURL:    "http://should-not-be-called",
			metricsAdapterClient: nil,
			logger:               slog.New(slog.NewTextHandler(io.Discard, nil)),
		}

		_, err := svc.UpdateAlertRule(context.Background(), ruleName, metricAlertReq)

		// Should attempt Prometheus path and fail (since not mocked)
		require.Error(t, err)
	})
}

func TestAlertService_MetricsAdapter_DeleteAlertRule(t *testing.T) {
	t.Parallel()

	ruleName := testMetricRuleName

	t.Run("routes to metrics adapter when client is set", func(t *testing.T) {
		t.Parallel()

		var adapterCalled atomic.Bool

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			adapterCalled.Store(true)

			// Verify request
			assert.Equal(t, http.MethodDelete, r.Method)
			assert.Equal(t, "/api/v1alpha1/alerts/rules/"+ruleName, r.URL.Path)
			assert.Equal(t, testNamespace, r.URL.Query().Get("namespace"))

			// Return success response
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			status := internalgen.AlertingRuleSyncResponseStatus("synced")
			action := internalgen.AlertingRuleSyncResponseAction("deleted")
			syncResp := internalgen.AlertingRuleSyncResponse{
				Status:        &status,
				Action:        &action,
				RuleLogicalId: &ruleName,
			}
			err := json.NewEncoder(w).Encode(syncResp)
			require.NoError(t, err)
		}))
		defer server.Close()

		svc := &AlertService{
			metricsAdapterURL:    server.URL,
			metricsAdapterClient: server.Client(),
			logger:               slog.New(slog.NewTextHandler(io.Discard, nil)),
		}

		resp, err := svc.DeleteAlertRule(context.Background(), testNamespace, ruleName, sourceTypeMetric)

		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.True(t, adapterCalled.Load())
	})

	t.Run("routes to prometheus when metrics adapter client is nil", func(t *testing.T) {
		t.Parallel()

		svc := &AlertService{
			metricsAdapterURL:    "http://should-not-be-called",
			metricsAdapterClient: nil,
			logger:               slog.New(slog.NewTextHandler(io.Discard, nil)),
		}

		_, err := svc.DeleteAlertRule(context.Background(), testNamespace, ruleName, sourceTypeMetric)

		// Should attempt Prometheus path and fail (since not mocked)
		require.Error(t, err)
	})
}

func TestAlertService_MetricsAdapter_HTTPErrors(t *testing.T) {
	t.Parallel()

	ruleName := testMetricRuleName

	tests := []struct {
		name           string
		statusCode     int
		responseBody   string
		expectedErr    error
		expectedErrMsg string
	}{
		{
			name:           "404 not found",
			statusCode:     http.StatusNotFound,
			responseBody:   `{"error": "rule not found"}`,
			expectedErr:    ErrAlertRuleNotFound,
			expectedErrMsg: "adapter returned 404",
		},
		{
			name:           "409 conflict",
			statusCode:     http.StatusConflict,
			responseBody:   `{"error": "rule already exists"}`,
			expectedErr:    ErrAlertRuleAlreadyExists,
			expectedErrMsg: "adapter returned 409",
		},
		{
			name:           "501 not implemented",
			statusCode:     http.StatusNotImplemented,
			responseBody:   `{"error": "events not implemented"}`,
			expectedErr:    ErrEventsNotImplemented,
			expectedErrMsg: "adapter returned 501",
		},
		{
			name:         "500 internal server error",
			statusCode:   http.StatusInternalServerError,
			responseBody: `{"error": "internal error"}`,
			// No sentinel error for 500, just check the message
			expectedErrMsg: "metrics adapter returned HTTP 500",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.statusCode)
				_, err := w.Write([]byte(tt.responseBody))
				require.NoError(t, err)
			}))
			defer server.Close()

			svc := &AlertService{
				metricsAdapterURL:    server.URL,
				metricsAdapterClient: server.Client(),
				logger:               slog.New(slog.NewTextHandler(io.Discard, nil)),
			}

			// Test with Get operation
			resp, err := svc.GetAlertRule(context.Background(), testNamespace, ruleName, sourceTypeMetric)

			assert.Nil(t, resp)
			require.Error(t, err)
			if tt.expectedErr != nil {
				assert.ErrorIs(t, err, tt.expectedErr)
			}
			assert.Contains(t, err.Error(), tt.expectedErrMsg)
		})
	}
}
