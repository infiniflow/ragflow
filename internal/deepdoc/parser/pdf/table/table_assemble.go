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
	"context"
	"image"
	"math"
	"strings"

	"go.uber.org/zap"

	"ragflow/internal/common"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/deepdoc/parser/pdf/util"
	doctype "ragflow/internal/deepdoc/parser/type"
)

// tableAssembler holds the vendor-specific steps of table assembly. The shared
// assembleTable routine drives the common algorithm and calls these hooks; the
// OSS and EE builders implement them privately so none leak onto the public
// TableBuilder interface.
type tableAssembler interface {
	detectCells(ctx context.Context, cropped image.Image) ([]pdf.TSRCell, error)
	groupCells(cells []pdf.TSRCell) [][]pdf.TSRCell
	finalizeGrid(grid [][]pdf.TSRCell, boxes []pdf.TextBox) [][]pdf.TSRCell
	attachSpanInfo(item *pdf.TableItem)
	rendersOwnHTML() bool
}

// assembleTable assembles one detected table. It is the single implementation
// behind TableBuilder.BuildTable and folds in the former processOneTable
// orchestration: TSR inference, rotate-back, crop-space box mapping, grid
// construction, header/span derivation, text annotation write-back and span
// attachment. Rotation correction itself stays in the page orchestrator (it
// needs OCR); only the pure-coordinate rotate-back happens here, driven by the
// geometry metadata in ctx.
func assembleTable(ctx context.Context, scale float64, croppedImg image.Image, match pdf.TableMatch, boxes []pdf.TextBox, a tableAssembler) pdf.TableItem {
	pageNum, rot := doctype.TableBuildMetaFrom(ctx)
	cropOffX := math.Max(0, match.Region.X0-util.TSRRegionMarginPx)
	cropOffY := math.Max(0, match.Region.Y0-util.TSRRegionMarginPx)

	cells, tsrErr, acquireErr := detectTableCells(ctx, croppedImg, a)
	if acquireErr != nil {
		reportAssembleFailure(ctx, "TSR failed", pageNum, acquireErr)
		return pdf.TableItem{}
	}
	if tsrErr != nil {
		reportAssembleFailure(ctx, "TSR failed", pageNum, tsrErr)
	}
	boxInCrop := buildTableBoxInCrop(cells, boxes, match, scale, cropOffX, cropOffY, rot, tsrErr)
	cells = mergeContinuationRows(cells, boxInCrop, croppedImg, rot, doctype.TableContinuationFrom(ctx), a)
	positions := tableBoxPositions(boxes, match, pageNum)
	grid, headerRows := buildTableGrid(cells, boxInCrop, croppedImg, rot, a)
	item := buildTableItem(cells, grid, positions, scale, cropOffX, cropOffY, match, headerRows, pageNum)
	writeTableAnnotations(boxes, match.BoxIdx, cells, scale, cropOffX, cropOffY, a.groupCells)
	a.attachSpanInfo(&item)
	return item
}

// mergeContinuationRows folds the phantom "table row" components that a
// cross-page continuation emits once per wrapped text line back onto physical
// rows before the grid is built, so per-box R/C annotations and the item's
// cells see physical rows (issue #18569).
//
// Only a table that continues one from the previous page is touched: the flag
// comes from the page orchestrator, which sets it when the table sits at the
// top of a page after the first with no other text above it. Every other table
// keeps the grid it has today. A rotated crop is skipped entirely, because its
// bands are no longer upright and its rules are not readable, and a builder
// that renders its own HTML keeps its cell stream untouched.
func mergeContinuationRows(cells []pdf.TSRCell, boxInCrop []pdf.TextBox, croppedImg image.Image, rot doctype.TableRotation, continuation bool, a tableAssembler) []pdf.TSRCell {
	if !continuation || len(cells) == 0 || len(boxInCrop) == 0 || a.rendersOwnHTML() {
		return cells
	}
	// The cells are rotated back into the page frame before this point, so a
	// corrected crop no longer carries upright row bands: a quarter turn runs
	// them as vertical strips, and a half turn leaves the rendered rules and
	// the text mirrored, which the separator scan cannot read. The merge needs
	// both the bands and the rule evidence, so a rotated table keeps its TSR
	// components untouched rather than risking a wrong merge.
	if rot.Angle != 0 {
		return cells
	}
	return MergeContinuationRowComponents(cells, boxInCrop, ImageGridlineSeparator(croppedImg, cells))
}

