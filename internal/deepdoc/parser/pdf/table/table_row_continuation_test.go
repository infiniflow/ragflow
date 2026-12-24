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
	"slices"
	"strings"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func TestMergeTablesAcrossPagesStitchesNumberedSubitems(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{
		{"序号", "初审要素", "评审标准"},
		{"8", "投标人不得存在", "（1）属于法律规定"},
		{"1", "", ""},
	}, [2]float64{10, 31}, [2]float64{32, 51})
	left.HeaderRows = 1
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
	// Move the actual footer box only; empty placeholders have no geometry.
	left.Grid[2][0].Y0 += 65
	left.Grid[2][0].Y1 += 65
	// A page footer also skews the ordinary stacked column center; the local
	// rowspan is valid and wholly consumed, so this must not block the row.
	left.Grid[2][0].X0, left.Grid[2][0].X1 = 210, 245
	want := [][]string{
		{"序号", "初审要素", "评审标准"},
		{"8", "投标人不得存在 的情形", "（1）属于法律规定 的情形； (2) 同一个单位负责人； （3）存在控股、管理关系；"},
		{"1", "", ""},
		{"9", "服务期", "满足招标文件要求。"},
		{"10", "服务质量", "符合标准。"},
	}
	got := checkContinuationRows(t, left, right, want)
	html := ConstructTable(got.Cells, nil, "", &got)
	if !strings.Contains(html, want[1][2]) || strings.Count(html, "服务期") != 1 {
		t.Fatalf("rendered table lost stitched content or the independent row: %s", html)
	}
	if left.Grid[1][2].Text != "（1）属于法律规定" {
		t.Fatal("input grid mutated")
	}
}

func TestMergeTablesAcrossPagesStitchesSubitemsInMultipleColumns(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{
		{"No.", "B", "C"},
		{"8", "(1) A", "(4) D"},
	}, [2]float64{10, 31}, [2]float64{32, 51})
	left.HeaderRows = 1
	right := rowContinuationPage(1, 70, [][]string{
		{"", "(2) B; (3) C", "(5) E; (6) F"},
		{"9", "Next", "End"},
	}, [2]float64{10, 31}, [2]float64{32, 51})
	checkContinuationRows(t, left, right, [][]string{
		{"No.", "B", "C"},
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
			leftRows := [][]string{{"序号", "Criteria", "Notes"}, {"8", "Review criteria", "(1) Complete original record."}}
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
			left := rowContinuationPage(0, 750, leftRows, [2]float64{10, 31}, [2]float64{32, 51})
			left.HeaderRows = 1
			checkContinuationRows(t, left,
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

func TestMergeTablesAcrossPagesRejectsUnprovenFieldsInConsumedRowGroup(t *testing.T) {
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
	want := [][]string{{"8", "Issue", first}, {"", "", middle}, {"", "More detail", ""}, {"", "", last}}
	if got := RowsToStrings(tables[0].Grid); !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("rows = %q; want %q", got, want)
	}
}

func TestMergeTablesAcrossPagesContinuesNumberingAfterMarkerPage(t *testing.T) {
	band := [2]float64{10, 31}
	first := "(1) First. (Continued on next page)"
	middle := "(Continued from previous page) (2) Second; (3) Third. (Continued on next page)"
	for _, tc := range []struct {
		name, last string
		join       bool
	}{
		{"consecutive", "(4) Fourth; (5) Fifth", true},
		{"skipped subitem", "(5) Fifth; (6) Sixth", false},
		{"single subitem", "(4) Fourth", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"序号", "Issue", "Notes"}, {"8", "Issue", first}}, band, [2]float64{32, 51})
			a.HeaderRows = 1
			b := rowContinuationPage(1, 70, [][]string{{"", "", middle}}, band)
			b.RegionBottom, b.Positions[0].Bottom = 780, 780
			c := rowContinuationPage(2, 70, [][]string{{"", "", tc.last}, {"9", "Next", "Value"}}, band, [2]float64{32, 51})
			tables := MergeTablesAcrossPages([]pdf.TableItem{a, b, c}, nil, map[int]float64{0: 842, 1: 842}, nil)
			if len(tables) != 1 || !slices.Equal(mergedTablePages(&tables[0]), []int{0, 1, 2}) {
				t.Fatalf("expected one table covering all three pages, got %+v", tables)
			}
			want := [][]string{{"序号", "Issue", "Notes"}, {"8", "Issue", first + " " + middle}}
			if tc.join {
				want[1][2] += " " + tc.last
			} else {
				want = append(want, []string{"", "", tc.last})
			}
			want = append(want, []string{"9", "Next", "Value"})
			if got := RowsToStrings(tables[0].Grid); !slices.EqualFunc(got, want, slices.Equal) {
				t.Fatalf("rows = %q; want %q", got, want)
			}
		})
	}
}

