// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// TestTraitInstanceNameCRDValidations pins the constraints on every trait
// instanceName field in the generated CRDs. Traits use the instance name in
// resource and volume names, so a name that is not a DNS-1123 label (spaces,
// uppercase, underscores, ...) would be stored and only fail later, when the
// rendered resources are applied. The markers only take effect once
// `make manifests` has run, so this reads the generated CRDs.
func TestTraitInstanceNameCRDValidations(t *testing.T) {
	// CRD file -> number of instanceName fields it must carry.
	crds := map[string]int{
		"openchoreo.dev_components.yaml":            1, // spec.traits
		"openchoreo.dev_componenttypes.yaml":        1, // spec.traits
		"openchoreo.dev_clustercomponenttypes.yaml": 1, // spec.traits
		"openchoreo.dev_releaselines.yaml":          1, // spec.traits
		// spec.componentProfile.traits and the frozen spec.componentType.spec.traits
		"openchoreo.dev_componentreleases.yaml": 2,
	}

	valid := []string{"a", "1", "scaler", "app-logging", "data-storage-2", "a--b", strings.Repeat("a", 63)}
	invalid := []string{
		"",
		"my trait",
		"My-Trait",
		"scaler ",
		"-scaler",
		"scaler-",
		"my_trait",
		"my.trait",
		strings.Repeat("a", 64),
	}

	for file, want := range crds {
		t.Run(file, func(t *testing.T) {
			fields := instanceNameFields(t, "../../config/crd/bases/"+file)
			if len(fields) != want {
				t.Fatalf("found %d instanceName fields, want %d: %v", len(fields), want, keys(fields))
			}
			for path, f := range fields {
				for _, name := range valid {
					if err := checkString(f, name); err != nil {
						t.Errorf("%s rejected valid name %q: %v", path, name, err)
					}
				}
				for _, name := range invalid {
					if checkString(f, name) == nil {
						t.Errorf("%s accepted invalid name %q", path, name)
					}
				}
			}
		})
	}
}

// instanceNameFields returns every "instanceName" property schema in the CRD's
// first version, keyed by its path.
func instanceNameFields(t *testing.T, crdPath string) map[string]map[string]any {
	t.Helper()
	raw, err := os.ReadFile(crdPath)
	if err != nil {
		t.Fatalf("reading %s: %v", crdPath, err)
	}
	var crd struct {
		Spec struct {
			Versions []struct {
				Schema struct {
					OpenAPIV3Schema map[string]any `json:"openAPIV3Schema"`
				} `json:"schema"`
			} `json:"versions"`
		} `json:"spec"`
	}
	if err := yaml.Unmarshal(raw, &crd); err != nil {
		t.Fatalf("unmarshalling CRD: %v", err)
	}
	if len(crd.Spec.Versions) == 0 {
		t.Fatal("CRD has no versions")
	}

	found := map[string]map[string]any{}
	var walk func(path string, node map[string]any)
	walk = func(path string, node map[string]any) {
		if props, ok := node["properties"].(map[string]any); ok {
			for name, p := range props {
				child, ok := p.(map[string]any)
				if !ok {
					continue
				}
				if name == "instanceName" {
					found[path+".instanceName"] = child
				}
				walk(path+"."+name, child)
			}
		}
		if items, ok := node["items"].(map[string]any); ok {
			walk(path+"[]", items)
		}
	}
	walk("", crd.Spec.Versions[0].Schema.OpenAPIV3Schema)
	return found
}

// checkString applies the string constraints the API server enforces for a
// schema: minLength, maxLength and pattern.
func checkString(schema map[string]any, s string) error {
	if v, ok := schema["minLength"].(float64); ok && len(s) < int(v) {
		return fmt.Errorf("shorter than minLength %v", v)
	}
	if v, ok := schema["maxLength"].(float64); ok && len(s) > int(v) {
		return fmt.Errorf("longer than maxLength %v", v)
	}
	if p, ok := schema["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(s) {
		return fmt.Errorf("does not match pattern %s", p)
	}
	return nil
}

func keys(m map[string]map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
