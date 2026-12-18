// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// record returns a middleware that appends name to *calls before calling next.
func record(name string, calls *[]string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			*calls = append(*calls, name)
			next.ServeHTTP(w, r)
		})
	}
}

func noopHandler(http.ResponseWriter, *http.Request) {}

func serve(mux *http.ServeMux, path string) {
	mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
}

func TestChain(t *testing.T) {
	tests := []struct {
		name  string
		names []string
	}{
		{name: "no middleware", names: nil},
		{name: "single middleware", names: []string{"a"}},
		{name: "first middleware is outermost", names: []string{"a", "b", "c"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls []string
			mws := make([]Middleware, 0, len(tt.names))
			for _, n := range tt.names {
				mws = append(mws, record(n, &calls))
			}
			h := Chain(mws...)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				calls = append(calls, "handler")
			}))
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

			want := strings.Join(append(append([]string{}, tt.names...), "handler"), ",")
			if got := strings.Join(calls, ","); got != want {
				t.Errorf("call order = %s, want %s", got, want)
			}
		})
	}
}

func TestRouteBuilderHandleWithoutMiddleware(t *testing.T) {
	mux := http.NewServeMux()
	called := false
	NewRouteBuilder(mux).HandleFunc("/plain", func(http.ResponseWriter, *http.Request) { called = true })

	serve(mux, "/plain")
	if !called {
		t.Fatal("handler was not called")
	}
}

func TestRouteBuilderWithAppliesMiddlewareInOrder(t *testing.T) {
	var calls []string
	mux := http.NewServeMux()
	NewRouteBuilder(mux).
		With(record("a", &calls)).
		With(record("b", &calls), record("c", &calls)).
		HandleFunc("/x", noopHandler)

	serve(mux, "/x")
	if got := strings.Join(calls, ","); got != "a,b,c" {
		t.Errorf("call order = %s, want a,b,c", got)
	}
}

// Sibling builders made from the same parent with With must not share the
// parent's backing array. With five middlewares the parent slice has spare
// capacity, so an append that reuses it lets the second sibling overwrite the
// first sibling's last middleware.
func TestRouteBuilderWithDoesNotShareStateBetweenSiblings(t *testing.T) {
	var calls []string
	mux := http.NewServeMux()
	base := NewRouteBuilder(mux).With(
		record("a", &calls), record("b", &calls), record("c", &calls),
		record("d", &calls), record("e", &calls),
	)
	admin := base.With(record("auth", &calls))
	public := base.With(record("public", &calls))
	admin.HandleFunc("/admin", noopHandler)
	public.HandleFunc("/public", noopHandler)

	serve(mux, "/admin")
	if got := strings.Join(calls, ","); got != "a,b,c,d,e,auth" {
		t.Errorf("/admin call order = %s, want a,b,c,d,e,auth", got)
	}

	calls = nil
	serve(mux, "/public")
	if got := strings.Join(calls, ","); got != "a,b,c,d,e,public" {
		t.Errorf("/public call order = %s, want a,b,c,d,e,public", got)
	}
}

func TestRouteBuilderGroupDoesNotChangeParent(t *testing.T) {
	var calls []string
	mux := http.NewServeMux()
	base := NewRouteBuilder(mux).With(record("base", &calls))
	base.Group(record("grouped", &calls)).HandleFunc("/grouped", noopHandler)
	base.HandleFunc("/base", noopHandler)

	serve(mux, "/grouped")
	if got := strings.Join(calls, ","); got != "base,grouped" {
		t.Errorf("/grouped call order = %s, want base,grouped", got)
	}

	calls = nil
	serve(mux, "/base")
	if got := strings.Join(calls, ","); got != "base" {
		t.Errorf("/base call order = %s, want base", got)
	}
}