func TestMergeTablesAcrossPagesDetectsIndependentIDsBeyondFirstColumn(t *testing.T) {
	band := [2]float64{10, 31}
	for col := 1; col <= 3; col++ {
		left, right := make([]string, col+2), make([]string, col+2)
		left[col], right[col] = "A-12", "A-13"
		left[col+1] = "First. (Continued on next page)"
		right[col+1] = "(Continued from previous page) New record."
		checkContinuationRows(t,
			rowContinuationPage(0, 750, [][]string{left}, band),
			rowContinuationPage(1, 70, [][]string{right}, band),
			[][]string{left, right})
	}
}

func TestMergeTablesAcrossPagesProtectsIDAfterMarkerInWideBand(t *testing.T) {
	left := []string{"First. (Continued on next page)"}
	right := [][]string{{"(Continued from previous page)"}, {"B. New record"}}
	checkContinuationRows(t,
		rowContinuationPage(0, 750, [][]string{left}, [2]float64{10, 31}),
		rowContinuationPage(1, 70, right, [2]float64{10, 51}),
		[][]string{left, right[0], right[1]})
}

func TestMergeTablesAcrossPagesKeepsFieldsOutsideMarkedColumn(t *testing.T) {
	header := []string{"Description", "Record ID", "Response"}
	first := []string{"Initial", "A-12", "First. (续下页)"}
	continuation := []string{"detail", "", "（接上页）Last."}
	next := []string{"Other", "A-13", "Separate."}
	bands := [][2]float64{{10, 31}, {32, 51}, {52, 71}}
	left := rowContinuationPage(0, 750, [][]string{header, first}, bands[:2]...)
	right := rowContinuationPage(1, 70, [][]string{header, continuation, next}, bands...)
	left.HeaderRows, right.HeaderRows = 1, 1
	checkContinuationRows(t, left, right, [][]string{
		header, first, continuation, next,
	})
}

func TestMergeTablesAcrossPagesRejectsEmptyDestinationWithoutGeometry(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"8", "", "First. (Continued on next page)"}}, [2]float64{10, 31})
	right := rowContinuationPage(1, 70, [][]string{{"", "Extra detail", "(Continued from previous page) Last."}}, [2]float64{10, 31})
	right.Scale, right.CropOffX = 2, 160
	for _, cells := range [][]pdf.TSRCell{right.Cells, right.Grid[0]} {
		for i := range cells {
			cells[i].X0 *= 2
			cells[i].X1 *= 2
		}
	}
	checkOrdinaryContinuation(t, left, right)
	if left.Grid[0][1] != (pdf.TSRCell{}) {
		t.Fatal("input grid mutated")
	}
	right.Grid[0][1] = pdf.TSRCell{}
	checkContinuationRows(t, left, right, [][]string{{"8", "", "First. (Continued on next page) (Continued from previous page) Last."}})
}

