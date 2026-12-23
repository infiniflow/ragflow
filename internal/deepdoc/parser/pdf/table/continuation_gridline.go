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

package table

import (
	"image"
	"math"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

const (
	// gridlineDarkLevel is the grey level below which a pixel counts as ink.
	gridlineDarkLevel = 160
	// gridlineDarkFraction is the share of a strip row that must be ink for
	// the strip to count as a visible horizontal rule.
	gridlineDarkFraction = 0.6
	// gridlineStripHalfWidth is the number of pixel rows scanned either side
	// of the shared edge; TSR boxes snap to text, not to the rule itself.
	gridlineStripHalfWidth = 3
	// gridlineMinRunPx is the shortest horizontal run worth testing.
	gridlineMinRunPx = 20
)

// ImageGridlineSeparator builds a hasSeparator predicate for
// MergeContinuationRowComponents that looks for a visible horizontal rule
// between two row components in the rendered table image.
//
// cells must be in the image's own pixel space, which is the space TSR cells
// live in at the table-extraction call site. A row boundary with a rule across
// the shared edge is a real row line, so the components stay apart.
func ImageGridlineSeparator(img image.Image, cells []pdf.TSRCell) func(prev, cur pdf.TSRCell) bool {
	if img == nil {
		return nil
	}
	bounds := img.Bounds()
	gray, ok := toGray(img)
	if !ok {
		return nil
	}
	width := bounds.Dx()
	height := bounds.Dy()
	if width == 0 || height == 0 {
		return nil
	}

	return func(prev, cur pdf.TSRCell) bool {
		edge := (prev.Y1 + cur.Y0) / 2
		y := int(math.Round(edge)) - bounds.Min.Y
		if y < 1 || y >= height-1 {
			return false
		}
		x0 := int(math.Max(0, math.Max(prev.X0, cur.X0)))
		x1 := int(math.Min(float64(width), math.Min(prev.X1, cur.X1)))
		if x1-x0 < gridlineMinRunPx {
			x0 = int(math.Max(0, math.Min(prev.X0, cur.X0)))
			x1 = int(math.Min(float64(width), math.Max(prev.X1, cur.X1)))
			if x1-x0 < gridlineMinRunPx {
				return false
			}
		}
		top := y - gridlineStripHalfWidth
		if top < 0 {
			top = 0
		}
		bottom := y + gridlineStripHalfWidth
		if bottom > height-1 {
			bottom = height - 1
		}
		run := x1 - x0
		for row := top; row <= bottom; row++ {
			dark := 0
			base := row*width + x0
			for col := 0; col < run; col++ {
				if gray[base+col] < gridlineDarkLevel {
					dark++
				}
			}
			if float64(dark)/float64(run) > gridlineDarkFraction {
				return true
			}
		}
		return false
	}
}

// toGray flattens an image to one grey value per pixel in row-major order.
// It reports false for images whose bounds do not describe a usable raster.
func toGray(img image.Image) ([]uint8, bool) {
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return nil, false
	}
	gray := make([]uint8, width*height)
	i := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			// Rec. 601 luma on the 16-bit values RGBA returns.
			lum := (299*int(r) + 587*int(g) + 114*int(b)) / 1000
			gray[i] = uint8(lum >> 8)
			i++
		}
	}
	return gray, true
}
