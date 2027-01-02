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

// dla.go — DLA (layout detection) recognizer.
//
// Implements YOLOv10 layout detection. Self-contained: owns its preprocessing,
// inference, postprocessing, and wire encoding.

import (
	"context"
	"encoding/json"
	"path/filepath"
)

const dlaInputSize = 1024
const dlaMaxBoxes = 300

// DLABox is one detected layout region in the wire format.
type DLABox struct {
	X0, Y0, X1, Y1 float32
	Score          float32
	Class          int
}

// DLAResult is the full DLA output.
// W/H are the source image dimensions, used by ClampBoxes to clamp every
// coordinate to [0, width] x [0, height].
type DLAResult struct {
	Boxes []DLABox
	W, H  int
}

var (
	// yoloDlaLabels mirrors LayoutRecognizer4YOLOv10.labels (10 classes). It
	// must stay element-for-element identical to doctype.DefaultDLALabels
	// (same order, same duplicate indices 4/7/9) — that list is the wire
	// contract the in-process detector serialises through. The two live in
	// separate modules so they cannot share one constant; keep them in sync by
	// hand. Case here is irrelevant: dlaPostprocess lowercases each entry
	// before looking it up in dlaClassMap.
	yoloDlaLabels = []string{
		"title", "Text", "Reference", "Figure", "Figure caption",
		"Table", "Table caption", "Table caption", "Equation", "Figure caption",
	}
	// dlaClassMap mirrors dla_adapter.DLA_CLASS_MAP.
	dlaClassMap = map[string]int{
		"title": 0, "text": 1, "reference": 2, "figure": 3, "figure caption": 4,
		"table": 5, "table caption": 6, "equation": 8,
	}
)

// modelFileLayout is the layout model filename. Override seam: a downstream
// build variant assigns this at init/startup, before any inference runs. Set
// once, never mutated during serving.
var modelFileLayout = "layout.ort"

// RunDLA runs layout detection on a page image.
func RunDLA(ctx context.Context, modelDir string, img *Image) (DLAResult, error) {
	shape := []int64{1, 3, dlaInputSize, dlaInputSize}
	sess, release, err := getModelSession(ctx, dlaSessions, filepath.Join(modelDir, modelFileLayout), "images",
		shape, "output0")
	if err != nil {
		return DLAResult{}, err
	}
	defer release()
	return RunDLAWithSession(ctx, sess, img)
}

func RunDLAWithSession(ctx context.Context, sess InferenceSession, img *Image) (DLAResult, error) {
	return RunDeepDocDLAWithSession(ctx, sess, img)
}

func RunDeepDocDLAWithSession(ctx context.Context, sess InferenceSession, img *Image) (DLAResult, error) {
	blob, sf := dlaPreprocess(img)
	shape := []int64{1, 3, dlaInputSize, dlaInputSize}
	out, err := sess.Run(ctx, ModelInput{Data: blob, Shape: shape})
	if err != nil {
		return DLAResult{}, err
	}
	if err = checkOutputLength("dla", len(out), dlaMaxBoxes*6); err != nil {
		return DLAResult{}, err
	}
	res := dlaPostprocess(out, sf)
	res.W, res.H = img.W, img.H
	return res, nil
}

// ClampBoxes returns a copy of the boxes with every coordinate clamped into
// the source image bounds [0, W] x [0, H]. The in-process DocAnalyzer backend
// consumes these boxes directly instead of serialising through Wire(), so the
// clamp must live on the result itself. The receiver's boxes are never
// mutated: Wire() and the analyzer share one result and both need the raw
// postprocess values intact.
func (r DLAResult) ClampBoxes() []DLABox {
	w, h := float32(r.W), float32(r.H)
	out := make([]DLABox, len(r.Boxes))
	for i, b := range r.Boxes {
		b.X0 = clampCoord(b.X0, w)
		b.Y0 = clampCoord(b.Y0, h)
		b.X1 = clampCoord(b.X1, w)
		b.Y1 = clampCoord(b.Y1, h)
		out[i] = b
	}
	return out
}

func (r DLAResult) ToMap() map[string]any {
	rows := make([][]float32, 0, len(r.Boxes))
	for _, b := range r.ClampBoxes() {
		rows = append(rows, []float32{b.X0, b.Y0, b.X1, b.Y1, b.Score, float32(b.Class)})
	}
	return map[string]any{"bboxes": rows}
}

// Wire encodes the result in the exact format the Go DocAnalyzer consumes:
// {"bboxes": [[x0,y0,x1,y1,score,class_id], ...]}.
func (r DLAResult) Wire() string {
	b, _ := json.Marshal(r.ToMap())
	return string(b)
}
