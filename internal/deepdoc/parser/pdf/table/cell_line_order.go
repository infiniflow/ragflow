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
	"image/color"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// Boxes on distinct lines can overlap by less than half the shorter height.
func distinctCellLines(upper, lower pdf.TextBox) bool {
	height := min(upper.Bottom-upper.Top, lower.Bottom-lower.Top)
	return height > 0 && upper.Bottom-lower.Top < height/2
}

func joinsWrappedHan(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.IsDigit(r) ||
		strings.ContainsRune("，。、；：！？（）【】《》〈〉「」『』〔〕［］“”‘’—…", r)
}

// Only suppress a synthetic space across vertically distinct, horizontally
// overlapping lines. Inspect the raw text so authored whitespace survives.
func wrappedCellSeparator(upper, lower pdf.TextBox) string {
	if !distinctCellLines(upper, lower) ||
		max(upper.X0, lower.X0) >= min(upper.X1, lower.X1) {
		return " "
	}
	left, _ := utf8.DecodeLastRuneInString(upper.Text)
	right, _ := utf8.DecodeRuneInString(lower.Text)
	if (unicode.Is(unicode.Han, left) && joinsWrappedHan(right)) ||
		(unicode.Is(unicode.Han, right) && joinsWrappedHan(left)) {
		return ""
	}
	return " "
}

// Capture incoming order before sortRFirstly sorts every annotated row by X.
func twoLineCellOrders(boxes []pdf.TextBox, crop image.Image) map[[2]int]string {
	pixels, ok := crop.(image.RGBA64Image)
	if !ok {
		return nil
	}
	type pair struct{ first, last, count int }
	pairs := make(map[[2]int]pair)
	for i, b := range boxes {
		key := [2]int{b.R, b.C}
		p := pairs[key]
		if p.count == 0 {
			p.first = i
		}
		p.last, p.count = i, p.count+1
		pairs[key] = p
	}
	orders := make(map[[2]int]string)
	for key, p := range pairs {
		if p.count != 2 {
			continue
		}
		upper, lower := boxes[p.first], boxes[p.last]
		if !upper.HasTableAnnotations || !lower.HasTableAnnotations || upper.R < 0 || upper.C < 0 ||
			upper.H != 0 || lower.H != 0 || upper.SP != 0 || lower.SP != 0 || upper.PageNumber != lower.PageNumber ||
			lower.X0 >= upper.X0 || upper.X0 >= min(upper.X1, lower.X1) {
			continue
		}
		height := min(upper.Bottom-upper.Top, lower.Bottom-lower.Top)
		// Their centres must be on distinct lines, with no room for another
		// line above, below or between them in the model row.
		if !distinctCellLines(upper, lower) ||
			max(upper.Top-upper.RTop, upper.RBott-lower.Bottom, lower.Top-upper.Bottom) >= height {
			continue
		}
		cell := printedCell(pixels, upper, lower, max(1, int(height/2)))
		if cell.Empty() {
			continue
		}
		// Other text boxes can extend into the printed cell from a neighbouring
		// model cell, even when their centres lie outside.
		complete := true
		for i, b := range boxes {
			var conflicts bool
			if i == p.first || i == p.last {
				center := image.Pt(int((b.X0+b.X1)/2), int((b.Top+b.Bottom)/2))
				conflicts = !center.In(cell)
			} else {
				conflicts = max(b.X0, float64(cell.Min.X)) < min(b.X1, float64(cell.Max.X)) &&
					max(b.Top, float64(cell.Min.Y)) < min(b.Bottom, float64(cell.Max.Y))
			}
			if conflicts {
				complete = false
				break
			}
		}
		if complete {
			a, b := strings.TrimSpace(upper.Text), strings.TrimSpace(lower.Text)
			orders[key] = a + wrappedCellSeparator(upper, lower) + b
		}
	}
	return orders
}

