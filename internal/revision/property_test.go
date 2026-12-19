// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

// Property-based and fuzz tests for the revision package.

package revision

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"k8s.io/apimachinery/pkg/util/validation"
	"pgregory.net/rapid"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
)

// dnsSubdomain draws a valid DNS-1123 subdomain (what binding names are).
func dnsSubdomain(t *rapid.T, label string) string {
	// Half the time build a long name (200..253 chars) out of valid labels, so the
	// shortening paths of Name and LabelValue are exercised.
	if rapid.Bool().Draw(t, label+".long") {
		target := rapid.IntRange(200, 253).Draw(t, label+".target")
		var b strings.Builder
		for i := 0; b.Len() < target; i++ {
			if b.Len() > 0 {
				b.WriteByte(rapid.SampledFrom([]byte{'.', '-'}).Draw(t, fmt.Sprintf("%s.sep%d", label, i)))
			}
			b.WriteString(rapid.StringMatching(`[a-z0-9]{1,40}`).Draw(t, fmt.Sprintf("%s.lbl%d", label, i)))
		}
		s := b.String()
		if len(s) > 253 {
			s = strings.TrimRight(s[:253], ".-")
		}
		if len(validation.IsDNS1123Subdomain(s)) == 0 {
			return s
		}
	}
	return rapid.StringMatching(`[a-z0-9]([a-z0-9.-]{0,60}[a-z0-9])?`).
		Filter(func(s string) bool { return len(validation.IsDNS1123Subdomain(s)) == 0 }).
		Draw(t, label)
}

// --- Name / DisplayName / ParseNumber ------------------------------------

func TestPBT_NameRoundTripAndValidity(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		prefix := dnsSubdomain(t, "prefix")
		n := rapid.Int64Range(1, 1<<62).Draw(t, "n")
		name := Name(prefix, n)

		if len(name) > maxNameLength {
			t.Fatalf("Name(%q,%d) has %d chars > %d", prefix, n, len(name), maxNameLength)
		}
		if errs := validation.IsDNS1123Subdomain(name); len(errs) != 0 {
			t.Fatalf("Name(%q,%d)=%q is not a DNS subdomain: %v", prefix, n, name, errs)
		}
		got, err := ParseNumber(name)
		if err != nil || got != n {
			t.Fatalf("ParseNumber(Name(%q,%d)) = %d, %v", prefix, n, got, err)
		}
		if got, err := ParseNumber(DisplayName(prefix, n)); err != nil || got != n {
			t.Fatalf("ParseNumber(DisplayName(%q,%d)) = %d, %v", prefix, n, got, err)
		}
	})
}

func TestPBT_NameInjective(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		p1, p2 := dnsSubdomain(t, "p1"), dnsSubdomain(t, "p2")
		n1, n2 := rapid.Int64Range(1, 1000).Draw(t, "n1"), rapid.Int64Range(1, 1000).Draw(t, "n2")
		if (p1 != p2 || n1 != n2) && Name(p1, n1) == Name(p2, n2) {
			t.Fatalf("collision: Name(%q,%d) == Name(%q,%d) == %q", p1, n1, p2, n2, Name(p1, n1))
		}
	})
}

// Directed check: a long prefix gets shortened to "{truncated}-{hash}-r{n}".
// A second binding literally named "{truncated}-{hash}" (short enough not to be
// shortened) would then get the very same revision object name.
func TestPBT_NameShortenedFormCollidesWithLiteralName(t *testing.T) {
	long := strings.Repeat("a", 240) + "-" + strings.Repeat("b", 20)
	shortened := Name(long, 7)
	literalPrefix := strings.TrimSuffix(shortened, "-r7")
	if Name(literalPrefix, 7) == shortened {
		t.Logf("NOTE (expected, contrived): Name(%d-char prefix, 7) == Name(%q..., 7) = %q", len(long), literalPrefix[:20], shortened[:30]+"...")
	}
}

func FuzzParseNumber(f *testing.F) {
	for _, s := range []string{"a-r1", "a-r01", "a-r0", "-r1", "a-r", "a-r-1", "a-r9223372036854775808", "a-r1-r2", "x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n, err := ParseNumber(s)
		if err != nil {
			return
		}
		if n < 1 {
			t.Fatalf("ParseNumber(%q) = %d, want >= 1", s, n)
		}
		// Whatever ParseNumber accepts must end exactly in "-r{n}".
		if !strings.HasSuffix(s, numberSeparator+strconv.FormatInt(n, 10)) {
			t.Fatalf("ParseNumber(%q) = %d but the name does not end in -r%d", s, n, n)
		}
	})
}

// --- LabelValue ----------------------------------------------------------

