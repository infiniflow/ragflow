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

package esoscommon

import (
	"encoding/json"
	"testing"
)

func TestChunkSourcePreservesMetaFieldsNumbersAndChunkNumberTypes(t *testing.T) {
	var src ChunkSource
	data := `{
		"id":"doc-1",
		"kb_id":"kb-1",
		"meta_fields":{"knowledgeId":2032273011357839367,"sourceTime":4102415999000},
		"available_int":0,
		"chunk_order_int":100,
		"extra":{"n":42}
	}`
	if err := json.Unmarshal([]byte(data), &src); err != nil {
		t.Fatalf("Unmarshal ChunkSource: %v", err)
	}
	meta, ok := src["meta_fields"].(map[string]any)
	if !ok {
		t.Fatalf("meta_fields = %#v, want map", src["meta_fields"])
	}
	if meta["knowledgeId"] != json.Number("2032273011357839367") {
		t.Fatalf("knowledgeId = %#v (%T), want exact json.Number", meta["knowledgeId"], meta["knowledgeId"])
	}
	if meta["sourceTime"] != json.Number("4102415999000") {
		t.Fatalf("sourceTime = %#v (%T), want exact json.Number", meta["sourceTime"], meta["sourceTime"])
	}
	if got, ok := src["available_int"].(float64); !ok || got != 0 {
		t.Fatalf("available_int = %#v (%T), want float64(0)", src["available_int"], src["available_int"])
	}
	if got, ok := src["chunk_order_int"].(float64); !ok || got != 100 {
		t.Fatalf("chunk_order_int = %#v (%T), want float64(100)", src["chunk_order_int"], src["chunk_order_int"])
	}
	extra, ok := src["extra"].(map[string]any)
	if !ok || extra["n"] != json.Number("42") {
		t.Fatalf("extra = %#v, want json.Number values (upstream chunk object decode)", src["extra"])
	}
}
