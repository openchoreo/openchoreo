// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package component

import (
	"fmt"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/componentrelease"
)

func makeCTSnapshot() openritiv1alpha1.ComponentReleaseComponentType {
	return openritiv1alpha1.ComponentReleaseComponentType{
		Kind: openritiv1alpha1.ComponentTypeRefKindComponentType,
		Name: "deployment/test-type",
		Spec: openritiv1alpha1.ComponentTypeSpec{WorkloadType: "deployment"},
	}
}

func TestComputeReleaseHash(t *testing.T) {
	tests := []struct {
		name           string
		template       *ReleaseSpec
		collisionCount *int32
		expectSame     *ReleaseSpec // if set, should produce same hash
		expectDiff     *ReleaseSpec // if set, should produce different hash
	}{
		{
			name: "basic hash computation",
			template: &ReleaseSpec{
				ComponentType: makeCTSnapshot(),
				ComponentProfile: &openritiv1alpha1.ComponentProfile{
					Parameters: &runtime.RawExtension{Raw: []byte(`{"replicas": 3}`)},
				},
				Workload: openritiv1alpha1.WorkloadTemplateSpec{
					Container: openritiv1alpha1.Container{
						Image: "nginx:1.21",
					},
				},
			},
		},
		{
			name: "same template produces same hash",
			template: &ReleaseSpec{
				ComponentType: makeCTSnapshot(),
				ComponentProfile: &openritiv1alpha1.ComponentProfile{
					Parameters: &runtime.RawExtension{Raw: []byte(`{"replicas": 3}`)},
				},
				Workload: openritiv1alpha1.WorkloadTemplateSpec{
					Container: openritiv1alpha1.Container{
						Image: "nginx:1.21",
					},
				},
			},
			expectSame: &ReleaseSpec{
				ComponentType: makeCTSnapshot(),
				ComponentProfile: &openritiv1alpha1.ComponentProfile{
					Parameters: &runtime.RawExtension{Raw: []byte(`{"replicas": 3}`)},
				},
				Workload: openritiv1alpha1.WorkloadTemplateSpec{
					Container: openritiv1alpha1.Container{
						Image: "nginx:1.21",
					},
				},
			},
		},
		{
			name: "different workload image produces different hash",
			template: &ReleaseSpec{
				ComponentType: makeCTSnapshot(),
				ComponentProfile: &openritiv1alpha1.ComponentProfile{
					Parameters: &runtime.RawExtension{Raw: []byte(`{"replicas": 3}`)},
				},
				Workload: openritiv1alpha1.WorkloadTemplateSpec{
					Container: openritiv1alpha1.Container{
						Image: "nginx:1.21",
					},
				},
			},
			expectDiff: &ReleaseSpec{
				ComponentType: makeCTSnapshot(),
				ComponentProfile: &openritiv1alpha1.ComponentProfile{
					Parameters: &runtime.RawExtension{Raw: []byte(`{"replicas": 3}`)},
				},
				Workload: openritiv1alpha1.WorkloadTemplateSpec{
					Container: openritiv1alpha1.Container{
						Image: "nginx:1.22", // Different image version
					},
				},
			},
		},
		{
			name: "collision count changes hash",
			template: &ReleaseSpec{
				ComponentType: makeCTSnapshot(),
				Workload: openritiv1alpha1.WorkloadTemplateSpec{
					Container: openritiv1alpha1.Container{
						Image: "nginx:1.21",
					},
				},
			},
			collisionCount: func() *int32 { v := int32(1); return &v }(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hash1 := ComputeReleaseHash(tt.template, tt.collisionCount)

			// Verify hash is not empty
			if hash1 == "" {
				t.Errorf("ComputeReleaseHash() returned empty hash")
			}

			// Verify hash is consistent (computing twice gives same result)
			hash2 := ComputeReleaseHash(tt.template, tt.collisionCount)
			if hash1 != hash2 {
				t.Errorf("ComputeReleaseHash() not consistent: %s != %s", hash1, hash2)
			}

			// Test expectSame
			if tt.expectSame != nil {
				hashSame := ComputeReleaseHash(tt.expectSame, tt.collisionCount)
				if hash1 != hashSame {
					t.Errorf("Expected same hash for identical templates, got %s != %s", hash1, hashSame)
				}
			}

			// Test expectDiff
			if tt.expectDiff != nil {
				hashDiff := ComputeReleaseHash(tt.expectDiff, tt.collisionCount)
				if hash1 == hashDiff {
					t.Errorf("Expected different hash for different templates, got %s == %s", hash1, hashDiff)
				}
			}
		})
	}
}

