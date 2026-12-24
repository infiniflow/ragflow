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
	"fmt"
	"slices"
	"strings"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func TestPR3ExplicitOrdinalHeader(t *testing.T) {
	for _, tc := range []struct {
		header string
		join   bool
	}{
		{"序号", true}, {"No", true}, {"No.", true}, {"#", true}, {"Amount", false}, {"ID", false}, {"", false},
	} {
		t.Run(tc.header, func(t *testing.T) {
			header := []string{tc.header, "Issue", "Detail"}
			first := []string{"8", "Original", "(1) First."}
			fragment := []string{"", "", "(2) Amount 125.50; (3) End."}
			next := []string{"9", "Next", "Separate"}
			bands := [][2]float64{{10, 31}, {32, 51}}
			left := rowContinuationPage(0, 750, [][]string{header, first}, bands...)
			left.HeaderRows = 1
			right := rowContinuationPage(1, 70, [][]string{fragment, next}, bands...)
			if tc.join {
				checkContinuationRows(t, left, right, [][]string{header, {"8", "Original", first[2] + " " + fragment[2]}, next})
			} else {
				checkOrdinaryContinuation(t, left, right)
			}
		})
	}
}

func TestPR3RejectsRowspanAcrossConsumedBoundary(t *testing.T) {
	for _, cross := range []bool{false, true} {
		t.Run(map[bool]string{false: "inside", true: "crosses"}[cross], func(t *testing.T) {
			header := []string{"序号", "Group", "Detail"}
			first := []string{"8", "Initial", "(1) First."}
			fragment := []string{"", "Group", "(2) Second."}
			lastFragment := []string{"", "", "(3) Third."}
			next := []string{"9", "", "Next record"}
			left := rowContinuationPage(0, 750, [][]string{header, first}, [2]float64{10, 31}, [2]float64{32, 51})
			left.HeaderRows = 1
			right := rowContinuationPage(1, 70, [][]string{fragment, lastFragment, next}, [2]float64{10, 51}, [2]float64{52, 71})
			right.Grid[0][1].Label = "table spanning cell"
			right.Grid[0][1].Y1 = 49
			if cross {
				right.Grid[0][1].Y1 = 69
			}
			if cross {
				checkOrdinaryContinuation(t, left, right)
				return
			}
			// An ordinary independent row with a value in B is a separate record.
			right.Grid[2][1].Text = "Next group"
			right.Grid[2][1].X0, right.Grid[2][1].X1 = 115, 145
			right.Grid[2][1].Y0, right.Grid[2][1].Y1 = 55, 63
			next[1] = "Next group"
			checkContinuationRows(t, left, right, [][]string{header, {"8", "Initial Group", first[2] + " " + fragment[2] + " " + lastFragment[2]}, next})
		})
	}
}

func TestPR3LaterSeamPreservesColspan(t *testing.T) {
	for _, tc := range []struct {
		name              string
		shift             float64
		all, drift, later bool
	}{
		{"unshifted", 0, false, false, false}, {"review-five", 5, false, false, false}, {"review-ten", 10, true, false, false},
		{"unsafe-consumed-sample", 5, false, true, false}, {"later-page-changes-coverage", 5, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bands := [][2]float64{{10, 31}, {32, 51}}
			a := rowContinuationPage(0, 750, [][]string{{"Source", "Earlier B", "Earlier C"}, {"Prior", "B content", "C content"}}, bands...)
			a.Grid[0][1].X0, a.Grid[0][1].X1, a.Grid[0][1].Label = 110, 251, "table spanning cell"
			b := rowContinuationPage(1, 70, [][]string{{"Issue", "Description", "First part. (Continued on next page)"}}, bands[:1]...)
			b.RegionBottom, b.Positions[0].Bottom = 780, 780
			c := rowContinuationPage(2, 70, [][]string{{"", "", "(Continued from previous page) Last part."}, {"Next", "B", "C"}}, bands...)
			for _, p := range []*pdf.TableItem{&b, &c} {
				start := 1
				if tc.all {
					start = 0
				}
				for i := start; i < 3; i++ {
					p.Cells[i].X0 += tc.shift
					p.Cells[i].X1 += tc.shift
				}
			}
			if tc.drift {
				c.Grid[0][2].X0, c.Grid[0][2].X1 = 201, 211
			}
			if tc.drift && !tc.later {
				c.Grid[1][2].X0, c.Grid[1][2].X1 = 275, 290
			}
			pages := []pdf.TableItem{a, b, c}
			if tc.later {
				pages[2].RegionBottom, pages[2].Positions[0].Bottom = 780, 780
				d := rowContinuationPage(3, 70, [][]string{{"New", "B", "C"}}, bands[:1]...)
				d.Grid[0][2].X0, d.Grid[0][2].X1 = 275, 290
				pages = append(pages, d)
			}
			out := MergeTablesAcrossPages(pages, nil, map[int]float64{0: 842, 1: 842, 2: 842, 3: 842}, nil)
			if len(out) != 1 || len(mergedTablePages(&out[0])) != len(pages) {
				t.Fatalf("table matching changed: %v", out)
			}
			html := ConstructTable(out[0].Cells, nil, "", &out[0])
			joined := strings.Contains(html, "First part. (Continued on next page) (Continued from previous page) Last part.")
			if joined == tc.drift || !strings.Contains(html, `colspan="2">Earlier B Earlier C</`) {
				t.Fatalf("joined=%v drift=%v text=%s", joined, tc.drift, html)
			}
		})
	}
}

func TestPR3HeaderOnlyCannotStitch(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"No.", "Info", "Header (Continued on next page)"}}, [2]float64{10, 31})
	left.HeaderRows = 1
	right := rowContinuationPage(1, 70, [][]string{{"", "", "(Continued from previous page) Last."}}, [2]float64{10, 31})
	checkOrdinaryContinuation(t, left, right)
}

