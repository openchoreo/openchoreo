// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package endpointreleasebinding

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/controller"
	endpointpipeline "github.com/openchoreo/openchoreo/internal/pipeline/endpoint"
)

// clearBackendOverridesApplied drops BackendOverridesApplied from a binding
// without overrides, even on a pass that stops before its release loads.
func clearBackendOverridesApplied(binding *openchoreov1alpha1.EndpointReleaseBinding) {
	if len(binding.Spec.BackendOverrides) == 0 {
		meta.RemoveStatusCondition(&binding.Status.Conditions, string(ConditionBackendOverridesApplied))
	}
}

// reportOverrides sets BackendOverridesApplied for the binding's overrides of
// the pinned release: False when a match can't be rendered or an entry is
// ignored, True otherwise. It runs before any step that can stop the pass, so
// the condition is set once, to its final value. Returns why the overrides
// can't be rendered, or "".
func reportOverrides(binding *openchoreov1alpha1.EndpointReleaseBinding, release *openchoreov1alpha1.EndpointRelease) string {
	if len(binding.Spec.BackendOverrides) == 0 {
		return ""
	}
	if problem := endpointpipeline.OverrideMatchProblem(binding, release); problem != "" {
		msg := "spec.backendOverrides match can't be rendered: " + problem
		controller.MarkFalseCondition(binding, ConditionBackendOverridesApplied, ReasonOverrideMatchInvalid, msg)
		return msg
	}
	if msg := endpointpipeline.IgnoredOverrides(release, binding); msg != "" {
		controller.MarkFalseCondition(binding, ConditionBackendOverridesApplied, ReasonBackendOverridesIgnored, msg)
		return ""
	}
	controller.MarkTrueCondition(binding, ConditionBackendOverridesApplied, ReasonBackendOverridesApplied,
		fmt.Sprintf("%d backend override(s) applied", len(binding.Spec.BackendOverrides)))
	return ""
}

// checkBackends reports whether the resolved backends make a route the
// binding's environment can serve, and sets BackendsResolved. When they
// don't, it also sets Synced=False and returns false, and the current
// RenderedRelease is left as it is: re-rendering without a missing backend
// would silently shift its share of traffic to the others, rendering with it
// would send that share to an error, and a route with no weight sends
// traffic nowhere. The ReleaseBinding watch re-runs the binding once a
// backend becomes available.
func checkBackends(binding *openchoreov1alpha1.EndpointReleaseBinding, resolved *resolvedBackends, overrideProblem string) bool {
	env := binding.Spec.Environment
	switch {
	case len(resolved.blocking) > 0 || len(resolved.backends) == 0:
		msg := fmt.Sprintf("Backend(s) not available in environment %q: %s", env, strings.Join(resolved.blocking, "; "))
		if len(resolved.blocking) == 0 {
			msg = fmt.Sprintf("No backend is available in environment %q", env)
		}
		controller.MarkFalseCondition(binding, ConditionBackendsResolved, ReasonBackendsUnresolved, msg)
		markSyncedFalse(binding, ReasonBackendsUnresolved, "RenderedRelease not updated until every backend resolves")
	case !endpointpipeline.HasWeight(resolved.backends):
		msg := fmt.Sprintf("No backend has a weight above 0 in environment %q; check spec.backendOverrides", env)
		controller.MarkFalseCondition(binding, ConditionBackendsResolved, ReasonNoWeightedBackend, msg)
		markSyncedFalse(binding, ReasonNoWeightedBackend, "RenderedRelease not updated until a backend has a weight above 0")
	case overrideProblem != "":
		controller.MarkFalseCondition(binding, ConditionBackendsResolved, ReasonOverrideMatchInvalid, overrideProblem)
		markSyncedFalse(binding, ReasonOverrideMatchInvalid, "RenderedRelease not updated until the overrides' matches are valid")
	default:
		controller.MarkTrueCondition(binding, ConditionBackendsResolved, ReasonBackendsResolved,
			fmt.Sprintf("%d backend(s) resolved", len(resolved.backends)))
		return true
	}
	return false
}

// checkRulesRead reports whether the release's EndpointType can render the
// resolved backends' matches and mirrors. A type that never reads ${rules}
// would render the default split and drop them, so the binding gets
// Synced=False and the current RenderedRelease is left as it is.
func checkRulesRead(binding *openchoreov1alpha1.EndpointReleaseBinding, release *openchoreov1alpha1.EndpointRelease, resolved *resolvedBackends) bool {
	et := release.Spec.EndpointType
	if len(resolved.routed) == 0 || endpointpipeline.ReadsRules(&et.Spec) {
		return true
	}
	markSyncedFalse(binding, ReasonRulesNotRendered, fmt.Sprintf(
		"%s %q doesn't read ${rules}, so it can't route %s by match or mirror; use a type that renders ${rules}, or remove the match or mirror",
		et.Kind, et.Name, strings.Join(resolved.routed, ", ")))
	return false
}
