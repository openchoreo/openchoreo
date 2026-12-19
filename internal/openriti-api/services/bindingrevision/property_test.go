// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

// Property-based and fuzz tests for the bindingrevision service helpers.

package bindingrevision

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"pgregory.net/rapid"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	"github.com/openriti-platform/openriti/internal/revision"
)

// --- Paginate -------------------------------------------------------------

func genKeys(t *rapid.T, label string, n int) []SortKey {
	keys := make([]SortKey, 0, n)
	seen := map[string]bool{}
	for i := 0; i < n; i++ {
		k := SortKey{
			Environment: rapid.SampledFrom([]string{"dev", "prod", "staging"}).Draw(t, fmt.Sprintf("%s.e%d", label, i)),
			Revision:    rapid.Int64Range(1, 30).Draw(t, fmt.Sprintf("%s.r%d", label, i)),
			Name:        rapid.SampledFrom([]string{"a", "b", "c"}).Draw(t, fmt.Sprintf("%s.n%d", label, i)),
		}
		id := fmt.Sprintf("%s/%d/%s", k.Environment, k.Revision, k.Name)
		if !seen[id] {
			seen[id] = true
			keys = append(keys, k)
		}
	}
	return keys
}

func id(k SortKey) SortKey { return k }

func TestPBT_PaginateVisitsEveryItemOnceInOrder(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		items := genKeys(t, "items", rapid.IntRange(0, 40).Draw(t, "n"))
		SortRevisions(items, id)
		limit := rapid.IntRange(0, 12).Draw(t, "limit")

		var got []SortKey
		cursor := ""
		for page := 0; ; page++ {
			if page > len(items)+2 {
				t.Fatalf("pagination does not terminate")
			}
			res, err := Paginate(items, id, services.ListOptions{Limit: limit, Cursor: cursor})
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, res.Items...)
			if res.NextCursor == "" {
				if res.RemainingCount != nil {
					t.Fatalf("last page reports remaining %d", *res.RemainingCount)
				}
				break
			}
			if res.RemainingCount == nil || *res.RemainingCount != int64(len(items)-len(got)) {
				t.Fatalf("remaining count %v, want %d", res.RemainingCount, len(items)-len(got))
			}
			cursor = res.NextCursor
		}
		if len(got) != len(items) {
			t.Fatalf("got %d items over all pages, want %d", len(got), len(items))
		}
		for i := range got {
			if got[i] != items[i] {
				t.Fatalf("item %d = %v, want %v", i, got[i], items[i])
			}
		}
	})
}

// Revisions recorded or deleted between page requests: an item that exists the
// whole time is returned exactly once, and nothing is returned twice.
func TestPBT_PaginateStableUnderConcurrentChanges(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		items := genKeys(t, "items", rapid.IntRange(1, 30).Draw(t, "n"))
		SortRevisions(items, id)
		limit := rapid.IntRange(1, 6).Draw(t, "limit")
		stable := map[SortKey]bool{}
		for _, k := range items {
			stable[k] = true
		}

		returned := map[SortKey]int{}
		cursor := ""
		for page := 0; page < 100; page++ {
			res, err := Paginate(items, id, services.ListOptions{Limit: limit, Cursor: cursor})
			if err != nil {
				t.Fatal(err)
			}
			for _, k := range res.Items {
				returned[k]++
			}
			if res.NextCursor == "" {
				break
			}
			cursor = res.NextCursor
			// mutate: delete some items (they stop being "stable"), add some new ones
			var next []SortKey
			for i, k := range items {
				if rapid.IntRange(0, 9).Draw(t, fmt.Sprintf("del%d.%d", page, i)) == 0 {
					delete(stable, k)
					continue
				}
				next = append(next, k)
			}
			for _, k := range genKeys(t, fmt.Sprintf("add%d", page), rapid.IntRange(0, 2).Draw(t, fmt.Sprintf("addn%d", page))) {
				dup := false
				for _, e := range next {
					if e == k {
						dup = true
					}
				}
				if !dup {
					next = append(next, k)
				}
			}
			SortRevisions(next, id)
			items = next
		}
		for k, c := range returned {
			if c > 1 {
				t.Fatalf("%v returned %d times", k, c)
			}
		}
		for k := range stable {
			if returned[k] != 1 {
				t.Fatalf("%v existed throughout but was returned %d times", k, returned[k])
			}
		}
	})
}

func FuzzPaginateCursor(f *testing.F) {
	f.Add("")
	f.Add("eyJlIjoiZGV2IiwiciI6MywibiI6ImEifQ")
	f.Add("!!!")
	f.Add("bnVsbA") // "null"
	f.Fuzz(func(t *testing.T, cursor string) {
		items := []SortKey{{"dev", 3, "a"}, {"dev", 2, "a"}, {"prod", 1, "b"}}
		res, err := Paginate(items, id, services.ListOptions{Limit: 2, Cursor: cursor})
		if err != nil {
			return
		}
		if len(res.Items) > 2 {
			t.Fatalf("page larger than limit: %d", len(res.Items))
		}
	})
}

// --- SpecChanges ----------------------------------------------------------

