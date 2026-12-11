// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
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
	var out any
	if err := decodeJSONNumbers(v, &out); err != nil {
		return nil, err
	}
	return canonicalizeNumbers(out)
}

// decodeJSONNumbers round-trips v through JSON, keeping numbers as json.Number so integers
// beyond float64 precision stay distinct.
func decodeJSONNumbers(v, out any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(out)
}

// canonicalNumber is a distinct type so a canonical number never equals a JSON string.
type canonicalNumber string

// canonicalizeNumbers replaces every number in a decoded JSON value, including int64 and
// float64 schema defaults, with its canonicalNumber, so 1, 1.0 and 1e0 compare equal.
func canonicalizeNumbers(v any) (any, error) {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			c, err := canonicalizeNumbers(e)
			if err != nil {
				return nil, err
			}
			x[k] = c
		}
		return x, nil
	case []any:
		for i, e := range x {
			c, err := canonicalizeNumbers(e)
			if err != nil {
				return nil, err
			}
			x[i] = c
		}
		return x, nil
	case json.Number:
		return canonicalDecimal(string(x))
	case int64:
		return canonicalDecimal(strconv.FormatInt(x, 10))
	case float64:
		return canonicalDecimal(strconv.FormatFloat(x, 'g', -1, 64))
	default:
		return v, nil
	}
}

// canonicalDecimal rewrites a JSON number literal as sign, significant digits and exponent,
// in string form rather than math/big so a huge exponent cannot force a large allocation.
func canonicalDecimal(s string) (canonicalNumber, error) {
	lit := s
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	mantissa, expPart, hasExp := strings.Cut(strings.ToLower(s), "e")
	intPart, frac, _ := strings.Cut(mantissa, ".")
	digits := strings.TrimLeft(intPart+frac, "0")
	if digits == "" {
		return "0", nil
	}
	var exp int64
	if hasExp {
		e, err := strconv.ParseInt(expPart, 10, 32)
		if err != nil {
			return "", fmt.Errorf("unsupported JSON number %q: %w", lit, err)
		}
		exp = e
	}
	exp -= int64(len(frac))
	trimmed := strings.TrimRight(digits, "0")
	exp += int64(len(digits) - len(trimmed))
	sign := ""
	if neg {
		sign = "-"
	}
	return canonicalNumber(sign + trimmed + "e" + strconv.FormatInt(exp, 10)), nil
}
