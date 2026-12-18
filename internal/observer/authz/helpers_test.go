// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package authz

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	authzcore "github.com/openriti-platform/openriti/internal/authz/core"
	coremocks "github.com/openriti-platform/openriti/internal/authz/core/mocks"
	"github.com/openriti-platform/openriti/internal/observer/types"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
	"github.com/openriti-platform/openriti/internal/server/middleware/auth"
)

// noopLogger returns a logger that discards all output, suitable for tests.
func noopLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestFormatDualScopedResourceName(t *testing.T) {
	tests := []struct {
		name            string
		namespace       string
		resourceName    string
		isClusterScoped bool
		want            string
	}{
		{
			name:         "namespace-scoped joins namespace and name",
			namespace:    "acme",
			resourceName: "dev",
			want:         "acme/dev",
		},
		{
			name:            "cluster-scoped returns plain name",
			namespace:       "acme",
			resourceName:    "dev",
			isClusterScoped: true,
			want:            "dev",
		},
		{
			name:         "empty name returns empty string",
			namespace:    "acme",
			resourceName: "",
			want:         "",
		},
		{
			name:            "empty name with cluster scope returns empty string",
			resourceName:    "",
			isClusterScoped: true,
			want:            "",
		},
		{
			name:         "empty namespace falls back to plain name",
			namespace:    "",
			resourceName: "dev",
			want:         "dev",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatDualScopedResourceName(tt.namespace, tt.resourceName, tt.isClusterScoped)
			assert.Equal(t, tt.want, got)
		})
	}
}

// ─────────────────────── ComponentScopeAuthz ───────────────────────

func TestComponentScopeAuthz(t *testing.T) {
	tests := []struct {
		name             string
		namespace        string
		project          string
		component        string
		wantResourceType ResourceType
		wantResourceName string
		wantHierarchy    authzcore.ResourceHierarchy
	}{
		{
			name:             "all empty returns unknown",
			wantResourceType: ResourceTypeUnknown,
			wantResourceName: "",
			wantHierarchy:    authzcore.ResourceHierarchy{},
		},
		{
			name:             "namespace only returns namespace type",
			namespace:        "acme",
			wantResourceType: ResourceTypeNamespace,
			wantResourceName: "acme",
			wantHierarchy:    authzcore.ResourceHierarchy{Namespace: "acme"},
		},
		{
			name:             "namespace and project returns project type",
			namespace:        "acme",
			project:          "payments",
			wantResourceType: ResourceTypeProject,
			wantResourceName: "payments",
			wantHierarchy:    authzcore.ResourceHierarchy{Namespace: "acme", Project: "payments"},
		},
		{
			name:             "namespace project and component returns component type",
			namespace:        "acme",
			project:          "payments",
			component:        "api",
			wantResourceType: ResourceTypeComponent,
			wantResourceName: "api",
			wantHierarchy:    authzcore.ResourceHierarchy{Namespace: "acme", Project: "payments", Component: "api"},
		},
		{
			name:             "component without namespace or project returns component type",
			component:        "orphan",
			wantResourceType: ResourceTypeComponent,
			wantResourceName: "orphan",
			wantHierarchy:    authzcore.ResourceHierarchy{Component: "orphan"},
		},
		{
			name:             "component with namespace but no project returns component type",
			namespace:        "acme",
			component:        "api",
			wantResourceType: ResourceTypeComponent,
			wantResourceName: "api",
			wantHierarchy:    authzcore.ResourceHierarchy{Namespace: "acme", Component: "api"},
		},
		{
			name:             "project without namespace returns project type",
			project:          "payments",
			wantResourceType: ResourceTypeProject,
			wantResourceName: "payments",
			wantHierarchy:    authzcore.ResourceHierarchy{Project: "payments"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotType, gotName, gotHierarchy := ComponentScopeAuthz(tt.namespace, tt.project, tt.component)
			assert.Equal(t, tt.wantResourceType, gotType)
			assert.Equal(t, tt.wantResourceName, gotName)
			assert.Equal(t, tt.wantHierarchy, gotHierarchy)
		})
	}
}

