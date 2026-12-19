// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package workflowrun

import (
	"log/slog"

	"sigs.k8s.io/controller-runtime/pkg/client"

	authz "github.com/openriti-platform/openriti/internal/authz/core"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Exported constants for the external test package.
var (
	ExportActionCreate  = actionCreateWorkflowRun
	ExportActionUpdate  = actionUpdateWorkflowRun
	ExportActionDelete  = authz.ActionDeleteWorkflowRun
	ExportActionView    = actionViewWorkflowRun
	ExportResourceType  = resourceTypeWorkflowRun
	ExportStatusPending = workflowRunStatusPending
)

// ExportConstructHierarchy exposes constructHierarchyForAuthzCheck for testing.
var ExportConstructHierarchy = constructHierarchyForAuthzCheck

// ExportFormatWorkflowAttr exposes formatWorkflowAttr for testing.
var ExportFormatWorkflowAttr = formatWorkflowAttr

// NewTestServiceWithAuthz creates a workflowRunServiceWithAuthz with injectable dependencies for testing.
func NewTestServiceWithAuthz(internal Service, k8sClient client.Client, pdp authz.PDP, logger *slog.Logger) Service {
	return &workflowRunServiceWithAuthz{
		internal:  internal,
		authz:     services.NewAuthzChecker(pdp, logger),
		k8sClient: k8sClient,
	}
}