func TestComputeReleaseHashWithCollision(t *testing.T) {
	template := &ReleaseSpec{
		ComponentType: makeCTSnapshot(),
		Workload: openritiv1alpha1.WorkloadTemplateSpec{
			Container: openritiv1alpha1.Container{
				Image: "nginx:1.21",
			},
		},
	}

	// Hash without collision count
	hashNoCollision := ComputeReleaseHash(template, nil)

	// Hash with collision count = 0
	collisionZero := int32(0)
	hashCollisionZero := ComputeReleaseHash(template, &collisionZero)

	// Hash with collision count = 1
	collisionOne := int32(1)
	hashCollisionOne := ComputeReleaseHash(template, &collisionOne)

	// These should all be different due to collision count
	if hashNoCollision == hashCollisionZero {
		t.Errorf("Hash with nil collision count should differ from collision count 0")
	}

	if hashCollisionZero == hashCollisionOne {
		t.Errorf("Hash with collision count 0 should differ from collision count 1")
	}

	if hashNoCollision == hashCollisionOne {
		t.Errorf("Hash with nil collision count should differ from collision count 1")
	}
}

func TestEqualReleaseTemplate(t *testing.T) {
	template1 := &ReleaseSpec{
		ComponentType: makeCTSnapshot(),
		Workload: openritiv1alpha1.WorkloadTemplateSpec{
			Container: openritiv1alpha1.Container{
				Image: "nginx:1.21",
			},
		},
	}

	template2 := &ReleaseSpec{
		ComponentType: makeCTSnapshot(),
		Workload: openritiv1alpha1.WorkloadTemplateSpec{
			Container: openritiv1alpha1.Container{
				Image: "nginx:1.21",
			},
		},
	}

	template3 := &ReleaseSpec{
		ComponentType: makeCTSnapshot(),
		Workload: openritiv1alpha1.WorkloadTemplateSpec{
			Container: openritiv1alpha1.Container{
				Image: "nginx:1.22", // Different image
			},
		},
	}

	tests := []struct {
		name     string
		lhs      *ReleaseSpec
		rhs      *ReleaseSpec
		expected bool
	}{
		{
			name:     "identical templates are equal",
			lhs:      template1,
			rhs:      template2,
			expected: true,
		},
		{
			name:     "different templates are not equal",
			lhs:      template1,
			rhs:      template3,
			expected: false,
		},
		{
			name:     "both nil are equal",
			lhs:      nil,
			rhs:      nil,
			expected: true,
		},
		{
			name:     "one nil are not equal",
			lhs:      template1,
			rhs:      nil,
			expected: false,
		},
		{
			name:     "nil and non-nil are not equal (reversed)",
			lhs:      nil,
			rhs:      template1,
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := EqualReleaseTemplate(tt.lhs, tt.rhs)
			if result != tt.expected {
				t.Errorf("EqualReleaseTemplate() = %v, want %v", result, tt.expected)
			}
		})
	}
}

