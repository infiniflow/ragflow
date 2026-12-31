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
	"errors"
	"image"
	"slices"
	"strings"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/deepdoc/parser/pdf/util"
	doctype "ragflow/internal/deepdoc/parser/type"
)

var _ pdf.TableBuilder = (*LynxTSRTableBuilder)(nil)

// fakeGrid answers with a fixed grid and keeps the picture it was given.
type fakeGrid struct {
	grid StructureGrid
	err  error
	seen image.Rectangle
}

func (f *fakeGrid) TableGrid(_ context.Context, img image.Image) (StructureGrid, error) {
	f.seen = img.Bounds()
	return f.grid, f.err
}

// buildLynxTable runs a table of 300 x 200 pixels, at (100, 80) on its page and
// at 2 pixels a point, through the builder to HTML. Text boxes are given in
// pixels of the table itself.
func buildLynxTable(t *testing.T, client gridClient, texts []pdf.TextBox) (string, pdf.TableItem) {
	t.Helper()
	const x, y, w, h, scale = 100, 80, 300, 200, 2
	page := image.NewRGBA(image.Rect(0, 0, 600, 500))
	match := pdf.TableMatch{Region: pdf.DLARegion{X0: x, Y0: y, X1: x + w, Y1: y + h, Label: "table"}}
	crop, err := util.CropImageRegion(page, match.Region)
	if err != nil {
		t.Fatal(err)
	}
	boxes := make([]pdf.TextBox, len(texts))
	for i, b := range texts {
		b.X0, b.X1, b.Top, b.Bottom = (b.X0+x)/scale, (b.X1+x)/scale, (b.Top+y)/scale, (b.Bottom+y)/scale
		b.LayoutType = pdf.LayoutTypeTable
		boxes[i] = b
		match.BoxIdx = append(match.BoxIdx, i)
	}
	item := NewLynxTSRTableBuilder(client, nil).BuildTable(context.Background(), scale, crop, match, boxes)
	cells := CellSliceToPageSpace(item.Cells, item.CropOffX, item.CropOffY, item.Scale)
	return ConstructTable(cells, boxes, "", &item), item
}

// lynxGrid is a grid over the picture the model sees: the table and a margin of
// lynxTSRMarginPx on each side.
func lynxGrid(rows, cols []float64, merged ...StructureCell) StructureGrid {
	g := StructureGrid{}
	for _, v := range rows {
		g.RowEdges = append(g.RowEdges, v+lynxTSRMarginPx)
	}
	for _, v := range cols {
		g.ColEdges = append(g.ColEdges, v+lynxTSRMarginPx)
	}
	taken := map[[2]int]bool{}
	for _, c := range merged {
		for r := c.Row; r < c.Row+c.RowSpan; r++ {
			for k := c.Col; k < c.Col+c.ColSpan; k++ {
				taken[[2]int{r, k}] = true
			}
		}
	}
	g.Cells = append(g.Cells, merged...)
	for r := range len(rows) - 1 {
		for k := range len(cols) - 1 {
			if !taken[[2]int{r, k}] {
				g.Cells = append(g.Cells, StructureCell{r, k, 1, 1})
			}
		}
	}
	return g
}

func textAt(x0, top float64, text string) pdf.TextBox {
	return pdf.TextBox{X0: x0, X1: x0 + 30, Top: top, Bottom: top + 12, Text: text}
}

func compactHTML(s string) string {
	return strings.NewReplacer("\n", "", " >", ">", "  ", " ").Replace(s)
}

func TestLynxTSRTableBuilderSeesOnlyTheTable(t *testing.T) {
	client := &fakeGrid{grid: lynxGrid([]float64{0, 100, 200}, []float64{0, 300})}
	buildLynxTable(t, client, []pdf.TextBox{textAt(10, 10, "a")})
	// The crop has 30 pixels of the page on each side, and a caption or a note
	// in them would be read as a row.
	if w, h := client.seen.Dx(), client.seen.Dy(); w != 300+2*lynxTSRMarginPx || h != 200+2*lynxTSRMarginPx {
		t.Fatalf("the model was given %d x %d pixels, want the table with %d on each side", w, h, lynxTSRMarginPx)
	}
}

