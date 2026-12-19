// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package workflowplane

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the workflow plane service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design.
type Service interface {
	ListWorkflowPlanes(ctx context.Context, namespaceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.WorkflowPlane], error)
	GetWorkflowPlane(ctx context.Context, namespaceName, workflowPlaneName string) (*openritiv1alpha1.WorkflowPlane, error)
	CreateWorkflowPlane(ctx context.Context, namespaceName string, wp *openritiv1alpha1.WorkflowPlane) (*openritiv1alpha1.WorkflowPlane, error)
	UpdateWorkflowPlane(ctx context.Context, namespaceName string, wp *openritiv1alpha1.WorkflowPlane) (*openritiv1alpha1.WorkflowPlane, error)
	DeleteWorkflowPlane(ctx context.Context, namespaceName, workflowPlaneName string) error

	// GetWorkflowPlaneClient creates a Kubernetes client for the workflow plane cluster.
	// Used by internal services for cross-cluster operations.
	GetWorkflowPlaneClient(ctx context.Context, namespaceName string) (client.Client, error)

	// ArgoWorkflowExists checks whether the Argo Workflow referenced by runReference
	// still exists on the workflow plane. Used by internal services.
	ArgoWorkflowExists(ctx context.Context, namespaceName string, runReference *openritiv1alpha1.ResourceReference) bool
}
