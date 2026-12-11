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
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
)

// slideChunksOf drives PageChunker.Invoke and returns the emitted maps.
func slideChunksOf(t *testing.T, inputs map[string]any) []map[string]any {
	t.Helper()
	comp, err := NewPageChunker(nil)
	if err != nil {
		t.Fatalf("NewPageChunker: %v", err)
	}
	out, err := comp.Invoke(context.Background(), nil, inputs)
	if err != nil {
		t.Fatalf("PageChunker.Invoke: %v", err)
	}
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok {
		t.Fatalf("chunks not []map[string]any: %T", out["chunks"])
	}
	return chunks
}

// TestPageChunker_OneChunkPerSlide ports rag/app/presentation.py's
// contract: each slide becomes exactly one chunk, and per-slide metadata
// (page_number, image) survives the chunker round-trip.
func TestPageChunker_OneChunkPerSlide(t *testing.T) {
	chunks := slideChunksOf(t, map[string]any{
		"name":          "deck.pptx",
		"output_format": "json",
		"json": []map[string]any{
			{
				"text":         "Slide 1 content",
				"doc_type_kwd": "image",
				"page_number":  float64(1),
				"image":        "base64slide1",
			},
			{
				"text":         "Slide 2 content",
				"doc_type_kwd": "image",
				"page_number":  float64(2),
				"image":        "base64slide2",
			},
			{
				"text":         "Slide 3 content",
				"doc_type_kwd": "image",
				"page_number":  float64(3),
			},
		},
	})

	if len(chunks) != 3 {
		t.Fatalf("expected 3 slides, got %d", len(chunks))
	}

	for i, ck := range chunks {
		wantPage := float64(i + 1)
		if ck["page_number"] != wantPage {
			t.Errorf("slide %d: page_number = %v, want %v", i+1, ck["page_number"], wantPage)
		}
		if ck["doc_type_kwd"] != "image" {
			t.Errorf("slide %d: doc_type_kwd = %v, want image", i+1, ck["doc_type_kwd"])
		}
		if ck["text"] == "" {
			t.Errorf("slide %d: empty text", i+1)
		}
	}

	// Per-slide image attachments must be preserved (the key win over
	// TokenChunker "one", which drops media context).
	if chunks[0]["image"] != "base64slide1" {
		t.Errorf("slide 1: image = %v, want base64slide1", chunks[0]["image"])
	}
	if chunks[1]["image"] != "base64slide2" {
		t.Errorf("slide 2: image = %v, want base64slide2", chunks[1]["image"])
	}
	// A slide with text but no image still yields one chunk.
	if _, ok := chunks[2]["image"]; ok {
		t.Errorf("slide 3: unexpected image key present")
	}
}

// TestPageChunker_Empty yields no chunks when there is no data.
func TestPageChunker_Empty(t *testing.T) {
	chunks := slideChunksOf(t, map[string]any{
		"name":          "deck.pptx",
		"output_format": "json",
		"json":          []map[string]any{},
	})
	if len(chunks) != 0 {
		t.Fatalf("expected 0 chunks for empty input, got %d", len(chunks))
	}
}

// TestPageChunker_NilInput yields no chunks.
func TestPageChunker_NilInput(t *testing.T) {
	chunks := slideChunksOf(t, nil)
	if len(chunks) != 0 {
		t.Fatalf("expected 0 chunks for nil input, got %d", len(chunks))
	}
}