func TestPR3RejectedSeamThenNextCanStitch(t *testing.T) {
	band := [2]float64{10, 31}
	a := rowContinuationPage(0, 750, [][]string{{"8", "Issue", "First. (Continued on next page)"}}, band)
	b := rowContinuationPage(1, 70, [][]string{{"", "", "(Continued from previous page) Middle. (Continued on next page)"}}, band)
	c := rowContinuationPage(2, 70, [][]string{{"9", "Independent", "(Continued from previous page) New. (Continued on next page)"}}, band)
	d := rowContinuationPage(3, 70, [][]string{{"", "", "(Continued from previous page) Last."}}, band)
	b.RegionBottom, b.Positions[0].Bottom = 780, 780
	c.RegionBottom, c.Positions[0].Bottom = 780, 780
	got := MergeTablesAcrossPages([]pdf.TableItem{a, b, c, d}, nil, map[int]float64{0: 842, 1: 842, 2: 842}, nil)
	if len(got) != 1 || !slices.Equal(mergedTablePages(&got[0]), []int{0, 1, 2, 3}) {
		t.Fatalf("pages=%v", got)
	}
	want := [][]string{{"8", "Issue", a.Grid[0][2].Text + " " + b.Grid[0][2].Text}, {"9", "Independent", c.Grid[0][2].Text + " " + d.Grid[0][2].Text}}
	if !slices.EqualFunc(RowsToStrings(got[0].Grid), want, slices.Equal) {
		t.Fatalf("got %q want %q", RowsToStrings(got[0].Grid), want)
	}
}

func TestPR3ReviewMarkerRowspanRetainsSharedValue(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"8", "Old group", "First. (Continued on next page)"}}, [2]float64{10, 31})
	right := rowContinuationPage(1, 70, [][]string{{"", "Group", "(Continued from previous page) Last."}, {"9", "", "Next record"}}, [2]float64{10, 31}, [2]float64{32, 51})
	right.Grid[0][1].Label, right.Grid[0][1].Y1 = "table spanning cell", 51
	right.Cells = append(right.Cells, right.Grid[0][1])
	got := checkOrdinaryContinuation(t, left, right)
	html := ConstructTable(got.Cells, nil, "", &got)
	if !strings.Contains(html, `rowspan="2">Group</`) || !strings.Contains(html, "Next record") {
		t.Fatalf("shared value or retained row lost: %s", html)
	}
}

func TestPR3NoEligibleSeamsAndRenderVH(t *testing.T) {
	for _, vh := range []bool{false, true} {
		band := [2]float64{10, 31}
		pages := []pdf.TableItem{
			rowContinuationPage(0, 750, [][]string{{"1", "Issue", "First."}}, band),
			rowContinuationPage(1, 70, [][]string{{"2", "Issue", "(Continued from previous page) Second."}}, band),
			rowContinuationPage(2, 70, [][]string{{"3", "Issue", "Third."}}, band),
		}
		pages[1].RegionBottom, pages[1].Positions[0].Bottom = 780, 780
		if vh {
			pages[0].Grid[0][2].Text = "First. (Continued on next page)"
			pages[1].Grid[0][0].Text, pages[1].Grid[0][1].Text = "", ""
		}
		for i := range pages {
			pages[i].RenderVH = vh
		}
		if len(MergeTablesAcrossPages(pages[:1], nil, nil, nil)) != 1 {
			t.Fatal("single page lost")
		}
		got := MergeTablesAcrossPages(pages, nil, map[int]float64{0: 842, 1: 842, 2: 842}, nil)
		if len(got) != 1 || len(got[0].Grid) != 3 || len(mergedTablePages(&got[0])) != 3 {
			t.Fatalf("vh=%v unexpected output %v", vh, got)
		}
	}
}

func TestPR3ChineseMarkersAfterRepeatedHeader(t *testing.T) {
	header := []string{"序号", "说明", "内容"}
	first := []string{"8", "项目", "正文（续下页）"}
	incoming := []string{"", "", "（接上页）剩余正文"}
	next := []string{"9", "另一个项目", "独立内容"}
	bands := [][2]float64{{10, 31}, {32, 51}, {52, 71}}
	a := rowContinuationPage(0, 750, [][]string{header, first}, bands[:2]...)
	b := rowContinuationPage(1, 70, [][]string{header, incoming, next}, bands...)
	a.HeaderRows, b.HeaderRows = 1, 1
	checkContinuationRows(t, a, b, [][]string{header, {"8", "项目", first[2] + " " + incoming[2]}, next})
}

func TestPR3OrdinalAmbiguityAndZeroGeometry(t *testing.T) {
	header := []string{"序号", "说明", "内容"}
	for _, tc := range []struct {
		name, body string
		empty      bool
	}{
		{"parenthesized-value", "(2) Text; (125) Amount; (3) Text", false},
		{"zero-destination", "(2) Text", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := []string{"8", "Existing", "(1) First."}
			if tc.empty {
				first[1] = ""
			}
			a := rowContinuationPage(0, 750, [][]string{header, first}, [2]float64{10, 31}, [2]float64{32, 51})
			a.HeaderRows = 1
			fragments := [][]string{{"", "", tc.body}, {"9", "Later", "Independent"}}
			bands := [][2]float64{{10, 31}, {32, 51}}
			if tc.empty {
				fragments = [][]string{{"", "Group", tc.body}, {"", "", "(3) Text"}, {"9", "Later", "Independent"}}
				bands = [][2]float64{{10, 51}, {52, 71}}
			}
			b := rowContinuationPage(1, 70, fragments, bands...)
			if tc.empty {
				b.Grid[0][1].Label, b.Grid[0][1].Y1 = "table spanning cell", 49
			}
			checkOrdinaryContinuation(t, a, b)
		})
	}
}

