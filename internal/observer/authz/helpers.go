// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package authz

import (
	"context"
	"fmt"
	"log/slog"

	authzcore "github.com/openriti-platform/openriti/internal/authz/core"
	"github.com/openriti-platform/openriti/internal/observer/types"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
	"github.com/openriti-platform/openriti/internal/server/middleware/auth"
)

// FormatDualScopedResourceName returns the authz-engine identifier for a dual-scoped resource.
// Namespace-scoped resources use "{namespace}/{name}"; cluster-scoped resources use plain "{name}".
// An empty name returns "" so callers can omit the attribute when the scope is not provided.
func FormatDualScopedResourceName(namespace, name string, isClusterScoped bool) string {
	if name == "" {
		return ""
	}
	if isClusterScoped || namespace == "" {
		return name
	}
	return namespace + "/" + name
}

// ComponentScopeAuthz determines the authorization resource type, name, and hierarchy
// from a component search scope (namespace/project/component). The most specific
// non-empty field determines the resource type.
func ComponentScopeAuthz(namespace, project, component string) (ResourceType, string, authzcore.ResourceHierarchy) {
	if namespace == "" && project == "" && component == "" {
		return ResourceTypeUnknown, "", authzcore.ResourceHierarchy{}
	}
	if component != "" {
		return ResourceTypeComponent, component, authzcore.ResourceHierarchy{
			Namespace: namespace,
			Project:   project,
			Component: component,
		}
	}
	if project != "" {
		return ResourceTypeProject, project, authzcore.ResourceHierarchy{
			Namespace: namespace,
			Project:   project,
		}
	}
	return ResourceTypeNamespace, namespace, authzcore.ResourceHierarchy{
		Namespace: namespace,
	}
}

// ResourceScopeAuthz determines the authorization resource type, name, and hierarchy
// of a resource search scope, which always names one Resource.
func ResourceScopeAuthz(scope *types.ResourceSearchScope) (ResourceType, string, authzcore.ResourceHierarchy) {
	return ResourceTypeResource, scope.Resource, authzcore.ResourceHierarchy{
		Namespace: scope.Namespace,
		Project:   scope.Project,
		Resource:  scope.Resource,
	}
}

// SearchScopeAuthzContext returns the ABAC attributes of a search scope: the environment of a
// component or resource scope. Workflow scopes carry no environment.
// TODO: currently the obs API is not equipped to provide cluster level environments,
// once that is done update false to proper isClusterScoped value.
func SearchScopeAuthzContext(scope *types.SearchScope) authzcore.Context {
	var namespace, environment string
	switch {
	case scope == nil:
		return authzcore.Context{}
	case scope.Component != nil:
		namespace, environment = scope.Component.Namespace, scope.Component.Environment
	case scope.Resource != nil:
		namespace, environment = scope.Resource.Namespace, scope.Resource.Environment
	default:
		return authzcore.Context{}
	}
	return authzcore.Context{Resource: authzcore.ResourceAttribute{
		Environment: FormatDualScopedResourceName(namespace, environment, false),
	}}
}

// searchScopeAuthz determines the authorization resource type, name, and hierarchy
// from a component/resource/workflow search scope union, shared by logs and events queries.
func searchScopeAuthz(scope *types.SearchScope) (ResourceType, string, authzcore.ResourceHierarchy, error) {
	if scope == nil {
		return "", "", authzcore.ResourceHierarchy{}, fmt.Errorf("search scope is required")
	}
	if scope.Component != nil {
		c := scope.Component
		rt, rn, h := ComponentScopeAuthz(c.Namespace, c.Project, c.Component)
		return rt, rn, h, nil
	}
	if scope.Resource != nil {
		rt, rn, h := ResourceScopeAuthz(scope.Resource)
		return rt, rn, h, nil
	}
	if scope.Workflow != nil {
		w := scope.Workflow
		if w.WorkflowRunName != "" {
			return ResourceTypeWorkflowRun, w.WorkflowRunName,
				authzcore.ResourceHierarchy{Namespace: w.Namespace}, nil
		}
		return ResourceTypeNamespace, w.Namespace,
			authzcore.ResourceHierarchy{Namespace: w.Namespace}, nil
	}
	return "", "", authzcore.ResourceHierarchy{}, fmt.Errorf("invalid search scope")
}

// LogsScopeAuthz determines the authorization resource type, name, and hierarchy
// from a logs query request's search scope.
func LogsScopeAuthz(req *types.LogsQueryRequest) (ResourceType, string, authzcore.ResourceHierarchy, error) {
	if req == nil {
		return "", "", authzcore.ResourceHierarchy{}, fmt.Errorf("request is required")
	}
	return searchScopeAuthz(req.SearchScope)
}

// EventsScopeAuthz determines the authorization resource type, name, and hierarchy
// from an events query request's search scope.
func EventsScopeAuthz(req *types.EventsQueryRequest) (ResourceType, string, authzcore.ResourceHierarchy, error) {
	if req == nil {
		return "", "", authzcore.ResourceHierarchy{}, fmt.Errorf("request is required")
	}
	return searchScopeAuthz(req.SearchScope)
}

// CheckAuthorization performs a complete authorization check for observer operations.
func CheckAuthorization(
	ctx context.Context,
	logger *slog.Logger,
	pdp authzcore.PDP,
	action Action,
	resourceType ResourceType,
	resourceID string,
	hierarchy authzcore.ResourceHierarchy,
	authzCtx authzcore.Context,
) error {
	// Recorded before the pdp == nil check below, so a denial, a PDP error,
	// and an authz-disabled deployment all produce an audit event carrying
	// the hierarchy the decision was made on. Mirrors openriti-api's
	// AuthzChecker.Check; a no-op when the request has no audit context.
	//
	// Environment is read from the ABAC attributes for the same reason as
	// there: the component-scoped log and span reads authorize against it.
	audit.SetHierarchy(ctx, audit.Hierarchy{
		Namespace:   hierarchy.Namespace,
		Environment: authzCtx.Resource.Environment,
		Project:     hierarchy.Project,
		Component:   hierarchy.Component,
		Resource:    hierarchy.Resource,
	})

	if pdp == nil {
		logger.Debug("Authorization disabled, skipping check")
		return nil
	}

	// Extract SubjectContext from context (set by JWT middleware)
	authSubjectCtx, ok := auth.GetSubjectContextFromContext(ctx)
	if !ok || authSubjectCtx == nil {
		logger.Warn("No subject context found in request - authentication required",
			"action", action,
			"resource_type", resourceType,
			"resource_id", resourceID)
		return ErrAuthzUnauthorized
	}

	// Convert auth.SubjectContext to authz.SubjectContext
	authzSubjectCtx := authzcore.GetAuthzSubjectContext(authSubjectCtx)

	authzReq := &authzcore.EvaluateRequest{
		SubjectContext: authzSubjectCtx,
		Action:         string(action),
		Resource: authzcore.Resource{
			Type:      string(resourceType),
			ID:        resourceID,
			Hierarchy: hierarchy,
		},
		Context: authzCtx,
	}

	decision, err := pdp.Evaluate(ctx, authzReq)
	if err != nil {
		logger.Error("Failed to evaluate authorization",
			"error", err,
			"action", action,
			"resource_type", resourceType,
			"resource_id", resourceID)
		return fmt.Errorf("authorization evaluation failed: %w", err)
	}

	logger.Debug("Authorization decision received",
		"decision", decision.Decision,
		"action", action,
		"resource_type", resourceType,
		"resource_id", resourceID)

	if !decision.Decision {
		return ErrAuthzForbidden
	}

	return nil
}
