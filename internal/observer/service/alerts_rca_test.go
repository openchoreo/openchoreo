// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	legacytypes "github.com/openriti-platform/openriti/internal/observer/types"
	"github.com/openriti-platform/openriti/internal/releaseline"
)

func TestTriggerRCAAnalysis_ReleaseLine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		releaseLine string
		wantLine    any
	}{
		{name: "line alert carries the line", releaseLine: "canary", wantLine: "canary"},
		{name: "main line alert names main", releaseLine: "", wantLine: "main"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var body map[string]any
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/api/v1alpha1/rca-agent/analyze", r.URL.Path)
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				w.WriteHeader(http.StatusAccepted)
			}))
			defer ts.Close()

			svc := newTestAlertService()
			svc.rcaServiceURL = ts.URL
			svc.triggerRCAAnalysis("alert-1", &legacytypes.AlertDetails{
				AlertName:   "high-errors",
				Namespace:   "default",
				Project:     "shop",
				Component:   "greeter",
				Environment: "development",
				ReleaseLine: tt.releaseLine,
			}, nil)

			require.NotNil(t, body)
			assert.Equal(t, "greeter", body["component"])
			assert.Equal(t, tt.wantLine, body["release_line"])
		})
	}
}

func TestTriggerFinOpsAnalysis_ReleaseLine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		releaseLine string
		wantLine    any
		wantBinding any
	}{
		{name: "line alert carries the line", releaseLine: "canary", wantLine: "canary",
			wantBinding: releaseline.ScopedName("greeter", "canary", "development")},
		{name: "main line alert names main", releaseLine: "", wantLine: "main", wantBinding: "greeter-development"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var body map[string]any
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/api/v1alpha1/analyses", r.URL.Path)
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				w.WriteHeader(http.StatusAccepted)
			}))
			defer ts.Close()

			rule := &openritiv1alpha1.ObservabilityAlertRule{}
			rule.Spec.Condition.Window = metav1.Duration{Duration: 24 * time.Hour}
			rule.Spec.Condition.Threshold = 10

			svc := newTestAlertService()
			svc.finOpsAgentURL = ts.URL
			svc.triggerFinOpsAnalysis("alert-1", &legacytypes.AlertDetails{
				Namespace:   "default",
				Project:     "shop",
				Component:   "greeter",
				Environment: "development",
				AlertValue:  "12.5",
				ReleaseLine: tt.releaseLine,
			}, rule)

			require.NotNil(t, body)
			scope, ok := body["searchScope"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, "greeter", scope["component"])
			assert.Equal(t, tt.wantLine, scope["releaseLine"])
			assert.Equal(t, tt.wantBinding, scope["releaseBinding"])
		})
	}
}
