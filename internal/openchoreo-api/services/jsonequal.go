// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package services

import (
	"encoding/json"
	"reflect"
)

// JSONEqual reports whether a and b marshal to the same JSON value, ignoring key order and
// number formatting. It applies no schema defaults; see DefaultedJSONEqual.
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
