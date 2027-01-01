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

//go:build cgo && integration

package infnative

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"ragflow/internal/deepdoc/native"
	tbl "ragflow/internal/deepdoc/parser/pdf/table"
)

// The lines of drawnTable: its row and column edges, in pixels.
var (
	drawnRows = []int{10, 50, 90, 130, 170, 210}
	drawnCols = []int{10, 170, 320, 470}
)

// drawnTable is a ruled table of 5 rows and 3 columns with black blocks for
// letters. In its two header rows the first cell is two rows high, and the cell
// beside it two columns wide.
func drawnTable() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 480, 220))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	black := func(x0, y0, x1, y1 int) {
		draw.Draw(img, image.Rect(x0, y0, x1, y1), image.NewUniform(color.Black), image.Point{}, draw.Src)
	}
	for i, y := range drawnRows {
		left := drawnCols[0]
		if i == 1 {
			left = drawnCols[1]
		}
		black(left, y, 472, y+2)
	}
	for i, x := range drawnCols {
		top := drawnRows[0]
		if i == 2 {
			top = drawnRows[1]
		}
		black(x, top, x+2, 212)
	}
	word := func(x, y, letters int) {
		for i := range letters {
			left := x - 4*letters + 8*i
			black(left, y-5, left+5, y+5)
		}
	}
	word(90, 50, 6)
	word(320, 30, 8)
	word(245, 70, 4)
	word(395, 70, 5)
	for _, y := range []int{110, 150, 190} {
		word(90, y, 7)
		word(245, y, 3)
		word(395, y, 4)
	}
	return img
}

// TestTableGridRealModel reads drawnTable with LynxTSR's two model files. They
// are optional (deps/download_deps.py --lynxtsr), so it is skipped without them
// even where the DeepDoc models are required.
func TestTableGridRealModel(t *testing.T) {
	modelDir := os.Getenv("MODEL_DIR")
	for _, file := range []string{native.LynxTSRSplitterFile, native.LynxTSRMergerFile} {
		if _, err := os.Stat(filepath.Join(modelDir, file)); modelDir == "" || err != nil {
			t.Skipf("set MODEL_DIR to a directory with %s", file)
		}
	}
	if err := Register(modelDir, DefaultDropScore); err != nil {
		t.Skipf("in-process backend unavailable (not statically linked?): %v", err)
	}
	a, err := NewAnalyzer(modelDir, DefaultDropScore)
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.TableGrid(context.Background(), drawnTable())
	if err != nil {
		t.Fatal(err)
	}
	want := []tbl.StructureCell{{Row: 0, Col: 0, RowSpan: 2, ColSpan: 1}, {Row: 0, Col: 1, RowSpan: 1, ColSpan: 2}, {Row: 1, Col: 1, RowSpan: 1, ColSpan: 1}, {Row: 1, Col: 2, RowSpan: 1, ColSpan: 1}}
	for r := 2; r < 5; r++ {
		for c := range 3 {
			want = append(want, tbl.StructureCell{Row: r, Col: c, RowSpan: 1, ColSpan: 1})
		}
	}
	if !slices.Equal(got.Cells, want) {
		t.Errorf("cells %+v, want %+v", got.Cells, want)
	}
	near := func(name string, edges []float64, lines []int) {
		if len(edges) != len(lines) {
			t.Fatalf("%s edges %v, want %d", name, edges, len(lines))
		}
		for i := 1; i < len(lines)-1; i++ { // the outer edges are the picture's
			if math.Abs(edges[i]-float64(lines[i])) > 6 {
				t.Errorf("%s edge %d at %.1f, the line is at %d", name, i, edges[i], lines[i])
			}
		}
	}
	near("row", got.RowEdges, drawnRows)
	near("column", got.ColEdges, drawnCols)
}
