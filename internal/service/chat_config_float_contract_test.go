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

package service

import (
	"encoding/json"
	"math"
	"testing"
)

// TestChatConfigFloatKeepsNarrowContract pins the config override contract:
// only native numeric kinds are accepted. A string such as "NaN" or "Inf"
// must not become a non-finite float (json.Marshal rejects NaN/Inf), and
// numeric-looking strings were ignored before the convergence.
func TestChatConfigFloatKeepsNarrowContract(t *testing.T) {
	for _, tc := range []struct {
		name string
		v    any
		want float64
	}{
		{"float64", 0.7, 0.7},
		{"float32", float32(0.5), 0.5},
		{"int", 1, 1},
		{"int64", int64(1), 1},
	} {
		t.Run("accept_"+tc.name, func(t *testing.T) {
			got, ok := chatConfigFloat(tc.v)
			if !ok || got != tc.want {
				t.Fatalf("chatConfigFloat(%v) = %v,%v, want %v,true", tc.v, got, ok, tc.want)
			}
		})
	}

	for _, tc := range []struct {
		name string
		v    any
	}{
		{"numeric string", "0.7"},
		{"NaN string", "NaN"},
		{"Inf string", "Inf"},
		{"json number", json.Number("0.7")},
		{"int32", int32(1)},
		{"NaN float", math.NaN()},
		{"+Inf float", math.Inf(1)},
		{"-Inf float", math.Inf(-1)},
	} {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			if got, ok := chatConfigFloat(tc.v); ok {
				t.Fatalf("chatConfigFloat(%v) = %v,true, want rejected", tc.v, got)
			}
		})
	}
}
