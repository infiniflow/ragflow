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

package component

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/image/tiff"
	"gorm.io/gorm"

	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component/progress"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/media"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

func monkeyOCRv2TestSetup(t *testing.T, layout map[string]any) schema.ParserSetup {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		archive := zip.NewWriter(&buf)
		file, _ := archive.Create("sample/sample.json")
		_ = json.NewEncoder(file).Encode(map[string]any{"layouts": []any{layout}})
		_ = archive.Close()
		_, _ = w.Write(buf.Bytes())
	}))
	t.Cleanup(server.Close)
	previousResolver := resolveTenantOCRModelByProvider
	t.Cleanup(func() { resolveTenantOCRModelByProvider = previousResolver })
	resolveTenantOCRModelByProvider = func(context.Context, *gorm.DB, string, string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return &monkeyOCRv2FakeDriver{}, "monkey", "", &modelModule.APIConfig{}, 0, nil
	}
	return schema.ParserSetup{"parse_method": "monkeyocrv2", "monkeyocrv2_server_url": server.URL}
}

func TestPDFDispatchNormalizesBeforeOutputsAndEnhancement(t *testing.T) {
	setup := monkeyOCRv2TestSetup(t, map[string]any{"label": "Text", "content": "![figure](data:image/png;base64," + visionTestPNGBase64(t) + ")"})
	result, handled, err := maybeDispatchPDFVision(t.Context(), nil, utility.FileTypePDF, "sample.pdf", []byte("pdf"), nil, map[string]schema.ParserSetup{"pdf": setup})
	if err != nil || !handled || !result.Produced() || len(result.JSON) == 0 {
		t.Fatalf("dispatch did not emit structured JSON: %+v, %v", result, err)
	}
	for _, enabled := range []bool{false, true} {
		invoker := &visionEnhanceCaptureInvoker{}
		swapVisionGlobals(t, fakeResolver, invoker.invoke, fakePrompt)
		component, err := NewParserComponent(map[string]any{"pdf": map[string]any(setup), "enable_vision_enhancement": enabled})
		if err != nil {
			t.Fatal(err)
		}
		cache := &materializeCache{}
		ctx := media.WithCache(t.Context(), cache)
		out, err := component.Invoke(ctx, nil, map[string]any{"binary": []byte("pdf"), "file_type": "pdf", "name": "sample.pdf", "tenant_id": "tenant-1"})
		if err != nil {
			t.Fatal(err)
		}
		var text string
		var figures int
		for _, item := range out["json"].([]parser.DocItem) {
			m := item.ToMap()
			if m["doc_type_kwd"] == "image" {
				ref := entity.MediaRefFromAny(m["media_ref"])
				if ref == nil || ref.Format != "pdf" || m["image"] != nil {
					t.Fatalf("expected deferred PDF image, got %v", m)
				}
				figures++
			}
			value, _ := m["text"].(string)
			text += value
		}
		if strings.Contains(text, "a diagram of a pipeline") != enabled {
			t.Fatalf("enabled=%v output=%s", enabled, text)
		}
		want := 0
		if enabled {
			want = 1
		}
		if figures != 1 || cache.get != want || len(invoker.images) != want {
			t.Fatalf("enabled=%v figures=%d cache reads=%d model calls=%d", enabled, figures, cache.get, len(invoker.images))
		}
	}
}

func TestMinerUTableRetainsCaptionAndFootnote(t *testing.T) {
	item := mineruContentItemToJSON(map[string]any{"type": "table", "table_body": "<table><tr><td>Cell</td></tr></table>", "table_caption": []any{"Caption"}, "table_footnote": []any{"Footnote"}, "page_idx": 1, "bbox": []any{10.0, 20.0, 30.0, 40.0}}, nil, nil)
	table, ok := item["table"].(*entity.TableData)
	if !ok || table == nil || table.Caption != "Caption" || len(table.CellTexts()) != 1 || len(table.CellTexts()[0]) != 1 || table.CellTexts()[0][0] != "Cell" || table.Page != 2 {
		t.Fatalf("structured table missing: %#v", item)
	}
	if item["text"] != "Footnote" {
		t.Fatalf("notes lost or table duplicated: %#v", item)
	}
}

