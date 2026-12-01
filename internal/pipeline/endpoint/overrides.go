// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package endpointpipeline

import (
	"fmt"
	"strings"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
)

// findOverride returns the binding's override for the named backend, or nil.
func findOverride(binding *openchoreov1alpha1.EndpointReleaseBinding, name string) *openchoreov1alpha1.EndpointBackendOverride {
	for i := range binding.Spec.BackendOverrides {
		if binding.Spec.BackendOverrides[i].Name == name {
			return &binding.Spec.BackendOverrides[i]
		}
	}
	return nil
}

// EffectiveWeight returns a backend's weight in the binding's environment: the
// binding's override for it, or the release's weight (1 when unset, the CRD
// default). When the environment has its own split, a backend it doesn't
// name gets 0, so a backend a new release adds takes none of its traffic
// until it is given a share there. A mirror backend only receives copies,
// so its weight stays 0 whatever an override says.
func EffectiveWeight(binding *openchoreov1alpha1.EndpointReleaseBinding, refs []openchoreov1alpha1.EndpointBackendRef, ref openchoreov1alpha1.EndpointBackendRef) int32 {
	if ref.Mirror != nil {
		return 0
	}
	if o := findOverride(binding, ref.Name); o != nil && o.Weight != nil {
		return *o.Weight
	}
	if hasOwnSplit(binding, refs) {
		return 0
	}
	if ref.Weight != nil {
		return *ref.Weight
	}
	return 1
}

// hasOwnSplit reports whether the binding sets the weight of a backend of
// the release that takes a share.
func hasOwnSplit(binding *openchoreov1alpha1.EndpointReleaseBinding, refs []openchoreov1alpha1.EndpointBackendRef) bool {
	for _, ref := range refs {
		if o := findOverride(binding, ref.Name); ref.Mirror == nil && o != nil && o.Weight != nil {
			return true
		}
	}
	return false
}

// EffectiveMirror returns a backend's mirror share in the binding's
// environment: the binding's override for it, or the release's. Nil when the
// backend is not a mirror.
func EffectiveMirror(binding *openchoreov1alpha1.EndpointReleaseBinding, ref openchoreov1alpha1.EndpointBackendRef) *openchoreov1alpha1.EndpointMirror {
	if ref.Mirror == nil {
		return nil
	}
	if o := findOverride(binding, ref.Name); o != nil && o.Mirror != nil {
		return o.Mirror.DeepCopy()
	}
	return ref.Mirror.DeepCopy()
}

// EffectiveMatch returns a backend's match in the binding's environment: the
// binding's override for it, or the release's. Nil when the backend has no
// match in the release.
func EffectiveMatch(binding *openchoreov1alpha1.EndpointReleaseBinding, ref openchoreov1alpha1.EndpointBackendRef) *openchoreov1alpha1.EndpointMatch {
	if ref.Match == nil {
		return nil
	}
	if o := findOverride(binding, ref.Name); o != nil && o.Match != nil {
		return o.Match.DeepCopy()
	}
	return ref.Match.DeepCopy()
}

// OverrideMatchProblem runs the checks a release's matches pass before it is
// cut over the backends as this environment runs them, so a match override
// can't render a route the data plane rejects or that two backends share.
// Returns "" when the binding overrides no match or every match is valid.
func OverrideMatchProblem(binding *openchoreov1alpha1.EndpointReleaseBinding, release *openchoreov1alpha1.EndpointRelease) string {
	overrides := false
	for _, o := range binding.Spec.BackendOverrides {
		overrides = overrides || o.Match != nil
	}
	if !overrides {
		return ""
	}
	var problems []string
	owners := map[string]string{}
	for _, ref := range release.Spec.BackendRefs {
		ref.Match = EffectiveMatch(binding, ref)
		if msg := MatchProblem(ref, owners); msg != "" {
			problems = append(problems, msg)
		}
	}
	return strings.Join(problems, "; ")
}

// IgnoredOverrides explains which backendOverrides entries the pinned release
// gives no meaning to, or returns "": an entry naming a backend the release
// does not have, setting a mirror share on a backend that is not a mirror in
// it, setting a weight on one that is, or setting a match on a backend that
// has none in it. Such entries are ignored rather than blocking the binding, because a
// release that retired a backend (a finished canary, a retired blue) must
// promote to environments whose overrides still name it. They are reported so
// a typo doesn't go unnoticed.
func IgnoredOverrides(release *openchoreov1alpha1.EndpointRelease, binding *openchoreov1alpha1.EndpointReleaseBinding) string {
	known := make(map[string]openchoreov1alpha1.EndpointBackendRef, len(release.Spec.BackendRefs))
	for _, ref := range release.Spec.BackendRefs {
		known[ref.Name] = ref
	}
	var unknown, notMirrors, weightedMirrors, unmatched []string
	for _, o := range binding.Spec.BackendOverrides {
		ref, ok := known[o.Name]
		if !ok {
			unknown = append(unknown, o.Name)
			continue
		}
		// Each field is checked on its own, so every ignored one is reported.
		if o.Mirror != nil && ref.Mirror == nil {
			notMirrors = append(notMirrors, o.Name)
		}
		if o.Weight != nil && ref.Mirror != nil {
			weightedMirrors = append(weightedMirrors, o.Name)
		}
		if o.Match != nil && ref.Match == nil {
			unmatched = append(unmatched, o.Name)
		}
	}
	var parts []string
	if len(unknown) > 0 {
		parts = append(parts, fmt.Sprintf("backend(s) not in EndpointRelease %q: %s",
			release.Name, strings.Join(unknown, ", ")))
	}
	if len(notMirrors) > 0 {
		parts = append(parts, fmt.Sprintf("mirror set on backend(s) that have no mirror in EndpointRelease %q: %s",
			release.Name, strings.Join(notMirrors, ", ")))
	}
	if len(weightedMirrors) > 0 {
		parts = append(parts, fmt.Sprintf("weight set on mirror backend(s) in EndpointRelease %q: %s",
			release.Name, strings.Join(weightedMirrors, ", ")))
	}
	if len(unmatched) > 0 {
		parts = append(parts, fmt.Sprintf("match set on backend(s) that have no match in EndpointRelease %q: %s",
			release.Name, strings.Join(unmatched, ", ")))
	}
	if len(parts) == 0 {
		return ""
	}
	return "spec.backendOverrides entries ignored: " + strings.Join(parts, "; ")
}

// HasWeight reports whether any backend receives traffic.
func HasWeight(backends []Backend) bool {
	for _, b := range backends {
		if b.Weight > 0 {
			return true
		}
	}
	return false
}