// ─────────────────────── LogsScopeAuthz ───────────────────────

func TestLogsScopeAuthz(t *testing.T) {
	tests := []struct {
		name             string
		req              *types.LogsQueryRequest
		wantResourceType ResourceType
		wantResourceName string
		wantHierarchy    authzcore.ResourceHierarchy
		wantErr          bool
		wantErrMsg       string
	}{
		{
			name:       "nil request returns error",
			req:        nil,
			wantErr:    true,
			wantErrMsg: "request is required",
		},
		{
			name:       "nil search scope returns error",
			req:        &types.LogsQueryRequest{SearchScope: nil},
			wantErr:    true,
			wantErrMsg: "search scope is required",
		},
		{
			name: "neither component nor workflow scope set returns error",
			req: &types.LogsQueryRequest{
				SearchScope: &types.SearchScope{},
			},
			wantErr:    true,
			wantErrMsg: "invalid search scope",
		},
		{
			name: "component scope with namespace only returns namespace type",
			req: &types.LogsQueryRequest{
				SearchScope: &types.SearchScope{
					Component: &types.ComponentSearchScope{Namespace: "acme"},
				},
			},
			wantResourceType: ResourceTypeNamespace,
			wantResourceName: "acme",
			wantHierarchy:    authzcore.ResourceHierarchy{Namespace: "acme"},
		},
		{
			name: "component scope with namespace and project returns project type",
			req: &types.LogsQueryRequest{
				SearchScope: &types.SearchScope{
					Component: &types.ComponentSearchScope{Namespace: "acme", Project: "payments"},
				},
			},
			wantResourceType: ResourceTypeProject,
			wantResourceName: "payments",
			wantHierarchy:    authzcore.ResourceHierarchy{Namespace: "acme", Project: "payments"},
		},
		{
			name: "component scope with all fields returns component type",
			req: &types.LogsQueryRequest{
				SearchScope: &types.SearchScope{
					Component: &types.ComponentSearchScope{
						Namespace: "acme", Project: "payments", Component: "api",
					},
				},
			},
			wantResourceType: ResourceTypeComponent,
			wantResourceName: "api",
			wantHierarchy:    authzcore.ResourceHierarchy{Namespace: "acme", Project: "payments", Component: "api"},
		},
		{
			name: "workflow scope with workflowRunName returns workflowRun type",
			req: &types.LogsQueryRequest{
				SearchScope: &types.SearchScope{
					Workflow: &types.WorkflowSearchScope{
						Namespace: "acme", WorkflowRunName: "run-abc",
					},
				},
			},
			wantResourceType: ResourceTypeWorkflowRun,
			wantResourceName: "run-abc",
			wantHierarchy:    authzcore.ResourceHierarchy{Namespace: "acme"},
		},
		{
			name: "workflow scope without workflowRunName returns namespace type",
			req: &types.LogsQueryRequest{
				SearchScope: &types.SearchScope{
					Workflow: &types.WorkflowSearchScope{Namespace: "acme"},
				},
			},
			wantResourceType: ResourceTypeNamespace,
			wantResourceName: "acme",
			wantHierarchy:    authzcore.ResourceHierarchy{Namespace: "acme"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotType, gotName, gotHierarchy, err := LogsScopeAuthz(tt.req)
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErrMsg)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantResourceType, gotType)
			assert.Equal(t, tt.wantResourceName, gotName)
			assert.Equal(t, tt.wantHierarchy, gotHierarchy)
		})
	}
}

// ─────────────────────── EventsScopeAuthz ───────────────────────

