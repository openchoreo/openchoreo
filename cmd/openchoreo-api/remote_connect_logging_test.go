// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestWithRequestLogger_LogsRejectedRequests checks the logger sits outside the
// JWT middleware, so a request the JWT middleware rejects with a 401 still gets
// an ACCESS-LOG line.
func TestWithRequestLogger_LogsRejectedRequests(t *testing.T) {
	var buf bytes.Buffer
	l := slog.New(slog.NewJSONHandler(&buf, nil)).With("component", "remote-connect")

	rejectAll := func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		})
	}
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("inner handler must not run when the JWT middleware rejects")
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/remote-connect:resolve", nil)
	withRequestLogger(l, rejectAll, inner).ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	out := buf.String()
	for _, want := range []string{
		`"msg":"ACCESS-LOG"`,
		`"component":"remote-connect"`,
		`"path":"/api/v1/remote-connect:resolve"`,
		`"status":401`,
		`"request_id"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("access log missing %s; got %s", want, out)
		}
	}
}
