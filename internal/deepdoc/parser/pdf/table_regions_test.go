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
	"reflect"
	"strings"
	"testing"

	tbl "ragflow/internal/deepdoc/parser/pdf/table"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

type tableRegionAnalyzer struct {
	MockDocAnalyzer
	cellsForCrop func(context.Context) []pdf.TSRCell
}

func (a *tableRegionAnalyzer) TSR(ctx context.Context, _ image.Image) ([]pdf.TSRCell, error) {
	offX, _ := ctx.Value(cropOffXKey).(float64)
	offY, _ := ctx.Value(cropOffYKey).(float64)
	cells := a.cellsForCrop(ctx)
	for i := range cells {
		cells[i] = tbl.CellAddOffset(cells[i], -offX, -offY)
	}
	return cells, nil
}

func TestEnrichOnePageWithDeepDocKeepsHeadingOutsideSplitTables(t *testing.T) {
	for _, standalone := range []bool{false, true} {
		boxes := []pdf.TextBox{
			{X0: 70, X1: 160, Top: 150, Bottom: 170, Text: "upper text"},
			{X0: 70, X1: 200, Top: 245, Bottom: 260, Text: "Detailed Review"},
			{X0: 70, X1: 160, Top: 488, Bottom: 500, Text: "lower text"},
		}
		doc := &tableRegionAnalyzer{
			MockDocAnalyzer: MockDocAnalyzer{Healthy: true, DLARegions: []pdf.DLARegion{
				{X0: 40, X1: 440, Y0: 100, Y1: 700, Label: pdf.LayoutTypeTable},
				{X0: 70, X1: 200, Y0: 245, Y1: 260, Label: pdf.LayoutTypeTitle},
			}},
			cellsForCrop: func(ctx context.Context) []pdf.TSRCell {
				part, split := ctx.Value(tablePartRegionCtxKey).(pdf.DLARegion)
				upperRow := pdf.TSRCell{X0: 55, X1: 420, Y0: 140, Y1: 180, Label: "table row"}
				lowerRow := pdf.TSRCell{X0: 55, X1: 420, Y0: 480, Y1: 515, Label: "table row"}
				if split && part.Y0 < 400 {
					return []pdf.TSRCell{upperRow}
				}
				if split || ctx.Value(tableIdxCtxKey) == 1 {
					return []pdf.TSRCell{lowerRow}
				}
				return []pdf.TSRCell{
					{X0: 45, X1: 430, Y0: 110, Y1: 210, Label: "table"},
					{X0: 45, X1: 430, Y0: 450, Y1: 680, Label: "table"},
					upperRow, lowerRow,
				}
			},
		}

		if standalone {
			doc.DLARegions = append(doc.DLARegions, pdf.DLARegion{X0: 40, X1: 440, Y0: 450, Y1: 700, Label: pdf.LayoutTypeTable})
		}
		p := NewParser(pdf.DefaultParserConfig())
		pageImg := image.NewRGBA(image.Rect(0, 0, 520, 750))
		annotated, tables, _ := p.enrichOnePageWithDeepDoc(t.Context(), pageImg, boxes, 0, nil, doc, tbl.NewDeepDocTableBuilder(doc), 1)
		if len(tables) != 2 {
			t.Fatalf("got %d tables, want two", len(tables))
		}
		for i, want := range []string{"upper text", "lower text"} {
			if rows := tbl.RowsToStrings(tables[i].Grid); !reflect.DeepEqual(rows, [][]string{{want}}) {
				t.Errorf("table %d has rows %v, want only %q", i, rows, want)
			}
		}
		html := finalCropHTML(t, annotated, tables)
		if !strings.Contains(html, "</table>Detailed Review<table>") || strings.Count(html, "Detailed Review") != 1 {
			t.Fatalf("expected one heading between tables, got %s", html)
		}
		result := tbl.ExtractTableAndReplace(annotated, tables)
		if len(result) != 3 || result[0].LayoutType != pdf.LayoutTypeTable ||
			result[1].LayoutType != pdf.LayoutTypeTitle || result[1].Text != "Detailed Review" ||
			result[2].LayoutType != pdf.LayoutTypeTable {
			t.Fatalf("want a heading between two table blocks, got %+v", result)
		}
	}
}

