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

package table

import (
	"slices"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func TestFindTailTrimsKeepsOneOwner(t *testing.T) {
	regions := []pdf.DLARegion{
		{X0: 40, X1: 440, Y0: 100, Y1: 700, Label: pdf.LayoutTypeTable},
		{X0: 40, X1: 380, Y0: 400, Y1: 700, Label: pdf.LayoutTypeTable},
	}
	boxes := []pdf.TextBox{
		{X0: 80, X1: 350, Top: 150, Bottom: 170, Text: "upper"},
		{X0: 80, X1: 350, Top: 420, Bottom: 460, Text: "lower"},
	}
	matches := MatchTableRegions(boxes, regions, 1)
	trims := FindTailTrims(matches, boxes, 1)
	if len(trims) != 1 {
		t.Fatalf("got %v, want one trim", trims)
	}
	trim := trims[0]
	if trim.UpperIndex != 0 || trim.LowerIndex != 1 ||
		trim.TrimmedUpper.Region.Y1 != regions[1].Y0 || !slices.Equal(trim.TrimmedUpper.BoxIdx, []int{0}) {
		t.Fatalf("cut must leave the lower text with only the lower table: %+v", trim)
	}
	if matches[0].Region != regions[0] || !slices.Equal(matches[0].BoxIdx, []int{0, 1}) {
		t.Fatalf("original upper match changed before extraction: %+v", matches[0])
	}

	narrow := regions[1]
	narrow.X1 = 355
	matches = MatchTableRegions(boxes, []pdf.DLARegion{regions[0], narrow}, 1)
	if trims := FindTailTrims(matches, boxes, 1); len(trims) != 0 {
		t.Fatalf("overlap is less than 80%% of the wider table: %+v", trims)
	}

	boxes = append(boxes, pdf.TextBox{X0: 390, X1: 420, Top: 420, Bottom: 460, Text: "right cell"})
	matches = MatchTableRegions(boxes, regions, 1)
	if trims := FindTailTrims(matches, boxes, 1); len(trims) != 0 {
		t.Fatalf("cut would orphan the right cell: %+v", trims)
	}
}

func TestFindTailTrimsCountsOnlyValidPairs(t *testing.T) {
	regions := []pdf.DLARegion{
		{X0: 0, X1: 100, Y0: 100, Y1: 700, Label: pdf.LayoutTypeTable},
		{X0: 0, X1: 100, Y0: 400, Y1: 700, Label: pdf.LayoutTypeTable},
		{X0: 20, X1: 120, Y0: 400, Y1: 700, Label: pdf.LayoutTypeTable},
	}
	boxes := []pdf.TextBox{
		{X0: 3, X1: 10, Top: 150, Bottom: 170, Text: "upper"},
		{X0: 3, X1: 10, Top: 430, Bottom: 450, Text: "lower"},
		{X0: 105, X1: 115, Top: 470, Bottom: 490, Text: "independent"},
	}
	for _, tc := range []struct {
		name    string
		regions []pdf.DLARegion
	}{
		{name: "original pair", regions: regions[:2]},
		{name: "unrelated geometric candidate", regions: regions},
	} {
		t.Run(tc.name, func(t *testing.T) {
			matches := MatchTableRegions(boxes, tc.regions, 1)
			if len(matches) != len(tc.regions) ||
				!slices.Equal(matches[0].BoxIdx, []int{0, 1}) ||
				!slices.Equal(matches[1].BoxIdx, []int{1}) {
				t.Fatalf("unexpected original matches: %+v", matches)
			}
			if len(matches) == 3 && (!isOverlappingTableTail(matches[0].Region, matches[2].Region) ||
				!slices.Equal(matches[2].BoxIdx, []int{2})) {
				t.Fatalf("third region must compete by geometry alone: %+v", matches[2])
			}
			trims := FindTailTrims(matches, boxes, 1)
			if len(trims) != 1 || trims[0].UpperIndex != 0 || trims[0].LowerIndex != 1 ||
				!slices.Equal(trims[0].TrimmedUpper.BoxIdx, []int{0}) ||
				trims[0].TrimmedUpper.Region.Y1 != regions[1].Y0 {
				t.Fatalf("want only the trim giving box 0 to the upper region and box 1 to the lower region, got %+v", trims)
			}
		})
	}
	t.Run("competing lower regions", func(t *testing.T) {
		competitor := regions[1]
		competitor.Y0 = 410
		for _, lower := range []pdf.DLARegion{regions[1], competitor} {
			pair := MatchTableRegions(boxes, []pdf.DLARegion{regions[0], lower}, 1)
			if trims := FindTailTrims(pair, boxes, 1); len(trims) != 1 {
				t.Fatalf("lower region must be valid in isolation, got %+v", trims)
			}
		}
		matches := MatchTableRegions(boxes, []pdf.DLARegion{regions[0], regions[1], competitor}, 1)
		if trims := FindTailTrims(matches, boxes, 1); len(trims) != 0 {
			t.Fatalf("both lower regions claim the same text, got %+v", trims)
		}
	})
	t.Run("cut crosses text", func(t *testing.T) {
		boxes := slices.Clone(boxes)
		boxes[1].Top, boxes[1].Bottom = 395, 410
		matches := MatchTableRegions(boxes, regions[:2], 1)
		if trims := FindTailTrims(matches, boxes, 1); len(trims) != 0 {
			t.Fatalf("cut through box 1 must be rejected, got %+v", trims)
		}
	})
}

func TestSplitTableMatchUsesGapBetweenOutlines(t *testing.T) {
	region := pdf.DLARegion{X0: 40, X1: 440, Y0: 100, Y1: 700, Label: pdf.LayoutTypeTable}
	item := pdf.TableItem{
		Scale: 2, CropOffY: 70,
		Grid: [][]pdf.TSRCell{{{Text: "parent"}}},
		Cells: []pdf.TSRCell{
			{X0: 10, X1: 400, Y0: 235, Y1: 600, Label: "table"},
			{X0: 10, X1: 400, Y0: 20, Y1: 140, Label: "table"},
		},
	}
	for _, tc := range []struct {
		name      string
		extra     pdf.TextBox
		wantUpper []int
	}{
		{name: "empty gap", wantUpper: []int{0}},
		{
			name: "heading in gap", wantUpper: []int{0},
			extra: pdf.TextBox{X0: 50, X1: 110, Top: 125, Bottom: 136, Text: "Detailed Review", LayoutType: pdf.LayoutTypeTitle},
		},
		{
			name: "caption in gap", wantUpper: []int{0},
			extra: pdf.TextBox{X0: 50, X1: 110, Top: 125, Bottom: 136, Text: "Table 2", LayoutType: pdf.DLALabelTableCaption},
		},
		{
			name: "heading inside upper outline", wantUpper: []int{0, 2},
			extra: pdf.TextBox{X0: 50, X1: 110, Top: 90, Bottom: 100, Text: "Subheading", LayoutType: pdf.LayoutTypeTitle},
		},
		{
			name:  "cell text in gap",
			extra: pdf.TextBox{X0: 50, X1: 110, Top: 125, Bottom: 136, Text: "cell text", LayoutType: pdf.LayoutTypeTable},
		},
		{
			name:  "heading across cut",
			extra: pdf.TextBox{X0: 50, X1: 110, Top: 100, Bottom: 110, Text: "crossing", LayoutType: pdf.LayoutTypeTitle},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boxes := []pdf.TextBox{
				{X0: 30, X1: 210, Top: 75, Bottom: 88, Text: "upper"},
				{X0: 30, X1: 210, Top: 175, Bottom: 185, Text: "lower"},
			}
			if tc.extra.Text != "" {
				boxes = append(boxes, tc.extra)
			}
			matches := MatchTableRegions(boxes, []pdf.DLARegion{region}, item.Scale)
			parts := SplitTableMatch(matches[0], item, boxes)
			if tc.wantUpper == nil {
				if len(parts) != 0 {
					t.Fatalf("want to keep the original table, got %+v", parts)
				}
				return
			}
			if len(parts) != 2 ||
				parts[0].Region.Y1 != 210 || parts[1].Region.Y0 != 305 ||
				!slices.Equal(parts[0].BoxIdx, tc.wantUpper) || !slices.Equal(parts[1].BoxIdx, []int{1}) {
				t.Fatalf("want separate crops with each table's own text, got %+v", parts)
			}
		})
	}

	item.Cells[0].X0, item.Cells[0].X1 = 220, 410
	boxes := []pdf.TextBox{
		{X0: 30, X1: 210, Top: 75, Bottom: 88, Text: "upper"},
		{X0: 30, X1: 210, Top: 175, Bottom: 185, Text: "lower"},
	}
	matches := MatchTableRegions(boxes, []pdf.DLARegion{region}, item.Scale)
	if parts := SplitTableMatch(matches[0], item, boxes); len(parts) != 0 {
		t.Fatalf("overlap is less than 50%% of the wider outline: %+v", parts)
	}
}
