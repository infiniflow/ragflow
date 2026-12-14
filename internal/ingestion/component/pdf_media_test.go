//go:build cgo

package component

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"testing"

	"ragflow/internal/deepdoc/parser/pdf/util"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/progress"
	"ragflow/internal/parser/media"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

func TestPDFFiguresUseRunCache(t *testing.T) {
	t.Setenv("RAGFLOW_MEDIA_MAX_IMAGES_PER_RUN", "1")
	cache := &materializeCache{}
	ctx := media.WithCache(t.Context(), cache)
	figure := cgoPositions()
	figure["doc_type_kwd"] = "image"
	figure["text"] = "diagram"
	table := cgoPositions()
	table["doc_type_kwd"] = "table"
	result := parser.ParseResult{JSON: parser.MapsToItems([]map[string]any{figure, table, figure, {"doc_type_kwd": "image", "page_number": 1}})}
	if err := cachePDFFigures(ctx, makeTestPDF(1), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Warnings) > 0 || len(result.JSON) != 4 {
		t.Fatalf("unexpected output %+v", result)
	}
	for _, i := range []int{0, 2} {
		item := result.JSON[i].ToMap()
		ref := entity.MediaRefFromAny(item["media_ref"])
		if ref == nil || !ref.Preview || ref.Format != "pdf" || ref.MIME != "image/png" || item["image"] != nil || item["text"] != "diagram" || !parser.HasPDFCropRegion(item) {
			t.Fatalf("figure %d: %v", i, item)
		}
		if _, ok := pdfSourcePositions(item); ok {
			t.Fatal("VLM would fetch the PDF for a cached image")
		}
		data, _, err := ResolveMediaRef(ctx, item)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := png.Decode(bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
	}
	if result.JSON[1].ToMap()["media_ref"] != nil || result.JSON[3].ToMap()["media_ref"] != nil || figure["media_ref"] != nil {
		t.Fatal("modified table, page-only item or original source")
	}
}

func TestPDFInlineMediaBudgetAndCacheErrors(t *testing.T) {
	t.Setenv("RAGFLOW_MEDIA_MAX_IMAGES_PER_RUN", "1")
	cache := &materializeCache{}
	ctx := media.WithCache(t.Context(), cache)
	data := picturePNG(t)
	inline := parser.ImageItem{Text: "caption", Image: encodeMediaDataURI("image/png", data)}
	other := cgoPositions()
	other["doc_type_kwd"] = "image"
	other["text"] = "keep me"
	result := parser.ParseResult{JSON: []parser.DocItem{inline, inline, parser.DocItemFromMap(other)}}
	if err := cachePDFFigures(ctx, nil, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Warnings) != 1 || result.JSON[2].ToMap()["text"] != "keep me" || result.JSON[2].ToMap()["media_ref"] != nil {
		t.Fatalf("budget: %+v", result)
	}
	for _, item := range result.JSON[:2] {
		m := item.ToMap()
		if m["image"] != nil || m["media_ref"] == nil || !bytes.Equal(cache.data, data) {
			t.Fatalf("inline: %v", m)
		}
	}
	cache.err = errors.New("cache unavailable")
	result.JSON = result.JSON[:1]
	if err := cachePDFFigures(ctx, nil, &result); err != nil {
		t.Fatalf("already cached: %v", err)
	}
	result.JSON[0] = inline
	if err := cachePDFFigures(ctx, nil, &result); !errors.Is(err, cache.err) {
		t.Fatalf("cache error %v", err)
	}
}

func TestPDFFigureCacheValidationAndCancellation(t *testing.T) {
	image := parser.ImageItem{Image: encodeMediaDataURI("image/png", picturePNG(t))}
	result := parser.ParseResult{JSON: []parser.DocItem{image}}
	if err := cachePDFFigures(t.Context(), nil, &result); err == nil {
		t.Fatal("missing run cache accepted")
	}
	ctx := media.WithCache(t.Context(), &materializeCache{})
	invalid := image
	invalid.Media = &entity.MediaRef{Format: "pdf", Kind: entity.MediaKindKV, SHA256: "invalid"}
	result.JSON[0] = invalid
	if err := cachePDFFigures(ctx, nil, &result); err == nil {
		t.Fatal("malformed reference masked by inline payload")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := cachePDFFigures(canceled, nil, &result); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestPDFFigurePageReuse(t *testing.T) {
	renders := 0
	crops := pdfFigureCropper{engine: mockVisionEngine{renderCalls: &renders}, pages: util.NewPageCache(1)}
	defer crops.close()
	var previous []byte
	for _, right := range []int{80, 100} {
		positions := util.PositionsFromMatrix([][]any{{1, 10, right, 10, 100}})
		data, err := crops.crop(t.Context(), nil, positions)
		if err != nil || bytes.Equal(previous, data) {
			t.Fatalf("crop failed or repeated: %v", err)
		}
		previous = data
	}
	if renders != 1 {
		t.Fatalf("renders=%d", renders)
	}
}

func TestPDFInlineIdentityAndMIME(t *testing.T) {
	t.Setenv("RAGFLOW_MEDIA_MAX_IMAGES_PER_RUN", "1")
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4)), nil); err != nil {
		t.Fatal(err)
	}
	raw := base64.StdEncoding.EncodeToString(buf.Bytes())
	uri := "data:image/jpeg;base64," + raw
	cache := &materializeCache{}
	ctx := media.WithCache(t.Context(), cache)
	result := parser.ParseResult{JSON: []parser.DocItem{parser.ImageItem{Image: raw}, parser.ImageItem{Image: uri}}}
	if err := cachePDFFigures(ctx, nil, &result); err != nil {
		t.Fatal(err)
	}
	for i, src := range []string{raw, uri} {
		m := result.JSON[i].ToMap()
		data, ref, err := ResolveMediaRef(ctx, m)
		if err != nil || ref == nil || ref.MIME != "image/jpeg" || !bytes.Equal(data, buf.Bytes()) || ref.InlineSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(src))) {
			t.Fatalf("inline %d: ref=%+v err=%v warnings=%v", i, ref, err, result.Warnings)
		}
	}
}

