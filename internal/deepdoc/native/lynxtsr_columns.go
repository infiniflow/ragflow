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

// lynxtsr_columns.go — LynxTSR's canvas and its column rule.
//
// The splitter's column scores alone can put two cuts into one white gap, or
// none into another. The rule reads the picture as well: two cuts need text
// between them, and a cut that separates almost no text moves into a clean gap.

import (
	"math"
	"slices"
	"sort"
)

const (
	lynxGapGuard   = 0.75 // an empty strip this wide (of the median column) is a real empty column
	lynxMoveWidth  = 0.6  // a gap that can take a cut is at least this many line heights wide
	lynxMoveMargin = 0.5  // and gives its column this much more text (in lines) than the strip that loses its cut
	lynxMovePoor   = 0.5  // a strip can lose its cut when at most this share of the lines have text in it
	lynxMoves      = 3    // at most this many cuts move
	lynxDrawnStep  = 16   // grey levels a line drawn on the page stands out by
	lynxDrawnShare = 0.5  // on at least this share of the rows
)

// lynxPicture is the source image scaled to fit the canvas, top left.
type lynxPicture struct {
	w, h         int     // size on the canvas
	pix          []byte  // BGR, row-major
	ratio        float64 // canvas pixels per source pixel
	down, across int     // splitter positions the picture covers
}

func newLynxCanvas(img *Image) *lynxPicture {
	p := &lynxPicture{ratio: float64(lynxCanvas) / float64(max(img.W, img.H))}
	p.w = max(1, int(float64(img.W)*p.ratio))
	p.h = max(1, int(float64(img.H)*p.ratio))
	p.pix = resizeLinearFixed(img.ToBGR(), img.W, img.H, p.w, p.h)
	p.down = min(lynxPositions, p.h/lynxBand+1)
	p.across = min(lynxPositions, p.w/lynxBand+1)
	return p
}

// input is the splitter's input: the whole canvas, black outside the picture.
func (p *lynxPicture) input() ModelInput {
	data := make([]float32, lynxCanvas*lynxCanvas*3)
	for y := range p.h {
		row := data[y*lynxCanvas*3:]
		for i, v := range p.pix[y*p.w*3 : (y+1)*p.w*3] {
			row[i] = float32(v)
		}
	}
	return ModelInput{Data: data, Shape: []int64{1, lynxCanvas, lynxCanvas, 3}}
}

// resizeLinearFixed is OpenCV's bilinear resize of 8-bit images, bit for bit:
// weights in 1/2048, columns first, then rows. LynxTSR was trained on it.
func resizeLinearFixed(src []byte, sw, sh, w, h int) []byte {
	if sw == w && sh == h {
		return slices.Clone(src)
	}
	out := make([]byte, w*h*3)
	if sw == 2*w && sh == 2*h { // exactly half: the mean of four pixels
		for y := range h {
			for x := range w {
				for c := range 3 {
					a := (2*y*sw+2*x)*3 + c
					b := a + sw*3
					out[(y*w+x)*3+c] = byte((int(src[a]) + int(src[a+3]) + int(src[b]) + int(src[b+3]) + 2) >> 2)
				}
			}
		}
		return out
	}
	xs, ys := fixedWeights(sw, w, true), fixedWeights(sh, h, false)
	line := func(y int) []int {
		row := make([]int, w*3)
		s := src[y*sw*3:]
		for x, p := range xs {
			for c := range 3 {
				row[x*3+c] = (int(s[p.lo*3+c])*p.a + int(s[p.hi*3+c])*p.b) >> 4
			}
		}
		return row
	}
	cached := map[int][]int{}
	for y, p := range ys {
		for k := range cached {
			if k != p.lo && k != p.hi {
				delete(cached, k)
			}
		}
		for _, k := range []int{p.lo, p.hi} {
			if cached[k] == nil {
				cached[k] = line(k)
			}
		}
		lo, hi := cached[p.lo], cached[p.hi]
		for i := range lo {
			out[y*w*3+i] = byte(((p.a*lo[i])>>16 + (p.b*hi[i])>>16 + 2) >> 2)
		}
	}
	return out
}

type fixedWeight struct{ lo, hi, a, b int }

