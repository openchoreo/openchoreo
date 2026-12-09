// Copyright 2025 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package authz

type Action string

const (
	ActionViewLogs             Action = "logs:view"
	ActionViewPlatformLogs     Action = "platformlogs:view"
	ActionViewAuditLogs        Action = "auditlogs:view"
	ActionViewEvents           Action = "events:view"
	ActionViewTraces           Action = "traces:view"
	ActionRawQueryTraces       Action = "traces:rawquery"
	ActionViewMetrics          Action = "metrics:view"
	ActionViewAlerts           Action = "alerts:view"
	ActionViewIncidents        Action = "incidents:view"
	ActionUpdateIncidents      Action = "incidents:update"
	ActionViewDeliveryInsights Action = "deliveryinsights:view"
	ActionViewFinOps           Action = "finops:view"
)

type ResourceType string

const (
	ResourceTypeUnknown     ResourceType = "unknown"
	ResourceTypeComponent   ResourceType = "component"
	ResourceTypeResource    ResourceType = "resource"
	ResourceTypeProject     ResourceType = "project"
	ResourceTypeNamespace   ResourceType = "namespace"
	ResourceTypeWorkflowRun ResourceType = "workflowRun"
	ResourceTypePlatform    ResourceType = "platform"
	ResourceTypeAudit       ResourceType = "audit"
)
