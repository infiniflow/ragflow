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
	"sort"
	"strings"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/deepdoc/parser/pdf/util"
	doctype "ragflow/internal/deepdoc/parser/type"
)

// StructureGrid is a table's structure as a grid-predicting model gives it.
// Edges are in pixels: rows+1 values from top to bottom, columns+1 from left to
// right. Every place of the grid belongs to exactly one cell.
type StructureGrid struct {
	RowEdges, ColEdges []float64
	Cells              []StructureCell
}

// StructureCell is one cell of a StructureGrid. A span is 1 when not merged.
type StructureCell struct {
	Row, Col, RowSpan, ColSpan int
}

// gridClient reads the structure of a cropped table image.
type gridClient interface {
	TableGrid(ctx context.Context, img image.Image) (StructureGrid, error)
}

// LynxTSRTableBuilder builds tables from LynxTSR's grid. The grid is complete:
// it keeps empty rows and columns, and none of its rows needs the orphan
// cleanup that repairs the detection model's false ones.
//
// Rotation-corrected tables go to the fallback builder.
type LynxTSRTableBuilder struct {
	client   gridClient
	fallback pdf.TableBuilder
}

// NewLynxTSRTableBuilder creates the builder. fallback handles the tables whose
// page orientation was corrected.
func NewLynxTSRTableBuilder(client gridClient, fallback pdf.TableBuilder) *LynxTSRTableBuilder {
	return &LynxTSRTableBuilder{client: client, fallback: fallback}
}

// BuildTable assembles one detected table.
func (b *LynxTSRTableBuilder) BuildTable(ctx context.Context, scale float64, croppedImg image.Image, match pdf.TableMatch, boxes []pdf.TextBox) pdf.TableItem {
	if _, rot := doctype.TableBuildMetaFrom(ctx); rot.Angle != 0 {
		return b.fallback.BuildTable(ctx, scale, croppedImg, match, boxes)
	}
	return assembleTable(ctx, scale, croppedImg, match, boxes, &lynxTSRAssembler{client: b.client, region: match.Region})
}

// lynxTSRMarginPx is what is left of the crop's margin around the table. The
// crop shows more of the page, and a caption or a note inside the picture would
// be read as a row.
const lynxTSRMarginPx = 4

// lynxTSRAssembler assembles one table and holds its grid between the steps.
type lynxTSRAssembler struct {
	client gridClient
	region pdf.DLARegion
	found  StructureGrid
	cells  []pdf.TSRCell
	grid   [][]pdf.TSRCell
}

func (a *lynxTSRAssembler) detectCells(ctx context.Context, cropped image.Image) ([]pdf.TSRCell, error) {
	if a.client == nil {
		return nil, nil
	}
	inner := a.tableInCrop(cropped.Bounds())
	found, err := a.client.TableGrid(ctx, util.FastCrop(cropped, inner.Min.X, inner.Min.Y, inner.Max.X, inner.Max.Y))
	if err != nil {
		return nil, err
	}
	for i := range found.RowEdges {
		found.RowEdges[i] += float64(inner.Min.Y - cropped.Bounds().Min.Y)
	}
	for i := range found.ColEdges {
		found.ColEdges[i] += float64(inner.Min.X - cropped.Bounds().Min.X)
	}
	a.found = found
	a.cells = found.structureCells()
	return a.cells, nil
}

// tableInCrop is the table's own area inside the crop.
func (a *lynxTSRAssembler) tableInCrop(crop image.Rectangle) image.Rectangle {
	offX := math.Max(0, a.region.X0-util.TSRRegionMarginPx)
	offY := math.Max(0, a.region.Y0-util.TSRRegionMarginPx)
	inner := image.Rect(
		int(a.region.X0-offX)-lynxTSRMarginPx, int(a.region.Y0-offY)-lynxTSRMarginPx,
		int(math.Ceil(a.region.X1-offX))+lynxTSRMarginPx, int(math.Ceil(a.region.Y1-offY))+lynxTSRMarginPx,
	).Add(crop.Min).Intersect(crop)
	if inner.Empty() {
		return crop
	}
	return inner
}

// groupCells lays the structure cells out as rows x columns. It is called with
// the detected cells in crop space and again in page space, in the same order.
func (a *lynxTSRAssembler) groupCells(cells []pdf.TSRCell) [][]pdf.TSRCell {
	var rows, cols, spans []pdf.TSRCell
	for _, c := range cells {
		switch c.Label {
		case labelRow:
			rows = append(rows, c)
		case labelColumn:
			cols = append(cols, c)
		case labelSpan:
			spans = append(spans, c)
		}
	}
	headers := a.found.headerRows()
	grid := make([][]pdf.TSRCell, len(rows))
	for r := range rows {
		grid[r] = make([]pdf.TSRCell, len(cols))
		for c := range cols {
			grid[r][c] = pdf.TSRCell{X0: cols[c].X0, Y0: rows[r].Y0, X1: cols[c].X1, Y1: rows[r].Y1}
			if r < headers {
				grid[r][c].Label = labelHeader
			}
		}
	}
	at := 0
	for _, c := range a.found.Cells {
		if c.RowSpan*c.ColSpan > 1 && at < len(spans) {
			cell := spans[at]
			cell.RowSpan, cell.ColSpan = c.RowSpan, c.ColSpan
			if c.Row < headers {
				cell.Label = labelSpanHeader
			}
			grid[c.Row][c.Col] = cell
			at++
		}
	}
	return grid
}

