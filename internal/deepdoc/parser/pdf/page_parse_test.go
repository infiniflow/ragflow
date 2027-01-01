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

package pdf

import (
	"image"
	"strings"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	doctype "ragflow/internal/deepdoc/parser/type"
)

// TestParsePageFromRenderEnvelope drives the page-level entry point the parser
// docker will call for POST /parse/page. Given an already-rendered page image
// plus its text layer and the render zoom, it must return a wire result whose
// page geometry is in PDF-point space (image pixels / zoom) and whose DLA
// regions are carried through. This is the RED test for the docker-side page
// core (S4 slice 2).
func TestParsePageFromRenderEnvelope(t *testing.T) {
	analyzer := &MockDocAnalyzer{Healthy: true, DLARegions: []pdf.DLARegion{
		{X0: 90, Y0: 180, X1: 810, Y1: 540, Label: "figure", Confidence: 0.95},
	}}
	cfg := pdf.DefaultParserConfig()
	p := NewParser(cfg)

	const zoom = 9.0
	pageImg := image.NewRGBA(image.Rect(0, 0, 900, 900))
	// Empty text layer => scan page; MockDocAnalyzer has no OCR boxes, so no
	// text boxes are produced. The page result still carries geometry + DLA.
	res := p.ParsePageFromRender(t.Context(), pageImg, nil, 4, zoom, analyzer, []doctype.PageFeature{doctype.PageFeatureOCR, doctype.PageFeatureLayout}, nil)

	if res.PageNumber != 4 {
		t.Errorf("PageNumber = %d, want 4", res.PageNumber)
	}
	if res.PageHeight != 100 || res.PageWidth != 100 {
		t.Errorf("page geometry = %v x %v, want 100 x 100 (900/9)", res.PageWidth, res.PageHeight)
	}
	if len(res.DLARegions) != 1 || res.DLARegions[0].Page != 4 {
		t.Errorf("DLA regions = %+v, want one region on page 4", res.DLARegions)
	}
	if res.Err != "" {
		t.Errorf("unexpected error: %s", res.Err)
	}
}

// TestParsePageFromRenderBackfillsStats is the RED test for the page-service
// layout-stat regression. The in-process path stores the (possibly OCR-
// augmented) chars plus IsEnglish/IsScanNoise into the per-page result, and
// assembleDocument consumes them for median/English detection when OCR was
// used. The page path must write the very same fields back into the wire
// result, otherwise assembleDocument falls back to fallback-10 medians and a
// false English flag. A clean English digital page makes all three fields
// observably non-zero, so a dropped write fails the assertion.
func TestParsePageFromRenderBackfillsStats(t *testing.T) {
	// Long lowercase English text: DetectEnglishPage=true, IsScanNoise=false.
	text := "The quick brown fox jumps over the lazy dog near the river bank. "
	chars := []pdf.TextChar{}
	for i := 0; i < len(text); i++ {
		chars = append(chars, pdf.TextChar{
			Text: string(text[i]), X0: float64(i), X1: float64(i) + 1,
			Top: 10, Bottom: 18, PageNumber: 0,
		})
	}
	analyzer := &MockDocAnalyzer{Healthy: true}
	p := NewParser(pdf.DefaultParserConfig())
	pageImg := image.NewRGBA(image.Rect(0, 0, 900, 900))

	res := p.ParsePageFromRender(t.Context(), pageImg, chars, 0, 3, analyzer, []doctype.PageFeature{doctype.PageFeatureOCR, doctype.PageFeatureLayout}, nil)

	if !res.IsEnglish {
		t.Errorf("IsEnglish = false, want true (English text layer must be carried into the wire result)")
	}
	if res.IsScanNoise {
		t.Errorf("IsScanNoise = true, want false for a clean English text layer")
	}
	if len(res.Chars) == 0 {
		t.Errorf("Chars is empty, want the page text layer carried back for assembleDocument")
	}
}

// TestParsePageFromRenderBackfillsSyntheticChars covers matrix cell #5: a scan
// page where OCR succeeds but produces boxes with no usable text layer. The
// in-process processPageBoxes synthesises one TextChar per OCR box so downstream
// median stays meaningful; the page path must carry those synthetic chars into
// the wire result even though OCRUsed=true. Adversarial to a naive implementation
// that only forwards the original (empty) text layer.
func TestParsePageFromRenderBackfillsSyntheticChars(t *testing.T) {
	// Empty text layer => isScanNoise=true => OCR detect+rec path.
	analyzer := &MockDocAnalyzer{
		Healthy:  true,
		OCRBoxes: []pdf.OCRBox{{X0: 20, Y0: 20, X1: 280, Y1: 80, X2: 280, Y2: 20, X3: 20, Y3: 80}},
		OCRTexts: []pdf.OCRText{{Text: "SYNTHETIC", Confidence: 0.9}},
	}
	p := NewParser(pdf.DefaultParserConfig())
	pageImg := image.NewRGBA(image.Rect(0, 0, 300, 300))

	res := p.ParsePageFromRender(t.Context(), pageImg, nil, 0, 3, analyzer, []doctype.PageFeature{doctype.PageFeatureOCR, doctype.PageFeatureLayout}, nil)

	if !res.OCRUsed {
		t.Fatalf("OCRUsed = false, want true for a scan page with OCR boxes")
	}
	if len(res.Chars) == 0 {
		t.Fatalf("Chars empty: OCR-synthesised chars must be carried into the wire result for median recompute")
	}
	joined := ""
	for _, c := range res.Chars {
		joined += c.Text
	}
	if !strings.Contains(joined, "S") {
		t.Errorf("synthetic chars = %q, want OCR-derived glyphs", joined)
	}
}

// TestParsePageFromRenderRejectsEmptyFeatures pins that an empty features list
// fails explicitly instead of silently running both stages. The HTTP handler
// and local parser already reject empty features; the page core must agree.
func TestParsePageFromRenderRejectsEmptyFeatures(t *testing.T) {
	analyzer := &MockDocAnalyzer{Healthy: true}
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))
	res := NewParser(pdf.DefaultParserConfig()).ParsePageFromRender(
		t.Context(), img, nil, 0, 3, analyzer, nil, nil)
	if res.Err != "features required" {
		t.Errorf("Err = %q, want %q", res.Err, "features required")
	}
}
