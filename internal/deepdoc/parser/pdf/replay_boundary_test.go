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

//go:build cgo && manual

package pdf

import (
	"context"
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	tbl "ragflow/internal/deepdoc/parser/pdf/table"
	"ragflow/internal/deepdoc/parser/pdf/tool"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func TestReplayBoundaryRowOwnership(t *testing.T) {
	for _, tc := range []struct {
		name                string
		rowBottom, lowerTop float64
		ambiguous           bool
	}{
		{"bottom 100", 100, 130, false},
		{"bottom 102", 102, 130, false},
		{"lower only", 100, 98, false},
		{"row with both owners", 150, 130, true},
		{"unowned row", 102, 130, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const previousHeight = 300
			const scale = pdf.DlaScale
			dir := t.TempDir()
			analyzer := NewPythonIntermediateDocAnalyzer("boundary.pdf", "", dir, "", map[int][2]int{0: {600, previousHeight * scale}})
			builder := &PythonIntermediateTableBuilder{analyzer: analyzer}
			makeCell := func(label string, top, bottom float64) tool.PythonTSRCell {
				return tool.PythonTSRCell{Page: 1, TableIndex: 3, Label: label, X0: 20, X1: 160, Y0: previousHeight + top, Y1: previousHeight + bottom, Score: 1}
			}
			cells := []tool.PythonTSRCell{
				makeCell("table", 30, 100), makeCell("table", 125, 180),
				makeCell("table row", 80, tc.rowBottom), makeCell("table row", tc.lowerTop, 155),
			}
			boxes := []pdf.TextBox{cropText(40, 85, "upper"), cropText(40, 135, "lower")}
			if tc.ambiguous {
				// An additional good row must not mask a rejected boundary row.
				cells = append(cells, makeCell("table row", 40, 65))
				boxes = append(boxes, cropText(40, 45, "first"))
				if tc.name == "unowned row" {
					cells[2].Y0 = previousHeight + 98
				}
			}
			data, err := json.Marshal(cells)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "boundary.pdf.json"), data, 0600); err != nil {
				t.Fatal(err)
			}
			ctx := context.WithValue(t.Context(), pageNumCtxKey, 1)
			match := tbl.TableMatch{Region: pdf.DLARegion{X0: 20 * scale, X1: 160 * scale, Y0: 30 * scale, Y1: 180 * scale, Label: pdf.LayoutTypeTable}}
			for i := range boxes {
				match.BoxIdx = append(match.BoxIdx, i)
			}
			p := NewParser(pdf.DefaultParserConfig())
			items := p.extractPageTables(ctx, image.NewGray(image.Rect(0, 0, 600, 620)), boxes, 1, analyzer, builder, scale, []tbl.TableMatch{match})
			for _, item := range items {
				t.Logf("bottom=%g region=%g..%g sources=%d rows=%q", tc.rowBottom, item.RegionTop, item.RegionBottom, len(item.Positions), tbl.RowsToStrings(item.Grid))
			}
			if tc.ambiguous {
				if len(items) != 1 || len(items[0].Positions) != len(boxes) {
					t.Fatal("ambiguous row must fall back to the full parent")
				}
				return
			}
			if len(items) != 2 {
				t.Fatal("expected upper and lower tables")
			}
			for i, want := range []string{"upper", "lower"} {
				item := items[i]
				if len(item.Positions) != 1 || item.Positions[0].Top != boxes[i].Top ||
					!reflect.DeepEqual(tbl.RowsToStrings(item.Grid), [][]string{{want}}) || len(item.Cells) != 2 {
					t.Fatalf("table %d must own exactly one row and one text box: %+v", i, item)
				}
				for _, cell := range item.Cells {
					if cell.Y0+item.CropOffY < item.RegionTop*scale || cell.Y1+item.CropOffY > item.RegionBottom*scale {
						t.Fatalf("unclipped row: %+v", cell)
					}
				}
			}
		})
	}
}