func TestEnrichOnePageWithDeepDocReusesStandaloneSplitPart(t *testing.T) {
	parent := pdf.DLARegion{X0: 40, X1: 440, Y0: 100, Y1: 700, Label: pdf.LayoutTypeTable}
	lower := pdf.DLARegion{X0: 42, X1: 438, Y0: 390, Y1: 650, Label: pdf.LayoutTypeTable}
	for _, tc := range []struct {
		name     string
		parentID int
		regions  []pdf.DLARegion
	}{
		{"parent first", 0, []pdf.DLARegion{parent, lower}},
		{"standalone first", 1, []pdf.DLARegion{lower, parent}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boxes := []pdf.TextBox{
				{X0: 70, X1: 160, Top: 150, Bottom: 170, Text: "upper unique"},
				{X0: 70, X1: 160, Top: 438, Bottom: 450, Text: "lower unique"},
			}
			lowerCalls := 0
			doc := &tableRegionAnalyzer{
				MockDocAnalyzer: MockDocAnalyzer{Healthy: true, DLARegions: tc.regions},
				cellsForCrop: func(ctx context.Context) []pdf.TSRCell {
					index, _ := ctx.Value(tableIdxCtxKey).(int)
					part, split := ctx.Value(tablePartRegionCtxKey).(pdf.DLARegion)
					top := pdf.TSRCell{X0: 55, X1: 420, Y0: 140, Y1: 180, Label: "table row"}
					bottom := pdf.TSRCell{X0: 55, X1: 420, Y0: 430, Y1: 465, Label: "table row"}
					if index != tc.parentID {
						lowerCalls++
						return []pdf.TSRCell{bottom}
					}
					if split {
						if part.Y0 >= lower.Y0 {
							t.Error("the standalone lower region already supplies this split part")
							return []pdf.TSRCell{bottom}
						}
						return []pdf.TSRCell{top}
					}
					return []pdf.TSRCell{
						{X0: 45, X1: 430, Y0: 110, Y1: 210, Label: "table"},
						{X0: 45, X1: 430, Y0: 400, Y1: 630, Label: "table"},
						top, bottom,
					}
				},
			}
			p := NewParser(pdf.DefaultParserConfig())
			page := image.NewRGBA(image.Rect(0, 0, 520, 750))
			annotated, tables, _ := p.enrichOnePageWithDeepDoc(t.Context(), page, boxes, 0, nil, doc, tbl.NewDeepDocTableBuilder(doc), 1)
			result := tbl.ExtractTableAndReplace(annotated, tables)
			if lowerCalls != 1 || len(tables) != 2 || len(result) != 2 {
				t.Fatalf("got %d lower crops, %d tables and %d output blocks, want 1, 2 and 2", lowerCalls, len(tables), len(result))
			}
			for i, output := range result {
				want, other := boxes[i].Text, boxes[1-i].Text
				if output.LayoutType != pdf.LayoutTypeTable || strings.Count(output.Text, want) != 1 || strings.Contains(output.Text, other) {
					t.Fatalf("block %d should contain only %q once, got %q", i, want, output.Text)
				}
			}
		})
	}
}

