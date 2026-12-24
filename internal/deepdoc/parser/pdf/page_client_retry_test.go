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
	"math"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	doctype "ragflow/internal/deepdoc/parser/type"
)

// retryObservingParser returns empty boxes on its first ParsePage call and a
// box on subsequent calls, so the page pipeline must retry at a higher zoom.
type retryObservingParser struct {
	inputs []doctype.PageInput
}

func (r *retryObservingParser) ParsePage(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
	r.inputs = append(r.inputs, in)
	res := doctype.PageParseResult{PageNumber: in.PageNumber, PageHeight: 100, PageWidth: 100}
	if len(r.inputs) > 1 {
		res.Boxes = []doctype.TextBox{{Text: "recovered", Top: 1, Bottom: 2}}
	}
	return res, nil
}

// TestParseWithPageClientRetriesAtHigherZoom is the RED test for bringing the
// unified page pipeline to parity with the old processPage path: when a page
// yields no boxes at the default DLA zoom and Config.Zoom>=1, it must re-render
// at min(Zoom*DlaScale, 9)*72 DPI and re-run the page parser. The engine's
// RenderPageImageFunc records the DPIs used, and the parser records the zooms.
func TestParseWithPageClientRetriesAtHigherZoom(t *testing.T) {
	var dpis []float64
	engine := &MockEngine{
		NumPages: 1, RenderW: 100, RenderH: 100,
		RenderPageImageFunc: func(_ int, dpi float64) (image.Image, error) {
			dpis = append(dpis, dpi)
			return image.NewRGBA(image.Rect(0, 0, 100, 100)), nil
		},
	}
	rec := &retryObservingParser{}
	cfg := pdf.DefaultParserConfig()
	cfg.Zoom = 3 // enable retry
	p := NewParser(cfg)

	res, err := p.ParseWithPageClient(t.Context(), engine, rec)
	if err != nil {
		t.Fatalf("ParseWithPageClient: %v", err)
	}
	if len(rec.inputs) != 2 {
		t.Fatalf("page parser called %d times, want 2 (default + retry)", len(rec.inputs))
	}
	wantRetryZoom := math.Min(cfg.Zoom*pdf.DlaScale, 9.0)
	if rec.inputs[0].Zoom != pdf.DlaScale {
		t.Errorf("first zoom = %v, want %v", rec.inputs[0].Zoom, pdf.DlaScale)
	}
	if rec.inputs[1].Zoom != wantRetryZoom {
		t.Errorf("retry zoom = %v, want %v", rec.inputs[1].Zoom, wantRetryZoom)
	}
	if len(dpis) != 2 || dpis[1] != wantRetryZoom*72 {
		t.Fatalf("render DPIs = %v, want second = %v", dpis, wantRetryZoom*72)
	}
	if len(res.Sections) == 0 {
		t.Fatal("retry result produced no sections")
	}
}