func TestEventsScopeAuthz(t *testing.T) {
	tests := []struct {
		name             string
		req              *types.EventsQueryRequest
		wantResourceType ResourceType
		wantResourceName string
		wantHierarchy    authzcore.ResourceHierarchy
		wantErr          bool
		wantErrMsg       string
	}{
		{
			name:       "nil request returns error",
			req:        nil,
			wantErr:    true,
			wantErrMsg: "request is required",
		},
		{
			name:       "nil search scope returns error",
			req:        &types.EventsQueryRequest{SearchScope: nil},
			wantErr:    true,
			wantErrMsg: "search scope is required",
		},
		{
			name: "component scope with all fields returns component type",
			req: &types.EventsQueryRequest{
				SearchScope: &types.SearchScope{
					Component: &types.ComponentSearchScope{
						Namespace: "acme", Project: "payments", Component: "api",
					},
				},
			},
			wantResourceType: ResourceTypeComponent,
			wantResourceName: "api",
			wantHierarchy:    authzcore.ResourceHierarchy{Namespace: "acme", Project: "payments", Component: "api"},
		},
		{
			name: "workflow scope with workflowRunName returns workflowRun type",
			req: &types.EventsQueryRequest{
				SearchScope: &types.SearchScope{
					Workflow: &types.WorkflowSearchScope{Namespace: "acme", WorkflowRunName: "run-7"},
				},
			},
			wantResourceType: ResourceTypeWorkflowRun,
			wantResourceName: "run-7",
			wantHierarchy:    authzcore.ResourceHierarchy{Namespace: "acme"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotType, gotName, gotHierarchy, err := EventsScopeAuthz(tt.req)
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErrMsg)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantResourceType, gotType)
			assert.Equal(t, tt.wantResourceName, gotName)
			assert.Equal(t, tt.wantHierarchy, gotHierarchy)
		})
	}
}

// ─────────────────────── CheckAuthorization ───────────────────────

func newSubjectContext() *auth.SubjectContext {
	return &auth.SubjectContext{
		ID:                "user-123",
		Type:              "user",
		EntitlementClaim:  "groups",
		EntitlementValues: []string{"dev-team"},
	}
}

func ctxWithSubject() context.Context {
	return auth.SetSubjectContext(context.Background(), newSubjectContext())
}

func TestCheckAuthorization_PDPNil(t *testing.T) {
	err := CheckAuthorization(
		context.Background(),
		noopLogger(),
		nil,
		ActionViewLogs,
		ResourceTypeComponent,
		"api",
		authzcore.ResourceHierarchy{Namespace: "acme"},
		authzcore.Context{},
	)
	assert.NoError(t, err, "nil PDP should skip authorization")
}

func TestCheckAuthorization_NoSubjectContext(t *testing.T) {
	mockPDP := coremocks.NewMockPDP(t)

	err := CheckAuthorization(
		context.Background(), // no subject context set
		noopLogger(),
		mockPDP,
		ActionViewLogs,
		ResourceTypeComponent,
		"api",
		authzcore.ResourceHierarchy{},
		authzcore.Context{},
	)
	assert.ErrorIs(t, err, ErrAuthzUnauthorized)
}

func TestCheckAuthorization_PDPEvaluateError(t *testing.T) {
	upstreamErr := fmt.Errorf("upstream failure")
	mockPDP := coremocks.NewMockPDP(t)
	mockPDP.EXPECT().Evaluate(mock.Anything, mock.Anything).Return(nil, upstreamErr)

	err := CheckAuthorization(
		ctxWithSubject(),
		noopLogger(),
		mockPDP,
		ActionViewLogs,
		ResourceTypeComponent,
		"api",
		authzcore.ResourceHierarchy{Namespace: "acme"},
		authzcore.Context{},
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "upstream failure")
}

func TestCheckAuthorization_DecisionAllowed(t *testing.T) {
	mockPDP := coremocks.NewMockPDP(t)
	mockPDP.EXPECT().Evaluate(mock.Anything, mock.Anything).
		Return(&authzcore.Decision{Decision: true}, nil)

	err := CheckAuthorization(
		ctxWithSubject(),
		noopLogger(),
		mockPDP,
		ActionViewLogs,
		ResourceTypeComponent,
		"api",
		authzcore.ResourceHierarchy{Namespace: "acme"},
		authzcore.Context{},
	)
	assert.NoError(t, err)
}