func TestMergeTablesAcrossPagesRejectsNonLeadingOrUnprovenOrdinalHeaders(t *testing.T) {
	bands := [][2]float64{{10, 31}, {32, 51}, {52, 71}}
	for _, name := range []string{"ID", "#", "行号", "条款号", "Row No."} {
		t.Run(name, func(t *testing.T) {
			header := []string{"Description", name, "Notes"}
			left := rowContinuationPage(0, 750, [][]string{
				header, {"Issue", "8", "(1) First."},
			}, bands[:2]...)
			next := []string{"New", "9", "Other"}
			right := rowContinuationPage(1, 70, [][]string{
				header, {"", "", "(2) Next; (3) End."}, next,
			}, bands...)
			left.HeaderRows, right.HeaderRows = 1, 1
			checkContinuationRows(t, left, right, [][]string{
				header, {"Issue", "8", "(1) First."}, {"", "", "(2) Next; (3) End."}, next,
			})
		})
	}
}

func TestMergeTablesAcrossPagesKeepsIndependentRecordWithLegacyHeader(t *testing.T) {
	bands := [][2]float64{{10, 31}, {32, 51}}
	header := []string{"Description", "行号", "Notes"}
	first := []string{"Issue", "A-12", "First. (Continued on next page)"}
	next := []string{"", "A-13", "(Continued from previous page) New item."}
	left := rowContinuationPage(0, 750, [][]string{header, first}, bands...)
	right := rowContinuationPage(1, 70, [][]string{header, next}, bands...)
	left.HeaderRows, right.HeaderRows = 1, 1
	checkContinuationRows(t, left, right, [][]string{header, first, next})
}

func TestMergeTablesAcrossPagesKeepsIndependentAmounts(t *testing.T) {
	bands := [][2]float64{{10, 31}, {32, 51}}
	for _, tc := range []struct {
		name, header, leftAmount, rightAmount, stitchedAmount string
		join                                                  bool
	}{
		{"two amounts", "Amount", "125.50", "260.00", "", false},
		{"formatted amounts", "金额（万元）", "¥1,125.50", "2,260.00 万元", "", false},
		{"currency code and negative amount", "Total cost", "(USD 125.50)", "260.00 USD", "", false},
		{"right amount empty", "Amount", "125.50", "", "125.50", true},
		{"left amount empty", "Amount", "", "260.00", "", false},
		{"ordinary label", "Cost center", "125.50", "260.00", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			header := []string{"No.", tc.header, "Response"}
			first := []string{"8", tc.leftAmount, "First. (Continued on next page)"}
			fragment := []string{"", tc.rightAmount, "(Continued from previous page) More."}
			left := rowContinuationPage(0, 750, [][]string{header, first}, bands...)
			right := rowContinuationPage(1, 70, [][]string{header, fragment}, bands...)
			left.HeaderRows, right.HeaderRows = 1, 1
			want := [][]string{header, first, fragment}
			if tc.join {
				want = [][]string{header, {"8", tc.stitchedAmount, first[2] + " " + fragment[2]}}
			}
			checkContinuationRows(t, left, right, want)
		})
	}
}

func TestMergeTablesAcrossPagesKeepsAmountsWithMarkersInTheSameColumn(t *testing.T) {
	header := []string{"Amount / USD", "Notes"}
	first := []string{".50 (Continued on next page)", "First"}
	fragment := []string{"(Continued from previous page) 260.00", "Second"}
	bands := [][2]float64{{10, 31}, {32, 51}}
	left := rowContinuationPage(0, 750, [][]string{header, first}, bands...)
	right := rowContinuationPage(1, 70, [][]string{header, fragment}, bands...)
	left.HeaderRows, right.HeaderRows = 1, 1
	checkContinuationRows(t, left, right, [][]string{header, first, fragment})
}

