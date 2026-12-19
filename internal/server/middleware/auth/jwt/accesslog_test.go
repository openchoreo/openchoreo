// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package jwt

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/openriti-platform/openriti/internal/server/middleware/auth/subject"
	apilogger "github.com/openriti-platform/openriti/internal/server/middleware/logger"
)

func accessLogAfter(t *testing.T, mw func(http.Handler) http.Handler, token string) map[string]any {
	t.Helper()
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	handler := apilogger.Middleware(logger)(mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/namespaces", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	handler.ServeHTTP(httptest.NewRecorder(), req)
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err == nil && m["msg"] == "ACCESS-LOG" {
			return m
		}
	}
	t.Fatal("no ACCESS-LOG line")
	return nil
}

func TestAccessLogSubjectFromResolvedToken(t *testing.T) {
	resolver, err := NewResolver([]subject.UserTypeConfig{{
		Type: "user", Priority: 1,
		AuthMechanisms: []subject.AuthMechanismConfig{{Type: "jwt", Entitlement: subject.EntitlementConfig{Claim: "groups"}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	mw := Middleware(Config{SigningKey: []byte(testSecret), ValidateIssuer: "test-issuer", Detector: resolver})
	token := createTestToken(jwt.MapClaims{
		"sub": "user-42", "iss": "test-issuer", "groups": []string{"dev"}, "exp": time.Now().Add(time.Hour).Unix(),
	})

	line := accessLogAfter(t, mw, token)
	if line["actor_subject"] != "user-42" || line["actor_issuer"] != "test-issuer" || line["actor_type"] != "user" {
		t.Fatalf("unexpected actor fields: %v", line)
	}
}

func TestAccessLogSubjectWithoutResolverIsUnknownType(t *testing.T) {
	mw := Middleware(Config{SigningKey: []byte(testSecret), ValidateIssuer: "test-issuer"})
	token := createTestToken(jwt.MapClaims{"sub": "user-42", "iss": "test-issuer", "exp": time.Now().Add(time.Hour).Unix()})

	line := accessLogAfter(t, mw, token)
	if line["actor_subject"] != "user-42" || line["actor_type"] != "unknown" {
		t.Fatalf("unexpected actor fields: %v", line)
	}
}

func TestAccessLogHasNoSubjectForRejectedToken(t *testing.T) {
	mw := Middleware(Config{SigningKey: []byte(testSecret), ValidateIssuer: "test-issuer"})

	line := accessLogAfter(t, mw, "not-a-token")
	if _, present := line["actor_subject"]; present || line["status"] != float64(http.StatusUnauthorized) {
		t.Fatalf("unexpected line: %v", line)
	}
}
