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

//go:build cgo

package chunker

import (
	"os"
	"strconv"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/media"
	"ragflow/internal/parser/parser"
)

func TestDOCXTableImageIDSurvivesMediaLimitChange(t *testing.T) {
	data, err := os.ReadFile("testdata/docx_table_images.docx")
	if err != nil {
		t.Fatal(err)
	}
	inner, err := NewGeneralChunker(nil)
	if err != nil {
		t.Fatal(err)
	}
	chunker := imageUploadDecorator{inner: inner}
	var fullBudgetID string
	// The first cell contains a 261-byte PNG, the second a 67-byte PNG.
	for _, tc := range []struct{ limit, wantImages int }{{1024, 2}, {100, 1}, {1, 0}} {
		t.Setenv(common.EnvMediaImageMaxBytes, strconv.Itoa(tc.limit))
		ctx := media.WithCache(t.Context(), &chunkerMediaCache{})
		parsed := parser.NewDOCXParser().ParseWithResult(ctx, "samples.docx", data)
		if parsed.Err != nil {
			t.Fatal(parsed.Err)
		}
		if len(parsed.JSON) != 1+tc.wantImages {
			t.Fatalf("limit %d: got %d items, want one table and %d images", tc.limit, len(parsed.JSON), tc.wantImages)
		}
		table := parsed.JSON[0].ToMap()
		_, linked := table["source_table_id"]
		if table["doc_type_kwd"] != "table" || linked != (tc.wantImages > 0) {
			t.Fatalf("limit %d: first item type %v, image link present = %v", tc.limit, table["doc_type_kwd"], linked)
		}
		out, err := chunker.Invoke(ctx, nil, map[string]any{
			"doc_id": testDocID, "file_type": "docx", "name": "samples.docx",
			"output_format": "json", "json": parsed.JSON,
		})
		if err != nil {
			t.Fatal(err)
		}
		var images int
		var secondID string
		for _, ck := range outputChunks(t, out) {
			if ck["doc_type_kwd"] != "image" {
				continue
			}
			images++
			if col, _ := schema.NumericFromAny(ck["column_index"]); col == 2 {
				if order, _ := schema.NumericFromAny(ck["media_order"]); order != 2 {
					t.Errorf("limit %d: second image order = %v, want 2", tc.limit, order)
				}
				secondID, _ = ck["id"].(string)
			}
		}
		if images != tc.wantImages || (images > 0 && secondID == "") {
			t.Fatalf("limit %d: got %d images, second ID %q", tc.limit, images, secondID)
		}
		if images == 2 {
			fullBudgetID = secondID
		} else if images == 1 && secondID != fullBudgetID {
			t.Errorf("limit %d changed second image ID from %s to %s", tc.limit, fullBudgetID, secondID)
		}
	}
}
