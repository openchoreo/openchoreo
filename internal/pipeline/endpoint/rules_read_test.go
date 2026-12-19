// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package endpointpipeline

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/yaml"

	"github.com/openriti-platform/openriti/api/v1alpha1"
)

func typeWith(res v1alpha1.ResourceTemplate) *v1alpha1.EndpointTypeSpec {
	return &v1alpha1.EndpointTypeSpec{Resources: []v1alpha1.ResourceTemplate{res}}
}

func templated(t *testing.T, doc string) *runtime.RawExtension {
	t.Helper()
	raw, err := yaml.YAMLToJSON([]byte(doc))
	require.NoError(t, err)
	return &runtime.RawExtension{Raw: raw}
}

func TestReadsRules(t *testing.T) {
	tests := []struct {
		name string
		res  v1alpha1.ResourceTemplate
		want bool
	}{
		{
			name: "a template value",
			res:  v1alpha1.ResourceTemplate{ID: "route", Template: templated(t, "spec:\n  rules: ${rules.map(r, r.name)}\n")},
			want: true,
		},
		{
			name: "a template key",
			res:  v1alpha1.ResourceTemplate{ID: "route", Template: templated(t, "spec:\n  ${rules[0].name}: x\n")},
			want: true,
		},
		{
			name: "includeWhen",
			res:  v1alpha1.ResourceTemplate{ID: "route", IncludeWhen: "${size(rules) > 1}", Template: templated(t, "kind: X\n")},
			want: true,
		},
		{
			name: "forEach",
			res:  v1alpha1.ResourceTemplate{ID: "route", ForEach: "${rules}", Var: "rule", Template: templated(t, "kind: X\n")},
			want: true,
		},
		{
			name: "only backends, under a rules key",
			res:  v1alpha1.ResourceTemplate{ID: "route", Template: templated(t, "spec:\n  rules:\n  - backendRefs: ${backends.map(b, b.serviceName)}\n")},
			want: false,
		},
		{
			name: "a field named rules on another variable",
			res:  v1alpha1.ResourceTemplate{ID: "route", Template: templated(t, "spec: ${parameters.rules}\n")},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ReadsRules(typeWith(tt.res)))
		})
	}
}

func TestReadsRules_SampleTypes(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(progressiveTypesDir, "*.yaml"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, f := range files {
		assert.True(t, ReadsRules(loadProgressiveType(t, filepath.Base(f))), f)
	}

	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "config", "samples", "openriti_v1alpha1_clusterendpointtype.yaml"))
	require.NoError(t, err)
	var cet v1alpha1.ClusterEndpointType
	require.NoError(t, yaml.Unmarshal(raw, &cet))
	spec := v1alpha1.EndpointTypeSpec(cet.Spec)
	assert.False(t, ReadsRules(&spec), "the config sample maps backends alone")
}
