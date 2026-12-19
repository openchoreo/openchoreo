// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package releasebinding

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/bindingrevision"
)

// Service defines the release binding service interface.
type Service interface {
	CreateReleaseBinding(ctx context.Context, namespaceName string, rb *openritiv1alpha1.ReleaseBinding) (*openritiv1alpha1.ReleaseBinding, error)
	UpdateReleaseBinding(ctx context.Context, namespaceName string, rb *openritiv1alpha1.ReleaseBinding) (*openritiv1alpha1.ReleaseBinding, error)
	ListReleaseBindings(ctx context.Context, namespaceName, componentName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ReleaseBinding], error)
	GetReleaseBinding(ctx context.Context, namespaceName, releaseBindingName string) (*openritiv1alpha1.ReleaseBinding, error)
	DeleteReleaseBinding(ctx context.Context, namespaceName, releaseBindingName string) error

	ListReleaseBindingRevisions(ctx context.Context, namespaceName, componentName, environment, binding string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ReleaseBindingRevision], error)
	GetReleaseBindingRevision(ctx context.Context, namespaceName, revisionName string) (*openritiv1alpha1.ReleaseBindingRevision, error)
	RollbackReleaseBinding(ctx context.Context, namespaceName, releaseBindingName string, req bindingrevision.RollbackRequest) (*bindingrevision.RollbackResult, error)
	DeleteReleaseBindingRevision(ctx context.Context, namespaceName, revisionName string, req bindingrevision.DeleteRequest) (*bindingrevision.DeleteResult, error)
}
