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
	"image"
	"math"
	"strings"

	tbl "ragflow/internal/deepdoc/parser/pdf/table"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	util "ragflow/internal/deepdoc/parser/pdf/util"
)

// pageNumCtxKey / tableIdxCtxKey let a replay DocAnalyzer recover which page
// and which per-page table a DLA/TSR call refers to. The production DeepDoc
// analyzer ignores them; they matter only for replay tests, where the
// DocAnalyzer interface cannot otherwise carry page context (pages are
// processed concurrently and TSR receives a cropped image with no page
// identifier).
type replayCtxKey int

const (
	pageNumCtxKey replayCtxKey = iota
	tableIdxCtxKey
	// cropOffXKey / cropOffYKey carry the crop origin (image pixels) of the
	// table region that processOneTable hands to TSR. A replay TableBuilder
	// reads them to map page-space TSR cells into the exact crop space Go
	// uses, so cells and boxInCrop share one coordinate frame.
	cropOffXKey
	cropOffYKey
	// ocrBoxIdxCtxKey carries the index of the OCR detect box that a
	// per-crop OCRRecognize call belongs to (stamped by ocrDetectAndRecognize
	// before recognition). The Phase 3 replay analyzer reads it to return the
	// pre-dumped recognized text for that box instead of running OCR.
	ocrBoxIdxCtxKey
)

// enrichOnePageWithDeepDoc runs DLA+TSR for a single page and returns
// worker-local artifacts. Boxes may be empty (image-only pages); the
// function still runs DLA/TSR if pageImg is available so a page can
// contribute tables and debug payloads even when no embedded text exists.
//
// Parameters:
//   - pageImg: the page bitmap DLA/TSR run against (rendered at the DLA
//     DPI); also the source image for table cropping.
//   - pageBoxes: line/word-level []pdf.TextBox (NOT per-rune) from
//     processPageBoxes, in PDF-point space. DLA/TSR annotations are
//     written back onto a shallow copy of this slice (see Returns).
//   - pg: page number (0-based), stamped onto tables and debug payloads.
//   - renderErr: non-nil short-circuits to (pageBoxes, nil, nil, nil).
//   - docAnalyzer: the DLA/OCR/Tensor backend used for region inference
//     and TSR.
//   - tb: table builder used to group TSR cells into a grid.
//   - scale: the points-to-pixels multiplier of pageImg. DLA returns
//     region coordinates in image-pixel space while box coordinates are in
//     PDF-point space, so scale bridges the two when matching tables and
//     writing annotations. Typically pdf.DlaScale (base render) or
//     retryDPI/72 (retry-zoom render) so annotation stays consistent with
//     the image that produced it.
//
// Returns:
//   - annotated: page boxes after DLA/TSR annotation write-back (LayoutType,
//     LayoutNo, R/C/H/SP fields), plus image geometry.
//   - tables:    table candidates detected on this page.
//   - dlaRegions: page-local DLA regions payload.
func (p *Parser) enrichOnePageWithDeepDoc(ctx context.Context,
	pageImg image.Image, pageBoxes []pdf.TextBox, pg int, renderErr error,
	docAnalyzer pdf.DocAnalyzer, tb pdf.TableBuilder, scale float64,
) (annotated []pdf.TextBox, tables []pdf.TableItem,
	dlaRegions []pdf.DLAPageRegions,
) {
	if docAnalyzer == nil || !docAnalyzer.Health() || renderErr != nil || pageImg == nil {
		return pageBoxes, nil, nil
	}
	// Stamp the page number before DLA so a replay analyzer can map the call
	// back to the correct DLA page. The production analyzer ignores it.
	ctx = context.WithValue(ctx, pageNumCtxKey, pg)
	regions, err := p.inferDLA(ctx, docAnalyzer, pageImg)
	if err != nil {
		reportPageInferenceFailure(ctx, "DLA failed", pg, err)
		return pageBoxes, nil, nil
	}
	dlaRegions = []pdf.DLAPageRegions{{Page: pg, Regions: regions}}

	// Copy page boxes so DLA annotation can append synthetic figure boxes
	// without mutating the caller's slice. The annotated copy is what the
	// caller should use downstream for layout/text-merge.
	annotated = append([]pdf.TextBox(nil), pageBoxes...)
	annotated = tbl.AnnotateBoxLayouts(annotated, regions, scale, float64(pageImg.Bounds().Dy()))
	for i := range annotated {
		annotated[i].PageNumber = pg
		annotated[i].HasPageNumber = true
	}

	tableMatches := tbl.MatchTableRegions(annotated, regions, scale)
	var items []pdf.TableItem
	for i, tm := range tableMatches {
		// Stamp the per-page table index so a replay analyzer can map a
		// TSR call back to the correct intermediate table.
		tctx := context.WithValue(ctx, tableIdxCtxKey, i)
		item := p.processOneTable(tctx, pageImg, annotated, pg, docAnalyzer, tb, tm, scale)
		if len(item.Cells) > 0 || len(item.Positions) > 0 {
			items = append(items, item)
		}
	}
	return annotated, items, dlaRegions
}

