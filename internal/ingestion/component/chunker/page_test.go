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
	chunks := buildSlideChunks(items, 30, false)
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
	chunks := buildSlideChunks(items, budget, false)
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

func TestPageChunker_SkipsUnrenderableMetafileMediaRefs(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "Slide 1", DocType: "text", Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`1`)}},
		{DocType: "image", MediaRef: &entity.MediaRef{SHA256: "valid-png", MIME: "image/png", Size: 20_000}, Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`1`)}},
		{DocType: "image", MediaRef: &entity.MediaRef{SHA256: "broken-emf", MIME: "image/x-emf", Size: 200_000}, Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`1`)}},
		{Text: "Slide 2", DocType: "text", Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`2`)}},
		{DocType: "image", MediaRef: &entity.MediaRef{SHA256: "only-emf", MIME: "image/x-emf", Size: 150_000}, Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`2`)}},
	}
	chunks := buildSlideChunks(items, defaultMaxSlideChunkTokens, false)
	if len(chunks) != 2 {
		t.Fatalf("chunks = %d, want 2", len(chunks))
	}
	if chunks[0].MediaRef == nil || chunks[0].MediaRef.SHA256 != "valid-png" {
		t.Fatalf("slide 1 media_ref = %+v, want valid-png (larger unrenderable EMF must not shadow PNG)", chunks[0].MediaRef)
	}
	if chunks[1].MediaRef != nil {
		t.Fatalf("slide 2 media_ref = %+v, want nil (unrenderable EMF must not emit broken img_id)", chunks[1].MediaRef)
	}
}

func TestPageChunker_InvokeSplitsOversizedSlideTable(t *testing.T) {
	grid := [][]entity.TableCell{{{Text: "Metric"}, {Text: "Description"}}}
	longCell := strings.Repeat("quarterly revenue projection ", 8)
	for i := 0; i < 120; i++ {
		grid = append(grid, []entity.TableCell{
			{Text: fmt.Sprintf("KPI_%03d", i)},
			{Text: fmt.Sprintf("Row %03d: %s", i, longCell)},
		})
	}
	td := &entity.TableData{Grid: grid, HeaderRows: 1}

	// Drive through Invoke so decodeChunkerFromUpstream + materializeTableText
	// run exactly as in production. Also include a second table item carrying
	// genuine extra text alongside TableData to verify neither is dropped.
	smallTD := &entity.TableData{
		Grid: [][]entity.TableCell{
			{{Text: "ColA"}, {Text: "ColB"}},
			{{Text: "v1"}, {Text: "v2"}},
		},
		HeaderRows: 1,
	}
	chunks := slideChunksOf(t, map[string]any{
		"name":          "deck.pptx",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "Financial Overview", "doc_type_kwd": "text", "slide_number": 1},
			{"doc_type_kwd": "table", "slide_number": 1, "table": td},
			{"text": "Footnote before table", "doc_type_kwd": "table", "slide_number": 2, "table": smallTD},
		},
	})

	slide1TableChunks := 0
	var slide2Text string
	for i, ck := range chunks {
		text, _ := ck["text"].(string)
		page := fmt.Sprint(ck["page_number"])
		switch page {
		case "1":
			if tok := tokenizeStr(text); tok > defaultMaxSlideChunkTokens {
				t.Errorf("slide 1 chunk %d exceeded %d tokens: got %d", i, defaultMaxSlideChunkTokens, tok)
			}
			if strings.Contains(text, "<table>") {
				slide1TableChunks++
				if !strings.Contains(text, "<th>Metric</th><th>Description</th>") {
					t.Errorf("slide 1 table chunk %d missing repeated header row: %q", i, text)
				}
				if !strings.Contains(text, "</table>") {
					t.Errorf("slide 1 table chunk %d missing closing </table> wrapper: %q", i, text)
				}
			}
		case "2":
			slide2Text = text
		default:
			t.Errorf("unexpected page_number %q on chunk %d", page, i)
		}
	}
	if slide1TableChunks < 2 {
		t.Fatalf("expected oversized slide 1 table to split across >=2 HTML table chunks through Invoke, got %d (total chunks=%d)", slide1TableChunks, len(chunks))
	}
	if !strings.Contains(slide2Text, "Footnote before table") || !strings.Contains(slide2Text, "<th>ColA</th><th>ColB</th>") {
		t.Fatalf("slide 2 must keep genuine extra text alongside TableData: %q", slide2Text)
	}
}