func TestPageChunkerPreservesSlideTableItems(t *testing.T) {
	table := map[string]any{"grid": []any{[]any{map[string]any{"text": "cell"}}}, "header_rows": 1}
	chunks := slideChunksOf(t, map[string]any{"name": "deck.pptx", "output_format": "json", "json": []map[string]any{
		{"text": "Before", "doc_type_kwd": "text", "slide_number": 1},
		{"doc_type_kwd": "table", "slide_number": 1, "source_table_id": "table-1", "table": table},
		{"doc_type_kwd": "image", "slide_number": 1, "parent_table_id": "table-1", "image": "one", "text": "diagram caption"},
		{"doc_type_kwd": "table", "slide_number": 1, "source_table_id": "table-2", "table": table},
		{"doc_type_kwd": "image", "slide_number": 1, "parent_table_id": "table-2", "image": "two"},
		{"text": "After", "doc_type_kwd": "text", "slide_number": 1},
	}})
	if len(chunks) != 1 {
		t.Fatalf("expected 1 merged chunk for slide 1, got %d: %#v", len(chunks), chunks)
	}
	text, _ := chunks[0]["text"].(string)
	for _, want := range []string{"Before", "<th>cell</th>", "diagram caption", "After"} {
		if !strings.Contains(text, want) {
			t.Fatalf("merged slide text missing %q: %q", want, text)
		}
	}
	if chunks[0]["image"] != "one" {
		t.Fatalf("primary slide visual lost: %#v", chunks[0])
	}
	if got := fmt.Sprint(chunks[0]["page_number"]); got != "1" {
		t.Fatalf("page_number = %v, want 1", got)
	}
	if _, leaked := chunks[0]["slide_number"]; leaked {
		t.Fatalf("redundant slide_number should not be emitted after merge: %#v", chunks[0])
	}
}

// TestPageChunkerPreservesTypedSlideTableItems covers the in-memory
// []parser.DocItem leg, which bypasses the JSON-map decode path.
func TestPageChunkerPreservesTypedSlideTableItems(t *testing.T) {
	table := &entity.TableData{
		Grid:       [][]entity.TableCell{{{Text: "cell"}}},
		HeaderRows: 1,
	}
	maps := []map[string]any{
		{"text": "Before", "doc_type_kwd": "text", "slide_number": 1},
		{"doc_type_kwd": "table", "slide_number": 1, "source_table_id": "table-1", "table": table},
		{"doc_type_kwd": "image", "slide_number": 1, "parent_table_id": "table-1", "image": "one"},
	}
	chunks := slideChunksOf(t, map[string]any{
		"name": "deck.pptx", "output_format": "json", "json": parser.MapsToItems(maps),
	})
	if len(chunks) != 1 {
		t.Fatalf("chunks = %d, want 1 merged slide chunk: %#v", len(chunks), chunks)
	}
	text, _ := chunks[0]["text"].(string)
	if !strings.Contains(text, "Before") || !strings.Contains(text, "<th>cell</th>") {
		t.Fatalf("merged typed slide text missing content: %q", text)
	}
	if got := fmt.Sprint(chunks[0]["page_number"]); got != "1" {
		t.Fatalf("page_number = %v, want 1", got)
	}
}

func TestPageChunker_MergesMultipleSlidesAndSplitsOversizedSlide(t *testing.T) {
	longPara1 := strings.Repeat("alpha ", 22)
	longPara2 := strings.Repeat("beta ", 22)
	items := []schema.ChunkDoc{
		{Text: "Slide 1 Title", DocType: "text", Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`1`)}},
		{Text: "Slide 1 Point", DocType: "text", Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`1`)}},
		{Text: "", DocType: "text", Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`2`)}}, // blank slide skipped
		{Text: "Big Slide Title", DocType: "text", Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`3`)}},
		{Text: longPara1, DocType: "text", Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`3`)}},
		{Text: longPara2, DocType: "text", Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`3`)}},
	}
	chunks := mergeSlideItems(items, 30)
	if len(chunks) < 3 {
		t.Fatalf("expected slide 1 (1 chunk) + split slide 3 (>=2 chunks), got %d: %#v", len(chunks), chunks)
	}
	if chunks[0].PageNumber == nil || *chunks[0].PageNumber != 1 || chunks[0].Text != "Slide 1 Title\nSlide 1 Point" {
		t.Fatalf("slide 1 chunk unexpected: %#v", chunks[0])
	}
	for i := 1; i < len(chunks); i++ {
		if chunks[i].PageNumber == nil || *chunks[i].PageNumber != 3 {
			t.Fatalf("sub-chunk %d page_number = %v, want 3", i, chunks[i].PageNumber)
		}
		if !strings.HasPrefix(chunks[i].Text, "Big Slide Title") {
			t.Fatalf("sub-chunk %d missing slide heading prefix: %q", i, chunks[i].Text)
		}
		if tokenizeStr(chunks[i].Text) > 30 {
			t.Errorf("sub-chunk %d exceeded token budget 30: got %d tokens (%q)", i, tokenizeStr(chunks[i].Text), chunks[i].Text)
		}
	}
}

