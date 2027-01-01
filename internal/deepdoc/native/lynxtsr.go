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

// lynxtsr.go — LynxTSR, an optional table-structure model
// (https://github.com/torvexlabs/lynxtsr, Apache-2.0).
//
//	picture -> 488x488 canvas -> [splitter] -> row and column edges
//	        -> each cell's features (RoiAlign) -> [merger] -> merged cells
//
// Both models use only the operators of the minimal ONNX Runtime build. The
// post-processing follows LynxTSR's own Python package step by step, down to
// OpenCV's integer arithmetic, so the two give the same grid.

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"sort"
)

const (
	lynxCanvas    = 488 // the canvas is 488x488 pixels
	lynxPositions = 244 // the splitter scores 244 positions along each axis
	lynxBand      = 2   // one position is 2 canvas pixels
	lynxCounts    = 64  // answers of the splitter's column-count head
	lynxChannels  = 96  // channels of its two feature maps
	lynxFine      = 122 // height and width of the finer one
	lynxCoarse    = 61  // and of the coarser one
	lynxRoi       = 3   // a cell is pooled to 3x3 from each map
	lynxCellSize  = 2 * lynxChannels * lynxRoi * lynxRoi
	// lynxMaxCells is the most cells the merger reads. A larger grid is
	// returned with no merged cells.
	lynxMaxCells = 64 * 40
	lynxFineSize = lynxChannels * lynxFine * lynxFine
	lynxOutSize  = 2*lynxPositions + lynxCounts + lynxFineSize + lynxChannels*lynxCoarse*lynxCoarse
)

// LynxTSR's model files, next to the other DeepDoc weights.
const (
	LynxTSRSplitterFile = "lynxtsr_splitter.ort"
	LynxTSRMergerFile   = "lynxtsr_merger.ort"
)

// LynxCell is one cell of the grid, with its spans (1 when not merged).
type LynxCell struct {
	Row, Col, RowSpan, ColSpan int
}

// LynxTSRResult is a table's grid. Edges are in pixels of the source image:
// rows+1 values from top to bottom, columns+1 from left to right. Every place
// of the grid belongs to exactly one cell.
type LynxTSRResult struct {
	RowEdges, ColEdges []float64
	Cells              []LynxCell
}

// RunLynxTSR reads the structure of a cropped table image.
func RunLynxTSR(ctx context.Context, modelDir string, img *Image) (LynxTSRResult, error) {
	canvas := newLynxCanvas(img)
	out, err := runLynxModel(ctx, modelDir, LynxTSRSplitterFile, "canvas", canvas.input())
	if err != nil {
		return LynxTSRResult{}, err
	}
	if err = checkOutputLength("lynxtsr splitter", len(out), lynxOutSize); err != nil {
		return LynxTSRResult{}, err
	}
	rowScores, colScores := out[:lynxPositions], out[lynxPositions:2*lynxPositions]
	counts := out[2*lynxPositions : 2*lynxPositions+lynxCounts]
	fine := out[2*lynxPositions+lynxCounts:][:lynxFineSize]
	coarse := out[2*lynxPositions+lynxCounts+lynxFineSize:]

	rowEdges := lynxEdges(lynxRowCuts(rowScores[:canvas.down]), float64(img.H)*canvas.ratio)
	colEdges := lynxEdges(lynxColumnCuts(colScores[:canvas.across], argmax(counts), canvas), float64(img.W)*canvas.ratio)
	rows, cols := len(rowEdges)-1, len(colEdges)-1
	grid := newLynxGrid(rows, cols)
	if rows*cols <= lynxMaxCells {
		pooled := lynxPoolCells(fine, coarse, rowEdges, colEdges)
		scores, err := runLynxModel(ctx, modelDir, LynxTSRMergerFile, "pooled",
			ModelInput{Data: pooled, Shape: []int64{int64(rows), int64(cols), lynxCellSize}})
		if err != nil {
			return LynxTSRResult{}, err
		}
		if err = checkOutputLength("lynxtsr merger", len(scores), rows*cols*4+rows); err != nil {
			return LynxTSRResult{}, err
		}
		grid = lynxPrintGrid(scores[:rows*cols*4], scores[rows*cols*4:], rows, cols)
	}
	return LynxTSRResult{
		RowEdges: keptEdges(rowEdges, grid.rowOf, canvas.ratio),
		ColEdges: keptEdges(colEdges, grid.colOf, canvas.ratio),
		Cells:    grid.cells(),
	}, nil
}

