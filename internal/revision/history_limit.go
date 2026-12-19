// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package revision

import (
	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
)

// EnvironmentLimit reads one of an Environment's revision history limits:
// ComponentLimit for ReleaseBindings, ResourceLimit for ResourceReleaseBindings,
// ProjectLimit for ProjectReleaseBindings.
type EnvironmentLimit func(spec *openritiv1alpha1.EnvironmentSpec) *int32

// ComponentLimit is the Environment's spec.componentRevisionHistoryLimit, which
// applies to its ReleaseBindings.
func ComponentLimit(spec *openritiv1alpha1.EnvironmentSpec) *int32 {
	return spec.ComponentRevisionHistoryLimit
}

// ResourceLimit is the Environment's spec.resourceRevisionHistoryLimit, which
// applies to its ResourceReleaseBindings.
func ResourceLimit(spec *openritiv1alpha1.EnvironmentSpec) *int32 {
	return spec.ResourceRevisionHistoryLimit
}

// ProjectLimit is the Environment's spec.projectRevisionHistoryLimit, which
// applies to its ProjectReleaseBindings.
func ProjectLimit(spec *openritiv1alpha1.EnvironmentSpec) *int32 {
	return spec.ProjectRevisionHistoryLimit
}

// EnvironmentHistoryLimit returns the history limit for the bindings of
// environment that set no spec.revisionHistoryLimit of their own: the
// Environment's limit for their kind (see EnvironmentLimit) when set,
// otherwise controllerLimit (the controller's --component-revision-history-limit,
// --resource-revision-history-limit or --project-revision-history-limit). It is
// what a binding controller passes as Options.HistoryLimit, so the order is
// binding, Environment, controller.
func EnvironmentHistoryLimit(environment *openritiv1alpha1.Environment, limit EnvironmentLimit,
	controllerLimit int) int {
	if environment != nil {
		if l := limit(&environment.Spec); l != nil {
			return int(*l)
		}
	}
	return controllerLimit
}