func TestPageChunker_IdenticalTextSlidesGetDistinctChunkIDs(t *testing.T) {
	inner, err := NewPageChunker(nil)
	if err != nil {
		t.Fatalf("NewPageChunker: %v", err)
	}
	comp := &imageUploadDecorator{inner: inner}

	inputs := map[string]any{
		"name":          "deck.pptx",
		"doc_id":        "doc-ppt-same-title",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "Architecture", "doc_type_kwd": "text", "slide_number": 1},
			{"text": "", "doc_type_kwd": "image", "slide_number": 1, "image": "img-slide-1"},
			{"text": "Architecture", "doc_type_kwd": "text", "slide_number": 2},
			{"text": "", "doc_type_kwd": "image", "slide_number": 2, "image": "img-slide-2"},
		},
	}
	out, err := comp.Invoke(context.Background(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok || len(chunks) != 2 {
		t.Fatalf("expected 2 slide chunks, got %#v", out["chunks"])
	}
	if chunks[0]["id"] == "" || chunks[1]["id"] == "" {
		t.Fatalf("expected non-empty chunk IDs: %#v", chunks)
	}
	if chunks[0]["id"] == chunks[1]["id"] {
		t.Fatalf("identical-text slides collided on chunk id %q", chunks[0]["id"])
	}
}

func TestPageChunker_SplitsOversizedSingleLineAndTableWithinBudget(t *testing.T) {
	const budget = 80
	longSingleLine := strings.Repeat("tokenword ", 100)
	grid := [][]entity.TableCell{{{Text: "Key"}, {Text: "Value"}}}
	for i := 0; i < 12; i++ {
		grid = append(grid, []entity.TableCell{{Text: fmt.Sprintf("row_%d", i)}, {Text: fmt.Sprintf("val_%d", i)}})
	}
	td := &entity.TableData{Grid: grid, HeaderRows: 1}

	items := []schema.ChunkDoc{
		{Text: "Slide Heading", DocType: "text", Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`1`)}},
		{Text: longSingleLine, DocType: "text", Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`1`)}},
		{DocType: "table", TableData: td, Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`1`)}},
	}
	chunks := mergeSlideItems(items, budget)
	if len(chunks) < 4 {
		t.Fatalf("expected oversized single-line text + table to split into >=4 chunks, got %d", len(chunks))
	}
	tableChunks := 0
	for i, ck := range chunks {
		if tokenizeStr(ck.Text) > budget {
			t.Errorf("chunk %d exceeded budget %d: got %d tokens", i, budget, tokenizeStr(ck.Text))
		}
		if strings.Contains(ck.Text, "<th>Key</th>") {
			tableChunks++
		}
	}
	if tableChunks < 2 {
		t.Errorf("expected oversized table to split across >=2 chunks repeating header, got %d", tableChunks)
	}
}

// TestPageChunker_PrefersChunksOverJSON pins the shared payload contract: when
// an upstream chunker's chunks and the parser's raw json are both present, the
// chunker-produced chunks win (the #16812 class of bug).
func TestPageChunker_PrefersChunksOverJSON(t *testing.T) {
	chunks := slideChunksOf(t, map[string]any{
		"name":   "deck.pptx",
		"chunks": []map[string]any{{"text": "CURRENT", "doc_type_kwd": "text"}},
		"json":   []map[string]any{{"text": "STALE", "doc_type_kwd": "text"}},
	})
	if len(chunks) != 1 {
		t.Fatalf("chunks = %d, want 1", len(chunks))
	}
	if text, _ := chunks[0]["text"].(string); text != "CURRENT" {
		t.Fatalf("chunk text = %q, want CURRENT (chunks must win over json)", text)
	}
}
