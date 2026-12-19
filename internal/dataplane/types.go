// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package dataplane

import (
	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
)

// ProjectContext is a struct that holds the all necessary data required for the resource handlers to perform their operations.
type ProjectContext struct {
	DeploymentPipeline *openritiv1alpha1.DeploymentPipeline
	Project            *openritiv1alpha1.Project
	EnvironmentNames   []string
	NamespaceNames     []string
}

// EnvironmentContext is a struct that holds the all necessary data required for the resource handlers of the environment
// to perform its operations.
type EnvironmentContext struct {
	Environment *openritiv1alpha1.Environment
	DataPlane   *openritiv1alpha1.DataPlane
}
