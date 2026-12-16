package table

import (
	"slices"
	"strings"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func TestMergeTablesAcrossPagesStitchesNumberedSubitems(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{
		{"8", "投标人不得存在", "（1）属于法律规定"},
		{"1", "", ""},
	}, [2]float64{10, 31})
	right := rowContinuationPage(1, 70, [][]string{
		{"", "的情形", "的情形；"},
		{"", "", "(2) 同一个单位负责人；"},
		{"", "", "（3）存在控股、管理关系；"},
		{"9", "服务期", "满足招标文件要求。"},
		{"10", "服务质量", "符合标准。"},
	}, [2]float64{10, 71}, [2]float64{72, 91}, [2]float64{92, 111})
	// An overlapping short TSR component is not a separate physical row.
	right.Cells = append(right.Cells, pdf.TSRCell{Label: "table row", X0: 1, X1: 299, Y0: 2, Y1: 33})
	right.Grid[0][1].Y1 = 69
	right.Grid[0][1].Label = "table spanning cell"
	for col := range left.Grid[1] {
		left.Grid[1][col].Y0 += 65
		left.Grid[1][col].Y1 += 65
	}
	want := [][]string{
		{"8", "投标人不得存在 的情形", "（1）属于法律规定 的情形； (2) 同一个单位负责人； （3）存在控股、管理关系；"},
		{"1", "", ""},
		{"9", "服务期", "满足招标文件要求。"},
		{"10", "服务质量", "符合标准。"},
	}
	got := checkContinuationRows(t, left, right, want)
	html := ConstructTable(got.Cells, nil, "", &got)
	if !strings.Contains(html, want[0][2]) || strings.Count(html, "服务期") != 1 {
		t.Fatalf("rendered table lost stitched content or the independent row: %s", html)
	}
	if left.Grid[0][2].Text != "（1）属于法律规定" {
		t.Fatal("input grid mutated")
	}
}

func TestMergeTablesAcrossPagesStitchesSubitemsInMultipleColumns(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{
		{"8", "(1) A", "(4) D"},
	}, [2]float64{10, 31})
	right := rowContinuationPage(1, 70, [][]string{
		{"", "(2) B; (3) C", "(5) E; (6) F"},
		{"9", "Next", "End"},
	}, [2]float64{10, 31}, [2]float64{32, 51})
	checkContinuationRows(t, left, right, [][]string{
		{"8", "(1) A (2) B; (3) C", "(4) D (5) E; (6) F"},
		{"9", "Next", "End"},
	})
}

func TestMergeTablesAcrossPagesKeepsUnprovenRows(t *testing.T) {
	for _, tc := range []struct {
		name, first, second string
		split               bool
	}{
		{name: "independent blank ID", first: "Independent unnumbered detail."},
		{name: "subitems restart", first: "(1) Independent detail.", second: "(2) More detail."},
		{name: "missing consecutive subitem", first: "(2) Detail.", second: "(4) Other detail."},
		{name: "separate physical row", first: "(2) Detail.", second: "(3) Independent physical row.", split: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			leftRows := [][]string{{"8", "Review criteria", "(1) Complete original record."}}
			rightRows := [][]string{{"", "", tc.first}}
			if tc.second != "" {
				rightRows = append(rightRows, []string{"", "", tc.second})
			}
			rightRows = append(rightRows, []string{"9", "Service period", "As specified."})
			breakY := float64((len(rightRows)-1)*20 + 12)
			bands := [][2]float64{{10, breakY - 1}, {breakY, breakY + 20}}
			if tc.split {
				bands = append(bands, [2]float64{33, 50})
			}
			checkContinuationRows(t,
				rowContinuationPage(0, 750, leftRows, [2]float64{10, 31}),
				rowContinuationPage(1, 70, rightRows, bands...),
				append(leftRows, rightRows...))
		})
	}
}

