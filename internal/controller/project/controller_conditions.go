// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package project

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/openriti-platform/openriti/internal/controller"
)

const (
	// ConditionCreated represents whether the project is created
	ConditionCreated controller.ConditionType = "Created"
	// ConditionFinalizing represents whether the project is being finalized
	ConditionFinalizing controller.ConditionType = "Finalizing"

	// ConditionReady reflects the project release lifecycle health: True
	// when the inlined (Cluster)ProjectType snapshot resolves and the
	// latest ProjectRelease is in place.
	ConditionReady controller.ConditionType = "Ready"
)

const (
	// ReasonProjectCreated is the reason used when a project is created/ready
	ReasonProjectCreated controller.ConditionReason = "ProjectCreated"

	// ReasonProjectFinalizing is the reason used when a projects's dependents are being deleted'
	ReasonProjectFinalizing controller.ConditionReason = "ProjectFinalizing"

	// ReasonProjectTypeNotFound indicates the referenced ProjectType or
	// ClusterProjectType does not exist in the cluster yet.
	ReasonProjectTypeNotFound controller.ConditionReason = "ProjectTypeNotFound"

	// ReasonReconciled indicates the Project has been validated against
	// its referenced (Cluster)ProjectType. Later commits also gate on
	// status.latestRelease pointing at a current ProjectRelease.
	ReasonReconciled controller.ConditionReason = "Reconciled"
)

// NewProjectCreatedCondition creates a condition to indicate the project is created/ready
func NewProjectCreatedCondition(generation int64) metav1.Condition {
	return controller.NewCondition(
		ConditionCreated,
		metav1.ConditionTrue,
		ReasonProjectCreated,
		"Project is created",
		generation,
	)
}

func NewProjectFinalizingCondition(generation int64) metav1.Condition {
	return controller.NewCondition(
		ConditionFinalizing,
		metav1.ConditionTrue,
		ReasonProjectFinalizing,
		"Project is finalizing",
		generation,
	)
}