func TestPR3RejectsCrossColumnSpanInMarkedCandidate(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"8", "First. (Continued on next page)", "Existing"}}, [2]float64{10, 31})
	right := rowContinuationPage(1, 70, [][]string{{"", "(Continued from previous page) Last.", ""}, {"9", "Next", "Independent"}}, [2]float64{10, 31}, [2]float64{32, 51})
	right.Grid[0][1].Label, right.Grid[0][1].X0, right.Grid[0][1].X1 = "table spanning cell", 110, 251
	right.Cells = append(right.Cells, right.Grid[0][1])
	checkOrdinaryContinuation(t, left, right)
}

func TestPR3RejectsMarkedIDWithOCRPunctuation(t *testing.T) {
	for _, body := range []string{"A-13", "A-13: New record", "A-13:New record", "A-13/New record", "Ａ-１３", "Ｄ－２５／New record", "F-81：New record", "N-7—Other record", "lab‑38:New record", "ａｂｃ－１３：new record"} {
		t.Run(body, func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"8", "Item", "First. (Continued on next page)"}}, [2]float64{10, 31})
			b := rowContinuationPage(1, 70, [][]string{{"", "", "(Continued from previous page) " + body}, {"9", "New item", "Independent"}}, [2]float64{10, 31}, [2]float64{32, 51})
			checkOrdinaryContinuation(t, a, b)
		})
	}
}

func TestPR3RejectsSourceSpanWithMissingColumnSample(t *testing.T) {
	// Both right-side cells in column C are empty or TSR-spanning. The
	// physical column still exists and has a centre on the original page.
	a := rowContinuationPage(0, 750, [][]string{{"8", "First. (Continued on next page)", "Existing C"}}, [2]float64{10, 31})
	b := rowContinuationPage(1, 70, [][]string{{"", "(Continued from previous page) Last.", ""}, {"9", "Other", "Separate C"}}, [2]float64{10, 31}, [2]float64{32, 51})
	b.Grid[0][1].Label, b.Grid[0][1].X0, b.Grid[0][1].X1 = "table spanning cell", 110, 251
	b.Grid[1][2].Label = "table spanning cell"
	b.Cells = append(b.Cells, b.Grid[0][1], b.Grid[1][2])
	checkOrdinaryContinuation(t, a, b)
}

func TestPR3RejectsDestinationSharedSpanWithMissingColumnSample(t *testing.T) {
	a := rowContinuationPage(0, 750, [][]string{{"7", "Earlier", "Earlier C"}, {"8", "First. (Continued on next page)", ""}}, [2]float64{10, 31}, [2]float64{32, 51})
	a.Grid[0][2].Label = "table spanning cell"
	a.Grid[1][1].Label, a.Grid[1][1].X0, a.Grid[1][1].X1 = "table spanning cell", 110, 251
	a.Cells = append(a.Cells, a.Grid[0][2], a.Grid[1][1])
	b := rowContinuationPage(1, 70, [][]string{{"", "(Continued from previous page) Last.", ""}, {"9", "Other", "Separate C"}}, [2]float64{10, 31}, [2]float64{32, 51})
	checkOrdinaryContinuation(t, a, b)
}

func TestPR3RejectsDividerMismatchWithPositionFallback(t *testing.T) {
	a := rowContinuationPage(0, 750, [][]string{{"8", "Item", "First. (Continued on next page)"}}, [2]float64{10, 31})
	a.RegionRight = 0 // Valid Positions still establish the table's extent.
	b := rowContinuationPage(1, 70, [][]string{{"", "", "(Continued from previous page) Last."}, {"9", "Other", "Independent"}}, [2]float64{10, 31}, [2]float64{32, 51})
	b.Cells[0].X0, b.Cells[0].X1 = 0, 50
	b.Cells[1].X0, b.Cells[1].X1 = 50, 150
	b.Cells[2].X0, b.Cells[2].X1 = 150, 300
	checkOrdinaryContinuation(t, a, b)
}

func TestPR3MarkersWithDifferentCropScale(t *testing.T) {
	a := rowContinuationPage(0, 750, [][]string{{"R-208", "Repair", "Work recorded. Continued on next page."}}, [2]float64{10, 31})
	b := rowContinuationPage(1, 70, [][]string{{"", "", "Continued from previous page: Remaining narrative."}, {"R-209", "Next job", "Independent"}}, [2]float64{10, 31}, [2]float64{32, 51})
	b.Scale = 2
	b.CropOffX = 160
	for i := range b.Cells {
		b.Cells[i].X0 *= 2
		b.Cells[i].X1 *= 2
	}
	for _, row := range b.Grid {
		for i := range row {
			row[i].X0 *= 2
			row[i].X1 *= 2
		}
	}
	want := [][]string{{"R-208", "Repair", "Work recorded. Continued on next page. Continued from previous page: Remaining narrative."}, {"R-209", "Next job", "Independent"}}
	checkContinuationRows(t, a, b, want)
}

func TestPR3RejectsWriteToGloballyCoveredCell(t *testing.T) {
	a := rowContinuationPage(0, 750, [][]string{{"7", "Earlier", "Earlier C"}, {"8", "Group", "First. (Continued on next page)"}}, [2]float64{10, 31}, [2]float64{32, 51})
	a.Grid[0][2].Label = "table spanning cell"
	a.Grid[1][1].Label, a.Grid[1][1].X0, a.Grid[1][1].X1 = "table spanning cell", 110, 251
	a.Grid[1][2].Label = "table spanning cell"
	a.Cells = append(a.Cells, a.Grid[0][2], a.Grid[1][1], a.Grid[1][2])
	b := rowContinuationPage(1, 70, [][]string{{"", "", "(Continued from previous page) Last."}, {"9", "Other", "Separate C"}}, [2]float64{10, 31}, [2]float64{32, 51})
	checkOrdinaryContinuation(t, a, b)
}

