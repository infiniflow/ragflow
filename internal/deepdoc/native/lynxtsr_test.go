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

//go:build cgo

package native

import (
	"math"
	"slices"
	"testing"
)

// The expected values in this file are the answers of LynxTSR's Python package
// (lynxtsr 0.2.0) and, for RoiAlign, of ONNX Runtime. Both sides draw the same
// made-up cases from lynxRand, so only the answers are written down.

type lynxRand int

func (r *lynxRand) n(k int) int {
	*r = (*r*1103515245 + 12345) & 0x7FFFFFFF
	return int(*r>>8) % k
}

// lynxPage draws word blocks in rows and columns, sometimes with ruling lines.
func lynxPage(r *lynxRand) *Image {
	w := 200 + r.n(500)
	h := 80 + r.n(400)
	img := &Image{W: w, H: h, Pix: slices.Repeat([]byte{byte(200 + r.n(56))}, w*h*3)}
	fill := func(x0, y0, x1, y1, grey int) {
		for y := y0; y < min(y1, h); y++ {
			for x := x0; x < min(x1, w); x++ {
				for c := range 3 {
					img.Pix[(y*w+x)*3+c] = byte(grey)
				}
			}
		}
	}
	cols := 2 + r.n(5)
	line := 8 + r.n(8)
	step := 18 + r.n(14)
	for y := 6; y < h-line; y += step {
		for c := range cols {
			if r.n(6) == 0 {
				continue
			}
			x := c*w/cols + 4 + r.n(12)
			end := min(x+10+r.n(w/cols), w-2)
			grey := r.n(110)
			for x < end {
				size := 3 + r.n(14)
				fill(x, y, min(x+size, end), y+line, grey)
				x += size + 1 + r.n(5)
			}
		}
	}
	if r.n(3) == 0 {
		for c := 1; c < cols; c++ {
			grey := r.n(90)
			fill(c*w/cols, 0, c*w/cols+1+r.n(2), h, grey)
		}
	}
	return img
}

func lynxScores(r *lynxRand, n int) []float32 {
	v := make([]float32, n)
	for i := range v {
		v[i] = float32(-float64(1+r.n(4000)) / 1000)
	}
	for range 1 + r.n(9) {
		at := r.n(n)
		top := float64(r.n(4000)-500) / 1000
		for d := -2; d <= 2; d++ {
			if at+d >= 0 && at+d < n {
				v[at+d] = max(v[at+d], float32(top-math.Abs(float64(d))*0.4))
			}
		}
	}
	return v
}

type lynxColumnAnswer struct {
	W, H, Down, Across, Sum, Count int
	Cuts                           []int
}

// lynxColumnCase draws one page, puts it on the canvas and cuts its columns.
func lynxColumnCase(seed int) lynxColumnAnswer {
	r := lynxRand(seed)
	img := lynxPage(&r)
	p := newLynxCanvas(img)
	sum := 0
	for _, v := range p.pix {
		sum += int(v)
	}
	scores := lynxScores(&r, lynxPositions)
	count := 1 + r.n(8)
	return lynxColumnAnswer{img.W, img.H, p.down, p.across, sum, count, lynxColumnCuts(scores[:p.across], count, p)}
}

