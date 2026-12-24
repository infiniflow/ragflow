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

package schema

import "testing"

func TestPickChunks(t *testing.T) {
	chunks := []ChunkDoc{{Text: "chapter-aware"}, {Text: "second"}}
	json := []ChunkDoc{{Text: "raw-parser"}}

	t.Run("prefers chunks when both present", func(t *testing.T) {
		got := PickChunks(chunks, json)
		if len(got) != 2 || got[0].Text != "chapter-aware" {
			t.Fatalf("PickChunks = %v, want the chunks payload", got)
		}
	})

	t.Run("falls back to json when chunks empty", func(t *testing.T) {
		got := PickChunks(nil, json)
		if len(got) != 1 || got[0].Text != "raw-parser" {
			t.Fatalf("PickChunks = %v, want the json payload", got)
		}
	})

	t.Run("empty chunks slice falls back to json", func(t *testing.T) {
		got := PickChunks([]ChunkDoc{}, json)
		if len(got) != 1 || got[0].Text != "raw-parser" {
			t.Fatalf("PickChunks = %v, want the json payload", got)
		}
	})

	t.Run("both empty returns nil", func(t *testing.T) {
		if got := PickChunks(nil, nil); got != nil {
			t.Fatalf("PickChunks = %v, want nil", got)
		}
	})
}
