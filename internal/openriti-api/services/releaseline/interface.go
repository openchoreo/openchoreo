// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package releaseline

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the release line service interface. Release lines are addressed through their component.
type Service interface {
	ListReleaseLines(ctx context.Context, namespaceName, componentName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ReleaseLine], error)
	GetReleaseLine(ctx context.Context, namespaceName, componentName, releaseLineName string) (*openritiv1alpha1.ReleaseLine, error)
	CreateReleaseLine(ctx context.Context, namespaceName, componentName string, releaseLine *openritiv1alpha1.ReleaseLine) (*openritiv1alpha1.ReleaseLine, error)
	UpdateReleaseLine(ctx context.Context, namespaceName, componentName string, releaseLine *openritiv1alpha1.ReleaseLine) (*openritiv1alpha1.ReleaseLine, error)
	DeleteReleaseLine(ctx context.Context, namespaceName, componentName, releaseLineName string) error
}