func withInferencePermit(ctx context.Context, fn func()) error {
	if err := doctype.AcquireInference(ctx); err != nil {
		return err
	}
	defer doctype.ReleaseInference()
	var finishModelCall func()
	defer func() {
		if finishModelCall != nil {
			finishModelCall()
		}
	}()
	if tracker := doctype.ModelCallTrackerFrom(ctx); tracker != nil {
		finishModelCall = tracker("TSR")
	}
	fn()
	return nil
}

func detectTableCells(ctx context.Context, croppedImg image.Image, a tableAssembler) ([]pdf.TSRCell, error, error) {
	var cells []pdf.TSRCell
	var detectErr error
	if permitErr := withInferencePermit(ctx, func() {
		cells, detectErr = a.detectCells(ctx, croppedImg)
	}); permitErr != nil {
		return nil, nil, permitErr
	}
	return cells, detectErr, nil
}

func buildTableBoxInCrop(cells []pdf.TSRCell, boxes []pdf.TextBox, match pdf.TableMatch, scale, cropOffX, cropOffY float64, rot doctype.TableRotation, tsrErr error) []pdf.TextBox {
	if tsrErr != nil || len(cells) == 0 {
		return nil
	}
	if rot.Angle != 0 {
		for i := range cells {
			cells[i].X0, cells[i].Y0, cells[i].X1, cells[i].Y1 = util.MapRotatedRectToOriginal(
				cells[i].X0, cells[i].Y0, cells[i].X1, cells[i].Y1, rot.Angle, rot.OrigW, rot.OrigH)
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
	tableBoxes := make([]pdf.TextBox, 0, len(match.BoxIdx))
	for _, idx := range match.BoxIdx {
		b := boxes[idx]
		if b.Bottom*scale-cropOffY < firstCellTop {
			continue
		}
		tableBoxes = append(tableBoxes, b)
	}
	tableBoxes = dedupTableBoxes(tableBoxes)
	boxInCrop := make([]pdf.TextBox, 0, len(tableBoxes))
	for _, b := range tableBoxes {
		cropBox := BoxToCropSpace(b, scale, cropOffX, cropOffY)
		cropBox.IsOCR = b.IsOCR
		boxInCrop = append(boxInCrop, cropBox)
	}
	return boxInCrop
}

// buildTableItem constructs the common TableItem geometry shared by the
// native TSR/VH builder and the generation-based OTSL builder.
func buildTableItem(cells []pdf.TSRCell, grid [][]pdf.TSRCell, positions []pdf.Position,
	scale, cropOffX, cropOffY float64, match pdf.TableMatch, headerRows, page int) pdf.TableItem {
	return pdf.TableItem{
		Cells: cells, Grid: grid, Positions: positions,
		Scale: scale, CropOffX: cropOffX, CropOffY: cropOffY,
		RegionLeft: match.Region.X0 / scale, RegionRight: match.Region.X1 / scale,
		RegionTop: match.Region.Y0 / scale, RegionBottom: match.Region.Y1 / scale,
		HeaderRows: headerRows,
		Page:       page,
	}
}

func tableBoxPositions(boxes []pdf.TextBox, match pdf.TableMatch, pageNum int) []pdf.Position {
	var positions []pdf.Position
	for _, idx := range match.BoxIdx {
		if idx < 0 || idx >= len(boxes) {
			continue
		}
		b := boxes[idx]
		positions = append(positions, pdf.Position{
			PageNumbers: []int{pageNum},
			Left:        b.X0, Right: b.X1, Top: b.Top, Bottom: b.Bottom,
		})
	}
	return positions
}

func buildTableGrid(cells []pdf.TSRCell, boxInCrop []pdf.TextBox, croppedImg image.Image, rot doctype.TableRotation, a tableAssembler) ([][]pdf.TSRCell, int) {
	var grid [][]pdf.TSRCell
	if len(cells) > 0 && len(boxInCrop) > 0 && !a.rendersOwnHTML() {
		annotGrid := a.groupCells(cells)
		if len(annotGrid) > 0 {
			AnnotateBoxesWithGridAndRows(boxInCrop, annotGrid, AnnotationRowBands(cells))
			boxInCrop = dedupSameCellOCRBoxes(boxInCrop)
			cropForRC := croppedImg
			if rot.Angle != 0 {
				cropForRC = nil // rotated text has a different reading direction
			}
			if rcGrid := GroupCropBoxesByRC(boxInCrop, cropForRC); len(rcGrid) > 0 {
				grid = rcGrid
			} else {
				grid = annotGrid
			}
		}
	}
	grid = a.finalizeGrid(grid, boxInCrop)
	grid = DropAllEmptyRows(grid)
	headerRows := 0
	if len(grid) > 0 {
		headerRows = leadingHeaderRows(HeaderSetWithBlockType(grid, boxInCrop))
	}
	return grid, headerRows
}

// reportAssembleFailure logs one page-local table inference failure with the
// same cancel-aware level split as the former page orchestrator used.
func reportAssembleFailure(ctx context.Context, msg string, page int, err error) {
	if ctx.Err() != nil {
		common.Debug(msg, zap.Int("page", page), zap.Error(err))
		return
	}
	common.Warn(msg, zap.Int("page", page), zap.Error(err))
}

// writeTableAnnotations annotates boxes at boxIdx with table cell grid
// information (R/C/H/SP). It is the former exported WriteTableAnnotations,
// now private to the table assembly and taking the assembler's grouping hook.
func writeTableAnnotations(boxes []pdf.TextBox, boxIdx []int, cells []pdf.TSRCell, scale, cropOffX, cropOffY float64, groupCells func([]pdf.TSRCell) [][]pdf.TSRCell) {
	tableCells := make([]pdf.TSRCell, len(cells))
	for k := range cells {
		tableCells[k] = CellAddOffset(cells[k], cropOffX, cropOffY)
	}
	tblBoxes := make([]pdf.TextBox, len(boxIdx))
	for k, idx := range boxIdx {
		b := boxes[idx]
		tblBoxes[k] = pdf.TextBox{
			X0: b.X0 * scale, X1: b.X1 * scale,
			Top: b.Top * scale, Bottom: b.Bottom * scale,
			LayoutType: b.LayoutType,
			Text:       b.Text,
		}
	}
	annotGrid := groupCells(tableCells)
	AnnotateBoxesWithGridAndRows(tblBoxes, annotGrid, AnnotationRowBands(tableCells))
	for k, idx := range boxIdx {
		bp := &tblBoxes[k]
		boxes[idx].HasTableAnnotations = bp.HasTableAnnotations
		boxes[idx].R = bp.R
		boxes[idx].RTop = bp.RTop / scale
		boxes[idx].RBott = bp.RBott / scale
		boxes[idx].H = bp.H
		boxes[idx].HTop = bp.HTop / scale
		boxes[idx].HBott = bp.HBott / scale
		boxes[idx].HLeft = bp.HLeft / scale
		boxes[idx].HRight = bp.HRight / scale
		boxes[idx].C = bp.C
		boxes[idx].CLeft = bp.CLeft / scale
		boxes[idx].CRight = bp.CRight / scale
		boxes[idx].SP = bp.SP
	}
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
func leadingHeaderRows(headers map[int]bool) int {
	rows := 0
	for headers[rows] {
		rows++
	}
	return rows
}