func TestLynxTSRTableBuilderKeepsEmptyRowsAndColumns(t *testing.T) {
	client := &fakeGrid{grid: lynxGrid([]float64{0, 40, 80, 120, 160, 200}, []float64{0, 60, 120, 180, 240, 300})}
	html, item := buildLynxTable(t, client, []pdf.TextBox{textAt(5, 5, "name"), textAt(65, 5, "mark"), textAt(5, 85, "alone")})
	if got := strings.Count(html, "<tr>"); got != 5 {
		t.Errorf("%d rows, want all 5: %s", got, html)
	}
	if got := strings.Count(html, "<td") + strings.Count(html, "<th"); got != 25 {
		t.Errorf("%d cells, want all 25: %s", got, html)
	}
	// "alone" is the only text of its row. The orphan cleanup would move it.
	if item.Grid[2][0].Text != "alone" {
		t.Errorf("row 2 holds %q, want its own text", item.Grid[2][0].Text)
	}
}

func TestLynxTSRTableBuilderMergedCells(t *testing.T) {
	client := &fakeGrid{grid: lynxGrid([]float64{0, 50, 100, 150, 200}, []float64{0, 100, 200, 300},
		StructureCell{0, 0, 2, 1}, StructureCell{0, 1, 1, 2})}
	html, item := buildLynxTable(t, client, []pdf.TextBox{
		textAt(10, 40, "item"), textAt(185, 10, "price"), textAt(110, 60, "low"), textAt(210, 60, "high"),
		textAt(50, 110, "b"), textAt(10, 110, "a"), textAt(10, 130, "c"), // out of order, on two lines
		textAt(110, 110, "1"), textAt(210, 110, "2"),
	})
	html = compactHTML(html)
	for _, want := range []string{`rowspan=2>item<`, `colspan=2>price<`, `<th>low<`, `<th>high<`, `<td>a b c<`} {
		if !strings.Contains(strings.ReplaceAll(html, `"`, ""), want) {
			t.Errorf("no %q in %s", want, html)
		}
	}
	if item.HeaderRows != 2 {
		t.Errorf("%d header rows, want 2: the merged header cells reach into the second row", item.HeaderRows)
	}
}

// The count must fit the complete grid, whose first row holds no text here: the
// join over two pages reads and removes that many rows.
func TestLynxTSRTableBuilderCountsEmptyHeaderRows(t *testing.T) {
	client := &fakeGrid{grid: lynxGrid([]float64{0, 50, 100, 150, 200}, []float64{0, 100, 200, 300},
		StructureCell{0, 0, 2, 1}, StructureCell{0, 1, 1, 2})}
	_, item := buildLynxTable(t, client, []pdf.TextBox{textAt(110, 60, "low"), textAt(210, 60, "high"), textAt(10, 110, "a"), textAt(10, 160, "b")})
	if len(item.Grid) != 4 || item.HeaderRows != 2 {
		t.Errorf("%d rows with %d header rows, want 4 with 2", len(item.Grid), item.HeaderRows)
	}
}

// The columns of the two rows differ in width, as on two joined pages. Judged by
// its box, the merged cell would also reach over the third column.
func TestConstructTableUsesTheRecordedSpans(t *testing.T) {
	item := pdf.TableItem{KeepGrid: true, Grid: [][]pdf.TSRCell{
		{{X0: 0, X1: 200, Y1: 20, Text: "both", Label: labelSpan, ColSpan: 2, RowSpan: 1}, {X0: 100, X1: 200, Y1: 20}, {X0: 200, X1: 230, Y1: 20, Text: "tail"}},
		{{X0: 0, X1: 80, Y0: 20, Y1: 40, Text: "a"}, {X0: 80, X1: 160, Y0: 20, Y1: 40, Text: "b"}, {X0: 160, X1: 230, Y0: 20, Y1: 40, Text: "c"}},
	}}
	html := compactHTML(strings.ReplaceAll(ConstructTable(nil, nil, "", &item), `"`, ""))
	if !strings.Contains(html, "colspan=2>both<") || strings.Count(html, "tail") != 1 {
		t.Errorf("want one cell over two columns, and its neighbour's text once: %s", html)
	}
}

func TestLynxTSRTableBuilderModelFailure(t *testing.T) {
	html, item := buildLynxTable(t, &fakeGrid{err: errors.New("no model")}, []pdf.TextBox{textAt(10, 10, "a")})
	if len(item.Cells) != 0 || item.KeepGrid {
		t.Errorf("a failed model left a grid: %+v", item)
	}
	if len(item.Positions) == 0 {
		t.Error("the table's place on the page is lost")
	}
	_ = html
}

