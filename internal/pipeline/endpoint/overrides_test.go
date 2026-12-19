// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package endpointpipeline

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"

	"github.com/openriti-platform/openriti/api/v1alpha1"
)

func backendRef(name string, weight int32) v1alpha1.EndpointBackendRef {
	return v1alpha1.EndpointBackendRef{
		Name:      name,
		Kind:      v1alpha1.EndpointBackendKindComponent,
		Component: &v1alpha1.EndpointComponentBackend{Name: name, Endpoint: "http"},
		Weight:    ptr.To(weight),
	}
}

func releaseOf(refs ...v1alpha1.EndpointBackendRef) *v1alpha1.EndpointRelease {
	r := &v1alpha1.EndpointRelease{Spec: v1alpha1.EndpointReleaseSpec{BackendRefs: refs}}
	r.Name = "release"
	return r
}

func bindingWith(overrides ...v1alpha1.EndpointBackendOverride) *v1alpha1.EndpointReleaseBinding {
	return &v1alpha1.EndpointReleaseBinding{Spec: v1alpha1.EndpointReleaseBindingSpec{BackendOverrides: overrides}}
}

// rulesFor builds the rules with the named backends resolved, and each
// backend's match and mirror as the binding controller resolves them.
func rulesFor(b *v1alpha1.EndpointReleaseBinding, release *v1alpha1.EndpointRelease, names ...string) []Rule {
	matches := map[string]*v1alpha1.EndpointMatch{}
	statuses := make([]v1alpha1.ResolvedEndpointBackend, 0, len(release.Spec.BackendRefs))
	for _, ref := range release.Spec.BackendRefs {
		statuses = append(statuses, v1alpha1.ResolvedEndpointBackend{Name: ref.Name, Mirror: EffectiveMirror(b, ref)})
		if m := EffectiveMatch(b, ref); m != nil {
			matches[ref.Name] = m
		}
	}
	// The first named backend takes the whole split.
	backends := make([]Backend, 0, len(names))
	for i, n := range names {
		weight := int32(0)
		if i == 0 {
			weight = 100
		}
		backends = append(backends, Backend{Name: n, ServiceName: n + "-svc", Weight: weight})
	}
	return BuildRules(release.Spec.BackendRefs, backends, matches, statuses)
}