func TestFindSplitPartOwnersRejectsAmbiguousMatches(t *testing.T) {
	upper := tbl.TableMatch{Region: pdf.DLARegion{X0: 40, X1: 440, Y0: 100, Y1: 210}, BoxIdx: []int{0}}
	lower := tbl.TableMatch{Region: pdf.DLARegion{X0: 40, X1: 440, Y0: 400, Y1: 700}, BoxIdx: []int{1, 2}}
	parent := tbl.TableMatch{Region: pdf.DLARegion{X0: 40, X1: 440, Y0: 100, Y1: 700}, BoxIdx: []int{0, 1, 2}}
	for _, tc := range []struct {
		name   string
		others []tbl.TableMatch
	}{
		{"partial match", []tbl.TableMatch{{Region: lower.Region, BoxIdx: []int{1}}}},
		{"extra box", []tbl.TableMatch{{Region: lower.Region, BoxIdx: []int{1, 2, 3}}}},
		{"competing matches", []tbl.TableMatch{lower, lower}},
		{"different bounds", []tbl.TableMatch{{Region: pdf.DLARegion{X0: 350, X1: 440, Y0: 400, Y1: 700}, BoxIdx: lower.BoxIdx}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			matches := append([]tbl.TableMatch{parent}, tc.others...)
			if owners, ok := findSplitPartOwners(0, []tbl.TableMatch{upper, lower}, matches); ok {
				t.Fatalf("accepted ambiguous ownership: %v", owners)
			}
		})
	}
}