func TestMergeTablesAcrossPagesStitchesPairedMarkers(t *testing.T) {
	leftRows := [][]string{{"", "Issue", "First part. (Comment Response continued on next page)"}}
	left := rowContinuationPage(0, 750, leftRows, [2]float64{10, 31})
	for _, tc := range []struct {
		name string
		row  []string
		join bool
	}{
		{"same column with no other data rows", []string{"", "", "(Continued from previous page) Last part."}, true},
		{"marker missing", []string{"", "", "Last part."}, false},
		{"different column", []string{"", "(Continued from previous page) Last part.", ""}, false},
		{"independent row number", []string{"9", "", "(Continued from previous page) Last part."}, false},
		{"independent full-width row number", []string{"９", "", "(Continued from previous page) Last part."}, false},
		{"independent dotted row number", []string{"3.2", "", "(Continued from previous page) Last part."}, false},
		{"independent alphanumeric row ID", []string{"A-13", "", "(Continued from previous page) Last part."}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			right := rowContinuationPage(1, 70, [][]string{tc.row}, [2]float64{10, 31})
			want := append(slices.Clone(leftRows), tc.row)
			if tc.join {
				want = [][]string{{"", "Issue", leftRows[0][2] + " " + tc.row[2]}}
			}
			checkContinuationRows(t, left, right, want)
		})
	}
}

func TestMergeTablesAcrossPagesKeepsDistinctIDsWithPairedMarkers(t *testing.T) {
	for _, ids := range [][2]string{
		{"A-12", "A-13"}, {"A\u201112", "A\u201113"},
		{"A", "B"}, {"8.", "9."}, {"8)", "9)"}, {"(8)", "(9)"}, {"North wing", "South wing"},
	} {
		t.Run(ids[1], func(t *testing.T) {
			leftRows := [][]string{{ids[0], "Issue", "First part. (Continued on next page)"}}
			rightRows := [][]string{{ids[1], "", "(Continued from previous page) Last part."}}
			left := rowContinuationPage(0, 750, leftRows, [2]float64{10, 31})
			right := rowContinuationPage(1, 70, rightRows, [2]float64{10, 31})
			checkContinuationRows(t, left, right, append(leftRows, rightRows...))
		})
	}
}

func TestMergeTablesAcrossPagesStitchesFlattenedMarkers(t *testing.T) {
	for _, tc := range []struct {
		name, outgoing, incoming string
		join                     bool
	}{
		{"spaces", "First part. Continued on next page", "Continued from previous page Last part.", true},
		{"periods", "First part. Continued on next page.", "Continued from previous page. Last part.", true},
		{"embedded incoming", "First part. Continued on next page", "Note: Continued from previous page Last part.", false},
		{"embedded outgoing", "First part. Continued on next page for details.", "Continued from previous page Last part.", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			leftRow := []string{"8", "Issue", tc.outgoing}
			rightRow := []string{"", "", tc.incoming}
			want := [][]string{leftRow, rightRow}
			if tc.join {
				want = [][]string{{"8", "Issue", tc.outgoing + " " + tc.incoming}}
			}
			checkContinuationRows(t,
				rowContinuationPage(0, 750, [][]string{leftRow}, [2]float64{10, 31}),
				rowContinuationPage(1, 70, [][]string{rightRow}, [2]float64{10, 31}), want)
		})
	}
}

func TestMergeTablesAcrossPagesStitchesSingleColumn(t *testing.T) {
	outgoing := "First part. (Continued on next page)"
	incoming := "(Continued from previous page) Last part."
	band := [2]float64{10, 31}
	checkContinuationRows(t,
		rowContinuationPage(0, 750, [][]string{{outgoing}}, band),
		rowContinuationPage(1, 70, [][]string{{incoming}}, band),
		[][]string{{outgoing + " " + incoming}})
}