func TestLynxColumnCuts(t *testing.T) {
	pages := []lynxColumnAnswer{
		{354, 304, 210, 244, 123471873, 2, []int{149}},
		{353, 107, 74, 244, 44845584, 1, nil},
		{459, 101, 54, 244, 30809268, 5, []int{127, 160, 202, 215}},
		{457, 304, 163, 244, 86173206, 2, []int{148}},
		{564, 298, 129, 244, 71450262, 8, []int{2, 17, 126, 147, 167, 201, 224}},
		{562, 100, 44, 244, 28036422, 1, nil},
		{669, 95, 35, 244, 22899108, 3, []int{113, 212}},
		{667, 297, 109, 244, 68504670, 5, []int{71, 84, 147, 182}},
	}
	cases := map[int]lynxColumnAnswer{ // on 14 and 96, the scores alone would put two cuts into one white gap
		11:  {378, 89, 58, 244, 35692140, 5, []int{19, 82, 186, 230}},        // a ruling line down the page is not text
		101: {489, 129, 65, 244, 34609569, 6, []int{49, 111, 142, 157, 190}}, // a cut on a drawn line stays
		14:  {482, 88, 45, 244, 25100721, 7, []int{25, 64, 120, 138, 203, 241}},
		96:  {673, 141, 52, 244, 29641986, 8, []int{31, 60, 73, 97, 106, 146, 174}},
	}
	for i, want := range pages {
		cases[i+1] = want
	}
	for page, want := range cases {
		got := lynxColumnCase(page)
		if !slices.Equal(got.Cuts, want.Cuts) {
			t.Errorf("page %d: cuts %v, want %v", page, got.Cuts, want.Cuts)
		}
		// Sum covers every canvas pixel: the resize must be OpenCV's, bit for bit.
		got.Cuts, want.Cuts = nil, nil
		if got.W != want.W || got.H != want.H || got.Down != want.Down || got.Across != want.Across || got.Sum != want.Sum || got.Count != want.Count {
			t.Errorf("page %d: %+v, want %+v", page, got, want)
		}
	}
}

