// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package services

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
	apiextschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apimachinery/pkg/runtime"
)

func rawTemplate(s string) *runtime.RawExtension {
	return &runtime.RawExtension{Raw: []byte(s)}
}

func TestJSONEqualNumbers(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want bool
	}{
		{name: "integers beyond float64 precision differ", a: `{"n":9007199254740992}`, b: `{"n":9007199254740993}`, want: false},
		{name: "integer and equal decimal match", a: `{"n":1}`, b: `{"n":1.0}`, want: true},
		{name: "exponent form matches plain form", a: `{"n":100}`, b: `{"n":1e2}`, want: true},
		{name: "fraction and exponent match", a: `{"n":0.5}`, b: `{"n":5e-1}`, want: true},
		{name: "negative zero matches zero", a: `{"n":0}`, b: `{"n":-0.0}`, want: true},
		{name: "zero with an out-of-range exponent matches zero", a: `{"n":0}`, b: `{"n":0e99999999999}`, want: true},
		{name: "sign differs", a: `{"n":1}`, b: `{"n":-1}`, want: false},
		{name: "number and numeric string differ", a: `{"n":1}`, b: `{"n":"1"}`, want: false},
		{name: "nested array values compare exactly", a: `{"n":[1,{"m":12345678901234567890}]}`, b: `{"n":[1,{"m":12345678901234567891}]}`, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := JSONEqual(rawTemplate(tt.a), rawTemplate(tt.b))
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestDefaultedCanonicalNumbers(t *testing.T) {
	structural := &apiextschema.Structural{
		Generic: apiextschema.Generic{Type: "object"},
		Properties: map[string]apiextschema.Structural{
			"replicas": {Generic: apiextschema.Generic{Type: "integer", Default: apiextschema.JSON{Object: int64(1)}}},
			"ratio":    {Generic: apiextschema.Generic{Type: "number", Default: apiextschema.JSON{Object: float64(0.5)}}},
			"big":      {Generic: apiextschema.Generic{Type: "integer"}},
		},
	}
	tests := []struct {
		name string
		a, b string
		want bool
	}{
		{name: "omitted integer default matches explicit value", a: `{}`, b: `{"replicas":1,"ratio":0.5}`, want: true},
		{name: "omitted default differs from another explicit value", a: `{}`, b: `{"replicas":2}`, want: false},
		{name: "integers beyond float64 precision differ", a: `{"big":9007199254740992}`, b: `{"big":9007199254740993}`, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			na, err := defaultedCanonical(rawTemplate(tt.a), structural)
			require.NoError(t, err)
			nb, err := defaultedCanonical(rawTemplate(tt.b), structural)
			require.NoError(t, err)
			require.Equal(t, tt.want, reflect.DeepEqual(na, nb))
		})
	}
}