func TestPBT_LabelValue(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := dnsSubdomain(t, "s")
		v := LabelValue(s)
		if errs := validation.IsValidLabelValue(v); len(errs) != 0 {
			t.Fatalf("LabelValue(%q) = %q invalid: %v", s, v, errs)
		}
		if len(s) <= maxLabelValueLength && v != s {
			t.Fatalf("short value changed: %q -> %q", s, v)
		}
		s2 := dnsSubdomain(t, "s2")
		if s != s2 && LabelValue(s2) == v {
			t.Fatalf("LabelValue collision: %q and %q -> %q", s, s2, v)
		}
	})
}

// --- ChangeMessage -------------------------------------------------------

func FuzzChangeMessage(f *testing.F) {
	f.Add("  hello  ")
	f.Add(strings.Repeat("é", 1030))
	f.Add(strings.Repeat("a", 1023) + " b")
	f.Fuzz(func(t *testing.T, raw string) {
		ann := map[string]string{openchoreov1alpha1.AnnotationKeyChangeMessage: raw}
		msg := ChangeMessage(ann)
		if c := utf8.RuneCountInString(msg); c > MaxChangeMessageLength {
			t.Fatalf("message has %d runes", c)
		}
		if msg != strings.TrimSpace(msg) {
			t.Fatalf("message keeps surrounding whitespace: %q", msg)
		}
		again := ChangeMessage(map[string]string{openchoreov1alpha1.AnnotationKeyChangeMessage: msg})
		if again != msg {
			t.Fatalf("not idempotent: %q -> %q", msg, again)
		}
	})
}

// --- CanonicalHash / normalizeNumber ------------------------------------

var jsonNumberRe = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

// ratOf parses a JSON number exactly, or reports that it is out of the range we
// can compare cheaply (huge exponents would make big.Rat allocate a lot).
func ratOf(s string) (*big.Rat, bool) {
	if !jsonNumberRe.MatchString(s) {
		return nil, false
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		e, err := strconv.Atoi(strings.TrimPrefix(s[i+1:], "+"))
		if err != nil || e > 400 || e < -400 {
			return nil, false
		}
	}
	r, ok := new(big.Rat).SetString(s)
	return r, ok
}

func FuzzNormalizeNumberMatchesExactValue(f *testing.F) {
	for _, p := range [][2]string{{"1", "1.0"}, {"1", "10e-1"}, {"9007199254740992.0", "9007199254740993.0"},
		{"-0", "0"}, {"1e21", "1000000000000000000000"}, {"100", "1e2"}, {"0.1", "1e-1"}, {"123456789012345678901", "1.23456789012345678901e20"}} {
		f.Add(p[0], p[1])
	}
	f.Fuzz(func(t *testing.T, a, b string) {
		ra, okA := ratOf(a)
		rb, okB := ratOf(b)
		if !okA || !okB {
			return
		}
		na, errA := normalizeNumber(json.Number(a))
		nb, errB := normalizeNumber(json.Number(b))
		if errA != nil || errB != nil {
			t.Fatalf("normalizeNumber failed on valid numbers %q (%v) / %q (%v)", a, errA, b, errB)
		}
		if (ra.Cmp(rb) == 0) != (na == nb) {
			t.Fatalf("equal values=%v but canonical %q vs %q (inputs %q, %q)", ra.Cmp(rb) == 0, na, nb, a, b)
		}
		// The canonical spelling must denote the same value and be valid JSON.
		rc, ok := new(big.Rat).SetString(string(na))
		if !ok || rc.Cmp(ra) != 0 {
			t.Fatalf("canonical %q of %q does not denote the same value", na, a)
		}
		if !json.Valid([]byte(na)) {
			t.Fatalf("canonical %q is not valid JSON", na)
		}
	})
}

// genJSON draws a random JSON value with a bounded depth.
func genJSON(t *rapid.T, depth int, label string) any {
	kinds := 5
	if depth > 0 {
		kinds = 7
	}
	switch rapid.IntRange(0, kinds-1).Draw(t, label+".kind") {
	case 0:
		return nil
	case 1:
		return rapid.Bool().Draw(t, label+".b")
	case 2:
		return rapid.StringMatching(`[a-z]{0,4}`).Draw(t, label+".s")
	case 3:
		return json.Number(strconv.FormatInt(rapid.Int64Range(-1000, 1000).Draw(t, label+".i"), 10))
	case 4:
		return json.Number(fmt.Sprintf("%d.%d", rapid.IntRange(0, 9).Draw(t, label+".f1"), rapid.IntRange(0, 9).Draw(t, label+".f2")))
	case 5:
		n := rapid.IntRange(0, 3).Draw(t, label+".alen")
		arr := make([]any, n)
		for i := range arr {
			arr[i] = genJSON(t, depth-1, fmt.Sprintf("%s[%d]", label, i))
		}
		return arr
	default:
		n := rapid.IntRange(0, 3).Draw(t, label+".olen")
		obj := map[string]any{}
		for i := 0; i < n; i++ {
			obj[rapid.StringMatching(`[a-c]`).Draw(t, fmt.Sprintf("%s.k%d", label, i))] = genJSON(t, depth-1, fmt.Sprintf("%s.v%d", label, i))
		}
		return obj
	}
}

