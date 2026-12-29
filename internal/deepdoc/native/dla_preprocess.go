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

import "math"

// dlaGeom computes the letterbox geometry: the resize target (newW,newH) and
// the symmetric padding (dw,dh) that centers the resized image in the
// dlaInputSize canvas.
func dlaGeom(img *Image) (newW, newH int, dw, dh float64) {
	r := math.Min(float64(dlaInputSize)/float64(img.H), float64(dlaInputSize)/float64(img.W))
	newW = int(math.Round(float64(img.W) * r))
	newH = int(math.Round(float64(img.H) * r))
	dw = (float64(dlaInputSize) - float64(newW)) / 2.0
	dh = (float64(dlaInputSize) - float64(newH)) / 2.0
	return
}

// dlaLetterbox places the already-resized BGR raster (newH*newW*3, row-major)
// into the dlaInputSize canvas with 114-filled borders and returns the CHW
// float blob (/255) the YOLOv10 layout model consumes.
//
// Channel order MUST be RGB (channel 0 = red). The Go decoder yields a BGR
// raster (img.ToBGR), so we swap BGR->RGB before the HWC->CHW transpose because
// the layout model is trained and inferred on RGB input. Feeding BGR instead
// (channel 0 = blue) silently flips the colour channels and collapses the
// confidence of any box over a coloured region, while leaving grayscale pages
// byte-identical.
func dlaLetterbox(resized []byte, newW, newH int, dw, dh float64) []float32 {
	top := int(math.Round(dh - 0.1))
	left := int(math.Round(dw - 0.1))

	blob := make([]float32, 3*dlaInputSize*dlaInputSize)
	for y := 0; y < dlaInputSize; y++ {
		for x := 0; x < dlaInputSize; x++ {
			var cr, cg, cb float32 = 114, 114, 114
			inY, inX := y-top, x-left
			if inY >= 0 && inY < newH && inX >= 0 && inX < newW {
				o := (inY*newW + inX) * 3
				// resized is BGR; convert BGR->RGB for the model.
				cr = float32(resized[o+2])
				cg = float32(resized[o+1])
				cb = float32(resized[o])
			}
			// CHW; model expects RGB, so channel 0 = red, 2 = blue.
			blob[0*dlaInputSize*dlaInputSize+y*dlaInputSize+x] = cr / 255.0
			blob[1*dlaInputSize*dlaInputSize+y*dlaInputSize+x] = cg / 255.0
			blob[2*dlaInputSize*dlaInputSize+y*dlaInputSize+x] = cb / 255.0
		}
	}
	return blob
}

// dlaScaleFactor builds the [W/newW, H/newH, dw, dh] mapping used by
// dlaPostprocess to map model coords back to source pixels.
func dlaScaleFactor(img *Image, newW, newH int, dw, dh float64) [4]float32 {
	return [4]float32{
		float32(float64(img.W) / float64(newW)),
		float32(float64(img.H) / float64(newH)),
		float32(dw), float32(dh),
	}
}

// dla_preprocess.go — DLA preprocessing.
//
// Decodes via the shared Go image decoder and resizes with the pure-Go
// bilinearResize. This is geometrically faithful to deepdoc's cv2 pipeline but
// NOT bit-exact: the Go decoder and bilinear sampler yield slightly different
// pixels, which propagate into box coordinates (the "pure-Go floor", ~3px on
// the expanded fixtures). This is the only DLA build.

// dlaPreprocess letterboxes the image into the 1024 canvas and returns the CHW
// blob plus the scale factor. See dlaLetterbox / dlaScaleFactor for details.
func dlaPreprocess(img *Image) (blob []float32, scaleFactor [4]float32) {
	newW, newH, dw, dh := dlaGeom(img)
	bgr := img.ToBGR()
	resized := bilinearResize(bgr, img.W, img.H, newW, newH)
	return dlaLetterbox(resized, newW, newH, dw, dh), dlaScaleFactor(img, newW, newH, dw, dh)
}
