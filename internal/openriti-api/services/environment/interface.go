// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package environment

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the environment service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design.
type Service interface {
	ListEnvironments(ctx context.Context, namespaceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.Environment], error)
	GetEnvironment(ctx context.Context, namespaceName, envName string) (*openritiv1alpha1.Environment, error)
	CreateEnvironment(ctx context.Context, namespaceName string, env *openritiv1alpha1.Environment) (*openritiv1alpha1.Environment, error)
	UpdateEnvironment(ctx context.Context, namespaceName string, env *openritiv1alpha1.Environment) (*openritiv1alpha1.Environment, error)
	DeleteEnvironment(ctx context.Context, namespaceName, envName string) error
}
