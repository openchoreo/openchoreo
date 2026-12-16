// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package releasebinding

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the release binding service interface.
type Service interface {
	CreateReleaseBinding(ctx context.Context, namespaceName string, rb *openritiv1alpha1.ReleaseBinding) (*openritiv1alpha1.ReleaseBinding, error)
	UpdateReleaseBinding(ctx context.Context, namespaceName string, rb *openritiv1alpha1.ReleaseBinding) (*openritiv1alpha1.ReleaseBinding, error)
	ListReleaseBindings(ctx context.Context, namespaceName, componentName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ReleaseBinding], error)
	GetReleaseBinding(ctx context.Context, namespaceName, releaseBindingName string) (*openritiv1alpha1.ReleaseBinding, error)
	DeleteReleaseBinding(ctx context.Context, namespaceName, releaseBindingName string) error
}
