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

package doctype

import (
	"reflect"
	"testing"
)

// TestPageParseResultOffsetBox pins that Offset shifts every coordinate on a
// TextBox, including FigureBounds and Positions. Missing any one field leaves
// a misplaced box in the assembled page.
func TestPageParseResultOffsetBox(t *testing.T) {
	res := PageParseResult{
		Boxes: []TextBox{{
			X0: 10, X1: 20, Top: 30, Bottom: 40,
			FigureBounds: &Position{Left: 10, Right: 20, Top: 30, Bottom: 40},
			Positions:    []Position{{Left: 10, Right: 20, Top: 30, Bottom: 40}},
		}},
	}
	res.Offset(100, 200, 3)
	b := res.Boxes[0]
	if b.X0 != 110 || b.X1 != 120 || b.Top != 230 || b.Bottom != 240 {
		t.Errorf("box coords = %v/%v/%v/%v, want 110/120/230/240", b.X0, b.X1, b.Top, b.Bottom)
	}
	if b.FigureBounds == nil || b.FigureBounds.Left != 110 || b.FigureBounds.Bottom != 240 {
		t.Errorf("FigureBounds = %+v, want shifted by 100/200", b.FigureBounds)
	}
	if len(b.Positions) != 1 || b.Positions[0].Left != 110 || b.Positions[0].Top != 230 {
		t.Errorf("Positions = %+v, want shifted by 100/200", b.Positions)
	}
}

// TestPageParseResultOffsetTable pins TableItem coordinate shifting. Cells stay
// in crop-pixel space (CropOff carries the shift); Region*/Positions scale in
// PDF-point space. Offsetting by zero must be a no-op.
func TestPageParseResultOffsetTable(t *testing.T) {
	res := PageParseResult{
		Tables: []TableItem{{
			Positions:       []Position{{Left: 10, Right: 20, Top: 30, Bottom: 40}},
			RegionPositions: []Position{{Left: 10, Right: 20, Top: 30, Bottom: 40}},
			RegionLeft:      10, RegionRight: 20, RegionTop: 30, RegionBottom: 40,
			CropOffX: 5, CropOffY: 7, Scale: 3,
			Cells: []TSRCell{{X0: 1, Y0: 2, X1: 3, Y1: 4}},
		}},
	}
	res.Offset(100, 200, 3)
	tbl := res.Tables[0]
	if tbl.Positions[0].Left != 110 || tbl.Positions[0].Top != 230 {
		t.Errorf("table Positions = %+v, want 110/230", tbl.Positions[0])
	}
	if tbl.RegionPositions[0].Left != 110 || tbl.RegionPositions[0].Bottom != 240 {
		t.Errorf("RegionPositions = %+v, want shifted", tbl.RegionPositions[0])
	}
	if tbl.RegionLeft != 110 || tbl.RegionRight != 120 || tbl.RegionTop != 230 || tbl.RegionBottom != 240 {
		t.Errorf("Region* = %v/%v/%v/%v, want 110/120/230/240", tbl.RegionLeft, tbl.RegionRight, tbl.RegionTop, tbl.RegionBottom)
	}
	// CropOff is crop-pixel space: shift = PDF-point * scale.
	if tbl.CropOffX != 305 || tbl.CropOffY != 607 {
		t.Errorf("CropOff = %v/%v, want 305/607 (5+100*3, 7+200*3)", tbl.CropOffX, tbl.CropOffY)
	}
	// Cells stay in crop-pixel space.
	if tbl.Cells[0].X0 != 1 || tbl.Cells[0].Y0 != 2 {
		t.Errorf("Cells changed = %+v, want unchanged (CropOff carries shift)", tbl.Cells[0])
	}

	// Adversarial: offset by zero must be a no-op.
	zero := PageParseResult{Tables: []TableItem{{CropOffX: 5, CropOffY: 7, RegionLeft: 10}}}
	zero.Offset(0, 0, 3)
	if zero.Tables[0].CropOffX != 5 || zero.Tables[0].RegionLeft != 10 {
		t.Errorf("offset(0,0) changed values: %+v", zero.Tables[0])
	}
}

// TestPageParseResultOffsetDLA pins DLARegion shifting. DLARegion coords are
// image-pixel space, so the shift is PDF-point offset * scale.
func TestPageParseResultOffsetDLA(t *testing.T) {
	res := PageParseResult{
		DLARegions: []DLAPageRegions{{
			Page:    0,
			Regions: []DLARegion{{X0: 30, Y0: 60, X1: 60, Y1: 90}},
		}},
	}
	res.Offset(100, 200, 3) // scale=3: image-pixel shift = 300/600
	r := res.DLARegions[0].Regions[0]
	if r.X0 != 330 || r.Y0 != 660 || r.X1 != 360 || r.Y1 != 690 {
		t.Errorf("DLARegion = %+v, want 330/660/360/690", r)
	}
}

// TestPageParseResultOffsetVHSpan pins EE VHPageSpan CropOff shifting.
func TestPageParseResultOffsetVHSpan(t *testing.T) {
	res := PageParseResult{
		Tables: []TableItem{{
			VHPageSpans: []VHPageSpan{{Page: 0, CropOffX: 5, CropOffY: 7}},
		}},
	}
	res.Offset(100, 200, 3) // crop-pixel shift = 100*3, 200*3
	span := res.Tables[0].VHPageSpans[0]
	if span.CropOffX != 305 || span.CropOffY != 607 {
		t.Errorf("VHPageSpan CropOff = %v/%v, want 305/607", span.CropOffX, span.CropOffY)
	}
}

// TestRegionWireField pins that Region is an optional wire field on the page
// request (omitempty) and a Go-level field on PageInput. Reflection is used so
// the test compiles before the fields exist and fails on a real assertion.
func TestRegionWireField(t *testing.T) {
	req := PageParseRequest{}
	rt := reflect.TypeOf(req)
	f, ok := rt.FieldByName("Region")
	if !ok {
		t.Fatal("PageParseRequest missing Region field")
	}
	if f.Type.Kind() != reflect.Ptr {
		t.Errorf("Region kind = %v, want pointer (optional)", f.Type.Kind())
	}
	tag := f.Tag.Get("json")
	if tag != "region,omitempty" {
		t.Errorf("Region json tag = %q, want region,omitempty", tag)
	}

	in := PageInput{}
	it := reflect.TypeOf(in)
	if _, ok := it.FieldByName("Region"); !ok {
		t.Fatal("PageInput missing Region field")
	}
}
