// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package authz

import (
	"context"
	"log/slog"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	authzcore "github.com/openchoreo/openchoreo/internal/authz/core"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/config"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services"
	"github.com/openchoreo/openchoreo/internal/server/middleware/auth"
)

const (
	resourceTypeClusterAuthzRole        = "clusterAuthzRole"
	resourceTypeAuthzRole               = "authzRole"
	resourceTypeClusterAuthzRoleBinding = "clusterAuthzRoleBinding"
	resourceTypeAuthzRoleBinding        = "authzRoleBinding"
)

// authzServiceWithAuthz wraps a Service and adds authorization checks.
type authzServiceWithAuthz struct {
	internal             Service
	authz                *services.AuthzChecker
	allowSubjectOverride bool
}

var _ Service = (*authzServiceWithAuthz)(nil)

// NewServiceWithAuthz creates an authz service with authorization checks.
// authzCfg.AllowEvaluateSubjectOverride controls whether Evaluate honors a
// subject supplied in the request; when false, every request is evaluated
// against the caller.
func NewServiceWithAuthz(pap authzcore.PAP, pdp authzcore.PDP, authzCfg config.AuthorizationConfig, logger *slog.Logger) Service {
	return &authzServiceWithAuthz{
		internal:             NewService(pap, pdp, logger),
		authz:                services.NewAuthzChecker(pdp, logger),
		allowSubjectOverride: authzCfg.AllowEvaluateSubjectOverride,
	}
}

// --- Cluster Roles ---

func (s *authzServiceWithAuthz) CreateClusterRole(ctx context.Context, role *openchoreov1alpha1.ClusterAuthzRole) (*openchoreov1alpha1.ClusterAuthzRole, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionCreateClusterAuthzRole,
		ResourceType: resourceTypeClusterAuthzRole,
		ResourceID:   role.Name,
	}); err != nil {
		return nil, err
	}
	return s.internal.CreateClusterRole(ctx, role)
}

func (s *authzServiceWithAuthz) GetClusterRole(ctx context.Context, name string) (*openchoreov1alpha1.ClusterAuthzRole, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionViewClusterAuthzRole,
		ResourceType: resourceTypeClusterAuthzRole,
		ResourceID:   name,
	}); err != nil {
		return nil, err
	}
	return s.internal.GetClusterRole(ctx, name)
}

func (s *authzServiceWithAuthz) ListClusterRoles(ctx context.Context, opts services.ListOptions) (*services.ListResult[openchoreov1alpha1.ClusterAuthzRole], error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionViewClusterAuthzRole,
		ResourceType: resourceTypeClusterAuthzRole,
	}); err != nil {
		return nil, err
	}
	return s.internal.ListClusterRoles(ctx, opts)
}

func (s *authzServiceWithAuthz) UpdateClusterRole(ctx context.Context, role *openchoreov1alpha1.ClusterAuthzRole) (*openchoreov1alpha1.ClusterAuthzRole, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionUpdateClusterAuthzRole,
		ResourceType: resourceTypeClusterAuthzRole,
		ResourceID:   role.Name,
	}); err != nil {
		return nil, err
	}
	return s.internal.UpdateClusterRole(ctx, role)
}

func (s *authzServiceWithAuthz) DeleteClusterRole(ctx context.Context, name string) error {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionDeleteClusterAuthzRole,
		ResourceType: resourceTypeClusterAuthzRole,
		ResourceID:   name,
	}); err != nil {
		return err
	}
	return s.internal.DeleteClusterRole(ctx, name)
}

// --- Namespace Roles ---

func (s *authzServiceWithAuthz) CreateNamespaceRole(ctx context.Context, namespace string, role *openchoreov1alpha1.AuthzRole) (*openchoreov1alpha1.AuthzRole, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionCreateAuthzRole,
		ResourceType: resourceTypeAuthzRole,
		ResourceID:   role.Name,
		Hierarchy:    authzcore.ResourceHierarchy{Namespace: namespace},
	}); err != nil {
		return nil, err
	}
	return s.internal.CreateNamespaceRole(ctx, namespace, role)
}

