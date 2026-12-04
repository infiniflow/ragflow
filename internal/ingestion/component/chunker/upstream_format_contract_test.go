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
	"ragflow/internal/ingestion/component/schema"
	"testing"
)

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