type countingBuilder struct{ calls int }

func (c *countingBuilder) BuildTable(context.Context, float64, image.Image, pdf.TableMatch, []pdf.TextBox) pdf.TableItem {
	c.calls++
	return pdf.TableItem{}
}

func TestLynxTSRTableBuilderLeavesRotatedTables(t *testing.T) {
	client, fallback := &fakeGrid{}, &countingBuilder{}
	ctx := doctype.WithTableBuildMeta(context.Background(), 0, doctype.TableRotation{Angle: 90, OrigW: 10, OrigH: 10})
	NewLynxTSRTableBuilder(client, fallback).BuildTable(ctx, 1, image.NewRGBA(image.Rect(0, 0, 10, 10)), pdf.TableMatch{}, nil)
	if fallback.calls != 1 || !client.seen.Empty() {
		t.Errorf("fallback called %d times, model given %v", fallback.calls, client.seen)
	}
}

func TestStructureGridHeaderRows(t *testing.T) {
	five := []float64{0, 1, 2, 3, 4, 5}
	for _, c := range []struct {
		name string
		grid StructureGrid
		want int
	}{
		{"no merged cell", lynxGrid(five, five), 1},
		{"a cell over two rows", lynxGrid(five, five, StructureCell{0, 0, 2, 1}), 2},
		{"a cell over two columns names the row under it", lynxGrid(five, five, StructureCell{0, 1, 1, 2}), 2},
		{"longer than half of the table", lynxGrid(five, five, StructureCell{0, 0, 3, 1}), 0},
		{"a body cell is no header", lynxGrid(five, five, StructureCell{2, 0, 3, 1}), 1},
		{"one row", lynxGrid([]float64{0, 1}, five), 0},
	} {
		if got := c.grid.headerRows(); got != c.want {
			t.Errorf("%s: %d header rows, want %d", c.name, got, c.want)
		}
	}
}

// lynxTablePart builds one page's part of a table with the header name, from, to.
func lynxTablePart(t *testing.T) func(int, float64, float64, []pdf.TextBox, ...StructureCell) pdf.TableItem {
	return func(page int, top, bottom float64, texts []pdf.TextBox, merged ...StructureCell) pdf.TableItem {
		client := &fakeGrid{grid: lynxGrid([]float64{0, 50, 100, 150, 200}, []float64{0, 100, 200, 300}, merged...)}
		_, item := buildLynxTable(t, client, texts)
		item.Page = page
		item.RegionLeft, item.RegionRight, item.RegionTop, item.RegionBottom = 50, 200, top, bottom
		item.Positions = []pdf.Position{{PageNumbers: []int{page}, Left: 50, Right: 200, Top: top, Bottom: bottom}}
		return item
	}
}

// TestLynxTSRTableAcrossPages joins a table with its continuation on the next
// page, which repeats the header. Every row of both pages stays, also the empty
// one, and the merged cells of the second page keep their spans.
func TestLynxTSRTableAcrossPages(t *testing.T) {
	part := lynxTablePart(t)
	heights, line := map[int]float64{0: 800, 1: 800}, map[int]float64{0: 10, 1: 10}
	got := MergeTablesAcrossPages([]pdf.TableItem{
		part(0, 690, 790, []pdf.TextBox{textAt(10, 10, "name"), textAt(110, 10, "from"), textAt(210, 10, "to"), textAt(10, 60, "a"), textAt(110, 60, "1"), textAt(210, 60, "2"), textAt(10, 160, "b"), textAt(110, 160, "3")}),
		part(1, 10, 110, []pdf.TextBox{textAt(10, 10, "name"), textAt(110, 10, "from"), textAt(210, 10, "to"), textAt(10, 60, "c"), textAt(150, 60, "both"), textAt(10, 110, "d"), textAt(10, 160, "e")}, StructureCell{1, 1, 1, 2}),
	}, line, heights, nil)
	if len(got) != 1 {
		t.Fatalf("%d tables, want the two parts joined", len(got))
	}
	if len(got[0].Rows) != len(got[0].Grid) {
		t.Errorf("%d text rows for a grid of %d", len(got[0].Rows), len(got[0].Grid))
	}
	html := compactHTML(strings.ReplaceAll(ConstructTable(got[0].Cells, nil, "", &got[0]), `"`, ""))
	if n := strings.Count(html, "<tr>"); n != 7 {
		t.Errorf("%d rows, want 4 of the first page and 3 of the second: %s", n, html)
	}
	if n := strings.Count(html, ">name<"); n != 1 {
		t.Errorf("the header appears %d times: %s", n, html)
	}
	if !strings.Contains(html, "colspan=2>both<") {
		t.Errorf("the merged cell of the second page lost its span: %s", html)
	}
}