func TestCheckAuthorization_DecisionDenied(t *testing.T) {
	mockPDP := coremocks.NewMockPDP(t)
	mockPDP.EXPECT().Evaluate(mock.Anything, mock.Anything).
		Return(&authzcore.Decision{Decision: false}, nil)

	err := CheckAuthorization(
		ctxWithSubject(),
		noopLogger(),
		mockPDP,
		ActionViewLogs,
		ResourceTypeComponent,
		"api",
		authzcore.ResourceHierarchy{Namespace: "acme"},
		authzcore.Context{},
	)
	assert.ErrorIs(t, err, ErrAuthzForbidden)
}

// TestCheckAuthorization_RecordsEnvironmentRegardlessOfDecision guards that an
// environment-scoped observer operation reaches the audit record with the same
// dual-scoped value the decision used, whatever the decision was. No audited
// observer operation supplies one yet, so this is what keeps the wiring honest
// until one does.
func TestCheckAuthorization_RecordsEnvironmentRegardlessOfDecision(t *testing.T) {
	const env = "acme/production"

	tests := []struct {
		name     string
		decision *authzcore.Decision
		evalErr  error
	}{
		{name: "allow", decision: &authzcore.Decision{Decision: true}},
		{name: "deny", decision: &authzcore.Decision{Decision: false}},
		{name: "pdp error", evalErr: fmt.Errorf("pdp unavailable")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockPDP := coremocks.NewMockPDP(t)
			mockPDP.EXPECT().Evaluate(mock.Anything, mock.Anything).
				Return(tt.decision, tt.evalErr)

			ctx, auditData := audit.NewAuditContext(ctxWithSubject(), &audit.Resource{}, audit.RequestInfo{})
			_ = CheckAuthorization(
				ctx,
				noopLogger(),
				mockPDP,
				ActionViewLogs,
				ResourceTypeComponent,
				"api",
				authzcore.ResourceHierarchy{Namespace: "acme", Component: "api"},
				authzcore.Context{Resource: authzcore.ResourceAttribute{Environment: env}},
			)

			want := audit.Hierarchy{Namespace: "acme", Environment: env, Component: "api"}
			assert.Equal(t, want, auditData.Hierarchy)
		})
	}
}

// TestCheckAuthorization_NoEnvironmentAttributeRecordsNone covers observer's
// current operations, none of which pass an environment.
func TestCheckAuthorization_NoEnvironmentAttributeRecordsNone(t *testing.T) {
	mockPDP := coremocks.NewMockPDP(t)
	mockPDP.EXPECT().Evaluate(mock.Anything, mock.Anything).
		Return(&authzcore.Decision{Decision: true}, nil)

	ctx, auditData := audit.NewAuditContext(ctxWithSubject(), &audit.Resource{}, audit.RequestInfo{})
	err := CheckAuthorization(
		ctx,
		noopLogger(),
		mockPDP,
		ActionViewLogs,
		ResourceTypeComponent,
		"api",
		authzcore.ResourceHierarchy{Namespace: "acme"},
		authzcore.Context{},
	)

	require.NoError(t, err)
	assert.Empty(t, auditData.Hierarchy.Environment)
}