// TestHashOutputExamples demonstrates actual hash output from the FNV-1a algorithm.
// This test always passes and is used to show sample hashes.
func TestHashOutputExamples(t *testing.T) {
	examples := []struct {
		name     string
		template *ReleaseSpec
	}{
		{
			name: "simple deployment",
			template: &ReleaseSpec{
				ComponentType: makeCTSnapshot(),
				Workload: openritiv1alpha1.WorkloadTemplateSpec{
					Container: openritiv1alpha1.Container{
						Image: "nginx:1.21",
					},
				},
			},
		},
		{
			name: "deployment with parameters",
			template: &ReleaseSpec{
				ComponentType: makeCTSnapshot(),
				ComponentProfile: &openritiv1alpha1.ComponentProfile{
					Parameters: &runtime.RawExtension{Raw: []byte(`{"replicas": 3, "port": 8080}`)},
				},
				Workload: openritiv1alpha1.WorkloadTemplateSpec{
					Container: openritiv1alpha1.Container{
						Image: "nginx:1.21",
					},
				},
			},
		},
		{
			name: "different image version",
			template: &ReleaseSpec{
				ComponentType: makeCTSnapshot(),
				Workload: openritiv1alpha1.WorkloadTemplateSpec{
					Container: openritiv1alpha1.Container{
						Image: "nginx:1.22", // Different version
					},
				},
			},
		},
	}

	fmt.Println("\n=== Sample ComponentRelease Hashes (FNV-1a) ===")
	for _, ex := range examples {
		hash := ComputeReleaseHash(ex.template, nil)
		fmt.Printf("%-30s → %s\n", ex.name, hash)

		// Also show with collision count
		collisionOne := int32(1)
		hashWithCollision := ComputeReleaseHash(ex.template, &collisionOne)
		fmt.Printf("%-30s → %s (with collision count 1)\n", ex.name, hashWithCollision)
	}
	fmt.Println("===============================================")
}

// buildSpecForTest builds a ComponentReleaseSpec via componentrelease.BuildSpec with a
// minimal valid input carrying the given traits map. Lives here (not the builder package)
// because the hash helpers below are in this package and importing them there would cycle.
func buildSpecForTest(t *testing.T, traits map[string]openritiv1alpha1.TraitSpec) *openritiv1alpha1.ComponentReleaseSpec {
	t.Helper()
	out, err := componentrelease.BuildSpec(componentrelease.BuildInput{
		Component: &openritiv1alpha1.Component{
			ObjectMeta: metav1.ObjectMeta{Name: "comp"},
			Spec:       openritiv1alpha1.ComponentSpec{Owner: openritiv1alpha1.ComponentOwner{ProjectName: "proj"}},
		},
		ComponentType: makeCTSnapshot(),
		Traits:        traits,
		Workload: &openritiv1alpha1.WorkloadTemplateSpec{
			Container: openritiv1alpha1.Container{Image: "nginx:1.21"},
		},
	})
	if err != nil {
		t.Fatalf("BuildSpec failed: %v", err)
	}
	return out
}

// hashOf mirrors the component controller: derive a ReleaseSpec then compute its hash.
func hashOf(t *testing.T, spec *openritiv1alpha1.ComponentReleaseSpec) string {
	t.Helper()
	return ComputeReleaseHash(ReleaseSpecFromComponentReleaseSpec(spec), nil)
}

func TestReleaseHash_ChangesWithPostRenderValidations(t *testing.T) {
	base := buildSpecForTest(t, map[string]openritiv1alpha1.TraitSpec{"t1": {}})
	withPRV := buildSpecForTest(t, map[string]openritiv1alpha1.TraitSpec{
		"t1": {PostRenderValidations: []openritiv1alpha1.PostRenderValidation{{
			Target:  openritiv1alpha1.PostRenderTarget{PatchTarget: openritiv1alpha1.PatchTarget{Group: "apps", Version: "v1", Kind: "Deployment"}},
			Rule:    "${resource.spec.replicas == 1}",
			Message: "m",
		}}},
	})
	if hashOf(t, base) == hashOf(t, withPRV) {
		t.Fatalf("expected release hash to change when a trait gains postRenderValidations")
	}
}

// buildSpecWithComponentType builds a release spec from a ComponentType snapshot, so tests can
// vary the ComponentType's own fields (not just traits).
func buildSpecWithComponentType(t *testing.T, ct openritiv1alpha1.ComponentReleaseComponentType) *openritiv1alpha1.ComponentReleaseSpec {
	t.Helper()
	out, err := componentrelease.BuildSpec(componentrelease.BuildInput{
		Component: &openritiv1alpha1.Component{
			ObjectMeta: metav1.ObjectMeta{Name: "comp"},
			Spec:       openritiv1alpha1.ComponentSpec{Owner: openritiv1alpha1.ComponentOwner{ProjectName: "proj"}},
		},
		ComponentType: ct,
		Workload: &openritiv1alpha1.WorkloadTemplateSpec{
			Container: openritiv1alpha1.Container{Image: "nginx:1.21"},
		},
	})
	if err != nil {
		t.Fatalf("BuildSpec failed: %v", err)
	}
	return out
}

