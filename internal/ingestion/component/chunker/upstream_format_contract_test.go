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
	"strings"
	"testing"
)

func TestChunkerNormalizesUnambiguousChunkPayload(t *testing.T) {
	for _, format := range []string{"pdf", "dgn", "rvt", "txt"} {
		t.Run(format, func(t *testing.T) {
			input := map[string]any{"name": "drawing." + format, "file_type": format, "chunks": []map[string]any{{"text": "source element"}}}
			for _, marker := range []string{"", "chunks"} {
				input["output_format"] = marker
				decoded, err := decodeChunkerFromUpstream(input)
				if err != nil || decoded.OutputFormat != schema.PayloadFormatChunks || len(decoded.Chunks) != 1 || decoded.Chunks[0].Text != "source element" {
					t.Fatalf("chunks lost: %+v %v", decoded, err)
				}
			}
			delete(input, "output_format")
			for _, field := range []string{"json", "markdown", "text", "html"} {
				if field == "json" {
					input[field] = []map[string]any{{"text": "another payload"}}
				} else {
					input[field] = "another payload"
				}
				if _, err := decodeChunkerFromUpstream(input); err == nil || !strings.Contains(err.Error(), "output_format is required") {
					t.Fatalf("ambiguous %s payload accepted: %v", field, err)
				}
				delete(input, field)
			}
		})
	}
	for _, payload := range []map[string]any{{"name": "empty.pdf"}, {"name": "empty.pdf", "chunks": []map[string]any{}}, {"name": "source.pdf", "json": []map[string]any{{"text": "source"}}}} {
		if _, err := decodeChunkerFromUpstream(payload); err != nil {
			t.Fatalf("existing empty/JSON default rejected: %v", err)
		}
	}
}
