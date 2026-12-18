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
	"context"
	"fmt"
	"image"
	"math"
	"sync"

	lyt "ragflow/internal/deepdoc/parser/pdf/layout"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/deepdoc/parser/pdf/util"
)

// Keep the client within the native detector's image bounds, including
// when the configured analyzer is remote.
func fitsInference(w, h float64) bool {
	return w >= 1 && h >= 1 && w <= 16384 && h <= 16384 && w*h <= 100_000_000
}

type pageWindow struct{ core, clip image.Rectangle }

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

type issueKey struct{}
type pageIssue struct {
	once sync.Once
	err  error
}

func (i *pageIssue) record(err error) {
	if err != nil {
		i.once.Do(func() { i.err = err })
	}
}

// Use a small layout overview and recognize each full-resolution region
// independently. Core ownership avoids repeating words in the overlap.
func (p *Parser) oversizedPage(ctx context.Context, engine pdf.PDFEngine, doc pdf.DocAnalyzer, tb pdf.TableBuilder, res pageResult, issue *pageIssue) pageResult {
	pg, chars := res.PageNumber, res.Chars
	w, h := res.PageWidth, res.PageHeight
	zoom := 4096 / math.Max(w, h)
	if len(chars) > 0 && !res.IsScanNoise && !util.IsGarbledPage(chars) {
		res.Boxes = lyt.CharsToBoxes(chars, pg, p.Config.SortByTop)
	} else {
		tiles, err := pageWindows(int(math.Round(w*pdf.DlaScale)), int(math.Round(h*pdf.DlaScale)))
		renderer, ok := engine.(regionRenderer)
		if err != nil {
			res.Issue = err
			return res
		}
		if !ok || doc == nil || !doc.Health() {
			res.Issue = fmt.Errorf("regional OCR unavailable")
			return res
		}
		for _, tile := range tiles {
			if err := ctx.Err(); err != nil {
				res.Err = err
				return res
			}
			im, err := renderer.RenderRegion(pg, pdf.DlaDPI, tile.clip)
			if err != nil {
				issue.record(fmt.Errorf("render %v: %w", tile.clip, err))
				continue
			}
			boxes := p.ocrDetectAndRecognize(ctx, im, doc, pg, "region", pdf.DlaScale)
			dx, dy := float64(tile.clip.Min.X)/pdf.DlaScale, float64(tile.clip.Min.Y)/pdf.DlaScale
			for _, b := range boxes {
				b.X0 += dx
				b.X1 += dx
				b.Top += dy
				b.Bottom += dy
				center := image.Pt(int((b.X0+b.X1)*pdf.DlaScale/2), int((b.Top+b.Bottom)*pdf.DlaScale/2))
				if !center.In(tile.core) {
					continue
				}
				b.IsOCR = true
				res.Boxes = append(res.Boxes, b)
				res.OCRUsed = true
			}
		}
	}
	if err := ctx.Err(); err != nil {
		res.Err = err
		return res
	}
	overview, err := engine.RenderPageImage(pg, zoom*72)
	if err != nil {
		issue.record(err)
	} else if overview != nil {
		res.Boxes, res.Tables, res.DLARegions = p.enrichOnePageWithDeepDoc(ctx, overview, res.Boxes, pg, nil, doc, tb, zoom)
	}
	res.Issue = issue.err
	return res
}

// Bound full-page work in figure, vision and chunk-preview renderers.
const (
	MaxCropPixels = 40_000_000
	MaxCropEdge   = 12_000
)

// CropLargePage renders only the referenced rectangles for oversized pages.
// Only (nil, nil) permits full-page rendering. Never return a partial figure.
func CropLargePage(engine pdf.PDFEngine, positions []pdf.Position, text bool) (image.Image, error) {
	renderer, ok := engine.(regionRenderer)
	if !ok {
		return nil, nil
	}
	large := false
	for _, pos := range positions {
		for _, pn := range pos.PageNumbers {
			w, h, _ := oversized(engine, pn)
			width, height := math.Ceil(w*pdf.DlaScale), math.Ceil(h*pdf.DlaScale)
			if width > MaxCropEdge || height > MaxCropEdge || width*height > MaxCropPixels {
				large = true
				break
			}
		}
	}
	if !large {
		return nil, nil
	}
	var local []pdf.Position
	pages := map[int]image.Image{}
	pad := 0.
	if text {
		pad = 120
	}
	budget := 16_000_000
	for _, pos := range positions {
		for _, pn := range pos.PageNumbers {
			w, h, _ := oversized(engine, pn)
			x0, y0 := max(0., pos.Left), max(0., pos.Top-pad)
			x1, y1 := min(w, pos.Right), min(h, pos.Bottom+pad)
			if !(x1 > x0 && y1 > y0) {
				return nil, fmt.Errorf("invalid PDF crop on page %d", pn+1)
			}
			scale := min(float64(pdf.DlaScale), 4096/max(x1-x0, y1-y0))
			clip := image.Rect(int(x0*scale), int(y0*scale), int(math.Ceil(x1*scale)), int(math.Ceil(y1*scale)))
			if clip.Empty() || clip.Dx() > 4098 || clip.Dy() > 4098 {
				return nil, fmt.Errorf("invalid PDF crop size on page %d", pn+1)
			}
			if len(pages) >= 32 {
				return nil, fmt.Errorf("PDF crop exceeds 32 regions")
			}
			budget -= clip.Dx() * clip.Dy()
			if budget < 0 {
				return nil, fmt.Errorf("PDF crop exceeds 16 million pixels")
			}
			im, err := renderer.RenderRegion(pn, 72*scale, clip)
			if err != nil {
				return nil, fmt.Errorf("render PDF region on page %d: %w", pn+1, err)
			}
			if im == nil || im.Bounds().Empty() {
				return nil, fmt.Errorf("empty PDF region on page %d", pn+1)
			}
			k := len(pages)
			pages[k] = im
			local = append(local, pdf.Position{PageNumbers: []int{k}, Right: float64(im.Bounds().Dx()), Bottom: float64(im.Bounds().Dy())})
		}
	}
	raster := util.CropMediaSectionRaster(local, pages, 1)
	if raster == nil {
		return nil, fmt.Errorf("cannot assemble PDF crop within raster limits")
	}
	return raster, nil
}