// printedCell verifies a single model rectangle in an upright crop. Each axis
// must have exactly two distinct dark rules near the supplied edges.
func printedCell(crop image.RGBA64Image, upper, lower pdf.TextBox, margin int) image.Rectangle {
	model := image.Rectangle{
		Min: image.Pt(int(math.Round(upper.CLeft)), int(math.Round(upper.RTop))),
		Max: image.Pt(int(math.Round(upper.CRight)), int(math.Round(upper.RBott))),
	}
	core := model.Inset(margin)
	if model.Empty() || core.Empty() || !model.In(crop.Bounds()) {
		return image.Rectangle{}
	}
	area := model.Inset(-margin).Intersect(crop.Bounds())
	band := func(lo, hi, start, end, near, far int, vertical bool) (int, int) {
		var rules [2]struct{ first, last int }
		n := 0
		for i := lo; i < hi; i++ {
			j := start
			for ; j < end; j++ {
				x, y := j, i
				if vertical {
					x, y = i, j
				}
				c := crop.RGBA64At(x, y)
				if c.A != 0xffff || max(c.R, c.G, c.B) >= 0x8000 {
					break
				}
			}
			if j < end {
				continue
			}
			if n == 0 || i > rules[n-1].last+1 {
				if n == len(rules) {
					return 0, 0
				}
				rules[n].first = i
				n++
			}
			rules[n-1].last = i
		}
		if n != 2 || rules[0].last > near || rules[1].first < far {
			return 0, 0
		}
		return rules[0].last + 1, rules[1].first
	}
	top, bottom := band(area.Min.Y, area.Max.Y, core.Min.X, core.Max.X, core.Min.Y, core.Max.Y, false)
	if bottom == 0 {
		return image.Rectangle{}
	}
	left, right := band(area.Min.X, area.Max.X, top, bottom, core.Min.X, core.Max.X, true)
	cell := image.Rect(left, top, right, bottom)
	// A faint or dashed divider may not register as a solid rule. Ink in
	// the line gap or outside both text boxes makes the assignment ambiguous.
	y0, y1 := int(math.Floor(upper.Bottom)), int(math.Ceil(lower.Top))
	interior := cell.Inset(1)
	if interior.Empty() || max(y0, y1) < interior.Min.Y || min(y0, y1) >= interior.Max.Y {
		return image.Rectangle{}
	}
	textRect := func(b pdf.TextBox) image.Rectangle {
		return image.Rect(int(math.Floor(b.X0)), int(math.Floor(b.Top)), int(math.Ceil(b.X1)), int(math.Ceil(b.Bottom)))
	}
	a, b := textRect(upper), textRect(lower)
	// Allow for rounding at the raster border.
	const textBoundsTolerancePx = 2
	bounds := cell.Inset(-textBoundsTolerancePx)
	if !a.In(bounds) || !b.In(bounds) {
		return image.Rectangle{}
	}
	white := color.RGBA64{R: 0xffff, G: 0xffff, B: 0xffff, A: 0xffff}
	for y := interior.Min.Y; y < interior.Max.Y; y++ {
		inGap := y >= min(y0, y1) && y <= max(y0, y1)
		for x := interior.Min.X; x < interior.Max.X; x++ {
			p := image.Pt(x, y)
			if (inGap || (!p.In(a) && !p.In(b))) && crop.RGBA64At(x, y) != white {
				return image.Rectangle{}
			}
		}
	}
	if !hasCleanCellFringe(crop, cell) {
		return image.Rectangle{}
	}
	return cell
}

// hasCleanCellFringe allows the uniform antialiasing of straight borders in
// the first interior row and column on each side.
func hasCleanCellFringe(crop image.RGBA64Image, cell image.Rectangle) bool {
	left, right := cell.Min.X, cell.Max.X-1
	top, bottom := cell.Min.Y, cell.Max.Y-1
	topShade, bottomShade := crop.RGBA64At(left+1, top), crop.RGBA64At(left+1, bottom)
	leftShade, rightShade := crop.RGBA64At(left, top+1), crop.RGBA64At(right, top+1)

	const maxChannel = 0xffff
	isOpaqueGray := func(c color.RGBA64) bool {
		return c.A == maxChannel && c.R == c.G && c.R == c.B
	}
	for _, shade := range [...]color.RGBA64{topShade, bottomShade, leftShade, rightShade} {
		if !isOpaqueGray(shade) {
			return false
		}
	}
	for x := left + 1; x < right; x++ {
		if crop.RGBA64At(x, top) != topShade || crop.RGBA64At(x, bottom) != bottomShade {
			return false
		}
	}
	for y := top + 1; y < bottom; y++ {
		if crop.RGBA64At(left, y) != leftShade || crop.RGBA64At(right, y) != rightShade {
			return false
		}
	}

	// At a corner, two black borders darken the same white pixel. Their
	// remaining brightness multiplies, with rounding to the raster's 8-bit channels.
	const rasterGrayStep = 0x101
	matchesCorner := func(x, y int, horizontal, vertical color.RGBA64) bool {
		pixel := crop.RGBA64At(x, y)
		shade := uint32(horizontal.R) * uint32(vertical.R) / maxChannel
		delta := int(pixel.R) - int(shade)
		return isOpaqueGray(pixel) && delta >= -rasterGrayStep && delta <= rasterGrayStep
	}
	return matchesCorner(left, top, topShade, leftShade) &&
		matchesCorner(right, top, topShade, rightShade) &&
		matchesCorner(left, bottom, bottomShade, leftShade) &&
		matchesCorner(right, bottom, bottomShade, rightShade)
}