func TestBuildRules(t *testing.T) {
	t.Run("puts one rule per matched backend before the weighted default rule", func(t *testing.T) {
		canary := backendRef("canary", 0)
		canary.Match = &v1alpha1.EndpointMatch{Headers: []v1alpha1.EndpointHeaderMatch{{Name: "X-Canary", Value: "true"}}}
		rules := rulesFor(bindingWith(), releaseOf(backendRef("stable", 100), canary), "stable", "canary")

		require.Len(t, rules, 2)
		assert.Equal(t, "canary", rules[0].Name)
		require.Len(t, rules[0].Backends, 1)
		assert.Equal(t, "canary", rules[0].Backends[0].Name)
		assert.Equal(t, int32(1), rules[0].Backends[0].Weight, "a match sends every request it matches, whatever the weights")
		assert.Equal(t, int32(100), rules[0].Backends[0].Percent)
		assert.Equal(t, []HeaderMatch{{Name: "x-canary", Type: HeaderMatchExact, Value: "true"}}, rules[0].Matches[0].Conditions)
		assert.Equal(t, defaultRuleName, rules[1].Name)
		assert.Empty(t, rules[1].Matches)
		assert.Len(t, rules[1].Backends, 2)
	})

	t.Run("leaves out a matched backend that is not resolved here", func(t *testing.T) {
		preview := backendRef("preview", 0)
		preview.Match = &v1alpha1.EndpointMatch{Path: &v1alpha1.EndpointPathMatch{Value: "/next"}}
		rules := rulesFor(bindingWith(), releaseOf(backendRef("stable", 100), preview), "stable")

		require.Len(t, rules, 1)
		assert.Equal(t, defaultRuleName, rules[0].Name)
	})

	t.Run("copies a share of the default rule's requests to a mirror, with the environment's share", func(t *testing.T) {
		shadow := backendRef("shadow", 0)
		shadow.Mirror = &v1alpha1.EndpointMirror{Percent: 10}
		release := releaseOf(backendRef("stable", 100), shadow)

		rules := rulesFor(bindingWith(), release, "stable", "shadow")
		require.Len(t, rules, 1)
		require.Len(t, rules[0].Mirrors, 1)
		assert.Equal(t, "shadow", rules[0].Mirrors[0].Backend.Name)
		assert.Equal(t, int32(10), rules[0].Mirrors[0].Percent)

		b := bindingWith(v1alpha1.EndpointBackendOverride{Name: "shadow", Mirror: &v1alpha1.EndpointMirror{Percent: 100}})
		rules = rulesFor(b, release, "stable", "shadow")
		require.Len(t, rules[0].Mirrors, 1)
		assert.Equal(t, int32(100), rules[0].Mirrors[0].Percent)

		b.Spec.BackendOverrides[0].Mirror.Percent = 0
		assert.Empty(t, rulesFor(b, release, "stable", "shadow")[0].Mirrors, "a mirror share of 0 stops copying")
	})

	t.Run("ignores and reports a mirror override on a backend that is not a mirror", func(t *testing.T) {
		// A mirror turned into a canary keeps its old mirror override.
		canary := backendRef("canary", 0)
		canary.Match = &v1alpha1.EndpointMatch{Headers: []v1alpha1.EndpointHeaderMatch{{Name: "x-canary", Value: "true"}}}
		release := releaseOf(backendRef("stable", 100), canary)
		b := bindingWith(v1alpha1.EndpointBackendOverride{Name: "canary", Mirror: &v1alpha1.EndpointMirror{Percent: 50}})

		assert.Contains(t, IgnoredOverrides(release, b), "no mirror")
		rules := rulesFor(b, release, "stable", "canary")
		assert.Empty(t, rules[len(rules)-1].Mirrors, "the stale mirror share is ignored")
	})

	t.Run("matches the environment's own condition instead of the release's", func(t *testing.T) {
		preview := backendRef("preview", 0)
		preview.Match = &v1alpha1.EndpointMatch{Headers: []v1alpha1.EndpointHeaderMatch{{Name: "x-preview", Value: "true"}}}
		release := releaseOf(backendRef("stable", 100), preview)
		b := bindingWith(v1alpha1.EndpointBackendOverride{
			Name:  "preview",
			Match: &v1alpha1.EndpointMatch{Path: &v1alpha1.EndpointPathMatch{Value: "/beta"}},
		})

		rules := rulesFor(b, release, "stable", "preview")
		require.Len(t, rules, 2)
		assert.Equal(t, "preview", rules[0].Name)
		assert.Empty(t, rules[0].Matches[0].Conditions, "the release's header is replaced")
		require.NotNil(t, rules[0].Matches[0].Path)
		assert.Equal(t, "/beta", rules[0].Matches[0].Path.Value)
		assert.Empty(t, IgnoredOverrides(release, b))
	})

	t.Run("ignores and reports a match override on a backend with no match", func(t *testing.T) {
		release := releaseOf(backendRef("stable", 100), backendRef("next", 0))
		b := bindingWith(v1alpha1.EndpointBackendOverride{
			Name:  "next",
			Match: &v1alpha1.EndpointMatch{Path: &v1alpha1.EndpointPathMatch{Value: "/beta"}},
		})

		assert.Contains(t, IgnoredOverrides(release, b), "match set on backend(s) that have no match")
		assert.Len(t, rulesFor(b, release, "stable", "next"), 1, "next stays in the weighted split only")
	})
}