func TestMergeTablesAcrossPagesPreservesHorizontalSpans(t *testing.T) {
	bands := [][2]float64{{10, 31}, {32, 51}}
	header := []string{"Context", "B", "C"}
	first := []string{"Issue", "First. (Continued on next page)", ""}
	fragment := []string{"", "(Continued from previous page) Last.", "Independent column value"}
	next := []string{"New issue", "Another", "New value"}
	for _, tc := range []struct {
		name      string
		rightEdge float64
		join      bool
	}{
		{"B and C", 250, false},
		{"only B", 175, false},
		{"past B edge without covering C", 205, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			left := rowContinuationPage(0, 750, [][]string{header, first}, bands...)
			right := rowContinuationPage(1, 70, [][]string{fragment, next}, bands...)
			left.Cells = append(left.Cells, pdf.TSRCell{X0: 125, X1: tc.rightEdge, Y0: 32, Y1: 51, Label: "table spanning cell"})
			rebuildContinuationGrid(&left)
			rebuildContinuationGrid(&right)
			want := [][]string{header, first, fragment, next}
			if tc.join {
				want = [][]string{header, {"Issue", first[1] + " " + fragment[1], fragment[2]}, next}
			}
			got := checkContinuationRows(t, left, right, want)
			html := ConstructTable(got.Cells, nil, "", &got)
			if !strings.Contains(html, "</td><td>"+fragment[2]+"</td>") {
				t.Fatalf("independent column value was not rendered in its own cell: %s", html)
			}
		})
	}
}

func TestMergeTablesAcrossPagesDoesNotUseAmountAsRecordNumber(t *testing.T) {
	header := []string{"Amount", "Response"}
	first := []string{"8", "(1) First."}
	fragment := []string{"", "(2) Second; (3) Third."}
	next := []string{"9", "New item."}
	bands := [][2]float64{{10, 31}, {32, 51}, {52, 71}}
	left := rowContinuationPage(0, 750, [][]string{header, first}, bands[:2]...)
	right := rowContinuationPage(1, 70, [][]string{header, fragment, next}, bands...)
	left.HeaderRows, right.HeaderRows = 1, 1
	checkContinuationRows(t, left, right, [][]string{header, first, fragment, next})
}

func TestMergeTablesAcrossPagesKeepsOrdinaryRenderingForUnprovenExtraColumn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scale float64
	}{
		{"different text alignment", 1},
		{"different crop scale and text alignment", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bands := [][2]float64{{10, 31}, {32, 51}, {52, 71}}
			header := []string{"Context", "B", "C", "Response"}
			earlier := []string{"Earlier", "Vertical B span", "Earlier C", "Earlier text"}
			first := []string{"Target", "", "Target C", "First. (Continued on next page)"}
			fragment := []string{"", "", "Right C addition", "(Continued from previous page) Last."}
			next := []string{"Following", "Later B", "Later C", "Later text"}
			left := rowContinuationPage(0, 750, [][]string{header, earlier, first}, bands...)
			right := rowContinuationPage(1, 70, [][]string{fragment, next}, bands[:2]...)
			left.Cells = append(left.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 110, X1: 245, Y0: 32, Y1: 71})
			for _, row := range left.Grid {
				row[2].X0, row[2].X1 = 270, 280
			}
			for _, row := range right.Grid {
				row[2].X0, row[2].X1 = 205, 215
			}
			left.Scale = tc.scale
			left.CropOffX *= tc.scale
			for i := range left.Cells {
				left.Cells[i].X0 *= tc.scale
				left.Cells[i].X1 *= tc.scale
			}
			for _, row := range left.Grid {
				for i := range row {
					row[i].X0 *= tc.scale
					row[i].X1 *= tc.scale
				}
			}
			rebuildContinuationGrid(&left)
			rebuildContinuationGrid(&right)
			checkOrdinaryContinuation(t, left, right)
		})
	}
}