func TestPageChunker_FirstUnitReservesHeadingBudget(t *testing.T) {
	// Single text item containing heading + 2048 words (the exact shape
	// buildPPTXJSONSections emits for a text-only slide).
	body := strings.TrimSpace(strings.Repeat("hello ", defaultMaxSlideChunkTokens))
	items := []schema.ChunkDoc{{
		Text:    "Title\n" + body,
		DocType: "text",
		Extra:   map[string]json.RawMessage{"slide_number": json.RawMessage(`1`)},
	}}
	chunks := buildSlideChunks(items, defaultMaxSlideChunkTokens, false)
	if len(chunks) < 2 {
		t.Fatalf("expected >=2 chunks for Title + 2048 words, got %d", len(chunks))
	}
	for i, ck := range chunks {
		if !strings.HasPrefix(ck.Text, "Title\n") {
			t.Errorf("chunk %d missing heading prefix: %q", i, ck.Text[:min(40, len(ck.Text))])
		}
		if tok := tokenizeStr(ck.Text); tok > defaultMaxSlideChunkTokens {
			t.Errorf("chunk %d exceeded %d tokens: got %d", i, defaultMaxSlideChunkTokens, tok)
		}
	}
}

func TestPageChunker_ImageOnlySlidesAndLiteralSuffixChunkIDsNeverCollide(t *testing.T) {
	inner, err := NewPageChunker(nil)
	if err != nil {
		t.Fatalf("NewPageChunker: %v", err)
	}
	comp := &imageUploadDecorator{inner: inner}

	sharedRef := &entity.MediaRef{
		Format: "pptx",
		Kind:   entity.MediaKindKV,
		Scope:  "scope-1",
		SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		MIME:   "image/png",
		Size:   100_000,
	}

	// Case 1: Two textless image-only slides reusing the same MediaRef must get distinct IDs.
	out, err := comp.Invoke(context.Background(), nil, map[string]any{
		"name":          "deck.pptx",
		"doc_id":        "doc-image-only",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "", "doc_type_kwd": "image", "slide_number": 1, "media_ref": sharedRef},
			{"text": "", "doc_type_kwd": "image", "slide_number": 2, "media_ref": sharedRef},
		},
	})
	if err != nil {
		t.Fatalf("Invoke image-only: %v", err)
	}
	imgChunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok || len(imgChunks) != 2 {
		t.Fatalf("expected 2 image-only slide chunks, got %#v", out["chunks"])
	}
	if imgChunks[0]["id"] == "" || imgChunks[1]["id"] == "" || imgChunks[0]["id"] == imgChunks[1]["id"] {
		t.Fatalf("image-only slides collided on chunk id: %v vs %v", imgChunks[0]["id"], imgChunks[1]["id"])
	}

	// Case 2: Page-scoped literal text ["A", "A:1", "A"] on the same page must get 3 distinct IDs.
	out2, err := comp.Invoke(context.Background(), nil, map[string]any{
		"name":          "deck.pptx",
		"doc_id":        "doc-literal-suffix",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "A", "doc_type_kwd": "text", "page_number": 1},
			{"text": "A:1", "doc_type_kwd": "text", "page_number": 1},
			{"text": "A", "doc_type_kwd": "text", "page_number": 1},
		},
	})
	if err != nil {
		t.Fatalf("Invoke literal-suffix: %v", err)
	}
	litChunks, ok := schema.ChunkCarrierToMaps(out2["chunks"])
	if !ok || len(litChunks) != 3 {
		t.Fatalf("expected 3 chunks, got %#v", out2["chunks"])
	}
	ids := map[any]bool{}
	for _, ck := range litChunks {
		if ck["id"] == "" {
			t.Fatalf("empty id in %#v", ck)
		}
		if ids[ck["id"]] {
			t.Fatalf("chunk ID collision across [A, A:1, A]: %#v", litChunks)
		}
		ids[ck["id"]] = true
	}
}