func TestMergeTablesAcrossPagesStitchesSplitSingleColumnGroup(t *testing.T) {
	outgoing := "First part. (Continued on next page)"
	incoming := "(Continued from previous page)"
	body := "Last part."
	next := "B. Independent record."
	left := rowContinuationPage(0, 750, [][]string{{outgoing}}, [2]float64{10, 31})
	rightRows := [][]string{{incoming}, {body}, {next}}
	t.Run("same physical row", func(t *testing.T) {
		right := rowContinuationPage(1, 70, rightRows, [2]float64{10, 51}, [2]float64{52, 71})
		checkContinuationRows(t, left, right, [][]string{{outgoing + " " + incoming + " " + body}, {next}})
	})
	t.Run("separate physical rows", func(t *testing.T) {
		right := rowContinuationPage(1, 70, rightRows, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
		checkContinuationRows(t, left, right, [][]string{{outgoing + " " + incoming}, {body}, {next}})
	})
}

func TestMergeTablesAcrossPagesStitchesAfterConsumingMiddlePage(t *testing.T) {
	first := "First part. (Continued on next page)"
	middle := "(Continued from previous page) Middle part."
	last := "(Continued from previous page) Last part."
	band := [2]float64{10, 31}
	for _, paired := range []bool{true, false} {
		middleText := middle
		if paired {
			middleText += " (Continued on next page)"
		}
		a := rowContinuationPage(0, 750, [][]string{{"8", "Issue", first}}, band)
		b := rowContinuationPage(1, 70, [][]string{{"", "", middleText}}, band)
		b.RegionBottom, b.Positions[0].Bottom = 780, 780
		c := rowContinuationPage(2, 70, [][]string{{"", "", last}, {"9", "New issue", "Value"}}, band, [2]float64{32, 51})
		tables := MergeTablesAcrossPages([]pdf.TableItem{a, b, c}, nil, map[int]float64{0: 842, 1: 842}, nil)
		if len(tables) != 1 || !slices.Equal(mergedTablePages(&tables[0]), []int{0, 1, 2}) {
			t.Fatalf("expected one table covering all three pages, got %+v", tables)
		}
		want := [][]string{{"8", "Issue", first + " " + middleText}}
		if paired {
			want[0][2] += " " + last
		} else {
			want = append(want, []string{"", "", last})
		}
		want = append(want, []string{"9", "New issue", "Value"})
		if got := RowsToStrings(tables[0].Grid); !slices.EqualFunc(got, want, slices.Equal) {
			t.Fatalf("paired markers on second seam = %v, rows = %q; want %q", paired, got, want)
		}
	}
}

func TestMergeTablesAcrossPagesUsesWholeConsumedRowGroup(t *testing.T) {
	band := [2]float64{10, 31}
	first := "First part. (Continued on next page)"
	middle := "(Continued from previous page) Middle part. (Continued on next page)"
	last := "(Continued from previous page) Last part."
	a := rowContinuationPage(0, 750, [][]string{{"8", "Issue", first}}, band)
	b := rowContinuationPage(1, 70, [][]string{{"", "", middle}, {"", "More detail", ""}}, [2]float64{10, 51})
	b.RegionBottom, b.Positions[0].Bottom = 780, 780
	c := rowContinuationPage(2, 70, [][]string{{"", "", last}}, band)
	tables := MergeTablesAcrossPages([]pdf.TableItem{a, b, c}, nil, map[int]float64{0: 842, 1: 842}, nil)
	if len(tables) != 1 || !slices.Equal(mergedTablePages(&tables[0]), []int{0, 1, 2}) {
		t.Fatalf("expected one table covering all three pages, got %+v", tables)
	}
	want := [][]string{{"8", "Issue More detail", first + " " + middle + " " + last}}
	if got := RowsToStrings(tables[0].Grid); !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("rows = %q; want %q", got, want)
	}
}

func TestMergeTablesAcrossPagesStitchesPairedMarkersAfterRecordID(t *testing.T) {
	for _, id := range []string{"8", "A-12"} {
		t.Run(id, func(t *testing.T) {
			tail := []string{id, "Issue", "First part. (Continued on next page)"}
			fragment := []string{"", "", "(Continued from previous page) Last part."}
			next := []string{"9", "New item", "Value"}
			left := rowContinuationPage(0, 750, [][]string{tail}, [2]float64{10, 31})
			right := rowContinuationPage(1, 70, [][]string{fragment, next}, [2]float64{10, 31}, [2]float64{32, 51})
			checkContinuationRows(t, left, right, [][]string{
				{id, "Issue", tail[2] + " " + fragment[2]},
				next,
			})
		})
	}
}

