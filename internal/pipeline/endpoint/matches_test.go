// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package endpointpipeline

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/openriti-platform/openriti/api/v1alpha1"
)

func withMatch(name string, m v1alpha1.EndpointMatch) v1alpha1.EndpointBackendRef {
	return v1alpha1.EndpointBackendRef{Name: name, Match: &m}
}

// matchProblems runs MatchProblem over the backends of one Endpoint, in order.
func matchProblems(refs ...v1alpha1.EndpointBackendRef) []string {
	owners := map[string]string{}
	var problems []string
	for _, ref := range append([]v1alpha1.EndpointBackendRef{{Name: "stable"}}, refs...) {
		if msg := MatchProblem(ref, owners); msg != "" {
			problems = append(problems, msg)
		}
	}
	return problems
}

func TestMatchProblem(t *testing.T) {
	t.Run("accepts header, path and cookie matches the data planes agree on", func(t *testing.T) {
		assert.Empty(t, matchProblems(
			withMatch("testers", v1alpha1.EndpointMatch{
				Headers: []v1alpha1.EndpointHeaderMatch{{Name: "x-canary", Value: "true"}},
			}),
			withMatch("preview", v1alpha1.EndpointMatch{Path: &v1alpha1.EndpointPathMatch{Value: "/next"}}),
			withMatch("group-b", v1alpha1.EndpointMatch{
				Cookies: []v1alpha1.EndpointCookieMatch{{Name: "exp", Value: "b"}},
			}),
		))
	})

	t.Run("refuses a header twice, a cookie next to a Cookie header, and a bad regex", func(t *testing.T) {
		problems := matchProblems(withMatch("canary", v1alpha1.EndpointMatch{
			Headers: []v1alpha1.EndpointHeaderMatch{
				{Name: "X-Canary", Value: "true"},
				{Name: "x-canary", Value: "yes"},
				{Name: "Cookie", Value: "a=b"},
				{Name: "user-agent", Type: v1alpha1.EndpointHeaderMatchRegularExpression, Value: "(?=Mobi)"},
			},
			Cookies: []v1alpha1.EndpointCookieMatch{{Name: "exp", Value: "b"}},
		}))
		if assert.Len(t, problems, 1, "one message per backend") {
			assert.Contains(t, problems[0], `backend "canary": match: `)
			assert.Contains(t, problems[0], `header "x-canary" appears more than once`)
			assert.Contains(t, problems[0], "not both")
			assert.Contains(t, problems[0], "RE2")
		}
	})

	t.Run("refuses . and .. path segments and two backends with the same match", func(t *testing.T) {
		problems := matchProblems(
			withMatch("a", v1alpha1.EndpointMatch{Path: &v1alpha1.EndpointPathMatch{Value: "/next/../admin"}}),
			withMatch("b", v1alpha1.EndpointMatch{
				Headers: []v1alpha1.EndpointHeaderMatch{{Name: "X-Beta", Value: "1"}},
			}),
			withMatch("c", v1alpha1.EndpointMatch{
				Headers: []v1alpha1.EndpointHeaderMatch{{Name: "x-beta", Value: "1"}},
			}),
		)
		if assert.Len(t, problems, 2) {
			assert.Contains(t, problems[0], ". or .. segments")
			assert.Contains(t, problems[1], `backend "c": match: backend "b" has the same match`)
		}
	})

	t.Run("treats a path prefix with and without a trailing slash as the same match", func(t *testing.T) {
		problems := matchProblems(
			withMatch("a", v1alpha1.EndpointMatch{Path: &v1alpha1.EndpointPathMatch{Value: "/next"}}),
			withMatch("b", v1alpha1.EndpointMatch{Path: &v1alpha1.EndpointPathMatch{Value: "/next/"}}),
		)
		if assert.Len(t, problems, 1) {
			assert.Contains(t, problems[0], `backend "a" has the same match`)
		}
	})

	t.Run("treats the root prefix as no path condition", func(t *testing.T) {
		problems := matchProblems(
			withMatch("a", v1alpha1.EndpointMatch{
				Path:    &v1alpha1.EndpointPathMatch{Value: "/"},
				Headers: []v1alpha1.EndpointHeaderMatch{{Name: "x-beta", Value: "1"}},
			}),
			withMatch("b", v1alpha1.EndpointMatch{
				Headers: []v1alpha1.EndpointHeaderMatch{{Name: "x-beta", Value: "1"}},
			}),
		)
		if assert.Len(t, problems, 1) {
			assert.Contains(t, problems[0], `backend "a" has the same match`)
		}
	})
}
