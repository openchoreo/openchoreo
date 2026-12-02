// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package mcphandlers

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	authzcore "github.com/openchoreo/openchoreo/internal/authz/core"
	authzcoremocks "github.com/openchoreo/openchoreo/internal/authz/core/mocks"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/api/gen"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/config"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services/handlerservices"
	"github.com/openchoreo/openchoreo/internal/server/middleware/auth"
)

// TestEvaluateAuthz_SubjectFromConfig builds the services the way openchoreo-api
// does at startup, so it covers both the config wiring and the MCP entry point.
func TestEvaluateAuthz_SubjectFromConfig(t *testing.T) {
	callerCtx := auth.SetSubjectContext(context.Background(), &auth.SubjectContext{
		ID: "u-1", Type: "user", EntitlementClaim: "groups", EntitlementValues: []string{"developers"},
	})
	requests := []gen.EvaluateRequest{{
		Action:   "component:view",
		Resource: gen.Resource{Type: "component"},
		SubjectContext: &gen.SubjectContext{
			Type:              gen.SubjectContextType("user"),
			EntitlementClaim:  "groups",
			EntitlementValues: []string{"platform-admins"},
		},
	}}

	tests := []struct {
		name       string
		authzCfg   config.AuthorizationConfig
		wantValues []string
	}{
		{name: "default config evaluates as the caller", authzCfg: config.AuthorizationDefaults(), wantValues: []string{"developers"}},
		{
			name:       "override enabled evaluates the request subject",
			authzCfg:   config.AuthorizationConfig{AllowEvaluateSubjectOverride: true},
			wantValues: []string{"platform-admins"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pdp := authzcoremocks.NewMockPDP(t)
			pdp.EXPECT().BatchEvaluate(mock.Anything, mock.Anything).RunAndReturn(
				func(_ context.Context, req *authzcore.BatchEvaluateRequest) (*authzcore.BatchEvaluateResponse, error) {
					require.Len(t, req.Requests, 1)
					require.NotNil(t, req.Requests[0].SubjectContext)
					assert.Equal(t, tt.wantValues, req.Requests[0].SubjectContext.EntitlementValues)
					return &authzcore.BatchEvaluateResponse{Decisions: []authzcore.Decision{{Decision: false}}}, nil
				})

			svcs := handlerservices.NewServices(
				nil, authzcoremocks.NewMockPAP(t), pdp, nil, config.SecretManagementConfig{},
				slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil,
				config.ResourceTreeConfig{}, config.AuditConfig{}, tt.authzCfg,
			)

			_, err := NewMCPHandler(svcs).EvaluateAuthz(callerCtx, requests)
			require.NoError(t, err)
		})
	}
}