func fixedWeights(size, n int, clampPart bool) []fixedWeight {
	out := make([]fixedWeight, n)
	scale := float64(size) / float64(n)
	for i := range out {
		f := float32((float64(i)+0.5)*scale - 0.5)
		s := int(math.Floor(float64(f)))
		f -= float32(s)
		if clampPart && s < 0 {
			s, f = 0, 0
		}
		if clampPart && s >= size-1 {
			s, f = size-1, 0
		}
		out[i] = fixedWeight{
			lo: min(max(s, 0), size-1),
			hi: min(max(s+1, 0), size-1),
			a:  int(math.RoundToEven(float64((1 - f) * 2048))),
			b:  int(math.RoundToEven(float64(f * 2048))),
		}
	}
	return out
}

// ---- the rule ---------------------------------------------------------------

type lynxRun struct{ from, to, peak int }

// lynxColumnCuts gives the cuts between the columns. The candidates are the
// runs of positive score by their peak, then the other local peaks, which are
// used when the runs are fewer than the column count asks for.
func lynxColumnCuts(sc []float32, count int, picture *lynxPicture) []int {
	n := len(sc)
	var peaks []int
	for i := 1; i < n-1; i++ {
		if sc[i] >= sc[i-1] && sc[i] > sc[i+1] {
			peaks = append(peaks, i)
		}
	}
	need := min(max(count, 1), len(peaks)+1) - 1
	if need == 0 {
		return nil
	}
	var runs []lynxRun
	for i := 1; i < n-1; {
		if sc[i] <= 0 {
			i++
			continue
		}
		r := lynxRun{from: i, peak: i}
		for ; i < n-1 && sc[i] > 0; i++ {
			if sc[i] > sc[r.peak] {
				r.peak = i
			}
			r.to = i
		}
		runs = append(runs, r)
	}
	sort.SliceStable(runs, func(i, j int) bool { return sc[runs[i].peak] > sc[runs[j].peak] })
	sort.SliceStable(peaks, func(i, j int) bool { return sc[peaks[i]] > sc[peaks[j]] })

	// One cut per run, with no look at the text.
	used := runs[:min(need, len(runs))]
	var base []int
	for _, r := range used {
		base = append(base, r.peak)
	}
	for _, q := range peaks {
		if len(base) >= need {
			break
		}
		if !slices.Contains(base, q) && !insideRun(used, q) {
			base = append(base, q)
		}
	}
	slices.Sort(base)

	grey := greyOf(picture)
	cuts := base
	if need > 1 {
		if text := textColumns(grey, picture.w, picture.h); text != nil {
			cuts = oneCutPerGap(n, runs, peaks, base, need, text)
		}
	}
	return cutsIntoEmptyGaps(sc, cuts, readTextLines(grey, picture.w, picture.h), picture)
}

func insideRun(runs []lynxRun, q int) bool {
	return slices.ContainsFunc(runs, func(r lynxRun) bool { return r.from <= q && q <= r.to })
}

// oneCutPerGap keeps a candidate only when text lies between it and its nearest
// kept neighbour on each side.
func oneCutPerGap(n int, runs []lynxRun, peaks, base []int, need int, text []int) []int {
	cum := make([]int, len(text)+1)
	for i, v := range text {
		cum[i+1] = cum[i] + v
	}
	edges := append(append([]int{0}, base...), n)
	widths := make([]int, len(edges)-1)
	for i := range widths {
		widths[i] = edges[i+1] - edges[i]
	}
	wide := lynxGapGuard * medianInt(widths)
	sameGap := func(a, b int) bool {
		if float64(b-a) >= wide {
			return false
		}
		x0, x1 := (a+1)*lynxBand, min(b*lynxBand, len(text))
		return !(x1 > x0 && cum[x1]-cum[x0] >= 2)
	}
	var cuts []int
	var taken []lynxRun
	try := func(q int, run *lynxRun) {
		if slices.Contains(cuts, q) || run == nil && insideRun(taken, q) {
			return
		}
		at, _ := slices.BinarySearch(cuts, q)
		if at > 0 && sameGap(cuts[at-1], q) || at < len(cuts) && sameGap(q, cuts[at]) {
			return
		}
		cuts = slices.Insert(cuts, at, q)
		if run != nil {
			taken = append(taken, *run)
		}
	}
	for i := 0; i < len(runs) && len(cuts) < need; i++ {
		try(runs[i].peak, &runs[i])
	}
	for i := 0; i < len(peaks) && len(cuts) < need; i++ {
		try(peaks[i], nil)
	}
	return cuts
}

