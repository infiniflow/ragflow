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

package util

import (
	"image"
	"math"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// TextRegion is a single-page preview with hard bounds for glyph correction.
// A zero MaxBottom leaves the bottom edge unconstrained.
type TextRegion struct {
	pdf.Position
	MinTop, MaxBottom float64
}

// CropTextSectionPositions encodes the regions in their planned order.
func CropTextSectionPositions(regions []TextRegion, pages map[int]image.Image, zoom float64) string {
	return encodeCroppedImage(CropTextSectionRaster(regions, pages, zoom, defaultMaxChunkCropPixels))
}

// CropTextSectionRaster keeps the regions separate even if their margins
// touch. Joining them here could reintroduce content excluded by the chunker.
func CropTextSectionRaster(regions []TextRegion, pages map[int]image.Image, zoom float64, maxPixels int64) image.Image {
	if zoom <= 0 || math.IsNaN(zoom) || math.IsInf(zoom, 0) {
		return nil
	}
	plan := &sectionRasterPlan{textPreview: true}
	radius := int(math.Ceil(12 * zoom))
	for _, r := range regions {
		if len(r.PageNumbers) != 1 {
			continue
		}
		page := r.PageNumbers[0]
		img := pages[page]
		if img == nil {
			continue
		}
		b := img.Bounds()
		x0, y0 := max(b.Min.X, int(r.Left*zoom)), max(b.Min.Y, int(r.Top*zoom))
		x1, y1 := int(min(float64(b.Max.X), r.Right*zoom)), int(min(float64(b.Max.Y), r.Bottom*zoom))
		if x1 <= x0 || y1 <= y0 {
			continue
		}
		above, below := min(radius, y0-int(r.MinTop*zoom)), radius
		if r.MaxBottom > 0 {
			below = min(below, int(min(float64(b.Max.Y), r.MaxBottom*zoom))-y1)
		}
		y0 = snapTextBoundary(img, x0, x1, y0, -1, above)
		y1 = snapTextBoundary(img, x0, x1, y1, 1, below)
		plan.addCrop(page, x0, y0, x1, y1, false)
	}
	if !measureSectionRasterPlan(plan, pages) || rasterPlanExceedsLimit(plan, maxPixels) {
		return nil
	}
	return renderSectionRaster(plan, pages)
}

// snapTextBoundary moves a cut outward to a nearby pair of clear rows. It
// leaves safe, out-of-page, and unresolvable boundaries alone.
func snapTextBoundary(img image.Image, x0, x1, y, direction, radius int) int {
	b := img.Bounds()
	x0, x1 = max(x0, b.Min.X), min(x1, b.Max.X)
	if radius <= 0 || x0 >= x1 || y <= b.Min.Y || y >= b.Max.Y {
		return y
	}
	blank := func(row int) bool {
		if row < b.Min.Y || row >= b.Max.Y {
			return true
		}
		for x := x0; x < x1; x++ {
			r, g, blue, a := img.At(x, row).RGBA()
			// Composite transparency over the white PDF page background.
			if r+65535-a < 245*257 || g+65535-a < 245*257 || blue+65535-a < 245*257 {
				return false
			}
		}
		return true
	}
	if blank(y-1) || blank(y) {
		return y
	}
	for distance := 1; distance <= radius; distance++ {
		candidate := y + direction*distance
		if candidate == b.Min.Y || candidate == b.Max.Y || blank(candidate-1) && blank(candidate) {
			return candidate
		}
	}
	return y
}
