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
	"strconv"
	"strings"
	"testing"
)

// TestUnmarshalJSONPreservingLargeInts_Spellings: client JSON. Every
// integer spelling beyond 2^53 becomes the same canonical json.Number at any
// size within the bounds; fractional values, small integers and tokens
// outside the bounds stay float64. The stored decoder agrees except for
// decimal and exponent tokens from 1e21 up (legacy rows), which it reads as
// float64.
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
		{"1180591620717411300000", json.Number("1180591620717411300000")},
		{"1" + zeros(400), json.Number("1" + zeros(400))},
		{"1e21", json.Number("1" + zeros(21))},
		{"1.1805916207174113e+21", json.Number("1180591620717411300000")},
		{"-1.1805916207174113e+21", json.Number("-1180591620717411300000")},
		{"1180591620717411300000.0", json.Number("1180591620717411300000")},
		{"1180591620717411303424.0", json.Number("1180591620717411303424")},
		{"1e400", json.Number("1" + zeros(400))},
		{"1e300", json.Number("1" + zeros(300))},
		{"1e401", nil}, // beyond the exponent bound: float64 overflow error, as encoding/json
		{"9007199254740991", float64(9007199254740991)},
		{"9.007199254740991e15", float64(9007199254740991)},
		{"1152921504606847000.5", float64(1152921504606847000.5)},
		{"1.5", 1.5},
		{"7", float64(7)},
		{"7.0", float64(7)},
		{"1.5e300", json.Number("15" + zeros(299))},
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
		want := tc.want
		if n, isNumber := want.(json.Number); isNumber && strings.ContainsAny(tc.token, ".eE") && len(strings.TrimPrefix(n.String(), "-")) > 21 {
			// From 1e21 up the stored decoder reads the float64 (an
			// overflow is an error, as with encoding/json).
			f, parseErr := strconv.ParseFloat(tc.token, 64)
			if parseErr != nil {
				want = nil
			} else {
				want = f
			}
		}
		var stored map[string]any
		err = UnmarshalStoredJSONPreservingLargeInts([]byte(`{"v":`+tc.token+`}`), &stored)
		if want == nil {
			if err == nil {
				t.Errorf("stored %s: got %#v, want an error", tc.token, stored["v"])
			}
			continue
		}
		if err != nil {
			t.Fatalf("stored %s: %v", tc.token, err)
		}
		if stored["v"] != want {
			t.Errorf("stored %s: got %#v, want %#v", tc.token, stored["v"], want)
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
// ExactJSONNumbers reads back with the stored decoder as the value that was
// written: whole floats and client spellings beyond 2^53 are written as exact
// plain digits. A legacy row written by plain encoding/json (2^70 as
// 1.1805916207174113e+21) still reads back as the same float64.
func TestUnmarshalJSONPreservingLargeInts_SelfWritten(t *testing.T) {
	p70 := float64(1<<60) * 1024
	for _, tc := range []struct {
		value any
		want  any
	}{
		{float64(1 << 60), json.Number("1152921504606846976")},
		{p70, json.Number("1180591620717411303424")},
		{-p70, json.Number("-1180591620717411303424")},
		{float64(1e300), json.Number(strconv.FormatFloat(1e300, 'f', 0, 64))},
		{json.Number("1180591620717411303424"), json.Number("1180591620717411303424")},
		{json.Number("1.1805916207174113e+21"), json.Number("1180591620717411300000")},
		{json.Number("1180591620717411300000.0"), json.Number("1180591620717411300000")},
		{int64(1<<62 + 1), json.Number("4611686018427387905")},
		{1.5, 1.5},
		{float64(7), float64(7)},
		{json.Number("1.5"), 1.5},
	} {
		raw, err := json.Marshal(ExactJSONNumbers(map[string]any{"v": tc.value, "nested": []any{map[string]any{"v": tc.value}}}))
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := UnmarshalStoredJSONPreservingLargeInts(raw, &got); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		nested := got["nested"].([]any)[0].(map[string]any)
		if got["v"] != tc.want || nested["v"] != tc.want {
			t.Errorf("%s: got %#v / %#v, want %#v", raw, got["v"], nested["v"], tc.want)
		}
	}

	legacy, _ := json.Marshal(map[string]any{"v": p70})
	var got map[string]any
	if err := UnmarshalStoredJSONPreservingLargeInts(legacy, &got); err != nil || got["v"] != p70 {
		t.Errorf("legacy %s: got %#v, %v; want %v", legacy, got["v"], err, p70)
	}
}