func genObj(t *rapid.T, depth int, label string) map[string]any {
	obj := map[string]any{}
	n := rapid.IntRange(0, 4).Draw(t, label+".n")
	for i := 0; i < n; i++ {
		k := rapid.SampledFrom([]string{"a", "b", "c", "d"}).Draw(t, fmt.Sprintf("%s.k%d", label, i))
		switch rapid.IntRange(0, 5).Draw(t, fmt.Sprintf("%s.t%d", label, i)) {
		case 0:
			obj[k] = nil
		case 1:
			obj[k] = map[string]any{}
		case 2:
			obj[k] = rapid.IntRange(0, 3).Draw(t, fmt.Sprintf("%s.i%d", label, i))
		case 3:
			obj[k] = rapid.SampledFrom([]any{"x", "", true, false}).Draw(t, fmt.Sprintf("%s.s%d", label, i))
		case 4:
			obj[k] = []any{}
		default:
			if depth > 0 {
				obj[k] = genObj(t, depth-1, fmt.Sprintf("%s.o%d", label, i))
			} else {
				obj[k] = 1
			}
		}
	}
	return obj
}

func TestPBT_SpecChangesAgreesWithRevisionHash(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		a, b := genObj(t, 2, "a"), genObj(t, 2, "b")
		changes, err := SpecChanges(a, b)
		if err != nil {
			t.Fatal(err)
		}
		ha, _ := revision.CanonicalHash(a)
		hb, _ := revision.CanonicalHash(b)
		if (len(changes) == 0) != (ha == hb) {
			t.Fatalf("SpecChanges says %d changes but hashes equal=%v\na=%v\nb=%v\nchanges=%v", len(changes), ha == hb, a, b, changes)
		}
		self, _ := SpecChanges(a, a)
		if len(self) != 0 {
			t.Fatalf("SpecChanges(a, a) = %v", self)
		}
		back, _ := SpecChanges(b, a)
		if len(back) != len(changes) {
			t.Fatalf("not symmetric: %d vs %d", len(changes), len(back))
		}
		if !sort.SliceIsSorted(changes, func(i, j int) bool { return changes[i].Field < changes[j].Field }) {
			t.Fatalf("changes not sorted by field")
		}
	})
}

// --- Messages: API vs controller -----------------------------------------

func FuzzNormalizeMessageMatchesController(f *testing.F) {
	f.Add("  reason  ")
	f.Add(strings.Repeat("x", 1024) + "   ")
	f.Add(strings.Repeat("é", 1025))
	f.Fuzz(func(t *testing.T, msg string) {
		norm, err := NormalizeMessage(msg)
		if err != nil {
			return
		}
		// What the API accepts must reach the revision unchanged: the controller
		// must not cut or alter it.
		stored := revision.ChangeMessage(map[string]string{openritiv1alpha1.AnnotationKeyChangeMessage: norm})
		if stored != norm {
			t.Fatalf("API accepted %q but the controller records %q", norm, stored)
		}
	})
}

// --- GitOps detection -----------------------------------------------------

func TestPBT_ArgoTrackingIDRoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		app := rapid.StringMatching(`[a-z0-9]([a-z0-9_-]{0,20}[a-z0-9])?`).Draw(t, "app")
		group := rapid.SampledFrom([]string{"", "openriti.dev", "apps"}).Draw(t, "group")
		ns := rapid.StringMatching(`[a-z]([a-z0-9-]{0,10}[a-z0-9])?`).Draw(t, "ns")
		name := rapid.StringMatching(`[a-z]([a-z0-9.-]{0,20}[a-z0-9])?`).Draw(t, "name")
		trackingID := fmt.Sprintf("%s:%s/ReleaseBinding:%s/%s", app, group, ns, name)

		gotApp, gotNS, gotName, complete := parseArgoCDTrackingID(trackingID)
		if !complete || gotApp != app || gotNS != ns || gotName != name {
			t.Fatalf("parse(%q) = %q %q %q %v", trackingID, gotApp, gotNS, gotName, complete)
		}
		obj := &metav1.ObjectMeta{Namespace: ns, Name: name, Annotations: map[string]string{annotationKeyArgoCDTrackingID: trackingID}}
		if GitOpsManager(obj) == "" {
			t.Fatalf("binding tracked by Argo CD app %q not detected", app)
		}
	})
}

func FuzzGitOpsManager(f *testing.F) {
	f.Add("app:openriti.dev/ReleaseBinding:ns/name", "flux-system", "apps")
	f.Add(":", "", "")
	f.Fuzz(func(t *testing.T, argo, fluxName, fluxNS string) {
		obj := &metav1.ObjectMeta{Namespace: "ns", Name: "name",
			Labels:      map[string]string{labelKeyFluxKustomizationName: fluxName, labelKeyFluxKustomizationNamespace: fluxNS},
			Annotations: map[string]string{annotationKeyArgoCDTrackingID: argo}}
		// Any Flux key present means managed, whatever its value.
		if GitOpsManager(obj) == "" {
			t.Fatalf("flux labels %q/%q present but not detected", fluxNS, fluxName)
		}
		_ = json.Valid([]byte(argo))
	})
}
