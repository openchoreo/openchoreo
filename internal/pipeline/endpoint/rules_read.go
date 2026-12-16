// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package endpointpipeline

import (
	"encoding/json"
	"sync"

	"github.com/google/cel-go/cel"
	celast "github.com/google/cel-go/common/ast"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/template"
)

// rulesVariable is the render variable that carries the matches and mirrors.
const rulesVariable = "rules"

// parseEnv parses with the same syntax and macros rendering uses.
var parseEnv = sync.OnceValues(func() (*cel.Env, error) {
	return cel.NewEnv(template.BaseCELExtensions()...)
})

// ReadsRules reports whether any of a type's resources reads ${rules}, in its
// template, includeWhen or forEach. Matches and mirrors reach a route only
// through ${rules}, so a type that reads only ${backends} renders the default
// split and drops them. An expression that doesn't parse counts as reading
// it: rendering reports the expression instead.
func ReadsRules(spec *openritiv1alpha1.EndpointTypeSpec) bool {
	for _, res := range spec.Resources {
		if readsRules(res.IncludeWhen) || readsRules(res.ForEach) {
			return true
		}
		if res.Template == nil {
			continue
		}
		var doc any
		if err := json.Unmarshal(res.Template.Raw, &doc); err != nil {
			return true
		}
		if anyString(doc, readsRules) {
			return true
		}
	}
	return false
}

// readsRules reports whether a string's ${...} expressions use ${rules}.
func readsRules(s string) bool {
	exprs, err := template.FindCELExpressions(s)
	if err != nil {
		return true
	}
	env, err := parseEnv()
	if err != nil {
		return true
	}
	for _, e := range exprs {
		parsed, iss := env.Parse(e.InnerExpr)
		if iss.Err() != nil {
			return true
		}
		found := false
		celast.PostOrderVisit(parsed.NativeRep().Expr(), celast.NewExprVisitor(func(x celast.Expr) {
			if x.Kind() == celast.IdentKind && x.AsIdent() == rulesVariable {
				found = true
			}
		}))
		if found {
			return true
		}
	}
	return false
}

// anyString reports whether f holds for any key or string value in v.
func anyString(v any, f func(string) bool) bool {
	switch t := v.(type) {
	case string:
		return f(t)
	case map[string]any:
		for k, x := range t {
			if f(k) || anyString(x, f) {
				return true
			}
		}
	case []any:
		for _, x := range t {
			if anyString(x, f) {
				return true
			}
		}
	}
	return false
}
