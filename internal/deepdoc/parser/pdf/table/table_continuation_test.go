package table

import (
	"slices"
	"strings"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func detectedPageTable(page int, top, bottom, firstX float64, rows ...[]string) pdf.TableItem {
	item := previewTable(rows[0], rows[1:]...)
	item.RegionLeft, item.RegionRight = 80, 380
	item.RegionTop, item.RegionBottom = top, bottom
	item.Positions = []pdf.Position{{PageNumbers: []int{page}, Left: firstX, Right: firstX + 20, Top: top, Bottom: top + 10}}
	item.Cells = append(item.Cells, pdf.TSRCell{Label: "table column", X0: 80, X1: 180},
		pdf.TSRCell{Label: "table column", X0: 180, X1: 280},
		pdf.TSRCell{Label: "table column", X0: 280, X1: 380})
	return item
}

func TestDetectedTableContinuationUsesPageEdgesAndJoinsSplitRow(t *testing.T) {
	a := detectedPageTable(0, 550, 765, 87,
		[]string{"ID", "Requirement", "Details"}, []string{"8", "Review criteria", "Terms carried"})
	a.HeaderRows = 1
	b := detectedPageTable(1, 65, 620, 301,
		[]string{"", "", "forward at the break"}, []string{"9", "Date", "As specified"})
	c := detectedPageTable(1, 650, 770, 87,
		[]string{"ID", "Category", "Details"}, []string{"1", "Business", "Score"})
	c.HeaderRows = 1
	d := detectedPageTable(2, 65, 770, 87, []string{"2", "Technical", "Score"})
	title := pdf.TextBox{PageNumber: 1, HasPageNumber: true, X0: 90, X1: 250, Top: 630, Bottom: 645, LayoutType: pdf.LayoutTypeTitle}
	tables := MergeTablesAcrossPages([]pdf.TableItem{a, b, c, d}, nil, map[int]float64{0: 842, 1: 842, 2: 842}, title)
	if len(tables) != 2 {
		t.Fatalf("want two independent table chains, got %d tables", len(tables))
	}
	if pages := mergedTablePages(&tables[0]); !slices.Equal(pages, []int{0, 1}) {
		t.Fatalf("initial review pages = %v", pages)
	}
	if pages := mergedTablePages(&tables[1]); !slices.Equal(pages, []int{1, 2}) {
		t.Fatalf("detailed review pages = %v", pages)
	}
	rows := RowsToStrings(tables[0].Grid)
	if len(rows) != 3 || rows[1][0] != "8" || !strings.Contains(rows[1][2], "forward at the break") || rows[2][0] != "9" {
		t.Fatalf("split row and independent record = %v", rows)
	}
}

func TestDetectedTableContinuationWithInterveningTitle(t *testing.T) {
	a := detectedPageTable(0, 500, 770, 90,
		[]string{"ID", "Name", "Amount"}, []string{"1", "First lot", "12.50"})
	b := detectedPageTable(1, 90, 700, 90,
		[]string{"ID", "Name", "Amount"}, []string{"2", "Second lot", "22.80"})
	a.HeaderRows, b.HeaderRows = 1, 1
	heights := map[int]float64{0: 842, 1: 842}
	title := pdf.TextBox{PageNumber: 1, HasPageNumber: true, X0: 85, X1: 250, Top: 70, Bottom: 82, LayoutType: pdf.LayoutTypeTitle}
	tables := MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, heights, title)
	if len(tables) != 2 {
		t.Fatalf("new title should keep tables separate, got %d tables", len(tables))
	}
	title.LayoutType = pdf.LayoutTypeHeader
	tables = MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, heights, title)
	if len(tables) != 1 || len(tables[0].Grid) != 3 {
		t.Fatalf("page header should allow continuation and one repeated header, got %+v", tables)
	}
	if rows := RowsToStrings(tables[0].Grid); rows[1][2] != "12.50" || rows[2][2] != "22.80" {
		t.Fatalf("independent record amounts = %v", rows)
	}
}

func TestDetectedTableContinuationKeepsNumberingResetSeparate(t *testing.T) {
	a := detectedPageTable(0, 500, 770, 90,
		[]string{"ID", "Name", "Amount"}, []string{"8", "First lot", "12.50"})
	b := detectedPageTable(1, 90, 700, 90,
		[]string{"ID", "Name", "Amount"}, []string{"1", "Second lot", "22.80"})
	a.HeaderRows, b.HeaderRows = 1, 1
	tables := MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, map[int]float64{0: 842, 1: 842})
	if len(tables) != 2 {
		t.Fatalf("same template and reset numbering should stay separate, got %d tables", len(tables))
	}
}

func TestDetectedTableContinuationJoinsBothBreaksInChain(t *testing.T) {
	a := detectedPageTable(0, 500, 770, 90,
		[]string{"ID", "Name", "Details"}, []string{"1", "First record", "First part"})
	a.HeaderRows = 1
	b := detectedPageTable(1, 70, 770, 90,
		[]string{"", "", "first continuation"}, []string{"2", "Second record", "Second part"})
	c := detectedPageTable(2, 70, 700, 90,
		[]string{"", "", "second continuation"}, []string{"3", "Third record", "Complete"})
	tables := MergeTablesAcrossPages([]pdf.TableItem{a, b, c}, nil, map[int]float64{0: 842, 1: 842, 2: 842})
	if len(tables) != 1 {
		t.Fatalf("want one continued table, got %d", len(tables))
	}
	rows := RowsToStrings(tables[0].Grid)
	if len(rows) != 4 || !strings.Contains(rows[1][2], "first continuation") ||
		!strings.Contains(rows[2][2], "second continuation") || rows[3][0] != "3" {
		t.Fatalf("want both fragments attached to their own records, got %v", rows)
	}
}

