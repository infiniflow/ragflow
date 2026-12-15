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

// UnmarshalJSONPreservingLargeInts decodes JSON written by a client
// (request inputs, JSON text in variables) like json.Unmarshal, except that
// dynamic integer values beyond float64's exact range (2^53) are kept as
// json.Number, since float64 would round them to a different integer
// (1152921504606847000 and 2^60 are the same float64). Every spelling of
// such an integer (1152921504606847000, 1.152921504606847e+18,
// 1152921504606847000.0) becomes the same canonical digits, within the
// maxLargeIntTokenLen / maxLargeIntExponent bounds. Ordinary dynamic numbers
// remain float64, so existing consumers see the same types; statically
// typed fields keep the types selected by encoding/json.
func UnmarshalJSONPreservingLargeInts(data []byte, target any) error {
	return unmarshalLargeInts(data, target, false)
}

// UnmarshalStoredJSONPreservingLargeInts decodes JSON this process wrote
// itself (agent session runtime_state, checkpoints, state clones); a saved
// DSL holds client JSON and uses UnmarshalJSONPreservingLargeInts. New rows
// are written through ExactJSONNumbers, so a whole float or a client
// spelling beyond 2^53 is stored as plain digits and reads back exactly.
// Rows written before that
// hold floats from 1e21 up in encoding/json's shortest exponent form (2^70
// as 1.1805916207174113e+21); canonical digits for that token would be the
// different integer 1180591620717411300000. So here a decimal or exponent
// token from 1e21 up reads back as the float64 it was written from, and
// everything else follows UnmarshalJSONPreservingLargeInts.
func UnmarshalStoredJSONPreservingLargeInts(data []byte, target any) error {
	return unmarshalLargeInts(data, target, true)
}

func unmarshalLargeInts(data []byte, target any, stored bool) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(target); err != nil {
		return err
	}
	if len(bytes.TrimSpace(data[dec.InputOffset():])) != 0 {
		return fmt.Errorf("json: unexpected data after JSON value")
	}
	return restoreLargeIntNumbers(reflect.ValueOf(target).Elem(), stored)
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
	// exponent form (see UnmarshalStoredJSONPreservingLargeInts).
	minExponentInteger = new(big.Int).Exp(big.NewInt(10), big.NewInt(21), nil)
)

// largeIntegerDigits reports whether a JSON number token is an integer beyond
// float64's exact range (|n| > 2^53-1) in any spelling (1152921504606847000,
// 1.152921504606847e+18, 1152921504606847000.0) and returns its canonical
// digits. Fractional values, small integers and tokens outside the
// maxLargeIntTokenLen / maxLargeIntExponent bounds return false; with stored
// set, so do decimal and exponent tokens from 1e21 up.
func largeIntegerDigits(token string, stored bool) (string, bool) {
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
	if abs := new(big.Int).Abs(n); abs.Cmp(maxSafeInteger) <= 0 || stored && abs.Cmp(minExponentInteger) >= 0 {
		return "", false
	}
	return n.String(), true
}

// restoreLargeIntNumbers visits interface values as well as typed containers:
// parallel inputs can be structs or typed maps containing dynamic JSON values.
func restoreLargeIntNumbers(value reflect.Value, stored bool) error {
	if !value.IsValid() {
		return nil
	}
	switch value.Kind() {
	case reflect.Interface:
		if value.IsNil() {
			return nil
		}
		if number, ok := value.Interface().(json.Number); ok {
			if digits, large := largeIntegerDigits(number.String(), stored); large {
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
		if err := restoreLargeIntNumbers(item, stored); err != nil {
			return err
		}
		value.Set(item)
	case reflect.Pointer:
		if !value.IsNil() {
			return restoreLargeIntNumbers(value.Elem(), stored)
		}
	case reflect.Map:
		iter := value.MapRange()
		for iter.Next() {
			item := reflect.New(value.Type().Elem()).Elem()
			item.Set(iter.Value())
			if err := restoreLargeIntNumbers(item, stored); err != nil {
				return err
			}
			value.SetMapIndex(iter.Key(), item)
		}
	case reflect.Slice, reflect.Array:
		switch value.Type().Elem().Kind() {
		case reflect.Interface, reflect.Map, reflect.Struct, reflect.Pointer, reflect.Slice, reflect.Array:
			for i := 0; i < value.Len(); i++ {
				if err := restoreLargeIntNumbers(value.Index(i), stored); err != nil {
					return err
				}
			}
		}
	case reflect.Struct:
		for i := 0; i < value.NumField(); i++ {
			if value.Field(i).CanSet() {
				if err := restoreLargeIntNumbers(value.Field(i), stored); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// ExactJSONNumbers copies the maps and lists in v so that encoding/json
// writes every integer beyond 2^53 as its exact plain digits:
//
//   - a whole float64 or float32 beyond 2^53 becomes json.Number digits
//     (encoding/json would write 2^60 as 1152921504606847000, a different
//     integer, and 2^70 in exponent form);
//   - a json.Number holding a client spelling of such an integer
//     (1.1805916207174113e+21, 1180591620717411300000.0) becomes its
//     canonical digits, within the largeIntegerDigits bounds.
//
// Values without such numbers are returned unchanged. Stored JSON written
// this way has no decimal or exponent token for an integer beyond 2^53, so
// UnmarshalStoredJSONPreservingLargeInts reads it back exactly.
func ExactJSONNumbers(v any) any {
	switch x := v.(type) {
	case json.Number:
		if digits, ok := largeIntegerDigits(x.String(), false); ok {
			return json.Number(digits)
		}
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
	if math.Abs(f) > 1<<53 {
		return json.Number(strconv.FormatFloat(f, 'f', 0, bitSize)), true
	}
	return "", false
}
