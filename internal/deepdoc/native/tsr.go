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

// tsr.go — Table Structure Recognition recognizer.
//
// Implements preprocessing, inference, postprocessing, column/row alignment,
// and wire mapping for the PP-Det table-structure model.

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
)

const tsrInputSize = 640
const tsrCandidates = 8400

// modelFileTsr is the table-structure recognition model filename. Override
// seam: a downstream build variant assigns this at init/startup, before any
// inference runs. Set once, never mutated during serving.
var modelFileTsr = "tsr.ort"

// tsrLabels mirrors TableStructureRecognizer.labels (also tsr_adapter.TSR_CLASS_MAP keys).
var tsrLabels = []string{
	"table", "table column", "table row",
	"table column header", "table projected row header", "table spanning cell",
}

// TSRBox is one structural element (in original pixel coordinates).
type TSRBox struct {
	Label               string
	Score               float32
	X0, X1, Top, Bottom float32
}

// TSRResult is the aligned set of structural elements for one table region.
// W/H are the source image dimensions, used by ClampBoxes to clamp every
// coordinate to [0, width] x [0, height].
type TSRResult struct {
	Boxes []TSRBox
	W, H  int
}

// RunTSR runs table-structure recognition on a cropped table image.
func RunTSR(ctx context.Context, modelDir string, img *Image) (TSRResult, error) {
	blob, sf := tsrPreprocess(img)
	shape := []int64{1, 3, tsrInputSize, tsrInputSize}
	sess, release, err := getModelSession(ctx, tsrSessions, filepath.Join(modelDir, modelFileTsr), "images",
		shape, "output0")
	if err != nil {
		return TSRResult{}, err
	}
	defer release()

	out, err := sess.Run(ctx, ModelInput{Data: blob, Shape: shape})
	if err != nil {
		return TSRResult{}, err
	}
	if err = checkOutputLength("tsr", len(out), 11*tsrCandidates); err != nil {
		return TSRResult{}, err
	}
	res := tsrPostprocess(out, sf)
	res.W, res.H = img.W, img.H
	return res, nil
}

// TSR decodes through the shared Go image decoder (image.go's Decode) and
// resizes with the pure-Go bilinearResize.
//
// Why: TSR fixtures are sensitive to JPEG decode differences (~1px shifts can
// move boundary structural boxes by tens of pixels). Go's standard image
// decoder keeps predictions within the ~3px parity tolerance on real-table
// fixtures.
//
// The CHW assembly is shared via tsrBlob; the TSR model expects BGR input,
// which img.ToBGR() yields from the Go-decoded RGB pixels.

func tsrPreprocess(img *Image) (blob []float32, scaleFactor [2]float32) {
	bgr := img.ToBGR()
	resized := bilinearResize(bgr, img.W, img.H, tsrInputSize, tsrInputSize)
	out := tsrBlob(resized)
	return out, tsrScaleFactor(img)
}

// tsrBlob assembles the CHW float blob (/255) the TSR model consumes from an
// already-resized BGR raster (tsrInputSize*tsrInputSize*3, row-major).
func tsrBlob(resized []byte) []float32 {
	blob := make([]float32, 3*tsrInputSize*tsrInputSize)
	for y := 0; y < tsrInputSize; y++ {
		for x := 0; x < tsrInputSize; x++ {
			o := (y*tsrInputSize + x) * 3
			blob[0*tsrInputSize*tsrInputSize+y*tsrInputSize+x] = float32(resized[o]) / 255.0
			blob[1*tsrInputSize*tsrInputSize+y*tsrInputSize+x] = float32(resized[o+1]) / 255.0
			blob[2*tsrInputSize*tsrInputSize+y*tsrInputSize+x] = float32(resized[o+2]) / 255.0
		}
	}
	return blob
}

// tsrScaleFactor builds the [W/640, H/640] coordinate scale factor.
func tsrScaleFactor(img *Image) [2]float32 {
	return [2]float32{float32(img.W) / tsrInputSize, float32(img.H) / tsrInputSize}
}

func tsrPostprocess(out []float32, sf [2]float32) TSRResult {
	const scoreThr = 0.2
	type cand struct {
		nmsBox
		cls int
	}
	cands := make([]cand, 0, tsrCandidates)
	for a := 0; a < tsrCandidates; a++ {
		// Model output is [1, 11, 8400] (feature-major / channels-first), so
		// flat index for feature c, anchor a is c*8400 + a.
		// Class scores live in features 4..10; pick the max.
		best, bestCls := float32(-1), 0
		for c := 4; c < 11; c++ {
			v := out[c*tsrCandidates+a]
			if v > best {
				best = v
				bestCls = c - 4
			}
		}
		if best <= scoreThr {
			continue
		}
		if bestCls >= len(tsrLabels) {
			continue
		}
		// Model emits [x, y, w, h] (center-based) in the 640-input space.
		// Scale back to original pixels, then convert from xywh to xyxy.
		cx := out[0*tsrCandidates+a] * sf[0]
		cy := out[1*tsrCandidates+a] * sf[1]
		hw := out[2*tsrCandidates+a] * sf[0] * 0.5
		hh := out[3*tsrCandidates+a] * sf[1] * 0.5
		cands = append(cands, cand{
			nmsBox: nmsBox{
				X0:    cx - hw,
				Y0:    cy - hh,
				X1:    cx + hw,
				Y1:    cy + hh,
				Score: best,
			},
			cls: bestCls,
		})
	}

	byClass := map[int][]int{}
	for i, c := range cands {
		byClass[c.cls] = append(byClass[c.cls], i)
	}
	boxes := make([]TSRBox, 0, len(cands))
	for cls, idxs := range byClass {
		sub := make([]nmsBox, len(idxs))
		for k, i := range idxs {
			sub[k] = cands[i].nmsBox
		}
		for _, keep := range nms(sub, 0.2, false) {
			b := sub[keep]
			boxes = append(boxes, TSRBox{
				Label: tsrLabels[cls],
				Score: round4(b.Score),
				X0:    round2(b.X0), X1: round2(b.X1),
				Top: round2(b.Y0), Bottom: round2(b.Y1),
			})
		}
	}

	alignTSR(boxes)
	// Deterministic ordering: tsrPostprocess iterates a class->index map, whose
	// iteration order is unspecified in Go. Sort so identical detections always
	// serialize identically (e.g. for stable Wire() across runs / session reuse).
	sort.Slice(boxes, func(i, j int) bool {
		a, b := boxes[i], boxes[j]
		ca, cb := tsrClassMap[a.Label], tsrClassMap[b.Label]
		if ca != cb {
			return ca < cb
		}
		if a.X0 != b.X0 {
			return a.X0 < b.X0
		}
		if a.Top != b.Top {
			return a.Top < b.Top
		}
		if a.X1 != b.X1 {
			return a.X1 < b.X1
		}
		if a.Bottom != b.Bottom {
			return a.Bottom < b.Bottom
		}
		return a.Score < b.Score
	})
	return TSRResult{Boxes: boxes}
}

