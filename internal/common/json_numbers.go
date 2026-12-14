//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package common

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"strconv"
	"strings"
)

// UnmarshalJSONPreservingLargeInts decodes JSON like json.Unmarshal, except
// that dynamic integer values beyond float64's exact range (2^53) are kept as
// json.Number, since float64 would round them to a different integer
// (1152921504606847000 and 2^60 are the same float64).
//
//   - Plain integer tokens beyond 2^53 keep their digits at any size.
//   - Integer-valued decimal and exponent tokens (1.152921504606847e+18,
//     1152921504606847000.0) between 2^53 and 1e21 become the same canonical
//     digits.
//   - Decimal and exponent tokens from 1e21 up stay float64. encoding/json
//     writes every float64 from 1e21 up in its shortest exponent form, so
//     2^70 is stored as 1.1805916207174113e+21; reading that back as
//     1180591620717411300000 would name a different integer. Below 1e21 it
//     writes plain digits, so a decimal or exponent token there was written
//     by a client and canonical digits are what the client meant.
//
// The same rule therefore serves JSON from clients (request inputs, JSON
// text in variables, stored DSL) and JSON this process wrote (session state,
// checkpoints). Ordinary dynamic numbers remain float64, so existing
// consumers see the same types; statically typed fields keep the types
// selected by encoding/json. Writers should encode with ExactJSONNumbers so
// whole floats between 2^53 and 1e21 are written with their exact digits.
func UnmarshalJSONPreservingLargeInts(data []byte, target any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(target); err != nil {
		return err
	}
	if len(bytes.TrimSpace(data[dec.InputOffset():])) != 0 {
		return fmt.Errorf("json: unexpected data after JSON value")
	}
	return restoreLargeIntNumbers(reflect.ValueOf(target).Elem())
}

// maxLargeIntTokenLen and maxLargeIntExponent bound the decimal and exponent
// tokens largeIntegerDigits parses; longer tokens or larger exponents keep
// the plain float64 path without being parsed as exact rationals.
const (
	maxLargeIntTokenLen = 400
	maxLargeIntExponent = 400
)

var (
	maxSafeInteger = big.NewInt(1<<53 - 1)
	// minExponentInteger is 1e21, from where encoding/json writes floats in
	// exponent form.
	minExponentInteger = new(big.Int).Exp(big.NewInt(10), big.NewInt(21), nil)
)

// largeIntegerDigits reports whether a JSON number token is an integer beyond
// float64's exact range (|n| > 2^53-1) and returns its canonical digits:
// any plain integer token, or a decimal or exponent spelling
// (1.152921504606847e+18, 1152921504606847000.0) below 1e21. Fractional
// values, small integers, decimal or exponent tokens from 1e21 up and tokens
// outside the maxLargeIntTokenLen / maxLargeIntExponent bounds return false.
func largeIntegerDigits(token string) (string, bool) {
	magnitude := strings.TrimPrefix(token, "-")
	if !strings.ContainsAny(magnitude, ".eE") {
		// Plain integer: compare digits without parsing.
		const maxSafe = "9007199254740991"
		if len(magnitude) > len(maxSafe) || len(magnitude) == len(maxSafe) && magnitude > maxSafe {
			return token, true
		}
		return "", false
	}
	if len(token) > maxLargeIntTokenLen {
		return "", false
	}
	if i := strings.IndexAny(token, "eE"); i >= 0 {
		exp, err := strconv.Atoi(token[i+1:])
		if err != nil || exp > maxLargeIntExponent || exp < -maxLargeIntExponent {
			return "", false
		}
	}
	r, ok := new(big.Rat).SetString(token)
	if !ok || !r.IsInt() {
		return "", false
	}
	n := r.Num()
	if abs := new(big.Int).Abs(n); abs.Cmp(maxSafeInteger) <= 0 || abs.Cmp(minExponentInteger) >= 0 {
		return "", false
	}
	return n.String(), true
}

// restoreLargeIntNumbers visits interface values as well as typed containers:
// parallel inputs can be structs or typed maps containing dynamic JSON values.
func restoreLargeIntNumbers(value reflect.Value) error {
	if !value.IsValid() {
		return nil
	}
	switch value.Kind() {
	case reflect.Interface:
		if value.IsNil() {
			return nil
		}
		if number, ok := value.Interface().(json.Number); ok {
			if digits, large := largeIntegerDigits(number.String()); large {
				value.Set(reflect.ValueOf(json.Number(digits)))
				return nil
			}
			normalized, err := number.Float64()
			if err != nil {
				return fmt.Errorf("json: decode number %q: %w", number, err)
			}
			value.Set(reflect.ValueOf(normalized))
			return nil
		}
		// A concrete value held in an interface is not settable. Copy it before
		// traversing so nested structs and interface numbers can be updated.
		item := reflect.New(value.Elem().Type()).Elem()
		item.Set(value.Elem())
		if err := restoreLargeIntNumbers(item); err != nil {
			return err
		}
		value.Set(item)
	case reflect.Pointer:
		if !value.IsNil() {
			return restoreLargeIntNumbers(value.Elem())
		}
	case reflect.Map:
		iter := value.MapRange()
		for iter.Next() {
			item := reflect.New(value.Type().Elem()).Elem()
			item.Set(iter.Value())
			if err := restoreLargeIntNumbers(item); err != nil {
				return err
			}
			value.SetMapIndex(iter.Key(), item)
		}
	case reflect.Slice, reflect.Array:
		switch value.Type().Elem().Kind() {
		case reflect.Interface, reflect.Map, reflect.Struct, reflect.Pointer, reflect.Slice, reflect.Array:
			for i := 0; i < value.Len(); i++ {
				if err := restoreLargeIntNumbers(value.Index(i)); err != nil {
					return err
				}
			}
		}
	case reflect.Struct:
		for i := 0; i < value.NumField(); i++ {
			if value.Field(i).CanSet() {
				if err := restoreLargeIntNumbers(value.Field(i)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// ExactJSONNumbers copies the maps and lists in v, replacing whole floats
// that encoding/json would round with json.Number exact digits: whole
// numbers above 2^53 and below 1e21, where encoding/json writes the shortest
// round-trip digits (2^60 becomes 1152921504606847000, a different integer).
// From 1e21 up encoding/json writes exponent form, which reads back as the
// same float64. Values without such floats are returned unchanged.
func ExactJSONNumbers(v any) any {
	switch x := v.(type) {
	case float64:
		if n, ok := exactFloatNumber(x, 64); ok {
			return n
		}
	case float32:
		if n, ok := exactFloatNumber(float64(x), 32); ok {
			return n
		}
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = ExactJSONNumbers(item)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = ExactJSONNumbers(item)
		}
		return out
	case []map[string]any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = ExactJSONNumbers(item)
		}
		return out
	case []float64:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = ExactJSONNumbers(item)
		}
		return out
	}
	return v
}

func exactFloatNumber(f float64, bitSize int) (json.Number, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
		return "", false
	}
	if abs := math.Abs(f); abs > 1<<53 && abs < 1e21 {
		return json.Number(strconv.FormatFloat(f, 'f', 0, bitSize)), true
	}
	return "", false
}
