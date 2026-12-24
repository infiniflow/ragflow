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

package component

import (
	"bytes"
	"context"
	"errors"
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
		if ref == nil || item["media_preview"] != true || ref.Format != "pdf" || ref.MIME != "image/png" || item["image"] != nil || item["text"] != "diagram" || !parser.HasPDFCropRegion(item) {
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

func TestPDFOmittedFigureDoesNotSpendBudget(t *testing.T) {
	t.Setenv("RAGFLOW_MEDIA_MAX_IMAGES_PER_RUN", "1")
	ctx := media.WithCache(t.Context(), &materializeCache{})
	result := parser.ParseResult{JSON: parser.MapsToItems([]map[string]any{
		{"doc_type_kwd": "image", "text": "missing", "media_omitted": true, "_pdf_positions": [][]any{{1, 10, 100, 10, 100}}},
		{"doc_type_kwd": "image", "text": "valid", "image": visionTestPNGBase64(t)},
	})}
	if err := cachePDFFigures(ctx, makeTestPDF(1), &result); err != nil {
		t.Fatal(err)
	}
	first, last := result.JSON[0].ToMap(), result.JSON[1].ToMap()
	if first["media_omitted"] != true || first["media_ref"] != nil || first["text"] != "missing" || !parser.HasPDFCropRegion(first) || last["media_ref"] == nil || len(result.Warnings) != 0 {
		t.Fatalf("omitted region changed or displaced the image: %v, %v, %v", first, last, result.Warnings)
	}
}

func TestMonkeyOCRv2CropOnlyFigures(t *testing.T) {
	for _, caption := range []string{"plain caption", ""} {
		setup := monkeyOCRv2TestSetup(t, map[string]any{"label": "Picture", "content": caption, "page_num": 1, "bbox": []int{10, 20, 100, 120}})
		invoker := &visionEnhanceCaptureInvoker{}
		swapVisionGlobals(t, fakeResolver, invoker.invoke, fakePrompt)
		c, err := NewParserComponent(map[string]any{"pdf": map[string]any(setup), "enable_vision_enhancement": true})
		if err != nil {
			t.Fatal(err)
		}
		ctx := media.WithCache(t.Context(), &materializeCache{})
		out, err := c.Invoke(ctx, nil, map[string]any{"binary": makeTestPDF(1), "file_type": "pdf", "name": "sample.pdf", "tenant_id": "tenant-1"})
		if err != nil {
			t.Fatal(err)
		}
		items := out["json"].([]parser.DocItem)
		if len(items) != 1 || items[0].ToMap()["media_preview"] != true || items[0].ToMap()["media_ref"] == nil || len(invoker.images) != 1 {
			t.Fatalf("caption=%q: items=%v vision calls=%d", caption, items, len(invoker.images))
		}
	}
}
