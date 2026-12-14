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
	"math/big"
	"reflect"
	"strconv"
	"strings"
)

// UnmarshalJSONPreservingLargeInts decodes JSON like json.Unmarshal, except
// that dynamic integer values beyond float64's exact range (2^53) are kept as
// json.Number, since float64 would round them to a different integer
// (1152921504606847000 and 2^60 are the same float64). Integer-valued
// decimal and exponent spellings (1.152921504606847e+18,
// 1152921504606847000.0) become the same canonical digits, within the
// maxLargeIntTokenLen / maxLargeIntExponent bounds. Ordinary dynamic numbers
// remain float64, so existing consumers see the same types; statically typed
// fields keep the types selected by encoding/json. Use it where JSON written
// by clients enters the system (request inputs, stored DSL and JSON
// columns).
func UnmarshalJSONPreservingLargeInts(data []byte, target any) error {
	return unmarshalLargeInts(data, target, true)
}

// UnmarshalJSONKeepingLargeIntTokens is UnmarshalJSONPreservingLargeInts
// without the canonicalization: only plain integer tokens beyond 2^53 stay
// json.Number, and decimal or exponent tokens become float64. Use it for JSON
// written by this process (checkpoints, rendered template text), where an
// exponent token is the shortest round-trip form of a float64 (2^70 is written
// 1.1805916207174113e+21) and must read back as that same float, not as the
// different integer 1180591620717411300000.
func UnmarshalJSONKeepingLargeIntTokens(data []byte, target any) error {
	return unmarshalLargeInts(data, target, false)
}

func unmarshalLargeInts(data []byte, target any, canonicalize bool) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(target); err != nil {
		return err
	}
	if len(bytes.TrimSpace(data[dec.InputOffset():])) != 0 {
		return fmt.Errorf("json: unexpected data after JSON value")
	}
	return restoreLargeIntNumbers(reflect.ValueOf(target).Elem(), canonicalize)
}

// maxLargeIntTokenLen and maxLargeIntExponent bound the number tokens
// largeIntegerDigits expands; longer tokens or larger exponents keep the
// plain float64 path, so a token such as 1e1000000 never becomes a
// million-digit integer.
const (
	maxLargeIntTokenLen = 400
	maxLargeIntExponent = 400
)

var maxSafeInteger = big.NewInt(1<<53 - 1)

// largeIntegerDigits reports whether a JSON number token is an integer beyond
// float64's exact range (|n| > 2^53-1), in any spelling (1152921504606847000,
// 1.152921504606847e+18, 1152921504606847000.0), and returns its canonical
// digits. Fractional values, small integers and tokens outside the
// maxLargeIntTokenLen / maxLargeIntExponent bounds return false.
// With canonicalize false only plain integer tokens qualify.
func largeIntegerDigits(token string, canonicalize bool) (string, bool) {
	magnitude := strings.TrimPrefix(token, "-")
	if !strings.ContainsAny(magnitude, ".eE") {
		// Plain integer: compare digits without parsing.
		const maxSafe = "9007199254740991"
		if len(magnitude) > len(maxSafe) || len(magnitude) == len(maxSafe) && magnitude > maxSafe {
			return token, true
		}
		return "", false
	}
	if !canonicalize {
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
	if new(big.Int).Abs(n).Cmp(maxSafeInteger) <= 0 {
		return "", false
	}
	return n.String(), true
}

// restoreLargeIntNumbers visits interface values as well as typed containers:
// parallel inputs can be structs or typed maps containing dynamic JSON values.
func restoreLargeIntNumbers(value reflect.Value, canonicalize bool) error {
	if !value.IsValid() {
		return nil
	}
	switch value.Kind() {
	case reflect.Interface:
		if value.IsNil() {
			return nil
		}
		if number, ok := value.Interface().(json.Number); ok {
			if digits, large := largeIntegerDigits(number.String(), canonicalize); large {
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
		if err := restoreLargeIntNumbers(item, canonicalize); err != nil {
			return err
		}
		value.Set(item)
	case reflect.Pointer:
		if !value.IsNil() {
			return restoreLargeIntNumbers(value.Elem(), canonicalize)
		}
	case reflect.Map:
		iter := value.MapRange()
		for iter.Next() {
			item := reflect.New(value.Type().Elem()).Elem()
			item.Set(iter.Value())
			if err := restoreLargeIntNumbers(item, canonicalize); err != nil {
				return err
			}
			value.SetMapIndex(iter.Key(), item)
		}
	case reflect.Slice, reflect.Array:
		switch value.Type().Elem().Kind() {
		case reflect.Interface, reflect.Map, reflect.Struct, reflect.Pointer, reflect.Slice, reflect.Array:
			for i := 0; i < value.Len(); i++ {
				if err := restoreLargeIntNumbers(value.Index(i), canonicalize); err != nil {
					return err
				}
			}
		}
	case reflect.Struct:
		for i := 0; i < value.NumField(); i++ {
			if value.Field(i).CanSet() {
				if err := restoreLargeIntNumbers(value.Field(i), canonicalize); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
