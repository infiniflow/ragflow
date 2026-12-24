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
	"fmt"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/ingestion/component/schema"
)

func TestTokenCustomCrossItemDelimiter(t *testing.T) {
	for _, tc := range []struct {
		delimiter string
		items     []string
	}{
		{"\n\n", []string{"A\n", "\nB"}},
		{".*\n[]", []string{"A.*", "[]B"}},
		{"段\n落", []string{"A段", "落B"}},
		{"\n", []string{"A ", " B"}},
		{"#", []string{"A", "#", "B"}},
		{"\n\n", []string{"A\n", "\n", "B"}},
	} {
		t.Run(tc.delimiter+strings.Join(tc.items, "|"), func(t *testing.T) {
			var items []map[string]any
			for _, text := range tc.items {
				items = append(items, map[string]any{"text": text, "doc_type_kwd": "text"})
			}
			params := map[string]any{"delimiters": []string{"`" + tc.delimiter + "`"}}
			got := chunkTexts(invokeTokenChunks(t, params, map[string]any{"name": "a.docx", "output_format": "json", "json": items}))
			want := []string{"A", "B"}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %q want %q", got, want)
			}
		})
	}
}

func TestTokenCustomBoundaryBeforeInternalDelimiter(t *testing.T) {
	params := map[string]any{"delimiters": []string{"`a\na`"}}
	got := chunkTexts(invokeTokenChunks(t, params, map[string]any{"name": "a.docx", "output_format": "json", "json": []map[string]any{{"text": "Xa", "doc_type_kwd": "text"}, {"text": "a\naY", "doc_type_kwd": "text"}}}))
	want := chunkTexts(invokeTokenChunks(t, params, map[string]any{"name": "a.txt", "json": []map[string]any{{"text": "Xa\na\naY", "doc_type_kwd": "text"}}}))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestTokenCustomMergedMetadata(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		first := map[string]any{"text": "A", "doc_type_kwd": "text"}
		if conflict {
			first["page_number"] = 1
		}
		got := invokeTokenChunks(t, map[string]any{"delimiters": []string{"`#`"}}, map[string]any{"name": "a.docx", "output_format": "json", "json": []map[string]any{first, {"text": "B", "doc_type_kwd": "text", "page_number": 2, "source": "second"}}})
		if conflict {
			if len(got) != 2 {
				t.Fatalf("conflicting pages merged: %v", got)
			}
		} else {
			if len(got) != 1 || got[0]["source"] != "second" || got[0]["page_number"] == nil {
				t.Fatalf("metadata lost: %v", got)
			}
		}
	}
}

func TestTokenCustomWhitespaceAndTokenParity(t *testing.T) {
	params := map[string]any{"delimiters": []string{"`#`"}}
	for _, text := range []string{" A # B ", " # # ", " A "} {
		jsonChunks := invokeTokenChunks(t, params, map[string]any{"name": "a.docx", "output_format": "json", "json": []map[string]any{{"text": text, "doc_type_kwd": "text"}}})
		textChunks := invokeTokenChunks(t, params, map[string]any{"name": "a.txt", "json": []map[string]any{{"text": text, "doc_type_kwd": "text"}}})
		if !reflect.DeepEqual(chunkTexts(jsonChunks), chunkTexts(textChunks)) {
			t.Fatalf("text mismatch: %v / %v", jsonChunks, textChunks)
		}
		for _, chunk := range jsonChunks {
			if fmt.Sprint(chunk["tk_nums"]) != fmt.Sprint(tokenizeStr(chunk["text"].(string))) {
				t.Fatalf("stale token count: %v", chunk)
			}
		}
	}
}

func TestTokenCustomDelimiterOnlyAndMedia(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{"delimiters": []string{"`#`"}}, map[string]any{"name": "a.docx", "output_format": "json", "json": []map[string]any{
		{"text": "#", "doc_type_kwd": "text"},
		{"text": "A", "doc_type_kwd": "text", "_pdf_positions": [][]int{{1, 0, 10, 0, 10}}},
		{"text": "B", "doc_type_kwd": "text"},
		{"text": "image", "doc_type_kwd": "image", "img_id": "image-id"},
		{"text": "C", "doc_type_kwd": "text"},
	}})
	if want := []string{"A\nB", "image", "C"}; !reflect.DeepEqual(chunkTexts(chunks), want) {
		t.Fatalf("chunks: %v", chunks)
	}
	if chunks[0]["_pdf_positions"] == nil || chunks[1]["img_id"] != "image-id" {
		t.Fatalf("source metadata lost: %v", chunks)
	}
}

func TestTokenCustomEmptyDelimiter(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{"delimiters": []string{"``"}}, map[string]any{"name": "a.docx", "output_format": "json", "json": []map[string]any{{"text": "A", "doc_type_kwd": "text"}}})
	if !reflect.DeepEqual(chunkTexts(chunks), []string{"A"}) {
		t.Fatalf("chunks: %v", chunks)
	}
}

func TestTokenCustomBlankTextPreservesMedia(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{"delimiters": []string{"`#`"}}, map[string]any{"name": "a.docx", "output_format": "json", "json": []map[string]any{{"text": " ", "doc_type_kwd": "text", "img_id": "image-id"}}})
	if len(chunks) != 1 || chunks[0]["img_id"] != "image-id" {
		t.Fatalf("media lost: %v", chunks)
	}
}

func TestMetadataMergePolicies(t *testing.T) {
	source := schema.ChunkDoc{Text: "B", Mom: "parent", Sheet: "sheet", SheetIndex: new(2)}
	t.Run("general fills missing fields", func(t *testing.T) {
		dst := schema.ChunkDoc{Text: "A"}
		mergeGeneralChunk(&dst, source, "\n")
		if dst.Mom != source.Mom || dst.Sheet != source.Sheet || dst.SheetIndex == nil || *dst.SheetIndex != 2 {
			t.Fatalf("metadata lost: %+v", dst)
		}
	})
	t.Run("general retains first values", func(t *testing.T) {
		dst := schema.ChunkDoc{Text: "A", Mom: "original", Sheet: "original", SheetIndex: new(1)}
		mergeGeneralChunk(&dst, source, "\n")
		if dst.Mom != "original" || dst.Sheet != "original" || *dst.SheetIndex != 1 {
			t.Fatalf("metadata overwritten: %+v", dst)
		}
	})
	t.Run("custom rejects without mutation", func(t *testing.T) {
		dst := schema.ChunkDoc{Mom: "original"}
		before := dst
		if mergeChunkMetadata(&dst, source) || !reflect.DeepEqual(dst, before) {
			t.Fatalf("conflict mutated metadata: %+v", dst)
		}
	})
	t.Run("custom fills missing fields", func(t *testing.T) {
		var dst schema.ChunkDoc
		if !mergeChunkMetadata(&dst, source) || dst.Mom != source.Mom || dst.Sheet != source.Sheet || dst.SheetIndex == nil || *dst.SheetIndex != 2 {
			t.Fatalf("metadata lost: %+v", dst)
		}
	})
}