func (s *authzServiceWithAuthz) GetNamespaceRole(ctx context.Context, namespace, name string) (*openchoreov1alpha1.AuthzRole, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionViewAuthzRole,
		ResourceType: resourceTypeAuthzRole,
		ResourceID:   name,
		Hierarchy:    authzcore.ResourceHierarchy{Namespace: namespace},
	}); err != nil {
		return nil, err
	}
	return s.internal.GetNamespaceRole(ctx, namespace, name)
}

func (s *authzServiceWithAuthz) ListNamespaceRoles(ctx context.Context, namespace string, opts services.ListOptions) (*services.ListResult[openchoreov1alpha1.AuthzRole], error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionViewAuthzRole,
		ResourceType: resourceTypeAuthzRole,
		Hierarchy:    authzcore.ResourceHierarchy{Namespace: namespace},
	}); err != nil {
		return nil, err
	}
	return s.internal.ListNamespaceRoles(ctx, namespace, opts)
}

func (s *authzServiceWithAuthz) UpdateNamespaceRole(ctx context.Context, namespace string, role *openchoreov1alpha1.AuthzRole) (*openchoreov1alpha1.AuthzRole, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionUpdateAuthzRole,
		ResourceType: resourceTypeAuthzRole,
		ResourceID:   role.Name,
		Hierarchy:    authzcore.ResourceHierarchy{Namespace: namespace},
	}); err != nil {
		return nil, err
	}
	return s.internal.UpdateNamespaceRole(ctx, namespace, role)
}

func (s *authzServiceWithAuthz) DeleteNamespaceRole(ctx context.Context, namespace, name string) error {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionDeleteAuthzRole,
		ResourceType: resourceTypeAuthzRole,
		ResourceID:   name,
		Hierarchy:    authzcore.ResourceHierarchy{Namespace: namespace},
	}); err != nil {
		return err
	}
	return s.internal.DeleteNamespaceRole(ctx, namespace, name)
}

// --- Cluster Role Bindings ---

func (s *authzServiceWithAuthz) CreateClusterRoleBinding(ctx context.Context, binding *openchoreov1alpha1.ClusterAuthzRoleBinding) (*openchoreov1alpha1.ClusterAuthzRoleBinding, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionCreateClusterAuthzRoleBinding,
		ResourceType: resourceTypeClusterAuthzRoleBinding,
		ResourceID:   binding.Name,
	}); err != nil {
		return nil, err
	}
	return s.internal.CreateClusterRoleBinding(ctx, binding)
}

func (s *authzServiceWithAuthz) GetClusterRoleBinding(ctx context.Context, name string) (*openchoreov1alpha1.ClusterAuthzRoleBinding, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionViewClusterAuthzRoleBinding,
		ResourceType: resourceTypeClusterAuthzRoleBinding,
		ResourceID:   name,
	}); err != nil {
		return nil, err
	}
	return s.internal.GetClusterRoleBinding(ctx, name)
}

func (s *authzServiceWithAuthz) ListClusterRoleBindings(ctx context.Context, opts services.ListOptions) (*services.ListResult[openchoreov1alpha1.ClusterAuthzRoleBinding], error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionViewClusterAuthzRoleBinding,
		ResourceType: resourceTypeClusterAuthzRoleBinding,
	}); err != nil {
		return nil, err
	}
	return s.internal.ListClusterRoleBindings(ctx, opts)
}

func (s *authzServiceWithAuthz) UpdateClusterRoleBinding(ctx context.Context, binding *openchoreov1alpha1.ClusterAuthzRoleBinding) (*openchoreov1alpha1.ClusterAuthzRoleBinding, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionUpdateClusterAuthzRoleBinding,
		ResourceType: resourceTypeClusterAuthzRoleBinding,
		ResourceID:   binding.Name,
	}); err != nil {
		return nil, err
	}
	return s.internal.UpdateClusterRoleBinding(ctx, binding)
}

func (s *authzServiceWithAuthz) DeleteClusterRoleBinding(ctx context.Context, name string) error {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionDeleteClusterAuthzRoleBinding,
		ResourceType: resourceTypeClusterAuthzRoleBinding,
		ResourceID:   name,
	}); err != nil {
		return err
	}
	return s.internal.DeleteClusterRoleBinding(ctx, name)
}

// --- Namespace Role Bindings ---

