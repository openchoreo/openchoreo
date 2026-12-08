// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package services

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
)

func componentTypeSpec(targetPlane string) openchoreov1alpha1.ComponentTypeSpec {
	return openchoreov1alpha1.ComponentTypeSpec{
		WorkloadType: "deployment",
		Resources: []openchoreov1alpha1.ResourceTemplate{{
			ID:          "deployment",
			TargetPlane: targetPlane,
			Template:    &runtime.RawExtension{Raw: []byte(`{"apiVersion":"apps/v1","kind":"Deployment"}`)},
		}},
	}
}

func traitSpecWithTargetPlane(targetPlane string) openchoreov1alpha1.TraitSpec {
	return openchoreov1alpha1.TraitSpec{
		Creates: []openchoreov1alpha1.TraitCreate{{
			TargetPlane: targetPlane,
			Template:    &runtime.RawExtension{Raw: []byte(`{"apiVersion":"v1","kind":"Service"}`)},
		}},
	}
}

func TestDefaultedJSONEqual(t *testing.T) {
	tests := []struct {
		name   string
		a, b   any
		schema TypeSpecSchema
		want   bool
	}{
		{
			name:   "component type: omitted targetPlane equals live default",
			a:      componentTypeSpec(""),
			b:      componentTypeSpec(openchoreov1alpha1.TargetPlaneDataPlane),
			schema: ComponentTypeSpecSchema,
			want:   true,
		},
		{
			name:   "component type: differing nested scalar is not masked by defaulting",
			a:      componentTypeSpec(openchoreov1alpha1.TargetPlaneObservabilityPlane),
			b:      componentTypeSpec(openchoreov1alpha1.TargetPlaneDataPlane),
			schema: ComponentTypeSpecSchema,
			want:   false,
		},
		{
			name:   "cluster component type schema loads and defaults",
			a:      componentTypeSpec(""),
			b:      componentTypeSpec(openchoreov1alpha1.TargetPlaneDataPlane),
			schema: ClusterComponentTypeSpecSchema,
			want:   true,
		},
		{
			name:   "trait: omitted targetPlane equals live default",
			a:      traitSpecWithTargetPlane(""),
			b:      traitSpecWithTargetPlane(openchoreov1alpha1.TargetPlaneDataPlane),
			schema: TraitSpecSchema,
			want:   true,
		},
		{
			name:   "cluster trait schema loads and defaults",
			a:      traitSpecWithTargetPlane(""),
			b:      traitSpecWithTargetPlane(openchoreov1alpha1.TargetPlaneDataPlane),
			schema: ClusterTraitSpecSchema,
			want:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DefaultedJSONEqual(tt.a, tt.b, tt.schema)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}
