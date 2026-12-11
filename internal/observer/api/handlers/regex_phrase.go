// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"fmt"
	"regexp/syntax"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxRegexPhraseLength = 256
	// maxRegexPhraseCaptures is the most capture groups Azure Log Analytics (KQL) accepts.
	maxRegexPhraseCaptures = 16
	// regexPhraseCaseInsensitive is the only flag group a regexPhrase can use, and only as its prefix.
	regexPhraseCaseInsensitive = "(?i)"
)

// invalidRegexPhraseError marks a validation error in a request's regexPhrase.
type invalidRegexPhraseError struct {
	err error
}

func (e *invalidRegexPhraseError) Error() string { return e.err.Error() }

func (e *invalidRegexPhraseError) Unwrap() error { return e.err }

// validateRegexPhrase checks that a regexPhrase is valid RE2 and uses only what every logs
// backend can run: OpenSearch (Lucene, after the adapter translates it), RE2 (Google Cloud
// Logging, Azure Log Analytics) and Rust regex (OpenObserve).
func validateRegexPhrase(pattern string) error {
	if utf8.RuneCountInString(pattern) > maxRegexPhraseLength {
		return fmt.Errorf("regexPhrase cannot exceed %d characters", maxRegexPhraseLength)
	}
	if strings.ContainsFunc(pattern, unicode.IsControl) {
		return fmt.Errorf("regexPhrase cannot contain control characters; use escapes such as \\t")
	}

	body := strings.TrimPrefix(pattern, regexPhraseCaseInsensitive)
	re, err := syntax.Parse(body, syntax.Perl)
	if err != nil {
		return fmt.Errorf("regexPhrase is not a valid regular expression: %w", err)
	}
	if err := checkRegexPhraseGroups(body); err != nil {
		return err
	}

	// ^ and $ may only start and end the whole pattern.
	parts := []*syntax.Regexp{re}
	if re.Op == syntax.OpConcat {
		parts = re.Sub
	}
	captures := 0
	for i, part := range parts {
		if (i == 0 && part.Op == syntax.OpBeginText) || (i == len(parts)-1 && part.Op == syntax.OpEndText) {
			continue
		}
		if err := checkPortableRegex(part, &captures); err != nil {
			return err
		}
	}
	return nil
}

func checkPortableRegex(re *syntax.Regexp, captures *int) error {
	switch re.Op {
	case syntax.OpBeginText, syntax.OpEndText, syntax.OpBeginLine, syntax.OpEndLine:
		return fmt.Errorf("regexPhrase can use ^ and $ only at the start and end of the pattern")
	case syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return fmt.Errorf("regexPhrase cannot use \\b or \\B")
	case syntax.OpCharClass:
		if len(re.Rune) == 0 {
			return fmt.Errorf("regexPhrase can never match")
		}
	case syntax.OpCapture:
		*captures++
		if *captures > maxRegexPhraseCaptures {
			return fmt.Errorf("regexPhrase cannot have more than %d capture groups", maxRegexPhraseCaptures)
		}
	}
	for _, sub := range re.Sub {
		if err := checkPortableRegex(sub, captures); err != nil {
			return err
		}
	}
	return nil
}

// checkRegexPhraseGroups rejects the "(?" groups other than (?:...) in a valid pattern: flag
// groups, which not every backend accepts, and named groups. It also rejects \Q...\E, which
// Rust regex doesn't support.
func checkRegexPhraseGroups(pattern string) error {
	inClass := false
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case c == '\\':
			if i+1 < len(pattern) && pattern[i+1] == 'Q' {
				return fmt.Errorf("regexPhrase cannot use \\Q...\\E; escape each character instead")
			}
			i++
		case inClass:
			if c == '[' && strings.HasPrefix(pattern[i:], "[:") {
				i += strings.Index(pattern[i:], ":]") + 1
			} else if c == ']' {
				inClass = false
			}
		case c == '[':
			inClass = true
			// A ] right after [ or [^ is a literal.
			if strings.HasPrefix(pattern[i+1:], "^") {
				i++
			}
			if strings.HasPrefix(pattern[i+1:], "]") {
				i++
			}
		case c == '(' && strings.HasPrefix(pattern[i+1:], "?") && !strings.HasPrefix(pattern[i+2:], ":"):
			if strings.HasPrefix(pattern[i+2:], "P<") || strings.HasPrefix(pattern[i+2:], "<") {
				return fmt.Errorf("regexPhrase cannot use named groups")
			}
			return fmt.Errorf("regexPhrase can use no flag groups other than a leading (?i)")
		}
	}
	return nil
}