func TestPR3RejectsRowspanWithMissingRowSample(t *testing.T) {
	for _, gap := range []bool{false, true} {
		t.Run(map[bool]string{false: "adjacent", true: "empty row before retained record"}[gap], func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"8", "First. (Continued on next page)", "Existing"}}, [2]float64{10, 31})
			rows := [][]string{{"", "(Continued from previous page) Last.", ""}}
			bands := [][2]float64{{10, 31}}
			if gap {
				rows = append(rows, []string{"", "", ""})
				bands = append(bands, [2]float64{32, 51})
			}
			rows = append(rows, []string{"", "", "Independent spanning text"})
			last := len(rows) - 1
			bands = append(bands, [2]float64{float64(last*20 + 12), float64(last*20 + 31)})
			b := rowContinuationPage(1, 70, rows, bands...)
			b.Grid[0][1].Label, b.Grid[0][1].Y0, b.Grid[0][1].Y1 = "table spanning cell", 5, float64(last*20+21)
			b.Grid[last][2].Label = "table spanning cell"
			b.Cells = append(b.Cells, b.Grid[0][1], b.Grid[last][2])
			checkOrdinaryContinuation(t, a, b)
		})
	}
}

func TestPR3KeepsNextRecordWithSharedAuxiliaryField(t *testing.T) {
	a := rowContinuationPage(0, 750, [][]string{{"序号", "Record ID", "Notes"}, {"8", "North wing", "(1) First."}}, [2]float64{10, 31}, [2]float64{32, 51})
	a.HeaderRows = 1
	b := rowContinuationPage(1, 70, [][]string{{"", "South wing", "(2) Second."}, {"", "", "(3) Third."}, {"9", "East wing", "Next record"}}, [2]float64{10, 51}, [2]float64{52, 71})
	b.Grid[0][1].Label, b.Grid[0][1].Y1 = "table spanning cell", 49
	b.Cells = append(b.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 110, X1: 170, Y0: 15, Y1: 49})
	unplaced := b
	unplaced.Cells = slices.Clone(b.Cells)
	unplaced.Cells[len(b.Cells)-1] = b.Grid[0][1]
	checkOrdinaryContinuation(t, a, unplaced)
	checkContinuationRows(t, a, b, [][]string{
		{"序号", "Record ID", "Notes"},
		{"8", "North wing South wing", "(1) First. (2) Second. (3) Third."},
		{"9", "East wing", "Next record"},
	})
}

func TestPR3RejectsNumberedIDWithOCRPunctuation(t *testing.T) {
	for _, body := range []string{"R-912", "R-912: New region", "R-912:New region", "Ｒ-９１２", "R-912/New region", "Ｒ－９１２：New region", "R-912—New region", "lab‑38:New region", "ａｂｃ－１３：new region"} {
		t.Run(body, func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"No.", "Document", "Notes"}, {"41", "Earlier document", "(3) First."}}, [2]float64{10, 31}, [2]float64{32, 51})
			a.HeaderRows = 1
			b := rowContinuationPage(1, 70, [][]string{{"", body, "(4) Second."}, {"", "", "(5) Third."}, {"42", "Next document", "Independent"}}, [2]float64{10, 51}, [2]float64{52, 71})
			b.Grid[0][1].Label, b.Grid[0][1].Y1 = "table spanning cell", 49
			b.Cells = append(b.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 110, X1: 170, Y0: 15, Y1: 49})
			checkOrdinaryContinuation(t, a, b)
		})
	}
}

func TestPR3RejectsRecordStartsAfterUnicodeWhitespace(t *testing.T) {
	for _, sep := range []string{" ", "\t", "\u2002", "\u2028", "\u2029", "\u0085", "\v"} {
		t.Run(fmt.Sprintf("marker/U+%04X", []rune(sep)[0]), func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"8", "Item", "First. (Continued on next page)"}}, [2]float64{10, 31})
			b := rowContinuationPage(1, 70, [][]string{{"", "", "(Continued from previous page) 42" + sep + "New record"}, {"9", "Other", "Independent group"}}, [2]float64{10, 31}, [2]float64{32, 51})
			checkOrdinaryContinuation(t, a, b)
		})
		t.Run(fmt.Sprintf("numbered/U+%04X", []rune(sep)[0]), func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"No.", "Item", "Notes"}, {"41", "Old document", "(3) First."}}, [2]float64{10, 31}, [2]float64{32, 51})
			a.HeaderRows = 1
			b := rowContinuationPage(1, 70, [][]string{{"", "lab42" + sep + "New document", "(4) Second."}, {"", "", "(5) Third."}, {"42", "Other", "Independent group"}}, [2]float64{10, 51}, [2]float64{52, 71})
			b.Grid[0][1].Label, b.Grid[0][1].Y1 = "table spanning cell", 49
			b.Cells = append(b.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 110, X1: 170, Y0: 15, Y1: 49})
			checkOrdinaryContinuation(t, a, b)
		})
	}
}

func TestPR3StitchesTextWithUnicodeWhitespace(t *testing.T) {
	for _, sep := range []string{"\u2002", "\u2028", "\u2029", "\u0085", "\v"} {
		t.Run(fmt.Sprintf("U+%04X", []rune(sep)[0]), func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"8", "Item", "First. (Continued on next page)"}}, [2]float64{10, 31})
			b := rowContinuationPage(1, 70, [][]string{{"", "", "(Continued from previous page) Additional" + sep + "measurements recorded."}, {"9", "Other", "Independent group"}}, [2]float64{10, 31}, [2]float64{32, 51})
			checkContinuationRows(t, a, b, [][]string{{"8", "Item", "First. (Continued on next page) (Continued from previous page) Additional" + sep + "measurements recorded."}, {"9", "Other", "Independent group"}})
		})
	}
}

