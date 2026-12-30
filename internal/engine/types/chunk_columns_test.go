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

package types

import (
	"maps"
	"testing"
)

func TestScopedCondition(t *testing.T) {
	original := map[string]any{"id": "one", "kb_id": "other"}
	got := ScopedCondition(original, "chunk", "kb")
	if !maps.Equal(got, map[string]any{"id": "one", "kb_id": "kb"}) || original["kb_id"] != "other" {
		t.Fatalf("filter=%v, input=%v", got, original)
	}
	if memory := ScopedCondition(nil, "memory", "mem"); !maps.Equal(memory, map[string]any{"memory_id": "mem"}) {
		t.Fatalf("memory=%v", memory)
	}
	if skill := ScopedCondition(nil, "skill", "skill"); len(skill) != 0 {
		t.Fatalf("skill=%v", skill)
	}
}

func TestRejectChunkObjectsIgnoresOrdinaryFields(t *testing.T) {
	if err := RejectChunkObjects("sql", "chunk", map[string]any{"extra": map[string]any{"note": "keep"}, "tag_feas": map[string]int{"a": 1}}); err != nil {
		t.Fatal(err)
	}
	for _, key := range ChunkObjectColumns() {
		for _, kind := range []string{"memory", "skill", "metadata"} {
			if err := RejectChunkObjects("sql", kind, map[string]any{key: "other"}); err != nil {
				t.Error(err)
			}
		}
	}
}