// processOneTable handles DLA+TSR+OCR for a single table region match.
// It mutates `boxes` in place to write back R/C/H/SP annotations. The
// function is page-local and never touches the document-wide ParseResult.
func (p *Parser) processOneTable(ctx context.Context, pageImg image.Image, boxes []pdf.TextBox, pageNum int, docAnalyzer pdf.DocAnalyzer, tb pdf.TableBuilder, tm tbl.TableMatch, scale float64) pdf.TableItem {
	cropped, cropErr := util.CropImageRegion(pageImg, tm.Region)
	if cropErr != nil {
		return pdf.TableItem{}
	}
	cropOffX := math.Max(0, tm.Region.X0-util.TSRRegionMarginPx)
	cropOffY := math.Max(0, tm.Region.Y0-util.TSRRegionMarginPx)
	autoRotate := p.Config.AutoRotateTables != nil && *p.Config.AutoRotateTables
	bestAngle := 0
	origW, origH := cropped.Bounds().Dx(), cropped.Bounds().Dy()
	tsrImg := cropped
	if autoRotate {
		angle, rotated, _ := tbl.EvaluateTableOrientation(ctx, cropped, docAnalyzer)
		bestAngle = angle
		tsrImg = rotated
	}
	// Hand the crop origin to TSR so a replay TableBuilder can map page-space
	// TSR cells into this exact crop frame. Production callers
	// (DeepDocTableBuilder) ignore the value and use the cropped image pixels.
	tsrCtx := context.WithValue(ctx, cropOffXKey, cropOffX)
	tsrCtx = context.WithValue(tsrCtx, cropOffYKey, cropOffY)
	cells, tsrErr := p.inferTSR(tsrCtx, tb, tsrImg)
	if tsrErr != nil {
		reportPageInferenceFailure(tsrCtx, "TSR failed", pageNum, tsrErr)
	}
	var boxInCrop []pdf.TextBox
	if tsrErr == nil && len(cells) > 0 {
		if bestAngle != 0 {
			for i := range cells {
				cells[i].X0, cells[i].Y0, cells[i].X1, cells[i].Y1 = util.MapRotatedRectToOriginal(
					cells[i].X0, cells[i].Y0, cells[i].X1, cells[i].Y1, bestAngle, origW, origH)
			}
		}
		firstCellTop := 1e9
		for _, c := range cells {
			if c.Y0 >= 0 && c.Y0 < firstCellTop {
				firstCellTop = c.Y0
			}
		}
		if firstCellTop == 1e9 {
			firstCellTop = cells[0].Y0
		}
		// Preserve each text box until its cell has been assigned. Paragraph
		// merging here would join adjacent table rows before their R/C labels
		// exist. GroupBoxesByRC joins text within the assigned cell below.
		tableBoxes := make([]pdf.TextBox, 0, len(tm.BoxIdx))
		for _, idx := range tm.BoxIdx {
			b := boxes[idx]
			if b.Bottom*scale-cropOffY < firstCellTop {
				continue
			}
			tableBoxes = append(tableBoxes, b)
		}
		tableBoxes = dedupTableBoxes(tableBoxes)
		boxInCrop = make([]pdf.TextBox, 0, len(tableBoxes))
		for _, b := range tableBoxes {
			cropBox := tbl.BoxToCropSpace(b, scale, cropOffX, cropOffY)
			cropBox.IsOCR = b.IsOCR
			boxInCrop = append(boxInCrop, cropBox)
		}
	}
	var positions []pdf.Position
	for _, idx := range tm.BoxIdx {
		b := boxes[idx]
		positions = append(positions, pdf.Position{
			PageNumbers: []int{pageNum},
			Left:        b.X0, Right: b.X1, Top: b.Top, Bottom: b.Bottom,
		})
	}
	var grid [][]pdf.TSRCell
	// A builder that renders its own HTML from assembled cells (the EE V/H
	// builder) needs no OSS cross-product grid or R/C annotation. Skip the
	// grid path for it so item.Grid stays nil and its grid-free cell stream
	// is preserved. OSS builders do not implement RendersOwnHTML, so their
	// behavior is unchanged.
	type htmlRenderingBuilder interface{ RendersOwnHTML() bool }
	renderOwn := false
	if vh, ok := tb.(htmlRenderingBuilder); ok {
		renderOwn = vh.RendersOwnHTML()
	}
	if len(cells) > 0 && len(boxInCrop) > 0 && !renderOwn {
		// Merge phantom row components from a cross-page continuation before
		// the grid is built, so per-box R/C annotations see physical rows
		// (issue #18569).
		var separator func(prev, cur pdf.TSRCell) bool
		if bestAngle == 0 {
			separator = tbl.ImageGridlineSeparator(tsrImg, cells)
		}
		cells = tbl.MergeContinuationRowComponents(cells, boxInCrop, separator)
		// Cross-product grid (de-duplicated structure lines) is used ONLY to
		// derive per-box R/C annotations.
		annotGrid := tb.GroupCells(cells)
		if len(annotGrid) > 0 {
			// Derive R/C/H/SP in crop space. R uses the raw TSR row bands,
			// not the span-extended grid rows, so a rowspan header does not
			// pull the next physical row into its origin row.
			tbl.AnnotateBoxesWithGridAndRows(boxInCrop, annotGrid, tbl.AnnotationRowBands(cells))
			boxInCrop = dedupSameCellOCRBoxes(boxInCrop)
			// Rebuild the grid from the derived per-char R/C labels — rows
			// are produced only for R values that carry boxes. Fall back to
			// the cross-product grid when no box carries annotations.
			if bestAngle != 0 {
				cropped = nil // Rotated text has a different reading direction.
			}
			if rcGrid := tbl.GroupCropBoxesByRC(boxInCrop, cropped); len(rcGrid) > 0 {
				grid = rcGrid
			} else {
				grid = annotGrid
			}
		}
	}
	// Let the active builder finalize the grid (e.g. fold in a deferred OCR
	// overlay). The DeepDoc builder is the identity function, so OSS keeps its
	// current behavior unchanged.
	grid = tb.FinalizeGrid(grid, boxInCrop)
	// An empty leading row must not hide the real header row from the merge
	// guard. ConstructTable applies the same cleanup before rendering, so
	// normalizing here also keeps HeaderRows aligned with the rendered grid.
	grid = tbl.DropAllEmptyRows(grid)
	headerRows := 0
	if len(grid) > 0 {
		headerRows = leadingHeaderRows(tbl.HeaderSetWithBlockType(grid, boxInCrop))
	}
	item := pdf.TableItem{
		Cells: cells, Grid: grid, Positions: positions,
		Scale: scale, CropOffX: cropOffX, CropOffY: cropOffY,
		RegionLeft: tm.Region.X0 / scale, RegionRight: tm.Region.X1 / scale,
		RegionTop: tm.Region.Y0 / scale, RegionBottom: tm.Region.Y1 / scale,
		HeaderRows: headerRows,
		Page:       pageNum,
	}
	tbl.WriteTableAnnotations(boxes, tm.BoxIdx, cells, scale, cropOffX, cropOffY, tb)
	// Let the active builder attach builder-specific span geometry onto the
	// assembled item. The DeepDoc builder is a no-op, so OSS keeps its current
	// behavior unchanged.
	tb.AttachSpanInfo(&item)
	return item
}

