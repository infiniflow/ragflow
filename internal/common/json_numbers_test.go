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
// beyond 2^53 becomes the same canonical json.Number; fractional values,
// small integers and tokens outside the bounds stay float64.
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
	}
}

func zeros(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = '0'
	}
	return string(b)
}

// TestUnmarshalJSONKeepingLargeIntTokens: JSON written by this process keeps
// plain large integer tokens exact and reads exponent tokens back as the
// float64 they encode (2^70 is written 1.1805916207174113e+21).
func TestUnmarshalJSONKeepingLargeIntTokens(t *testing.T) {
	for _, tc := range []struct {
		token string
		want  any
	}{
		{"1152921504606846976", json.Number("1152921504606846976")},
		{"1.1805916207174113e+21", float64(1<<60) * 1024},
		{"1152921504606847000.0", float64(1152921504606847000)},
		{"1.5", 1.5},
		{"7", float64(7)},
	} {
		var got map[string]any
		if err := UnmarshalJSONKeepingLargeIntTokens([]byte(`{"v":`+tc.token+`}`), &got); err != nil {
			t.Fatalf("%s: %v", tc.token, err)
		}
		if got["v"] != tc.want {
			t.Errorf("%s: got %#v, want %#v", tc.token, got["v"], tc.want)
		}
	}
}
