// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package revision

import (
	"testing"

	"github.com/stretchr/testify/assert"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
)

func TestMoreRecentlyActive(t *testing.T) {
	rev := func(generation string) *openchoreov1alpha1.ReleaseBindingRevision {
		r := &openchoreov1alpha1.ReleaseBindingRevision{}
		if generation != "" {
			r.ObjectMeta = metav1.ObjectMeta{Annotations: map[string]string{AnnotationKeyBindingGeneration: generation}}
		}
		return r
	}
	tests := []struct {
		name        string
		a           *openchoreov1alpha1.ReleaseBindingRevision
		aNumber     int64
		b           *openchoreov1alpha1.ReleaseBindingRevision
		bNumber     int64
		aMoreRecent bool
	}{
		{"later generation wins over a higher number", rev("7"), 2, rev("4"), 5, true},
		{"earlier generation loses to a lower number", rev("4"), 5, rev("7"), 2, false},
		{"same generation: higher number wins", rev("6"), 5, rev("6"), 3, true},
		{"same generation: lower number loses", rev("6"), 3, rev("6"), 5, false},
		{"same revision is not more recent than itself", rev("6"), 3, rev("6"), 3, false},
		{"both without the annotation: higher number wins", rev(""), 4, rev(""), 2, true},
		{"both without the annotation: lower number loses", rev(""), 2, rev(""), 4, false},
		{"a recorded generation wins over a missing one", rev("1"), 1, rev(""), 9, true},
		{"an unparsable generation counts as missing", rev("x"), 9, rev("1"), 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.aMoreRecent, MoreRecentlyActive(tt.a, tt.aNumber, tt.b, tt.bNumber))
		})
	}
}