func TestPR3RejectsWrappedExplicitIDs(t *testing.T) {
	for _, body := range []string{"# 523 New record", "[ R-123 ] Independent", "【　#　５２３ 】 New record", "#523 New record", "[R-123] Independent", "(R-123) Independent", "batch - 994: New record"} {
		t.Run("marker/"+body, func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"8", "Item", "First. (Continued on next page)"}}, [2]float64{10, 31})
			b := rowContinuationPage(1, 70, [][]string{{"", "", "(Continued from previous page) " + body}, {"9", "Other", "Independent group"}}, [2]float64{10, 31}, [2]float64{32, 51})
			checkOrdinaryContinuation(t, a, b)
		})
		t.Run("outgoing/"+body, func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"8", "Item", body + " (续下页)"}}, [2]float64{10, 31})
			b := rowContinuationPage(1, 70, [][]string{{"", "", "(接上页) Remaining detail"}, {"9", "Next", "Independent"}}, [2]float64{10, 31}, [2]float64{32, 51})
			rebuildContinuationGrid(&a)
			rebuildContinuationGrid(&b)
			checkOrdinaryContinuation(t, a, b)
		})
		t.Run("numbered/"+body, func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"No.", "Document", "Notes"}, {"41", "Earlier document", "(3) First."}}, [2]float64{10, 31}, [2]float64{32, 51})
			a.HeaderRows = 1
			b := rowContinuationPage(1, 70, [][]string{{"", body, "(4) Second."}, {"", "", "(5) Third."}, {"42", "Next document", "Independent"}}, [2]float64{10, 51}, [2]float64{52, 71})
			b.Grid[0][1].Label, b.Grid[0][1].Y1 = "table spanning cell", 49
			b.Cells = append(b.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 110, X1: 170, Y0: 15, Y1: 49})
			checkOrdinaryContinuation(t, a, b)
		})
	}
}

func TestPR3StitchesNonIDPunctuationText(t *testing.T) {
	for _, body := range []string{"[ Note ] Ordinary continuation.", "#hashtag continuation.", "[Note] Ordinary continuation.", "Additional measurements recorded."} {
		t.Run(body, func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"8", "Item", "First. (Continued on next page)"}}, [2]float64{10, 31})
			b := rowContinuationPage(1, 70, [][]string{{"", "", "(Continued from previous page) " + body}, {"9", "Other", "Independent group"}}, [2]float64{10, 31}, [2]float64{32, 51})
			checkContinuationRows(t, a, b, [][]string{{"8", "Item", "First. (Continued on next page) (Continued from previous page) " + body}, {"9", "Other", "Independent group"}})
		})
	}
}

func TestPR3RejectsSourceColspanWithWeakColumnGeometry(t *testing.T) {
	for _, pos := range []float64{215, 265, 280, 0} {
		t.Run(fmt.Sprintf("x=%.0f", pos), func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"8", "Prior narrative. (Continued on next page)", "Prior C"}}, [2]float64{10, 31})
			b := rowContinuationPage(1, 70, [][]string{{"", "(Continued from previous page) Remainder.", ""}, {"9", "Independent narrative", "Next C"}}, [2]float64{10, 31}, [2]float64{32, 51})
			b.Grid[0][1].Label, b.Grid[0][1].X0, b.Grid[0][1].X1 = "table spanning cell", 110, 251
			b.Cells = append(b.Cells, b.Grid[0][1])
			if pos == 0 {
				b.Grid[1][2].Label = "table spanning cell"
				b.Cells = append(b.Cells, b.Grid[1][2])
			} else {
				b.Grid[1][2].X0, b.Grid[1][2].X1 = pos, pos+10
			}
			checkOrdinaryContinuation(t, a, b)
		})
	}
}

func TestPR3StitchesWeakColumnGeometryWithoutSpan(t *testing.T) {
	a := rowContinuationPage(0, 750, [][]string{{"8", "Prior narrative. (Continued on next page)", "Prior C"}}, [2]float64{10, 31})
	b := rowContinuationPage(1, 70, [][]string{{"", "(Continued from previous page) Remainder.", ""}, {"9", "Independent narrative", "Next C"}}, [2]float64{10, 31}, [2]float64{32, 51})
	b.Grid[1][2].X0, b.Grid[1][2].X1 = 265, 275
	checkContinuationRows(t, a, b, [][]string{{"8", "Prior narrative. (Continued on next page) (Continued from previous page) Remainder.", "Prior C"}, {"9", "Independent narrative", "Next C"}})
}

func TestPR3RejectsOverlappingCandidateRowspans(t *testing.T) {
	for _, overlap := range []bool{false, true} {
		t.Run(fmt.Sprintf("overlap=%v", overlap), func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"8", "Group", "First. (Continued on next page)"}}, [2]float64{10, 31})
			b := rowContinuationPage(1, 70, [][]string{{"", "", "(Continued from previous page) Last."}, {"9", "Other", "Independent group"}}, [2]float64{10, 31}, [2]float64{32, 51})
			for i := range b.Grid[1] {
				b.Grid[1][i].Y0, b.Grid[1][i].Y1 = 42, 48
			}
			first := pdf.TSRCell{Label: "table spanning cell", X0: 210, X1: 260, Y0: 10, Y1: 40}
			last := pdf.TSRCell{Label: "table spanning cell", X0: 210, X1: 260, Y0: 41, Y1: 60}
			if overlap {
				last.Y0 = 22
			}
			b.Cells = append(b.Cells, first, last)
			rebuildContinuationGrid(&a)
			rebuildContinuationGrid(&b)
			if overlap {
				checkOrdinaryContinuation(t, a, b)
				return
			}
			checkContinuationRows(t, a, b, [][]string{{"8", "Group", "First. (Continued on next page) (Continued from previous page) Last."}, {"9", "Other", "Independent group"}})
		})
	}
}

