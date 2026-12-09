package table

import (
	"slices"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func TestPageEdgeMatchesWholeTableAndKeepsRows(t *testing.T) {
	header := []string{"Sample No.", "Lithology"}
	a := previewTable(header, []string{"78", "andesite"})
	b := previewTable(header, []string{"", "continuation"}, []string{"81", "rhyolite"})
	a.HeaderRows, b.HeaderRows = 1, 1
	a.RegionLeft, a.RegionRight, a.RegionTop, a.RegionBottom = 80, 500, 510, 780
	b.RegionLeft, b.RegionRight, b.RegionTop, b.RegionBottom = 81, 501, 75, 330
	a.Positions = []pdf.Position{{PageNumbers: []int{0}, Left: 380, Right: 440, Top: 520, Bottom: 530}}
	b.Positions = []pdf.Position{{PageNumbers: []int{1}, Left: 86, Right: 100, Top: 90, Bottom: 100}}
	c := b
	c.RegionTop, c.RegionBottom = 400, 700
	heights := map[int]float64{0: 842, 1: 842}
	marker := pdf.TextBox{PageNumber: 1, HasPageNumber: true, Text: "Table 1 (continued)",
		X0: 110, X1: 260, Top: 55, Bottom: 70}
	newTitle := pdf.TextBox{PageNumber: 1, HasPageNumber: true, Text: "Table 2: Results",
		X0: 110, X1: 260, Top: 360, Bottom: 380}
	got := MergeTablesAcrossPages([]pdf.TableItem{a, c, b}, nil, heights, []pdf.TextBox{marker, newTitle})
	if len(got) != 2 || !slices.Equal(mergedTablePages(&got[0]), []int{0, 1}) ||
		!slices.Equal(mergedTablePages(&got[1]), []int{1}) {
		t.Fatalf("want only the page-edge pair to merge, got %+v", got)
	}
	wantRows := [][]string{header, {"78", "andesite"}, {"", "continuation"}, {"81", "rhyolite"}}
	if rows := RowsToStrings(got[0].Grid); !slices.EqualFunc(rows, wantRows, slices.Equal) {
		t.Fatalf("want one header and the original rows, got %v", rows)
	}

	newTitle.Top, newTitle.Bottom = 55, 70
	got = MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, heights, []pdf.TextBox{newTitle})
	if len(got) != 2 {
		t.Fatalf("an unlabeled new table caption must block the link, got %d tables", len(got))
	}
	newTitle.Text = "Table 2, we present the results."
	got = MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, heights, []pdf.TextBox{newTitle})
	if len(got) != 1 {
		t.Fatalf("a body reference must not block the link, got %d tables", len(got))
	}
}

func TestPageEdgeGridlessTablesKeepCellsAndPageSpans(t *testing.T) {
	a := pdf.TableItem{
		Positions: []pdf.Position{{PageNumbers: []int{0}, Left: 80, Right: 500, Top: 510, Bottom: 780}},
		Cells:     []pdf.TSRCell{{Text: "78"}, {Text: "andesite"}},
		RenderVH:  true, Scale: 2, CropOffX: 150, CropOffY: 990,
	}
	b := pdf.TableItem{
		Positions: []pdf.Position{{PageNumbers: []int{1}, Left: 81, Right: 501, Top: 75, Bottom: 330}},
		Cells:     []pdf.TSRCell{{Text: "81"}, {Text: "rhyolite"}},
		RenderVH:  true, Scale: 3, CropOffX: 230, CropOffY: 255,
	}
	heights := map[int]float64{0: 842, 1: 842}
	got := MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, heights, nil)
	if len(got) != 1 || !got[0].RenderVH || len(got[0].Grid) != 0 ||
		!slices.Equal(mergedTablePages(&got[0]), []int{0, 1}) {
		t.Fatalf("want one grid-free V/H table covering both pages, got %+v", got)
	}
	var text []string
	for _, cell := range got[0].Cells {
		text = append(text, cell.Text)
	}
	if !slices.Equal(text, []string{"78", "andesite", "81", "rhyolite"}) {
		t.Fatalf("merged cells = %v", text)
	}
	wantSpans := []pdf.VHPageSpan{
		{Page: 0, CellStart: 0, CellEnd: 2, Scale: 2, CropOffX: 150, CropOffY: 990},
		{Page: 1, CellStart: 2, CellEnd: 4, Scale: 3, CropOffX: 230, CropOffY: 255},
	}
	if !slices.Equal(got[0].VHPageSpans, wantSpans) {
		t.Fatalf("page spans = %+v, want %+v", got[0].VHPageSpans, wantSpans)
	}
	heading := pdf.TextBox{Text: "Table 2: Results", PageNumber: 1, HasPageNumber: true,
		X0: 85, X1: 250, Top: 55, Bottom: 70}
	if got := MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, heights, []pdf.TextBox{heading}); len(got) != 2 {
		t.Fatalf("new table caption should block V/H merging, got %d tables", len(got))
	}
}