// ---- reading the picture ------------------------------------------------------

func greyOf(p *lynxPicture) []byte {
	out := make([]byte, p.w*p.h)
	for i := range out {
		b, g, r := int(p.pix[i*3]), int(p.pix[i*3+1]), int(p.pix[i*3+2])
		out[i] = byte((b*3735 + g*19235 + r*9798 + 1<<14) >> 15)
	}
	return out
}

// otsu is the grey level with the largest variance between its two sides.
func otsu(grey []byte) int {
	var count [256]int
	for _, v := range grey {
		count[v]++
	}
	scale := 1 / float64(len(grey))
	mean := 0.0
	for v, c := range count {
		mean += float64(v) * float64(c)
	}
	mean *= scale
	const eps = 1.1920928955078125e-07 // of a float32, as in OpenCV
	var m1, q1, best float64
	at := 0
	for v, c := range count {
		p := float64(c) * scale
		m1 *= q1
		q1 += p
		q2 := 1 - q1
		if min(q1, q2) < eps || max(q1, q2) > 1-eps {
			continue
		}
		m1 = (m1 + float64(v)*p) / q1
		m2 := (mean - q1*m1) / q2
		if s := q1 * q2 * (m1 - m2) * (m1 - m2); s > best {
			best, at = s, v
		}
	}
	return at
}

// textColumns marks the pixel columns that hold text; nil when none does. Ink
// is the smaller side of Otsu's split. Pixel rows that are ink over half the
// width (ruling lines, filled bands) are left out.
func textColumns(grey []byte, w, h int) []int {
	level := byte(otsu(grey))
	ink := make([]bool, len(grey))
	n := 0
	for i, v := range grey {
		if v <= level {
			ink[i] = true
			n++
		}
	}
	if n*2 > len(ink) {
		for i := range ink {
			ink[i] = !ink[i]
		}
	}
	out := make([]int, w)
	found := false
	for y := range h {
		row := ink[y*w : (y+1)*w]
		sum := 0
		for _, v := range row {
			if v {
				sum++
			}
		}
		if sum*2 >= w {
			continue
		}
		for x, v := range row {
			if v {
				out[x], found = 1, true
			}
		}
	}
	if !found {
		return nil
	}
	return out
}

// textLines holds one row per text line, true where the line has text, with
// the spaces between letters and words filled.
type textLines struct {
	at     [][]bool
	height float64
}

func readTextLines(grey []byte, w, h int) textLines {
	// The background of a pixel row is its median grey, read at every third pixel.
	diff := make([]byte, len(grey))
	sample := make([]byte, 0, w/3+1)
	for y := range h {
		row := grey[y*w : (y+1)*w]
		sample = sample[:0]
		for x := 0; x < w; x += 3 {
			sample = append(sample, row[x])
		}
		slices.Sort(sample)
		back := sample[len(sample)/2]
		for x, v := range row {
			diff[y*w+x] = max(v, back) - min(v, back)
		}
	}
	level := byte(max(otsu(diff), 24))
	ink := make([]bool, len(diff))
	for i, v := range diff {
		ink[i] = v > level
	}
	if h >= 24 { // ruling lines down the page are not text
		for x := range w {
			sum := 0
			for y := range h {
				if ink[y*w+x] {
					sum++
				}
			}
			if sum*10 >= 7*h {
				for y := range h {
					ink[y*w+x] = false
				}
			}
		}
	}
	var lines [][2]int
	for y := 0; y < h; {
		if !slices.Contains(ink[y*w:(y+1)*w], true) {
			y++
			continue
		}
		from := y
		for y < h && slices.Contains(ink[y*w:(y+1)*w], true) {
			y++
		}
		if y-from >= 2 {
			lines = append(lines, [2]int{from, y})
		}
	}
	if len(lines) == 0 {
		return textLines{height: 8}
	}
	med := medianHeight(lines)
	if len(lines) == 1 && med > 24 {
		med = 8
	}
	lines = splitTouchingLines(lines, med)
	out := textLines{height: medianHeight(lines), at: make([][]bool, len(lines))}
	reach := max(3, int(math.RoundToEven(out.height*0.8))|1) / 2
	for i, l := range lines {
		row := make([]bool, w)
		for y := l[0]; y < l[1]; y++ {
			for x, v := range ink[y*w : (y+1)*w] {
				row[x] = row[x] || v
			}
		}
		out.at[i] = closeGaps(row, reach)
	}
	return out
}