func TestCheckAuthorization_BuildsCorrectRequest(t *testing.T) {
	var capturedReq *authzcore.EvaluateRequest
	mockPDP := coremocks.NewMockPDP(t)
	mockPDP.EXPECT().Evaluate(mock.Anything, mock.Anything).
		Run(func(_ context.Context, req *authzcore.EvaluateRequest) { capturedReq = req }).
		Return(&authzcore.Decision{Decision: true}, nil)

	hierarchy := authzcore.ResourceHierarchy{Namespace: "acme", Project: "payments", Component: "api"}
	err := CheckAuthorization(
		ctxWithSubject(),
		noopLogger(),
		mockPDP,
		ActionViewLogs,
		ResourceTypeComponent,
		"api",
		hierarchy,
		authzcore.Context{},
	)
	require.NoError(t, err)
	require.NotNil(t, capturedReq)
	assert.Equal(t, string(ActionViewLogs), capturedReq.Action)
	assert.Equal(t, string(ResourceTypeComponent), capturedReq.Resource.Type)
	assert.Equal(t, "api", capturedReq.Resource.ID)
	assert.Equal(t, hierarchy, capturedReq.Resource.Hierarchy)
	require.NotNil(t, capturedReq.SubjectContext)
	assert.Equal(t, "user", capturedReq.SubjectContext.Type)
	assert.Equal(t, "groups", capturedReq.SubjectContext.EntitlementClaim)
	assert.Equal(t, []string{"dev-team"}, capturedReq.SubjectContext.EntitlementValues)
}

func TestCheckAuthorization_ContextPropagated(t *testing.T) {
	var capturedReq *authzcore.EvaluateRequest
	mockPDP := coremocks.NewMockPDP(t)
	mockPDP.EXPECT().Evaluate(mock.Anything, mock.Anything).
		Run(func(_ context.Context, req *authzcore.EvaluateRequest) { capturedReq = req }).
		Return(&authzcore.Decision{Decision: true}, nil)

	authzCtx := authzcore.Context{Resource: authzcore.ResourceAttribute{Environment: "acme/dev"}}
	err := CheckAuthorization(
		ctxWithSubject(),
		noopLogger(),
		mockPDP,
		ActionViewLogs,
		ResourceTypeComponent,
		"api",
		authzcore.ResourceHierarchy{Namespace: "acme"},
		authzCtx,
	)
	require.NoError(t, err)
	require.NotNil(t, capturedReq)
	assert.Equal(t, authzCtx, capturedReq.Context)
}

func TestResourceScopeAuthz(t *testing.T) {
	scope := &types.ResourceSearchScope{Namespace: "acme", Project: "orders", Resource: "orders-db", Environment: "development"}

	rt, name, hierarchy := ResourceScopeAuthz(scope)
	assert.Equal(t, ResourceTypeResource, rt)
	assert.Equal(t, "orders-db", name)
	assert.Equal(t, authzcore.ResourceHierarchy{Namespace: "acme", Project: "orders", Resource: "orders-db"}, hierarchy)

	rt, name, hierarchy, err := LogsScopeAuthz(&types.LogsQueryRequest{SearchScope: &types.SearchScope{Resource: scope}})
	require.NoError(t, err)
	assert.Equal(t, ResourceTypeResource, rt)
	assert.Equal(t, "orders-db", name)
	assert.Empty(t, hierarchy.Component)

	rt, _, _, err = EventsScopeAuthz(&types.EventsQueryRequest{SearchScope: &types.SearchScope{Resource: scope}})
	require.NoError(t, err)
	assert.Equal(t, ResourceTypeResource, rt)
}

func TestSearchScopeAuthzContext(t *testing.T) {
	tests := []struct {
		name  string
		scope *types.SearchScope
		want  string
	}{
		{name: "nil scope"},
		{
			name:  "component scope",
			scope: &types.SearchScope{Component: &types.ComponentSearchScope{Namespace: "acme", Environment: "development"}},
			want:  "acme/development",
		},
		{
			name: "resource scope",
			scope: &types.SearchScope{Resource: &types.ResourceSearchScope{
				Namespace: "acme", Project: "orders", Resource: "orders-db", Environment: "production",
			}},
			want: "acme/production",
		},
		{
			name:  "component scope without environment",
			scope: &types.SearchScope{Component: &types.ComponentSearchScope{Namespace: "acme"}},
		},
		{
			name:  "workflow scope",
			scope: &types.SearchScope{Workflow: &types.WorkflowSearchScope{Namespace: "acme", WorkflowRunName: "run-1"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, SearchScopeAuthzContext(tt.scope).Resource.Environment)
		})
	}
}
