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
	"context"
	"image"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	doctype "ragflow/internal/deepdoc/parser/type"
)

// TestLocalPageParserMatchesRender is the RED test for the local page-parser
// implementation: ParsePage must deliver the caller's image.Image straight to
// ParsePageFromRender (no JPEG round-trip) and produce the same wire result for
// the same inputs. The analyzer is a real MockDocAnalyzer so the assertion
// observes actual OCR/DLA side effects, not a silent mock.
func TestLocalPageParserMatchesRender(t *testing.T) {
	analyzer := &MockDocAnalyzer{
		Healthy: true,
		DLARegions: []pdf.DLARegion{
			{X0: 10, Y0: 10, X1: 90, Y1: 60, Label: pdf.LayoutTypeFigure, Confidence: 0.9},
		},
	}
	img := image.NewRGBA(image.Rect(0, 0, 100, 60))
	chars := []pdf.TextChar{{Text: "a", X0: 1, X1: 2, Top: 1, Bottom: 2}}
	in := doctype.PageInput{
		Image: img, TextLayer: chars, PageNumber: 3, Zoom: doctype.DlaScale,
		Features: []doctype.PageFeature{doctype.PageFeatureOCR, doctype.PageFeatureLayout},
	}

	lp := NewLocalPageParser(NewParser(pdf.DefaultParserConfig()), func() (doctype.DocAnalyzer, bool) {
		return analyzer, true
	})
	got, err := lp.ParsePage(context.Background(), in)
	if err != nil {
		t.Fatalf("ParsePage: %v", err)
	}
	want := NewParser(pdf.DefaultParserConfig()).ParsePageFromRender(
		context.Background(), img, chars, 3, doctype.DlaScale, analyzer, []doctype.PageFeature{doctype.PageFeatureOCR, doctype.PageFeatureLayout}, nil)

	if got.PageNumber != want.PageNumber || got.PageHeight != want.PageHeight || got.PageWidth != want.PageWidth {
		t.Fatalf("geometry got %+v want %+v", got, want)
	}
	if len(got.Boxes) != len(want.Boxes) || len(got.DLARegions) != len(want.DLARegions) {
		t.Fatalf("artifacts got boxes=%d dla=%d want boxes=%d dla=%d",
			len(got.Boxes), len(got.DLARegions), len(want.Boxes), len(want.DLARegions))
	}
	if got.PageHeight <= 0 {
		t.Fatalf("PageHeight = %v, want >0 (image must reach ParsePageFromRender)", got.PageHeight)
	}
}

// TestLocalPageParserNoFactoryFailsLoud is the adversarial test for the
// cgo/non-cgo boundary: with no in-process analyzer factory available, the
// local parser must return an explicit error rather than producing an empty
// page silently (AGENTS.md: 误配显式失败, no silent degradation).
func TestLocalPageParserNoFactoryFailsLoud(t *testing.T) {
	lp := NewLocalPageParser(NewParser(pdf.DefaultParserConfig()), nil)
	in := doctype.PageInput{Image: image.NewRGBA(image.Rect(0, 0, 10, 10)), PageNumber: 0, Zoom: doctype.DlaScale}
	_, err := lp.ParsePage(context.Background(), in)
	if err == nil {
		t.Fatal("ParsePage with no analyzer factory returned nil error; want explicit cgo required failure")
	}
}
