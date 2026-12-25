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

// TestTokenChunker_ChildrenDelimiterDroppedJSON asserts that the JSON-path
// secondary children_delimiters split KEEPS the delimiter on each child's text
// (lossless), while keeping the full source text in "mom".
func TestTokenChunker_ChildrenDelimiterDroppedJSON(t *testing.T) {
	c, err := NewTokenChunker(map[string]any{
		"children_delimiters": []string{"。"},
	})
	if err != nil {
		t.Fatalf("NewTokenChunker: %v", err)
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"name":          "doc.json",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "第一句内容。第二句内容。第三句内容。", "doc_type_kwd": "text"},
		},
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 3 {
		t.Fatalf("chunk count: want 3 got %d (%v)", len(chunks), chunkTexts(chunks))
	}
	// The children delimiter is retained on each child chunk.
	want := []string{"第一句内容。", "第二句内容。", "第三句内容。"}
	const mom = "第一句内容。第二句内容。第三句内容。"
	for i, w := range want {
		got := chunks[i]["text"].(string)
		if got != w {
			t.Errorf("chunk[%d] text: want %q got %q", i, w, got)
		}
		if m, _ := chunks[i]["mom"].(string); m != mom {
			t.Errorf("chunk[%d] mom: want %q got %q", i, mom, m)
		}
	}
}

// TestTokenChunker_ChildrenDelimiterBacktickStripped asserts that a
// backtick-wrapped children_delimiter contributes its INNER content as the
// split pattern (not the literal wrapped token), and the matched delimiter is
// DROPPED from each child (Python-compatible) — consistent with the main
// delimiter list behavior.
func TestTokenChunker_ChildrenDelimiterBacktickStripped(t *testing.T) {
	c, err := NewTokenChunker(map[string]any{
		"delimiter_mode":      "delimiter",
		"delimiters":          []string{"\n"},
		"children_delimiters": []string{"`###`"},
	})
	if err != nil {
		t.Fatalf("NewTokenChunker: %v", err)
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"name": "doc.txt",
		"json": []map[string]any{{"text": "sec one###sec two###sec three", "doc_type_kwd": "text"}},
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	// The children delimiter "###" is dropped from each child.
	want := []string{"sec one", "sec two", "sec three"}
	if len(chunks) != len(want) {
		t.Fatalf("chunk count: want %d got %d (%v)", len(want), len(chunks), chunkTexts(chunks))
	}
	for i, w := range want {
		got := chunks[i]["text"].(string)
		if got != w {
			t.Errorf("chunk[%d] text: want %q got %q", i, w, got)
		}
	}
	// The backtick wrapper is stripped from the PATTERN: the match is on the
	// inner "###", so the surrounding backticks remain as literal text in the
	// child chunks (i.e. "`###`" is not consumed as a whole delimiter).
	c2, _ := NewTokenChunker(map[string]any{
		"delimiter_mode":      "delimiter",
		"delimiters":          []string{"\n"},
		"children_delimiters": []string{"`###`"},
	})
	out2, err := c2.Invoke(t.Context(), nil, map[string]any{
		"name": "doc.txt",
		"json": []map[string]any{{"text": "a `###` b", "doc_type_kwd": "text"}},
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks2, _ := schema.ChunkCarrierToMaps(out2["chunks"])
	// The inner "###" matches and is DROPPED, leaving the surrounding
	// backticks as literal text.
	backtickWrapped := []string{"a `", "` b"}
	if len(chunks2) != len(backtickWrapped) {
		t.Fatalf("backtick literal chunk count: want %d got %d (%v)", len(backtickWrapped), len(chunks2), chunkTexts(chunks2))
	}
	for i, w := range backtickWrapped {
		if got := chunks2[i]["text"].(string); got != w {
			t.Errorf("chunk[%d] text: want %q got %q", i, w, got)
		}
	}
}

func TestTokenChunker_ChildrenDelimiterDroppedText(t *testing.T) {
	c, err := NewTokenChunker(map[string]any{
		"delimiter_mode":      "delimiter",
		"delimiters":          []string{"\n"},
		"children_delimiters": []string{". "},
	})
	if err != nil {
		t.Fatalf("NewTokenChunker: %v", err)
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"name": "doc.txt",
		"json": []map[string]any{{"text": "alpha one. alpha two. alpha three.", "doc_type_kwd": "text"}},
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	// The children delimiter ". " is retained on each child.
	want := []string{"alpha one. ", "alpha two. ", "alpha three."}
	if len(chunks) != len(want) {
		t.Fatalf("chunk count: want %d got %d (%v)", len(want), len(chunks), chunkTexts(chunks))
	}
	for i, w := range want {
		got := chunks[i]["text"].(string)
		if got != w {
			t.Errorf("chunk[%d] text: want %q got %q", i, w, got)
		}
	}
}

func TestTokenChunkerChildOffsets(t *testing.T) {
	const source = "甲@@1\t2\t3\t4\t5##[END]E@@2\t2\t3\t4\t5##cho"
	c, err := NewTokenChunker(map[string]any{"children_delimiters": []string{"`[END]`"}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{"name": "doc.pdf", "json": []map[string]any{
		{"text": source, "doc_type_kwd": "text"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	offset, ok := schema.NumericFromAny(rows[1][schema.ParentOffsetKey])
	if !ok || int(offset) != len("甲[END]") || rows[1]["text"] != "Echo" || rows[0]["mom"] != source || rows[1]["mom"] != source {
		t.Fatal(rows)
	}
}

func TestTokenChunkerChildOffsetAndPDFPosition(t *testing.T) {
	rows := invokeTokenChunks(t, map[string]any{"children_delimiters": []string{"`##`"}}, map[string]any{
		"name": "custom.pdf", "file_type": "pdf", "output_format": "json",
		"json": []map[string]any{
			{"text": "甲###", "doc_type_kwd": "text", "positions": [][]float64{{1, 10, 200, 0, 100}}},
		},
	})
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	offset, ok := schema.NumericFromAny(rows[1][schema.ParentOffsetKey])
	pos := decodeChunkMatrix(t, rows[1]["positions"])
	if !ok || int(offset) != len("甲##") || len(pos) != 1 || pos[0][3] != 75 || pos[0][4] != 100 {
		t.Fatalf("offset=%v positions=%v", offset, pos)
	}
}
