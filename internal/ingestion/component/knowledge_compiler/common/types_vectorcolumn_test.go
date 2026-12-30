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
	"slices"
	"testing"
)

// TestVectorFromChunkMap exercises the detection logic that VectorFromChunkMap
// uses to pick the embedding column out of a chunk map. It guards the
// q_<dim>_vec vocabulary regardless of whether the detection is inline or
// routed through the shared helper.
func TestVectorFromChunkMap(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  map[string]any
		dim  int
		want []float32
	}{
		{"exact dimension", map[string]any{"q_768_vec": []float64{1, 2, 3}}, 768, []float32{1, 2, 3}},
		{"float32", map[string]any{"q_768_vec": []float32{4, 5}}, 768, []float32{4, 5}},
		{"Infinity boxed float32", map[string]any{"q_2_vec": []any{float32(-0.5), float32(0.25)}}, 0, []float32{-0.5, 0.25}},
		{"unknown dimension", map[string]any{"q_1536_vec": []float64{9}}, 0, []float32{9}},
		{"ignore shadow column", map[string]any{"q_768_vec_n": []float64{1, 2}}, 0, nil},
		{"missing vector", map[string]any{"content_with_weight": "{}"}, 768, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := VectorFromChunkMap(tc.row, tc.dim)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) || (got == nil) != (tc.want == nil) {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
		})
	}
	mixed := map[string]any{"q_768_vec": []float64{1}, "q_1536_vec": []float64{2}}
	if _, err := VectorFromChunkMap(mixed, 0); err == nil {
		t.Fatal("expected error for multiple embedding vectors")
	}
}
