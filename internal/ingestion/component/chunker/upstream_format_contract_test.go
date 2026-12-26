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

package chunker

import (
	"encoding/json"
	"reflect"
	"strconv"
	"testing"

	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
)

func TestChunkerParserItemsMatchWire(t *testing.T) {
	items := []parser.DocItem{
		nil,
		parser.TextItem{Text: "段落", Extra: map[string]any{
			"ck_type": "old", "content_with_weight": "stale", "questions": []string{"why"},
			"positions": [][]int{{1, 2, 3, 4, 5}}, "extension": []int{1, 2},
		}},
		parser.ImageItem{Text: "figure", Image: "data:image/png;base64,AA=="},
	}
	projected, _, err := schema.ChunkDocsFromDocItem(items)
	if err != nil {
		t.Fatal(err)
	}
	for _, alias := range []bool{false, true} {
		input := map[string]any{"name": "x.pdf", "json": items}
		wire := map[string]any{"name": "x.pdf", "json": projected}
		if alias {
			input["JSON"] = []map[string]any{{"text": "other"}}
			wire["JSON"] = input["JSON"]
		}
		raw, err := json.Marshal(wire)
		if err != nil {
			t.Fatal(err)
		}
		var want schema.ChunkerFromUpstream
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatal(err)
		}
		got, err := decodeChunkerFromUpstream(input)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("alias=%v: got %#v, %v; want %#v", alias, got, err, want)
		}
		got.JSONResult[0].Questions[0] = "changed"
		if q := items[1].(parser.TextItem).Extra["questions"].([]string)[0]; q != "why" {
			t.Fatal("decoded chunk mutated the parser item")
		}
	}
}

func BenchmarkChunkerDecodeParserItems(b *testing.B) {
	items := make([]parser.DocItem, 50000)
	for i := range items {
		items[i] = parser.TextItem{Text: "paragraph " + strconv.Itoa(i)}
	}
	input := map[string]any{"name": "many-paragraphs.docx", "json": items}
	b.ReportAllocs()
	for b.Loop() {
		got, err := decodeChunkerFromUpstream(input)
		if err != nil || len(got.JSONResult) != len(items) {
			b.Fatalf("decoded %d parser items: %v", len(got.JSONResult), err)
		}
	}
}

func TestChunkerSelectsPayloadByShape(t *testing.T) {
	for _, format := range []string{"pdf", "dwg", "dwt", "dxf", "dxfb", "txt"} {
		t.Run(format, func(t *testing.T) {
			input := map[string]any{"name": "drawing." + format, "file_type": format, "chunks": []map[string]any{{"text": "source element"}}}
			for _, marker := range []string{"", "chunks"} {
				input["output_format"] = marker
				decoded, err := decodeChunkerFromUpstream(input)
				if err != nil {
					t.Fatal(err)
				}
				units := schema.PickChunks(decoded.Chunks, decoded.JSONResult)
				if len(units) != 1 || units[0].Text != "source element" {
					t.Fatalf("chunks lost: %+v", decoded)
				}
			}
			delete(input, "output_format")
			input["json"] = []map[string]any{{"text": "parser payload"}}
			decoded, err := decodeChunkerFromUpstream(input)
			if err != nil {
				t.Fatal(err)
			}
			units := schema.PickChunks(decoded.Chunks, decoded.JSONResult)
			if len(units) != 1 || units[0].Text != "source element" {
				t.Fatalf("upstream chunk priority changed: %+v", decoded)
			}
			delete(input, "chunks")
			decoded, err = decodeChunkerFromUpstream(input)
			if err != nil {
				t.Fatal(err)
			}
			units = schema.PickChunks(decoded.Chunks, decoded.JSONResult)
			if len(units) != 1 || units[0].Text != "parser payload" {
				t.Fatalf("parser payload lost: %+v", decoded)
			}
		})
	}
	for _, payload := range []map[string]any{{"name": "empty.pdf"}, {"name": "empty.pdf", "chunks": []map[string]any{}}} {
		decoded, err := decodeChunkerFromUpstream(payload)
		if err != nil || len(schema.PickChunks(decoded.Chunks, decoded.JSONResult)) != 0 {
			t.Fatalf("empty payload changed: %+v %v", decoded, err)
		}
	}
}
