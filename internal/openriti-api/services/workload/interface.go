// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package workload

import (
	"context"

	extv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the workload service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design (discussion #1716).
type Service interface {
	CreateWorkload(ctx context.Context, namespaceName string, w *openritiv1alpha1.Workload) (*openritiv1alpha1.Workload, error)
	UpdateWorkload(ctx context.Context, namespaceName string, w *openritiv1alpha1.Workload) (*openritiv1alpha1.Workload, error)
	ListWorkloads(ctx context.Context, namespaceName, componentName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.Workload], error)
	GetWorkload(ctx context.Context, namespaceName, workloadName string) (*openritiv1alpha1.Workload, error)
	DeleteWorkload(ctx context.Context, namespaceName, workloadName string) error
	GetWorkloadSchema(ctx context.Context) (*extv1.JSONSchemaProps, error)
}
