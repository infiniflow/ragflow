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

package pdf

import (
	"fmt"
	"image"
	"math"
	"sync"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/deepdoc/parser/pdf/util"
)

// Keep the client within the native detector's image bounds, including
// when the configured analyzer is remote.
func fitsInference(w, h float64) bool {
	return w >= 1 && h >= 1 && w <= 16384 && h <= 16384 && w*h <= 100_000_000
}

type pageWindow struct{ core, clip image.Rectangle }

// tileOwnsBox reports whether a whole-page PDF-point box belongs to this
// tile's core, so words detected twice in the overlap band are kept once.
func tileOwnsBox(b pdf.TextBox, tile pageWindow) bool {
	center := image.Pt(int((b.X0+b.X1)*pdf.DlaScale/2), int((b.Top+b.Bottom)*pdf.DlaScale/2))
	return center.In(tile.core)
}

func pageWindows(w, h int) ([]pageWindow, error) {
	const stride = 1920
	if w <= 0 || h <= 0 || w > stride*96 || h > stride*96 || ((w+stride-1)/stride)*((h+stride-1)/stride) > 96 {
		return nil, fmt.Errorf("page %dx%d exceeds OCR window budget", w, h)
	}
	var out []pageWindow
	bounds := image.Rect(0, 0, w, h)
	for y := 0; y < h; y += stride {
		for x := 0; x < w; x += stride {
			core := image.Rect(x, y, x+stride, y+stride).Intersect(bounds)
			out = append(out, pageWindow{core, core.Inset(-64).Intersect(bounds)})
		}
	}
	return out, nil
}

type pageSizer interface {
	PageSize(int) (float64, float64, error)
}

type regionRenderer interface {
	RenderRegion(int, float64, image.Rectangle) (*image.RGBA, error)
}

func oversized(engine pdf.PDFEngine, pg int) (float64, float64, bool) {
	if s, ok := engine.(pageSizer); ok {
		w, h, err := s.PageSize(pg)
		if err == nil && w > 0 && h > 0 {
			return w, h, !fitsInference(math.Round(w*pdf.DlaScale), math.Round(h*pdf.DlaScale))
		}
	}
	return 0, 0, false
}

type pageIssue struct {
	once sync.Once
	err  error
}

func (i *pageIssue) Record(err error) {
	if err != nil {
		i.once.Do(func() { i.err = err })
	}
}

// Bound full-page work in figure, vision and chunk-preview renderers.
const (
	MaxCropPixels = 40_000_000
	MaxCropEdge   = 12_000
)

// CropLargePage renders only the referenced rectangles for oversized pages.
// Only (nil, nil) permits full-page rendering. Never return a partial figure.
func CropLargePage(engine pdf.PDFEngine, positions []pdf.Position, text []util.TextRegion) (image.Image, error) {
	renderer, ok := engine.(regionRenderer)
	if !ok {
		return nil, nil
	}
	plan, crops, err := planLargePage(engine, positions, text)
	if err != nil || len(plan) == 0 {
		return nil, err
	}
	var local []pdf.Position
	pages := make(map[int]image.Image, len(plan))
	for i, r := range plan {
		im, err := renderer.RenderRegion(r.page, 72*r.scale, r.clip)
		if err != nil {
			return nil, fmt.Errorf("render PDF region on page %d: %w", r.page+1, err)
		}
		if im == nil || im.Bounds().Empty() {
			return nil, fmt.Errorf("empty PDF region on page %d", r.page+1)
		}
		pages[i] = im
		if text != nil {
			crops[i].Page = i
			crops[i].Body = crops[i].Body.Sub(r.clip.Min)
			crops[i].Window = im.Bounds()
		} else {
			local = append(local, pdf.Position{PageNumbers: []int{i}, Right: float64(im.Bounds().Dx()), Bottom: float64(im.Bounds().Dy())})
		}
	}
	var raster image.Image
	if text != nil {
		raster = util.CropTextSectionRaster(crops, pages, MaxCropPixels)
	} else {
		raster = util.CropMediaSectionRaster(local, pages, 1)
	}
	if raster == nil {
		return nil, fmt.Errorf("cannot assemble PDF crop within raster limits")
	}
	return raster, nil
}

