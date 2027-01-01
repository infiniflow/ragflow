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

	tbl "ragflow/internal/deepdoc/parser/pdf/table"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	util "ragflow/internal/deepdoc/parser/pdf/util"
	doctype "ragflow/internal/deepdoc/parser/type"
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
	docAnalyzer pdf.DocAnalyzer, scale float64,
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
		item := p.processOneTable(tctx, pageImg, annotated, pg, docAnalyzer, tm, scale)
		if len(item.Cells) > 0 || len(item.Positions) > 0 {
			items = append(items, item)
		}
	}
	return annotated, items, dlaRegions
}

// processOneTable handles DLA+TSR+OCR for a single table region match.
// It mutates `boxes` in place to write back R/C/H/SP annotations. The
// function is page-local and never touches the document-wide ParseResult.
func (p *Parser) processOneTable(ctx context.Context, pageImg image.Image, boxes []pdf.TextBox, pageNum int, docAnalyzer pdf.DocAnalyzer, tm tbl.TableMatch, scale float64) pdf.TableItem {
	tb := docAnalyzer.Table()
	cropped, cropErr := util.CropImageRegion(pageImg, tm.Region)
	if cropErr != nil {
		return pdf.TableItem{}
	}
	origW, origH := cropped.Bounds().Dx(), cropped.Bounds().Dy()
	tsrImg := cropped
	rot := doctype.TableRotation{OrigW: origW, OrigH: origH}
	// Rotation correction uses the page-level OCR component and stays here in
	// the page orchestrator; the builder is OCR-free and only receives the
	// resulting angle as pure geometry metadata for its rotate-back step.
	autoRotate := p.Config.AutoRotateTables != nil && *p.Config.AutoRotateTables
	if autoRotate {
		angle, rotated, _ := tbl.EvaluateTableOrientation(ctx, cropped, docAnalyzer)
		rot.Angle = angle
		tsrImg = rotated
	}
	// Hand the crop origin to TSR so a replay TableBuilder can map page-space
	// TSR cells into this exact crop frame. Production callers
	// (DeepDocTableBuilder) ignore the value and use the cropped image pixels.
	cropOffX := math.Max(0, tm.Region.X0-util.TSRRegionMarginPx)
	cropOffY := math.Max(0, tm.Region.Y0-util.TSRRegionMarginPx)
	tsrCtx := context.WithValue(ctx, cropOffXKey, cropOffX)
	tsrCtx = context.WithValue(tsrCtx, cropOffYKey, cropOffY)
	buildCtx := doctype.WithTableBuildMeta(tsrCtx, pageNum, rot)
	// Only the tail of a table the previous page began may merge its phantom
	// row components: that tail sits at the top of the page with no other text
	// above it. Every other table keeps the grid it has today.
	buildCtx = doctype.WithTableContinuation(buildCtx, tbl.ContinuesFromPreviousPage(pageNum, tm.Region, boxes, tm.BoxIdx, scale))
	// Thread the existing model-call telemetry seam (Parser.trackModelCall)
	// into the OCR-free builder. The builder opens the "TSR" span around
	// detectCells, restoring the observation lost when inferTSR was removed.
	buildCtx = doctype.WithModelCallTracker(buildCtx, func(op string) func() {
		// Use the pre-tracker ctx; trackModelCall only reads the config callback
		// from ctx and must not observe the tracker value it is itself providing.
		return p.trackModelCall(tsrCtx, op)
	})
	return tb.BuildTable(buildCtx, scale, tsrImg, tm, boxes)
}
