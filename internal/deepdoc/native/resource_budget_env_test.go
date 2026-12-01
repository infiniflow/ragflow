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

//go:build cgo

package native

import "testing"

// TestEnvFloatRatioBound rejects ratios above 1. The budget ratio and the
// high/low water marks are all fractions; accepting >1 would produce a budget
// larger than the physical device and silently disable backpressure.
func TestEnvFloatRatioBound(t *testing.T) {
	const key = "RAGFLOW_DEEPDOC_TEST_RATIO_BOUND"
	for _, raw := range []string{"1.5", "2", "100"} {
		t.Run(raw, func(t *testing.T) {
			t.Setenv(key, raw)
			if got := envFloat(key, 0.90); got != 0.90 {
				t.Fatalf("envFloat(%q) = %v, want 0.90 (ratio > 1 must be rejected)", raw, got)
			}
		})
	}
}

// TestEnvFloatRatioBoundary accepts the in-range boundaries.
func TestEnvFloatRatioBoundary(t *testing.T) {
	const key = "RAGFLOW_DEEPDOC_TEST_RATIO_BOUND"
	for raw, want := range map[string]float64{"0.5": 0.5, "1": 1.0, "0.99": 0.99} {
		t.Run(raw, func(t *testing.T) {
			t.Setenv(key, raw)
			if got := envFloat(key, 0.90); got != want {
				t.Fatalf("envFloat(%q) = %v, want %v", raw, got, want)
			}
		})
	}
}

// TestEnvFloatRatioNaN rejects NaN, which ParseFloat accepts with no error.
func TestEnvFloatRatioNaN(t *testing.T) {
	const key = "RAGFLOW_DEEPDOC_TEST_RATIO_BOUND"
	t.Setenv(key, "NaN")
	if got := envFloat(key, 0.90); got != 0.90 {
		t.Fatalf("envFloat(NaN) = %v, want 0.90", got)
	}
}
