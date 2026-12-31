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

package entity

import (
	"reflect"
	"testing"
)

func TestChunkImageRefsRoundTrip(t *testing.T) {
	refs := []ChunkImageRef{
		{ImageID: "kb-image-1", TextOffset: 4, Caption: "图 1", Page: 1},
		{ImageID: "kb-image-2", TextOffset: 9},
	}
	row := map[string]any{"extra": map[string]any{"producer": "pdf"}}
	if err := SetChunkImageRefs(row, refs); err != nil {
		t.Fatal(err)
	}
	stored, err := EncodeChunkExtra(row["extra"])
	if err != nil {
		t.Fatal(err)
	}
	row["extra"] = stored
	if err := DecodeStoredChunkExtra(row); err != nil {
		t.Fatal(err)
	}
	if got := StoredChunkImageRefs(row); !reflect.DeepEqual(got, refs) {
		t.Errorf("stored refs = %#v, want %#v", got, refs)
	}
	if got := row["extra"].(map[string]any)["producer"]; got != "pdf" {
		t.Errorf("extra producer = %v", got)
	}
}

func TestSetChunkImageRefsPreservesInvalidExtra(t *testing.T) {
	row := map[string]any{"extra": "invalid"}
	if err := SetChunkImageRefs(row, nil); err == nil || row["extra"] != "invalid" {
		t.Fatalf("extra=%#v err=%v", row["extra"], err)
	}
}