func runLynxModel(ctx context.Context, modelDir, file, input string, in ModelInput) ([]float32, error) {
	// The merger's input grows with the grid, so its sessions are pooled under
	// one fixed shape. The shape that counts is the one passed to Run.
	shape := in.Shape
	if file == LynxTSRMergerFile {
		shape = []int64{1, 1, lynxCellSize}
	}
	sess, release, err := getModelSession(ctx, tsrSessions, filepath.Join(modelDir, file), input, shape, "out")
	if err != nil {
		return nil, fmt.Errorf("lynxtsr: %w", err)
	}
	defer release()
	return sess.Run(ctx, in)
}

// ---- edges ------------------------------------------------------------------

// lynxRowCuts gives one cut per run of positive score, at its highest score.
func lynxRowCuts(scores []float32) []int {
	var cuts []int
	for i := 0; i < len(scores); {
		if scores[i] <= 0 {
			i++
			continue
		}
		best := i
		for ; i < len(scores) && scores[i] > 0; i++ {
			if scores[i] > scores[best] {
				best = i
			}
		}
		cuts = append(cuts, best)
	}
	return cuts
}

// lynxEdges turns cuts into edges in canvas pixels, from 0 to the picture's end.
// The last position can reach over that end, and a cut there bounds no row.
func lynxEdges(cuts []int, end float64) []float64 {
	edges := make([]float64, 0, len(cuts)+2)
	edges = append(edges, 0)
	for _, q := range cuts {
		if edge := (float64(q) + 0.5) * lynxBand; edge < end {
			edges = append(edges, edge)
		}
	}
	return append(edges, end)
}

// keptEdges scales the edges of the kept rows or columns back to the source.
func keptEdges(edges []float64, kept []int, ratio float64) []float64 {
	out := make([]float64, 0, len(kept)+1)
	for _, k := range kept {
		out = append(out, edges[k]/ratio)
	}
	return append(out, edges[len(edges)-1]/ratio)
}

func argmax(v []float32) int {
	best := 0
	for i := range v {
		if v[i] > v[best] {
			best = i
		}
	}
	return best
}

// ---- cell features ------------------------------------------------------------

// lynxPoolCells cuts every cell's part out of the two feature maps.
func lynxPoolCells(fine, coarse []float32, rowEdges, colEdges []float64) []float32 {
	rows, cols := len(rowEdges)-1, len(colEdges)-1
	half := lynxCellSize / 2
	out := make([]float32, rows*cols*lynxCellSize)
	for _, m := range []struct {
		data  []float32
		size  int
		scale float32
		at    int
	}{{fine, lynxFine, 0.25, 0}, {coarse, lynxCoarse, 0.125, half}} {
		ys := roiSamples(rowEdges, m.scale, m.size)
		xs := roiSamples(colEdges, m.scale, m.size)
		for r := range rows {
			for c := range cols {
				at := (r*cols+c)*lynxCellSize + m.at
				roiAlign(m.data, m.size, ys[r], xs[c], out[at:at+half])
			}
		}
	}
	return out
}

// roiSample is one sampling position along an axis: two neighbours and the
// weight of the second. A position outside the map counts as zero.
type roiSample struct {
	lo, hi  int
	part    float32
	outside bool
}

// roiSamples gives the sampling positions of every interval between two edges:
// ONNX RoiAlign with 3 bins, 2 samples a bin and half_pixel coordinates.
func roiSamples(edges []float64, scale float32, size int) [][2 * lynxRoi]roiSample {
	out := make([][2 * lynxRoi]roiSample, len(edges)-1)
	for i := range out {
		start := float32(edges[i])*scale - 0.5
		end := float32(edges[i+1])*scale - 0.5
		bin := (end - start) / lynxRoi
		for k := range out[i] {
			at := start + float32(k/2)*bin + (float32(k%2)+0.5)*(bin/2)
			s := roiSample{outside: at < -1 || at > float32(size)}
			at = max(at, 0)
			s.lo = int(at)
			if s.lo >= size-1 {
				s.lo, s.hi = size-1, size-1
			} else {
				s.hi, s.part = s.lo+1, at-float32(s.lo)
			}
			out[i][k] = s
		}
	}
	return out
}

