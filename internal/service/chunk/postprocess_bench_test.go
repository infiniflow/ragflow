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

import "testing"

// BenchmarkProjectMergeRoundTrip guards the per-chunk field projection and
// merge, which runs on every edited chunk. It must stay allocation-light.
func BenchmarkProjectMergeRoundTrip(b *testing.B) {
	row := map[string]interface{}{
		"id":                  "c1",
		"doc_id":              "d1",
		"kb_id":               "kb1",
		"chunk_order_int":     7,
		"content_with_weight": "the chunk body with some words in it",
		"important_kwd":       []interface{}{"foo", "bar", "baz"},
		"question_kwd":        []string{"q1", "q2"},
		"content_ltks":        "old tokens",
	}
	out := map[string]any{
		"text":            "the chunk body with some words in it",
		"content_ltks":    "new tokens",
		"content_sm_ltks": "new fine tokens",
		"q_4_vec":         []float64{1, 2, 3, 4},
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		projected := ProjectEngineRowToChunk(row)
		_ = MergeChunkIntoEngineRow(row, projected)
		_ = MergeChunkIntoEngineRow(row, out)
	}
}
