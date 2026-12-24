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

package component

import (
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/parser/parser"
)

func TestParserComponentInvokeUsesCachedOutput(t *testing.T) {
	store := newMemCacheStore()
	component := &ParserComponent{setups: defaultSetups(), cache: store}
	inputs := map[string]any{
		"binary": "hello world",
		"name":   "notes.txt",
		"doc_id": "doc-cache-1",
	}
	out, err := component.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("first Invoke: %v", err)
	}
	items := parser.ItemsToMaps(out["json"].([]parser.DocItem))
	if len(items) != 1 || items[0]["text"] != "hello world" {
		t.Fatalf("first output = %#v", items)
	}
	if len(store.data) != 1 {
		t.Fatalf("parser cache entries = %d, want 1", len(store.data))
	}

	// Replace the cached value with a sentinel: a cache hit must return it
	// without invoking the parser again.
	for key := range store.data {
		store.data[key] = `{"version":1,"file_type":"txt","json":[{"text":"cached text","doc_type_kwd":"text"}]}`
	}
	out, err = component.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("cached Invoke: %v", err)
	}
	items = parser.ItemsToMaps(out["json"].([]parser.DocItem))
	if len(items) != 1 || items[0]["text"] != "cached text" {
		t.Fatalf("cached output = %#v, want sentinel cached text", items)
	}

	// Different content must miss the cache and add a new entry.
	inputs["binary"] = "different content"
	out, err = component.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("changed-content Invoke: %v", err)
	}
	items = parser.ItemsToMaps(out["json"].([]parser.DocItem))
	if len(items) != 1 || items[0]["text"] != "different content" {
		t.Fatalf("changed-content output = %#v", items)
	}
	if len(store.data) != 2 {
		t.Fatalf("parser cache entries after changed content = %d, want 2", len(store.data))
	}
}

func TestParserCachePayloadRoundTripsTableItem(t *testing.T) {
	out := map[string]any{
		"file_type": "csv",
		"json": []parser.DocItem{parser.TableItem{
			Table: &entity.TableData{
				Grid:       [][]entity.TableCell{{{Text: "a"}, {Text: "b"}}},
				HeaderRows: 1,
			},
			Sheet: "Sheet1",
		}},
	}
	payload, err := encodeParserCachePayload(out, nil)
	if err != nil {
		t.Fatalf("encodeParserCachePayload: %v", err)
	}
	decoded, _, ok := decodeParserCachePayload(payload, "data.csv", "English", "doc-1", "", "")
	if !ok {
		t.Fatal("decodeParserCachePayload rejected payload")
	}
	items, ok := decoded["json"].([]parser.DocItem)
	if !ok || len(items) != 1 {
		t.Fatalf("decoded json = %#v", decoded["json"])
	}
	mapped := items[0].ToMap()
	table, ok := mapped["table"].(*entity.TableData)
	if !ok || table == nil || len(table.Grid) != 1 || table.Grid[0][1].Text != "b" {
		t.Fatalf("decoded table = %#v", mapped["table"])
	}
}