func TestPageChunker_MediaRefClearsInlineImageAndSkipsEmptyDecorativeSlide(t *testing.T) {
	realRef := &entity.MediaRef{SHA256: "real-diagram", MIME: "image/png", Size: 40_000}
	items := []schema.ChunkDoc{
		// Slide 1: inline image arrives before MediaRef -> MediaRef must win AND clear inlineImage.
		{Text: "Architecture", DocType: "text", Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`1`)}},
		{DocType: "image", Image: "inline-stale", Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`1`)}},
		{DocType: "image", MediaRef: realRef, Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`1`)}},
		// Slide 2: image item whose decorative media was stripped by VLM (NONE) and has no text -> skipped.
		{DocType: "image", Extra: map[string]json.RawMessage{"slide_number": json.RawMessage(`2`)}},
	}
	chunks := buildSlideChunks(items, defaultMaxSlideChunkTokens, false)
	if len(chunks) != 1 {
		t.Fatalf("chunks = %d, want 1 (slide 2 stripped decorative-only skipped)", len(chunks))
	}
	if chunks[0].MediaRef == nil || chunks[0].MediaRef.SHA256 != "real-diagram" {
		t.Fatalf("slide 1 media_ref = %+v, want real-diagram", chunks[0].MediaRef)
	}
	if chunks[0].Image != "" {
		t.Fatalf("slide 1 inline image = %q, want empty when MediaRef wins", chunks[0].Image)
	}
}

func TestPageChunker_InvokeSplitsRowspanTableWithinBudget(t *testing.T) {
	// Short header + 3 data rows of ~900 tokens each, with a rowspan=2
	// spanning data rows 2-3. Row 1 fits alone (~900) and rows 2-3 fit together
	// (~1,800), so budgeting complete span groups must cut after row 1 and keep
	// every emitted chunk (including slide heading + repeated header) <= 2,048.
	row1Text := strings.TrimSpace(strings.Repeat("alpha ", 880))
	row2Text := strings.TrimSpace(strings.Repeat("beta ", 880))
	row3Text := strings.TrimSpace(strings.Repeat("gamma ", 880))
	td := &entity.TableData{
		HeaderRows: 1,
		Grid: [][]entity.TableCell{
			{{Text: "Stage", RowSpan: 1, ColSpan: 1}, {Text: "Details", RowSpan: 1, ColSpan: 1}},
			{{Text: "Stage 1", RowSpan: 1, ColSpan: 1}, {Text: row1Text, RowSpan: 1, ColSpan: 1}},
			{{Text: "Stage 2-3", RowSpan: 2, ColSpan: 1}, {Text: row2Text, RowSpan: 1, ColSpan: 1}},
			{{Covered: true, OriginRow: 2, OriginCol: 0}, {Text: row3Text, RowSpan: 1, ColSpan: 1}},
		},
	}

	chunks := slideChunksOf(t, map[string]any{
		"name":          "deck.pptx",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "Deployment Runbook", "doc_type_kwd": "text", "slide_number": 1},
			{"doc_type_kwd": "table", "slide_number": 1, "table": td},
		},
	})
	if len(chunks) != 2 {
		t.Fatalf("expected 2 split chunks (cut after row 1), got %d", len(chunks))
	}
	for i, ck := range chunks {
		text, _ := ck["text"].(string)
		if got := fmt.Sprint(ck["page_number"]); got != "1" {
			t.Errorf("chunk %d page_number = %q, want 1", i, got)
		}
		if !strings.HasPrefix(text, "Deployment Runbook\n") {
			t.Errorf("chunk %d missing slide heading prefix: %q", i, text[:min(40, len(text))])
		}
		if !strings.Contains(text, "<th>Stage</th><th>Details</th>") || !strings.Contains(text, "</table>") {
			t.Errorf("chunk %d missing valid table wrapper or repeated header", i)
		}
		if tok := tokenizeStr(text); tok > defaultMaxSlideChunkTokens {
			t.Errorf("chunk %d exceeded %d tokens: got %d", i, defaultMaxSlideChunkTokens, tok)
		}
	}
	text0, _ := chunks[0]["text"].(string)
	text1, _ := chunks[1]["text"].(string)
	if !strings.Contains(text0, "Stage 1") || strings.Contains(text0, "Stage 2-3") {
		t.Errorf("chunk 0 should contain only row 1, got prefix %q", text0[:min(120, len(text0))])
	}
	if !strings.Contains(text1, `rowspan="2"`) || !strings.Contains(text1, "Stage 2-3") || !strings.Contains(text1, "beta") || !strings.Contains(text1, "gamma") {
		t.Errorf("chunk 1 should keep spanned rows 2-3 intact with rowspan=2")
	}
}