func TestReleaseHash_ChangesWithComponentTypePostRenderValidations(t *testing.T) {
	base := buildSpecWithComponentType(t, makeCTSnapshot())
	withPRV := makeCTSnapshot()
	withPRV.Spec.PostRenderValidations = []openritiv1alpha1.PostRenderValidation{{
		Target:  openritiv1alpha1.PostRenderTarget{PatchTarget: openritiv1alpha1.PatchTarget{Group: "apps", Version: "v1", Kind: "Deployment"}},
		Rule:    "${resource.spec.replicas == 1}",
		Message: "m",
	}}
	if hashOf(t, base) == hashOf(t, buildSpecWithComponentType(t, withPRV)) {
		t.Fatalf("expected release hash to change when the ComponentType gains postRenderValidations")
	}
}

func TestReleaseHash_DependencyWithoutReleaseLineKeepsItsHash(t *testing.T) {
	withDependency := func(line string) *ReleaseSpec {
		return &ReleaseSpec{
			ComponentType: makeCTSnapshot(),
			Workload: openritiv1alpha1.WorkloadTemplateSpec{
				Container: openritiv1alpha1.Container{Image: "nginx:1.21"},
				Dependencies: &openritiv1alpha1.WorkloadDependencies{
					Endpoints: []openritiv1alpha1.WorkloadConnection{{
						Project: "shop", Component: "orders", ReleaseLine: line, Name: "http", Visibility: "project",
						EnvBindings: openritiv1alpha1.ConnectionEnvBindings{Address: "ORDERS_URL"},
					}},
				},
			},
		}
	}

	// The hash the same spec had before dependencies could name a release line.
	if got := ComputeReleaseHash(withDependency(""), nil); got != "659fb654f6" {
		t.Fatalf("release hash of a dependency without a release line = %s, want 659fb654f6", got)
	}
	if ComputeReleaseHash(withDependency("next"), nil) == ComputeReleaseHash(withDependency(""), nil) {
		t.Fatalf("expected a dependency on a release line to change the release hash")
	}
}

func TestReleaseHash_EndpointWithoutNewFieldsKeepsItsHash(t *testing.T) {
	withEndpoint := func(protocol openritiv1alpha1.EndpointProtocol) *ReleaseSpec {
		return &ReleaseSpec{
			ComponentType: makeCTSnapshot(),
			Workload: openritiv1alpha1.WorkloadTemplateSpec{
				Container: openritiv1alpha1.Container{Image: "nginx:1.21"},
				Endpoints: map[string]openritiv1alpha1.WorkloadEndpoint{
					"http": {
						Protocol:   protocol,
						Type:       openritiv1alpha1.EndpointProtocolHTTP,
						Port:       8080,
						Visibility: []openritiv1alpha1.EndpointVisibility{openritiv1alpha1.EndpointVisibilityExternal},
					},
				},
			},
		}
	}

	// The hash the same spec had before allowedEndpoints, the endpoint protocol field and the
	// EndpointType to EndpointProtocol rename.
	if got := ComputeReleaseHash(withEndpoint(""), nil); got != "6cbcd9dfb" {
		t.Fatalf("release hash of an endpoint without the new fields = %s, want 6cbcd9dfb", got)
	}
	if ComputeReleaseHash(withEndpoint(openritiv1alpha1.EndpointProtocolHTTP), nil) ==
		ComputeReleaseHash(withEndpoint(""), nil) {
		t.Fatalf("expected setting an endpoint protocol to change the release hash")
	}

	withAllowedEndpoints := withEndpoint("")
	withAllowedEndpoints.ComponentType.Spec.AllowedEndpoints = []openritiv1alpha1.AllowedEndpointType{{
		Protocols: []openritiv1alpha1.EndpointProtocol{openritiv1alpha1.EndpointProtocolHTTP},
	}}
	if ComputeReleaseHash(withAllowedEndpoints, nil) == ComputeReleaseHash(withEndpoint(""), nil) {
		t.Fatalf("expected the ComponentType gaining allowedEndpoints to change the release hash")
	}
}
