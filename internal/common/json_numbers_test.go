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
	"encoding/json"
	"testing"
)

// TestUnmarshalJSONPreservingLargeInts_Spellings: every integer spelling
// between 2^53 and 1e21 becomes the same canonical json.Number; plain
// integer tokens beyond 2^53 keep their digits at any size; fractional
// values, small integers, decimal or exponent tokens from 1e21 up and
// tokens outside the bounds stay float64.
func TestUnmarshalJSONPreservingLargeInts_Spellings(t *testing.T) {
	for _, tc := range []struct {
		token string
		want  any
	}{
		{"1152921504606847000", json.Number("1152921504606847000")},
		{"1.152921504606847e+18", json.Number("1152921504606847000")},
		{"1.152921504606847E18", json.Number("1152921504606847000")},
		{"1152921504606847000.0", json.Number("1152921504606847000")},
		{"11529215046068470e2", json.Number("1152921504606847000")},
		{"-1.152921504606847e+18", json.Number("-1152921504606847000")},
		{"9007199254740993", json.Number("9007199254740993")},
		{"9.007199254740993e15", json.Number("9007199254740993")},
		{"9.99999999999999e20", json.Number("999999999999999000000")},
		{"1180591620717411303424", json.Number("1180591620717411303424")},
		{"1" + zeros(400), json.Number("1" + zeros(400))},
		{"1e21", float64(1e21)},
		{"1.1805916207174113e+21", float64(1<<60) * 1024},
		{"-1.1805916207174113e+21", -float64(1<<60) * 1024},
		{"1180591620717411303424.0", float64(1<<60) * 1024},
		{"1e400", nil},
		{"1e300", float64(1e300)},
		{"1e401", nil}, // beyond the exponent bound: float64 overflow error, as encoding/json
		{"9007199254740991", float64(9007199254740991)},
		{"9.007199254740991e15", float64(9007199254740991)},
		{"1152921504606847000.5", float64(1152921504606847000.5)},
		{"1.5", 1.5},
		{"7", float64(7)},
		{"7.0", float64(7)},
		{"1.5e300", float64(1.5e300)},
		{"1e-400", nil}, // beyond the exponent bound: plain float64 path
		{"-0", float64(0)},
	} {
		var got map[string]any
		err := UnmarshalJSONPreservingLargeInts([]byte(`{"v":`+tc.token+`}`), &got)
		if tc.want == nil {
			// Out of bounds: not expanded; float64 decides (overflow
			// errors, underflow rounds to 0).
			if err == nil {
				if _, isFloat := got["v"].(float64); !isFloat {
					t.Errorf("%s: got %#v, want float64 or error", tc.token, got["v"])
				}
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", tc.token, err)
		}
		if got["v"] != tc.want {
			t.Errorf("%s: got %#v, want %#v", tc.token, got["v"], tc.want)
		}
	}
}

func zeros(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = '0'
	}
	return string(b)
}

// TestUnmarshalJSONPreservingLargeInts_SelfWritten: JSON written through
// ExactJSONNumbers reads back as the value that was written. Whole float64
// values between 2^53 and 1e21 are written as their exact digits and come
// back as those digits; from 1e21 up encoding/json writes the shortest
// exponent form, which must come back as the same float64 (2^70 written as
// 1.1805916207174113e+21 must not become 1180591620717411300000).
func TestUnmarshalJSONPreservingLargeInts_SelfWritten(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  any
	}{
		{float64(1 << 60), json.Number("1152921504606846976")},
		{float64(1<<60) * 1024, float64(1<<60) * 1024},
		{float64(1e300), float64(1e300)},
		{json.Number("1180591620717411303424"), json.Number("1180591620717411303424")},
		{int64(1<<62 + 1), json.Number("4611686018427387905")},
		{1.5, 1.5},
		{float64(7), float64(7)},
	} {
		raw, err := json.Marshal(ExactJSONNumbers(map[string]any{"v": tc.value, "nested": []any{map[string]any{"v": tc.value}}}))
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := UnmarshalJSONPreservingLargeInts(raw, &got); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		nested := got["nested"].([]any)[0].(map[string]any)
		if got["v"] != tc.want || nested["v"] != tc.want {
			t.Errorf("%s: got %#v / %#v, want %#v", raw, got["v"], nested["v"], tc.want)
		}
	}
}
