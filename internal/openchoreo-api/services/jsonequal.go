// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package services

import (
	"encoding/json"
	"reflect"
)

// JSONEqual reports whether a and b are equal once reduced to their canonical JSON
// form. Both are marshaled and re-parsed into generic values before comparison, so
// object key order and the byte-level formatting of embedded runtime.RawExtension
// fields do not affect the result, and numbers that differ only in JSON formatting
// (1 vs 1.0) compare equal. It does not normalise apiserver-applied field defaults: a
// submitted spec that omits a field the live object has defaulted compares unequal; use
// DefaultedJSONEqual where that parity is needed.
func JSONEqual(a, b any) (bool, error) {
	na, err := canonicalJSON(a)
	if err != nil {
		return false, err
	}
	nb, err := canonicalJSON(b)
	if err != nil {
		return false, err
	}
	return reflect.DeepEqual(na, nb), nil
}

func canonicalJSON(v any) (any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}