// encodeShuffled writes v as JSON with object keys in a drawn order.
func encodeShuffled(t *rapid.T, v any, label string) string {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		keys = rapid.Permutation(keys).Draw(t, label+".perm")
		parts := make([]string, len(keys))
		for i, k := range keys {
			kb, _ := json.Marshal(k)
			parts[i] = string(kb) + ":" + encodeShuffled(t, x[k], label+"."+k)
		}
		return "{" + strings.Join(parts, ",") + "}"
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = encodeShuffled(t, e, fmt.Sprintf("%s[%d]", label, i))
		}
		return "[" + strings.Join(parts, ",") + "]"
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

func TestPBT_CanonicalHashKeyOrderAndNotSet(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		v := genJSON(t, 3, "v")
		a := json.RawMessage(encodeShuffled(t, v, "a"))
		b := json.RawMessage(encodeShuffled(t, v, "b"))
		ha, err := CanonicalHash(a)
		if err != nil {
			t.Fatal(err)
		}
		hb, _ := CanonicalHash(b)
		if ha != hb {
			t.Fatalf("key order changed the hash: %s vs %s", a, b)
		}
		// Adding a member that is null or {} to an object must not change the hash.
		if obj, ok := v.(map[string]any); ok {
			obj2 := map[string]any{}
			for k, val := range obj {
				obj2[k] = val
			}
			if _, exists := obj2["zz"]; !exists {
				obj2["zz"] = rapid.SampledFrom([]any{nil, map[string]any{}}).Draw(t, "notset")
				hc, _ := CanonicalHash(obj2)
				if hc != ha {
					t.Fatalf("adding a not-set member changed the hash: %v vs %v", obj, obj2)
				}
			}
		}
	})
}

// --- SelectEvictions / Protected ----------------------------------------

func genCandidates(t *rapid.T) []EvictionCandidate {
	nums := rapid.SliceOfNDistinct(rapid.Int64Range(1, 60), 0, 25, rapid.ID[int64]).Draw(t, "nums")
	cands := make([]EvictionCandidate, len(nums))
	active := -1
	if len(nums) > 0 && rapid.Bool().Draw(t, "hasActive") {
		active = rapid.IntRange(0, len(nums)-1).Draw(t, "active")
	}
	for i, n := range nums {
		cands[i] = EvictionCandidate{Name: fmt.Sprintf("b-r%d", n), Number: n, Active: i == active,
			KnownGood: rapid.Bool().Draw(t, fmt.Sprintf("kg%d", i))}
	}
	return cands
}

func TestPBT_SelectEvictions(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		cands := genCandidates(t)
		limit := rapid.IntRange(-3, 30).Draw(t, "limit")
		ev := SelectEvictions(cands, limit)

		var old []EvictionCandidate
		for _, c := range cands {
			if !c.Active {
				old = append(old, c)
			}
		}
		want := len(old) - max(limit, 0)
		if want < 0 {
			want = 0
		}
		if len(ev) != want {
			t.Fatalf("evicted %d, want %d (old=%d limit=%d)", len(ev), want, len(old), limit)
		}
		evicted := map[int64]bool{}
		for _, e := range ev {
			if e.Active {
				t.Fatalf("evicted the active revision %d", e.Number)
			}
			evicted[e.Number] = true
		}
		// Every evicted revision is older than every kept old revision.
		for _, e := range ev {
			for _, o := range old {
				if !evicted[o.Number] && o.Number < e.Number {
					t.Fatalf("evicted r%d but kept older r%d", e.Number, o.Number)
				}
			}
		}
		// Idempotent: trimming the remainder again evicts nothing.
		var rest []EvictionCandidate
		for _, c := range cands {
			if !evicted[c.Number] {
				rest = append(rest, c)
			}
		}
		if again := SelectEvictions(rest, limit); len(again) != 0 {
			t.Fatalf("second trim evicted %v", again)
		}
	})
}

func TestPBT_Protected(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		cands := genCandidates(t)
		if len(cands) == 0 {
			return
		}
		protectedKG := 0
		newestKG := int64(-1)
		for _, c := range cands {
			if c.KnownGood && c.Number > newestKG {
				newestKG = c.Number
			}
		}
		for _, c := range cands {
			p := Protected(cands, c)
			switch {
			case c.Active && p != ProtectionActive:
				t.Fatalf("active r%d not protected as active (%q)", c.Number, p)
			case !c.Active && c.KnownGood && c.Number == newestKG && p != ProtectionNewestKnownGood:
				t.Fatalf("newest known-good r%d not protected", c.Number)
			case !c.Active && !(c.KnownGood && c.Number == newestKG) && p != "":
				t.Fatalf("r%d protected without reason: %q", c.Number, p)
			}
			if p == ProtectionNewestKnownGood {
				protectedKG++
			}
		}
		if protectedKG > 1 {
			t.Fatalf("%d revisions protected as newest known-good", protectedKG)
		}
	})
}

