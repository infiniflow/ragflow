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

// overlapTileParser mimics a page parser that has already shifted a tile-local
// result into whole-page PDF-point coordinates. Every tile returns the same
// seam box plus a table and a DLA region, so the assembly must use core
// ownership to keep exactly one copy of the seam box while leaving tables and
// DLA regions untouched.
type overlapTileParser struct{ calls int }

func (o *overlapTileParser) ParsePage(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
	o.calls++
	return doctype.PageParseResult{
		PageNumber: in.PageNumber,
		Boxes:      []doctype.TextBox{{Text: "seam", X0: 620, X1: 630, Top: 100, Bottom: 110}},
		Tables:     []doctype.TableItem{{RegionLeft: 620, RegionRight: 630, RegionTop: 100, RegionBottom: 110}},
		DLARegions: []doctype.DLAPageRegions{{Page: in.PageNumber, Regions: []doctype.DLARegion{{X0: 620, Y0: 100, X1: 630, Y1: 110}}}},
	}, nil
}

func TestParsePageViaParserTilesOversizeCoreDedup(t *testing.T) {
	eng := &wideEngine{MockEngine: &MockEngine{NumPages: 1, RenderW: 100, RenderH: 100}}
	rp := &overlapTileParser{}
	p := NewParser(doctype.DefaultParserConfig())

	res := p.parsePageViaParser(context.Background(), eng, 0, doctype.DlaScale, rp)
	if rp.calls < 2 {
		t.Fatalf("tile calls = %d, want >= 2", rp.calls)
	}
	// The overview owns boxes/tables/dla: it runs once and its result replaces
	// the tile-concatenated artifacts. No per-tile table/dla duplication.
	if len(res.Boxes) != 1 {
		t.Fatalf("boxes = %d, want 1 (overview result)", len(res.Boxes))
	}
	if len(res.Tables) != 1 || len(res.DLARegions) != 1 {
		t.Errorf("tables/dla = %d/%d, want 1/1 (from overview only)", len(res.Tables), len(res.DLARegions))
	}
}

func TestParsePageViaParserOversizeWithLocalPageParser(t *testing.T) {
	// A clean digital oversized page exercises the full local pipeline:
	// native CharsToBoxes + a [layout] overview through LocalPageParser,
	// which must annotate the boxes without panicking or duplicating them.
	eng := &wideEngine{MockEngine: &MockEngine{
		NumPages: 1, RenderW: 100, RenderH: 100,
		Chars: map[int][]doctype.TextChar{0: {
			{X0: 50, X1: 60, Top: 100, Bottom: 110, Text: "a"},
		}},
	}}
	newAnalyzer := func() *MockDocAnalyzer {
		return &MockDocAnalyzer{
			Healthy: true,
			DLARegions: []pdf.DLARegion{
				{X0: 10, Y0: 10, X1: 90, Y1: 60, Label: pdf.LayoutTypeFigure, Confidence: 0.9},
			},
		}
	}
	p := NewParser(doctype.DefaultParserConfig())
	lp := NewLocalPageParser(p, func() (doctype.DocAnalyzer, bool) { return newAnalyzer(), true })

	res := p.parsePageViaParser(context.Background(), eng, 0, doctype.DlaScale, lp)
	if len(res.Boxes) == 0 {
		t.Fatal("oversized local parse produced no boxes")
	}
	seen := make(map[[2]float64]bool)
	for _, b := range res.Boxes {
		if b.X0 < 0 || b.X0 > res.PageWidth || b.Top < 0 || b.Top > res.PageHeight {
			t.Errorf("box outside whole page: %+v (page %vx%v)", b, res.PageWidth, res.PageHeight)
		}
		key := [2]float64{b.X0, b.Top}
		if seen[key] {
			t.Fatalf("duplicate box at %v across tiles (core ownership + Region required)", key)
		}
		seen[key] = true
	}
}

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

func BenchmarkParsePageViaParserCoreDedup(b *testing.B) {
	eng := &wideEngine{MockEngine: &MockEngine{NumPages: 1, RenderW: 100, RenderH: 100}}
	p := NewParser(doctype.DefaultParserConfig())
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		p.parsePageViaParser(context.Background(), eng, 0, doctype.DlaScale, &overlapTileParser{})
	}
}
