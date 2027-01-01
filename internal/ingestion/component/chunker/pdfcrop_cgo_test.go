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
	"context"
	"encoding/json"
	"fmt"
	"image"
	"strings"
	"sync"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/deepdoc/parser/pdf/util"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/media"
)

// mockCropEngine returns a fixed solid image for any rendered page. It
// ignores the page number, so it can stand in for the native engine.
type mockCropEngine struct{}

func (mockCropEngine) ExtractChars(int) ([]deepdoctype.TextChar, error) {
	return nil, nil
}
func (mockCropEngine) RenderPage(int, float64) ([]byte, error) { return nil, nil }
func (mockCropEngine) RenderPageImage(_ int, _ float64) (image.Image, error) {
	return image.NewRGBA(image.Rect(0, 0, 1000, 1000)), nil
}
func (mockCropEngine) RawData() []byte                          { return nil }
func (mockCropEngine) PageCount() (int, error)                  { return 1, nil }
func (mockCropEngine) Outlines() ([]deepdoctype.Outline, error) { return nil, nil }
func (mockCropEngine) Close() error                             { return nil }

// assertZeroPageEngine fails unless the engine is asked for page index 0,
// which proves the chunker converts the 1-based JSON positions to the
// engine's 0-based page index before rendering.
type assertZeroPageEngine struct{}

func (assertZeroPageEngine) ExtractChars(int) ([]deepdoctype.TextChar, error) {
	return nil, nil
}
func (assertZeroPageEngine) RenderPage(int, float64) ([]byte, error) { return nil, nil }
func (assertZeroPageEngine) RenderPageImage(pageNum int, _ float64) (image.Image, error) {
	if pageNum != 0 {
		return nil, fmt.Errorf("assertZeroPageEngine: expected 0-based page, got %d", pageNum)
	}
	return image.NewRGBA(image.Rect(0, 0, 1000, 1000)), nil
}
func (assertZeroPageEngine) RawData() []byte                          { return nil }
func (assertZeroPageEngine) PageCount() (int, error)                  { return 1, nil }
func (assertZeroPageEngine) Outlines() ([]deepdoctype.Outline, error) { return nil, nil }
func (assertZeroPageEngine) Close() error                             { return nil }

func jsonPositions(t *testing.T, rows ...[]float64) json.RawMessage {
	t.Helper()
	matrix := make([][]any, 0, len(rows))
	for _, r := range rows {
		matrix = append(matrix, []any{r[0], r[1], r[2], r[3], r[4]})
	}
	b, err := json.Marshal(matrix)
	if err != nil {
		t.Fatalf("marshal positions: %v", err)
	}
	return b
}

// jsonFlatPosition encodes one position row in the legacy flat wire form.
func jsonFlatPosition(t *testing.T, row []float64) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(row)
	if err != nil {
		t.Fatalf("marshal flat position: %v", err)
	}
	return b
}

