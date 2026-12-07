// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package services

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sync"

	apiext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	extv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apiextschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"sigs.k8s.io/yaml"

	"github.com/openchoreo/openchoreo/config/crd"
	"github.com/openchoreo/openchoreo/internal/schema"
)

// TypeSpecSchema names an embedded type whose spec snapshot a release freezes. Its value
// is the embedded CRD path the spec's structural schema is read from.
type TypeSpecSchema string

const (
	// ComponentTypeSpecSchema is the namespace-scoped ComponentType spec schema.
	ComponentTypeSpecSchema TypeSpecSchema = "bases/openchoreo.dev_componenttypes.yaml"
	// ClusterComponentTypeSpecSchema is the cluster-scoped ClusterComponentType spec schema.
	ClusterComponentTypeSpecSchema TypeSpecSchema = "bases/openchoreo.dev_clustercomponenttypes.yaml"
	// TraitSpecSchema is the namespace-scoped Trait spec schema.
	TraitSpecSchema TypeSpecSchema = "bases/openchoreo.dev_traits.yaml"
	// ClusterTraitSpecSchema is the cluster-scoped ClusterTrait spec schema.
	ClusterTraitSpecSchema TypeSpecSchema = "bases/openchoreo.dev_clustertraits.yaml"
)

var (
	structuralMu    sync.Mutex
	structuralCache = map[TypeSpecSchema]*apiextschema.Structural{}
)

// DefaultedJSONEqual reports whether a and b are equal after the structural schema's
// defaults are applied to both. The API server defaults a type's fields at admission, so a
// live (Cluster)ComponentType carries values an offline-emitted snapshot (occ componentrelease
// generate loads raw YAML) omits; applying the same defaults to both before comparison lets a
// faithful snapshot match the live type instead of being rejected for an omitted default.
// Filling an absent field with its schema default can only remove a difference, never add
// content, so the comparison stays as strict as JSONEqual against forged values.
func DefaultedJSONEqual(a, b any, schemaName TypeSpecSchema) (bool, error) {
	structural, err := typeSpecStructural(schemaName)
	if err != nil {
		return false, err
	}
	na, err := defaultedCanonical(a, structural)
	if err != nil {
		return false, err
	}
	nb, err := defaultedCanonical(b, structural)
	if err != nil {
		return false, err
	}
	return reflect.DeepEqual(na, nb), nil
}

func defaultedCanonical(v any, structural *apiextschema.Structural) (map[string]any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	schema.ApplyDefaults(m, structural)
	return m, nil
}

func typeSpecStructural(schemaName TypeSpecSchema) (*apiextschema.Structural, error) {
	structuralMu.Lock()
	defer structuralMu.Unlock()
	if s, ok := structuralCache[schemaName]; ok {
		return s, nil
	}
	s, err := buildTypeSpecStructural(string(schemaName))
	if err != nil {
		return nil, err
	}
	structuralCache[schemaName] = s
	return s, nil
}

func buildTypeSpecStructural(crdPath string) (*apiextschema.Structural, error) {
	data, err := crd.FS.ReadFile(crdPath)
	if err != nil {
		return nil, fmt.Errorf("read embedded CRD %q: %w", crdPath, err)
	}
	var def extv1.CustomResourceDefinition
	if err := yaml.Unmarshal(data, &def); err != nil {
		return nil, fmt.Errorf("parse CRD %q: %w", crdPath, err)
	}

	var specSchema *extv1.JSONSchemaProps
	for i := range def.Spec.Versions {
		v := def.Spec.Versions[i]
		if v.Schema == nil || v.Schema.OpenAPIV3Schema == nil {
			continue
		}
		s, ok := v.Schema.OpenAPIV3Schema.Properties["spec"]
		if !ok {
			continue
		}
		specSchema = &s
		if v.Storage {
			break
		}
	}
	if specSchema == nil {
		return nil, fmt.Errorf("CRD %q has no spec schema", crdPath)
	}

	// The embedded CRD schema is fully inlined ($ref-free), so convert it straight to a
	// structural schema rather than through the $ref-resolving path.
	internalSchema := new(apiext.JSONSchemaProps)
	if err := extv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(specSchema, internalSchema, nil); err != nil {
		return nil, fmt.Errorf("convert spec schema of %q: %w", crdPath, err)
	}
	structural, err := apiextschema.NewStructural(internalSchema)
	if err != nil {
		return nil, fmt.Errorf("build structural schema of %q: %w", crdPath, err)
	}
	return structural, nil
}