func medianHeight(lines [][2]int) float64 {
	v := make([]int, len(lines))
	for i, l := range lines {
		v[i] = l[1] - l[0]
	}
	return medianInt(v)
}

// splitTouchingLines cuts a band much taller than a text line into equal lines.
func splitTouchingLines(lines [][2]int, med float64) [][2]int {
	var out [][2]int
	for _, l := range lines {
		size := l[1] - l[0]
		n := 1
		if float64(size) > 1.8*med {
			n = max(1, int(math.RoundToEven(float64(size)/max(med, 4))))
		}
		step := float64(size) / float64(n)
		edge := func(i int) int {
			if i == n {
				return l[1]
			}
			return int(float64(i)*step + float64(l[0]))
		}
		for i := range n {
			if a, b := edge(i), edge(i+1); b > a {
				out = append(out, [2]int{a, b})
			}
		}
	}
	return out
}

// closeGaps fills every gap of at most 2*reach pixels: a morphological closing.
func closeGaps(row []bool, reach int) []bool {
	spread := func(v []bool, want bool) []bool {
		out := make([]bool, len(v))
		for x := range v {
			out[x] = slices.Contains(v[max(0, x-reach):min(len(v), x+reach+1)], want) == want
		}
		return out
	}
	return spread(spread(row, true), false)
}

func medianInt(v []int) float64 {
	s := slices.Clone(v)
	slices.Sort(s)
	return 0.5 * float64(s[(len(s)-1)/2]+s[len(s)/2])
}

// ---- moving a cut into an empty gap ----------------------------------------------

type span struct{ from, to int }

// cutsIntoEmptyGaps moves a cut that separates almost no text into a clean
// white gap that has none. The number of columns never changes, and a cut on a
// line drawn on the page stays.
func cutsIntoEmptyGaps(sc []float32, cuts []int, lines textLines, picture *lynxPicture) []int {
	if len(cuts) == 0 || len(lines.at) < 2 {
		return cuts
	}
	w := picture.w
	gaps := whiteGaps(lines, w)
	if len(gaps) == 0 {
		return cuts
	}
	drawn := map[int]bool{}
	isDrawn := func(q int) bool {
		v, ok := drawn[q]
		if !ok {
			v = picture.drawnAt(q*lynxBand + lynxBand/2)
			drawn[q] = v
		}
		return v
	}
	for range lynxMoves {
		px := []int{0}
		for _, q := range cuts {
			px = append(px, min(q*lynxBand+lynxBand, w))
		}
		px = append(px, w)
		var free []span
		var column []int // the column each free gap lies in
		for _, g := range gaps {
			if !slices.ContainsFunc(px[1:len(px)-1], func(x int) bool { return x >= g.from-1 && x <= g.to+1 }) {
				free = append(free, g)
				at := sort.SearchInts(px, g.from+1) - 1
				column = append(column, at)
			}
		}
		if len(free) == 0 {
			return cuts
		}
		type strip struct {
			text float64
			at   int
		}
		var poor []strip
		for i := range len(px) - 1 {
			if t := lines.inside(span{px[i], px[i+1]}); t <= max(1, lynxMovePoor*float64(len(lines.at))) {
				poor = append(poor, strip{t, i})
			}
		}
		if len(poor) == 0 {
			return cuts
		}
		sort.SliceStable(poor, func(i, j int) bool { return poor[i].text < poor[j].text })

		best, gain := -1, 0.0
		for i, g := range free {
			k := column[i]
			v := min(lines.inside(span{px[k], g.from}), lines.inside(span{g.to, px[k+1]}))
			if best < 0 || v > gain || v == gain && g.to-g.from > free[best].to-free[best].from {
				best, gain = i, v
			}
		}
		moved := false
		for _, s := range poor {
			if gain < s.text+lynxMoveMargin || s.at == column[best] {
				continue
			}
			give := -1
			for _, c := range []int{s.at - 1, s.at} {
				if c >= 0 && c < len(cuts) && !isDrawn(cuts[c]) && (give < 0 || sc[cuts[c]] < sc[cuts[give]]) {
					give = c
				}
			}
			if give < 0 {
				continue
			}
			to := -1
			for q := max((free[best].from+lynxBand-1)/lynxBand, 1); q < min(free[best].to/lynxBand, len(sc)-1); q++ {
				if !slices.Contains(cuts, q) && (to < 0 || sc[q] > sc[to]) {
					to = q
				}
			}
			if to < 0 {
				break
			}
			cuts = slices.Delete(slices.Clone(cuts), give, give+1)
			cuts = append(cuts, to)
			slices.Sort(cuts)
			moved = true
			break
		}
		if !moved {
			return cuts
		}
	}
	return cuts
}

