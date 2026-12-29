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

package native

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestDLARealEnPaperMatchesGolden pins the dla_real_en_paper layout output to
// the golden generated from the OSS Python serving post-process (cv2
// preprocessing + per-class nms(0.45), class ids remapped through DLA_CLASS_MAP
// to match Go's Wire()). The layout .ort graph contains NO NMS op — output0 is
// raw candidate boxes — but the serving pipeline applies per-class nms(0.45)
// before handing boxes to the caller, and that post-NMS output is the wire
// contract. Go's dlaPostprocess re-runs that same nms so its caller-visible
// boxes match; this is the single NMS the serving applies (native_analyzer maps
// the boxes through as-is, no second NMS), so it is not a double-NMS. The
// golden is regenerated from real Python in-process inference, so any drift in
// Go's preprocessing, NMS, or class remap shows up here as a per-coordinate
// diff beyond CmpTolCoord.
func TestDLARealEnPaperMatchesGolden(t *testing.T) {
	skipIfNoModels(t)
	img, err := Decode(filepath.Join("testdata", "dla_real_en_paper.png"))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	res, err := RunDLA(context.Background(), os.Getenv("MODEL_DIR"), img)
	if err != nil {
		t.Fatalf("RunDLA: %v", err)
	}
	var got struct {
		Boxes [][]float64 `json:"bboxes"`
	}
	if err := json.Unmarshal([]byte(res.Wire()), &got); err != nil {
		t.Fatalf("parse Go wire: %v", err)
	}
	gold := LoadGoldenBoxes(t, filepath.Join("testdata", "dla_real_en_paper.dla.golden.json"))
	// CompareBoxes fails on any per-coordinate diff beyond CmpTolCoord (3.5px).
	CompareBoxes(t, gold, got.Boxes)
}

// TestDlaLetterboxChannelOrder verifies the DLA preprocessing feeds the layout
// model pixels in RGB order (channel 0 = red), matching the Python reference
// deepdoc pipeline. The Python LayoutRecognizer letterbox applies
// cv2.cvtColor(BGR2RGB) before the HWC->CHW transpose, so the YOLOv10 layout
// model is trained and inferred on RGB input. The Go image decoder yields a BGR
// raster (img.ToBGR), therefore the channel swap to RGB must happen inside
// dlaLetterbox.
//
// Regression guard: feeding BGR (channel 0 = blue) instead of RGB silently
// flips the colour channels. Grayscale pages are byte-identical so detection is
// unaffected, but a coloured region (e.g. a figure) sees swapped channels and
// the model's confidence for that box collapses -- the box can then fall under
// the 0.4 encode gate and vanish from the output.
func TestDlaLetterboxChannelOrder(t *testing.T) {
	const (
		blue  = 30
		green = 20
		red   = 10
	)
	// resized is BGR row-major, exactly as produced by
	// img.ToBGR() followed by bilinearResize.
	resized := []byte{blue, green, red}
	blob := dlaLetterbox(resized, 1, 1, 0, 0)

	// CHW layout: offset for channel c at (y,x) is c*W*H + y*W + x.
	at := func(c int) float32 {
		return blob[c*dlaInputSize*dlaInputSize+0*dlaInputSize+0]
	}
	if got := at(0); got != float32(red)/255.0 {
		t.Fatalf("channel 0 (must be RED) = %v, want %v -- RGB order required; Python ref does BGR2RGB", got, float32(red)/255.0)
	}
	if got := at(1); got != float32(green)/255.0 {
		t.Fatalf("channel 1 (must be GREEN) = %v, want %v", got, float32(green)/255.0)
	}
	if got := at(2); got != float32(blue)/255.0 {
		t.Fatalf("channel 2 (must be BLUE) = %v, want %v", got, float32(blue)/255.0)
	}
}