// --- PreviousActive: model-based ----------------------------------------

type revModel struct {
	gen        int64 // binding generation counter
	revs       map[int64]*openchoreov1alpha1.ReleaseBindingRevision
	active     int64           // currently active revision number, 0 = none
	prevOf     map[int64]int64 // what the model says was active before each activation
	activation []int64         // full activation sequence
}

func (m *revModel) activate(n int64, withPrevAnnotation bool) {
	m.gen++
	r, ok := m.revs[n]
	if !ok {
		r = &openchoreov1alpha1.ReleaseBindingRevision{}
		r.Name = fmt.Sprintf("b-r%d", n)
		m.revs[n] = r
	}
	ann := map[string]string{AnnotationKeyBindingGeneration: strconv.FormatInt(m.gen, 10)}
	if withPrevAnnotation {
		ann[AnnotationKeyPreviousRevision] = strconv.FormatInt(m.active, 10)
	}
	r.SetAnnotations(ann)
	m.prevOf[n] = m.active
	m.active = n
	m.activation = append(m.activation, n)
}

func TestPBT_PreviousActiveFollowsActivationHistory(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		legacy := rapid.Bool().Draw(t, "legacy") // revisions recorded before previous-revision tracking
		m := &revModel{revs: map[int64]*openchoreov1alpha1.ReleaseBindingRevision{}, prevOf: map[int64]int64{}}
		var highest int64
		steps := rapid.IntRange(1, 15).Draw(t, "steps")
		for i := 0; i < steps; i++ {
			if highest == 0 || rapid.Bool().Draw(t, fmt.Sprintf("new%d", i)) {
				highest++
				m.activate(highest, !legacy)
				continue
			}
			// rollback: reactivate an existing, non-active revision
			var others []int64
			for n := range m.revs {
				if n != m.active {
					others = append(others, n)
				}
			}
			if len(others) == 0 {
				continue
			}
			sort.Slice(others, func(a, b int) bool { return others[a] < others[b] })
			m.activate(rapid.SampledFrom(others).Draw(t, fmt.Sprintf("rb%d", i)), !legacy)
		}
		// Revisions in number order, so each draw below goes to the same
		// revision when rapid replays an input (map order would not).
		keys := make([]int64, 0, len(m.revs))
		for n := range m.revs {
			keys = append(keys, n)
		}
		sort.Slice(keys, func(a, b int) bool { return keys[a] < keys[b] })
		// Optionally delete some non-active revisions (history limit or by hand).
		deleted := map[int64]bool{}
		for _, n := range keys {
			if n != m.active && rapid.Bool().Draw(t, fmt.Sprintf("del%d", n)) {
				deleted[n] = true
			}
		}
		var acts []Activation
		for _, n := range keys {
			if !deleted[n] {
				acts = append(acts, Activation{Object: m.revs[n], Number: n})
			}
		}
		acts = rapid.Permutation(acts).Draw(t, "order")

		cur, prev, inferred, err := PreviousActive(acts, highest)
		if cur.Number != m.active {
			t.Fatalf("current = r%d, model says r%d (activations %v)", cur.Number, m.active, m.activation)
		}
		truePrev := m.prevOf[m.active]
		switch {
		case truePrev == 0:
			if !legacy && !errors.Is(err, ErrNoPreviousRevision) {
				t.Fatalf("first activation: want ErrNoPreviousRevision, got r%d %v", prev.Number, err)
			}
		case deleted[truePrev]:
			if !legacy && !errors.Is(err, ErrPreviousRevisionDeleted) {
				t.Fatalf("previous r%d deleted: want ErrPreviousRevisionDeleted, got r%d %v", truePrev, prev.Number, err)
			}
			if legacy && err == nil && inferred == "" {
				t.Fatalf("legacy: previous r%d deleted but r%d returned with no inference warning (activations %v, deleted %v)",
					truePrev, prev.Number, m.activation, deleted)
			}
		default:
			if err != nil {
				t.Fatalf("want r%d, got error %v (activations %v, deleted %v)", truePrev, err, m.activation, deleted)
			}
			if prev.Number != truePrev {
				t.Fatalf("previous = r%d, model says r%d (activations %v, deleted %v, legacy %v)",
					prev.Number, truePrev, m.activation, deleted, legacy)
			}
		}
	})
}