func TestPR3RejectsEarlierTargetSpanConflictWithControls(t *testing.T) {
	for _, overlaps := range []bool{false, true} {
		t.Run(fmt.Sprintf("overlaps=%v", overlaps), func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"7", "Prior group", ""}, {"8", "", "First. (Continued on next page)"}}, [2]float64{10, 31}, [2]float64{32, 51})
			b := rowContinuationPage(1, 70, [][]string{{"", "", "(Continued from previous page) Last."}, {"9", "Other", "Independent group"}}, [2]float64{10, 31}, [2]float64{32, 51})
			prior := pdf.TSRCell{Label: "table spanning cell", X0: 110, X1: 170, Y0: 10, Y1: 49}
			if overlaps {
				prior.X1 = 251
			}
			a.Cells = append(a.Cells, prior, pdf.TSRCell{Label: "table spanning cell", X0: 210, X1: 260, Y0: 32, Y1: 51})
			b.Cells = append(b.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 210, X1: 260, Y0: 10, Y1: 31}, pdf.TSRCell{Label: "table spanning cell", X0: 210, X1: 260, Y0: 32, Y1: 51})
			rebuildContinuationGrid(&a)
			rebuildContinuationGrid(&b)
			if overlaps {
				checkOrdinaryContinuation(t, a, b)
				return
			}
			checkContinuationRows(t, a, b, [][]string{{"7", "Prior group", ""}, {"8", "", "First. (Continued on next page) (Continued from previous page) Last."}, {"9", "Other", "Independent group"}})
		})
	}
}

func TestPR3SameOriginSpan(t *testing.T) {
	for _, tc := range []struct {
		name           string
		wideLast, wide bool
	}{
		{"low overlap", false, true}, {"narrow only", false, false}, {"wide then narrow", false, true}, {"narrow then wide", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"8", "Prior narrative. (Continued on next page)", "Prior C"}}, [2]float64{10, 31})
			b := rowContinuationPage(1, 70, [][]string{{"", "(Continued from previous page) Remainder.", ""}, {"9", "Independent narrative", "Next C"}}, [2]float64{10, 31}, [2]float64{32, 51})
			narrow := pdf.TSRCell{Label: "table spanning cell", X0: 110, X1: 160, Y0: 10, Y1: 30}
			wide := pdf.TSRCell{Label: "table spanning cell", X0: 110, X1: 251, Y0: 10, Y1: 30}
			if tc.name == "low overlap" {
				wide.X0 = 149
				narrow.X1 = 151
			}
			if tc.wide && !tc.wideLast {
				b.Cells = append(b.Cells, wide)
			}
			b.Cells = append(b.Cells, narrow)
			if tc.wideLast {
				b.Cells = append(b.Cells, wide)
			}
			rebuildContinuationGrid(&a)
			rebuildContinuationGrid(&b)
			if tc.wide {
				checkOrdinaryContinuation(t, a, b)
				return
			}
			checkContinuationRows(t, a, b, [][]string{{"8", "Prior narrative. (Continued on next page) (Continued from previous page) Remainder.", "Prior C"}, {"9", "Independent narrative", "Next C"}})
		})
	}
}

func TestPR3NumberedSharedMultipleText(t *testing.T) {
	a := rowContinuationPage(0, 750, [][]string{{"序号", "Group", "Notes"}, {"8", "Original", "(1) First."}}, [2]float64{10, 31}, [2]float64{32, 51})
	a.HeaderRows = 1
	b := rowContinuationPage(1, 70, [][]string{{"", "Shared narrative", "(2) Second."}, {"", "Independent narrative", "(3) Third."}, {"9", "Other", "Independent"}}, [2]float64{10, 51}, [2]float64{52, 71})
	b.Grid[0][1].Label = "table spanning cell"
	b.Grid[0][1].Y1 = 49
	b.Cells = append(b.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 110, X1: 170, Y0: 15, Y1: 49})
	checkOrdinaryContinuation(t, a, b)
}

func TestPR3DestinationPhysicalColumn(t *testing.T) {
	a := rowContinuationPage(0, 750, [][]string{{"序号", "Group", "Notes"}, {"8", "", "(1) First."}}, [2]float64{10, 31}, [2]float64{32, 51})
	a.HeaderRows = 1
	a.Grid[1][1] = pdf.TSRCell{X0: 215, X1: 245, Y0: 35, Y1: 43}
	b := rowContinuationPage(1, 70, [][]string{{"", "Shared narrative", "(2) Second."}, {"", "", "(3) Third."}, {"9", "Other", "Independent"}}, [2]float64{10, 51}, [2]float64{52, 71})
	b.Grid[0][1].Label = "table spanning cell"
	b.Grid[0][1].Y1 = 49
	b.Cells = append(b.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 110, X1: 170, Y0: 15, Y1: 49})
	checkOrdinaryContinuation(t, a, b)
}

func TestPR3WriteIntoCoveredLogicalColumnDespiteTextBBox(t *testing.T) {
	a := rowContinuationPage(0, 750, [][]string{{"7", "Other group", "Prior C"}, {"8", "Shared B", "First. (Continued on next page)"}}, [2]float64{10, 31}, [2]float64{32, 51})
	a.Grid[0][2].X0, a.Grid[0][2].X1 = 205, 225
	a.Grid[1][2].X0, a.Grid[1][2].X1 = 270, 290
	a.Grid[1][1].X0, a.Grid[1][1].X1 = 110, 255
	a.Grid[1][1].Label = "table spanning cell"
	a.Cells = append(a.Cells, a.Grid[1][1])
	b := rowContinuationPage(1, 70, [][]string{{"", "", "(Continued from previous page) Last."}, {"9", "Other", "Independent"}}, [2]float64{10, 31}, [2]float64{32, 51})
	checkOrdinaryContinuation(t, a, b)
}