func TestMergeTablesAcrossPagesSpanValidationDoesNotFoldText(t *testing.T) {
	bands := [][2]float64{{10, 31}, {32, 51}, {52, 71}}
	header := []string{"Context", "B", "C", "Response"}
	earlier := []string{"Earlier", "Earlier B", "Earlier C", "Earlier text"}
	first := []string{"Target", "Target B", "Target C", "First. (Continued on next page)"}
	fragment := []string{"", "", "", "(Continued from previous page) Last."}
	left := rowContinuationPage(0, 750, [][]string{header, earlier, first}, bands...)
	right := rowContinuationPage(1, 70, [][]string{fragment}, bands[:1]...)
	left.Grid[1][1].X0, left.Grid[1][1].X1 = 110, 275
	left.Grid[1][1].Label = "table spanning cell"
	got := checkContinuationRows(t, left, right, [][]string{
		header, earlier, {"Target", "Target B", "Target C", first[3] + " " + fragment[3]},
	})
	if left.Grid[1][1].Text != "Earlier B" {
		t.Fatalf("span validation modified input: %q", left.Grid[1][1].Text)
	}
	html := ConstructTable(got.Cells, nil, "", &got)
	if !strings.Contains(html, `<td colspan="2">Earlier B Earlier C</td>`) {
		t.Fatalf("expected earlier span to fold its text once: %s", html)
	}
}

func TestMergeTablesAcrossPagesRejectsStitchThatRequiresOrphanRowCleanup(t *testing.T) {
	first := []string{"", "Issue", "", "First. (Continued on next page)"}
	fragment := []string{"", "", "", "(Continued from previous page) Last."}
	next := []string{"9", "", "", ""}
	band := [2]float64{10, 31}
	left := rowContinuationPage(0, 750, [][]string{first}, band)
	right := rowContinuationPage(1, 70, [][]string{fragment, next}, band, [2]float64{32, 51})
	checkOrdinaryContinuation(t, left, right)
}

func TestMergeTablesAcrossPagesProtectsIDJoinedWithMarker(t *testing.T) {
	header := []string{"Record ID", "Notes"}
	first := []string{"A-12 (Continued on next page)", "Issue"}
	for _, marker := range []string{
		"(Continued from previous page) ",
		"(Continued from previous page): ",
		"（接上页）：",
		"Continued from previous page : ",
	} {
		t.Run(marker, func(t *testing.T) {
			next := []string{marker + "A-13", "New record"}
			bands := [][2]float64{{10, 31}, {32, 51}}
			left := rowContinuationPage(0, 750, [][]string{header, first}, bands...)
			right := rowContinuationPage(1, 70, [][]string{header, next}, bands...)
			left.HeaderRows, right.HeaderRows = 1, 1
			checkContinuationRows(t, left, right, [][]string{header, first, next})
		})
	}
}

func TestMergeTablesAcrossPagesProtectsUnlabelledIDJoinedWithMarker(t *testing.T) {
	first := []string{"A-12 (Continued on next page)", "Issue"}
	band := [2]float64{10, 31}
	for _, tc := range []struct {
		body string
		join bool
	}{
		{"A-13", false},
		{"A-15", false},
		{"10.", false},
		{"Last part.", false},
		{"10 items remain.", false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			next := []string{"(Continued from previous page) " + tc.body, "More detail"}
			want := [][]string{first, next}
			if tc.join {
				want = [][]string{{first[0] + " " + next[0], first[1] + " " + next[1]}}
			}
			checkContinuationRows(t, rowContinuationPage(0, 750, [][]string{first}, band),
				rowContinuationPage(1, 70, [][]string{next}, band), want)
		})
	}
}