func TestPDFFigureBudgetPrioritizesCaptionedCrops(t *testing.T) {
	t.Setenv("RAGFLOW_MEDIA_MAX_IMAGES_PER_RUN", "1")
	ctx := media.WithCache(t.Context(), &materializeCache{})
	result := parser.ParseResult{JSON: parser.MapsToItems([]map[string]any{
		{"doc_type_kwd": "image", "_pdf_positions": [][]any{{1, 10, 100, 10, 100}}},
		{"doc_type_kwd": "image", "_pdf_positions": [][]any{{1, 80, 150, 80, 160}}, "text": "diagram"},
	})}
	if err := cachePDFFigures(ctx, makeTestPDF(1), &result); err != nil {
		t.Fatal(err)
	}
	first, last := result.JSON[0].ToMap(), result.JSON[1].ToMap()
	if first["media_omitted"] != true || first["media_ref"] != nil || last["media_ref"] == nil || last["text"] != "diagram" || len(result.Warnings) != 1 {
		t.Fatalf("first=%v last=%v warnings=%v", first, last, result.Warnings)
	}
	invoker := &visionEnhanceCaptureInvoker{}
	swapVisionGlobals(t, fakeResolver, invoker.invoke, fakePrompt)
	original := visionSourceFetcher
	t.Cleanup(func() { visionSourceFetcher = original })
	visionSourceFetcher = func(context.Context, string, string) ([]byte, error) {
		t.Error("cached and omitted figures should not fetch the PDF")
		return nil, errors.New("unexpected source fetch")
	}
	enhanced, _, err := maybeDispatchVisionEnhancement(ctx, nil, utility.FileTypePDF, result, map[string]any{
		"tenant_id": "tenant", "bucket": "bucket", "path": "doc.pdf",
	}, visionSettings{}, progress.Window{})
	if err != nil || len(invoker.images) != 1 || enhanced.JSON[1].ToMap()["media_ref"] == nil || enhanced.JSON[1].ToMap()["image"] != nil {
		t.Fatalf("enhancement: calls=%d err=%v", len(invoker.images), err)
	}
}

func TestPDFMultiPageFigure(t *testing.T) {
	var rows [][]any
	for pn := 1; pn <= 10; pn++ {
		rows = append(rows, []any{pn, 50, 80, 50, 80})
	}
	result := parser.ParseResult{JSON: parser.MapsToItems([]map[string]any{{"doc_type_kwd": "image", "_pdf_positions": rows, "text": "diagram"}})}
	ctx := media.WithCache(t.Context(), &materializeCache{})
	if err := cachePDFFigures(ctx, makeTestPDF(10), &result); err != nil {
		t.Fatal(err)
	}
	m := result.JSON[0].ToMap()
	pos, _ := parser.ExtractPDFPositions(m)
	if m["media_ref"] == nil || len(pos) != 10 {
		t.Fatalf("figure=%v warnings=%v", m, result.Warnings)
	}
}