func TestMergeTablesAcrossPagesPreservesProjectedRowHeader(t *testing.T) {
	leftRow := []string{"", "Issue", "First. (Continued on next page)"}
	continuation := []string{"", "", "(Continued from previous page) Last."}
	heading := []string{"", "Independent subgroup", ""}
	leadingHeading := []string{"Independent subgroup", "Group heading", "(Continued from previous page) Note for subgroup."}
	next := []string{"10", "New item", "Value"}
	for _, tc := range []struct {
		name       string
		rightRows  [][]string
		rowBands   [][2]float64
		headerBand [2]float64
		want       [][]string
	}{
		{
			name: "row band covers subgroup", rightRows: [][]string{continuation, heading, next},
			rowBands: [][2]float64{{10, 51}, {52, 71}}, headerBand: [2]float64{32, 51},
			want: [][]string{leftRow, continuation, heading, next},
		},
		{
			name: "subgroup follows continuation", rightRows: [][]string{continuation, heading, next},
			rowBands: [][2]float64{{10, 31}, {52, 71}}, headerBand: [2]float64{32, 51},
			want: [][]string{{"", "Issue", leftRow[2] + " " + continuation[2]}, heading, next},
		},
		{
			name: "subgroup header is the first row", rightRows: [][]string{leadingHeading, next},
			rowBands: [][2]float64{{10, 31}, {32, 51}}, headerBand: [2]float64{10, 31},
			want: [][]string{leftRow, leadingHeading, next},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			left := rowContinuationPage(0, 750, [][]string{leftRow}, [2]float64{10, 31})
			right := rowContinuationPage(1, 70, tc.rightRows, tc.rowBands...)
			right.Cells = append(right.Cells, pdf.TSRCell{
				Label: "table projected row header", X0: 1, X1: 299, Y0: tc.headerBand[0], Y1: tc.headerBand[1],
			})
			var boxes []pdf.TextBox
			for _, row := range right.Grid {
				for _, cell := range row {
					if cell.Text != "" {
						boxes = append(boxes, pdf.TextBox{
							Text: cell.Text, X0: cell.X0, X1: cell.X1, Top: cell.Y0, Bottom: cell.Y1,
						})
					}
				}
			}
			grid := new(DeepDocTableBuilder).GroupCells(right.Cells)
			AnnotateBoxesWithGridAndRows(boxes, grid, AnnotationRowBands(right.Cells))
			right.Grid = DropAllEmptyRows(GroupCropBoxesByRC(boxes, nil))
			checkContinuationRows(t, left, right, tc.want)
		})
	}
}

func rowContinuationPage(page int, top float64, rows [][]string, bands ...[2]float64) pdf.TableItem {
	item := pdf.TableItem{Page: page, Scale: 1, CropOffX: 80, CropOffY: top,
		RegionLeft: 80, RegionRight: 380, RegionTop: top, RegionBottom: top + 30,
		Positions: []pdf.Position{{PageNumbers: []int{page}, Left: 80, Right: 380, Top: top, Bottom: top + 30}},
	}
	bottom := bands[len(bands)-1][1]
	for col := range rows[0] {
		x := float64(col * 100)
		item.Cells = append(item.Cells, pdf.TSRCell{Label: "table column", X0: x, X1: x + 100, Y0: 2, Y1: bottom})
	}
	for _, band := range bands {
		item.Cells = append(item.Cells, pdf.TSRCell{Label: "table row", X0: 1, X1: 299, Y0: band[0], Y1: band[1]})
	}
	for i, values := range rows {
		row := make([]pdf.TSRCell, len(values))
		y := float64(i*20 + 15)
		for col, value := range values {
			if value != "" {
				x := float64(col*100 + 15)
				row[col] = pdf.TSRCell{Text: value, X0: x, X1: x + 30, Y0: y, Y1: y + 8}
			}
		}
		item.Grid = append(item.Grid, row)
	}
	return item
}

func checkContinuationRows(t *testing.T, left, right pdf.TableItem, want [][]string) pdf.TableItem {
	t.Helper()
	tables := MergeTablesAcrossPages([]pdf.TableItem{left, right}, nil, map[int]float64{0: 842, 1: 842}, nil)
	if len(tables) != 1 || !slices.Equal(mergedTablePages(&tables[0]), []int{0, 1}) {
		t.Fatalf("expected one table covering both pages, got %+v", tables)
	}
	if got := RowsToStrings(tables[0].Grid); !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("rows = %q; want %q", got, want)
	}
	return tables[0]
}
