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

package imageparser

import (
	"context"
	"image"
	"image/color"
	"testing"

	doctype "ragflow/internal/deepdoc/parser/type"
)

// scalingImagePageParser emulates the docker /parse/page handler: it converts
// the incoming pixel-space figure box into PDF-point space by dividing by the
// request's Zoom — exactly what ParsePageFromRender does with its zoom arg.
// This makes the test falsifiable on the Zoom value, not just on a field read.
type scalingImagePageParser struct {
	zoomUsed float64
	// pixelBox is the figure box in the original image's pixel space.
	pixelBox [4]float64 // x0,y0,x1,y1
}

func (f *scalingImagePageParser) ParsePage(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
	f.zoomUsed = in.Zoom
	z := in.Zoom
	if z == 0 {
		z = 1
	}
	return doctype.PageParseResult{
		PageNumber: 0,
		PageHeight: 100 / z,
		PageWidth:  100 / z,
		Boxes: []doctype.TextBox{{
			Text:       "figure",
			LayoutType: doctype.LayoutTypeFigure,
			X0:         f.pixelBox[0] / z,
			Top:        f.pixelBox[1] / z,
			X1:         f.pixelBox[2] / z,
			Bottom:     f.pixelBox[3] / z,
		}},
	}, nil
}

// TestParseViaPageServiceUsesDlaScale is the RED test for the remote image
// coordinate bug: the /parse/page request must carry the DLA render scale,
// not 1. With Zoom=1 the docker side returns pixel-space boxes that the
// ragflow side then multiplies by DlaScale again, cropping tables/figures at
// 3x the correct position. This is a real assertion on the emitted contract.
func TestParseViaPageServiceUsesDlaScale(t *testing.T) {
	fp := &fakeImagePageParser{res: doctype.PageParseResult{
		PageNumber: 0, PageHeight: 100, PageWidth: 100,
		Boxes: []doctype.TextBox{{Text: "hi", Top: 1, Bottom: 2}},
	}}
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))
	if _, err := ParseViaPageService(context.Background(), img, fp); err != nil {
		t.Fatalf("ParseViaPageService: %v", err)
	}
	if fp.gotReq.Zoom != doctype.DlaScale {
		t.Fatalf("request Zoom = %v, want %v (DLA render scale); Zoom=1 makes docker emit pixel-space boxes that get scaled 3x again on crop",
			fp.gotReq.Zoom, doctype.DlaScale)
	}
}

// TestParseViaPageServiceFigureCropMatchesLocalScale is the cross-layer
// consistency test. It feeds the SAME figure geometry through the remote page
// path (with a fake that emulates docker's zoom-based coordinate conversion)
// and asserts the resulting crop has the same pixel dimensions as the local
// path's cropSection(×DlaScale). With the bug (Zoom=1) the remote box stays in
// pixel space and the crop lands 3x off / is clamped to the image edge.
func TestParseViaPageServiceFigureCropMatchesLocalScale(t *testing.T) {
	// A 100x60 image with a figure occupying pixel rect (10,10)-(60,50).
	img := image.NewRGBA(image.Rect(0, 0, 100, 60))
	for y := 0; y < 60; y++ {
		for x := 0; x < 100; x++ {
			img.Set(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	pixelBox := [4]float64{10, 10, 60, 50}
	wantW := int(pixelBox[2] - pixelBox[0]) // 50px, the true figure width
	wantH := int(pixelBox[3] - pixelBox[1]) // 40px

	fp := &scalingImagePageParser{pixelBox: pixelBox}
	blocks, err := ParseViaPageService(context.Background(), img, fp)
	if err != nil {
		t.Fatalf("ParseViaPageService: %v", err)
	}
	if fp.zoomUsed != doctype.DlaScale {
		t.Fatalf("docker-emulating fake saw Zoom=%v, want %v", fp.zoomUsed, doctype.DlaScale)
	}
	var crop image.Image
	for _, b := range blocks {
		if b.Kind == BlockImage {
			crop = b.Image
			break
		}
	}
	if crop == nil {
		t.Fatalf("blocks = %+v, want one figure image block", blocks)
	}
	gotW, gotH := crop.Bounds().Dx(), crop.Bounds().Dy()
	if gotW != wantW || gotH != wantH {
		t.Fatalf("figure crop = %dx%d, want %dx%d (pixel-space box must be converted by DlaScale before cropSection multiplies it back)",
			gotW, gotH, wantW, wantH)
	}
}