func TestPR3ReverseSpanFallback(t *testing.T) {
	for _, start := range []float64{12, 33} {
		t.Run(fmt.Sprint(start), func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"8", "Item", "First (续下页)"}}, [2]float64{10, 31})
			b := rowContinuationPage(1, 70, [][]string{{"", "", "(接上页) Remaining detail"}, {"9", "", "Separate"}, {"10", "Group", "Other"}}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
			c := &b.Grid[2][1]
			c.Label, c.Y0, c.Y1 = "table spanning cell", start, 69
			b.Cells = append(b.Cells, *c)
			checkOrdinaryContinuation(t, a, b)
		})
	}
}

func TestPR3UnorderedBandCenters(t *testing.T) {
	a := rowContinuationPage(0, 750, [][]string{{"8", "Item", "First (续下页)"}}, [2]float64{10, 31})
	b := rowContinuationPage(1, 70, [][]string{{"", "", "(接上页) Remaining detail"}, {"9", "Next", "Other"}}, [2]float64{16, 25}, [2]float64{10, 16}, [2]float64{32, 51})
	b.Cells[4].X0 = 5
	bands := GridRowBands(b.Cells)
	if len(bands) != 3 || bands[0].Y0 != 16 {
		t.Fatalf("unexpected row bands %v", bands)
	}
	checkOrdinaryContinuation(t, a, b)
}

func TestPR3HeaderWrite(t *testing.T) {
	a := rowContinuationPage(0, 750, [][]string{{"序号", "Group", "Notes"}, {"8", "", "(1) First."}}, [2]float64{10, 31}, [2]float64{32, 51})
	a.HeaderRows = 1
	a.Grid[1][0].Label = "table column header"
	a.Grid[1][1] = pdf.TSRCell{Label: "table column header", X0: 115, X1: 145, Y0: 35, Y1: 43}
	b := rowContinuationPage(1, 70, [][]string{{"", "Shared narrative", "(2) Second."}, {"", "", "(3) Third."}, {"9", "Other", "Independent"}}, [2]float64{10, 51}, [2]float64{52, 71})
	b.Grid[0][1].Label, b.Grid[0][1].Y1 = "table spanning cell", 49
	b.Cells = append(b.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 110, X1: 170, Y0: 15, Y1: 49})
	got := checkOrdinaryContinuation(t, a, b)
	html := ConstructTable(got.Cells, nil, "", &got)
	if !strings.Contains(html, "<td>8</td>") {
		t.Fatalf("record became a header: %s", html)
	}

}

func TestPR3MarkerSubitemSequence(t *testing.T) {
	for _, body := range []string{"(1) Restart", "(3) Gap", "(2) Second; (1) Restart", "(2) Second; (3) Third"} {
		t.Run(body, func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"No.", "Name", "Notes"}, {"8", "Item", "(1) First (续下页)"}}, [2]float64{10, 31}, [2]float64{32, 51})
			a.HeaderRows = 1
			b := rowContinuationPage(1, 70, [][]string{{"", "", "(接上页) " + body}, {"9", "Next", "Independent"}}, [2]float64{10, 31}, [2]float64{32, 51})
			rebuildContinuationGrid(&a)
			rebuildContinuationGrid(&b)
			if body == "(2) Second; (3) Third" {
				checkContinuationRows(t, a, b, [][]string{{"No.", "Name", "Notes"}, {"8", "Item", "(1) First (续下页) (接上页) " + body}, {"9", "Next", "Independent"}})
				return
			}
			checkOrdinaryContinuation(t, a, b)
		})
	}
}

func TestPR3SameWidthDifferentCoveredColumn(t *testing.T) {
	bands := [][2]float64{{10, 31}, {32, 51}}
	a := rowContinuationPage(0, 750, [][]string{{"", "Shared", ""}, {"8", "First (续下页)", "Other"}}, bands...)
	b := rowContinuationPage(1, 70, [][]string{{"", "(接上页) Remaining detail", ""}, {"9", "Next", "Separate"}}, bands...)
	a.Grid[0][1].Label, a.Grid[0][1].X0, a.Grid[0][1].X1 = "table spanning cell", 55, 245
	for _, row := range [][]pdf.TSRCell{a.Grid[1], b.Grid[1]} {
		row[0].X0, row[0].X1 = 25, 45
		row[2].X0, row[2].X1 = 215, 235
	}
	b.Grid[0][0] = pdf.TSRCell{X0: 70, X1: 90, Y0: 15, Y1: 23}
	b.Grid[0][2] = pdf.TSRCell{X0: 250, X1: 280, Y0: 15, Y1: 23}
	before, left := CalSpans(stackGrids(a.Grid, b.Grid))
	after, right := CalSpans(stackGrids(a.Grid, b.Grid[1:]))
	owner := [2]int{0, 1}
	if before[owner] != [2]int{2, 1} || after[owner] != before[owner] || !left[[2]int{0, 0}] || !right[[2]int{0, 2}] {
		t.Fatalf("invalid coverage control %v %v %v %v", before, left, after, right)
	}
	checkOrdinaryContinuation(t, a, b)
}

func TestPR3UnplacedSpan(t *testing.T) {
	for _, side := range []string{"candidate", "target"} {
		t.Run(side, func(t *testing.T) {
			bands := [][2]float64{{10, 31}, {32, 51}}
			a := rowContinuationPage(0, 750, [][]string{{"8", "Item", "First (续下页)"}}, bands[:1]...)
			b := rowContinuationPage(1, 70, [][]string{{"", "", "(接上页) Last"}, {"9", "Other", "Next"}}, bands...)
			span := pdf.TSRCell{Label: "table spanning cell", X0: 215, X1: 245, Y0: 15, Y1: 70}
			page := &b
			if side == "target" {
				a = rowContinuationPage(0, 750, [][]string{{"7", "Earlier", "Prior"}, {"8", "Item", "First (续下页)"}}, bands...)
				page = &a
				span.Y0, span.Y1 = 10, 51
			}
			page.Cells = append(page.Cells, span)
			rebuildContinuationGrid(&a)
			rebuildContinuationGrid(&b)
			checkOrdinaryContinuation(t, a, b)
			if len(new(DeepDocTableBuilder).GroupCells(page.Cells)) != 2 {
				t.Fatal("ordinary grouping dropped the table")
			}
		})
	}
}