func TestPageChunker_InvokeRetainsReusedDiagramOnThreeTitledSlides(t *testing.T) {
	sharedRef := &entity.MediaRef{
		Format: "pptx",
		Kind:   entity.MediaKindKV,
		Scope:  "scope-reused",
		SHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		MIME:   "image/png",
		Size:   12_000,
	}
	chunks := slideChunksOf(t, map[string]any{
		"name":          "deck.pptx",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "Step 1", "doc_type_kwd": "text", "slide_number": 1},
			{"text": "Diagram details for Step 1", "doc_type_kwd": "image", "slide_number": 1, "media_ref": sharedRef},
			{"text": "Step 2", "doc_type_kwd": "text", "slide_number": 2},
			{"text": "Diagram details for Step 2", "doc_type_kwd": "image", "slide_number": 2, "media_ref": sharedRef},
			{"text": "Step 3", "doc_type_kwd": "text", "slide_number": 3},
			{"text": "Diagram details for Step 3", "doc_type_kwd": "image", "slide_number": 3, "media_ref": sharedRef},
		},
	})
	if len(chunks) != 3 {
		t.Fatalf("chunks = %d, want 3", len(chunks))
	}
	for i, ck := range chunks {
		wantTitle := fmt.Sprintf("Step %d", i+1)
		text, _ := ck["text"].(string)
		if !strings.Contains(text, wantTitle) || !strings.Contains(text, "Diagram details for "+wantTitle) {
			t.Errorf("slide %d chunk missing title or diagram description: %q", i+1, text)
		}
		if ref := entity.MediaRefFromAny(ck["media_ref"]); ref == nil || ref.SHA256 != sharedRef.SHA256 {
			t.Errorf("slide %d chunk lost reused diagram media_ref: %#v", i+1, ck["media_ref"])
		}
	}
}

func TestPageChunker_InvokeMixedUseDecorativeCoverAndSubstantiveExercise(t *testing.T) {
	sharedRef := &entity.MediaRef{
		Format: "pptx",
		Kind:   entity.MediaKindKV,
		Scope:  "scope-photo-lesson",
		SHA256: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		MIME:   "image/png",
		Size:   50_000,
	}
	// Simulates post-VLM items for a deck reusing the same photo on cover
	// (stripped as DECORATIVE), divider (stripped as DECORATIVE), and exercise
	// (retained with factual VLM description and media_ref).
	chunks := slideChunksOf(t, map[string]any{
		"name":          "lesson.pptx",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "Photography Lesson", "doc_type_kwd": "text", "slide_number": 1},
			{"text": "", "doc_type_kwd": "image", "slide_number": 1},
			{"text": "Section 1: Lighting", "doc_type_kwd": "text", "slide_number": 2},
			{"text": "", "doc_type_kwd": "image", "slide_number": 2},
			{"text": "Identify the light source and the direction of the shadows.", "doc_type_kwd": "text", "slide_number": 3},
			{"text": "Light enters from the upper left, casting long shadows toward the lower right.", "doc_type_kwd": "image", "slide_number": 3, "media_ref": sharedRef},
		},
	})
	if len(chunks) != 3 {
		t.Fatalf("chunks = %d, want 3", len(chunks))
	}
	if chunks[0]["media_ref"] != nil || chunks[1]["media_ref"] != nil {
		t.Fatalf("decorative cover/divider should not carry media_ref: slide1=%#v slide2=%#v", chunks[0]["media_ref"], chunks[1]["media_ref"])
	}
	exText, _ := chunks[2]["text"].(string)
	if !strings.Contains(exText, "Identify the light source") || !strings.Contains(exText, "upper left") {
		t.Fatalf("exercise slide chunk missing title or factual description: %q", exText)
	}
	if ref := entity.MediaRefFromAny(chunks[2]["media_ref"]); ref == nil || ref.SHA256 != sharedRef.SHA256 {
		t.Fatalf("exercise slide chunk lost media_ref: %#v", chunks[2]["media_ref"])
	}
}
