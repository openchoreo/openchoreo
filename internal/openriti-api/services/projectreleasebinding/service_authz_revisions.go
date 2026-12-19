// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package projectreleasebinding

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	authz "github.com/openriti-platform/openriti/internal/authz/core"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/bindingrevision"
)

// Revisions are a binding's history, so reading them takes
// projectreleasebinding:view on the binding they record; rolling back takes
// projectreleasebinding:rollback, and deleting a revision takes
// projectreleasebinding:delete-revision.

// revisionCheckRequest builds a check of action on a revision, scoped like a
// check on the binding it records.
func revisionCheckRequest(action, namespaceName string, rev *openritiv1alpha1.ProjectReleaseBindingRevision) services.CheckRequest {
	spec := rev.Spec.BindingSpec
	return services.CheckRequest{
		Action:       action,
		ResourceType: resourceTypeProjectReleaseBinding,
		ResourceID:   rev.Name,
		Hierarchy: authz.ResourceHierarchy{
			Namespace: namespaceName,
			Project:   spec.Owner.ProjectName,
		},
		Context: authz.Context{
			Resource: authz.ResourceAttribute{
				Environment: services.FormatDualScopedResourceName(namespaceName, spec.Environment, false)},
		},
	}
}

func (s *projectReleaseBindingServiceWithAuthz) ListProjectReleaseBindingRevisions(ctx context.Context, namespaceName,
	projectName, environment, binding string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ProjectReleaseBindingRevision], error) {
	if err := services.ValidateCursor(opts.Cursor); err != nil {
		return nil, err
	}
	return services.FilteredList(ctx, opts, s.authz,
		func(ctx context.Context, pageOpts services.ListOptions) (*services.ListResult[openritiv1alpha1.ProjectReleaseBindingRevision], error) {
			return s.internal.ListProjectReleaseBindingRevisions(ctx, namespaceName, projectName, environment, binding, pageOpts)
		},
		func(rev openritiv1alpha1.ProjectReleaseBindingRevision) services.CheckRequest {
			return revisionCheckRequest(authz.ActionViewProjectReleaseBinding, namespaceName, &rev)
		},
	)
}

func (s *projectReleaseBindingServiceWithAuthz) GetProjectReleaseBindingRevision(ctx context.Context, namespaceName,
	revisionName string) (*openritiv1alpha1.ProjectReleaseBindingRevision, error) {
	rev, err := s.internal.GetProjectReleaseBindingRevision(ctx, namespaceName, revisionName)
	if err != nil {
		return nil, err
	}
	if err := s.authz.Check(ctx, revisionCheckRequest(authz.ActionViewProjectReleaseBinding, namespaceName, rev)); err != nil {
		return nil, err
	}
	return rev, nil
}

func (s *projectReleaseBindingServiceWithAuthz) RollbackProjectReleaseBinding(ctx context.Context, namespaceName,
	bindingName string, req bindingrevision.RollbackRequest) (*bindingrevision.RollbackResult, error) {
	rb, err := s.internal.GetProjectReleaseBinding(ctx, namespaceName, bindingName)
	if err != nil {
		return nil, err
	}
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionRollbackProjectReleaseBinding,
		ResourceType: resourceTypeProjectReleaseBinding,
		ResourceID:   rb.Name,
		Hierarchy: authz.ResourceHierarchy{
			Namespace: namespaceName,
			Project:   rb.Spec.Owner.ProjectName,
		},
		Context: authz.Context{
			Resource: authz.ResourceAttribute{
				Environment: services.FormatDualScopedResourceName(namespaceName, rb.Spec.Environment, false)},
		},
	}); err != nil {
		return nil, err
	}
	// The rollback acts only on the binding checked here, not on another
	// created under its name since.
	req.BindingUID = rb.UID
	return s.internal.RollbackProjectReleaseBinding(ctx, namespaceName, bindingName, req)
}

// DeleteProjectReleaseBindingRevision checks projectreleasebinding:delete-revision against the binding the revision
// records, scoped like the view check.
func (s *projectReleaseBindingServiceWithAuthz) DeleteProjectReleaseBindingRevision(ctx context.Context, namespaceName,
	revisionName string, req bindingrevision.DeleteRequest) (*bindingrevision.DeleteResult, error) {
	rev, err := s.internal.GetProjectReleaseBindingRevision(ctx, namespaceName, revisionName)
	if err != nil {
		return nil, err
	}
	if err := s.authz.Check(ctx, revisionCheckRequest(authz.ActionDeleteProjectReleaseBindingRevision, namespaceName, rev)); err != nil {
		return nil, err
	}
	// The delete acts only on the revision checked here, not on another
	// created under its name since.
	req.RevisionUID = rev.UID
	return s.internal.DeleteProjectReleaseBindingRevision(ctx, namespaceName, revisionName, req)
}
