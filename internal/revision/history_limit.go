// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package revision

import (
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
)

// EnvironmentLimit reads one of an Environment's revision history limits:
// ComponentLimit for ReleaseBindings, ResourceLimit for ResourceReleaseBindings,
// ProjectLimit for ProjectReleaseBindings.
type EnvironmentLimit func(spec *openchoreov1alpha1.EnvironmentSpec) *int32

// ComponentLimit is the Environment's spec.componentRevisionHistoryLimit, which
// applies to its ReleaseBindings.
func ComponentLimit(spec *openchoreov1alpha1.EnvironmentSpec) *int32 {
	return spec.ComponentRevisionHistoryLimit
}

// ResourceLimit is the Environment's spec.resourceRevisionHistoryLimit, which
// applies to its ResourceReleaseBindings.
func ResourceLimit(spec *openchoreov1alpha1.EnvironmentSpec) *int32 {
	return spec.ResourceRevisionHistoryLimit
}

// ProjectLimit is the Environment's spec.projectRevisionHistoryLimit, which
// applies to its ProjectReleaseBindings.
func ProjectLimit(spec *openchoreov1alpha1.EnvironmentSpec) *int32 {
	return spec.ProjectRevisionHistoryLimit
}

// EnvironmentHistoryLimit returns the history limit for the bindings of
// environment that set no spec.revisionHistoryLimit of their own: the
// Environment's limit for their kind (see EnvironmentLimit) when set,
// otherwise controllerLimit (the controller's --component-revision-history-limit,
// --resource-revision-history-limit or --project-revision-history-limit). It is
// what a binding controller passes as Options.HistoryLimit, so the order is
// binding, Environment, controller.
func EnvironmentHistoryLimit(environment *openchoreov1alpha1.Environment, limit EnvironmentLimit,
	controllerLimit int) int {
	if environment != nil {
		if l := limit(&environment.Spec); l != nil {
			return int(*l)
		}
	}
	return controllerLimit
}

// EnvironmentHistoryLimitChanged passes the Environment updates that change
// the limit it reads (see EnvironmentLimit), and Environment creates -- one
// deleted and created again can change the limit with no update -- and nothing
// else: the binding controllers watch Environments only to trim the history of
// an environment's bindings when their limit changes.
func EnvironmentHistoryLimitChanged(limit EnvironmentLimit) predicate.Predicate {
	return predicate.Funcs{
		// An Environment created, or deleted and created again, can set a
		// limit its bindings have not applied yet.
		CreateFunc:  func(event.CreateEvent) bool { return true },
		DeleteFunc:  func(event.DeleteEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
		UpdateFunc: func(e event.UpdateEvent) bool {
			oldEnv, ok := e.ObjectOld.(*openchoreov1alpha1.Environment)
			if !ok {
				return false
			}
			newEnv, ok := e.ObjectNew.(*openchoreov1alpha1.Environment)
			if !ok {
				return false
			}
			oldLimit, newLimit := limit(&oldEnv.Spec), limit(&newEnv.Spec)
			if oldLimit == nil || newLimit == nil {
				return oldLimit != newLimit
			}
			return *oldLimit != *newLimit
		},
	}
}