func (s *authzServiceWithAuthz) CreateNamespaceRoleBinding(ctx context.Context, namespace string, binding *openchoreov1alpha1.AuthzRoleBinding) (*openchoreov1alpha1.AuthzRoleBinding, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionCreateAuthzRoleBinding,
		ResourceType: resourceTypeAuthzRoleBinding,
		ResourceID:   binding.Name,
		Hierarchy:    authzcore.ResourceHierarchy{Namespace: namespace},
	}); err != nil {
		return nil, err
	}
	return s.internal.CreateNamespaceRoleBinding(ctx, namespace, binding)
}

func (s *authzServiceWithAuthz) GetNamespaceRoleBinding(ctx context.Context, namespace, name string) (*openchoreov1alpha1.AuthzRoleBinding, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionViewAuthzRoleBinding,
		ResourceType: resourceTypeAuthzRoleBinding,
		ResourceID:   name,
		Hierarchy:    authzcore.ResourceHierarchy{Namespace: namespace},
	}); err != nil {
		return nil, err
	}
	return s.internal.GetNamespaceRoleBinding(ctx, namespace, name)
}

func (s *authzServiceWithAuthz) ListNamespaceRoleBindings(ctx context.Context, namespace string, opts services.ListOptions) (*services.ListResult[openchoreov1alpha1.AuthzRoleBinding], error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionViewAuthzRoleBinding,
		ResourceType: resourceTypeAuthzRoleBinding,
		Hierarchy:    authzcore.ResourceHierarchy{Namespace: namespace},
	}); err != nil {
		return nil, err
	}
	return s.internal.ListNamespaceRoleBindings(ctx, namespace, opts)
}

func (s *authzServiceWithAuthz) UpdateNamespaceRoleBinding(ctx context.Context, namespace string, binding *openchoreov1alpha1.AuthzRoleBinding) (*openchoreov1alpha1.AuthzRoleBinding, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionUpdateAuthzRoleBinding,
		ResourceType: resourceTypeAuthzRoleBinding,
		ResourceID:   binding.Name,
		Hierarchy:    authzcore.ResourceHierarchy{Namespace: namespace},
	}); err != nil {
		return nil, err
	}
	return s.internal.UpdateNamespaceRoleBinding(ctx, namespace, binding)
}

func (s *authzServiceWithAuthz) DeleteNamespaceRoleBinding(ctx context.Context, namespace, name string) error {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authzcore.ActionDeleteAuthzRoleBinding,
		ResourceType: resourceTypeAuthzRoleBinding,
		ResourceID:   name,
		Hierarchy:    authzcore.ResourceHierarchy{Namespace: namespace},
	}); err != nil {
		return err
	}
	return s.internal.DeleteNamespaceRoleBinding(ctx, namespace, name)
}

// --- Evaluation & Profile ---

// Evaluate evaluates each request against the authenticated caller's subject.
// A request's own SubjectContext is used only when subject override is allowed;
// otherwise any caller could query the policy for an arbitrary subject.
func (s *authzServiceWithAuthz) Evaluate(ctx context.Context, requests []authzcore.EvaluateRequest) ([]authzcore.Decision, error) {
	var caller *authzcore.SubjectContext
	if subjectCtx, ok := auth.GetSubjectContextFromContext(ctx); ok {
		caller = authzcore.GetAuthzSubjectContext(subjectCtx)
	}
	if caller == nil {
		// An empty subject matches no Casbin policy.
		caller = &authzcore.SubjectContext{}
	}

	resolved := make([]authzcore.EvaluateRequest, len(requests))
	for i, req := range requests {
		resolved[i] = req
		if req.SubjectContext == nil || !s.allowSubjectOverride {
			resolved[i].SubjectContext = caller
		}
	}
	return s.internal.Evaluate(ctx, resolved)
}

// ListActions delegates to the internal service without authz checks (actions are public metadata).
func (s *authzServiceWithAuthz) ListActions(ctx context.Context) ([]authzcore.Action, error) {
	return s.internal.ListActions(ctx)
}

// GetSubjectProfile delegates to the internal service without authz checks (returns profile for the caller).
func (s *authzServiceWithAuthz) GetSubjectProfile(ctx context.Context, request *authzcore.ProfileRequest) (*authzcore.UserCapabilitiesResponse, error) {
	return s.internal.GetSubjectProfile(ctx, request)
}
