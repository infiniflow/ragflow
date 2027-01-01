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
	// Parts restricts a non-rectangular region to its visible rectangles.
	Parts []pdf.Position
}

// TextBoundaryRadius is the maximum vertical search distance in PDF points.
const TextBoundaryRadius = 12

// TextCrop separates the requested pixels from the extra rows the renderer
// needs to find a complete line. Each region can have a different scale.
type TextCrop struct {
	Page            int
	Body, Window    image.Rectangle
	atTop, atBottom bool
	parts           []image.Rectangle // relative to Body.Min, including on locally rendered pages
}

// TextCanvasPixels bounds the stitched image even if line correction uses
// every row in every render window.
func TextCanvasPixels(crops []TextCrop) int64 {
	width, height := 0, max(0, len(crops)-1)*sectionRasterGap
	for _, c := range crops {
		width = max(width, c.Window.Dx())
		height += c.Window.Dy()
	}
	return int64(width) * int64(height)
}

func pixelRect(r pdf.Position, scale float64, bounds image.Rectangle) image.Rectangle {
	return image.Rectangle{
		Min: image.Pt(int(r.Left*scale), int(r.Top*scale)),
		Max: image.Pt(int(min(float64(bounds.Max.X), r.Right*scale)), int(min(float64(bounds.Max.Y), r.Bottom*scale))),
	}.Intersect(bounds)
}

// PixelCrop limits the search to 12 PDF points and the neighboring content.
func (r TextRegion) PixelCrop(scale float64, bounds image.Rectangle) TextCrop {
	if len(r.PageNumbers) != 1 {
		return TextCrop{}
	}
	body := pixelRect(r.Position, scale, bounds)
	if body.Empty() {
		return TextCrop{}
	}
	window := body
	radius := int(math.Ceil(TextBoundaryRadius * scale))
	// Neighbor limits can suppress expansion but must preserve the body.
	window.Min.Y = max(bounds.Min.Y, int(min(float64(body.Min.Y), r.MinTop*scale)), body.Min.Y-radius)
	window.Max.Y = min(bounds.Max.Y, body.Max.Y+radius)
	if r.MaxBottom > 0 {
		window.Max.Y = max(body.Max.Y, int(min(float64(window.Max.Y), r.MaxBottom*scale)))
	}
	crop := TextCrop{
		Page: r.PageNumbers[0], Body: body, Window: window,
		atTop: window.Min.Y == bounds.Min.Y, atBottom: window.Max.Y == bounds.Max.Y,
	}
	for _, part := range r.Parts {
		rect := pixelRect(part, scale, bounds)
		if part.Top == r.Top {
			rect.Min.Y = window.Min.Y
		}
		if part.Bottom == r.Bottom {
			rect.Max.Y = window.Max.Y
		}
		crop.parts = append(crop.parts, rect.Sub(body.Min))
	}
	return crop
}

// CropTextSectionPositions encodes the regions in their planned order.
func CropTextSectionPositions(regions []TextRegion, pages map[int]image.Image, zoom float64) string {
	if zoom <= 0 || math.IsNaN(zoom) || math.IsInf(zoom, 0) {
		return ""
	}
	crops := make([]TextCrop, 0, len(regions))
	for _, r := range regions {
		if len(r.PageNumbers) != 1 {
			continue
		}
		if img := pages[r.PageNumbers[0]]; img != nil {
			crops = append(crops, r.PixelCrop(zoom, img.Bounds()))
		}
	}
	return encodeCroppedImage(CropTextSectionRaster(crops, pages, defaultMaxChunkCropPixels))
}

// CropTextSectionRaster keeps the regions separate even if their margins
// touch. Joining them here could reintroduce content excluded by the chunker.
func CropTextSectionRaster(crops []TextCrop, pages map[int]image.Image, maxPixels int64) image.Image {
	plan := &sectionRasterPlan{textPreview: true}
	for _, c := range crops {
		img := pages[c.Page]
		if img == nil || c.Body.Empty() {
			continue
		}
		b := c.Body
		y0 := snapTextBoundary(img, b.Min.X, b.Max.X, b.Min.Y, -1, b.Min.Y-c.Window.Min.Y, c.atTop)
		y1 := snapTextBoundary(img, b.Min.X, b.Max.X, b.Max.Y, 1, c.Window.Max.Y-b.Max.Y, c.atBottom)
		segment := plan.addCrop(c.Page, b.Min.X, y0, b.Max.X, y1, false)
		for _, part := range c.parts {
			segment.parts = append(segment.parts, part.Add(b.Min))
		}
	}
	if !measureSectionRasterPlan(plan, pages) || rasterPlanExceedsLimit(plan, maxPixels) {
		return nil
	}
	return renderSectionRaster(plan, pages)
}

// snapTextBoundary moves a cut outward to a nearby pair of clear rows. It
// leaves safe, out-of-page, and unresolvable boundaries alone.
func snapTextBoundary(img image.Image, x0, x1, y, direction, radius int, pageEdge bool) int {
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
		if candidate == b.Min.Y || candidate == b.Max.Y {
			// A local render can end in the middle of the same line.
			if pageEdge {
				return candidate
			}
			return y
		}
		if blank(candidate-1) && blank(candidate) {
			return candidate
		}
	}
	return y
}
