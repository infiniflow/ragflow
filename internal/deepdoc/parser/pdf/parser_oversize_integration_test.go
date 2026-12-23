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

// regionRecordingParser records each PageInput.Region it receives and returns
// a box so the caller can assert tiling happened.
type regionRecordingParser struct {
	regions    []*doctype.Region
	textLayers [][]doctype.TextChar
	features   [][]doctype.PageFeature
}

func (r *regionRecordingParser) ParsePage(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
	r.regions = append(r.regions, in.Region)
	r.textLayers = append(r.textLayers, in.TextLayer)
	r.features = append(r.features, in.Features)
	// A real PageParser returns whole-page coordinates: shift the tile-local
	// box by Region so each tile's box lands in its own core.
	dx, dy := 0.0, 0.0
	if in.Region != nil {
		dx, dy = in.Region.OffsetX, in.Region.OffsetY
	}
	return doctype.PageParseResult{
		PageNumber: in.PageNumber,
		Boxes:      []doctype.TextBox{{Text: "t", X0: dx + 100, X1: dx + 101, Top: dy + 100, Bottom: dy + 101}},
	}, nil
}

// TestParsePageViaParserTilesOversize pins that an oversized page is split into
// multiple ParsePage calls, each carrying a non-nil Region, and that the
// returned boxes are concatenated (whole-page coordinates come from the server).
func TestParsePageViaParserTilesOversize(t *testing.T) {
	eng := &wideEngine{MockEngine: &MockEngine{NumPages: 1, RenderW: 100, RenderH: 100}}
	rp := &regionRecordingParser{}
	p := NewParser(doctype.DefaultParserConfig())

	res := p.parsePageViaParser(context.Background(), eng, 0, doctype.DlaScale, rp)

	if len(rp.regions) < 2 {
		t.Fatalf("ParsePage calls = %d, want >= 2 for oversized page", len(rp.regions))
	}
	// All tile calls carry a Region; the final overview call has Region=nil.
	for i, reg := range rp.regions[:len(rp.regions)-1] {
		if reg == nil {
			t.Errorf("tile call %d Region is nil", i)
		}
	}
	if rp.regions[len(rp.regions)-1] != nil {
		t.Error("overview call Region must be nil")
	}
	if len(res.Boxes) == 0 {
		t.Error("boxes empty, want overview result")
	}
	if res.PageHeight <= 0 || res.PageWidth <= 0 {
		t.Errorf("page dims = %v/%v, want whole-page size", res.PageHeight, res.PageWidth)
	}
}

// TestParsePageViaParserNormalNoRegion is adversarial: a normal page must take
// the original single-call path with no Region (zero regression).
func TestParsePageViaParserNormalNoRegion(t *testing.T) {
	// MockEngine has no PageSize -> oversized() returns false -> normal path.
	eng := &MockEngine{NumPages: 1, RenderW: 100, RenderH: 100}
	rp := &regionRecordingParser{}
	p := NewParser(doctype.DefaultParserConfig())

	p.parsePageViaParser(context.Background(), eng, 0, doctype.DlaScale, rp)

	if len(rp.regions) != 1 {
		t.Fatalf("ParsePage calls = %d, want 1 for normal page", len(rp.regions))
	}
	if rp.regions[0] != nil {
		t.Errorf("normal page Region = %+v, want nil", rp.regions[0])
	}
}

// ensure image is referenced (wideEngine.RenderRegion uses image.Rectangle)
var _ = image.Rectangle{}

// TestOversizedDigitalPDF_TileHasNoTextLayer pins that a digital (text-bearing)
// oversized page does NOT forward its whole-page text layer to tiles. Passing
// whole-page chars to a tile-local image makes the service match them with
// tile-local detect boxes, emit whole-page coords, then double-offset them.
func TestOversizedDigitalPDF_TileHasNoTextLayer(t *testing.T) {
	eng := &wideEngine{MockEngine: &MockEngine{
		NumPages: 1, RenderW: 100, RenderH: 100,
		Chars: map[int][]doctype.TextChar{0: {{X0: 50, X1: 60, Top: 5000, Bottom: 5010, Text: "far-text"}}},
	}}
	rp := &regionRecordingParser{}
	p := NewParser(doctype.DefaultParserConfig())
	p.parsePageViaParser(context.Background(), eng, 0, doctype.DlaScale, rp)

	// A clean digital oversized page emits native CharsToBoxes and skips
	// tiling entirely: the only page-service call is the [layout] overview.
	if len(rp.textLayers) != 1 {
		t.Fatalf("ParsePage calls = %d, want 1 (digital page: overview only)", len(rp.textLayers))
	}
	if len(rp.features) != 1 || !hasFeature(rp.features[0], doctype.PageFeatureLayout) {
		t.Errorf("overview features = %v, want [layout]", rp.features)
	}
}