// alignTSR pulls row/header boxes to the table's horizontal extremes and
// column boxes to its vertical extremes, matching deepdoc
// TableStructureRecognizer.__call__: when there are more than 4 boxes of a
// kind it aligns to the mean (rows/headers) or median (columns) of the edges,
// otherwise to the plain min/max extremes. The adjustment is one-sided — a box
// edge is only pulled in to the bound when it exceeds it, never pushed out.
func alignTSR(boxes []TSRBox) {
	var leftVals, rightVals, topVals, botVals []float32
	for _, b := range boxes {
		if strings.Contains(b.Label, "row") || strings.Contains(b.Label, "header") {
			leftVals = append(leftVals, b.X0)
			rightVals = append(rightVals, b.X1)
		}
		if b.Label == "table column" {
			topVals = append(topVals, b.Top)
			botVals = append(botVals, b.Bottom)
		}
	}
	if len(leftVals) == 0 {
		return
	}
	// Rows/headers: mean when >4 boxes, else min (left) / max (right).
	left := meanOf(leftVals)
	if len(leftVals) <= 4 {
		left = minOf(leftVals)
	}
	right := meanOf(rightVals)
	if len(rightVals) <= 4 {
		right = maxOf(rightVals)
	}
	for i := range boxes {
		if strings.Contains(boxes[i].Label, "row") || strings.Contains(boxes[i].Label, "header") {
			if boxes[i].X0 > left {
				boxes[i].X0 = left
			}
			if boxes[i].X1 < right {
				boxes[i].X1 = right
			}
		}
	}
	if len(topVals) == 0 {
		return
	}
	// Columns: median when >4 boxes, else min (top) / max (bottom).
	top := medianOf(topVals)
	if len(topVals) <= 4 {
		top = minOf(topVals)
	}
	bot := medianOf(botVals)
	if len(botVals) <= 4 {
		bot = maxOf(botVals)
	}
	for i := range boxes {
		if boxes[i].Label == "table column" {
			if boxes[i].Top > top {
				boxes[i].Top = top
			}
			if boxes[i].Bottom < bot {
				boxes[i].Bottom = bot
			}
		}
	}
}

func meanOf(v []float32) float32 {
	var s float32
	for _, x := range v {
		s += x
	}
	return s / float32(len(v))
}

func medianOf(v []float32) float32 {
	s := make([]float32, len(v))
	copy(s, v)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

var tsrClassMap = map[string]int{
	"table": 0, "table column": 1, "table row": 2,
	"table column header": 3, "table projected row header": 4, "table spanning cell": 5,
}

// ClampBoxes returns a copy of the boxes with every coordinate clamped into
// the source image bounds [0, W] x [0, H]. The in-process DocAnalyzer backend
// consumes these boxes directly instead of serialising through Wire(), so the
// clamp must live on the result itself. The receiver's boxes are never
// mutated: Wire() and the analyzer share one result and both need the raw
// postprocess values intact.
func (r TSRResult) ClampBoxes() []TSRBox {
	w, h := float32(r.W), float32(r.H)
	out := make([]TSRBox, len(r.Boxes))
	for i, b := range r.Boxes {
		b.X0 = clampCoord(b.X0, w)
		b.X1 = clampCoord(b.X1, w)
		b.Top = clampCoord(b.Top, h)
		b.Bottom = clampCoord(b.Bottom, h)
		out[i] = b
	}
	return out
}

// Wire emits the Go DocAnalyzer TSR format:
// {"bboxes": [[x0,y0,x1,y1,score,class_id], ...]}.
func (r TSRResult) Wire() string {
	rows := make([][]float32, 0, len(r.Boxes))
	for _, b := range r.ClampBoxes() {
		cls, ok := tsrClassMap[b.Label]
		if !ok {
			continue
		}
		rows = append(rows, []float32{b.X0, b.Top, b.X1, b.Bottom, b.Score, float32(cls)})
	}
	out, _ := json.Marshal(map[string]any{"bboxes": rows})
	return string(out)
}

func minOf(v []float32) float32 {
	m := v[0]
	for _, x := range v[1:] {
		if x < m {
			m = x
		}
	}
	return m
}

func maxOf(v []float32) float32 {
	m := v[0]
	for _, x := range v[1:] {
		if x > m {
			m = x
		}
	}
	return m
}