func TestPageEdgeContinuationCaptionSupportsHeaderDedupe(t *testing.T) {
	a := previewTable([]string{"Sample No.", "Map unit", "Lithology", "Location"}, []string{"78", "Taf", "andesite", "sec. 13"})
	b := previewTable([]string{"Sample No.", "Map unit", "lithologv", "Location"}, []string{"81", "Tr", "rhyolite", "sec. 24"})
	a.Positions[0] = pdf.Position{PageNumbers: []int{0}, Left: 80, Right: 500, Top: 510, Bottom: 780}
	b.Positions[0] = pdf.Position{PageNumbers: []int{1}, Left: 81, Right: 501, Top: 75, Bottom: 330}
	heights := map[int]float64{0: 842, 1: 842}
	title := pdf.TextBox{Text: "Table 1 (continued)", PageNumber: 1, HasPageNumber: true,
		X0: 85, X1: 250, Top: 55, Bottom: 70}

	got := MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, heights, []pdf.TextBox{title})
	if len(got) != 1 || len(got[0].Grid) != 3 || got[0].Grid[2][0].Text != "81" {
		t.Fatalf("want repeated header removed and sample 81 retained, got %+v", got)
	}
	got = MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, heights, nil)
	if len(got) != 1 || len(got[0].Grid) != 4 {
		t.Fatalf("without an explicit continuation marker, keep the unclassified row, got %+v", got)
	}
}

func TestPageEdgeTablesWithConflictingDividersStaySeparate(t *testing.T) {
	a := previewTable([]string{"ID", "Name"}, []string{"1", "Alice"})
	b := previewTable([]string{"ID", "Name"}, []string{"2", "Bob"})
	a.Positions[0].PageNumbers, b.Positions[0].PageNumbers = []int{0}, []int{1}
	a.RegionLeft, a.RegionRight, a.RegionTop, a.RegionBottom = 0, 300, 510, 780
	b.RegionLeft, b.RegionRight, b.RegionTop, b.RegionBottom = 0, 300, 75, 330
	a.Cells = append(a.Cells, pdf.TSRCell{Label: "table column", X1: 100},
		pdf.TSRCell{Label: "table column", X0: 100, X1: 300})
	b.Cells = append(b.Cells, pdf.TSRCell{Label: "table column", X1: 210},
		pdf.TSRCell{Label: "table column", X0: 210, X1: 300})
	if got := MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, map[int]float64{0: 842, 1: 842}, nil); len(got) != 2 {
		t.Fatalf("unaligned columns must stay separate, got %d tables", len(got))
	}
}

func TestStackGridsDoesNotGivePaddingCellsGeometry(t *testing.T) {
	first := [][]pdf.TSRCell{{
		{X0: 120, X1: 220, Y0: 100, Y1: 120, Text: "Name"},
		{X0: 450, X1: 570, Y0: 100, Y1: 120, Text: "Amount"},
	}}
	second := [][]pdf.TSRCell{
		{{X0: 120, X1: 300, Y0: 15, Y1: 50, Label: "table spanning cell", Text: "Details"}, {}},
		{{X0: 120, X1: 220, Y0: 30, Y1: 45, Text: "Service"}, {X0: 450, X1: 570, Y0: 30, Y1: 45, Text: "151.984"}},
	}
	stacked := stackGrids(first, second)
	pad := stacked[1][1]
	if pad.X0 != 0 || pad.X1 != 0 || pad.Y0 != 0 || pad.Y1 != 0 {
		t.Fatalf("padding picked up page coordinates: %+v", pad)
	}
	_, covered := CalSpans(stacked)
	if covered[[2]int{2, 1}] || stacked[1][0].Text == "Details Service 151.984" {
		t.Fatalf("description span covered the amount column: %+v", stacked)
	}
}