func TestMinerUTablePreservesEmbeddedCaption(t *testing.T) {
	item := mineruContentItemToJSON(map[string]any{"type": "table", "table_body": "<table><caption>Embedded caption</caption><tr><td>Cell</td></tr></table>"}, nil, nil)
	table, ok := item["table"].(*entity.TableData)
	if !ok || table == nil || table.Caption != "Embedded caption" {
		t.Fatalf("embedded caption lost: %#v", item)
	}
}

func TestPDFTableEnhancementKeepsDescriptionOutsideTableBody(t *testing.T) {
	invoker := &visionEnhanceCaptureInvoker{}
	swapVisionGlobals(t, fakeResolver, invoker.invoke, fakePrompt)
	result := parser.ParseResult{JSON: []parser.DocItem{
		parser.NewTextJSONItem("Before"),
		parser.TableItem{Table: &entity.TableData{Grid: [][]entity.TableCell{{{Text: "Cell value"}}}}, Extra: map[string]any{"image": visionTestPNGBase64(t), "page_number": 3}},
		parser.NewTextJSONItem("After"),
	}}
	result, handled, err := maybeDispatchVisionEnhancement(t.Context(), nil, utility.FileTypePDF, result, map[string]any{"tenant_id": "tenant-1"}, visionSettings{}, progress.Window{})
	if err != nil || !handled {
		t.Fatalf("enhancement failed: %v", err)
	}
	if len(result.JSON) != 4 || result.JSON[1].ToMap()["text"] != nil || result.JSON[2].ToMap()["text"] != "a diagram of a pipeline" || result.JSON[2].ToMap()["page_number"] != 3 || result.JSON[3].ToMap()["text"] != "After" {
		t.Fatalf("table description broke table contract or order: %#v", result.JSON)
	}
}

func TestMinerUContentMarksBackendDescribedImages(t *testing.T) {
	withDesc := mineruContentItemToJSON(map[string]any{
		"type": "image", "image_caption": []any{"Caption"},
		"vlm_description": "backend desc",
		"page_idx":        0, "bbox": []any{0.0, 0.0, 10.0, 10.0},
	}, nil, nil)
	if withDesc == nil {
		t.Fatal("image item dropped")
	}
	if withDesc[backendDescribedKey] != true {
		t.Fatalf("backend-described image not marked: %#v", withDesc)
	}
	if text, _ := withDesc["text"].(string); !strings.Contains(text, "backend desc") {
		t.Fatalf("backend description lost from text: %q", text)
	}
	withoutDesc := mineruContentItemToJSON(map[string]any{
		"type": "image", "image_caption": []any{"Caption"},
		"page_idx": 0, "bbox": []any{0.0, 0.0, 10.0, 10.0},
	}, nil, nil)
	if withoutDesc == nil {
		t.Fatal("image item dropped")
	}
	if _, ok := withoutDesc[backendDescribedKey]; ok {
		t.Fatalf("undescribed image wrongly marked: %#v", withoutDesc)
	}
}

func TestVisionEnhancementSkipsBackendDescribedImages(t *testing.T) {
	invoker := &visionEnhanceCaptureInvoker{}
	swapVisionGlobals(t, fakeResolver, invoker.invoke, fakePrompt)
	png := "data:image/png;base64," + visionTestPNGBase64(t)
	marked := parser.DocItemFromMap(map[string]any{
		"doc_type_kwd": "image", "layout": "figure",
		"text": "Caption\nbackend desc", "image": png,
		backendDescribedKey: true,
	})
	plain := parser.DocItemFromMap(map[string]any{
		"doc_type_kwd": "image", "layout": "figure",
		"text": "Caption", "image": png,
	})
	result := parser.ParseResult{JSON: []parser.DocItem{marked, plain}}
	enhanced, handled, err := maybeDispatchVisionEnhancement(t.Context(), nil, utility.FileTypePDF, result, map[string]any{"tenant_id": "tenant-1"}, visionSettings{}, progress.Window{})
	if err != nil || !handled {
		t.Fatalf("enhancement failed: %v", err)
	}
	if len(invoker.images) != 1 {
		t.Fatalf("backend-described image should be skipped: %d VLM calls", len(invoker.images))
	}
	if len(enhanced.JSON) != 2 {
		t.Fatalf("items lost: %#v", enhanced.JSON)
	}
	first := enhanced.JSON[0].ToMap()
	if text, _ := first["text"].(string); text != "Caption\nbackend desc" {
		t.Fatalf("backend-described text duplicated or changed: %q", text)
	}
	if _, ok := first[backendDescribedKey]; ok {
		t.Fatalf("marker leaked to output: %#v", first)
	}
	second := enhanced.JSON[1].ToMap()
	if text, _ := second["text"].(string); !strings.Contains(text, "a diagram of a pipeline") {
		t.Fatalf("undescribed image not enhanced: %q", text)
	}
	if _, ok := second[backendDescribedKey]; ok {
		t.Fatalf("marker leaked to output: %#v", second)
	}
}

