// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package resourcepipeline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"

	"github.com/openriti-platform/openriti/api/v1alpha1"
)

// loadValkeySampleSpec reads the getting-started valkey ClusterResourceType sample.
func loadValkeySampleSpec(t *testing.T) v1alpha1.ResourceTypeSpec {
	t.Helper()
	return loadSampleSpec(t, "valkey.yaml")
}

// loadSampleSpec reads a getting-started ClusterResourceType sample and returns
// its Spec as a ResourceTypeSpec. ClusterResourceTypeSpec and ResourceTypeSpec
// are structurally identical (see api/v1alpha1/clusterresourcetype_types.go),
// so a JSON round-trip is a faithful conversion for exercising the sample
// through this package's ResourceType-shaped RenderInput.
func loadSampleSpec(t *testing.T, file string) v1alpha1.ResourceTypeSpec {
	t.Helper()

	path := filepath.Join("..", "..", "..", "samples", "getting-started", "cluster-resource-types", file)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)

	var crt v1alpha1.ClusterResourceType
	require.NoError(t, yaml.Unmarshal(raw, &crt))

	b, err := json.Marshal(crt.Spec)
	require.NoError(t, err)

	var spec v1alpha1.ResourceTypeSpec
	require.NoError(t, json.Unmarshal(b, &spec))
	return spec
}

// TestValkeySample_RendersWithoutGateway is a regression test for a
// getting-started sample bug: the valkey ClusterResourceType references the
// top-level ${gateway.*} alias directly. When a DataPlane has no gateway
// configured (spec.gateway: {}), Environment.Gateway is nil; previously
// buildBaseContext passed that nil straight through, so the "gateway" key
// was entirely absent from the CEL context (it's an omitempty pointer) and
// the "gateway" CEL variable was never declared -- any expression mentioning
// it failed to *compile*, regardless of which branch would actually run,
// since adminEnabled=false only short-circuits at evaluation time, after CEL
// has already type-checked the whole expression. buildBaseContext (see
// pipeline.go) now substitutes an empty &GatewayData{} so "gateway" is
// always declared and has(gateway.ingress...) safely evaluates to false.
// This test reproduces the no-gateway scenario (both DataPlane and
// Environment left zero-valued) and asserts the sample renders cleanly with
// the admin resources skipped.
func TestValkeySample_RendersWithoutGateway(t *testing.T) {
	spec := loadValkeySampleSpec(t)

	// DataPlane and Environment are left zero-valued: no gateway configured
	// anywhere, matching "spec.gateway: {}" from the issue.
	input := makeRenderInput(spec)

	got, err := NewPipeline().RenderManifests(t.Context(), input)
	require.NoError(t, err, "rendering must not fail with a CEL compile error when no gateway is configured")

	gotIDs := make([]string, 0, len(got.Entries))
	for _, e := range got.Entries {
		gotIDs = append(gotIDs, e.ID)
	}
	require.ElementsMatch(t, []string{"password-generator", "creds", "service", "statefulset"}, gotIDs,
		"admin-* resources must be excluded when adminEnabled defaults to false")

	resolved, err := NewPipeline().ResolveOutputs(t.Context(), input, nil)
	require.NoError(t, err)

	outputs := make(map[string]any, len(resolved))
	for _, ro := range resolved {
		outputs[ro.Name] = ro.Value
	}
	require.Equal(t, "disabled", outputs["adminURL"], "adminURL must resolve to disabled, not error out, when adminEnabled is false")
}

// TestSamples_RenderWithEgressOnlyEnvironment covers an Environment that sets
// only an egress gateway while the DataPlane has an ingress. The environment
// gateway replaces the dataplane one as a whole, so there is no
// gateway.ingress at all. With adminEnabled=true the samples' admin guards must
// skip the admin resources instead of failing on the missing ingress key.
func TestSamples_RenderWithEgressOnlyEnvironment(t *testing.T) {
	dp := &v1alpha1.DataPlane{
		Spec: v1alpha1.DataPlaneSpec{
			Gateway: v1alpha1.GatewaySpec{
				Ingress: &v1alpha1.GatewayNetworkSpec{
					External: &v1alpha1.GatewayEndpointSpec{
						Name:      "dp-ingress",
						Namespace: "gateway",
						HTTPS:     &v1alpha1.GatewayListenerSpec{Port: 443, Host: "ingress.dp.example.com"},
					},
				},
			},
		},
	}
	env := &v1alpha1.Environment{
		Spec: v1alpha1.EnvironmentSpec{
			Gateway: v1alpha1.GatewaySpec{
				Egress: &v1alpha1.GatewayNetworkSpec{
					External: &v1alpha1.GatewayEndpointSpec{
						Name:      "env-egress",
						Namespace: "gateway",
						HTTPS:     &v1alpha1.GatewayListenerSpec{Port: 443, Host: "egress.dev.example.com"},
					},
				},
			},
		},
	}

	for _, file := range []string{"valkey.yaml", "postgres.yaml", "nats.yaml"} {
		t.Run(file, func(t *testing.T) {
			input := makeRenderInput(loadSampleSpec(t, file))
			input.DataPlane = BuildDataPlaneContext(dp)
			input.Environment = BuildEnvironmentContext(env, dp)
			setEnvConfigs(t, input, map[string]any{"adminEnabled": true})

			got, err := NewPipeline().RenderManifests(t.Context(), input)
			require.NoError(t, err)
			for _, e := range got.Entries {
				require.NotContains(t, e.ID, "admin", "admin resources need an ingress gateway")
			}

			resolved, err := NewPipeline().ResolveOutputs(t.Context(), input, nil)
			require.NoError(t, err)
			for _, ro := range resolved {
				if ro.Name == "adminURL" {
					require.Equal(t, "no-gateway-configured", ro.Value)
				}
			}
		})
	}
}

// TestSamples_SkipAdminWithoutHTTPListener covers an external ingress endpoint
// that has neither an http nor an https listener. There is no admin URL to
// build, so the admin resources must not render either.
func TestSamples_SkipAdminWithoutHTTPListener(t *testing.T) {
	dp := &v1alpha1.DataPlane{
		Spec: v1alpha1.DataPlaneSpec{
			Gateway: v1alpha1.GatewaySpec{
				Ingress: &v1alpha1.GatewayNetworkSpec{
					External: &v1alpha1.GatewayEndpointSpec{
						Name:      "dp-ingress",
						Namespace: "gateway",
					},
				},
			},
		},
	}

	for _, file := range []string{"valkey.yaml", "postgres.yaml", "nats.yaml"} {
		t.Run(file, func(t *testing.T) {
			input := makeRenderInput(loadSampleSpec(t, file))
			input.DataPlane = BuildDataPlaneContext(dp)
			input.Environment = BuildEnvironmentContext(&v1alpha1.Environment{}, dp)
			setEnvConfigs(t, input, map[string]any{"adminEnabled": true})

			got, err := NewPipeline().RenderManifests(t.Context(), input)
			require.NoError(t, err)
			for _, e := range got.Entries {
				require.NotContains(t, e.ID, "admin", "admin resources need an http or https listener")
			}

			resolved, err := NewPipeline().ResolveOutputs(t.Context(), input, nil)
			require.NoError(t, err)
			for _, ro := range resolved {
				if ro.Name == "adminURL" {
					require.Equal(t, "no-gateway-configured", ro.Value)
				}
			}
		})
	}
}
