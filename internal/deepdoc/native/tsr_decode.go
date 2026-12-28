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

// tsr_decode.go — TSR preprocessing.
//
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