// The answer is OpenCV's, for a picture of 6 x 4 pixels made half as large.
func TestResizeToHalf(t *testing.T) {
	src := make([]byte, 6*4*3)
	for i := range src {
		src[i] = byte(i*37 + 11)
	}
	want := []byte{80, 117, 154, 174, 83, 120, 140, 177, 86, 132, 169, 142, 98, 135, 108, 128, 101, 138}
	if got := resizeLinearFixed(src, 6, 4, 3, 2); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestLynxRowCuts(t *testing.T) {
	got := lynxRowCuts([]float32{-1, 0.2, 0.9, 0.3, -1, 0, 0.5, 0.5, -2, 0.1})
	if want := []int{2, 6, 9}; !slices.Equal(got, want) {
		t.Fatalf("cuts %v, want %v: one per run of positive score, at its first highest score", got, want)
	}
	if got = lynxRowCuts([]float32{-1, 0, -3}); got != nil {
		t.Fatalf("cuts %v where no score is positive", got)
	}
}

func TestLynxEdgesEndWithThePicture(t *testing.T) {
	// A picture 100 pixels high covers positions 0 to 50, and 50 is at pixel 101.
	if got, want := lynxEdges([]int{10, 48, 50}, 100), []float64{0, 21, 97, 100}; !slices.Equal(got, want) {
		t.Errorf("edges %v, want %v", got, want)
	}
	if got, want := lynxEdges([]int{10, 49}, 99), []float64{0, 21, 99}; !slices.Equal(got, want) {
		t.Errorf("edges %v, want %v: no row of height 0", got, want)
	}
}

type lynxGridAnswer struct {
	Rows, Cols []int
	Cells      []LynxCell
}

func lynxGridCase(seed int) lynxGridAnswer {
	r := lynxRand(seed)
	rows := 1 + r.n(7)
	cols := 1 + r.n(6)
	lean := r.n(4)
	cell := make([]float32, rows*cols*4)
	for k := range cell {
		v := float64(r.n(6000)-3000) / 1000
		if k%4 == lean {
			v += 2.5
		}
		cell[k] = float32(v)
	}
	row := make([]float32, rows)
	for k := range row {
		row[k] = float32(float64(r.n(4000)-2600) / 1000)
	}
	g := lynxPrintGrid(cell, row, rows, cols)
	return lynxGridAnswer{g.rowOf, g.colOf, g.cells()}
}

func TestLynxPrintGrid(t *testing.T) {
	for _, c := range []struct {
		seed       int
		rows, cols []int
		merged     []LynxCell // the cells with a span; every other place is its own cell
	}{
		{1, []int{0, 1, 2, 3, 4, 5}, []int{0}, nil},
		{2, []int{0, 1}, []int{0, 1, 2, 3, 4, 5}, []LynxCell{{0, 0, 2, 1}, {0, 1, 1, 4}}},
		{3, []int{0}, []int{0, 1}, []LynxCell{{0, 0, 1, 2}}},
		{4, []int{0, 1, 2}, []int{0}, []LynxCell{{0, 0, 2, 1}}},
		{5, []int{0, 1, 2}, []int{0, 1, 2}, []LynxCell{{0, 1, 1, 2}, {1, 0, 2, 1}}},
		{6, []int{0, 1, 2, 3, 4}, []int{0}, []LynxCell{{2, 0, 3, 1}}},
		{7, []int{0, 1, 3, 4}, []int{0, 1, 2, 3}, []LynxCell{{0, 0, 4, 1}, {0, 1, 2, 1}, {2, 2, 2, 1}, {2, 3, 2, 1}}}, // row 2 is dropped
		{8, []int{0, 1, 2, 5, 6}, []int{0, 1}, []LynxCell{{1, 0, 1, 2}, {3, 0, 1, 2}}},                                // rows 3 and 4 are
	} {
		got := lynxGridCase(c.seed)
		if !slices.Equal(got.Rows, c.rows) || !slices.Equal(got.Cols, c.cols) {
			t.Errorf("grid %d: keeps rows %v and columns %v, want %v and %v", c.seed, got.Rows, got.Cols, c.rows, c.cols)
			continue
		}
		var merged []LynxCell
		places := 0
		for _, k := range got.Cells {
			places += k.RowSpan * k.ColSpan
			if k.RowSpan*k.ColSpan > 1 {
				merged = append(merged, k)
			}
		}
		if !slices.Equal(merged, c.merged) {
			t.Errorf("grid %d: merged cells %v, want %v", c.seed, merged, c.merged)
		}
		if places != len(c.rows)*len(c.cols) {
			t.Errorf("grid %d: its cells cover %d places of %d", c.seed, places, len(c.rows)*len(c.cols))
		}
	}
}

// TestLynxPoolCells checks the cells' features against ONNX Runtime's RoiAlign
// (half_pixel, average, 3x3 bins, 2 samples a bin), whose answers are below.
func TestLynxPoolCells(t *testing.T) {
	coarse := make([]float32, lynxChannels*lynxCoarse*lynxCoarse)
	for ch := range lynxChannels {
		for y := range lynxCoarse {
			for x := range lynxCoarse {
				v := float64(ch + 100*y + x)
				if ch == 5 {
					v += float64(float32(math.Sin(float64(y)*0.7) * 50))
				}
				coarse[(ch*lynxCoarse+y)*lynxCoarse+x] = float32(v)
			}
		}
	}
	fine := make([]float32, lynxFineSize)
	pooled := lynxPoolCells(fine, coarse, []float64{0, 13, 300}, []float64{0, 37, 201, 488})
	if len(pooled) != 2*3*lynxCellSize {
		t.Fatalf("%d numbers for 6 cells", len(pooled))
	}
	for _, c := range []struct {
		cell, channel int
		want          [9]float64
	}{
		{2, 5, [9]float64{35.6042, 47.5625, 59.5208, 76.9201, 88.8784, 100.8367, 148.5343, 160.4926, 172.451}},
		{3, 95, [9]float64{805.7448, 807.2292, 808.7709, 2001.5781, 2003.0625, 2004.6042, 3197.4111, 3198.8958, 3200.4373}},
	} {
		got := pooled[c.cell*lynxCellSize+lynxCellSize/2+c.channel*9:][:9]
		for i := range got {
			if math.Abs(float64(got[i])-c.want[i]) > 0.002 {
				t.Errorf("cell %d, channel %d: %v, want %v", c.cell, c.channel, got, c.want)
				break
			}
		}
	}
	if slices.ContainsFunc(pooled[:lynxCellSize/2], func(v float32) bool { return v != 0 }) {
		t.Error("the first half of a cell's numbers must come from the finer map, which is empty here")
	}
}