func TestMergeTablesAcrossPagesProtectsLabelledIDAfterMarker(t *testing.T) {
	header := []string{"Record ID", "Notes"}
	first := []string{"A-12 (Continued on next page)", "Issue"}
	marker := []string{"(Continued from previous page)", ""}
	for _, tc := range []struct {
		name      string
		fragments [][]string
		join      bool
	}{
		{"same cell", [][]string{{marker[0] + " South wing", "Later row"}}, false},
		{"same band", [][]string{marker, {"South wing", "Later row"}}, false},
		{"marker only in ID", [][]string{marker, {"", "More detail"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			left := rowContinuationPage(0, 750, [][]string{header, first}, [2]float64{10, 31}, [2]float64{32, 71})
			right := rowContinuationPage(1, 70, append([][]string{header}, tc.fragments...), [2]float64{10, 31}, [2]float64{32, 71})
			left.HeaderRows, right.HeaderRows = 1, 1
			want := append([][]string{header, first}, tc.fragments...)
			if tc.join {
				want = [][]string{header, {first[0] + " " + marker[0], first[1] + " More detail"}}
			}
			checkContinuationRows(t, left, right, want)
		})
	}
}

func TestMergeTablesAcrossPagesKeepsAnUnnumberedRecordWithItsOwnHeading(t *testing.T) {
	header := []string{"Department", "Response"}
	first := []string{"North wing", "First. (Continued on next page)"}
	next := []string{"South wing", "(Continued from previous page) Independent work."}
	bands := [][2]float64{{10, 31}, {32, 51}}
	left := rowContinuationPage(0, 750, [][]string{header, first}, bands...)
	right := rowContinuationPage(1, 70, [][]string{header, next}, bands...)
	left.HeaderRows, right.HeaderRows = 1, 1
	checkContinuationRows(t, left, right, [][]string{header, first, next})
}

func TestMergeTablesAcrossPagesRejectsUnprovenLaterValues(t *testing.T) {
	band := [2]float64{10, 31}
	first := []string{"Issue", "2.50", "2026-01-01", "First. (Continued on next page)"}
	fragment := []string{"", "3.50", "2026-01-02", "(Continued from previous page) Last."}
	checkContinuationRows(t,
		rowContinuationPage(0, 750, [][]string{first}, band),
		rowContinuationPage(1, 70, [][]string{fragment}, band),
		[][]string{first, fragment})
}

func TestMergeTablesAcrossPagesRejectsUnprovenSubitemsOutsideMarkedColumn(t *testing.T) {
	band := [2]float64{10, 31}
	first := []string{"8", "(1)", "First. (Continued on next page)"}
	fragment := []string{"", "(2)", "(Continued from previous page) Last."}
	checkContinuationRows(t,
		rowContinuationPage(0, 750, [][]string{first}, band),
		rowContinuationPage(1, 70, [][]string{fragment}, band),
		[][]string{first, fragment})
}

func TestMergeTablesAcrossPagesProtectsAnUnlabelledLeadingRecord(t *testing.T) {
	band := [2]float64{10, 31}
	first := []string{"", "North wing", "First. (Continued on next page)"}
	next := []string{"South wing", "", "(Continued from previous page) Independent item."}
	checkContinuationRows(t,
		rowContinuationPage(0, 750, [][]string{first}, band),
		rowContinuationPage(1, 70, [][]string{next}, band),
		[][]string{first, next})
}

func TestMergeTablesAcrossPagesProtectsOtherIDsOnNumberedPath(t *testing.T) {
	header := []string{"序号", "编号", "明细"}
	first := []string{"8", "A-12", "(1) First."}
	newRecord := []string{"", "A-13", "(2) Second; (3) Third."}
	next := []string{"9", "A-14", "New item."}
	bands := [][2]float64{{10, 31}, {32, 51}, {52, 71}}
	left := rowContinuationPage(0, 750, [][]string{header, first}, bands[:2]...)
	right := rowContinuationPage(1, 70, [][]string{header, newRecord, next}, bands...)
	left.HeaderRows, right.HeaderRows = 1, 1
	checkContinuationRows(t, left, right, [][]string{header, first, newRecord, next})
}

func TestMergeTablesAcrossPagesRejectsStitchThatRequiresOrphanColumnCleanup(t *testing.T) {
	leftText := "Prior (Continued on next page)"
	rightText := "(Continued from previous page) End"
	left := rowContinuationPage(0, 750, [][]string{
		{"1", "", "foo"}, {"2", "", "bar"}, {"8", leftText, ""},
	}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
	right := rowContinuationPage(1, 70, [][]string{
		{"", rightText, ""}, {"9", "", "baz"},
	}, [2]float64{10, 31}, [2]float64{32, 51})
	got := checkOrdinaryContinuation(t, left, right)
	html := ConstructTable(got.Cells, nil, "", &got)
	if !strings.Contains(html, "<td>8</td><td>"+leftText+"</td><td></td>") || !strings.Contains(html, "<td></td><td>"+rightText+"</td><td></td>") {
		t.Fatalf("ordinary layout lost a column or fragment: %s", html)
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
			rebuildContinuationGrid(&right)
			checkContinuationRows(t, left, right, tc.want)
		})
	}
}