func roiAlign(feature []float32, size int, ys, xs [2 * lynxRoi]roiSample, out []float32) {
	for ky, y := range ys {
		for kx, x := range xs {
			if y.outside || x.outside {
				continue
			}
			bin := ky/2*lynxRoi + kx/2
			w00, w01 := (1-y.part)*(1-x.part), (1-y.part)*x.part
			w10, w11 := y.part*(1-x.part), y.part*x.part
			i00, i01 := y.lo*size+x.lo, y.lo*size+x.hi
			i10, i11 := y.hi*size+x.lo, y.hi*size+x.hi
			for ch := range lynxChannels {
				f := feature[ch*size*size : (ch+1)*size*size]
				out[ch*lynxRoi*lynxRoi+bin] += (w00*f[i00] + w01*f[i01] + w10*f[i10] + w11*f[i11]) / 4
			}
		}
	}
}

// ---- merged cells --------------------------------------------------------------

// What a place of the grid holds: the start of a cell, or a part of the cell to
// its left, above it, or both (inside a cell that spans rows and columns).
const (
	lynxStart = iota
	lynxLeft
	lynxUp
	lynxCross
)

const (
	lynxJoinLeft   = 0.6 // a place joins the cell on its left from this probability
	lynxJoinRow    = 0.5 // a row joins the row above from this one
	lynxDropColumn = 0.9 // and a whole column disappears only when it is this sure
)

type lynxGrid struct {
	at           [][]int
	rowOf, colOf []int // the splitter's row and column behind each kept one
}

func newLynxGrid(rows, cols int) *lynxGrid {
	g := &lynxGrid{at: make([][]int, rows), rowOf: make([]int, rows), colOf: make([]int, cols)}
	for r := range g.at {
		g.at[r], g.rowOf[r] = make([]int, cols), r
	}
	for c := range g.colOf {
		g.colOf[c] = c
	}
	return g
}

// lynxPrintGrid turns the merger's scores into a legal grid. cell holds four
// scores a place, row the score that a row continues the row above.
func lynxPrintGrid(cell, row []float32, rows, cols int) *lynxGrid {
	g := newLynxGrid(rows, cols)
	weakest := make([]float64, cols)
	for c := range weakest {
		weakest[c] = math.Inf(1)
	}
	for r := range rows {
		joinsAbove := r > 0 && 1/(1+math.Exp(-float64(row[r]))) >= lynxJoinRow
		for c := range cols {
			place, left := lynxPlace(cell[(r*cols+c)*4:][:4], joinsAbove)
			g.at[r][c] = place
			weakest[c] = min(weakest[c], left)
		}
	}
	g.legalize()
	g.keepUnsureColumns(weakest)
	g.legalize()
	g.collapse()
	return g
}

// lynxPlace reads the four scores of one place: what the place is, and how sure
// the model is that it continues the cell on its left.
func lynxPlace(s []float32, joinsAbove bool) (place int, left float64) {
	top := max(s[0], s[1], s[2], s[3])
	var p [4]float64
	sum := 0.0
	for k := range p {
		p[k] = math.Exp(float64(s[k] - top))
		sum += p[k]
	}
	left = (p[lynxLeft] + p[lynxCross]) / sum
	place = argmax(s)
	if left < lynxJoinLeft {
		place = lynxStart
		if s[lynxUp] > s[lynxStart] {
			place = lynxUp
		}
	}
	if joinsAbove {
		if place == lynxLeft || place == lynxCross {
			return lynxCross, left
		}
		return lynxUp, left
	}
	return place, left
}

// keepUnsureColumns gives a column in which no cell starts its cells back,
// unless every place in it was sure to continue the column on its left.
func (g *lynxGrid) keepUnsureColumns(weakest []float64) {
	for c := 1; c < len(weakest); c++ {
		if weakest[c] >= lynxDropColumn || !g.joinsLeft(c) {
			continue
		}
		for _, row := range g.at {
			if row[c] == lynxLeft {
				row[c] = lynxStart
			} else {
				row[c] = lynxUp
			}
		}
	}
}

// joinsLeft reports whether no cell starts in column c.
func (g *lynxGrid) joinsLeft(c int) bool {
	for _, row := range g.at {
		if row[c] != lynxLeft && row[c] != lynxCross {
			return false
		}
	}
	return true
}

// joinsUp reports whether no cell starts in row r.
func (g *lynxGrid) joinsUp(r int) bool {
	for _, v := range g.at[r] {
		if v != lynxUp && v != lynxCross {
			return false
		}
	}
	return true
}

// legalize makes every place agree with its neighbours. Only a place that is
// not a cell start can change, and it changes itself only.
func (g *lynxGrid) legalize() {
	for r, row := range g.at {
		for c := range row {
			row[c] = insideTable(row[c], r == 0, c == 0)
			g.agree(r, c)
		}
	}
}

