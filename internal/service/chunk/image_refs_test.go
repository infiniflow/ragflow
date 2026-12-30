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
	"reflect"
	"testing"

	"ragflow/internal/entity"
)

func TestReanchorChunkImagesUsesUniqueUnicodeLines(t *testing.T) {
	existing := map[string]any{"content_with_weight": "前😊\n图 1\n段落\n图 2", "extra": `{"producer":"PDF"}`}
	if err := entity.DecodeStoredChunkExtra(existing); err != nil {
		t.Fatal(err)
	}
	if err := entity.SetChunkImageRefs(existing, []entity.ChunkImageRef{
		{ImageID: "first", TextOffset: 3}, {ImageID: "second", TextOffset: 10},
	}); err != nil {
		t.Fatal(err)
	}
	updated := map[string]any{"content_with_weight": "新增\n前😊\n图 1\n图 2\n图 2"}
	if err := reanchorChunkImages(existing, updated); err != nil {
		t.Fatal(err)
	}
	got := entity.StoredChunkImageRefs(updated)
	want := []entity.ChunkImageRef{
		{ImageID: "first", TextOffset: 6}, {ImageID: "second", TextOffset: 17},
	}
	if !reflect.DeepEqual(got, want) || updated["extra"].(map[string]any)["producer"] != "PDF" {
		t.Fatalf("updated refs = %#v, extra = %#v", got, updated["extra"])
	}
}
