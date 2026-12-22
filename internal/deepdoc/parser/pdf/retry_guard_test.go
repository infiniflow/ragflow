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

type retryCountingParser struct{ calls int }

func (r *retryCountingParser) ParsePage(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
	r.calls++
	res := doctype.PageParseResult{PageNumber: in.PageNumber}
	if r.calls > 1 {
		res.Boxes = []doctype.TextBox{{Text: "recovered", Top: 1, Bottom: 2}}
	}
	return res, nil
}

func TestParseWithPageClientSkipsUnsafeRetryZoom(t *testing.T) {
	renders := 0
	engine := &MockEngine{
		NumPages: 1, RenderW: 12000, RenderH: 12000,
		RenderPageImageFunc: func(_ int, _ float64) (image.Image, error) {
			renders++
			return image.NewRGBA(image.Rect(0, 0, 12000, 12000)), nil
		},
	}
	rec := &retryCountingParser{}
	cfg := pdf.DefaultParserConfig()
	cfg.Zoom = 3
	p := NewParser(cfg)

	if _, err := p.ParseWithPageClient(t.Context(), engine, rec); err != nil {
		t.Fatalf("ParseWithPageClient: %v", err)
	}
	if renders != 1 || rec.calls != 1 {
		t.Fatalf("renders=%d calls=%d, want 1/1 (unsafe retry zoom must be skipped)", renders, rec.calls)
	}
}

func TestParsePageViaParserRetryUsesActualZoomDenominator(t *testing.T) {
	renders := 0
	engine := &MockEngine{
		NumPages: 1, RenderW: 3000, RenderH: 3000,
		RenderPageImageFunc: func(_ int, _ float64) (image.Image, error) {
			renders++
			return image.NewRGBA(image.Rect(0, 0, 3000, 3000)), nil
		},
	}
	rec := &retryCountingParser{}
	cfg := pdf.DefaultParserConfig()
	cfg.Zoom = 3
	p := NewParser(cfg)
	// First render at zoom=1 gives 3000x3000; retryZoom=9 would give 27000x27000
	// (>1e8 px) and must be rejected. Dividing by DlaScale=3 instead would
	// wrongly predict 9000x9000 and allow the render.
	p.parsePageViaParser(context.Background(), engine, 0, 1.0, rec)
	if renders != 1 || rec.calls != 1 {
		t.Fatalf("renders=%d calls=%d, want 1/1 (denominator must be first-pass zoom)", renders, rec.calls)
	}
}