// whiteGaps lists the gaps between columns of text. One line may cross a gap: a
// header over several columns, or a section row.
func whiteGaps(lines textLines, w int) []span {
	white := make([]bool, w)
	for x := range white {
		n := 0
		for _, l := range lines.at {
			if l[x] {
				n++
			}
		}
		white[x] = n <= 1
	}
	var out []span
	for x := 0; x < w; {
		if !white[x] {
			x++
			continue
		}
		from := x
		for x < w && white[x] {
			x++
		}
		if from != 0 && x != w && float64(x-from) >= lynxMoveWidth*lines.height {
			out = append(out, span{from, x})
		}
	}
	return out
}

// inside is how much text lies inside a strip: for each line the width of its
// word groups that begin and end there, up to 1.5 line heights, which counts as
// 1. A group cut by an edge of the strip belongs to neither side.
func (t textLines) inside(s span) float64 {
	if s.to-s.from < 2 {
		return 0
	}
	sum := 0.0
	for _, line := range t.at {
		w := len(line)
		n := 0
		for x := s.from; x < s.to; x++ {
			if line[x] {
				n++
			}
		}
		if s.from > 0 && line[s.from-1] && line[min(s.from, w-1)] {
			for x := s.from; x < s.to && line[x]; x++ {
				n--
			}
		}
		if s.to < w && line[max(s.to-1, 0)] && line[s.to] {
			for x := s.to - 1; x >= s.from && line[x]; x-- {
				n--
			}
		}
		sum += min(max(float64(n)/(1.5*t.height), 0), 1)
	}
	return sum
}

// drawnAt reports a line drawn on the page at pixel column x, or an edge
// between two background colours. On at least half of the rows a thin stripe
// must be darker or lighter than both its sides, or the colour must step,
// within 3 pixels of x.
func (p *lynxPicture) drawnAt(x int) bool {
	a, b := max(6, x-3), min(p.w-7, x+3)
	if b < a {
		return false
	}
	lo := a - 6
	n := b + 7 - lo
	near, step := make([]int, n), make([]int, n)
	grey := make([]float64, n)
	for y := range p.h {
		row := p.pix[(y*p.w+lo)*3:]
		for i := range n {
			grey[i] = float64(int(row[i*3])+int(row[i*3+1])+int(row[i*3+2])) / 3
		}
		hit := make([]bool, n)
		for _, s := range []int{2, 4} { // a stripe up to about 4 pixels wide
			for i := s; i < n-s; i++ {
				l, r := grey[i-s], grey[i+s]
				if min(l, r)-grey[i] > lynxDrawnStep || grey[i]-max(l, r) > lynxDrawnStep {
					hit[i] = true
				}
			}
		}
		for i := a - lo; i <= b-lo; i++ {
			if hit[i] || i > 0 && hit[i-1] || i+1 < n && hit[i+1] {
				near[i]++
			}
			far := 0.0 // the mean of 4 pixels on each side, 1 pixel skipped
			for c := range 3 {
				l, r := 0, 0
				for k := range 4 {
					l += int(row[(i-5+k)*3+c])
					r += int(row[(i+2+k)*3+c])
				}
				far = max(far, math.Abs(float64(l)/4-float64(r)/4))
			}
			if far > lynxDrawnStep {
				step[i]++
			}
		}
	}
	for i := a - lo; i <= b-lo; i++ {
		if float64(near[i])/float64(p.h) >= lynxDrawnShare || float64(step[i])/float64(p.h) >= lynxDrawnShare {
			return true
		}
	}
	return false
}
