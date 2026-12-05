// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

// Property-based and fuzz tests for the occ revision helpers.

package bindingrevision

import (
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"pgregory.net/rapid"

	apisvc "github.com/openchoreo/openchoreo/internal/openchoreo-api/services/bindingrevision"
	"github.com/openchoreo/openchoreo/internal/revision"
)

func TestPBT_ParseRevisionNameAcceptsEveryForm(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		prefix := rapid.StringMatching(`[a-z0-9]([a-z0-9-]{0,40}[a-z0-9])?`).Draw(t, "prefix")
		n := rapid.Int64Range(1, 1<<40).Draw(t, "n")
		forms := map[string]string{
			"object":  revision.Name(prefix, n),
			"display": revision.DisplayName(prefix, n),
			"rN":      "r" + strconv.FormatInt(n, 10),
			"N":       strconv.FormatInt(n, 10),
			"spaced":  "  " + revision.DisplayName(prefix, n) + " ",
		}
		for form, s := range forms {
			got, err := ParseRevisionName(s)
			if err != nil || got != n {
				t.Fatalf("%s form %q -> %d, %v; want %d", form, s, got, err, n)
			}
		}
		// A number-only argument names no revision; a name is kept for the check.
		if NameArg(forms["N"]) != "" || NameArg(forms["rN"]) != "" {
			t.Fatalf("number-only forms should give no name")
		}
		if NameArg(forms["display"]) != forms["display"] {
			t.Fatalf("display name %q not kept by NameArg", forms["display"])
		}
	})
}

func FuzzParseRevisionName(f *testing.F) {
	for _, s := range []string{"r1", "1", "frontend-r3", "r0", "-r1", "r-r1", "rr1", "r01", " r5 ", "a-r1x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n, err := ParseRevisionName(s)
		if err != nil {
			return
		}
		if n < 1 {
			t.Fatalf("ParseRevisionName(%q) = %d", s, n)
		}
		ns := strconv.FormatInt(n, 10)
		trimmed := strings.TrimSpace(s)
		if trimmed != ns && trimmed != "r"+ns && !strings.HasSuffix(trimmed, "-r"+ns) {
			t.Fatalf("ParseRevisionName(%q) = %d, but the input is not N, rN or ...-rN", s, n)
		}
	})
}

// literal promises a change message "cannot move the cursor, recolour or
// rewrite the terminal". Check no control rune survives except \n and \t.
func FuzzLiteral(f *testing.F) {
	f.Add("ok")
	f.Add("\x1b[31mred\x1b[0m")
	f.Add("\u009b31m")
	f.Add("safe\u202eevil")
	f.Fuzz(func(t *testing.T, s string) {
		out := literal(s)
		for _, r := range out {
			if r != '\n' && r != '\t' && unicode.IsControl(r) {
				t.Fatalf("literal(%q) keeps control rune %U", s, r)
			}
		}
	})
}

// literal must also escape invisible format characters (unicode.Cf): bidi
// overrides and isolates reorder the rest of the line in the terminal
// (Trojan Source), and zero-width characters hide text.
func TestLiteralEscapesFormatCharacters(t *testing.T) {
	for _, r := range []rune{'\u202e', '\u2066', '\u2067', '\u2068', '\u2069', '\u200b', '\u061c'} {
		out := literal("a" + string(r) + "b")
		assert.NotContains(t, out, string(r), "literal keeps format character %U", r)
	}
	if out := literal("ok\nRolled back to r1 (fake line)"); strings.Contains(out, "\n") {
		t.Logf("NOTE: literal keeps newlines, so a message can add lines that look like occ output")
	}
}

func TestPBT_ShortMessage(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := rapid.String().Draw(t, "s")
		out := shortMessage(s)
		if c := utf8.RuneCountInString(out); c > tableMessageLength {
			t.Fatalf("shortMessage has %d runes > %d", c, tableMessageLength)
		}
		if strings.ContainsAny(out, "\n\t") {
			t.Fatalf("shortMessage keeps a newline/tab: %q", out)
		}
	})
}

// occ and the API should agree on which messages are too long.
func FuzzCheckMessageAgreesWithAPI(f *testing.F) {
	f.Add(strings.Repeat("x", 1024))
	f.Add(strings.Repeat("x", 1024) + " ")
	f.Add(" " + strings.Repeat("é", 1024))
	f.Fuzz(func(t *testing.T, msg string) {
		// occ trims the flag value first (flags.GetMessage), then calls CheckMessage.
		occErr := CheckMessage(strings.TrimSpace(msg))
		_, apiErr := apisvc.NormalizeMessage(msg)
		if (occErr == nil) != (apiErr == nil) {
			t.Fatalf("occ ok=%v but API ok=%v for a %d-rune message (%d after trimming)",
				occErr == nil, apiErr == nil, utf8.RuneCountInString(msg), utf8.RuneCountInString(strings.TrimSpace(msg)))
		}
	})
}
