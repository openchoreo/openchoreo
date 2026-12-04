// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package endpointpipeline

import (
	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
)

// defaultRuleName names the rule that splits requests across the backends by
// weight.
const defaultRuleName = "default"

// BuildRules builds the routing rules a type renders as ${rules}, in order:
//
//   - one rule per backend with a match, most specific first (an exact path,
//     then the longer path, then more conditions, then backendRefs order), as
//     Gateway API ranks them, so every routing API sends a request to the same
//     backend; each sends every request it matches to that backend alone,
//     whatever the weights;
//   - the default rule, splitting every other request across the resolved
//     backends by their weight in this environment, and copying a share of
//     them to each mirror backend.
//
// refs are the release's backends, backends the resolved ones in spec order,
// matches each backend's match in this environment, and statuses each
// backend's status in this environment, which carries its mirror share. A
// matched or mirror backend that is not resolved here is left out; its status
// entry says why, and the rest of the routing is unaffected, so a release can
// be promoted ahead of its preview component.
func BuildRules(
	refs []openchoreov1alpha1.EndpointBackendRef,
	backends []Backend,
	matches map[string]*openchoreov1alpha1.EndpointMatch,
	statuses []openchoreov1alpha1.ResolvedEndpointBackend,
) []Rule {
	byName := make(map[string]Backend, len(backends))
	for _, b := range backends {
		byName[b.Name] = b
	}
	mirrorOf := make(map[string]*openchoreov1alpha1.EndpointMirror, len(statuses))
	for _, s := range statuses {
		mirrorOf[s.Name] = s.Mirror
	}
	var rules []Rule
	mirrors := []Mirror{}
	for _, ref := range refs {
		b, ok := byName[ref.Name]
		if !ok {
			continue
		}
		if m := matches[ref.Name]; m != nil {
			matched := b
			matched.Weight, matched.Percent = 1, 100
			rules = append(rules, Rule{
				Name:     ref.Name,
				Matches:  []Match{convertMatch(m)},
				Backends: []Backend{matched},
				Mirrors:  []Mirror{},
			})
		}
		if m := mirrorOf[ref.Name]; m != nil && m.Percent > 0 {
			mirrors = append(mirrors, Mirror{Backend: b, Percent: m.Percent})
		}
	}
	SortBySpecificity(rules)
	return append(rules, Rule{
		Name:     defaultRuleName,
		Matches:  []Match{},
		Backends: backends,
		Mirrors:  mirrors,
	})
}

// convertMatch copies a backend's match into the render context, normalized
// so every type renders it the same way.
func convertMatch(m *openchoreov1alpha1.EndpointMatch) Match {
	var path *PathMatch
	if m.Path != nil {
		path = &PathMatch{Type: string(m.Path.Type), Value: m.Path.Value}
	}
	headers := make([]HeaderMatch, 0, len(m.Headers))
	for _, h := range m.Headers {
		headers = append(headers, HeaderMatch{Name: h.Name, Type: string(h.Type), Value: h.Value})
	}
	cookies := make([]CookieMatch, 0, len(m.Cookies))
	for _, c := range m.Cookies {
		cookies = append(cookies, CookieMatch{Name: c.Name, Value: c.Value})
	}
	return NewMatch(path, headers, cookies)
}