// insideTable corrects a place that would continue a cell outside the table.
func insideTable(place int, firstRow, firstColumn bool) int {
	switch {
	case firstRow && firstColumn:
		return lynxStart
	case firstRow && place == lynxUp, firstColumn && place == lynxLeft:
		return lynxStart
	case firstRow && place == lynxCross:
		return lynxLeft
	case firstColumn && place == lynxCross:
		return lynxUp
	}
	return place
}

// agree corrects a place that its neighbours above and on the left contradict.
func (g *lynxGrid) agree(r, c int) {
	row := g.at[r]
	switch row[c] {
	case lynxCross:
		row[c] = crossPlace(g.at[r-1][c] != lynxStart, row[c-1] != lynxStart)
	case lynxUp:
		if g.at[r-1][c] == lynxLeft {
			row[c] = lynxStart
		}
	case lynxLeft:
		if row[c-1] == lynxUp {
			row[c] = lynxStart
		}
	}
}

// crossPlace is what stays of a place that continues both ways.
func crossPlace(up, left bool) int {
	switch {
	case up && left:
		return lynxCross
	case up:
		return lynxUp
	case left:
		return lynxLeft
	}
	return lynxStart
}

// collapse drops the rows and columns no cell starts in.
func (g *lynxGrid) collapse() {
	for changed := true; changed && len(g.at) > 1 && len(g.colOf) > 1; {
		changed = false
		if keep := kept(len(g.at), g.joinsUp); len(keep) > 0 && len(keep) < len(g.at) {
			g.at, g.rowOf, changed = pick(g.at, keep), pick(g.rowOf, keep), true
		}
		if keep := kept(len(g.colOf), g.joinsLeft); len(keep) > 0 && len(keep) < len(g.colOf) {
			for r := range g.at {
				g.at[r] = pick(g.at[r], keep)
			}
			g.colOf, changed = pick(g.colOf, keep), true
		}
		if changed {
			g.legalize()
		}
	}
}

func kept(n int, drop func(int) bool) []int {
	var keep []int
	for i := range n {
		if !drop(i) {
			keep = append(keep, i)
		}
	}
	return keep
}

func pick[T any](v []T, at []int) []T {
	out := make([]T, len(at))
	for i, k := range at {
		out[i] = v[k]
	}
	return out
}

// cells lists the cells row by row. Where the grid implies two cells that
// overlap, a span stops at the other cell, and a place left over is its own.
func (g *lynxGrid) cells() []LynxCell {
	l := &lynxCellList{grid: g, taken: make([][]bool, len(g.at))}
	for r := range l.taken {
		l.taken[r] = make([]bool, len(g.colOf))
	}
	for r, row := range g.at {
		for c, place := range row {
			if place == lynxStart && !l.taken[r][c] {
				r1, c1 := l.reach(r, c)
				l.add(r, c, r1, c1)
			}
		}
	}
	for r := range g.at {
		for c, taken := range l.taken[r] {
			if !taken {
				l.add(r, c, r+1, c+1)
			}
		}
	}
	sort.Slice(l.cells, func(i, j int) bool {
		a, b := l.cells[i], l.cells[j]
		if a.Row != b.Row {
			return a.Row < b.Row
		}
		return a.Col < b.Col
	})
	return l.cells
}

// lynxCellList collects the cells of a grid and the places they take.
type lynxCellList struct {
	grid  *lynxGrid
	taken [][]bool
	cells []LynxCell
}

// add takes the places of a cell that ends before row r1 and column c1.
func (l *lynxCellList) add(r, c, r1, c1 int) {
	for y := r; y < r1; y++ {
		for x := c; x < c1; x++ {
			l.taken[y][x] = true
		}
	}
	l.cells = append(l.cells, LynxCell{Row: r, Col: c, RowSpan: r1 - r, ColSpan: c1 - c})
}

// reach follows the cell that starts at r, c to the right, then down.
func (l *lynxCellList) reach(r, c int) (r1, c1 int) {
	at := l.grid.at
	c1 = c + 1
	for c1 < len(at[r]) && at[r][c1] == lynxLeft && !l.taken[r][c1] {
		c1++
	}
	r1 = r + 1
	for r1 < len(at) && at[r1][c] == lynxUp && l.free(r1, c, c1) {
		r1++
	}
	return r1, c1
}

// free reports whether a cell from above can take columns c to c1 of row r.
func (l *lynxCellList) free(r, c, c1 int) bool {
	for x := c; x < c1; x++ {
		if l.taken[r][x] || l.grid.at[r][x] == lynxStart {
			return false
		}
	}
	return true
}