func TestEnrichOnePageWithDeepDocVerifiesTailTrim(t *testing.T) {
	for _, tc := range []struct {
		name              string
		missesLeadingText bool
		wantTables        int
		wantBottom        float64
		wantRows          [][]string
	}{
		{"both crops usable", false, 2, 400, [][]string{{"upper text"}}},
		{"lower crop misses leading text", true, 1, 650, [][]string{{"upper text"}, {"lower first row"}, {"lower last row"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boxes := []pdf.TextBox{
				{X0: 70, X1: 160, Top: 150, Bottom: 170, Text: "upper text"},
				{X0: 70, X1: 160, Top: 430, Bottom: 442, Text: "lower first row"},
				{X0: 70, X1: 160, Top: 490, Bottom: 502, Text: "lower last row"},
			}
			doc := &tableRegionAnalyzer{
				MockDocAnalyzer: MockDocAnalyzer{Healthy: true, DLARegions: []pdf.DLARegion{
					{X0: 40, X1: 440, Y0: 100, Y1: 650, Label: pdf.LayoutTypeTable},
					{X0: 40, X1: 440, Y0: 400, Y1: 650, Label: pdf.LayoutTypeTable},
				}},
				cellsForCrop: func(ctx context.Context) []pdf.TSRCell {
					index, _ := ctx.Value(tableIdxCtxKey).(int)
					_, trimmed := ctx.Value(tablePartRegionCtxKey).(pdf.DLARegion)
					upperRow := pdf.TSRCell{X0: 55, X1: 420, Y0: 140, Y1: 180, Label: "table row"}
					lowerFirst := pdf.TSRCell{X0: 55, X1: 420, Y0: 420, Y1: 455, Label: "table row"}
					lowerLast := pdf.TSRCell{X0: 55, X1: 420, Y0: 480, Y1: 515, Label: "table row"}
					if index == 1 && tc.missesLeadingText {
						return []pdf.TSRCell{lowerLast}
					}
					if index == 1 {
						return []pdf.TSRCell{lowerFirst, lowerLast}
					}
					if trimmed {
						return []pdf.TSRCell{upperRow}
					}
					return []pdf.TSRCell{upperRow, lowerFirst, lowerLast}
				},
			}

			p := NewParser(pdf.DefaultParserConfig())
			pageImg := image.NewRGBA(image.Rect(0, 0, 520, 700))
			_, tables, _ := p.enrichOnePageWithDeepDoc(t.Context(), pageImg, boxes, 0, nil, doc, tbl.NewDeepDocTableBuilder(doc), 1)
			if len(tables) != tc.wantTables || tables[0].RegionBottom != tc.wantBottom {
				t.Fatalf("want %d tables with first bottom at %v, got %+v", tc.wantTables, tc.wantBottom, tables)
			}
			if rows := tbl.RowsToStrings(tables[0].Grid); !reflect.DeepEqual(rows, tc.wantRows) {
				t.Errorf("upper table has rows %v, want %v", rows, tc.wantRows)
			}
		})
	}
}

func TestEnrichOnePageWithDeepDocSelectsDisjointTablesFromNestedDetections(t *testing.T) {
	parent := pdf.DLARegion{X0: 42, X1: 438, Y0: 95, Y1: 700, Label: pdf.LayoutTypeTable}
	top := pdf.DLARegion{X0: 40, X1: 440, Y0: 100, Y1: 240, Label: pdf.LayoutTypeTable}
	middle := pdf.DLARegion{X0: 40, X1: 440, Y0: 300, Y1: 450, Label: pdf.LayoutTypeTable}
	bottom := pdf.DLARegion{X0: 40, X1: 440, Y0: 515, Y1: 695, Label: pdf.LayoutTypeTable}
	heading := pdf.DLARegion{X0: 70, X1: 200, Y0: 260, Y1: 280, Label: pdf.LayoutTypeTitle}
	for _, tc := range []struct {
		name    string
		regions []pdf.DLARegion
	}{
		{"parent first", []pdf.DLARegion{parent, top, middle, bottom, heading}},
		{"parent last", []pdf.DLARegion{top, middle, bottom, parent, heading}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boxes := []pdf.TextBox{
				{X0: 75, X1: 165, Top: 155, Bottom: 169, Text: "upper unique"},
				{X0: 80, X1: 190, Top: 264, Bottom: 275, Text: "Separate heading"},
				{X0: 75, X1: 165, Top: 344, Bottom: 360, Text: "middle unique"},
				{X0: 75, X1: 165, Top: 548, Bottom: 564, Text: "lower unique"},
			}
			doc := &tableRegionAnalyzer{
				MockDocAnalyzer: MockDocAnalyzer{Healthy: true, DLARegions: tc.regions},
				cellsForCrop: func(ctx context.Context) []pdf.TSRCell {
					i, _ := ctx.Value(tableIdxCtxKey).(int)
					row := func(start float64) pdf.TSRCell {
						return pdf.TSRCell{X0: 56, X1: 420, Y0: start, Y1: start + 38, Label: "table row"}
					}
					switch tc.regions[i] {
					case top:
						return []pdf.TSRCell{row(144)}
					case middle:
						return []pdf.TSRCell{row(333)}
					case bottom:
						return []pdf.TSRCell{row(538)}
					default:
						// The encompassing crop has rows but supplies no
						// separate TSR outlines to the split heuristic.
						return []pdf.TSRCell{row(144), row(333), row(538)}
					}
				},
			}
			p := NewParser(pdf.DefaultParserConfig())
			page := image.NewRGBA(image.Rect(0, 0, 530, 740))
			annotated, tables, _ := p.enrichOnePageWithDeepDoc(t.Context(), page, boxes, 0, nil, doc, tbl.NewDeepDocTableBuilder(doc), 1)
			result := tbl.ExtractTableAndReplace(annotated, tables)
			if len(tables) != 3 || len(result) != 4 {
				t.Fatalf("want three table crops plus the heading, got %d crops and %d blocks", len(tables), len(result))
			}
			for i, box := range boxes {
				typ := pdf.LayoutTypeTable
				if i == 1 {
					typ = pdf.LayoutTypeTitle
				}
				if result[i].LayoutType != typ || strings.Count(result[i].Text, box.Text) != 1 {
					t.Fatalf("block %d should contain only its own %q once: %q", i, box.Text, result[i].Text)
				}
				for j, other := range result {
					if j != i && strings.Contains(other.Text, box.Text) {
						t.Fatalf("block %d also contains %q: %q", j, box.Text, other.Text)
					}
				}
			}
		})
	}
}