// boxesOfRows puts the words of each row into the grid of lynxTablePart.
func boxesOfRows(rows ...string) []pdf.TextBox {
	var out []pdf.TextBox
	for r, row := range rows {
		for c, text := range strings.Split(row, "|") {
			if text != "" {
				out = append(out, textAt(float64(10+100*c), float64(10+50*r), text))
			}
		}
	}
	return out
}

// TestLynxTSRTableGoesOnWithData joins a table with a next page that does not
// repeat the header. LynxTSR's grid calls every first row the header, so the
// texts have to tell a row of data from the header of another table.
func TestLynxTSRTableGoesOnWithData(t *testing.T) {
	part := lynxTablePart(t)
	heights, line := map[int]float64{0: 800, 1: 800}, map[int]float64{0: 10, 1: 10}
	for _, tc := range []struct {
		name   string
		joined bool
		next   []string
	}{
		{"numbers", true, []string{"c|5|6", "d|7|8", "e|9|10", "f|11|12"}},
		{"money", true, []string{"c|$ 5|(6)", "d|$ 7|(8)", "e|$ 9|(10)", "f|$ 11|(12)"}},
		{"units", true, []string{"c|5 kg|6 m", "d|7 kg|8 m", "e|9 kg|10 m", "f|11 kg|12 m"}},
		{"currency codes", true, []string{"c|USD 5|Rs. 6", "d|USD 7|Rs. 8", "e|USD 9|Rs. 10", "f|USD 11|Rs. 12"}},
		{"numbers over units", true, []string{"c|5|6", "d|7 kg|8 m", "e|9 kg|10 m", "f|11 kg|12 m"}},
		{"small decimals", true, []string{"c|0.2019|red", "d|0.7|red", "e|0.9|red", "f|0.11|red"}},
		{"a column of years", true, []string{"c|2019|red", "d|2020|red", "e|2021|red", "f|2022|red"}},
		{"one number is missing", true, []string{"c|n/a|6", "d|7|8", "e|9|10", "f|11|12"}},
		{"a row of dashes", true, []string{"c|-|\u2014", "d|7|8", "e|9|10", "f|11|12"}},
		{"words only", true, []string{"c|red|blue", "d|red|blue", "e|red|blue", "f|red|blue"}},
		{"a number among words", true, []string{"c|red|blue", "d|red|7", "e|red|blue", "f|red|blue"}},
		{"another header", false, []string{"city|sales|cost", "d|7|8", "e|9|10", "f|11|12"}},
		{"another header over money", false, []string{"city|sales|cost", "d|$ 7|(8)", "e|$ 9|(10)", "f|$ 11|(12)"}},
		{"another header over units", false, []string{"item|weight|length", "d|7 kg|8 m", "e|9 kg|10 m", "f|11 kg|12 m"}},
		{"another header over dollars", false, []string{"item|cost|note", "d|USD 7|red", "e|USD 9|red", "f|USD 11|red"}},
		{"another header over rupees", false, []string{"item|cost|note", "d|Rs. 7|red", "e|Rs. 9|red", "f|Rs. 11|red"}},
		{"another header over years", false, []string{"city|founded|note", "d|1999|red", "e|2001|red", "f|2010|red"}},
		{"a header of ordinals", false, []string{"city|1st half|2nd half", "d|7|8", "e|9|10", "f|11|12"}},
		{"a header of dates", false, []string{"city|31 Dec 2025|FY 2026", "d|7 kg|8 m", "e|9 kg|10 m", "f|11 kg|12 m"}},
		{"a header of Chinese years", false, []string{"city|2025\u5e74|2026\u5e74", "d|7 kg|8 m", "e|9 kg|10 m", "f|11 kg|12 m"}},
		{"a header of year ranges", false, []string{"city|2024-2025|2025-2026", "d|7|8", "e|9|10", "f|11|12"}},
		{"a header of years", false, []string{"city|2025|2026", "d|7|8", "e|9|10", "f|11|12"}},
	} {
		first := part(0, 690, 790, boxesOfRows("name|from|to", "a|1|2", "b|3|4", "b|3|4"))
		second := part(1, 10, 110, boxesOfRows(tc.next...))
		got := MergeTablesAcrossPages([]pdf.TableItem{first, second}, line, heights, nil)
		if joined := len(got) == 1; joined != tc.joined {
			t.Errorf("%s: joined %v, want %v", tc.name, joined, tc.joined)
			continue
		}
		if !tc.joined {
			continue
		}
		html := compactHTML(strings.ReplaceAll(ConstructTable(got[0].Cells, nil, "", &got[0]), `"`, ""))
		if rows, headers := strings.Count(html, "<tr>"), strings.Count(html, "<th>"); rows != 8 || headers != 3 {
			t.Errorf("%s: %d rows and %d header cells, want 8 and 3: %s", tc.name, rows, headers, html)
		}
		if cells, grid := headerCells(got[0].Cells), headerCells(slices.Concat(got[0].Grid...)); cells != 1 || grid != 3 {
			t.Errorf("%s: %d header regions and %d header cells in the grid, want 1 and 3", tc.name, cells, grid)
		}
		if second.Grid[0][0].Label != labelHeader {
			t.Errorf("%s: the second part itself was changed", tc.name)
		}
	}
}