func rebuildContinuationGrid(item *pdf.TableItem) {
	var boxes []pdf.TextBox
	for _, row := range item.Grid {
		for _, cell := range row {
			if cell.Text != "" {
				boxes = append(boxes, pdf.TextBox{
					Text: cell.Text, X0: cell.X0, X1: cell.X1, Top: cell.Y0, Bottom: cell.Y1,
				})
			}
		}
	}
	grid := new(DeepDocTableBuilder).GroupCells(item.Cells)
	AnnotateBoxesWithGridAndRows(boxes, grid, AnnotationRowBands(item.Cells))
	item.Grid = DropAllEmptyRows(GroupCropBoxesByRC(boxes, nil))
}

func rowContinuationPage(page int, top float64, rows [][]string, bands ...[2]float64) pdf.TableItem {
	width := float64(len(rows[0]) * 100)
	item := pdf.TableItem{Page: page, Scale: 1, CropOffX: 80, CropOffY: top,
		RegionLeft: 80, RegionRight: 80 + width, RegionTop: top, RegionBottom: top + 30,
		Positions: []pdf.Position{{PageNumbers: []int{page}, Left: 80, Right: 80 + width, Top: top, Bottom: top + 30}},
	}
	bottom := bands[len(bands)-1][1]
	for col := range rows[0] {
		x := float64(col * 100)
		item.Cells = append(item.Cells, pdf.TSRCell{Label: "table column", X0: x, X1: x + 100, Y0: 2, Y1: bottom})
	}
	for _, band := range bands {
		item.Cells = append(item.Cells, pdf.TSRCell{Label: "table row", X0: 1, X1: width - 1, Y0: band[0], Y1: band[1]})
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

func checkOrdinaryContinuation(t *testing.T, left, right pdf.TableItem) pdf.TableItem {
	t.Helper()
	copyGrid := func(grid [][]pdf.TSRCell) [][]pdf.TSRCell {
		out := make([][]pdf.TSRCell, len(grid))
		for i, row := range grid {
			out[i] = slices.Clone(row)
		}
		return out
	}
	base := left
	base.Cells = slices.Clone(left.Cells)
	base.Grid = copyGrid(left.Grid)
	continuation := right
	continuation.Grid = copyGrid(right.Grid)
	if a, ok := tableHeaderOf(&base); ok {
		if b, other := tableHeaderOf(&continuation); other && b.hasText && b.text == a.text {
			continuation.Cells, continuation.Grid = dropTableHeaderRows(continuation, b.rows)
		}
	}
	base.Cells = append(base.Cells, continuation.Cells...)
	base.Grid = stackGrids(base.Grid, continuation.Grid)
	base.Grid = CleanupOrphanRows(CleanupOrphanColumns(DropAllEmptyRows(base.Grid)))
	want := RowsToStrings(base.Grid)
	got := checkContinuationRows(t, left, right, want)
	wantHTML := ConstructTable(base.Cells, nil, "", &base)
	gotHTML := ConstructTable(got.Cells, nil, "", &got)
	if gotHTML != wantHTML {
		t.Fatalf("ordinary rendering diverged: got %s; want %s", gotHTML, wantHTML)
	}
	return got
}