func TestEffectiveWeight(t *testing.T) {
	t.Run("keeps a mirror backend at weight 0 whatever an override says", func(t *testing.T) {
		shadow := backendRef("shadow", 0)
		shadow.Mirror = &v1alpha1.EndpointMirror{Percent: 20}
		b := bindingWith(v1alpha1.EndpointBackendOverride{Name: "shadow", Weight: ptr.To[int32](50)})

		assert.Zero(t, EffectiveWeight(b, []v1alpha1.EndpointBackendRef{shadow}, shadow), "a mirror only receives copies")
		assert.Equal(t, int32(20), EffectiveMirror(b, shadow).Percent)
	})

	t.Run("gives a backend the environment's own split doesn't name no share", func(t *testing.T) {
		python, goRef, stale := backendRef("trips-python", 50), backendRef("trips-go", 0), backendRef("trips-stale", 50)
		refs := []v1alpha1.EndpointBackendRef{python, goRef, stale}
		assert.Equal(t, int32(50), EffectiveWeight(bindingWith(), refs, stale), "without an own split the release's weight applies")

		b := bindingWith(
			v1alpha1.EndpointBackendOverride{Name: "trips-python", Weight: ptr.To[int32](80)},
			v1alpha1.EndpointBackendOverride{Name: "trips-go", Weight: ptr.To[int32](20)},
		)
		assert.Equal(t, int32(80), EffectiveWeight(b, refs, python))
		assert.Equal(t, int32(20), EffectiveWeight(b, refs, goRef))
		assert.Zero(t, EffectiveWeight(b, refs, stale), "a backend new to the release joins the own split at 0")

		b = bindingWith(v1alpha1.EndpointBackendOverride{Name: "trips-java", Weight: ptr.To[int32](80)})
		assert.Equal(t, int32(50), EffectiveWeight(b, refs, stale), "an override for a backend the release lacks is no own split")
	})
}

func TestIgnoredOverrides(t *testing.T) {
	shadow := backendRef("shadow", 0)
	shadow.Mirror = &v1alpha1.EndpointMirror{Percent: 20}
	release := releaseOf(backendRef("stable", 100), shadow)

	t.Run("reports a weight override on a mirror backend", func(t *testing.T) {
		b := bindingWith(v1alpha1.EndpointBackendOverride{Name: "shadow", Weight: ptr.To[int32](50)})
		assert.Contains(t, IgnoredOverrides(release, b), "weight set on mirror backend(s)")
	})

	t.Run("reports every ignored field of an override", func(t *testing.T) {
		b := bindingWith(v1alpha1.EndpointBackendOverride{
			Name:   "shadow",
			Weight: ptr.To[int32](5),
			Match:  &v1alpha1.EndpointMatch{Path: &v1alpha1.EndpointPathMatch{Value: "/x"}},
		})
		msg := IgnoredOverrides(release, b)
		assert.Contains(t, msg, "weight set on mirror backend(s)")
		assert.Contains(t, msg, "match set on backend(s) that have no match")
	})
}

func TestOverrideMatchProblem(t *testing.T) {
	preview := backendRef("preview", 0)
	preview.Match = &v1alpha1.EndpointMatch{Headers: []v1alpha1.EndpointHeaderMatch{{Name: "x-preview", Value: "true"}}}
	beta := backendRef("beta", 0)
	beta.Match = &v1alpha1.EndpointMatch{Path: &v1alpha1.EndpointPathMatch{Value: "/beta"}}
	release := releaseOf(backendRef("stable", 100), preview, beta)

	assert.Empty(t, OverrideMatchProblem(bindingWith(), release), "no match override, nothing to check")

	b := bindingWith(v1alpha1.EndpointBackendOverride{
		Name: "preview",
		Match: &v1alpha1.EndpointMatch{Headers: []v1alpha1.EndpointHeaderMatch{
			{Name: "x-preview", Type: v1alpha1.EndpointHeaderMatchRegularExpression, Value: "("},
		}},
	})
	assert.Contains(t, OverrideMatchProblem(b, release), "RE2")

	b.Spec.BackendOverrides[0].Match = &v1alpha1.EndpointMatch{Path: &v1alpha1.EndpointPathMatch{Value: "/beta"}}
	assert.Contains(t, OverrideMatchProblem(b, release), "has the same match")
}