func headerCells(cells []pdf.TSRCell) int {
	n := 0
	for _, c := range cells {
		if isHeaderLabel(c.Label) {
			n++
		}
	}
	return n
}

// TestLynxTSRTableGoesOnWithMergedRow starts the second page with a cell merged
// over the table, which is a row of data too and keeps its span.
func TestLynxTSRTableGoesOnWithMergedRow(t *testing.T) {
	part := lynxTablePart(t)
	heights, line := map[int]float64{0: 800, 1: 800}, map[int]float64{0: 10, 1: 10}
	got := MergeTablesAcrossPages([]pdf.TableItem{
		part(0, 690, 790, boxesOfRows("name|from|to", "a|1|2", "b|3|4", "b|3|4")),
		part(1, 10, 110, boxesOfRows("|group", "d|7|8", "e|9|10", "f|11|12"), StructureCell{0, 0, 1, 3}),
	}, line, heights, nil)
	if len(got) != 1 {
		t.Fatalf("%d tables, want the two parts joined", len(got))
	}
	if n := headerCells(slices.Concat(got[0].Grid...)); n != 3 {
		t.Errorf("%d header cells in the grid, want 3", n)
	}
	if html := compactHTML(strings.ReplaceAll(ConstructTable(got[0].Cells, nil, "", &got[0]), `"`, "")); !strings.Contains(html, "<td colspan=3>group<") {
		t.Errorf("the merged row is not a row of data with its span: %s", html)
	}
}

// TestDetectedHeadersKeepTablesApart is the other models' case: their header
// rows were seen on the page, so two different ones are two tables.
func TestDetectedHeadersKeepTablesApart(t *testing.T) {
	part := lynxTablePart(t)
	first, second := part(0, 690, 790, boxesOfRows("name|from|to", "a|1|2")), part(1, 10, 110, boxesOfRows("c|5|6", "d|7|8"))
	first.KeepGrid, second.KeepGrid = false, false
	heights, line := map[int]float64{0: 800, 1: 800}, map[int]float64{0: 10, 1: 10}
	if got := MergeTablesAcrossPages([]pdf.TableItem{first, second}, line, heights, nil); len(got) != 2 {
		t.Errorf("%d tables, want 2", len(got))
	}
}

func TestTablesOfTwoBuildersAreNotJoined(t *testing.T) {
	part := lynxTablePart(t)
	first, second := part(0, 690, 790, boxesOfRows("name|from|to", "a")), part(1, 10, 110, boxesOfRows("name|from|to", "b"))
	second.KeepGrid = false
	heights, line := map[int]float64{0: 800, 1: 800}, map[int]float64{0: 10, 1: 10}
	if got := MergeTablesAcrossPages([]pdf.TableItem{first, second}, line, heights, nil); len(got) != 2 {
		t.Errorf("%d tables, want 2: one keeps its grid and the other is cleaned", len(got))
	}
}
