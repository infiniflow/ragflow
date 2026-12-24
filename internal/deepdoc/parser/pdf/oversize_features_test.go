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

	doctype "ragflow/internal/deepdoc/parser/type"
)

type recordedCall struct {
	features []doctype.PageFeature
	boxes    []doctype.TextBox
	region   *doctype.Region
}

type featureRecordingParser struct {
	calls []recordedCall
}

func (f *featureRecordingParser) ParsePage(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
	f.calls = append(f.calls, recordedCall{features: in.Features, boxes: in.Boxes, region: in.Region})
	return doctype.PageParseResult{
		PageNumber: in.PageNumber,
		Boxes:      []doctype.TextBox{{Text: "annotated", X0: 10, X1: 20, Top: 30, Bottom: 40}},
		Tables:     []doctype.TableItem{{RegionLeft: 10}},
		DLARegions: []doctype.DLAPageRegions{{Page: in.PageNumber}},
	}, nil
}

func imageForFeaturesTest() image.Image { return image.NewRGBA(image.Rect(0, 0, 4, 4)) }

func hasFeature(fs []doctype.PageFeature, f doctype.PageFeature) bool {
	for _, x := range fs {
		if x == f {
			return true
		}
	}
	return false
}

// TestOversizedDigitalPageUsesOverviewOnly: a clean digital oversized page must
// not be tiled; it emits native CharsToBoxes and runs a single [layout] overview
// carrying those boxes (saas oversize.go:91-93,139 parity).
func TestOversizedDigitalPageUsesOverviewOnly(t *testing.T) {
	eng := &wideEngine{MockEngine: &MockEngine{
		NumPages: 1, RenderW: 100, RenderH: 100,
		Chars: map[int][]doctype.TextChar{0: {
			{X0: 50, X1: 60, Top: 100, Bottom: 110, Text: "a"},
		}},
	}}
	rp := &featureRecordingParser{}
	p := NewParser(doctype.DefaultParserConfig())

	res := p.parsePageViaParser(context.Background(), eng, 0, doctype.DlaScale, rp)

	if len(rp.calls) != 1 {
		t.Fatalf("ParsePage calls = %d, want 1 (digital page: overview only, no tiles)", len(rp.calls))
	}
	c := rp.calls[0]
	if !hasFeature(c.features, doctype.PageFeatureLayout) || hasFeature(c.features, doctype.PageFeatureOCR) {
		t.Errorf("overview features = %v, want [layout] only", c.features)
	}
	if c.region != nil {
		t.Errorf("overview region = %+v, want nil", c.region)
	}
	if len(c.boxes) == 0 {
		t.Error("overview boxes empty, want native CharsToBoxes passed in")
	}
	if len(res.Tables) == 0 {
		t.Error("tables empty, want tables from overview")
	}
}

// TestOversizedScanPageTilesThenOverview: a scanned oversized page tiles with
// [ocr] (Region set, boxes nil) and then runs one [layout] overview; tables/dla
// come only from the overview, not the tiles.
func TestOversizedScanPageTilesThenOverview(t *testing.T) {
	eng := &wideEngine{MockEngine: &MockEngine{NumPages: 1, RenderW: 100, RenderH: 100}}
	rp := &featureRecordingParser{}
	p := NewParser(doctype.DefaultParserConfig())

	res := p.parsePageViaParser(context.Background(), eng, 0, doctype.DlaScale, rp)

	if len(rp.calls) < 2 {
		t.Fatalf("ParsePage calls = %d, want >= 2 (tiles + overview)", len(rp.calls))
	}
	tileCalls, overviewCalls := 0, 0
	for _, c := range rp.calls {
		if hasFeature(c.features, doctype.PageFeatureOCR) && !hasFeature(c.features, doctype.PageFeatureLayout) {
			tileCalls++
			if c.region == nil {
				t.Error("tile call region nil, want tile offset")
			}
			if c.boxes != nil {
				t.Errorf("tile call boxes = %d, want nil (tiles run pure OCR)", len(c.boxes))
			}
		}
		if hasFeature(c.features, doctype.PageFeatureLayout) && !hasFeature(c.features, doctype.PageFeatureOCR) {
			overviewCalls++
			if len(c.boxes) == 0 {
				t.Error("overview boxes empty, want tiled boxes passed in")
			}
		}
	}
	if tileCalls < 1 || overviewCalls != 1 {
		t.Errorf("tile calls=%d overview calls=%d, want >=1 and 1", tileCalls, overviewCalls)
	}
	if len(res.Tables) == 0 {
		t.Error("tables empty, want tables from overview")
	}
}

// TestLocalPageParserValidatesFeatures: the local path must reject an invalid
// feature combination rather than silently falling back to "run everything".
func TestLocalPageParserValidatesFeatures(t *testing.T) {
	lp := NewLocalPageParser(NewParser(doctype.DefaultParserConfig()), func() (doctype.DocAnalyzer, bool) {
		return &MockDocAnalyzer{Healthy: true}, true
	})
	img := imageForFeaturesTest()
	// boxes with region set is an invalid combination.
	_, err := lp.ParsePage(context.Background(), doctype.PageInput{
		PageNumber: 0, Image: img, Zoom: 1,
		Features: []doctype.PageFeature{doctype.PageFeatureLayout},
		Boxes:    []doctype.TextBox{{X0: 1, X1: 2}},
		Region:   &doctype.Region{OffsetX: 1, OffsetY: 2},
	})
	if err == nil {
		t.Fatal("LocalPageParser accepted boxes+region; want validation error")
	}
}