func TestPR3OverhangingTextDoesNotExtendHead(t *testing.T) {
	for _, cross := range []bool{true, false} {
		t.Run(fmt.Sprint(cross), func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"8", "Item", "First (续下页)"}}, [2]float64{10, 31})
			b := rowContinuationPage(1, 70, [][]string{{"", "", "(接上页) Last"}, {"9", "Other", "Next"}}, [2]float64{10, 51}, [2]float64{52, 71})
			b.Grid[0][2].Y0, b.Grid[0][2].Y1 = 5, 70
			for i := range b.Grid[1] {
				b.Grid[1][i].Y0, b.Grid[1][i].Y1 = 55, 63
			}
			if cross {
				b.Cells = append(b.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 110, X1: 170, Y0: 10, Y1: 71})
				checkOrdinaryContinuation(t, a, b)
				return
			}
			checkContinuationRows(t, a, b, [][]string{{"8", "Item", "First (续下页) (接上页) Last"}, {"9", "Other", "Next"}})
		})
	}
}

func TestPR3TargetStructuralSpanOutsideText(t *testing.T) {
	for _, tc := range []struct {
		name           string
		x0, x1, y0, y1 float64
	}{
		{"rowspan", 210, 290, 10, 42},
		{"colspan-covered", 110, 290, 32, 42},
		{"colspan-origin", 210, 390, 32, 42},
		{"overlap", 210, 290, 10, 51},
		{"other-column", 110, 190, 10, 42},
		{"no-span", 0, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bands := [][2]float64{{10, 31}, {32, 51}}
			a := rowContinuationPage(0, 750, [][]string{{"7", "Earlier", "Prior", "A"}, {"8", "Item", "First (续下页)", "B"}}, bands...)
			b := rowContinuationPage(1, 70, [][]string{{"", "", "(接上页) Last", ""}, {"9", "Other", "Next", "C"}}, bands...)
			a.Grid[1][2].Y0, a.Grid[1][2].Y1 = 45, 50
			if tc.x1 > 0 {
				a.Cells = append(a.Cells, pdf.TSRCell{Label: "table spanning cell", X0: tc.x0, X1: tc.x1, Y0: tc.y0, Y1: tc.y1})
			}
			if tc.name == "no-span" || tc.name == "other-column" {
				checkContinuationRows(t, a, b, [][]string{{"7", "Earlier", "Prior", "A"}, {"8", "Item", "First (续下页) (接上页) Last", "B"}, {"9", "Other", "Next", "C"}})
				return
			}
			spans, covered := CalSpans(groupCells(a.Cells, true))
			pos := [2]int{1, 2}
			if _, origin := spans[pos]; !origin && !covered[pos] {
				t.Fatal("fixture must span the destination")
			}
			checkOrdinaryContinuation(t, a, b)
		})
	}
}

func TestPR3TargetRequiresUniqueBand(t *testing.T) {
	for _, end := range []float64{30, 39} {
		t.Run(fmt.Sprint(end), func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"7", "Earlier", "Prior"}, {"8", "Item", "First (续下页)"}}, [2]float64{10, end}, [2]float64{32, 51})
			b := rowContinuationPage(1, 70, [][]string{{"", "", "(接上页) Last"}, {"9", "Other", "Next"}}, [2]float64{10, 31}, [2]float64{32, 51})
			mid := (end + 32) / 2
			a.Grid[1][2].Y0, a.Grid[1][2].Y1 = mid-1, mid+1
			checkOrdinaryContinuation(t, a, b)
		})
	}
}

func TestPR3TargetOverlapWithOffsetMidpoint(t *testing.T) {
	for _, withSpan := range []bool{false, true} {
		t.Run(fmt.Sprintf("span=%v", withSpan), func(t *testing.T) {
			a := rowContinuationPage(0, 750, [][]string{{"7", "Earlier", "Prior"}, {"8", "Item", "First (续下页)"}}, [2]float64{30, 41}, [2]float64{42, 71})
			b := rowContinuationPage(1, 70, [][]string{{"", "", "(接上页) Last"}, {"9", "Other", "Next"}}, [2]float64{10, 31}, [2]float64{32, 51})
			for j := range a.Grid[0] {
				a.Grid[0][j].Y0, a.Grid[0][j].Y1 = 31, 38
				a.Grid[1][j].Y0, a.Grid[1][j].Y1 = 50, 60
			}
			// The midpoint is in row 0, but only row 1 meets the annotation overlap threshold.
			a.Grid[1][2].Y0, a.Grid[1][2].Y1 = 5, 69
			if withSpan {
				a.Cells = append(a.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 148, X1: 252, Y0: 53, Y1: 60})
			}
			rebuildContinuationGrid(&a)
			rebuildContinuationGrid(&b)
			_, covered := CalSpans(groupCells(a.Cells, true))
			if dest := a.Grid[1][2]; dest.Text != "First (续下页)" || dest.Label != "" || covered[[2]int{1, 2}] != withSpan {
				t.Fatalf("unexpected native target %+v, coverage %v", dest, covered)
			}
			if withSpan {
				checkOrdinaryContinuation(t, a, b)
				return
			}
			checkContinuationRows(t, a, b, [][]string{{"7", "Earlier", "Prior"}, {"8", "Item", "First (续下页) (接上页) Last"}, {"9", "Other", "Next"}})
		})
	}
}