type regionRender struct {
	page                 int
	width, height, scale float64
	clip                 image.Rectangle
}

func needsRegionRender(engine pdf.PDFEngine, positions []pdf.Position) bool {
	for _, pos := range positions {
		for _, pn := range pos.PageNumbers {
			w, h, _ := oversized(engine, pn)
			width, height := math.Ceil(w*pdf.DlaScale), math.Ceil(h*pdf.DlaScale)
			if width > MaxCropEdge || height > MaxCropEdge || width*height > MaxCropPixels {
				return true
			}
		}
	}
	return false
}

func planLargePage(engine pdf.PDFEngine, positions []pdf.Position, text []util.TextRegion) ([]regionRender, []util.TextCrop, error) {
	if text != nil {
		positions = make([]pdf.Position, len(text))
		for i, r := range text {
			if len(r.PageNumbers) != 1 {
				return nil, nil, fmt.Errorf("text region must span one page")
			}
			positions[i] = r.Position
		}
	}
	if !needsRegionRender(engine, positions) {
		return nil, nil, nil
	}
	var plan []regionRender
	for _, pos := range positions {
		for _, pn := range pos.PageNumbers {
			if len(plan) >= 32 {
				return nil, nil, fmt.Errorf("PDF crop exceeds 32 regions")
			}
			w, h, _ := oversized(engine, pn)
			x0, y0 := max(0., pos.Left), max(0., pos.Top)
			x1, y1 := min(w, pos.Right), min(h, pos.Bottom)
			if !(x1 > x0 && y1 > y0) {
				return nil, nil, fmt.Errorf("invalid PDF crop on page %d", pn+1)
			}
			height := y1 - y0
			if text != nil {
				height += 2 * util.TextBoundaryRadius
			}
			scale := min(float64(pdf.DlaScale), 4096/max(x1-x0, height))
			r := regionRender{page: pn, width: w, height: h, scale: scale}
			if text == nil {
				r.clip = image.Rect(int(x0*scale), int(y0*scale), int(math.Ceil(x1*scale)), int(math.Ceil(y1*scale)))
			}
			plan = append(plan, r)
		}
	}

	return fitRenderBudget(plan, text)
}

// Reserve correction rows and stitch gaps before rendering any region.
func fitRenderBudget(plan []regionRender, text []util.TextRegion) ([]regionRender, []util.TextCrop, error) {
	const budget = 16_000_000
	crops := make([]util.TextCrop, len(text))
	factor := 1.0
	for {
		pixels := 0
		for i := range plan {
			r := &plan[i]
			if text != nil {
				r.scale *= factor
				bounds := image.Rect(0, 0, int(math.Round(r.width*r.scale)), int(math.Round(r.height*r.scale)))
				crops[i] = text[i].PixelCrop(r.scale, bounds)
				r.clip = crops[i].Window
			}
			if r.clip.Empty() || r.clip.Dx() > 4098 || r.clip.Dy() > 4098 {
				return nil, nil, fmt.Errorf("invalid PDF crop size on page %d", r.page+1)
			}
			pixels += r.clip.Dx() * r.clip.Dy()
		}
		canvas := util.TextCanvasPixels(crops)
		if pixels <= budget && canvas <= MaxCropPixels {
			return plan, crops, nil
		}
		if text == nil {
			return nil, nil, fmt.Errorf("PDF crop exceeds 16 million pixels")
		}
		// Shrink by at least one percent so pixel rounding cannot stall the fit.
		ratio := min(float64(budget)/float64(pixels), float64(MaxCropPixels)/float64(canvas))
		factor = min(0.99, math.Sqrt(ratio))
	}
}