func TestDetectedTableContinuationWithExplicitMarkerAndIndependentAmount(t *testing.T) {
	a := detectedPageTable(0, 500, 770, 90, []string{"1", "First record", "125.50"})
	b := detectedPageTable(1, 80, 700, 90, []string{"", "Second record", "260.00"})
	b.RegionLeft, b.RegionRight = 400, 700
	for i := range b.Cells {
		b.Cells[i].X0 += 320
		b.Cells[i].X1 += 320
	}
	heights := map[int]float64{0: 842, 1: 842}
	marker := pdf.TextBox{PageNumber: 1, HasPageNumber: true, X0: 410, X1: 450,
		Top: 60, Bottom: 75, LayoutType: pdf.LayoutTypeTitle, Text: "续表"}
	if got := MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, heights); len(got) != 2 {
		t.Fatal("shifted columns without a marker should stay separate")
	}
	tables := MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, heights, marker)
	if len(tables) != 1 || len(tables[0].Grid) != 2 {
		t.Fatalf("explicit continuation should keep both records, got %+v", tables)
	}
	if rows := RowsToStrings(tables[0].Grid); rows[1][2] != "260.00" {
		t.Fatalf("distinct amount lost from continuation: %v", rows)
	}
}

func TestSplitTableMatchUsesGapBetweenTSROutlines(t *testing.T) {
	region := pdf.DLARegion{X0: 40, Y0: 100, X1: 440, Y1: 700, Label: pdf.LayoutTypeTable}
	boxes := []pdf.TextBox{
		{X0: 50, X1: 430, Top: 150, Bottom: 200},
		{X0: 50, X1: 430, Top: 400, Bottom: 450},
	}
	item := pdf.TableItem{Scale: 1, CropOffX: 30, CropOffY: 90, Grid: [][]pdf.TSRCell{{{Text: "details"}}},
		Cells: []pdf.TSRCell{
			{X0: 10, Y0: 250, X1: 400, Y1: 600, Label: "table"},
			{X0: 10, Y0: 20, X1: 400, Y1: 205, Label: "table"},
		}}
	parts := SplitTableMatch(TableMatch{Region: region, BoxIdx: []int{0, 1}}, item, boxes)
	if len(parts) != 2 || parts[0].Region.Y1 != parts[1].Region.Y0 ||
		!slices.Equal(parts[0].BoxIdx, []int{0}) || !slices.Equal(parts[1].BoxIdx, []int{1}) {
		t.Fatalf("want non-overlapping regions with one owner per box, got %+v", parts)
	}
}

func TestDetectedTableContinuationAcceptsRepeatedHeaderWithoutSequence(t *testing.T) {
	a := detectedPageTable(0, 500, 775, 105,
		[]string{"Role", "Name", "Location"}, []string{"Manager", "A", "West"})
	b := detectedPageTable(1, 60, 550, 105,
		[]string{"Role", "Name", "Location"}, []string{"Engineer", "B", "East"})
	a.HeaderRows, b.HeaderRows = 1, 1
	heights := map[int]float64{0: 842, 1: 842}
	tables := MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, heights)
	if len(tables) != 1 || len(tables[0].Grid) != 3 {
		t.Fatalf("want both records under one repeated header, got %+v", tables)
	}

	a.RegionBottom, b.RegionTop = 720, 125
	tables = MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, heights)
	if len(tables) != 2 {
		t.Fatalf("the gap across the break should keep matching templates apart, got %d tables", len(tables))
	}
}

func TestDetectedTableContinuationUsesGridWhenTSRMissesOneColumn(t *testing.T) {
	a := detectedPageTable(0, 500, 775, 105,
		[]string{"ID", "Name", "Location"}, []string{"8", "Alice", "West"})
	b := detectedPageTable(1, 60, 550, 105,
		[]string{"ID", "Name", "Location"}, []string{"9", "Bob", "East"})
	a.HeaderRows, b.HeaderRows = 1, 1
	b.Cells = b.Cells[:len(b.Cells)-1]
	heights := map[int]float64{0: 842, 1: 842}
	tables := MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, heights)
	if len(tables) != 1 || len(tables[0].Grid) != 3 {
		t.Fatalf("one missing raw column should preserve the common grid, got %+v", tables)
	}
	rows := RowsToStrings(tables[0].Grid)
	if rows[1][2] != "West" || rows[2][2] != "East" {
		t.Fatalf("third column must stay in place, got %v", rows)
	}

	b.Cells = append(b.Cells, pdf.TSRCell{Label: "table column", X0: 280, X1: 380})
	b.Grid[0][2].Text = "Department"
	tables = MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, heights)
	if len(tables) != 2 {
		t.Fatalf("a different detected header should override a continuous ID, got %d tables", len(tables))
	}
}

func TestDetectedTableContinuationIgnoresSequentialQuantities(t *testing.T) {
	a := detectedPageTable(0, 500, 775, 105,
		[]string{"ID", "Quantity", "Label"}, []string{"3", "12", "Group A"})
	b := detectedPageTable(1, 60, 550, 290, []string{"1", "13", "Group B"})
	heights := map[int]float64{0: 842, 1: 842}
	tables := MergeTablesAcrossPages([]pdf.TableItem{a, b}, nil, heights)
	if len(tables) != 2 {
		t.Fatalf("consecutive quantities should not join after the ID resets, got %d tables", len(tables))
	}
}
