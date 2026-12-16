// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package workflow

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the workflow service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design.
type Service interface {
	ListWorkflows(ctx context.Context, namespaceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.Workflow], error)
	GetWorkflow(ctx context.Context, namespaceName, workflowName string) (*openritiv1alpha1.Workflow, error)
	GetWorkflowSchema(ctx context.Context, namespaceName, workflowName string) (map[string]any, error)
	CreateWorkflow(ctx context.Context, namespaceName string, wf *openritiv1alpha1.Workflow) (*openritiv1alpha1.Workflow, error)
	UpdateWorkflow(ctx context.Context, namespaceName string, wf *openritiv1alpha1.Workflow) (*openritiv1alpha1.Workflow, error)
	DeleteWorkflow(ctx context.Context, namespaceName, workflowName string) error
}