func TestStripBackendDescribedResultClearsMarker(t *testing.T) {
	result := parser.ParseResult{JSON: []parser.DocItem{
		parser.DocItemFromMap(map[string]any{"doc_type_kwd": "image", "text": "t", backendDescribedKey: true}),
		parser.NewTextJSONItem("plain"),
	}}
	stripped := stripBackendDescribedResult(result)
	for _, item := range stripped.JSON {
		if _, ok := item.ToMap()[backendDescribedKey]; ok {
			t.Fatalf("marker leaked: %#v", item.ToMap())
		}
	}
	if text, _ := stripped.JSON[0].ToMap()["text"].(string); text != "t" {
		t.Fatalf("text changed: %q", text)
	}
}

func TestPDFInlineMediaBudgetAndCacheErrors(t *testing.T) {
	t.Setenv("RAGFLOW_MEDIA_MAX_IMAGES_PER_RUN", "1")
	cache := &materializeCache{}
	ctx := media.WithCache(t.Context(), cache)
	data := picturePNG(t)
	inline := parser.ImageItem{Text: "caption", Image: encodeMediaDataURI("image/png", data)}
	other := parser.ImageItem{Text: "keep me", Image: visionTestPNGBase64(t)}
	result := parser.ParseResult{JSON: []parser.DocItem{inline, inline, other}}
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
	var first *entity.MediaRef
	for i, item := range result.JSON {
		m := item.ToMap()
		data, ref, err := ResolveMediaRef(ctx, m)
		if err != nil || ref == nil || ref.MIME != "image/jpeg" || !bytes.Equal(data, buf.Bytes()) || m["media_preview"] != nil {
			t.Fatalf("inline %d: ref=%+v err=%v warnings=%v", i, ref, err, result.Warnings)
		}
		if first != nil && *first != *ref {
			t.Fatal("equivalent encodings should share a media reference")
		}
		first = ref
	}
}

func TestPDFMonkeyOCRArchiveImages(t *testing.T) {
	withSVGTranscoderForTest(t, nil)
	const svg = `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`
	var encoded bytes.Buffer
	if err := tiff.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 4, 4)), nil); err != nil {
		t.Fatal(err)
	}
	store := withMemoryStorage(t)
	for _, tc := range []struct {
		name, mime string
		data       []byte
	}{
		{"figure.svg", "image/svg+xml", []byte(svg)},
		{"figure.tiff", "image/tiff", encoded.Bytes()},
	} {
		var buf bytes.Buffer
		writer := zip.NewWriter(&buf)
		layout, _ := writer.Create("sample/sample.json")
		_, _ = layout.Write([]byte(`{"layouts":[{"label":"Picture","content":"![figure](images/` + tc.name + `)"}]}`))
		file, _ := writer.Create("sample/images/" + tc.name)
		_, _ = file.Write(tc.data)
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		ctx := media.WithCache(t.Context(), &materializeCache{})
		result, err := monkeyOCRv2ParseArchive(ctx, "sample.pdf", buf.Bytes(), media.NewBudget())
		if err != nil || len(result.JSON) != 1 {
			t.Fatalf("archive: %v, %v", result.JSON, err)
		}
		if err := cachePDFFigures(ctx, nil, &result); err != nil {
			t.Fatal(err)
		}
		item := result.JSON[0].ToMap()
		data, ref, err := ResolveMediaRef(ctx, item)
		if err != nil || ref == nil || ref.MIME != tc.mime || !bytes.Equal(data, tc.data) || item["image"] != nil {
			t.Fatalf("cached %s: %v, %v, warnings=%v", tc.name, item, err, result.Warnings)
		}
		if _, err := DefaultImageUploader(ctx, "kb", tc.name, data); err != nil {
			t.Fatal(err)
		}
		got, err := store.Get(ctx, "kb", tc.name)
		if err != nil || !bytes.Equal(got, tc.data) {
			t.Fatalf("upload %s: bytes=%d err=%v", tc.name, len(got), err)
		}
	}
}