// finalizeGrid fills the grid with text. A text box belongs to the cell that
// holds its centre.
func (a *lynxTSRAssembler) finalizeGrid(_ [][]pdf.TSRCell, boxes []pdf.TextBox) [][]pdf.TSRCell {
	if len(a.found.Cells) == 0 {
		return nil
	}
	a.grid = a.groupCells(a.cells)
	owner := make([][]StructureCell, len(a.grid))
	for r := range owner {
		owner[r] = make([]StructureCell, len(a.grid[r]))
	}
	for _, c := range a.found.Cells {
		for r := c.Row; r < c.Row+c.RowSpan; r++ {
			for k := c.Col; k < c.Col+c.ColSpan; k++ {
				owner[r][k] = c
			}
		}
	}
	inCell := map[StructureCell][]pdf.TextBox{}
	for _, b := range boxes {
		if strings.TrimSpace(b.Text) == "" {
			continue
		}
		c := owner[intervalOf(a.found.RowEdges, (b.Top+b.Bottom)/2)][intervalOf(a.found.ColEdges, (b.X0+b.X1)/2)]
		inCell[c] = append(inCell[c], b)
	}
	for c, in := range inCell {
		a.grid[c.Row][c.Col].Text = textOfCell(in)
	}
	return a.grid
}

// attachSpanInfo hands over the complete grid and its header rows. The shared
// steps before it drop the rows that hold no text, and count without them.
func (a *lynxTSRAssembler) attachSpanInfo(item *pdf.TableItem) {
	if len(a.grid) > 0 {
		item.Grid = a.grid
		item.KeepGrid = true
		item.HeaderRows = a.found.headerRows()
	}
}

func (a *lynxTSRAssembler) rendersOwnHTML() bool { return false }

// intervalOf finds the interval between two edges that holds v. A value outside
// all of them belongs to the first or the last one.
func intervalOf(edges []float64, v float64) int {
	inner := edges[1 : len(edges)-1]
	return sort.Search(len(inner), func(i int) bool { return inner[i] > v })
}

// textOfCell joins the text of one cell: lines from top to bottom, and the
// boxes of a line from left to right.
func textOfCell(boxes []pdf.TextBox) string {
	sort.SliceStable(boxes, func(i, j int) bool { return boxes[i].Top+boxes[i].Bottom < boxes[j].Top+boxes[j].Bottom })
	var out strings.Builder
	var last *pdf.TextBox
	for from := 0; from < len(boxes); {
		to := from + 1
		for to < len(boxes) && !distinctCellLines(boxes[from], boxes[to]) {
			to++
		}
		line := boxes[from:to]
		sort.SliceStable(line, func(i, j int) bool { return line[i].X0 < line[j].X0 })
		for i := range line {
			if last != nil {
				out.WriteString(wrappedCellSeparator(*last, line[i]))
			}
			out.WriteString(strings.TrimSpace(line[i].Text))
			last = &line[i]
		}
		from = to
	}
	return out.String()
}

// The structure labels of the shared table steps.
const (
	labelRow    = "table row"
	labelColumn = "table column"
	labelHeader = "table column header"
	labelSpan   = "table spanning cell"
	// labelSpanHeader is a merged cell of the header: the shared steps look for
	// "spanning" in a label and for "header" at its end.
	labelSpanHeader = "table spanning header"
)

// structureCells gives the grid as labelled boxes, the form every table model's
// answer takes in the shared steps.
func (g StructureGrid) structureCells() []pdf.TSRCell {
	rows, cols := len(g.RowEdges)-1, len(g.ColEdges)-1
	if rows < 1 || cols < 1 {
		return nil
	}
	box := func(label string, r0, c0, r1, c1 int) pdf.TSRCell {
		return pdf.TSRCell{X0: g.ColEdges[c0], Y0: g.RowEdges[r0], X1: g.ColEdges[c1], Y1: g.RowEdges[r1], Label: label, Score: 1}
	}
	var out []pdf.TSRCell
	for r := range rows {
		out = append(out, box(labelRow, r, 0, r+1, cols))
	}
	for c := range cols {
		out = append(out, box(labelColumn, 0, c, rows, c+1))
	}
	for _, c := range g.Cells {
		if c.RowSpan*c.ColSpan > 1 {
			out = append(out, box(labelSpan, c.Row, c.Col, c.Row+c.RowSpan, c.Col+c.ColSpan))
		}
	}
	if h := g.headerRows(); h > 0 {
		header := box(labelHeader, 0, 0, h, cols)
		header.Score = 0.5 // where a row and the header compete for a place, the row stays
		out = append(out, header)
	}
	return out
}

// headerRows tells the header from the merged cells, as LynxTSR does not
// predict it. The top row is a header. A header cell merged over several rows
// brings in every row it covers, and one merged over several columns the row
// under it, which names those columns. A header longer than half of the table
// is not believed.
func (g StructureGrid) headerRows() int {
	rows := len(g.RowEdges) - 1
	header, reached := 0, 1
	for reached > header {
		header = reached
		for _, c := range g.Cells {
			if c.Row >= header {
				continue
			}
			under := 1
			if c.ColSpan > 1 {
				under = 2
			}
			reached = max(reached, c.Row+c.RowSpan, c.Row+under)
		}
	}
	if header*2 <= rows {
		return header
	}
	if rows < 2 {
		return 0
	}
	for _, c := range g.Cells {
		if c.Row == 0 && c.RowSpan > 1 {
			return 0
		}
	}
	return 1
}
