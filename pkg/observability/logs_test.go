// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package observability

import (
	"net/http"
	"testing"
)

func TestAppliedHeaders(t *testing.T) {
	checks := map[string]struct {
		header  string
		applied func(http.Header) bool
	}{
		"release line": {ReleaseLineAppliedHeader, ReleaseLineApplied},
		"regexPhrase":  {RegexPhraseAppliedHeader, RegexPhraseApplied},
	}
	values := map[string]bool{"true": true, "": false, "false": false, "TRUE": false, "yes": false}

	for name, check := range checks {
		t.Run(name, func(t *testing.T) {
			if check.applied(http.Header{}) {
				t.Error("a response without the header isn't applied")
			}
			for value, want := range values {
				header := http.Header{}
				header.Set(check.header, value)
				if got := check.applied(header); got != want {
					t.Errorf("%s: %q = %v, want %v", check.header, value, got, want)
				}
			}
		})
	}
}
