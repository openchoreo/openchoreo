// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package resourcepipeline

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// TestSamples_PodsCarryPlatformLabels checks that the pods of each getting-started
// ClusterResourceType carry the platform labels, which the observability modules use to find
// a Resource's logs, events and metrics, and still match their workload's selector.
func TestSamples_PodsCarryPlatformLabels(t *testing.T) {
	externalGateway := &GatewayData{
		Ingress: &GatewayNetworkData{
			External: &GatewayEndpointData{
				Name:      "gateway",
				Namespace: "openchoreo-system",
				HTTPS:     &GatewayListenerData{ListenerName: "https", Port: 443, Host: "*.dev.example.com"},
			},
		},
	}
	// The labels the ResourceReleaseBinding controller passes as ${metadata.labels}.
	platformLabels := map[string]string{
		"openchoreo.dev/namespace":       "cp-acme",
		"openchoreo.dev/project":         "analytics",
		"openchoreo.dev/project-uid":     "proj-uid",
		"openchoreo.dev/resource":        "analytics-shared-db",
		"openchoreo.dev/resource-uid":    "res-uid",
		"openchoreo.dev/environment":     "dev",
		"openchoreo.dev/environment-uid": "env-uid",
	}

	// Each sample's pod templates, counting the admin UI.
	samples := []struct {
		file string
		pods int
	}{
		{file: "nats.yaml", pods: 1},
		{file: "postgres.yaml", pods: 2},
		{file: "valkey.yaml", pods: 2},
	}
	for _, sample := range samples {
		t.Run(sample.file, func(t *testing.T) {
			input := makeRenderInput(loadSampleSpec(t, sample.file))
			input.Metadata.Labels = platformLabels
			// The admin UI renders only with adminEnabled and an external gateway.
			setEnvConfigs(t, input, map[string]any{"adminEnabled": true})
			input.Environment = EnvironmentContext{Gateway: externalGateway}

			got, err := NewPipeline().RenderManifests(t.Context(), input)
			require.NoError(t, err)

			pods := 0
			for _, e := range got.Entries {
				podLabels, found, err := unstructured.NestedStringMap(e.Object, "spec", "template", "metadata", "labels")
				require.NoError(t, err, e.ID)
				if !found {
					continue
				}
				pods++
				for k, v := range platformLabels {
					require.Equal(t, v, podLabels[k], "%s: pod label %s", e.ID, k)
				}
				selector, _, err := unstructured.NestedStringMap(e.Object, "spec", "selector", "matchLabels")
				require.NoError(t, err, e.ID)
				require.NotEmpty(t, selector, e.ID)
				for k, v := range selector {
					require.Equal(t, v, podLabels[k], "%s: the pods must match the selector on %s", e.ID, k)
				}
			}
			require.Equal(t, sample.pods, pods, "pod templates rendered")
		})
	}
}
