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

package component

import (
	"context"
	"fmt"
	"image"
	"math"

	deepdocpdf "ragflow/internal/deepdoc/parser/pdf"
	"ragflow/internal/deepdoc/parser/pdf/util"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
	"ragflow/internal/parser/parser"
)

// One engine per parser invocation. Sequential reading needs only the last
// page between figures. Pages of a multi-page figure remain pinned until cropped.
type pdfFigureCropper struct {
	engine deepdoctype.PDFEngine
	pages  *util.PageCache
}

func (c *pdfFigureCropper) close() {
	if c.engine != nil {
		c.engine.Close()
	}
}

func (c *pdfFigureCropper) crop(ctx context.Context, source []byte, positions []deepdoctype.Position) ([]byte, error) {
	if c.pages == nil {
		c.pages = util.NewPageCache(1)
		var err error
		c.engine, err = deepdocpdf.NewEngine(source)
		if err != nil {
			return nil, fmt.Errorf("PDF figure rendering unavailable: %w", err)
		}
	}
	if c.engine == nil {
		return nil, fmt.Errorf("PDF engine unavailable")
	}
	release, err := parser.AcquireImageMedia(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	if raster, err := deepdocpdf.CropLargePage(c.engine, positions, false); err != nil {
		return nil, err
	} else if raster != nil {
		return util.EncodePNG(raster)
	}
	pages := pdfCropPages(c.engine, positions)
	if len(pages) == 0 {
		return nil, fmt.Errorf("invalid page or raster limit exceeded")
	}
	render := func(pn int) (image.Image, bool) {
		img, err := deepdocpdf.RenderPageToImage(c.engine, pn)
		return img, err == nil && img != nil
	}
	images := make(map[int]image.Image, len(pages))
	for pn := range pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		img, ok := c.pages.Acquire(render, pn)
		if !ok {
			return nil, fmt.Errorf("could not render page %d", pn+1)
		}
		defer c.pages.Release(pn)
		images[pn] = img
	}
	crop := util.CropMediaSectionRaster(positions, images, deepdoctype.DlaScale)
	if crop == nil {
		return nil, fmt.Errorf("invalid or oversized crop")
	}
	return util.EncodePNG(crop)
}

type pdfPageSizer interface {
	PageSize(pageNum int) (float64, float64, error)
}

var _ pdfPageSizer = (*deepdocpdf.PDFOxideEngine)(nil)

// pdfCropPages validates the combined raster size before rendering any page.
func pdfCropPages(engine deepdoctype.PDFEngine, positions []deepdoctype.Position) map[int]struct{} {
	pageNums := make(map[int]struct{}, len(positions))
	for _, pos := range positions {
		for _, pn := range pos.PageNumbers {
			pageNums[pn] = struct{}{}
		}
	}
	sizer, ok := engine.(pdfPageSizer)
	if !ok {
		return nil
	}
	var totalPixels int64
	for pageNum := range pageNums {
		widthPoints, heightPoints, err := sizer.PageSize(pageNum)
		if err != nil {
			return nil
		}
		widthPixels := math.Ceil(widthPoints * deepdoctype.DlaScale)
		heightPixels := math.Ceil(heightPoints * deepdoctype.DlaScale)
		if math.IsNaN(widthPixels) || math.IsInf(widthPixels, 0) ||
			math.IsNaN(heightPixels) || math.IsInf(heightPixels, 0) ||
			widthPixels <= 0 || heightPixels <= 0 ||
			widthPixels > deepdocpdf.MaxCropEdge || heightPixels > deepdocpdf.MaxCropEdge ||
			widthPixels*heightPixels > float64(deepdocpdf.MaxCropPixels) {
			return nil
		}
		pagePixels := int64(widthPixels * heightPixels)
		if pagePixels > deepdocpdf.MaxCropPixels-totalPixels {
			return nil
		}
		totalPixels += pagePixels
	}
	return pageNums
}

// pdfSourcePositions skips resolved images and page-only coordinates.
func pdfSourcePositions(item map[string]any) ([]deepdoctype.Position, bool) {
	if item["media_omitted"] == true || mediaRefPresent(item["media_ref"]) {
		return nil, false
	}
	if img, _ := item["image"].(string); img != "" {
		return nil, false
	}
	matrix, ok := parser.ExtractPDFPositions(item)
	if !ok {
		return nil, false
	}
	positions := util.PositionsFromMatrix(matrix)
	regions := positions[:0]
	for _, pos := range positions {
		if pos.Right > pos.Left && pos.Bottom > pos.Top {
			regions = append(regions, pos)
		}
	}
	return regions, len(regions) > 0
}