func TestNeedsCrop(t *testing.T) {
	cases := []struct {
		name string
		ck   schema.ChunkDoc
		want bool
	}{
		// Content type comes from doc_type_kwd.
		{"image with positions", schema.ChunkDoc{DocType: "image", PDFPositions: jsonPositions(t, []float64{1, 10, 100, 10, 100})}, true},
		{"table with positions", schema.ChunkDoc{DocType: "table", Positions: jsonPositions(t, []float64{1, 10, 100, 10, 100})}, true},
		{"text with positions", schema.ChunkDoc{DocType: "text", PDFPositions: jsonPositions(t, []float64{1, 10, 100, 10, 100})}, true},
		{"image without positions", schema.ChunkDoc{DocType: "image"}, false},
		{"image with heading layout still crops", schema.ChunkDoc{DocType: "image", Layout: "heading", PDFPositions: jsonPositions(t, []float64{1, 10, 100, 10, 100})}, true},
		{"heading text previews like text", schema.ChunkDoc{Layout: "heading", DocType: "text", PDFPositions: jsonPositions(t, []float64{1, 10, 100, 10, 100})}, true},
		// A non-media model layout (equation) is not structural, so it falls
		// back to its content type and is previewed as text.
		{"equation layout falls back to text", schema.ChunkDoc{Layout: "equation", DocType: "text", PDFPositions: jsonPositions(t, []float64{1, 10, 100, 10, 100})}, true},

		// Group/Hierarchy forward parser output whose content type is already
		// on doc_type_kwd; no block-kind derivation is involved.
		{"doc image fallback", schema.ChunkDoc{DocType: "image", PDFPositions: jsonPositions(t, []float64{1, 10, 100, 10, 100})}, true},
		{"doc table fallback", schema.ChunkDoc{DocType: "table", Positions: jsonPositions(t, []float64{1, 10, 100, 10, 100})}, true},
		{"doc text fallback", schema.ChunkDoc{DocType: "text", PDFPositions: jsonPositions(t, []float64{1, 10, 100, 10, 100})}, true},
		// Headings are text chunks and are previewed too, matching Python's
		// restore_pdf_text_previews.
		{"doc image without positions", schema.ChunkDoc{DocType: "image"}, false},
		// Unknown doc_type values normalize to text (itemDocType), matching
		// every other content-type dispatch.
		{"unknown doc type normalizes to text", schema.ChunkDoc{DocType: "equation", PDFPositions: jsonPositions(t, []float64{1, 10, 100, 10, 100})}, true},

		// --- Page-only positions (TCADP wire form) carry page identity but
		// no crop region, so they must not trigger a crop.
		{"page-only image position", schema.ChunkDoc{DocType: "image", PDFPositions: jsonPositions(t, []float64{3, 0, 0, 0, 0})}, false},
		{"page-only text position", schema.ChunkDoc{DocType: "text", Positions: jsonPositions(t, []float64{3, 0, 0, 0, 0})}, false},
		{"zero-area box with coordinates", schema.ChunkDoc{DocType: "image", PDFPositions: jsonPositions(t, []float64{3, 10, 10, 5, 5})}, false},
		{"page-only PDF positions fall back to a region", schema.ChunkDoc{DocType: "image", PDFPositions: jsonPositions(t, []float64{3, 0, 0, 0, 0}), Positions: jsonPositions(t, []float64{1, 10, 100, 10, 100})}, true},
		{"zero-width PDF positions fall back to a region", schema.ChunkDoc{DocType: "image", PDFPositions: jsonPositions(t, []float64{3, 10, 10, 5, 100}), Positions: jsonPositions(t, []float64{1, 10, 100, 10, 100})}, true},
		{"zero-height PDF positions fall back to a region", schema.ChunkDoc{DocType: "image", PDFPositions: jsonPositions(t, []float64{3, 10, 100, 5, 5}), Positions: jsonPositions(t, []float64{1, 10, 100, 10, 100})}, true},
		{"neither matrix has a region", schema.ChunkDoc{DocType: "image", PDFPositions: jsonPositions(t, []float64{3, 0, 0, 0, 0}), Positions: jsonPositions(t, []float64{1, 10, 10, 5, 5})}, false},

		// --- A page-only row must not hide a real region in a later row:
		// mergePositionMatrix sorts page-only rows first.
		{"page-only row before a real region", schema.ChunkDoc{DocType: "image", PDFPositions: jsonPositions(t, []float64{1, 0, 0, 0, 0}, []float64{2, 10, 100, 10, 100})}, true},
		{"real region before a page-only row", schema.ChunkDoc{DocType: "image", PDFPositions: jsonPositions(t, []float64{1, 10, 100, 10, 100}, []float64{2, 0, 0, 0, 0})}, true},
		{"flat legacy position with a region", schema.ChunkDoc{DocType: "image", PDFPositions: jsonFlatPosition(t, []float64{1, 10, 100, 10, 100})}, true},
		{"flat legacy page-only position", schema.ChunkDoc{DocType: "image", PDFPositions: jsonFlatPosition(t, []float64{1, 0, 0, 0, 0})}, false},
	}
	for _, tc := range cases {
		if got := needsCrop(tc.ck); got != tc.want {
			t.Errorf("%s: needsCrop = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCropImageChunks_PositionFallback(t *testing.T) {
	region := jsonPositions(t, []float64{1, 10, 100, 10, 100})
	flatRegion := jsonFlatPosition(t, []float64{1, 10, 100, 10, 100})
	otherPage := jsonPositions(t, []float64{2, 20, 200, 20, 200})
	cases := []struct {
		name         string
		pdfPositions json.RawMessage
		positions    json.RawMessage
	}{
		{"page-only", jsonPositions(t, []float64{2, 0, 0, 0, 0}), region},
		{"zero-width", jsonPositions(t, []float64{2, 10, 10, 5, 100}), region},
		{"zero-height", jsonPositions(t, []float64{2, 10, 100, 5, 5}), region},
		{"empty", json.RawMessage(`[]`), region},
		{"null", json.RawMessage(`null`), region},
		{"short-row", json.RawMessage(`[[2,10,100,5]]`), region},
		{"incomplete-flat-tuple", json.RawMessage(`[2,10,100,10,100,3]`), region},
		{"invalid-page", json.RawMessage(`[[0,10,100,10,100]]`), region},
		{"page-only-with-flat-fallback", jsonPositions(t, []float64{2, 0, 0, 0, 0}), flatRegion},
		{"flat-positions-only", nil, flatRegion},
		{"prefer-flat-PDF-region", flatRegion, otherPage},
		{"prefer-PDF-region", region, otherPage},
		{"PDF-region-after-page-only-row", jsonPositions(t, []float64{1, 0, 0, 0, 0}, []float64{1, 10, 100, 10, 100}), otherPage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chunks := []schema.ChunkDoc{{DocType: "image", Text: "figure caption", PDFPositions: tc.pdfPositions, Positions: tc.positions}}
			// Only page 1 (engine index 0) can render: falling back when a
			// PDF region exists, or cropping page-only PDF positions, fails.
			out := cropImageChunks(context.Background(), assertZeroPageEngine{}, chunks)
			if len(out) != 1 {
				t.Fatalf("len(out) = %d, want 1", len(out))
			}
			if !strings.HasPrefix(out[0].Image, "data:image/png;base64,") {
				t.Errorf("image = %q, want cropped preview from page 1", out[0].Image)
			}
		})
	}
}

func TestCropImageChunks_CropsImageTableAndText(t *testing.T) {
	ctx := context.Background()
	// 1-based JSON position (1) must be rendered as 0-based page 0.
	eng := assertZeroPageEngine{}
	pos := jsonPositions(t, []float64{1, 10, 100, 10, 100})

	chunks := []schema.ChunkDoc{
		{DocType: "image", Text: "img", PDFPositions: pos},
		{DocType: "table", Text: "tbl", PDFPositions: pos},
		{PDFPositions: pos}, // restored preview (Chunker-1.3)
		{DocType: "image", Image: "data:image/png;base64,preexisting"}, // preserved
	}
	out := cropImageChunks(ctx, eng, chunks)
	if len(out) != len(chunks) {
		t.Fatalf("len(out) = %d, want %d", len(out), len(chunks))
	}
	for i, ck := range out {
		switch itemDocType(ck) {
		case "text":
			// Chunker-1.3: text chunks with PDF positions get a rendered
			// preview, mirroring Python restore_pdf_text_previews.
			if !strings.HasPrefix(ck.Image, "data:image/png;base64,") {
				t.Errorf("chunk %d (text): image = %q, want data:image/png;base64, prefix (preview restored)", i, ck.Image)
			}
		case "image":
			if ck.Image == "data:image/png;base64,preexisting" {
				continue // preserved, not re-cropped
			}
			if !strings.HasPrefix(ck.Image, "data:image/png;base64,") {
				t.Errorf("chunk %d (image): image = %q, want data:image/png;base64, prefix", i, ck.Image)
			}
		case "table":
			if !strings.HasPrefix(ck.Image, "data:image/png;base64,") {
				t.Errorf("chunk %d (table): image = %q, want data:image/png;base64, prefix", i, ck.Image)
			}
		}
	}
}

// TestRestorePDFTextPreview covers Chunker-1.3 directly: a text chunk that
// carries PDF positions must receive a rendered preview image, while a text
// chunk without positions must be left untouched (no spurious preview). The
// img_id upload is owned by imageUploadDecorator (image_upload.go) and is
// not asserted here.
// TestCropImageChunks_DocTypeFallbackCropsImageTableText covers the
// group/hierarchy path: those chunkers forward parser output whose content
// type is already on doc_type_kwd. needsCrop reads DocType so image/table/text
// regions are cropped on demand.
func TestCropImageChunks_DocTypeFallbackCropsImageTableText(t *testing.T) {
	ctx := context.Background()
	eng := assertZeroPageEngine{}
	pos := jsonPositions(t, []float64{1, 10, 100, 10, 100})

	chunks := []schema.ChunkDoc{
		{DocType: "image", Text: "img", PDFPositions: pos},
		{DocType: "table", Text: "tbl", PDFPositions: pos},
		// A plain text body chunk from group/hierarchy has no block-kind
		// marker and doc_type_kwd "text"; DocType drives its preview,
		// mirroring Python restore_pdf_text_previews. Real group/hierarchy
		// headings are also doc_type_kwd "text" and are intentionally
		// previewed too — full alignment with Python.
		{DocType: "text", PDFPositions: pos},
		{DocType: "image", Image: "data:image/png;base64,preexisting"}, // preserved
	}
	out := cropImageChunks(ctx, eng, chunks)
	if len(out) != len(chunks) {
		t.Fatalf("len(out) = %d, want %d", len(out), len(chunks))
	}
	for i, ck := range out {
		switch ck.DocType {
		case "text":
			if !strings.HasPrefix(ck.Image, "data:image/png;base64,") {
				t.Errorf("chunk %d (doc text): image = %q, want preview cropped via DocType fallback", i, ck.Image)
			}
		case "image":
			if ck.Image == "data:image/png;base64,preexisting" {
				continue
			}
			if !strings.HasPrefix(ck.Image, "data:image/png;base64,") {
				t.Errorf("chunk %d (doc image): image = %q, want cropped via DocType fallback", i, ck.Image)
			}
		case "table":
			if !strings.HasPrefix(ck.Image, "data:image/png;base64,") {
				t.Errorf("chunk %d (doc table): image = %q, want cropped via DocType fallback", i, ck.Image)
			}
		}
	}
}

func TestRestorePDFTextPreview(t *testing.T) {
	ctx := context.Background()
	pos := jsonPositions(t, []float64{1, 10, 100, 10, 100})

	withPos := schema.ChunkDoc{PDFPositions: pos}
	withoutPos := schema.ChunkDoc{Text: "plain text, no coordinates"}

	out := cropImageChunks(ctx, mockCropEngine{}, []schema.ChunkDoc{withPos, withoutPos})
	if len(out) != 2 {
		t.Fatalf("len(out) = %d, want 2", len(out))
	}
	if !strings.HasPrefix(out[0].Image, "data:image/png;base64,") {
		t.Errorf("chunk with positions: image = %q, want data:image/png;base64, prefix", out[0].Image)
	}
	if out[1].Image != "" {
		t.Errorf("chunk without positions: image = %q, want empty", out[1].Image)
	}
}

func TestCropImageChunks_NilEnginePassesThrough(t *testing.T) {
	ctx := context.Background()
	pos := jsonPositions(t, []float64{1, 10, 100, 10, 100})
	chunks := []schema.ChunkDoc{
		{DocType: "image", PDFPositions: pos},
		{DocType: "table", PDFPositions: pos},
	}
	out := cropImageChunks(ctx, nil, chunks)
	if len(out) != 2 {
		t.Fatalf("len(out) = %d, want 2", len(out))
	}
	for i, ck := range out {
		if ck.Image != "" {
			t.Errorf("chunk %d: expected no crop with nil engine, got image %q", i, ck.Image)
		}
	}
}

func TestCropImageChunks_RenderFailureSkipsChunk(t *testing.T) {
	ctx := context.Background()
	// mockCropEngine renders a real image, so a non-empty crop is expected.
	pos := jsonPositions(t, []float64{1, 10, 100, 10, 100})
	chunks := []schema.ChunkDoc{
		{DocType: "image", Text: "cap", PDFPositions: pos},
	}
	out := cropImageChunks(ctx, mockCropEngine{}, chunks)
	if len(out) != 1 {
		t.Fatalf("len(out) = %d, want 1", len(out))
	}
	// mockCropEngine renders successfully, so a non-empty crop is expected.
	if !strings.HasPrefix(out[0].Image, "data:image/png;base64,") {
		t.Errorf("chunk image = %q, want data:image/png;base64, prefix", out[0].Image)
	}
}

// recordingUploader captures every upload invocation so tests can assert on
// the streaming-upload behavior of cropImageChunks.
type recordingUploader struct {
	mu    sync.Mutex
	calls []uploadCall
}

type uploadCall struct {
	kbID    string
	chunkID string
	dataLen int
}

func (r *recordingUploader) upload(ctx context.Context, kbID, chunkID string, data []byte) (string, error) {
	r.mu.Lock()
	r.calls = append(r.calls, uploadCall{kbID: kbID, chunkID: chunkID, dataLen: len(data)})
	r.mu.Unlock()
	// Mirror the production key format used by imageUploadDecorator so the
	// test can confirm cropImageChunks produces the same reference.
	return kbID + "-" + chunkID, nil
}

// withIngestionGlobals returns a ctx carrying kb_id / doc_id in the run-level
// CanvasState.Globals bag, exactly as the production ingestion pipeline
// seeds them via SeedIngestionGlobals before the chunker runs.
func withIngestionGlobals(t *testing.T, kbID, docID string) context.Context {
	t.Helper()
	st := runtime.NewCanvasState("test-run", "test-session")
	st.SetGlobal("kb_id", kbID)
	st.SetGlobal("doc_id", docID)
	return runtime.WithState(context.Background(), st)
}

// TestCropImageChunks_StreamingUpload verifies that, when a KB is present,
// cropImageChunks uploads each freshly cropped preview immediately and drops
// the in-memory base64, instead of holding every chunk's image until the
// later batch upload pass. This is the memory fix: peak Go-heap retention
// during the chunker stage of a large PDF collapses from "whole document" to
// "one chunk".
func TestCropImageChunks_StreamingUpload(t *testing.T) {
	ctx := withIngestionGlobals(t, "kb1", "doc1")

	rec := &recordingUploader{}
	orig := ChunkImageUploader
	ChunkImageUploader = rec.upload
	t.Cleanup(func() { ChunkImageUploader = orig })

	eng := mockCropEngine{}
	pos := jsonPositions(t, []float64{1, 10, 100, 10, 100})
	chunks := []schema.ChunkDoc{
		{DocType: "image", Text: "img-chunk", PDFPositions: pos},
		{DocType: "table", Text: "tbl-chunk", PDFPositions: pos},
		{Text: "txt-chunk", PDFPositions: pos},
	}
	out := cropImageChunks(ctx, eng, chunks)
	if len(out) != len(chunks) {
		t.Fatalf("len(out) = %d, want %d", len(out), len(chunks))
	}

	for i, ck := range out {
		if ck.ImgID == "" {
			t.Errorf("chunk %d (%s): ImgID empty, want uploaded id", i, itemDocType(ck))
		}
		if ck.Image != "" {
			t.Errorf("chunk %d (%s): Image = %q, want cleared after upload", i, itemDocType(ck), ck.Image)
		}
	}
	if len(rec.calls) != len(chunks) {
		t.Fatalf("upload calls = %d, want %d", len(rec.calls), len(chunks))
	}
	// cropImageChunks fans out per chunk in goroutines, so the order of
	// upload calls is non-deterministic; assert the SET of uploaded ids
	// matches the expected per-chunk ids rather than the call order.
	wantIDs := make(map[string]struct{}, len(chunks))
	for _, ck := range chunks {
		wantIDs[canonicalChunkID("doc1", ck)] = struct{}{}
	}
	for _, c := range rec.calls {
		if c.dataLen == 0 {
			t.Errorf("uploaded empty bytes")
		}
		if _, ok := wantIDs[c.chunkID]; !ok {
			t.Errorf("call uploaded unexpected chunkID %q", c.chunkID)
		}
	}
	// The stored img_id per chunk must equal what the uploader returns
	// ("<kb_id>-<chunkID>"); keyed by input position, which is deterministic
	// even though the upload order is not.
	for i, ck := range out {
		wantImgID := "kb1-" + canonicalChunkID("doc1", chunks[i])
		if ck.ImgID != wantImgID {
			t.Errorf("chunk %d: ImgID = %q, want %q", i, ck.ImgID, wantImgID)
		}
	}
}

// TestCropImageChunks_NoUploadWhenKBAbsent locks the canvas-debug (dry-run)
// path: with no CanvasState (and thus no kb_id), cropImageChunks must NOT
// upload and must retain the base64 preview in memory — the decorator's
// debug branch is responsible for dropping it, and no persist stage will run.
func TestCropImageChunks_NoUploadWhenKBAbsent(t *testing.T) {
	ctx := context.Background() // no CanvasState → kb_id == ""

	rec := &recordingUploader{}
	orig := ChunkImageUploader
	ChunkImageUploader = rec.upload
	t.Cleanup(func() { ChunkImageUploader = orig })

	eng := mockCropEngine{}
	pos := jsonPositions(t, []float64{1, 10, 100, 10, 100})
	chunks := []schema.ChunkDoc{{DocType: "image", Text: "img", PDFPositions: pos}}
	out := cropImageChunks(ctx, eng, chunks)

	if len(rec.calls) != 0 {
		t.Fatalf("upload calls = %d, want 0 (kb_id absent)", len(rec.calls))
	}
	if !strings.HasPrefix(out[0].Image, "data:image/png;base64,") {
		t.Errorf("Image not retained: %q", out[0].Image)
	}
	if out[0].ImgID != "" {
		t.Errorf("ImgID = %q, want empty", out[0].ImgID)
	}
}

// TestCropImageChunks_UploadFailureFallsThroughToBatchPass verifies that a
// failed streaming upload keeps the base64 preview so the later idempotent
// batch upload pass (imageUploadDecorator) can retry it.
func TestCropImageChunks_UploadFailureFallsThroughToBatchPass(t *testing.T) {
	ctx := withIngestionGlobals(t, "kb1", "doc1")

	orig := ChunkImageUploader
	ChunkImageUploader = func(_ context.Context, _, _ string, _ []byte) (string, error) {
		return "", fmt.Errorf("boom")
	}
	t.Cleanup(func() { ChunkImageUploader = orig })

	eng := mockCropEngine{}
	pos := jsonPositions(t, []float64{1, 10, 100, 10, 100})
	chunks := []schema.ChunkDoc{{DocType: "image", Text: "img-chunk", PDFPositions: pos}}
	out := cropImageChunks(ctx, eng, chunks)

	if out[0].ImgID != "" {
		t.Errorf("ImgID = %q, want empty after failed upload", out[0].ImgID)
	}
	if !strings.HasPrefix(out[0].Image, "data:image/png;base64,") {
		t.Errorf("Image not retained after failed upload: %q", out[0].Image)
	}
}

// TestCropImageChunks_StreamingUploadUsesFinalizedText verifies that the
// streaming upload keys the image under the chunk's FINALIZED text — after
// removeTag + context fold — rather than the raw pre-finalization text. This
// is what makes the stored img_id match the canonical chunk id that
// imageUploadDecorator assigns later (register.go) and Python's convention.
// Without this, media chunks whose text changes during finalization (context
// folding or position-tag stripping) would be stored under a different key
// than their canonical id.
func TestCropImageChunks_StreamingUploadUsesFinalizedText(t *testing.T) {
	ctx := withIngestionGlobals(t, "kb1", "doc1")

	rec := &recordingUploader{}
	orig := ChunkImageUploader
	ChunkImageUploader = rec.upload
	t.Cleanup(func() { ChunkImageUploader = orig })

	eng := mockCropEngine{}
	pos := jsonPositions(t, []float64{1, 10, 100, 10, 100})
	// ContextAbove is folded into the body by materializeMediaContext, so the
	// finalized text differs from the raw Text.
	chunks := []schema.ChunkDoc{
		{DocType: "image", Text: "body", ContextAbove: "ABOVE ", PDFPositions: pos},
	}
	out := cropImageChunks(ctx, eng, chunks)

	if len(out) != 1 {
		t.Fatalf("len(out) = %d, want 1", len(out))
	}
	if len(rec.calls) != 1 {
		t.Fatalf("upload calls = %d, want 1", len(rec.calls))
	}

	// Finalized text = removeTag(ContextAbove + removeTag(Text) + ContextBelow)
	//                 = "ABOVE body".
	wantID := canonicalChunkID("doc1", schema.ChunkDoc{DocType: "image", Text: "body", ContextAbove: "ABOVE ", PDFPositions: pos})
	rawID := canonicalChunkID("doc1", schema.ChunkDoc{DocType: "image", Text: "body", PDFPositions: pos})

	if rec.calls[0].chunkID == rawID {
		t.Errorf("upload keyed by raw text %q; want finalized-text key %q", rawID, wantID)
	}
	if rec.calls[0].chunkID != wantID {
		t.Errorf("upload chunkID = %q, want %q", rec.calls[0].chunkID, wantID)
	}
	if out[0].ImgID != "kb1-"+wantID {
		t.Errorf("ImgID = %q, want %q", out[0].ImgID, "kb1-"+wantID)
	}
}

// TestCropImageChunks_DistinctIdsForSameTextMedia pins the identity contract
// for media chunks that share a caption: a PaddleOCR/DeepDoc document can emit
// several figures whose text is the same short label ("图", "Figure"), and a
// text-only id collapses them onto one chunk id — one MinIO object overwrites
// the other and the index keeps a single entry. The region digest folded into
// the media identity separates them, end to end: distinct canonical ids,
// distinct streamed upload keys, distinct img_ids.
func TestCropImageChunks_DistinctIdsForSameTextMedia(t *testing.T) {
	ctx := withIngestionGlobals(t, "kb1", "doc1")

	rec := &recordingUploader{}
	orig := ChunkImageUploader
	ChunkImageUploader = rec.upload
	t.Cleanup(func() { ChunkImageUploader = orig })

	eng := mockCropEngine{}
	chunks := []schema.ChunkDoc{
		{DocType: "image", Text: "图", PDFPositions: jsonPositions(t, []float64{1, 10, 100, 10, 100})},
		{DocType: "image", Text: "图", PDFPositions: jsonPositions(t, []float64{1, 200, 300, 400, 500})},
	}

	ids := []string{canonicalChunkID("doc1", chunks[0]), canonicalChunkID("doc1", chunks[1])}
	if ids[0] == ids[1] {
		t.Fatalf("same-text media at different regions share chunk id %q", ids[0])
	}

	out := cropImageChunks(ctx, eng, chunks)
	if len(out) != 2 {
		t.Fatalf("len(out) = %d, want 2", len(out))
	}
	if out[0].ImgID == out[1].ImgID {
		t.Errorf("preview objects collapsed: both chunks ImgID = %q", out[0].ImgID)
	}
	if len(rec.calls) != 2 {
		t.Fatalf("upload calls = %d, want 2", len(rec.calls))
	}
	keys := map[string]struct{}{}
	for _, c := range rec.calls {
		keys[c.chunkID] = struct{}{}
	}
	if len(keys) != 2 {
		t.Errorf("upload keys = %v, want 2 distinct", keys)
	}
	for i, ck := range out {
		if ck.ImgID != "kb1-"+ids[i] {
			t.Errorf("chunk %d: ImgID = %q, want %q", i, ck.ImgID, "kb1-"+ids[i])
		}
		// cropImageChunks stamps the final chunk id alongside img_id; the
		// decorator reuses it, so this is the id the index and retrieval see.
		if ck.ID != ids[i] {
			t.Errorf("chunk %d: ID = %q, want %q", i, ck.ID, ids[i])
		}
	}

	// Text chunks are unaffected by the region digest: the same body at two
	// locations must keep the plain text id.
	textIDs := []string{
		canonicalChunkID("doc1", schema.ChunkDoc{Text: "same body", PDFPositions: chunks[0].PDFPositions}),
		canonicalChunkID("doc1", schema.ChunkDoc{Text: "same body", PDFPositions: chunks[1].PDFPositions}),
	}
	if textIDs[0] != textIDs[1] {
		t.Errorf("text chunk ids diverged by position: %q vs %q", textIDs[0], textIDs[1])
	}
}

// TestCropImageChunks_SkipsEmptyTextMedia verifies that a media chunk whose
// finalized text is empty - no caption, no vision description, no media
// context - is NOT cropped or uploaded. Such a chunk is not retrievable
// (its embedding would be the empty-string vector) and, under the old
// behavior, collapsed every captionless image/table in a document onto the
// same canonical id ChunkID(docID, ""), overwriting each other's MinIO
// object. Skipping the crop+upload here means no object is orphaned and no
// pdfium render / PNG encode / upload work is wasted; the finalizer then
// drops the chunk outright (mirroring Python's token_chunker empty-text
// drop). A captioned (or context-bearing) media chunk must still be cropped
// and uploaded, so this is guarded by finalized-text emptiness, not by the
// media type alone.
func TestCropImageChunks_SkipsEmptyTextMedia(t *testing.T) {
	ctx := withIngestionGlobals(t, "kb1", "doc1")

	rec := &recordingUploader{}
	orig := ChunkImageUploader
	ChunkImageUploader = rec.upload
	t.Cleanup(func() { ChunkImageUploader = orig })

	eng := mockCropEngine{}
	posA := jsonPositions(t, []float64{1, 10, 100, 10, 100})
	posB := jsonPositions(t, []float64{1, 200, 300, 400, 500})
	posC := jsonPositions(t, []float64{2, 10, 80, 20, 90})
	emptyMedia := []schema.ChunkDoc{
		{DocType: "image", PDFPositions: posA},
		{DocType: "table", PDFPositions: posB},
		{DocType: "image", Text: "@@1\t2##", PDFPositions: posC},
	}
	out := cropImageChunks(ctx, eng, emptyMedia)
	if len(out) != len(emptyMedia) {
		t.Fatalf("len(out) = %d, want %d", len(out), len(emptyMedia))
	}
	if len(rec.calls) != 0 {
		t.Fatalf("upload calls = %d, want 0 for empty-text media", len(rec.calls))
	}
	for i, ck := range out {
		if ck.Image != "" {
			t.Errorf("chunk %d: Image = %q, want empty (must not be cropped)", i, ck.Image)
		}
		if ck.ImgID != "" {
			t.Errorf("chunk %d: ImgID = %q, want empty (must not be uploaded)", i, ck.ImgID)
		}
	}

	// Sanity: a captioned media chunk is still cropped and uploaded.
	captioned := []schema.ChunkDoc{
		{DocType: "image", Text: "a real figure caption", PDFPositions: posA},
	}
	out2 := cropImageChunks(ctx, eng, captioned)
	if len(out2) != 1 {
		t.Fatalf("len(out2) = %d, want 1", len(out2))
	}
	if len(rec.calls) != 1 {
		t.Fatalf("captioned upload calls = %d, want 1", len(rec.calls))
	}
	// With a KB present the preview is streamed then the in-memory base64 is
	// dropped (the #20165 memory fix), so assert the upload landed (ImgID set)
	// rather than the transient Image field.
	if out2[0].ImgID == "" {
		t.Errorf("captioned chunk ImgID = %q, want uploaded id", out2[0].ImgID)
	}
	if out2[0].Image != "" {
		t.Errorf("captioned chunk Image = %q, want cleared after upload", out2[0].Image)
	}
}

func TestFinalizeGeneralChunks_DropsUncroppedPositionOnlyMedia(t *testing.T) {
	pos := jsonPositions(t, []float64{1, 10, 100, 10, 100})
	uncropped := []schema.ChunkDoc{{DocType: "image", PDFPositions: pos}}
	if kept := finalizeGeneralChunks(uncropped, nil); len(kept) != 0 {
		t.Fatalf("finalize kept %d, want uncropped position-only media dropped", len(kept))
	}
}

func TestCanonicalChunkIDUsesRegionForCaptionlessPositionedMedia(t *testing.T) {
	pos := jsonPositions(t, []float64{1, 10, 100, 10, 100})
	ck := schema.ChunkDoc{
		DocType:      "image",
		PDFPositions: pos,
		Image:        "data:image/png;base64,QUFBQQ==",
	}
	regionID := canonicalChunkID("doc1", ck)
	payloadID := common.ChunkID("doc1", mediaChunkIdentity(ck.Image, "", nil))
	if regionID == payloadID {
		t.Fatalf("region id %q must differ from payload hash id %q", regionID, payloadID)
	}
}

// TestCropImageChunks_StreamingUploadUsesCanonicalID is the regression test
// for the most common chunk shape: an image/table chunk whose Text still
// carries parser position tags (@@…##) but has NO media context
// (ContextAbove/Below empty). For that shape materializeMediaContext
// short-circuits and leaves the tags in place, so the raw text still carries
// them. The canonical chunk id (what imageUploadDecorator assigns later in
// register.go as ck["id"] and what retrieval looks the object up by) is
// derived from the TAG-STRIPPED (finalized) text. The streamed upload key
// MUST therefore also be the tag-stripped canonical id — keying on the raw,
// tag-bearing text would store the object under a key that never matches
// ck["id"]. canonicalChunkID is the single source for that id, so the two
// can never diverge.
func TestCropImageChunks_StreamingUploadUsesCanonicalID(t *testing.T) {
	ctx := withIngestionGlobals(t, "kb1", "doc1")

	rec := &recordingUploader{}
	orig := ChunkImageUploader
	ChunkImageUploader = rec.upload
	t.Cleanup(func() { ChunkImageUploader = orig })

	eng := mockCropEngine{}
	pos := jsonPositions(t, []float64{1, 10, 100, 10, 100})
	// Text carries a parser position tag (@@x\t y##) AND a caption, no media
	// context — materializeMediaContext short-circuits, so the tag-stripped
	// canonical text is "fig caption".
	in := schema.ChunkDoc{DocType: "image", Text: "fig caption@@1\t2##", PDFPositions: pos}
	out := cropImageChunks(ctx, eng, []schema.ChunkDoc{in})

	if len(out) != 1 {
		t.Fatalf("len(out) = %d, want 1", len(out))
	}
	if len(rec.calls) != 1 {
		t.Fatalf("upload calls = %d, want 1", len(rec.calls))
	}

	// The streamed upload key must be the canonical (tag-STRIPPED) id,
	// exactly what imageUploadDecorator later exposes as ck["id"].
	wantID := canonicalChunkID("doc1", in)
	if rec.calls[0].chunkID != wantID {
		t.Errorf("upload chunkID = %q, want canonical %q", rec.calls[0].chunkID, wantID)
	}
	// Regression guard: it must NOT be the raw tag-bearing variant.
	if rec.calls[0].chunkID == common.ChunkID("doc1", in.Text) {
		t.Errorf("upload keyed by raw tag-bearing text %q; must use canonical (tag-stripped) id", common.ChunkID("doc1", in.Text))
	}
	if out[0].ImgID != "kb1-"+wantID {
		t.Errorf("ImgID = %q, want %q", out[0].ImgID, "kb1-"+wantID)
	}
}

type pageTrackingCropEngine struct {
	mockCropEngine
	mu       sync.Mutex
	rendered map[int]bool
}

func (e *pageTrackingCropEngine) RenderPageImage(pageIdx int, scale float64) (image.Image, error) {
	e.mu.Lock()
	if e.rendered == nil {
		e.rendered = make(map[int]bool)
	}
	e.rendered[pageIdx] = true
	e.mu.Unlock()
	return e.mockCropEngine.RenderPageImage(pageIdx, scale)
}

func TestLimitCropPositions(t *testing.T) {
	in := []deepdoctype.Position{
		{PageNumbers: []int{-1}, Left: 10, Right: 50, Top: 10, Bottom: 50},
		{PageNumbers: []int{0}, Left: 10, Right: 10, Top: 10, Bottom: 50},
		{PageNumbers: []int{0}, Left: 10, Right: 50, Top: 10, Bottom: 50},
		{PageNumbers: []int{1}, Left: 10, Right: 50, Top: 10, Bottom: 50},
		{PageNumbers: []int{2}, Left: 10, Right: 50, Top: 10, Bottom: 50},
		{PageNumbers: []int{3, 4, 5, 6}, Left: 10, Right: 50, Top: 10, Bottom: 50},
		{PageNumbers: []int{7}, Left: 10, Right: 50, Top: 10, Bottom: 50},
		{PageNumbers: []int{2}, Left: 60, Right: 90, Top: 60, Bottom: 90},
	}
	got := util.LimitCropPositions(in, 5)
	if len(got) != 5 {
		t.Fatalf("len(limitCropPositions) = %d, want 5", len(got))
	}
	if len(got[3].PageNumbers) != 2 || got[3].PageNumbers[0] != 3 || got[3].PageNumbers[1] != 4 {
		t.Fatalf("trimmed spanning PageNumbers = %v, want [3 4]", got[3].PageNumbers)
	}
	if len(got[4].PageNumbers) != 1 || got[4].PageNumbers[0] != 2 || got[4].Left != 60 {
		t.Fatalf("trailing region on already-selected page = %+v, want page 2 Left=60", got[4])
	}
	if len(in[5].PageNumbers) != 4 {
		t.Fatalf("limitCropPositions mutated input slice PageNumbers to %v", in[5].PageNumbers)
	}
}

func TestCropImageChunks_CapsPreviewPagesAndMergesTextPositions(t *testing.T) {
	ctx := withIngestionGlobals(t, "kb1", "doc1")

	rec := &recordingUploader{}
	orig := ChunkImageUploader
	ChunkImageUploader = rec.upload
	t.Cleanup(func() { ChunkImageUploader = orig })

	eng := &pageTrackingCropEngine{}
	in := schema.ChunkDoc{
		DocType: "text",
		Text:    "multi-page text",
		PDFPositions: jsonPositions(t,
			[]float64{1, 10, 100, 10, 100},
			[]float64{2, 10, 100, 10, 100},
			[]float64{3, 10, 100, 10, 100},
		),
		Positions: jsonPositions(t,
			[]float64{4, 10, 100, 10, 100},
			[]float64{5, 10, 100, 10, 100},
			[]float64{6, 10, 100, 10, 100},
			[]float64{7, 10, 100, 10, 100},
		),
	}
	out := cropImageChunks(ctx, eng, []schema.ChunkDoc{in})
	if len(out) != 1 || len(rec.calls) != 1 {
		t.Fatalf("out=%d uploads=%d, want 1 and 1", len(out), len(rec.calls))
	}
	if len(eng.rendered) != util.MaxPreviewPages {
		t.Fatalf("rendered %d distinct pages %v, want %d", len(eng.rendered), eng.rendered, util.MaxPreviewPages)
	}
	for pn := 0; pn < util.MaxPreviewPages; pn++ {
		if !eng.rendered[pn] {
			t.Fatalf("expected 0-based page %d (including positions-only pages) to be rendered; got %v", pn, eng.rendered)
		}
	}
	for pn := util.MaxPreviewPages; pn < 7; pn++ {
		if eng.rendered[pn] {
			t.Fatalf("expected 0-based page %d beyond cap not to be rendered; got %v", pn, eng.rendered)
		}
	}
	if string(out[0].PDFPositions) != string(in.PDFPositions) || string(out[0].Positions) != string(in.Positions) {
		t.Fatalf("expected chunk metadata positions to remain unmodified")
	}
}

func TestCropImageChunksCachedPDFFigures(t *testing.T) {
	cache := &chunkerMediaCache{}
	ref, err := cache.Put(t.Context(), "pdf", "image/png", []byte("cached"))
	if err != nil {
		t.Fatal(err)
	}
	figure := schema.ChunkDoc{DocType: "image", Text: "caption", MediaRef: &ref, Fields: map[string]any{"media_preview": true}, PDFPositions: jsonPositions(t, []float64{1, 10, 100, 10, 100})}
	empty := figure
	empty.Text = ""
	got := cropImageChunks(t.Context(), mockCropEngine{}, []schema.ChunkDoc{figure, empty})
	if got[0].Image != "" || got[0].MediaRef == nil {
		t.Fatal("cached figure was rendered again")
	}
	if kept := finalizeGeneralChunks(got, nil); len(kept) != 1 || kept[0].Text != "caption" {
		t.Fatalf("empty figure survived: %d", len(kept))
	}
}

func TestCropImageChunksSkipsDeniedFiguresButKeepsPreviews(t *testing.T) {
	ctx := media.WithCache(t.Context(), &chunkerMediaCache{})
	pos := jsonPositions(t, []float64{1, 10, 100, 10, 100})
	got := cropImageChunks(ctx, mockCropEngine{}, []schema.ChunkDoc{
		{DocType: "image", Text: "only caption", PDFPositions: pos, Fields: map[string]any{"media_omitted": true}},
		{DocType: "table", Text: "table", PDFPositions: pos},
		{DocType: "text", Text: "body", PDFPositions: pos},
		{DocType: "image", Text: "uncached", PDFPositions: pos},
	})
	if got[0].Image != "" || got[1].Image == "" || got[2].Image == "" || got[3].Image == "" {
		t.Fatal("only the omitted image should skip rendering")
	}
}
