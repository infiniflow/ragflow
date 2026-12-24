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
	"math"
	"slices"
	"testing"
)

// The expected strings are what Python's json.dumps prints for the same float.
func TestPyFloat64MarshalJSONMatchesPythonJSONDumps(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{0, "0.0"},
		{math.Copysign(0, -1), "-0.0"},
		{1, "1.0"},
		{-1, "-1.0"},
		{100, "100.0"},
		{123456, "123456.0"},
		{1e6, "1000000.0"},
		{1763800000, "1763800000.0"},
		{12345678.9, "12345678.9"},
		{9999999999999998, "9999999999999998.0"},
		{0.5, "0.5"},
		{0.123456789, "0.123456789"},
		{0.0001, "0.0001"},
		{1e-05, "1e-05"},
		{1.5e-07, "1.5e-07"},
		{1e16, "1e+16"},
		{1.5e16, "1.5e+16"},
		{-2.5e20, "-2.5e+20"},
		{1e100, "1e+100"},
	}
	for _, c := range cases {
		got, err := PyFloat64(c.in).MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != c.want {
			t.Errorf("MarshalJSON(%v) = %s, want %s", c.in, got, c.want)
		}
	}
}

// NaN and infinities have no JSON form; MarshalJSON keeps returning the same
// text as before so json.Marshal still reports them as an error.
func TestPyFloat64MarshalJSONNonFinite(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{math.NaN(), "NaN"},
		{math.Inf(1), "+Inf"},
		{math.Inf(-1), "-Inf"},
	}
	for _, c := range cases {
		got, err := PyFloat64(c.in).MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != c.want {
			t.Errorf("MarshalJSON(%v) = %s, want %s", c.in, got, c.want)
		}
	}
}

func TestPyFloat64InConvertedChunk(t *testing.T) {
	chunk := map[string]interface{}{
		"similarity":       1.0,
		"create_timestamp": 1763800000.0,
		"vector":           []float64{0, 0.25},
	}
	got, err := json.Marshal(ConvertFloatsToPyFormat(chunk))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"create_timestamp":1763800000.0,"similarity":1.0,"vector":[0.0,0.25]}`
	if string(got) != want {
		t.Fatalf("json.Marshal = %s, want %s", got, want)
	}
}

func TestPairwiseSumMatchesNumPy(t *testing.T) {
	cancellation := []float64{1e16, -1e16, 1, 0, 1e16, 1, -1e16, 0}
	reciprocals := make([]float64, 200)
	for i := range reciprocals {
		reciprocals[i] = 1 / float64(i+1)
	}
	negativeZero := math.Copysign(0, -1)

	// Expected values are from numpy.sum on the same float64 inputs.
	cases := []struct {
		name string
		xs   []float64
		want float64
	}{
		{"empty", nil, 0},
		{"singleton", []float64{3}, 3},
		{"negative_zero", slices.Repeat([]float64{negativeZero}, 129), 0},
		{"seven_values", cancellation[:7], 0},
		{"eight_values", cancellation, 1},
		{"ten_decimals", []float64{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8, 0.9, 1}, 5.5},
		{"twenty_reciprocals", reciprocals[:20], 0x1.cc82bbab7a28bp+1},
		{"full_block", reciprocals[:128], 0x1.5bb8ae9541ca7p+2},
		{"first_recursive_split", reciprocals[:129], 0x1.5c37b09149ba9p+2},
		{"two_hundred_reciprocals", reciprocals, 0x1.7831a8b7c3adbp+2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := PairwiseSum(slices.Clone(c.xs))
			if math.Float64bits(got) != math.Float64bits(c.want) {
				t.Errorf("PairwiseSum(%d values) = %.17g, want %.17g", len(c.xs), got, c.want)
			}
		})
	}
}