// dedupTableBoxes drops fully contained text fragments. Partial overlaps are
// preserved because the boxes may belong to different cells.
func dedupTableBoxes(boxes []pdf.TextBox) []pdf.TextBox {
	keep := make([]bool, len(boxes))
	for i := range boxes {
		keep[i] = strings.TrimSpace(boxes[i].Text) != ""
	}
	for i := 0; i < len(boxes); i++ {
		if !keep[i] {
			continue
		}
		at := strings.TrimSpace(boxes[i].Text)
		for j := 0; j < len(boxes); j++ {
			if i == j || !keep[j] {
				continue
			}
			bt := strings.TrimSpace(boxes[j].Text)
			if bt == "" || !strings.Contains(at, bt) {
				continue
			}
			outer, inner := boxes[i], boxes[j]
			if inner.X0 < outer.X0 || inner.X1 > outer.X1 {
				continue
			}
			if inner.Top >= outer.Top && inner.Bottom <= outer.Bottom {
				keep[j] = false
			}
		}
	}
	out := make([]pdf.TextBox, 0, len(boxes))
	for i := range boxes {
		if keep[i] {
			out = append(out, boxes[i])
		}
	}
	return out
}

// dedupSameCellOCRBoxes removes overlapping copies of the same OCR text after
// cell assignment, comparing original boxes rather than accumulated cell text.
func dedupSameCellOCRBoxes(boxes []pdf.TextBox) []pdf.TextBox {
	out := boxes[:0]
	for _, b := range boxes {
		duplicate := false
		if b.IsOCR && b.RBott > b.RTop {
			for _, kept := range out {
				if !kept.IsOCR || kept.RBott <= kept.RTop || b.R != kept.R || b.C != kept.C ||
					strings.TrimSpace(b.Text) != strings.TrimSpace(kept.Text) {
					continue
				}
				width := math.Min(b.X1-b.X0, kept.X1-kept.X0)
				height := math.Min(b.Bottom-b.Top, kept.Bottom-kept.Top)
				overlapX := math.Min(b.X1, kept.X1) - math.Max(b.X0, kept.X0)
				overlapY := math.Min(b.Bottom, kept.Bottom) - math.Max(b.Top, kept.Top)
				if width > 0 && height > 0 && overlapX >= width*0.6 && overlapY >= height*0.6 {
					duplicate = true
					break
				}
			}
		}
		if !duplicate {
			out = append(out, b)
		}
	}
	return out
}

// leadingHeaderRows counts the leading consecutive rows flagged as headers.
// HeaderSetWithBlockType may flag a non-leading row; only the leading run is
// the table's header block, matching ToTableData's semantics.
func leadingHeaderRows(headers map[int]bool) int {
	rows := 0
	for headers[rows] {
		rows++
	}
	return rows
}
