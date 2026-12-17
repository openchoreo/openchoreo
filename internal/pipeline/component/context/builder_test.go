// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package context

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"sigs.k8s.io/yaml"

	"github.com/openriti-platform/openriti/api/v1alpha1"
)

func TestBuildComponentContext(t *testing.T) {
	tests := []struct {
		name               string
		componentYAML      string
		componentTypeYAML  string
		envSettingsYAML    string
		workloadYAML       string
		environment        string
		additionalMetadata map[string]string
		want               map[string]any
		wantErr            bool
	}{
		{
			name: "basic component with parameters",
			componentYAML: `
apiVersion: openriti.dev/v1alpha1
kind: Component
metadata:
  name: test-component
  namespace: default
spec:
  type: service
  parameters:
    replicas: 3
    image: myapp:v1
`,
			componentTypeYAML: `
apiVersion: openriti.dev/v1alpha1
kind: ComponentType
metadata:
  name: service
spec:
  parameters:
    openAPIV3Schema:
      type: object
      properties:
        replicas:
          type: integer
          default: 1
        image:
          type: string
`,
			envSettingsYAML: `
apiVersion: openriti.dev/v1alpha1
kind: ReleaseBinding
metadata:
  name: test-binding
`,
			environment: "dev",
			want: map[string]any{
				"parameters": map[string]any{
					"replicas": float64(3), // JSON numbers are float64
					"image":    "myapp:v1",
				},
				"environmentConfigs": map[string]any{}, // No environmentConfigs schema defined
				"dataplane":          map[string]any{},
				"environment":        map[string]any{},
				"metadata": map[string]any{
					"name":               "test-component-dev-12345678",
					"namespace":          "test-namespace",
					"componentName":      "test-component",
					"componentUID":       "a1b2c3d4-5678-90ab-cdef-1234567890ab",
					"componentNamespace": "test-namespace",
					"releaseLineName":    "",
					"componentLineName":  "test-component",
					"projectName":        "test-project",
					"projectUID":         "b2c3d4e5-6789-01bc-def0-234567890abc",
					"dataPlaneName":      "test-dataplane",
					"dataPlaneUID":       "c3d4e5f6-7890-12cd-ef01-34567890abcd",
					"environmentName":    "dev",
					"environmentUID":     "d4e5f6a7-8901-23de-f012-4567890abcde",
					"labels":             map[string]any{},
					"annotations":        map[string]any{},
					"podSelectors": map[string]any{
						"openriti.dev/component-uid": "a1b2c3d4-5678-90ab-cdef-1234567890ab",
					},
				},
				"workload": map[string]any{
					"container": map[string]any{},
					"endpoints": map[string]any{},
				},
				"configurations": map[string]any{
					"configs": map[string]any{
						"envs":  []any{},
						"files": []any{},
					},
					"secrets": map[string]any{
						"envs":  []any{},
						"files": []any{},
					},
				},
				"dependencies": map[string]any{
					"items":        []any{},
					"resources":    []any{},
					"envVars":      []any{},
					"volumeMounts": []any{},
					"volumes":      []any{},
				},
			},
			wantErr: false,
		},
		{
			name: "component with environment overrides",
			componentYAML: `
apiVersion: openriti.dev/v1alpha1
kind: Component
metadata:
  name: test-component
spec:
  type: service
  parameters:
    replicas: 3
    cpu: "100m"
`,
			componentTypeYAML: `
apiVersion: openriti.dev/v1alpha1
kind: ComponentType
metadata:
  name: service
spec:
  parameters:
    openAPIV3Schema:
      type: object
      properties:
        cpu:
          type: string
          default: 100m
  environmentConfigs:
    openAPIV3Schema:
      type: object
      properties:
        replicas:
          type: integer
          default: 1
`,
			envSettingsYAML: `
apiVersion: openriti.dev/v1alpha1
kind: ReleaseBinding
metadata:
  name: test-component-prod
spec:
  componentTypeEnvironmentConfigs:
    replicas: 5
`,
			environment: "prod",
			want: map[string]any{
				"parameters": map[string]any{
					"cpu": "100m", // From Component.Spec.Parameters
					// "replicas" is not declared in the parameters schema (it belongs to
					// environmentConfigs), but rendering no longer prunes unknown values, so the
					// extra parameter flows through inertly.
					"replicas": float64(3),
				},
				"environmentConfigs": map[string]any{
					"replicas": float64(5), // From ReleaseBinding.Spec.ComponentTypeEnvironmentConfigs
				},
				"dataplane":   map[string]any{},
				"environment": map[string]any{},
				"metadata": map[string]any{
					"name":               "test-component-dev-12345678",
					"namespace":          "test-namespace",
					"componentName":      "test-component",
					"componentUID":       "a1b2c3d4-5678-90ab-cdef-1234567890ab",
					"componentNamespace": "test-namespace",
					"releaseLineName":    "",
					"componentLineName":  "test-component",
					"projectName":        "test-project",
					"projectUID":         "b2c3d4e5-6789-01bc-def0-234567890abc",
					"dataPlaneName":      "test-dataplane",
					"dataPlaneUID":       "c3d4e5f6-7890-12cd-ef01-34567890abcd",
					"environmentName":    "prod",
					"environmentUID":     "d4e5f6a7-8901-23de-f012-4567890abcde",
					"labels":             map[string]any{},
					"annotations":        map[string]any{},
					"podSelectors": map[string]any{
						"openriti.dev/component-uid": "a1b2c3d4-5678-90ab-cdef-1234567890ab",
					},
				},
				"workload": map[string]any{
					"container": map[string]any{},
					"endpoints": map[string]any{},
				},
				"configurations": map[string]any{
					"configs": map[string]any{
						"envs":  []any{},
						"files": []any{},
					},
					"secrets": map[string]any{
						"envs":  []any{},
						"files": []any{},
					},
				},
				"dependencies": map[string]any{
					"items":        []any{},
					"resources":    []any{},
					"envVars":      []any{},
					"volumeMounts": []any{},
					"volumes":      []any{},
				},
			},
			wantErr: false,
		},
		{
			name: "component with workload",
			componentYAML: `
apiVersion: openriti.dev/v1alpha1
kind: Component
metadata:
  name: test-component
spec:
  type: service
  parameters: {}
`,
			componentTypeYAML: `
apiVersion: openriti.dev/v1alpha1
kind: ComponentType
metadata:
  name: service
spec:
  parameters:
    openAPIV3Schema: {}
`,
			workloadYAML: `
apiVersion: openriti.dev/v1alpha1
kind: Workload
metadata:
  name: test-workload
spec:
  container:
    image: myapp:latest
`,
			envSettingsYAML: `
apiVersion: openriti.dev/v1alpha1
kind: ReleaseBinding
metadata:
  name: test-binding
`,
			environment: "dev",
			want: map[string]any{
				"parameters":         map[string]any{},
				"environmentConfigs": map[string]any{}, // No environmentConfigs schema defined
				"workload": map[string]any{
					"container": map[string]any{
						"image": "myapp:latest",
					},
					"endpoints": map[string]any{},
				},
				"configurations": map[string]any{
					"configs": map[string]any{
						"envs":  []any{},
						"files": []any{},
					},
					"secrets": map[string]any{
						"envs":  []any{},
						"files": []any{},
					},
				},
				"dataplane":   map[string]any{},
				"environment": map[string]any{},
				"metadata": map[string]any{
					"name":               "test-component-dev-12345678",
					"namespace":          "test-namespace",
					"componentName":      "test-component",
					"componentUID":       "a1b2c3d4-5678-90ab-cdef-1234567890ab",
					"componentNamespace": "test-namespace",
					"releaseLineName":    "",
					"componentLineName":  "test-component",
					"projectName":        "test-project",
					"projectUID":         "b2c3d4e5-6789-01bc-def0-234567890abc",
					"dataPlaneName":      "test-dataplane",
					"dataPlaneUID":       "c3d4e5f6-7890-12cd-ef01-34567890abcd",
					"environmentName":    "dev",
					"environmentUID":     "d4e5f6a7-8901-23de-f012-4567890abcde",
					"labels":             map[string]any{},
					"annotations":        map[string]any{},
					"podSelectors": map[string]any{
						"openriti.dev/component-uid": "a1b2c3d4-5678-90ab-cdef-1234567890ab",
					},
				},
				"dependencies": map[string]any{
					"items":        []any{},
					"resources":    []any{},
					"envVars":      []any{},
					"volumeMounts": []any{},
					"volumes":      []any{},
				},
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Build input from YAML
			input := &ComponentContextInput{
				DataPlane: &v1alpha1.DataPlane{
					Spec: v1alpha1.DataPlaneSpec{},
				},
				Environment: &v1alpha1.Environment{
					Spec: v1alpha1.EnvironmentSpec{
						DataPlaneRef: &v1alpha1.DataPlaneRef{
							Kind: v1alpha1.DataPlaneRefKindDataPlane,
							Name: "test-dataplane",
						},
					},
				},
				Metadata: MetadataContext{
					Name:               "test-component-dev-12345678",
					Namespace:          "test-namespace",
					ComponentName:      "test-component",
					ComponentUID:       "a1b2c3d4-5678-90ab-cdef-1234567890ab",
					ComponentNamespace: "test-namespace",
					ProjectName:        "test-project",
					ProjectUID:         "b2c3d4e5-6789-01bc-def0-234567890abc",
					DataPlaneName:      "test-dataplane",
					DataPlaneUID:       "c3d4e5f6-7890-12cd-ef01-34567890abcd",
					EnvironmentName:    tt.environment,
					EnvironmentUID:     "d4e5f6a7-8901-23de-f012-4567890abcde",
					Labels: func() map[string]string {
						if tt.additionalMetadata == nil {
							return map[string]string{}
						}
						return tt.additionalMetadata
					}(),
					Annotations: map[string]string{},
					PodSelectors: map[string]string{
						"openriti.dev/component-uid": "a1b2c3d4-5678-90ab-cdef-1234567890ab",
					},
				},
			}

			// Parse component
			if tt.componentYAML != "" {
				comp := &v1alpha1.Component{}
				if err := yaml.Unmarshal([]byte(tt.componentYAML), comp); err != nil {
					t.Fatalf("Failed to parse component YAML: %v", err)
				}
				input.Component = comp
			}

			// Parse component type
			if tt.componentTypeYAML != "" {
				ct := &v1alpha1.ComponentType{}
				if err := yaml.Unmarshal([]byte(tt.componentTypeYAML), ct); err != nil {
					t.Fatalf("Failed to parse ComponentType YAML: %v", err)
				}
				input.ComponentType = ct
			}

			// Parse env settings
			if tt.envSettingsYAML != "" {
				settings := &v1alpha1.ReleaseBinding{}
				if err := yaml.Unmarshal([]byte(tt.envSettingsYAML), settings); err != nil {
					t.Fatalf("Failed to parse ReleaseBinding YAML: %v", err)
				}
				input.ReleaseBinding = settings
			}

			// Parse workload and compute workload data + configurations (like pipeline would do)
			var workload *v1alpha1.Workload
			if tt.workloadYAML != "" {
				workload = &v1alpha1.Workload{}
				if err := yaml.Unmarshal([]byte(tt.workloadYAML), workload); err != nil {
					t.Fatalf("Failed to parse Workload YAML: %v", err)
				}
			}
			input.WorkloadData = ExtractWorkloadData(workload)
			input.Configurations = ExtractConfigurationsFromWorkload(nil, workload)

			got, err := BuildComponentContext(input)
			if (err != nil) != tt.wantErr {
				t.Errorf("BuildComponentContext() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if tt.wantErr {
				return
			}

			gotMap := got.ToMap()
			if _, ok := gotMap["derived"]; !ok {
				t.Fatal("BuildComponentContext() result missing 'derived' key")
			}
			delete(gotMap, "derived")
			if diff := cmp.Diff(tt.want, gotMap); diff != "" {
				t.Errorf("BuildComponentContext() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestBuildTraitContext(t *testing.T) {
	tests := []struct {
		name               string
		traitYAML          string
		componentYAML      string
		instanceYAML       string
		envSettingsYAML    string
		environment        string
		additionalMetadata map[string]string
		want               map[string]any
		wantErr            bool
	}{
		{
			name: "basic trait with parameters",
			traitYAML: `
apiVersion: openriti.dev/v1alpha1
kind: Trait
metadata:
  name: mysql-trait
spec:
  parameters:
    openAPIV3Schema:
      type: object
      properties:
        database:
          type: string
`,
			componentYAML: `
apiVersion: openriti.dev/v1alpha1
kind: Component
metadata:
  name: test-component
spec:
  type: service
  traits:
    - name: mysql-trait
      instanceName: db-1
      parameters:
        database: mydb
`,
			instanceYAML: `
name: mysql-trait
instanceName: db-1
parameters:
  database: mydb
`,
			envSettingsYAML: `
apiVersion: openriti.dev/v1alpha1
kind: ReleaseBinding
metadata:
  name: test-binding
`,
			environment: "dev",
			want: map[string]any{
				"parameters": map[string]any{
					"database": "mydb",
				},
				"environmentConfigs": map[string]any{}, // No environmentConfigs schema defined
				"trait": map[string]any{
					"name":         "mysql-trait",
					"instanceName": "db-1",
				},
				"dataplane": map[string]any{
					"secretStore": "test-secret-store",
				},
				"environment": map[string]any{},
				"metadata": map[string]any{
					"name":               "test-component-dev-12345678",
					"namespace":          "test-namespace",
					"componentName":      "test-component",
					"componentUID":       "a1b2c3d4-5678-90ab-cdef-1234567890ab",
					"componentNamespace": "test-namespace",
					"releaseLineName":    "",
					"componentLineName":  "test-component",
					"projectName":        "test-project",
					"projectUID":         "b2c3d4e5-6789-01bc-def0-234567890abc",
					"dataPlaneName":      "test-dataplane",
					"dataPlaneUID":       "c3d4e5f6-7890-12cd-ef01-34567890abcd",
					"environmentName":    "dev",
					"environmentUID":     "d4e5f6a7-8901-23de-f012-4567890abcde",
					"labels":             map[string]any{},
					"annotations":        map[string]any{},
					"podSelectors": map[string]any{
						"openriti.dev/component-uid": "a1b2c3d4-5678-90ab-cdef-1234567890ab",
					},
				},
				"workload": map[string]any{
					"container": map[string]any{},
					"endpoints": map[string]any{},
				},
				"configurations": map[string]any{
					"configs": map[string]any{
						"envs":  []any{},
						"files": []any{},
					},
					"secrets": map[string]any{
						"envs":  []any{},
						"files": []any{},
					},
				},
				"dependencies": map[string]any{
					"items":        []any{},
					"resources":    []any{},
					"envVars":      []any{},
					"volumeMounts": []any{},
					"volumes":      []any{},
				},
			},
			wantErr: false,
		},
		{
			name: "trait with environment overrides",
			traitYAML: `
apiVersion: openriti.dev/v1alpha1
kind: Trait
metadata:
  name: mysql-trait
spec:
  parameters:
    openAPIV3Schema:
      type: object
      properties:
        database:
          type: string
  environmentConfigs:
    openAPIV3Schema:
      type: object
      properties:
        size:
          type: string
          default: small
`,
			componentYAML: `
apiVersion: openriti.dev/v1alpha1
kind: Component
metadata:
  name: test-component
spec:
  type: service
`,
			instanceYAML: `
name: mysql-trait
instanceName: db-1
parameters:
  database: mydb
  size: small
`,
			envSettingsYAML: `
apiVersion: openriti.dev/v1alpha1
kind: ReleaseBinding
metadata:
  name: test-component-prod
spec:
  traitEnvironmentConfigs:
    db-1:
      size: large
`,
			environment: "prod",
			want: map[string]any{
				"parameters": map[string]any{
					"database": "mydb",
					// "size" is not declared in the parameters schema (it belongs to
					// environmentConfigs), but rendering no longer prunes unknown values, so the
					// extra parameter flows through inertly.
					"size": "small",
				},
				"environmentConfigs": map[string]any{
					"size": "large", // From ReleaseBinding.Spec.TraitEnvironmentConfigs
				},
				"trait": map[string]any{
					"name":         "mysql-trait",
					"instanceName": "db-1",
				},
				"dataplane": map[string]any{
					"secretStore": "test-secret-store",
				},
				"environment": map[string]any{},
				"metadata": map[string]any{
					"name":               "test-component-dev-12345678",
					"namespace":          "test-namespace",
					"componentName":      "test-component",
					"componentUID":       "a1b2c3d4-5678-90ab-cdef-1234567890ab",
					"componentNamespace": "test-namespace",
					"releaseLineName":    "",
					"componentLineName":  "test-component",
					"projectName":        "test-project",
					"projectUID":         "b2c3d4e5-6789-01bc-def0-234567890abc",
					"dataPlaneName":      "test-dataplane",
					"dataPlaneUID":       "c3d4e5f6-7890-12cd-ef01-34567890abcd",
					"environmentName":    "dev",
					"environmentUID":     "d4e5f6a7-8901-23de-f012-4567890abcde",
					"labels":             map[string]any{},
					"annotations":        map[string]any{},
					"podSelectors": map[string]any{
						"openriti.dev/component-uid": "a1b2c3d4-5678-90ab-cdef-1234567890ab",
					},
				},
				"workload": map[string]any{
					"container": map[string]any{},
					"endpoints": map[string]any{},
				},
				"configurations": map[string]any{
					"configs": map[string]any{
						"envs":  []any{},
						"files": []any{},
					},
					"secrets": map[string]any{
						"envs":  []any{},
						"files": []any{},
					},
				},
				"dependencies": map[string]any{
					"items":        []any{},
					"resources":    []any{},
					"envVars":      []any{},
					"volumeMounts": []any{},
					"volumes":      []any{},
				},
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Build input from YAML
			input := &TraitContextInput{
				TraitContextBase: TraitContextBase{
					Metadata: MetadataContext{
						Name:               "test-component-dev-12345678",
						Namespace:          "test-namespace",
						ComponentName:      "test-component",
						ComponentUID:       "a1b2c3d4-5678-90ab-cdef-1234567890ab",
						ComponentNamespace: "test-namespace",
						ProjectName:        "test-project",
						ProjectUID:         "b2c3d4e5-6789-01bc-def0-234567890abc",
						DataPlaneName:      "test-dataplane",
						DataPlaneUID:       "c3d4e5f6-7890-12cd-ef01-34567890abcd",
						EnvironmentName:    "dev",
						EnvironmentUID:     "d4e5f6a7-8901-23de-f012-4567890abcde",
						Labels: func() map[string]string {
							if tt.additionalMetadata == nil {
								return map[string]string{}
							}
							return tt.additionalMetadata
						}(),
						Annotations: map[string]string{},
						PodSelectors: map[string]string{
							"openriti.dev/component-uid": "a1b2c3d4-5678-90ab-cdef-1234567890ab",
						},
					},
					DataPlane: &v1alpha1.DataPlane{
						Spec: v1alpha1.DataPlaneSpec{
							SecretStoreRef: &v1alpha1.SecretStoreRef{
								Name: "test-secret-store",
							},
						},
					},
					Environment: &v1alpha1.Environment{
						Spec: v1alpha1.EnvironmentSpec{
							DataPlaneRef: &v1alpha1.DataPlaneRef{
								Kind: v1alpha1.DataPlaneRefKindDataPlane,
								Name: "test-dataplane",
							},
						},
					},
				},
			}

			// Parse trait
			if tt.traitYAML != "" {
				trait := &v1alpha1.Trait{}
				if err := yaml.Unmarshal([]byte(tt.traitYAML), trait); err != nil {
					t.Fatalf("Failed to parse Trait YAML: %v", err)
				}
				input.Trait = trait
			}

			// Parse trait instance and resolve its bindings (mirrors the pipeline flow:
			// component-level traits go through ExtractTraitInstanceBindings before
			// reaching BuildTraitContext).
			var instance v1alpha1.ComponentTrait
			if tt.instanceYAML != "" {
				if err := yaml.Unmarshal([]byte(tt.instanceYAML), &instance); err != nil {
					t.Fatalf("Failed to parse trait instance YAML: %v", err)
				}
				input.InstanceName = instance.InstanceName
			}

			// Parse env settings
			var releaseBinding *v1alpha1.ReleaseBinding
			if tt.envSettingsYAML != "" {
				releaseBinding = &v1alpha1.ReleaseBinding{}
				if err := yaml.Unmarshal([]byte(tt.envSettingsYAML), releaseBinding); err != nil {
					t.Fatalf("Failed to parse ReleaseBinding YAML: %v", err)
				}
			}

			resolvedParams, resolvedEnvConfigs, err := ExtractTraitInstanceBindings(instance, releaseBinding)
			if err != nil {
				t.Fatalf("ExtractTraitInstanceBindings failed: %v", err)
			}
			input.ResolvedParameters = resolvedParams
			input.ResolvedEnvironmentConfigs = resolvedEnvConfigs

			// Compute workload data and configurations (like pipeline would do)
			// These tests don't have workloads, so both will be empty
			input.WorkloadData = ExtractWorkloadData(nil)
			input.Configurations = ExtractConfigurationsFromWorkload(nil, nil)

			traitCtx, err := BuildTraitContext(input)
			if (err != nil) != tt.wantErr {
				t.Errorf("BuildTraitContext() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if tt.wantErr {
				return
			}

			got := traitCtx.ToMap()
			if _, ok := got["derived"]; !ok {
				t.Fatal("BuildTraitContext() result missing 'derived' key")
			}
			delete(got, "derived")
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("BuildTraitContext() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// Helper functions
