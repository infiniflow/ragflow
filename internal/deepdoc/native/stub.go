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

//go:build cgo && !ee

package native

import (
	"sort"
	"strings"
)

func dlaPostprocess(out []float32, sf [4]float32) DLAResult {
	const scoreThr = 0.08
	type cand struct {
		nmsBox
		cls int
	}
	cands := make([]cand, 0, dlaMaxBoxes)
	for i := 0; i < dlaMaxBoxes; i++ {
		base := i * 6
		score := out[base+4]
		if score <= scoreThr {
			continue
		}
		// Truncate toward zero, matching deepdoc LayoutRecognizer4YOLOv10.postprocess
		// (boxes[:, -1].astype(int)). The prior int(x+0.5) rounding shifted
		// class-channel values in [2.5, 2.999] from class 2 to class 3.
		cls := int(out[base+5])
		cands = append(cands, cand{
			nmsBox: nmsBox{
				X0:    (out[base+0] - sf[2]) * sf[0],
				Y0:    (out[base+1] - sf[3]) * sf[1],
				X1:    (out[base+2] - sf[2]) * sf[0],
				Y1:    (out[base+3] - sf[3]) * sf[1],
				Score: score,
			},
			cls: cls,
		})
	}

	// The layout model (layout.onnx and layout.ort are the SAME graph — the .ort
	// is just the FlatBuffer-serialized form, with no NMS op baked in) does NOT
	// run NMS in its graph: output0 is a set of raw top-k candidate boxes
	// (xyxy, score, class). Apply per-class NMS(iou=0.45, plusOne=true) on top
	// of these candidates before handing boxes to the caller — that post-NMS
	// output is the wire contract the caller consumes. This is the single NMS
	// applied — there is no second NMS downstream (native_analyzer maps the
	// boxes through as-is).
	res := DLAResult{}
	// Per-class NMS(0.45, plusOne=true).
	byCls := map[int][]int{}
	for i, c := range cands {
		byCls[c.cls] = append(byCls[c.cls], i)
	}
	keep := map[int]bool{}
	for _, idxs := range byCls {
		bs := make([]nmsBox, len(idxs))
		for k, i := range idxs {
			bs[k] = cands[i].nmsBox
		}
		for _, k := range nms(bs, 0.45, true) {
			keep[idxs[k]] = true
		}
	}
	for i, c := range cands {
		if !keep[i] {
			continue
		}
		res.Boxes = append(res.Boxes, DLABox{
			X0: round2(c.nmsBox.X0), Y0: round2(c.nmsBox.Y0),
			X1: round2(c.nmsBox.X1), Y1: round2(c.nmsBox.Y1),
			Score: round4(c.nmsBox.Score), Class: c.cls,
		})
	}
	// Re-map class ids through the OSS label->Go index map.
	mapped := res.Boxes[:0]
	for _, b := range res.Boxes {
		// Guard the raw YOLO class index before the slice lookup: the model
		// output column is the integer class id, but an out-of-range or
		// negative value would panic on yoloDlaLabels[b.Class] and take the
		// server process down. Drop the box instead, mirroring the bestCls
		// bounds guard in tsr.go.
		if b.Class < 0 || b.Class >= len(yoloDlaLabels) {
			continue
		}
		label := yoloDlaLabels[b.Class]
		goCls, ok := dlaClassMap[strings.ToLower(label)]
		if !ok {
			continue
		}
		b.Class = goCls
		mapped = append(mapped, b)
	}
	res.Boxes = mapped

	// Deterministic ordering: dlaPostprocess iterates a class->index map, whose
	// iteration order is unspecified in Go. Sort so identical detections always
	// serialize identically (e.g. for stable Wire() across runs / session reuse).
	sort.Slice(res.Boxes, func(i, j int) bool {
		a, b := res.Boxes[i], res.Boxes[j]
		if a.Class != b.Class {
			return a.Class < b.Class
		}
		if a.X0 != b.X0 {
			return a.X0 < b.X0
		}
		if a.Y0 != b.Y0 {
			return a.Y0 < b.Y0
		}
		if a.X1 != b.X1 {
			return a.X1 < b.X1
		}
		if a.Y1 != b.Y1 {
			return a.Y1 < b.Y1
		}
		return a.Score < b.Score
	})
	return res
}
