// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package resourcereleasebinding

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/bindingrevision"
)

// Service defines the resource release binding service interface.
type Service interface {
	CreateResourceReleaseBinding(ctx context.Context, namespaceName string, rb *openritiv1alpha1.ResourceReleaseBinding) (*openritiv1alpha1.ResourceReleaseBinding, error)
	UpdateResourceReleaseBinding(ctx context.Context, namespaceName string, rb *openritiv1alpha1.ResourceReleaseBinding) (*openritiv1alpha1.ResourceReleaseBinding, error)
	ListResourceReleaseBindings(ctx context.Context, namespaceName, resourceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ResourceReleaseBinding], error)
	GetResourceReleaseBinding(ctx context.Context, namespaceName, resourceReleaseBindingName string) (*openritiv1alpha1.ResourceReleaseBinding, error)
	DeleteResourceReleaseBinding(ctx context.Context, namespaceName, resourceReleaseBindingName string) error

	ListResourceReleaseBindingRevisions(ctx context.Context, namespaceName, resourceName, environment, binding string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ResourceReleaseBindingRevision], error)
	GetResourceReleaseBindingRevision(ctx context.Context, namespaceName, revisionName string) (*openritiv1alpha1.ResourceReleaseBindingRevision, error)
	RollbackResourceReleaseBinding(ctx context.Context, namespaceName, bindingName string, req bindingrevision.RollbackRequest) (*bindingrevision.RollbackResult, error)
	DeleteResourceReleaseBindingRevision(ctx context.Context, namespaceName, revisionName string, req bindingrevision.DeleteRequest) (*bindingrevision.DeleteResult, error)
}
