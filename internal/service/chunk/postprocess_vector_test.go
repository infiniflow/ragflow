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

package chunk

import (
	"testing"
)

// TestProjectEngineRowToChunk_DropsEngineVector is the RED test for A1: an
// engine row's stored vector must NOT be handed to a component, because the
// Tokenizer re-derives it and a stale vector (often a string in ES) can be
// malformed or survive when the DSL disables embedding.
func TestProjectEngineRowToChunk_DropsEngineVector(t *testing.T) {
	row := map[string]any{
		"id":                  "c1",
		"content_with_weight": "body",
		"q_4_vec":             []float64{9, 9, 9, 9}, // single-digit dim (7-char field)
		"q_1024_vec":          []float64{1, 2},
	}
	projected := ProjectEngineRowToChunk(row)
	if _, ok := projected["q_4_vec"]; ok {
		t.Fatal("engine vector q_4_vec must not be passed into component input")
	}
	if _, ok := projected["q_1024_vec"]; ok {
		t.Fatal("engine vector q_1024_vec must not be passed into component input")
	}
}

// TestIsDerivedColumn_SingleDigitDim is the RED test for A2: vector column
// detection must use the canonical common.IsVectorColumn, which recognizes
// single-digit dimensions (q_4_vec). The old hand-rolled len(key)>7 check
// missed these, so a re-derived small-dim vector would not be written back.
func TestIsDerivedColumn_SingleDigitDim(t *testing.T) {
	for _, key := range []string{"q_4_vec", "q_8_vec", "q_1024_vec"} {
		if !isDerivedColumn(key) {
			t.Fatalf("isDerivedColumn(%q) = false, want true (canonical vector detection)", key)
		}
	}
	// Align with the canonical helper: a non-vector field is not derived, while
	// anything the canonical helper classifies as a vector is.
	if isDerivedColumn("not_a_vector") {
		t.Fatal("non-vector field must not be treated as derived vector")
	}
}
