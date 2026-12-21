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
	"reflect"
	"slices"
	"strings"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/entity"
)

// These regressions exercise the normal cross-page merge and renderer. The
// logical grid assertions inspect owners, not the placement of OCR text boxes.
func canonicalMergedPair(t *testing.T, left, right pdf.TableItem) pdf.TableItem {
	t.Helper()
	tables := MergeTablesAcrossPages([]pdf.TableItem{left, right}, nil, map[int]float64{0: 842, 1: 842}, nil)
	if len(tables) != 1 || !slices.Equal(mergedTablePages(&tables[0]), []int{0, 1}) {
		t.Fatalf("expected one continued table, got %+v", tables)
	}
	if tables[0].LogicalTable == nil {
		t.Fatal("merged table has no canonical logical table")
	}
	return tables[0]
}

func cloneRegressionItem(item pdf.TableItem) pdf.TableItem {
	item.Cells = slices.Clone(item.Cells)
	item.Grid = slices.Clone(item.Grid)
	for i := range item.Grid {
		item.Grid[i] = slices.Clone(item.Grid[i])
	}
	return item
}

// A rejected or unevidenced seam must take exactly the PR1 path. Build the
// ordinary stack from the raw page grids, using the original header removal
// and cleanup functions, before invoking MergeTablesAcrossPages. Compare
// both the physical Grid (including coordinates and labels) and rendered HTML.
func legacyMergedPair(t *testing.T, left, right pdf.TableItem) pdf.TableItem {
	t.Helper()
	expected, continuation := cloneRegressionItem(left), cloneRegressionItem(right)
	leftHeader, leftOK := tableHeaderOf(&expected)
	rightHeader, rightOK := tableHeaderOf(&continuation)
	if leftOK && rightOK && rightHeader.hasText && leftHeader.text == rightHeader.text {
		continuation.Cells, continuation.Grid = dropTableHeaderRows(continuation, rightHeader.rows)
	}
	expected.Cells = append(expected.Cells, continuation.Cells...)
	if len(expected.Grid) > 0 && len(continuation.Grid) > 0 {
		width := 0
		for _, grid := range [][][]pdf.TSRCell{expected.Grid, continuation.Grid} {
			for _, row := range grid {
				width = max(width, len(row))
			}
		}
		expected.Grid = padGridCols(stackGrids(expected.Grid, continuation.Grid), width)
		if HasText(expected.Grid) {
			expected.Grid = DropAllEmptyRows(expected.Grid)
			expected.Grid = CleanupOrphanColumns(expected.Grid)
			expected.Grid = CleanupOrphanRows(expected.Grid)
		}
	}
	tables := MergeTablesAcrossPages([]pdf.TableItem{left, right}, nil, map[int]float64{0: 842, 1: 842}, nil)
	if len(tables) != 1 || !slices.Equal(mergedTablePages(&tables[0]), []int{0, 1}) {
		t.Fatalf("expected ordinary table join, got %+v", tables)
	}
	got := tables[0]
	if got.LogicalTable != nil {
		t.Fatalf("rejected or unevidenced seam activated PR3: %+v", got.LogicalTable)
	}
	if !reflect.DeepEqual(got.Grid, expected.Grid) {
		t.Fatalf("ordinary PR1 grid changed: got %q, want %q", RowsToStrings(got.Grid), RowsToStrings(expected.Grid))
	}
	rendered := cloneRegressionItem(got)
	gotHTML := ConstructTable(rendered.Cells, nil, "", &rendered)
	wantHTML := ConstructTable(expected.Cells, nil, "", &expected)
	if gotHTML != wantHTML {
		t.Fatalf("ordinary PR1 HTML changed:\ngot %s\nwant %s", gotHTML, wantHTML)
	}
	return got
}

func requireCanonicalOwner(t *testing.T, td *entity.TableData, row, col, rowSpan, colSpan int, content string) {
	t.Helper()
	if td == nil || row < 0 || row >= len(td.Grid) || col < 0 || col >= len(td.Grid[row]) {
		t.Fatalf("missing logical owner at (%d,%d): %+v", row, col, td)
	}
	owner := td.Grid[row][col]
	if owner.Covered || owner.Text != content || max(1, owner.RowSpan) != rowSpan || max(1, owner.ColSpan) != colSpan {
		t.Fatalf("owner (%d,%d) = %+v; want text %q, rowspan %d, colspan %d", row, col, owner, content, rowSpan, colSpan)
	}
	for r := row; r < row+rowSpan; r++ {
		for c := col; c < col+colSpan; c++ {
			if r == row && c == col {
				continue
			}
			if r >= len(td.Grid) || c >= len(td.Grid[r]) {
				t.Fatalf("owner (%d,%d) extends beyond the grid at (%d,%d)", row, col, r, c)
			}
			got := td.Grid[r][c]
			if !got.Covered || got.OriginRow != row || got.OriginCol != col || got.Text != "" {
				t.Fatalf("covered slot (%d,%d) = %+v; want owner (%d,%d) with no duplicate text", r, c, got, row, col)
			}
		}
	}
}

func requireHTML(t *testing.T, item *pdf.TableItem, want ...string) string {
	t.Helper()
	html := ConstructTable(item.Cells, nil, "", item)
	for _, text := range want {
		if !strings.Contains(html, text) {
			t.Fatalf("missing %q in rendered table: %s", text, html)
		}
	}
	return html
}

// REV-01: a learned record ID can be outside the first populated field, even
// on the numbered path. A new field to the left is also an independent ID.
func TestCanonicalProtectsIndependentIDsOnBothRoutes(t *testing.T) {
	const out = " (Continued on next page)"
	const in = "(Continued from previous page) "
	for _, tc := range []struct {
		name        string
		left, right [][]string
	}{
		{
			name:  "nonleading ID with paired markers",
			left:  [][]string{{"North", "A-11", "Prior"}, {"North", "A-12", "First." + out}},
			right: [][]string{{"", "A-13", in + "New record"}},
		},
		{
			name:  "nonleading ID with numbered subitems",
			left:  [][]string{{"North", "A-11", "Prior"}, {"North", "A-12", "(1) First."}},
			right: [][]string{{"", "A-13", "(2) Second; (3) Third."}, {"North", "A-14", "New record"}},
		},
		{
			name:  "new leading ID with numbered subitems",
			left:  [][]string{{"", "8", "(1) First."}},
			right: [][]string{{"B-99", "", "(2) Second; (3) Third."}, {"", "9", "Next"}},
		},
		{
			name:  "new leading ID with both positive evidence routes",
			left:  [][]string{{"", "8", "(1) First." + out}},
			right: [][]string{{"B-99", "", in + "(2) Second; (3) Third."}, {"", "9", "Next"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bands := [][2]float64{{10, 31}, {32, 51}, {52, 71}}
			left := rowContinuationPage(0, 750, tc.left, bands[:len(tc.left)]...)
			right := rowContinuationPage(1, 70, tc.right, bands[:len(tc.right)]...)
			legacyMergedPair(t, left, right)
		})
	}
}

// A rejected candidate retains the original PR1 cleanup decisions. It does
// not protect the candidate rows from ordinary cleanup or absorb the group
// into the previous logical record.
func TestCanonicalRejectedBoundaryUsesLegacyCleanup(t *testing.T) {
	header := []string{"Record ID", "Department", "Value", "Notes"}
	leftRow := []string{"A-12", "North", "10", "First. (Continued on next page)"}
	marker := []string{"", "", "", "(Continued from previous page)"}
	independent := []string{"A-13", "", "", ""}
	next := []string{"A-14", "South", "12", "Next."}
	left := rowContinuationPage(0, 750, [][]string{header, leftRow}, [2]float64{10, 31}, [2]float64{32, 51})
	right := rowContinuationPage(1, 70, [][]string{header, marker, independent, next},
		[2]float64{10, 31}, [2]float64{32, 71}, [2]float64{72, 91})
	left.HeaderRows, right.HeaderRows = 1, 1
	legacyMergedPair(t, left, right)
}

// REV-03: the same logical B+C cell may have text annotated under C on
// one page and under B on the next. R/C compression must preserve both
// owners and marker identity across that physical difference.
func TestCanonicalColspanWithDifferentTextOrigins(t *testing.T) {
	for _, tc := range []struct {
		name, ownerText string
		left, right     []string
	}{
		{
			name:      "paired markers in the spanned cell",
			left:      []string{"8", "", "First. (Continued on next page)"},
			right:     []string{"", "(Continued from previous page) Last.", ""},
			ownerText: "First. (Continued on next page) (Continued from previous page) Last.",
		},
		{
			name:      "paired markers in a different logical cell",
			left:      []string{"8", "", "First", "Notes (Continued on next page)"},
			right:     []string{"", "Second", "", "(Continued from previous page) Last."},
			ownerText: "First Second",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			left := rowContinuationPage(0, 750, [][]string{tc.left}, [2]float64{10, 31})
			right := rowContinuationPage(1, 70, [][]string{tc.right}, [2]float64{10, 31})
			for _, item := range []*pdf.TableItem{&left, &right} {
				item.Cells = append(item.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 100, X1: 300, Y0: 10, Y1: 31})
				rebuildContinuationGrid(item)
			}
			merged := canonicalMergedPair(t, left, right)
			requireCanonicalOwner(t, merged.LogicalTable, 0, 1, 1, 2, tc.ownerText)
			html := requireHTML(t, &merged, "colspan=\"2\">"+tc.ownerText+"</")
			if cell := merged.Grid[0][1]; cell.X0 != 100 || cell.X1 != 300 || cell.Y0 != 10 || cell.Y1 != 31 {
				t.Fatalf("stitched owner did not reuse the destination span rectangle: %+v", cell)
			}
			if len(merged.LogicalTable.Grid) != 1 || strings.Count(html, "<tr>") != 1 {
				t.Fatalf("same logical span did not stitch: %s", html)
			}
		})
	}
}

func TestCanonicalEarlierOrdinaryOwnerRetainsSourceGeometry(t *testing.T) {
	first := rowContinuationPage(0, 750, [][]string{{"1", "", "Shared"}, {"2", "Earlier", "Value"}}, [2]float64{10, 31}, [2]float64{32, 51})
	span := pdf.TSRCell{Label: "table spanning cell", X0: 100, X1: 300, Y0: 10, Y1: 31}
	first.Cells = append(first.Cells, span)
	rebuildContinuationGrid(&first)
	if first.Grid[0][1].Text != "" || first.Grid[0][1].X1 != 0 || first.Grid[0][2].Text != "Shared" {
		t.Fatalf("expected OCR in covered C and no geometry in physical B: %+v", first.Grid[0])
	}
	middle := rowContinuationPage(1, 70, [][]string{{"3", "Issue", "First. (Continued on next page)"}}, [2]float64{10, 31})
	middle.RegionBottom, middle.Positions[0].Bottom = 780, 780
	last := rowContinuationPage(2, 70, [][]string{{"", "", "(Continued from previous page) Last."}, {"4", "Next", "End"}}, [2]float64{10, 31}, [2]float64{32, 51})
	legacyMergedPair(t, cloneRegressionItem(first), cloneRegressionItem(middle))
	for _, narrow := range []bool{false, true} {
		t.Run(map[bool]string{false: "actual R/C", true: "narrow annotation with original TSR span"}[narrow], func(t *testing.T) {
			page := cloneRegressionItem(first)
			if narrow {
				page.Grid[0][2].X0, page.Grid[0][2].X1 = 145, 290
				page.Grid[0][2].Y0, page.Grid[0][2].Y1 = 15, 23
			}
			got := MergeTablesAcrossPages([]pdf.TableItem{page, middle, last}, nil, map[int]float64{0: 842, 1: 842, 2: 842}, nil)
			if len(got) != 1 || got[0].LogicalTable == nil {
				t.Fatal("expected the later seam to accept continuation")
			}
			requireCanonicalOwner(t, got[0].LogicalTable, 0, 1, 1, 2, "Shared")
			requireHTML(t, &got[0], `colspan="2">Shared</`, "First. (Continued on next page) (Continued from previous page) Last.")
			cell := got[0].Grid[0][1]
			if cell.Text != "Shared" || cell.X0 != span.X0 || cell.X1 != span.X1 || cell.Y0 != span.Y0 || cell.Y1 != span.Y1 {
				t.Fatalf("earlier owner's original TSR rectangle was not retained: %+v", cell)
			}
			if page.Grid[0][1].Text != "" || page.Grid[0][1].X1 != 0 {
				t.Fatal("owner projection modified the input physical Grid")
			}
		})
	}
}

func TestCanonicalRetainedOwnerGeometryFollowsOrdinaryCleanup(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{
		{"", "7", "A", "B", "C"},
		{"only", "", "D", "E", ""},
		{"", "", "", "", "orphan"},
		{"", "8", "", "G", "First. (Continued on next page)"},
	}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71}, [2]float64{72, 91})
	right := rowContinuationPage(1, 70, [][]string{
		{"", "", "", "", "(Continued from previous page) Last."},
		{"", "9", "", "Shared", "Next"},
		{"", "10", "T", "K", "Further"},
	}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
	span := pdf.TSRCell{Label: "table spanning cell", X0: 200, X1: 400, Y0: 32, Y1: 51}
	right.Cells = append(right.Cells, span)
	rebuildContinuationGrid(&left)
	rebuildContinuationGrid(&right)
	merged := canonicalMergedPair(t, left, right)
	if len(merged.LogicalTable.Grid) != 5 || len(merged.LogicalTable.Grid[0]) != 4 {
		t.Fatal("expected ordinary orphan row and column removal")
	}
	requireCanonicalOwner(t, merged.LogicalTable, 1, 0, 1, 1, "only")
	requireCanonicalOwner(t, merged.LogicalTable, 1, 3, 1, 1, "orphan")
	requireCanonicalOwner(t, merged.LogicalTable, 3, 1, 1, 2, "Shared")
	requireHTML(t, &merged, `colspan="2">Shared</`)
	cell, covered := merged.Grid[3][1], merged.Grid[3][2]
	if cell.Text != "Shared" || cell.X0 != span.X0 || cell.X1 != span.X1 || cell.Y1-cell.Y0 != span.Y1-span.Y0 || cell.Y0 != covered.Y0 || cell.Y1 != covered.Y1 || cell.Y0 <= left.Grid[3][3].Y1 {
		t.Fatalf("retained owner did not follow row/column deletion and source page shift: owner=%+v covered=%+v", cell, covered)
	}
}

// REV-03: collapse a rowspan wholly inside the consumed group to one owner,
// with its complete shared content appearing exactly once.
func TestCanonicalCollapsedRowspanKeepsOneOwner(t *testing.T) {
	first := []string{"8", "", "First. (Continued on next page)"}
	fragment := []string{"", "Shared", "(Continued from previous page) Last."}
	extra := []string{"", "Shared", "More."}
	next := []string{"9", "", "Next record"}
	left := rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31})
	right := rowContinuationPage(1, 70, [][]string{fragment, extra, next}, [2]float64{10, 51}, [2]float64{52, 71})
	right.Grid[0][1].Label = "table spanning cell"
	right.Grid[0][1].Y0, right.Grid[0][1].Y1 = 10, 51
	merged := canonicalMergedPair(t, left, right)
	requireCanonicalOwner(t, merged.LogicalTable, 0, 1, 1, 1, "Shared")
	requireCanonicalOwner(t, merged.LogicalTable, 1, 1, 1, 1, "")
	html := requireHTML(t, &merged, first[2]+" "+fragment[2]+" "+extra[2], "Next record")
	if len(merged.LogicalTable.Grid) != 2 || strings.Count(html, "Shared") != 1 {
		t.Fatalf("collapsed shared cell must occur once: %s", html)
	}
}

// REV-04: conflicts must compare complete logical shared values, even when
// the words at the raw origins are equal.
func TestCanonicalRejectsConflictingCompleteSharedValues(t *testing.T) {
	for _, tc := range []struct {
		name, leftExtra, rightExtra string
	}{
		{"different covered text on both pages", "Left category", "Right category"},
		{"covered text only on the left", "details", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prior := []string{"7", "Group", "Earlier"}
			first := []string{"8", tc.leftExtra, "First. (Continued on next page)"}
			fragment := []string{"", "Group", "(Continued from previous page) Last."}
			next := []string{"9", tc.rightExtra, "Next record"}
			left := rowContinuationPage(0, 750, [][]string{prior, first}, [2]float64{10, 31}, [2]float64{32, 51})
			right := rowContinuationPage(1, 70, [][]string{fragment, next}, [2]float64{10, 31}, [2]float64{32, 51})
			for _, item := range []*pdf.TableItem{&left, &right} {
				item.Grid[0][1].Label = "table spanning cell"
				item.Grid[0][1].Y0, item.Grid[0][1].Y1 = 10, 51
			}
			legacyMergedPair(t, left, right)
		})
	}
}

// REV-04: the source side also needs a complete ownership collision check.
// Two distinct source owners cannot map to a shared owner covering a later
// independent row simply because both source rows are in the consumed group.
func TestCanonicalRejectsIndependentSourceOwnerCollision(t *testing.T) {
	first := []string{"8", "", "First. (Continued on next page)"}
	fragment := []string{"", "Independent", "(Continued from previous page) Last."}
	extra := []string{"", "Shared", "More."}
	next := []string{"9", "", "Next record"}
	left := rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31})
	right := rowContinuationPage(1, 70, [][]string{fragment, extra, next}, [2]float64{10, 51}, [2]float64{52, 71})
	right.Grid[1][1].Label = "table spanning cell"
	right.Grid[1][1].Y0, right.Grid[1][1].Y1 = 30, 71
	legacyMergedPair(t, left, right)
}

// REV-05: TSR knows about an empty B+C merged cell even though text grouping
// omits its label. Its two slots cannot be populated by independent cells.
func TestCanonicalEmptySpanRejectsIndependentColumns(t *testing.T) {
	earlier := []string{"7", "B", "C", "Prior"}
	first := []string{"8", "", "", "First. (Continued on next page)"}
	left := rowContinuationPage(0, 750, [][]string{earlier, first}, [2]float64{10, 31}, [2]float64{32, 51})
	fragment := []string{"", "Independent B", "Independent C", "(Continued from previous page) Last."}
	next := []string{"9", "Next B", "Next C", "Next"}
	right := rowContinuationPage(1, 70, [][]string{fragment, next}, [2]float64{10, 31}, [2]float64{32, 51})
	left.Cells = append(left.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 110, X1: 299, Y0: 32, Y1: 51})
	rebuildContinuationGrid(&left)
	rebuildContinuationGrid(&right)
	legacyMergedPair(t, left, right)
}

// REV-06: a continuation group is not an independent sample from which to
// infer a new record ID. Existing numbering does not turn arbitrary prose
// following a marker into independent records either.
func TestCanonicalNumberLearningUsesIndependentRecords(t *testing.T) {
	const out = " (Continued on next page)"
	const in = "(Continued from previous page) "
	for _, tc := range []struct {
		name        string
		left, right [][]string
		want        [][]string
		bands       [][2]float64
	}{
		{
			name: "consecutive digits in marker prose",
			left: [][]string{{"Step 1 completed." + out}}, right: [][]string{{in + "Step 2 completed."}},
			want: [][]string{{"Step 1 completed." + out + " " + in + "Step 2 completed."}},
		},
		{
			name: "known inferred ID followed by marker prose",
			left: [][]string{{"A-1"}, {"A-2" + out}}, right: [][]string{{in + "remaining detail."}, {"A-3"}},
			want: [][]string{{"A-1"}, {"A-2" + out + " " + in + "remaining detail."}, {"A-3"}},
		},
		{
			name: "dates in continuation text",
			left: [][]string{{"2026-01-01" + out, "Date range"}}, right: [][]string{{in + "2026-01-02", ""}},
			want: [][]string{{"2026-01-01" + out + " " + in + "2026-01-02", "Date range"}},
		},
		{
			name: "multiple candidate fragments with similar content",
			left: [][]string{{"Task 1" + out, "Checklist"}}, right: [][]string{{in + "Task 2", ""}, {"Task 3", ""}},
			want:  [][]string{{"Task 1" + out + " " + in + "Task 2 Task 3", "Checklist"}},
			bands: [][2]float64{{10, 51}},
		},
		{
			name: "date sequence alone is not sufficient identity evidence",
			left: [][]string{{"2026-01-01", "(1) First"}}, right: [][]string{{"", "(2) Second; (3) Third"}, {"2026-01-02", "New record"}},
			want: [][]string{{"2026-01-01", "(1) First"}, {"", "(2) Second; (3) Third"}, {"2026-01-02", "New record"}},
		},
		{
			name: "earliest unlabelled identifier candidate takes precedence",
			left: [][]string{{"12", "A-11", "Prior"}, {"13", "A-12", "(1) First."}}, right: [][]string{{"", "", "(2) Second; (3) Third."}, {"14", "A-13", "New record"}},
			want: [][]string{{"12", "A-11", "Prior"}, {"13", "A-12", "(1) First. (2) Second; (3) Third."}, {"14", "A-13", "New record"}},
		},
		{
			name: "unique nonleading identifier",
			left: [][]string{{"North", "A-11", "Prior"}, {"North", "A-12", "(1) First."}}, right: [][]string{{"", "", "(2) Second; (3) Third."}, {"North", "A-13", "New record"}},
			want: [][]string{{"North", "A-11", "Prior"}, {"North", "A-12", "(1) First. (2) Second; (3) Third."}, {"North", "A-13", "New record"}},
		},
		{
			name: "same table begins a new identifier prefix",
			left: [][]string{{"A-11", "Prior"}, {"A-12", "Older"}, {"B-1", "(1) New section."}}, right: [][]string{{"", "(2) Second; (3) Third."}, {"B-2", "New record"}},
			want: [][]string{{"A-11", "Prior"}, {"A-12", "Older"}, {"B-1", "(1) New section. (2) Second; (3) Third."}, {"B-2", "New record"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bands := [][2]float64{{10, 31}, {32, 51}, {52, 71}}
			rightBands := tc.bands
			if rightBands == nil {
				rightBands = bands[:len(tc.right)]
			}
			left := rowContinuationPage(0, 750, tc.left, bands[:len(tc.left)]...)
			right := rowContinuationPage(1, 70, tc.right, rightBands...)
			if len(tc.want) == len(tc.left)+len(tc.right) {
				legacyMergedPair(t, left, right)
			} else {
				item := checkContinuationRows(t, left, right, tc.want)
				if item.LogicalTable == nil {
					t.Fatal("accepted continuation has no logical owners")
				}
			}
		})
	}
}

// REV-07: the origin of a rowspan is in the first source row even if its
// full vertical midpoint falls in one of the independently retained rows.
func TestCanonicalMigratesLongRowspan(t *testing.T) {
	first := []string{"8", "", "First. (Continued on next page)"}
	fragment := []string{"", "Shared", "(Continued from previous page) Last."}
	next := []string{"9", "", "Next record"}
	third := []string{"10", "", "Third record"}
	left := rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31})
	right := rowContinuationPage(1, 70, [][]string{fragment, next, third}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
	right.Grid[0][1].Label = "table spanning cell"
	right.Grid[0][1].Y0, right.Grid[0][1].Y1 = 10, 71
	merged := canonicalMergedPair(t, left, right)
	requireCanonicalOwner(t, merged.LogicalTable, 0, 1, 3, 1, "Shared")
	html := requireHTML(t, &merged, "rowspan=\"3\">Shared</", first[2]+" "+fragment[2], "Next record", "Third record")
	if len(merged.LogicalTable.Grid) != 3 || strings.Count(html, "Shared") != 1 {
		t.Fatalf("compatible long rowspan not migrated: %s", html)
	}
}

// REV-08: both pages use the same de-duplicated structural columns. The
// duplicated raw TSR B column must not become a fourth logical column.
func TestCanonicalUsesDeduplicatedTSRColumnIndices(t *testing.T) {
	first := []string{"8", "First (Continued on next page)", "Extra"}
	fragment := []string{"", "(Continued from previous page) Last.", "More"}
	left := rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31})
	right := rowContinuationPage(1, 70, [][]string{fragment}, [2]float64{10, 31})
	for _, item := range []*pdf.TableItem{&left, &right} {
		item.Cells = append(item.Cells, pdf.TSRCell{Label: "table column", X0: 100, X1: 200, Y0: 2, Y1: 31})
		rebuildContinuationGrid(item)
	}
	merged := canonicalMergedPair(t, left, right)
	if len(merged.LogicalTable.Grid) != 1 || len(merged.LogicalTable.Grid[0]) != 3 {
		t.Fatalf("deduplicated three-column structure not preserved: %+v", merged.LogicalTable.Grid)
	}
	requireCanonicalOwner(t, merged.LogicalTable, 0, 1, 1, 1, first[1]+" "+fragment[1])
	requireCanonicalOwner(t, merged.LogicalTable, 0, 2, 1, 1, "Extra More")
	requireHTML(t, &merged, "Extra More")
}

// The ordinary PR1 gate must still reject mismatched raw column detections.
// A logical three-column match cannot promote a rejected table pair to PR3.
func TestCanonicalPreservesOriginalTableColumnGate(t *testing.T) {
	first := []string{"8", "First (Continued on next page)", "Extra"}
	fragment := []string{"", "(Continued from previous page) Last.", "More"}
	left := rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31})
	right := rowContinuationPage(1, 70, [][]string{fragment}, [2]float64{10, 31})
	left.Cells = append(left.Cells, pdf.TSRCell{Label: "table column", X0: 100, X1: 200, Y0: 2, Y1: 31})
	rebuildContinuationGrid(&left)
	rebuildContinuationGrid(&right)
	tables := MergeTablesAcrossPages([]pdf.TableItem{left, right}, nil, map[int]float64{0: 842, 1: 842}, nil)
	if len(tables) != 2 {
		t.Fatalf("original column gate admitted a mismatched pair: got %d tables", len(tables))
	}
}

// REV-09: preserving logical ownership also means that a second render
// cannot reclassify a partially covered, multi-row header.
func TestCanonicalRenderPreservesHeaderAndLogicalOwners(t *testing.T) {
	for _, join := range []bool{false, true} {
		t.Run(map[bool]string{false: "table merge only", true: "row continuation"}[join], func(t *testing.T) {
			header := []string{"ID", "Type", "Value", "Info"}
			second := []string{"Heading one", "Heading two", "First", "Second"}
			leftRows := [][]string{header, second}
			leftBands := [][2]float64{{10, 31}, {32, 51}}
			rightRows := [][]string{{"Id", "Type", "Label", "Description"}}
			if join {
				leftRows = append(leftRows, []string{"8", "Type", "Value", "First. (Continued on next page)"})
				leftBands = append(leftBands, [2]float64{52, 71})
				rightRows = [][]string{{"", "", "", "(Continued from previous page) Last."}}
			}
			left := rowContinuationPage(0, 750, leftRows, leftBands...)
			right := rowContinuationPage(1, 70, rightRows, [2]float64{10, 31})
			for i := range left.Grid[0] {
				left.Grid[0][i].Label = "table header"
			}
			left.Grid[1][0].Label, left.Grid[1][1].Label = "table header", "table header"
			left.Grid[1][2].Label = "table spanning cell"
			left.Grid[1][2].X0, left.Grid[1][2].X1 = 200, 400
			if !join {
				legacyMergedPair(t, left, right)
				return
			}
			merged := canonicalMergedPair(t, left, right)
			requireCanonicalOwner(t, merged.LogicalTable, 1, 2, 1, 2, "First Second")
			snapshot := *merged.LogicalTable
			snapshot.Grid = make([][]entity.TableCell, len(merged.LogicalTable.Grid))
			for r, row := range merged.LogicalTable.Grid {
				snapshot.Grid[r] = slices.Clone(row)
			}
			firstHTML := requireHTML(t, &merged, "First Second")
			secondHTML := ConstructTable(merged.Cells, nil, "", &merged)
			if firstHTML != secondHTML || !reflect.DeepEqual(snapshot, *merged.LogicalTable) {
				t.Fatalf("render modified the canonical model: first=%s second=%s", firstHTML, secondHTML)
			}
		})
	}
}

func TestCanonicalHeaderOnlyPageIsNotConsumed(t *testing.T) {
	header := []string{"Record ID", "Notes (Continued on next page)"}
	rightRow := []string{"", "(Continued from previous page) First data row."}
	left := rowContinuationPage(0, 750, [][]string{header}, [2]float64{10, 31})
	left.HeaderRows = 1
	right := rowContinuationPage(1, 70, [][]string{rightRow}, [2]float64{10, 31})
	merged := legacyMergedPair(t, left, right)
	html := requireHTML(t, &merged, "Notes (Continued on next page)", "First data row.")
	if strings.Count(html, "<tr>") != 2 {
		t.Fatalf("left page's only header was consumed: %s", html)
	}
}

// Numbered continuation intentionally requires at least two consecutive
// following subitems without a paired marker. The three-page version of this
// boundary is also covered by TestMergeTablesAcrossPagesContinuesNumberingAfterMarkerPage.
func TestCanonicalSingleSubitemAloneDoesNotProveContinuation(t *testing.T) {
	first := []string{"8", "(1) First."}
	fragment := []string{"", "(2) Second."}
	next := []string{"9", "Independent third record"}
	legacyMergedPair(t, rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31}),
		rowContinuationPage(1, 70, [][]string{fragment, next}, [2]float64{10, 31}, [2]float64{32, 51}))
}

// A single parser call can contain more than one independent continued table.
// Its dynamically learned ID pattern is local to the actual logical table.
func TestCanonicalNumberPatternIsLocalToTable(t *testing.T) {
	band := [2]float64{10, 31}
	nextBand := [2]float64{32, 51}
	a := rowContinuationPage(0, 750, [][]string{{"A-1", "(1) First A."}}, band)
	b := rowContinuationPage(1, 70, [][]string{{"", "(2) Second A; (3) Third A."}, {"A-2", "Next A"}}, band, nextBand)
	c := rowContinuationPage(3, 750, [][]string{{"B-1", "(1) First B."}}, band)
	d := rowContinuationPage(4, 70, [][]string{{"", "(2) Second B; (3) Third B."}, {"B-2", "Next B"}}, band, nextBand)
	tables := MergeTablesAcrossPages([]pdf.TableItem{a, b, c, d}, nil, map[int]float64{0: 842, 1: 842, 3: 842, 4: 842}, nil)
	if len(tables) != 2 {
		t.Fatalf("table identities crossed page gap: %+v", tables)
	}
	for i, want := range [][][]string{
		{{"A-1", "(1) First A. (2) Second A; (3) Third A."}, {"A-2", "Next A"}},
		{{"B-1", "(1) First B. (2) Second B; (3) Third B."}, {"B-2", "Next B"}},
	} {
		if got := RowsToStrings(tables[i].Grid); !slices.EqualFunc(got, want, slices.Equal) {
			t.Fatalf("table %d has leaked numbering state: got %q, want %q", i, got, want)
		}
	}
}

// Consecutive subitems use the logical source parts of an accumulated record.
// A marker-supported single middle-page item remains evidence for the next seam.
func TestCanonicalNumberedAfterSingleMarkedSubitem(t *testing.T) {
	first := []string{"8", "(1) First. (Continued on next page)"}
	middle := []string{"", "(Continued from previous page) (2) Second. (Continued on next page)"}
	next := []string{"9", "Next"}
	for _, tc := range []struct {
		name, text string
		join       bool
	}{
		{"advances after the middle item", "(3) Third; (4) Fourth", true},
		{"restarts the middle item", "(2) Second; (3) Third", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fragment := []string{"", tc.text}
			left := rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31})
			mid := rowContinuationPage(1, 70, [][]string{middle}, [2]float64{10, 31})
			mid.RegionBottom = 780
			mid.Positions[0].Bottom = 780
			right := rowContinuationPage(2, 70, [][]string{fragment, next}, [2]float64{10, 31}, [2]float64{32, 51})
			merged := MergeTablesAcrossPages([]pdf.TableItem{left, mid, right}, nil, map[int]float64{0: 842, 1: 842, 2: 842}, nil)
			if len(merged) != 1 {
				t.Fatalf("expected one merged table, got %d", len(merged))
			}
			joined := []string{"8", first[1] + " " + middle[1]}
			want := [][]string{joined, fragment, next}
			if tc.join {
				joined[1] += " " + fragment[1]
				want = [][]string{joined, next}
			}
			if rows := RowsToStrings(merged[0].Grid); !slices.EqualFunc(rows, want, slices.Equal) {
				t.Fatalf("rows = %q; want %q", rows, want)
			}
		})
	}
}

// Baseline record boundaries include standalone identifiers in a separately
// detected fragment of the same row band, and skipped IDs in later fields.
func TestCanonicalRetainsStandaloneAndSkippedRecordIDs(t *testing.T) {
	for _, id := range []string{"B", "9.", "9)", "(9)", "A-13"} {
		t.Run(id, func(t *testing.T) {
			first := []string{"First. (Continued on next page)"}
			marker := []string{"(Continued from previous page)"}
			independent := []string{id}
			legacyMergedPair(t, rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31}),
				rowContinuationPage(1, 70, [][]string{marker, independent}, [2]float64{10, 51}))
		})
	}
	prior := []string{"North", "A-11", "Prior"}
	first := []string{"North", "A-12", "First. (Continued on next page)"}
	fragment := []string{"", "A-15", "(Continued from previous page) New record"}
	next := []string{"North", "A-16", "New record"}
	legacyMergedPair(t, rowContinuationPage(0, 750, [][]string{prior, first}, [2]float64{10, 31}, [2]float64{32, 51}),
		rowContinuationPage(1, 70, [][]string{fragment, next}, [2]float64{10, 31}, [2]float64{32, 51}))
}

// A complete numeric ID in the marker's own cell keeps an independent row
// even when there is no preceding consecutive sequence to learn from.
func TestCanonicalMarkerPrefixedNumericRecordBoundary(t *testing.T) {
	const out = " (Continued on next page)"
	const in = "(Continued from previous page) "
	for _, tc := range []struct {
		previous, next string
		join           bool
	}{
		{"8.", "10.", false},
		{"8.", "1.", false},
		{"8)", "10)", false},
		{"8", "10", false},
		{"８．", "１０．", false},
		{"8.", "10 items remain.", true},
		{"8.", "remaining details.", true},
		{"2026-01-01", "2026-01-03", true},
		{"12.50", "14.50", true},
	} {
		t.Run(tc.previous+"/"+tc.next, func(t *testing.T) {
			first := []string{tc.previous + out, "Issue", "First record"}
			fragment := []string{in + tc.next, "Other issue", "Independent record"}
			left := rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31})
			right := rowContinuationPage(1, 70, [][]string{fragment}, [2]float64{10, 31})
			if tc.join {
				checkContinuationRows(t, left, right, [][]string{{first[0] + " " + fragment[0], "Issue Other issue", "First record Independent record"}})
			} else {
				legacyMergedPair(t, left, right)
			}
		})
	}
}

func TestCanonicalMarkerPrefixedNonleadingNumericContent(t *testing.T) {
	first := []string{"8", "8. (Continued on next page)", "First record"}
	fragment := []string{"", "(Continued from previous page) 10.", "More content"}
	checkContinuationRows(t, rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31}),
		rowContinuationPage(1, 70, [][]string{fragment}, [2]float64{10, 31}),
		[][]string{{"8", first[1] + " " + fragment[1], "First record More content"}})
}

func TestCanonicalPrefersEarliestConfirmedNumbering(t *testing.T) {
	const outgoing = "First. (Continued on next page)"
	const incoming = "(Continued from previous page) Last."
	left := rowContinuationPage(0, 750, [][]string{{"A-10", "7", "Earlier"}, {"A-11", "8", "Earlier"}, {"A-12", "100", outgoing}}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
	for _, text := range []string{"more units", "101", "(2)"} {
		t.Run(text, func(t *testing.T) {
			right := rowContinuationPage(1, 70, [][]string{{"", text, incoming}}, [2]float64{10, 31})
			merged := canonicalMergedPair(t, left, right)
			requireCanonicalOwner(t, merged.LogicalTable, 2, 1, 1, 1, "100 "+text)
			requireCanonicalOwner(t, merged.LogicalTable, 2, 2, 1, 1, outgoing+" "+incoming)
		})
	}
	// An empty cell in the confirmed ID column does not make the next
	// populated content column an independent numbering column.
	left = rowContinuationPage(0, 750, [][]string{{"A-10", "North", "Earlier"}, {"A-11", "North", "Earlier"}, {"", "100", outgoing}}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
	right := rowContinuationPage(1, 70, [][]string{{"", "101", incoming}}, [2]float64{10, 31})
	merged := canonicalMergedPair(t, left, right)
	requireCanonicalOwner(t, merged.LogicalTable, 2, 1, 1, 1, "100 101")
	// Both columns supply consecutive values, but only the earlier one
	// establishes the inferred ID. The later field is not a boundary veto.
	left = rowContinuationPage(0, 750, [][]string{{"7", "A-11", "Prior"}, {"8", "A-12", "(1) First."}}, [2]float64{10, 31}, [2]float64{32, 51})
	for _, value := range []string{"A-13", "A-15"} {
		right := rowContinuationPage(1, 70, [][]string{{"", value, "(2) Second; (3) Third."}, {"9", "A-14", "New record"}}, [2]float64{10, 31}, [2]float64{32, 51})
		merged := canonicalMergedPair(t, left, right)
		requireCanonicalOwner(t, merged.LogicalTable, 1, 1, 1, 1, "A-12 "+value)
		requireCanonicalOwner(t, merged.LogicalTable, 1, 2, 1, 1, "(1) First. (2) Second; (3) Third.")
	}
}

func TestCanonicalNumberingEstablishmentAndBoundaryAreSeparate(t *testing.T) {
	// Without consecutive independent records, skipped values alone cannot
	// supply numbered continuation evidence.
	left := rowContinuationPage(0, 750, [][]string{{"A-7", "Prior"}, {"A-9", "Prior"}, {"A-12", "(1) First"}}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
	right := rowContinuationPage(1, 70, [][]string{{"", "(2) Second; (3) Third"}, {"A-15", "Next"}}, [2]float64{10, 31}, [2]float64{32, 51})
	legacyMergedPair(t, left, right)
	// An earlier +1 sequence confirms the ID column. A skipped or restarted
	// value in that column remains a boundary even with a paired marker.
	left = rowContinuationPage(0, 750, [][]string{{"A-10", "Prior"}, {"A-11", "Prior"}, {"A-12", "First. (Continued on next page)"}}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
	for _, number := range []string{"A-15", "A-1", "B. New record", "9)"} {
		right = rowContinuationPage(1, 70, [][]string{{number, "(Continued from previous page) New record"}}, [2]float64{10, 31})
		legacyMergedPair(t, left, right)
	}
	// Confirming a later logical sequence still leaves the existing leading
	// field boundary check applicable to a newly independent leading record.
	left = rowContinuationPage(0, 750, [][]string{{"North", "A-11", "Prior"}, {"North", "A-12", "First. (Continued on next page)"}}, [2]float64{10, 31}, [2]float64{32, 51})
	right = rowContinuationPage(1, 70, [][]string{{"South", "", "(Continued from previous page) New record"}}, [2]float64{10, 31})
	legacyMergedPair(t, left, right)
	left = rowContinuationPage(0, 750, [][]string{{"A-10", "7", "Prior"}, {"A-12", "8", "(1) First"}}, [2]float64{10, 31}, [2]float64{32, 51})
	right = rowContinuationPage(1, 70, [][]string{{"A-15", "", "(2) Second; (3) Third"}, {"A-16", "9", "Next"}}, [2]float64{10, 31}, [2]float64{32, 51})
	legacyMergedPair(t, left, right)
}

// Explicit field labels are read from the same logical owner coordinates
// as the data values even when their source text boxes occupy another slot.
func TestCanonicalUsesLogicalRecordIDHeader(t *testing.T) {
	header := []string{"Department", "", "Record ID", "Response"}
	first := []string{"North", "", "A-12", "First. (Continued on next page)"}
	fragment := []string{"", "B-99", "", "(Continued from previous page) New record"}
	left := rowContinuationPage(0, 750, [][]string{header, first}, [2]float64{10, 31}, [2]float64{32, 51})
	right := rowContinuationPage(1, 70, [][]string{header, fragment}, [2]float64{10, 31}, [2]float64{32, 51})
	left.HeaderRows, right.HeaderRows = 1, 1
	for _, item := range []*pdf.TableItem{&left, &right} {
		for r, row := range item.Grid {
			col := 2
			if item == &right && r == 1 {
				col = 1
			}
			row[col].Label = "table spanning cell"
			row[col].X0, row[col].X1 = 100, 300
		}
	}
	legacyMergedPair(t, left, right)
}

// Nonleading amount fields are ordinary contents without an identifying
// header. Increasing amounts do not supply a record identity.
func TestCanonicalUnlabelledAmountValuesAreNotIDs(t *testing.T) {
	for _, pair := range [][2]string{{"10元", "11元"}, {"USD 10", "USD 11"}, {"2026/1/1", "2026/1/2"}} {
		t.Run(pair[0], func(t *testing.T) {
			first := []string{"8", pair[0], "First. (Continued on next page)"}
			fragment := []string{"", pair[1], "(Continued from previous page) Last."}
			checkContinuationRows(t, rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31}),
				rowContinuationPage(1, 70, [][]string{fragment}, [2]float64{10, 31}),
				[][]string{{"8", pair[0] + " " + pair[1], first[2] + " " + fragment[2]}})
		})
	}
}

// Failed candidate geometry alone cannot activate canonical boundary protection
// for a plain continuation table which would normally use the cleanup path.
func TestCanonicalOrdinaryTableWithAmbiguousHeadUsesLegacyCleanup(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"1", "A", "B", "C"}, {"2", "D", "E", ""}}, [2]float64{10, 31}, [2]float64{32, 51})
	right := rowContinuationPage(1, 70, [][]string{{"", "", "", "unmarked text"}, {"3", "F", "G", "H"}}, [2]float64{32, 51})
	merged := checkContinuationRows(t, left, right, [][]string{{"1", "A", "B", "C"}, {"2", "D", "E", "unmarked text"}, {"3", "F", "G", "H"}})
	if merged.LogicalTable != nil {
		t.Fatalf("ordinary table unexpectedly entered canonical continuation path")
	}
}

// A printed page number is retained, but it is not a data row and must not
// invalidate the destination of an already absorbed logical record.
func TestCanonicalContinuesAfterAbsorbingMiddleDataWithFooter(t *testing.T) {
	first := []string{"8", "First. (Continued on next page)"}
	middle := []string{"", "(Continued from previous page) Middle. (Continued on next page)"}
	footer := []string{"1", ""}
	last := []string{"", "(Continued from previous page) Last."}
	next := []string{"9", "Next"}
	left := rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31})
	mid := rowContinuationPage(1, 70, [][]string{middle, footer}, [2]float64{10, 31})
	mid.RegionBottom, mid.Positions[0].Bottom = 780, 780
	mid.Grid[1][0].Y0 += 65
	mid.Grid[1][0].Y1 += 65
	right := rowContinuationPage(2, 70, [][]string{last, next}, [2]float64{10, 31}, [2]float64{32, 51})
	merged := MergeTablesAcrossPages([]pdf.TableItem{left, mid, right}, nil, map[int]float64{0: 842, 1: 842, 2: 842}, nil)
	if len(merged) != 1 {
		t.Fatalf("expected one merged table, got %d", len(merged))
	}
	want := [][]string{{"8", first[1] + " " + middle[1] + " " + last[1]}, footer, next}
	if rows := RowsToStrings(merged[0].Grid); !slices.EqualFunc(rows, want, slices.Equal) {
		t.Fatalf("rows=%q want=%q", rows, want)
	}
}

// Physical row bands can agree while an earlier or later ragged row changes
// the canonical page width. This conflicts with the seam's column model.
func TestCanonicalRaggedLogicalWidthKeepsRows(t *testing.T) {
	first := []string{"8", "First. (Continued on next page)"}
	fragment := []string{"", "(Continued from previous page) Last."}
	extra := pdf.TSRCell{Text: "Extra", X0: 215, X1: 245, Y0: 15, Y1: 23}
	left := rowContinuationPage(0, 750, [][]string{{"7", "Earlier"}, first}, [2]float64{10, 31}, [2]float64{32, 51})
	right := rowContinuationPage(1, 70, [][]string{fragment}, [2]float64{10, 31})
	left.Grid[0] = append(left.Grid[0], extra)
	legacyMergedPair(t, left, right)

	left = rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31})
	right = rowContinuationPage(1, 70, [][]string{fragment, {"9", "Next"}}, [2]float64{10, 31}, [2]float64{32, 51})
	extra.Y0, extra.Y1 = 35, 43
	right.Grid[1] = append(right.Grid[1], extra)
	legacyMergedPair(t, left, right)
}

// A row-local horizontal span still identifies the candidate row when the
// only other nonempty source cell is a much taller vertical shared owner.
func TestCanonicalRowBandUsesHorizontalOwnerAlongsideRowspan(t *testing.T) {
	first := []string{"8", "", "First. (Continued on next page)", ""}
	fragment := []string{"", "Shared", "(Continued from previous page) Last.", ""}
	next := []string{"9", "", "Other", "B"}
	third := []string{"10", "", "Other", "C"}
	left := rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31})
	right := rowContinuationPage(1, 70, [][]string{fragment, next, third}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
	for _, item := range []*pdf.TableItem{&left, &right} {
		span := &item.Grid[0][2]
		span.Label, span.X0, span.X1 = "table spanning cell", 200, 400
	}
	shared := &right.Grid[0][1]
	shared.Label, shared.Y0, shared.Y1 = "table spanning cell", 10, 71
	merged := canonicalMergedPair(t, left, right)
	requireCanonicalOwner(t, merged.LogicalTable, 0, 1, 3, 1, "Shared")
	requireCanonicalOwner(t, merged.LogicalTable, 0, 2, 1, 2, first[2]+" "+fragment[2])
	if len(merged.LogicalTable.Grid) != 3 {
		t.Fatalf("continuation not consumed: %+v", merged.LogicalTable.Grid)
	}
}

func TestCanonicalLeadingAmountsDoNotProveNumberedContinuation(t *testing.T) {
	for _, pair := range [][2]string{{"10元", "11元"}, {"$10", "$11"}, {"1,000", "1,001"}, {"-10", "-11"}, {"＋10", "＋11"}, {"１，０００", "１，００１"}, {"1，000", "1，001"}, {"－10", "－11"}} {
		t.Run(pair[0], func(t *testing.T) {
			first := []string{pair[0], "(1) First"}
			fragment := []string{"", "(2) Second; (3) Third"}
			next := []string{pair[1], "Next"}
			legacyMergedPair(t, rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31}),
				rowContinuationPage(1, 70, [][]string{fragment, next}, [2]float64{10, 31}, [2]float64{32, 51}))
		})
	}
}

// An ordinary table join with an unrelated span still takes PR1's raw grid
// and cleanup path. Spans alone cannot activate PR3.
func TestCanonicalOrdinaryCleanupWithUnrelatedSpanUsesPR1(t *testing.T) {
	heading := []string{"Header", "B+C", "", "Col4"}
	first := []string{"1", "A", "B", "C"}
	before := []string{"2", "D", "E", ""}
	orphan := []string{"", "", "", "unmarked text"}
	next := []string{"3", "F", "G", "H"}
	left := rowContinuationPage(0, 750, [][]string{heading, first, before}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
	left.Grid[0][1].Label = "table spanning cell"
	left.Grid[0][1].X0, left.Grid[0][1].X1 = 100, 300
	right := rowContinuationPage(1, 70, [][]string{orphan, next}, [2]float64{32, 51})
	merged := legacyMergedPair(t, left, right)
	if len(merged.Grid) != 4 || merged.Grid[2][3].Text != "unmarked text" {
		t.Fatalf("ordinary orphan was not cleaned: %+v", merged.Grid)
	}
}

// Ordinary cleanup may remove a preceding unowned column or row, but the
// canonical owner pointers of a disjoint span must move with the indices.
func TestCanonicalAcceptedSeamRebasesDisjointOwners(t *testing.T) {
	t.Run("column before colspan", func(t *testing.T) {
		first := "First. (Continued on next page)"
		last := "(Continued from previous page) Last."
		left := rowContinuationPage(0, 750, [][]string{{"", "L", "Group", "", "Z"}, {"only", "", "c", "d", "x"}, {"", "8", "c", "d", first}}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
		left.Grid[0][2].Label = "table spanning cell"
		left.Grid[0][2].X0, left.Grid[0][2].X1 = 200, 400
		right := rowContinuationPage(1, 70, [][]string{{"", "", "", "", last}, {"", "9", "c", "d", "x"}, {"", "S", "c", "d", "x"}}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
		merged := canonicalMergedPair(t, left, right)
		requireCanonicalOwner(t, merged.LogicalTable, 0, 1, 1, 2, "Group")
		requireCanonicalOwner(t, merged.LogicalTable, 1, 0, 1, 1, "only")
		requireCanonicalOwner(t, merged.LogicalTable, 2, 0, 1, 1, "8")
		requireCanonicalOwner(t, merged.LogicalTable, 2, 3, 1, 1, first+" "+last)
		if len(merged.LogicalTable.Grid[0]) != 4 {
			t.Fatalf("expected ordinary column removal")
		}
	})
	t.Run("row before rowspan", func(t *testing.T) {
		first := "First. (Continued on next page)"
		last := "(Continued from previous page) Last."
		left := rowContinuationPage(0, 750, [][]string{{"7", "A", "B", "C"}, {"8", "D", "E", ""}, {"", "", "", "orphan"}, {"9", "F", "G", first}}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71}, [2]float64{72, 91})
		right := rowContinuationPage(1, 70, [][]string{{"", "", "", last}, {"10", "Shared", "F", "G"}, {"11", "", "H", "I"}}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
		right.Grid[1][1].Label = "table spanning cell"
		right.Grid[1][1].Y0, right.Grid[1][1].Y1 = 32, 71
		merged := canonicalMergedPair(t, left, right)
		requireCanonicalOwner(t, merged.LogicalTable, 1, 3, 1, 1, "orphan")
		requireCanonicalOwner(t, merged.LogicalTable, 2, 3, 1, 1, first+" "+last)
		requireCanonicalOwner(t, merged.LogicalTable, 3, 1, 2, 1, "Shared")
		if len(merged.LogicalTable.Grid) != 5 {
			t.Fatalf("expected ordinary row removal")
		}
		if actual, original := merged.Grid[3][1], right.Grid[1][1]; actual.X0 != original.X0 || actual.X1 != original.X1 || actual.Y1-actual.Y0 != original.Y1-original.Y0 {
			t.Fatalf("rowspan geometry used auxiliary column bounds instead of the original annotation: actual=%+v original=%+v", actual, original)
		}
	})
}
func TestCanonicalRetainsAlphabeticNonleadingRecordID(t *testing.T) {
	for _, tc := range []struct {
		name, previous, next string
		join                 bool
	}{
		{"independent letter heading", "A", "B", false},
		{"ordinary text with letters", "Task A", "Task B", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := []string{"8", tc.previous, "First. (Continued on next page)"}
			fragment := []string{"", tc.next, "(Continued from previous page) Last."}
			left := rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31})
			right := rowContinuationPage(1, 70, [][]string{fragment}, [2]float64{10, 31})
			if tc.join {
				checkContinuationRows(t, left, right, [][]string{{"8", tc.previous + " " + tc.next, first[2] + " " + fragment[2]}})
			} else {
				legacyMergedPair(t, left, right)
			}
		})
	}
}

// Same-column consecutive values from independent records can establish an
// unlabelled numeric ID outside the first populated field. Candidate-only
// advancing numeric data still cannot create that mode.
func TestCanonicalLearnsNonleadingNumericIDsFromIndependentRecords(t *testing.T) {
	prior := []string{"North", "7", "Prior"}
	first := []string{"North", "8", "First. (Continued on next page)"}
	independent := []string{"", "9", "(Continued from previous page) New record"}
	legacyMergedPair(t, rowContinuationPage(0, 750, [][]string{prior, first}, [2]float64{10, 31}, [2]float64{32, 51}),
		rowContinuationPage(1, 70, [][]string{independent}, [2]float64{10, 31}))
	for _, withHistory := range []bool{false, true} {
		current := []string{"North", "8", "(1) First"}
		fragment := []string{"", "", "(2) Second; (3) Third"}
		next := []string{"North", "9", "Next"}
		before := [][]string{current}
		want := [][]string{{"North", "8", current[2] + " " + fragment[2]}, next}
		leftBands := [][2]float64{{10, 31}}
		if withHistory {
			before = append([][]string{prior}, before...)
			want = append([][]string{prior}, want...)
			leftBands = append(leftBands, [2]float64{32, 51})
		}
		checkContinuationRows(t, rowContinuationPage(0, 750, before, leftBands...),
			rowContinuationPage(1, 70, [][]string{fragment, next}, [2]float64{10, 31}, [2]float64{32, 51}), want)
	}
}

// Orphan cleanup only writes the selected destination slot. A disjoint
// span in the same destination row must not block that ordinary operation.
func TestCanonicalAcceptedSeamCleanupCanFillPlainCellBesideSpan(t *testing.T) {
	header := []string{"H", "A", "B", "C"}
	first := []string{"8", "Group", "", ""}
	orphan := []string{"", "", "", "unmarked text"}
	target := []string{"9", "F", "G", "First. (Continued on next page)"}
	fragment := []string{"", "", "", "(Continued from previous page) Last."}
	next := []string{"10", "A", "B", "C"}
	left := rowContinuationPage(0, 750, [][]string{header, first, orphan, target}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71}, [2]float64{72, 91})
	left.Grid[1][1].Label = "table spanning cell"
	left.Grid[1][1].X0, left.Grid[1][1].X1 = 100, 300
	right := rowContinuationPage(1, 70, [][]string{fragment, next}, [2]float64{10, 31}, [2]float64{32, 51})
	merged := canonicalMergedPair(t, left, right)
	requireCanonicalOwner(t, merged.LogicalTable, 1, 1, 1, 2, "Group")
	requireCanonicalOwner(t, merged.LogicalTable, 1, 3, 1, 1, orphan[3])
	requireCanonicalOwner(t, merged.LogicalTable, 2, 3, 1, 1, target[3]+" "+fragment[3])
	if len(merged.LogicalTable.Grid) != 4 {
		t.Fatalf("ordinary orphan was not cleaned beside span")
	}
}
func TestCanonicalAcceptedSeamCleanupCanRemovePlainColumnBesideSpan(t *testing.T) {
	first := "First. (Continued on next page)"
	last := "(Continued from previous page) Last."
	left := rowContinuationPage(0, 750, [][]string{{"", "Group", "", "Z"}, {"only", "", "c", "x"}, {"", "8", "c", first}}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
	left.Grid[0][1].Label = "table spanning cell"
	left.Grid[0][1].X0, left.Grid[0][1].X1 = 100, 300
	right := rowContinuationPage(1, 70, [][]string{{"", "", "", last}, {"", "9", "c", "x"}, {"", "S", "c", "x"}}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
	merged := canonicalMergedPair(t, left, right)
	requireCanonicalOwner(t, merged.LogicalTable, 0, 0, 1, 2, "Group")
	requireCanonicalOwner(t, merged.LogicalTable, 1, 0, 1, 1, "only")
	requireCanonicalOwner(t, merged.LogicalTable, 2, 0, 1, 1, "8")
	requireCanonicalOwner(t, merged.LogicalTable, 2, 2, 1, 1, first+" "+last)
	if len(merged.LogicalTable.Grid[0]) != 3 {
		t.Fatalf("ordinary column was not cleaned beside span")
	}
}

// A known horizontal owner provides the correspondence when the opposite
// page detects only its single populated covered slot.
func TestCanonicalReusesKnownSpanWhenOtherPageMissesIt(t *testing.T) {
	const out = "First. (Continued on next page)"
	const in = "(Continued from previous page) Last."
	for _, reverse := range []bool{false, true} {
		t.Run(map[bool]string{false: "left owns span", true: "right owns span"}[reverse], func(t *testing.T) {
			first := []string{"8", out, ""}
			fragment := []string{"", "", in}
			if reverse {
				first[1], first[2] = "", out
				fragment[1], fragment[2] = in, ""
			}
			left := rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31})
			right := rowContinuationPage(1, 70, [][]string{fragment}, [2]float64{10, 31})
			owner := &left.Grid[0][1]
			if reverse {
				owner = &right.Grid[0][1]
			}
			owner.Label, owner.X0, owner.X1 = "table spanning cell", 100, 300
			destination := left.Grid[0][1]
			if reverse {
				destination = left.Grid[0][2]
			}
			merged := canonicalMergedPair(t, left, right)
			requireCanonicalOwner(t, merged.LogicalTable, 0, 1, 1, 2, out+" "+in)
			if len(merged.LogicalTable.Grid) != 1 {
				t.Fatalf("known span was not reused")
			}
			requireHTML(t, &merged, `colspan="2">`+out+" "+in)
			if cell := merged.Grid[0][1]; cell.X0 != destination.X0 || cell.X1 != destination.X1 || cell.Y0 != destination.Y0 || cell.Y1 != destination.Y1 {
				t.Fatalf("inherited span lost destination's original rectangle: got %+v want %+v", cell, destination)
			}
		})
	}
	t.Run("independent columns conflict", func(t *testing.T) {
		first := []string{"8", out, ""}
		fragment := []string{"", "Independent B", in}
		left := rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31})
		left.Grid[0][1].Label, left.Grid[0][1].X0, left.Grid[0][1].X1 = "table spanning cell", 100, 300
		right := rowContinuationPage(1, 70, [][]string{fragment}, [2]float64{10, 31})
		legacyMergedPair(t, left, right)
	})
}

func TestCanonicalReusesInheritedOwnerThroughThreePages(t *testing.T) {
	first := []string{"8", "First. (Continued on next page)", ""}
	middle := []string{"", "", "(Continued from previous page) Middle. (Continued on next page)"}
	last := []string{"", "(Continued from previous page) Last.", ""}
	next := []string{"9", "Next", "Other"}
	left := rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31})
	left.Grid[0][1].Label, left.Grid[0][1].X0, left.Grid[0][1].X1 = "table spanning cell", 100, 300
	mid := rowContinuationPage(1, 70, [][]string{middle}, [2]float64{10, 31})
	mid.RegionBottom, mid.Positions[0].Bottom = 780, 780
	right := rowContinuationPage(2, 70, [][]string{last, next}, [2]float64{10, 31}, [2]float64{32, 51})
	merged := MergeTablesAcrossPages([]pdf.TableItem{left, mid, right}, nil, map[int]float64{0: 842, 1: 842, 2: 842}, nil)
	if len(merged) != 1 {
		t.Fatalf("expected continued table, got %d", len(merged))
	}
	requireCanonicalOwner(t, merged[0].LogicalTable, 0, 1, 1, 2, first[1]+" "+middle[2]+" "+last[1])
	if len(merged[0].LogicalTable.Grid) != 2 {
		t.Fatalf("did not reuse known span on third page")
	}
}

func TestCanonicalHistoricalDecimalsAndPercentagesAreNotRecordIDs(t *testing.T) {
	prior := []string{"7", "12.40", "Prior"}
	first := []string{"8", "12.41", "First. (Continued on next page)"}
	fragment := []string{"", "12.42", "(Continued from previous page) Last."}
	next := []string{"9", "12.43", "Next"}
	checkContinuationRows(t, rowContinuationPage(0, 750, [][]string{prior, first}, [2]float64{10, 31}, [2]float64{32, 51}),
		rowContinuationPage(1, 70, [][]string{fragment, next}, [2]float64{10, 31}, [2]float64{32, 51}),
		[][]string{prior, {"8", "12.41 12.42", first[2] + " " + fragment[2]}, next})
	first = []string{"10%", "(1) First"}
	fragment = []string{"", "(2) Second; (3) Third"}
	next = []string{"11%", "Next"}
	legacyMergedPair(t, rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31}),
		rowContinuationPage(1, 70, [][]string{fragment, next}, [2]float64{10, 31}, [2]float64{32, 51}))
}

// A rowspan which originates above the continuation target may have the
// same shared text as an incoming rowspan, but differing horizontal coverage
// would change the ownership of independent records outside the seam.
func TestCanonicalRejectsSharedOwnersWithDifferentHorizontalRanges(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(map[bool]string{false: "earlier narrow owner", true: "incoming narrow owner"}[reverse], func(t *testing.T) {
			prior := []string{"7", "Shared", "", "Earlier"}
			first := []string{"8", "", "", "First. (Continued on next page)"}
			fragment := []string{"", "Shared", "", "(Continued from previous page) Last."}
			next := []string{"9", "", "", "Next"}
			left := rowContinuationPage(0, 750, [][]string{prior, first}, [2]float64{10, 31}, [2]float64{32, 51})
			right := rowContinuationPage(1, 70, [][]string{fragment, next}, [2]float64{10, 31}, [2]float64{32, 51})
			leftWidth, rightWidth := 1, 2
			if reverse {
				leftWidth, rightWidth = 2, 1
			}
			for _, entry := range []struct {
				item  *pdf.TableItem
				width int
			}{{&left, leftWidth}, {&right, rightWidth}} {
				owner := &entry.item.Grid[0][1]
				owner.Label, owner.X0, owner.X1, owner.Y0, owner.Y1 = "table spanning cell", 100, float64(100+100*entry.width), 10, 51
			}
			legacyMergedPair(t, left, right)
		})
	}
}

// Restoring sparse original C indices is required for the canonical
// continuation model. An ordinary table join keeps the legacy compressed
// grid if there is no successful continuation seam.
func TestCanonicalOrdinaryJoinKeepsCompressedGrid(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"A", "", "C"}}, [2]float64{10, 31})
	right := rowContinuationPage(1, 70, [][]string{{"D", "", "F"}}, [2]float64{10, 31})
	for _, item := range []*pdf.TableItem{&left, &right} {
		item.Grid[0] = []pdf.TSRCell{item.Grid[0][0], item.Grid[0][2]}
		item.GridColumnIndices = []int{0, 2}
	}
	merged := checkContinuationRows(t, left, right, [][]string{{"A", "C"}, {"D", "F"}})
	if merged.LogicalTable != nil {
		t.Fatalf("ordinary sparse table has unnecessary logical continuation model")
	}
	html := ConstructTable(merged.Cells, nil, "", &merged)
	if !strings.Contains(html, "<td>D</td><td>F</td>") || strings.Contains(html, "<td></td>") {
		t.Fatalf("ordinary join added a phantom column: %s", html)
	}
}

// The renderer's default first header row is not a detected record boundary.
// With no actual header, ordinary orphan cleanup may fill its plain cell.
func TestCanonicalAcceptedSeamCleanupDoesNotProtectDefaultHeader(t *testing.T) {
	first := []string{"7", "A", "B", ""}
	orphan := []string{"", "", "", "orphan"}
	target := []string{"8", "Earlier", "Value", "First. (Continued on next page)"}
	fragment := []string{"", "", "", "(Continued from previous page) Last."}
	next := []string{"8", "Group", "", "D"}
	third := []string{"9", "E", "F", "G"}
	left := rowContinuationPage(0, 750, [][]string{first, orphan, target}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
	right := rowContinuationPage(1, 70, [][]string{fragment, next, third}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
	right.Grid[1][1].Label, right.Grid[1][1].X0, right.Grid[1][1].X1 = "table spanning cell", 100, 300
	merged := canonicalMergedPair(t, left, right)
	requireCanonicalOwner(t, merged.LogicalTable, 0, 3, 1, 1, orphan[3])
	requireCanonicalOwner(t, merged.LogicalTable, 1, 3, 1, 1, target[3]+" "+fragment[3])
	requireCanonicalOwner(t, merged.LogicalTable, 2, 1, 1, 2, "Group")
	if len(merged.LogicalTable.Grid) != 4 {
		t.Fatalf("default header protected an ordinary orphan")
	}
}

// A candidate identified through the inherited span can still conflict.
// Its rejection must return the sparse source rows to the ordinary cleanup.
func TestCanonicalRejectedInheritedSpanUsesLegacyCleanup(t *testing.T) {
	first := []string{"8", "First. (Continued on next page)", "", "Value"}
	marker := []string{"", "", "(Continued from previous page) Last.", ""}
	independent := []string{"", "Independent B", "", ""}
	next := []string{"9", "Type", "Description", "Value"}
	left := rowContinuationPage(0, 750, [][]string{first}, [2]float64{10, 31})
	left.Grid[0][1].Label, left.Grid[0][1].X0, left.Grid[0][1].X1 = "table spanning cell", 100, 300
	right := rowContinuationPage(1, 70, [][]string{marker, independent, next}, [2]float64{10, 51}, [2]float64{52, 71})
	legacyMergedPair(t, left, right)
}

// PR1-COMP-01: a degenerate TSR column can still provide a distinct C slot
// during ordinary single-page grouping. PR3 cannot filter it out beforehand.
func TestCanonicalPreservesPR1DegenerateColumnGrouping(t *testing.T) {
	cells := []pdf.TSRCell{
		{Label: "table row", X0: 0, X1: 120, Y0: 0, Y1: 25},
		{Label: "table column", X0: 0, X1: 50, Y0: 0, Y1: 25},
		{Label: "table column", X0: 50, X1: 100, Y0: 0, Y1: 25},
		{Label: "table column", X0: 120, X1: 120, Y0: 0, Y1: 25},
	}
	boxes := []pdf.TextBox{
		{Text: "left", X0: 20, X1: 35, Top: 4, Bottom: 12},
		{Text: "middle", X0: 60, X1: 75, Top: 4, Bottom: 12},
		{Text: "edge", X0: 115, X1: 120, Top: 4, Bottom: 12},
	}
	grid := new(DeepDocTableBuilder).GroupCells(cells)
	AnnotateBoxesWithGridAndRows(boxes, grid, AnnotationRowBands(cells))
	want := [][]string{{"left", "middle", "edge"}}
	if len(grid) != 1 || len(grid[0]) != 3 || boxes[0].C != 0 || boxes[1].C != 1 || boxes[2].C != 2 ||
		!slices.EqualFunc(RowsToStrings(GroupBoxesByRC(boxes)), want, slices.Equal) {
		t.Fatalf("PR1 column grouping changed: grid=%+v, indices=%d/%d/%d", grid, boxes[0].C, boxes[1].C, boxes[2].C)
	}
}

// PR1-COMP-02: with no actual continuation, even a known span on an earlier
// page does not replace PR1's renderer. This is the captured baseline HTML
// on deliberately offset page crops, including its ordinary span placement.
func TestCanonicalOrdinarySpanKeepsOriginalRenderPath(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"1", "Shared", ""}, {"2", "Earlier", "Value"}}, [2]float64{10, 31}, [2]float64{32, 51})
	left.Grid[0][1].Label = "table spanning cell"
	left.Grid[0][1].X0, left.Grid[0][1].X1 = 100, 300
	right := rowContinuationPage(1, 70, [][]string{{"3", "Other", "Record"}, {"4", "Next", "End"}}, [2]float64{10, 31}, [2]float64{32, 51})
	right.CropOffX -= 200
	for i := range right.Cells {
		right.Cells[i].X0 += 200
		right.Cells[i].X1 += 200
	}
	for _, row := range right.Grid {
		for j := range row {
			row[j].X0 += 200
			row[j].X1 += 200
		}
	}
	merged := legacyMergedPair(t, left, right)
	requireHTML(t, &merged, `<th colspan="2">1 Shared</th><th></th>`)
}

// PR1-COMP-03: the original orphan-column direction uses raw page crops.
// An unrelated span and a different crop scale must not change that decision
// when there is no actual continuation to process.
func TestCanonicalOrdinaryOrphanColumnKeepsRawCropDecision(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"", "orphan", "", "U", "V"}, {"L1", "", "R1", "P", "Q"}}, [2]float64{10, 31}, [2]float64{32, 51})
	right := rowContinuationPage(1, 70, [][]string{{"L2", "", "R2", "Group", ""}, {"L3", "", "R3", "W", "X"}}, [2]float64{10, 31}, [2]float64{32, 51})
	right.Grid[0][3].Label = "table spanning cell"
	right.Grid[0][3].X0, right.Grid[0][3].X1 = 300, 500
	right.Scale = 2
	right.CropOffX *= 2
	right.CropOffY *= 2
	for i := range right.Cells {
		cell := &right.Cells[i]
		cell.X0 *= 2
		cell.X1 *= 2
		cell.Y0 *= 2
		cell.Y1 *= 2
	}
	for _, row := range right.Grid {
		for i := range row {
			cell := &row[i]
			cell.X0 *= 2
			cell.X1 *= 2
			cell.Y0 *= 2
			cell.Y1 *= 2
		}
	}
	merged := legacyMergedPair(t, left, right)
	want := []string{"orphan", "", "U", "V"}
	if !slices.Equal(RowsToStrings(merged.Grid)[0], want) {
		t.Fatalf("PR1 orphan-column decision changed: %q", RowsToStrings(merged.Grid))
	}
}

// PR1-COMP-04: rejecting a marker group with a new ID cannot protect an
// unrelated orphan row earlier in the same table from PR1 cleanup.
func TestCanonicalRejectedSeamKeepsEarlierOrdinaryCleanup(t *testing.T) {
	header := []string{"Record ID", "Department", "Value", "Notes"}
	prior := []string{"A-10", "North", "10", ""}
	orphan := []string{"", "", "", "ordinary orphan"}
	first := []string{"A-12", "North", "10", "First. (Continued on next page)"}
	marker := []string{"", "", "", "(Continued from previous page)"}
	independent := []string{"A-13", "", "", ""}
	next := []string{"A-14", "South", "12", "Next."}
	left := rowContinuationPage(0, 750, [][]string{header, prior, orphan, first}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71}, [2]float64{72, 91})
	right := rowContinuationPage(1, 70, [][]string{header, marker, independent, next}, [2]float64{10, 31}, [2]float64{32, 71}, [2]float64{72, 91})
	left.HeaderRows, right.HeaderRows = 1, 1
	merged := legacyMergedPair(t, left, right)
	want := [][]string{header, {"A-10", "North", "10", "ordinary orphan"}, first, {"A-13", "", "", marker[3]}, next}
	if !slices.EqualFunc(RowsToStrings(merged.Grid), want, slices.Equal) {
		t.Fatalf("rejected seam changed ordinary cleanup: %q want %q", RowsToStrings(merged.Grid), want)
	}
}

// A successfully stitched sparse record must remain an independent logical
// row, even though the original orphan-row cleanup would merge that text into
// its predecessor. Earlier ordinary orphans still follow the original cleanup.
func TestCanonicalAcceptedSeamProtectsOnlyTargetRow(t *testing.T) {
	first := []string{"", "", "", "First. (Continued on next page)"}
	fragment := []string{"", "", "", "(Continued from previous page) Last."}
	left := rowContinuationPage(0, 750, [][]string{
		{"7", "A", "B", ""}, {"", "", "", "ordinary orphan"}, {"8", "D", "E", ""}, first,
	}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71}, [2]float64{72, 91})
	right := rowContinuationPage(1, 70, [][]string{fragment, {"9", "F", "G", "Next."}}, [2]float64{10, 31}, [2]float64{32, 51})
	merged := canonicalMergedPair(t, left, right)
	if len(merged.LogicalTable.Grid) != 4 {
		t.Fatalf("earlier ordinary orphan or accepted target cleanup changed: %+v", merged.LogicalTable.Grid)
	}
	// The ordinary PR1 distance rule chooses the following row on an equal
	// vertical gap. Compare its unchanged cleanup on the first three rows.
	ordinary := CleanupOrphanRows(cloneRegressionItem(left).Grid[:3])
	if !slices.EqualFunc(RowsToStrings(merged.Grid[:2]), RowsToStrings(ordinary), slices.Equal) {
		t.Fatalf("ordinary row cleanup = %q, want PR1 %q", RowsToStrings(merged.Grid[:2]), RowsToStrings(ordinary))
	}
	requireCanonicalOwner(t, merged.LogicalTable, 1, 3, 1, 1, "ordinary orphan")
	requireCanonicalOwner(t, merged.LogicalTable, 1, 0, 1, 1, "8")
	requireCanonicalOwner(t, merged.LogicalTable, 2, 3, 1, 1, first[3]+" "+fragment[3])
	requireCanonicalOwner(t, merged.LogicalTable, 3, 0, 1, 1, "9")
}

// Rejection at one seam cannot inherit the protection of a different
// successfully continued record in the same table.
func TestCanonicalSeparatesAcceptedAndRejectedSeams(t *testing.T) {
	header := []string{"Record ID", "Department", "Value", "Notes"}
	first := []string{"A-10", "North", "10", "First. (Continued on next page)"}
	fragment := []string{"", "", "", "(Continued from previous page) Last."}
	second := []string{"A-12", "East", "12", "Second. (Continued on next page)"}
	marker := []string{"", "", "", "(Continued from previous page)"}
	independent := []string{"A-13", "", "", ""}
	next := []string{"A-14", "South", "14", "Next."}
	left := rowContinuationPage(0, 750, [][]string{header, first}, [2]float64{10, 31}, [2]float64{32, 51})
	middle := rowContinuationPage(1, 70, [][]string{header, fragment, second}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
	middle.RegionBottom, middle.Positions[0].Bottom = 780, 780
	right := rowContinuationPage(2, 70, [][]string{header, marker, independent, next}, [2]float64{10, 31}, [2]float64{32, 71}, [2]float64{72, 91})
	left.HeaderRows, middle.HeaderRows, right.HeaderRows = 1, 1, 1
	tables := MergeTablesAcrossPages([]pdf.TableItem{left, middle, right}, nil, map[int]float64{0: 842, 1: 842, 2: 842}, nil)
	if len(tables) != 1 || tables[0].LogicalTable == nil {
		t.Fatalf("expected one table with a successful first seam")
	}
	want := [][]string{
		header, {"A-10", "North", "10", first[3] + " " + fragment[3]},
		second, {"A-13", "", "", marker[3]}, next,
	}
	if got := RowsToStrings(tables[0].Grid); !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("mixed accepted/rejected seams = %q, want %q", got, want)
	}
	requireCanonicalOwner(t, tables[0].LogicalTable, 1, 3, 1, 1, want[1][3])
	requireHTML(t, &tables[0], want[1][3], "<td>A-13</td>")
}

func TestCanonicalSplitMarkerNumberedRoute(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"8", "(1) First", ""}}, [2]float64{10, 31})
	right := rowContinuationPage(1, 70, [][]string{{"", "(Continued from", "previous page) (2) Second; (3) Third"}, {"9", "Next", ""}}, [2]float64{10, 31}, [2]float64{32, 51})
	for _, item := range []*pdf.TableItem{&left, &right} {
		item.Cells = append(item.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 100, X1: 300, Y0: 10, Y1: 31})
	}
	lg, ld, _ := prepareLogicalPage(left, left.Grid)
	rg, rd, _ := prepareLogicalPage(right, right.Grid)
	tail, count, _, _ := pageRowContinuation(left, right, lg, rg, ld, rd, left.Positions[0], right.Positions[0], false, true, nil, nil, ld.Grid, nil, map[int]numberPattern{})
	t.Logf("raw %v; logical %q -> %q; plan (%d,%d)", hasPotentialRowContinuation(ld.Grid, ld.Grid, rd.Grid), ld.CellTexts(), rd.CellTexts(), tail, count)
	got := MergeTablesAcrossPages([]pdf.TableItem{left, right}, nil, map[int]float64{0: 842, 1: 842}, nil)
	t.Logf("got pages %d, rows %v, logical table %v", len(got), RowsToStrings(got[0].Grid), got[0].LogicalTable != nil)
	if count != 1 || got[0].LogicalTable == nil {
		t.Fatal("numbered route was screened before logical subitem recognition")
	}
}
func TestCanonicalHistoryRCProse(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"A label", "7", "Prior part"}, {"", "8", "More prior part"}, {"12", "100", "First. (Continued on next page)"}}, [2]float64{10, 51}, [2]float64{52, 71})
	right := rowContinuationPage(1, 70, [][]string{{"", "more units", "(Continued from previous page) Last."}}, [2]float64{10, 31})
	for i := range left.Cells {
		if left.Cells[i].Label == "table row" && left.Cells[i].Y0 == 10 {
			left.Cells[i].X0, left.Cells[i].X1 = 55, 65
		}
	}
	var boxes []pdf.TextBox
	for _, row := range left.Grid {
		for _, cell := range row {
			if cell.Text != "" {
				boxes = append(boxes, pdf.TextBox{Text: cell.Text, X0: cell.X0, X1: cell.X1, Top: cell.Y0, Bottom: cell.Y1})
			}
		}
	}
	structuralGrid := new(DeepDocTableBuilder).GroupCells(left.Cells)
	AnnotateBoxesWithGridAndRows(boxes, structuralGrid, AnnotationRowBands(left.Cells))
	for _, box := range boxes {
		t.Logf("OCR box %q: R=%d C=%d Y=[%.1f,%.1f]", box.Text, box.R, box.C, box.Top, box.Bottom)
		if (box.Text == "7" || box.Text == "8") && box.R != -1 {
			t.Fatal("prior fragment unexpectedly acquired its own independently detected R")
		}
	}
	left.Grid, left.GridColumnIndices = GroupCropBoxesByRCWithColumns(boxes, nil)
	left.Grid = DropAllEmptyRows(left.Grid)
	rebuildContinuationGrid(&right)
	physical, logical, _ := prepareLogicalPage(left, left.Grid)
	for r := 0; r < 2; r++ {
		inside, outside := textInBand(physical[r], logical.Grid, r, left.Cells[3])
		t.Logf("historical logical row %d lies in same TSR band: inside=%v outside=%v", r, inside, outside)
		if !inside || outside {
			t.Fatal("history rows are not fragments inside the same detected physical band")
		}
	}
	control := cloneRegressionItem(left)
	control.Grid = control.Grid[2:]
	heights := map[int]float64{0: 842, 1: 842}
	clean := MergeTablesAcrossPages([]pdf.TableItem{control, right}, nil, heights, nil)
	t.Logf("without historical fragments: rows=%q, PR3=%v", RowsToStrings(clean[0].Grid), clean[0].LogicalTable != nil)
	if clean[0].LogicalTable == nil || len(clean[0].LogicalTable.Grid) != 1 {
		t.Fatal("control without fragments must accept this paired marker")
	}
	got := MergeTablesAcrossPages([]pdf.TableItem{left, right}, nil, heights, nil)
	t.Logf("with historical fragments: rows=%q, PR3=%v", RowsToStrings(got[0].Grid), got[0].LogicalTable != nil)
	if got[0].LogicalTable == nil {
		t.Fatal("paired marker with plain non-ID prose rejected solely because two fragments trained history")
	}
}

func TestCanonicalRejectedGroupProse(t *testing.T) {
	first := rowContinuationPage(0, 750, [][]string{{"A-12", "100", "First. (Continued on next page)"}}, [2]float64{10, 31})
	mid := rowContinuationPage(1, 70, [][]string{{"", "7", "(Continued from previous page) Remaining first"}, {"A-13", "8", "Independent 13"}, {"A-20", "200", "Second. (Continued on next page)"}}, [2]float64{10, 51}, [2]float64{52, 71})
	mid.RegionBottom, mid.Positions[0].Bottom = 780, 780
	last := rowContinuationPage(2, 70, [][]string{{"", "further units", "(Continued from previous page) Last."}}, [2]float64{10, 31})
	fg, fd, _ := prepareLogicalPage(first, first.Grid)
	mg, md, _ := prepareLogicalPage(mid, mid.Grid)
	firstGroupCount := headRowCount(mid, mg, md.Grid)
	if firstGroupCount != 2 {
		t.Fatal("initial candidate group must contain both the continuation fragment and new independent ID")
	}
	initialNumbering := map[int]numberPattern{}
	_, firstCount, _, _ := pageRowContinuation(first, mid, fg, mg, fd, md, first.Positions[0], mid.Positions[0], false, true, nil, nil, fd.Grid, nil, initialNumbering)
	t.Logf("first seam: candidate group count=%d; accepted count=%d; paired markers=%v; independent record=%v", firstGroupCount, firstCount, hasPairedRowMarkers(fd.Grid, md.Grid[:firstGroupCount]), hasIndependentRecord(fd.Grid[0], md.Grid[:firstGroupCount], nil, nil, true))
	if firstCount != 0 {
		t.Fatal("first seam must reject candidate group containing independent A-13")
	}
	control := cloneRegressionItem(mid)
	control.Grid[1][1].Text = "17"
	heights := map[int]float64{0: 842, 1: 842, 2: 842}
	clean := MergeTablesAcrossPages([]pdf.TableItem{first, control, last}, nil, heights, nil)
	t.Logf("same rejected first seam, no 7->8: rows=%q, PR3=%v", RowsToStrings(clean[0].Grid), clean[0].LogicalTable != nil)
	if clean[0].LogicalTable == nil || len(clean[0].LogicalTable.Grid) != 4 {
		t.Fatal("control without the inferred sequence must accept the second marker and preserve prior rejected group")
	}
	got := MergeTablesAcrossPages([]pdf.TableItem{first, mid, last}, nil, heights, nil)
	t.Logf("same seams with 7->8 in rejected group: rows=%q, PR3=%v", RowsToStrings(got[0].Grid), got[0].LogicalTable != nil)
	if got[0].LogicalTable == nil {
		t.Fatal("plain non-ID prose continuation blocked by a sequence learned from the rejected group")
	}
}

func TestCanonicalPossibleEvidenceDoesNotDiscardIndependentHistory(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"A-1", "", "(1) Earlier item"}, {"A-2", "", "Ordinary last row"}}, [2]float64{10, 31}, [2]float64{32, 51})
	right := rowContinuationPage(1, 70, [][]string{{"", "7", "(2) First; (3) Second"}, {"A-4", "8", "First. (Continued on next page)"}}, [2]float64{10, 31}, [2]float64{32, 51})
	lg, ld, _ := prepareLogicalPage(left, left.Grid)
	rg, rd, _ := prepareLogicalPage(right, right.Grid)
	if !hasPotentialRowContinuation(ld.Grid, ld.Grid, rd.Grid) {
		t.Fatal("expected conservative page evidence to allow actual validation")
	}
	_, count, _, candidate := pageRowContinuation(left, right, lg, rg, ld, rd, left.Positions[0], right.Positions[0], false, true, nil, nil, ld.Grid, nil, map[int]numberPattern{})
	if count != 0 || candidate != 0 {
		t.Fatal("ordinary page head became a candidate without actual seam evidence")
	}
	history := continuationRecordHistory([]pdf.TableItem{left, right}, []continuationPage{{index: 1, grid: right.Grid, rows: rg, data: rd, excludedPrefix: candidate}}, 3)
	patterns := map[int]numberPattern{}
	learnNumbering(patterns, nil, history)
	if pattern, ok := patterns[1]; !ok || !pattern.follows("7", "8") {
		t.Fatalf("ordinary independent history lost its numbering evidence: %+v", patterns)
	}
}

func TestCanonicalRejectedOwnerConflictDoesNotTrainNextSeam(t *testing.T) {
	first := rowContinuationPage(0, 750, [][]string{{"A-12", "First. (Continued on next page)", ""}}, [2]float64{10, 31})
	first.Cells = append(first.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 100, X1: 300, Y0: 10, Y1: 31})
	rebuildContinuationGrid(&first)
	mid := rowContinuationPage(1, 70, [][]string{{"", "7", "(Continued from previous page) Remaining"}, {"A-20", "8", "Second. (Continued on next page)"}}, [2]float64{10, 31}, [2]float64{32, 51})
	mid.RegionBottom, mid.Positions[0].Bottom = 780, 780
	last := rowContinuationPage(2, 70, [][]string{{"", "further units", "(Continued from previous page) Last."}}, [2]float64{10, 31})
	fg, fd, _ := prepareLogicalPage(first, first.Grid)
	mg, md, _ := prepareLogicalPage(mid, mid.Grid)
	_, count, _, candidate := pageRowContinuation(first, mid, fg, mg, fd, md, first.Positions[0], mid.Positions[0], false, true, nil, nil, fd.Grid, nil, map[int]numberPattern{})
	if count != 0 || candidate != 1 {
		t.Fatalf("owner conflict must reject one possible fragment without confirming it as an independent record: count=%d candidate=%d", count, candidate)
	}
	for _, value := range []string{"7", "17"} {
		t.Run(value, func(t *testing.T) {
			page := cloneRegressionItem(mid)
			page.Grid[0][1].Text = value
			got := MergeTablesAcrossPages([]pdf.TableItem{first, page, last}, nil, map[int]float64{0: 842, 1: 842, 2: 842}, nil)
			if len(got) != 1 || got[0].LogicalTable == nil || len(got[0].LogicalTable.Grid) != 3 {
				t.Fatalf("rejected owner group blocked the next valid seam: %+v", got)
			}
			requireCanonicalOwner(t, got[0].LogicalTable, 0, 1, 1, 2, "First. (Continued on next page)")
			requireCanonicalOwner(t, got[0].LogicalTable, 1, 1, 1, 1, value)
			requireCanonicalOwner(t, got[0].LogicalTable, 2, 1, 1, 1, "8 further units")
			requireCanonicalOwner(t, got[0].LogicalTable, 2, 2, 1, 1, "Second. (Continued on next page) (Continued from previous page) Last.")
		})
	}
}

func TestCanonicalRejectedNumberedOwnerConflictDoesNotTrainNextSeam(t *testing.T) {
	first := rowContinuationPage(0, 750, [][]string{{"A-12", "(1) First", ""}}, [2]float64{10, 31})
	first.Cells = append(first.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 100, X1: 300, Y0: 10, Y1: 31})
	rebuildContinuationGrid(&first)
	mid := rowContinuationPage(1, 70, [][]string{{"", "7", "(2) Second; (3) Third"}, {"A-13", "8", "Second. (Continued on next page)"}}, [2]float64{10, 31}, [2]float64{32, 51})
	mid.RegionBottom, mid.Positions[0].Bottom = 780, 780
	last := rowContinuationPage(2, 70, [][]string{{"", "further units", "(Continued from previous page) Last."}}, [2]float64{10, 31})
	fg, fd, _ := prepareLogicalPage(first, first.Grid)
	mg, md, _ := prepareLogicalPage(mid, mid.Grid)
	_, count, _, candidate := pageRowContinuation(first, mid, fg, mg, fd, md, first.Positions[0], mid.Positions[0], false, true, nil, nil, fd.Grid, nil, map[int]numberPattern{})
	if count != 0 || candidate != 1 {
		t.Fatalf("numbered candidate owner conflict: count=%d candidate=%d", count, candidate)
	}
	got := MergeTablesAcrossPages([]pdf.TableItem{first, mid, last}, nil, map[int]float64{0: 842, 1: 842, 2: 842}, nil)
	if len(got) != 1 || got[0].LogicalTable == nil || len(got[0].LogicalTable.Grid) != 3 {
		t.Fatalf("rejected numbered owner group blocked the next valid seam: %+v", got)
	}
	requireCanonicalOwner(t, got[0].LogicalTable, 0, 1, 1, 2, "(1) First")
	requireCanonicalOwner(t, got[0].LogicalTable, 1, 1, 1, 1, "7")
	requireCanonicalOwner(t, got[0].LogicalTable, 2, 1, 1, 1, "8 further units")
}
func TestCanonicalSplitMarkerAcrossOneOwner(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"8", "First. (Continued on", "next page)"}}, [2]float64{10, 31})
	right := rowContinuationPage(1, 70, [][]string{{"", "(Continued from", "previous page) Last."}}, [2]float64{10, 31})
	for _, item := range []*pdf.TableItem{&left, &right} {
		item.Cells = append(item.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 100, X1: 300, Y0: 10, Y1: 31})
		rebuildContinuationGrid(item)
	}
	lphys, lmodel, _ := prepareLogicalPage(left, left.Grid)
	rphys, rmodel, _ := prepareLogicalPage(right, right.Grid)
	tail, count, _, _ := pageRowContinuation(left, right, lphys, rphys, lmodel, rmodel, left.Positions[0], right.Positions[0], false, true, nil, nil, lmodel.Grid, nil, map[int]numberPattern{})
	t.Logf("left raw %q, right raw %q, left logical %+v, right logical %+v, direct validation=(%d,%d), potential=%t", RowsToStrings(left.Grid), RowsToStrings(right.Grid), lmodel.Grid, rmodel.Grid, tail, count, hasPotentialRowContinuation(lmodel.Grid, lmodel.Grid, rmodel.Grid))
	got := MergeTablesAcrossPages([]pdf.TableItem{left, right}, nil, map[int]float64{0: 842, 1: 842}, nil)
	if len(got) != 1 || got[0].LogicalTable == nil {
		t.Fatalf("valid paired marks under same known owner were discarded: rows=%q", RowsToStrings(got[0].Grid))
	}
	requireCanonicalOwner(t, got[0].LogicalTable, 0, 1, 1, 2, "First. (Continued on next page) (Continued from previous page) Last.")
}

func TestCanonicalMigratedEmptyPriorOwnerHasGeometry(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"7", "", "Earlier record"}, {"8", "", "First. (Continued on next page)"}}, [2]float64{10, 31}, [2]float64{32, 51})
	right := rowContinuationPage(1, 70, [][]string{{"", "Shared", "(Continued from previous page) Last."}, {"9", "", "Next record"}}, [2]float64{10, 31}, [2]float64{32, 51})
	left.Cells = append(left.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 100, X1: 200, Y0: 10, Y1: 51})
	right.Cells = append(right.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 100, X1: 200, Y0: 10, Y1: 51})
	// Use the real structure annotator and C-index compression on both pages.
	rebuildContinuationGrid(&left)
	rebuildContinuationGrid(&right)
	t.Logf("rebuilt left=%q indices=%v right=%q indices=%v", RowsToStrings(left.Grid), left.GridColumnIndices, RowsToStrings(right.Grid), right.GridColumnIndices)
	merged := canonicalMergedPair(t, left, right)
	requireCanonicalOwner(t, merged.LogicalTable, 0, 1, 3, 1, "Shared")
	t.Logf("before Construct physical=%+v", merged.Grid[0][1])
	requireHTML(t, &merged, "rowspan=\"3\">Shared</")
	if cell := merged.Grid[0][1]; cell.X0 != 100 || cell.X1 != 200 || cell.Y0 != 10 || cell.Y1 != 51 {
		t.Fatalf("migrated prior owner did not retain its original TSR rectangle: %+v", cell)
	}
}

func TestCanonicalMigratedOwnerInShortHistoricalRow(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"7", "Earlier record", ""}, {"8", "First. (Continued on next page)", ""}}, [2]float64{10, 31}, [2]float64{32, 51})
	right := rowContinuationPage(1, 70, [][]string{{"", "(Continued from previous page) Last.", "Shared"}, {"9", "Next record", ""}}, [2]float64{10, 31}, [2]float64{32, 51})
	for _, item := range []*pdf.TableItem{&left, &right} {
		item.Cells = append(item.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 200, X1: 300, Y0: 10, Y1: 51})
	}
	left.Grid[0] = left.Grid[0][:2]
	merged := canonicalMergedPair(t, left, right)
	requireCanonicalOwner(t, merged.LogicalTable, 0, 2, 3, 1, "Shared")
	if cell := merged.Grid[0][2]; cell.Text != "Shared" || cell.X1 <= cell.X0 || cell.Y1 <= cell.Y0 {
		t.Fatalf("short historical row did not restore the changed owner geometry: %+v", cell)
	}
}
func TestCanonicalCombinedUnrelatedRowAndColumnCleanupRebaseMigratedOwner(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{
		{"", "7", "A", "B", "C"},
		{"only", "", "D", "E", ""},
		{"", "", "", "", "orphan"},
		{"", "8", "", "G", "First. (Continued on next page)"},
	}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71}, [2]float64{72, 91})
	right := rowContinuationPage(1, 70, [][]string{
		{"", "", "Shared", "", "(Continued from previous page) Last."},
		{"", "9", "", "H", "Next"},
		{"", "10", "T", "K", "Further"},
	}, [2]float64{10, 31}, [2]float64{32, 51}, [2]float64{52, 71})
	right.Cells = append(right.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 200, X1: 300, Y0: 10, Y1: 51})
	rebuildContinuationGrid(&left)
	rebuildContinuationGrid(&right)
	merged := canonicalMergedPair(t, left, right)
	t.Logf("combined cleanup rows=%q logical=%+v", RowsToStrings(merged.Grid), merged.LogicalTable.Grid)
	if len(merged.LogicalTable.Grid) != 5 || len(merged.LogicalTable.Grid[0]) != 4 {
		t.Fatalf("ordinary row and column removal failed")
	}
	requireCanonicalOwner(t, merged.LogicalTable, 1, 0, 1, 1, "only")
	requireCanonicalOwner(t, merged.LogicalTable, 1, 3, 1, 1, "orphan")
	requireCanonicalOwner(t, merged.LogicalTable, 2, 1, 2, 1, "Shared")
	requireCanonicalOwner(t, merged.LogicalTable, 2, 3, 1, 1, "First. (Continued on next page) (Continued from previous page) Last.")
}
func TestCanonicalEarlierUnrelatedRaggedGrid(t *testing.T) {
	first := rowContinuationPage(0, 750, [][]string{{"1", "Earlier", "Value"}, {"2", "Earlier", "End"}}, [2]float64{10, 31}, [2]float64{32, 51})
	first.Grid[0] = append(first.Grid[0], pdf.TSRCell{Text: "Extra prior cell", X0: 315, X1: 345, Y0: 15, Y1: 23})
	middle := rowContinuationPage(1, 70, [][]string{{"3", "Issue", "First. (Continued on next page)"}}, [2]float64{10, 31})
	middle.RegionBottom, middle.Positions[0].Bottom = 780, 780
	last := rowContinuationPage(2, 70, [][]string{{"", "", "(Continued from previous page) Last."}, {"4", "Next", "End"}}, [2]float64{10, 31}, [2]float64{32, 51})
	heights := map[int]float64{0: 842, 1: 842, 2: 842}
	two := MergeTablesAcrossPages([]pdf.TableItem{cloneRegressionItem(middle), cloneRegressionItem(last)}, nil, heights, nil)
	if len(two) != 1 || two[0].LogicalTable == nil {
		t.Fatalf("two page control did not accept: %+v", two)
	}
	three := MergeTablesAcrossPages([]pdf.TableItem{first, middle, last}, nil, heights, nil)
	if len(three) != 1 || !slices.Equal(mergedTablePages(&three[0]), []int{0, 1, 2}) {
		t.Fatalf("PR1 should join all three pages: %+v", three)
	}
	t.Logf("2->3 independently: %q", RowsToStrings(two[0].Grid))
	t.Logf("1->2->3 with earlier ordinary ragged page: %q; logical=%v", RowsToStrings(three[0].Grid), three[0].LogicalTable != nil)
	if three[0].LogicalTable == nil {
		t.Fatal("unrelated prior row prevents otherwise valid 2->3 continuation")
	}
}

func TestCanonicalOrdinaryAndRejectedFallback(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"1", "L", "R", "End"}, {"2", "M", "N", "First. (Continued on next page)"}}, [2]float64{10, 31}, [2]float64{32, 51})
	right := rowContinuationPage(1, 70, [][]string{{"3", "A", "B", "(Continued from previous page) Other."}, {"4", "Q", "P", "Tail"}}, [2]float64{10, 31}, [2]float64{32, 51})
	legacyMergedPair(t, cloneRegressionItem(left), cloneRegressionItem(right))
	right.Grid[0][3].Text = "Unmarked other"
	legacyMergedPair(t, cloneRegressionItem(left), cloneRegressionItem(right))
	right.Positions[0].Top = 420
	right.RegionTop = 420
	right.Positions[0].Bottom = 450
	right.RegionBottom = 450
	separate := MergeTablesAcrossPages([]pdf.TableItem{left, right}, nil, map[int]float64{0: 842, 1: 842}, nil)
	if len(separate) != 2 || separate[0].LogicalTable != nil || separate[1].LogicalTable != nil {
		t.Fatalf("PR1 should not join: %+v", separate)
	}
}

func TestCanonicalEarlierDegenerateColumn(t *testing.T) {
	first := rowContinuationPage(0, 750, [][]string{{"1", "Earlier", "Value"}, {"2", "Earlier", "End"}}, [2]float64{10, 31}, [2]float64{32, 51})
	// The existing SCOPE-01 single-page behavior preserves this TSR slot
	// for R/C grouping; PR1's table gate deliberately ignores zero-width columns.
	first.Cells = append(first.Cells, pdf.TSRCell{Label: "table column", X0: 300, X1: 300, Y0: 2, Y1: 51})
	first.Grid[0] = append(first.Grid[0], pdf.TSRCell{Text: "edge", X0: 295, X1: 300, Y0: 15, Y1: 23})
	first.Grid[1] = append(first.Grid[1], pdf.TSRCell{})
	first.GridColumnIndices = []int{0, 1, 2, 3}
	middle := rowContinuationPage(1, 70, [][]string{{"3", "Issue", "First. (Continued on next page)"}}, [2]float64{10, 31})
	middle.RegionBottom, middle.Positions[0].Bottom = 780, 780
	last := rowContinuationPage(2, 70, [][]string{{"", "", "(Continued from previous page) Last."}, {"4", "Next", "End"}}, [2]float64{10, 31}, [2]float64{32, 51})
	heights := map[int]float64{0: 842, 1: 842, 2: 842}
	two := MergeTablesAcrossPages([]pdf.TableItem{cloneRegressionItem(middle), cloneRegressionItem(last)}, nil, heights, nil)
	if len(two) != 1 || two[0].LogicalTable == nil {
		t.Fatalf("two page control did not accept: %+v", two)
	}
	three := MergeTablesAcrossPages([]pdf.TableItem{first, middle, last}, nil, heights, nil)
	if len(three) != 1 || !slices.Equal(mergedTablePages(&three[0]), []int{0, 1, 2}) {
		t.Fatalf("PR1 should join all three pages: %+v", three)
	}
	t.Logf("2->3 independently: %q", RowsToStrings(two[0].Grid))
	t.Logf("1->2->3 with earlier degenerate TSR slot: %q; logical=%v", RowsToStrings(three[0].Grid), three[0].LogicalTable != nil)
	if three[0].LogicalTable == nil {
		t.Fatal("unrelated earlier degenerate TSR slot prevents otherwise valid 2->3 continuation")
	}
}

func TestCanonicalMarkerSplitWithinOwner(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"8", "First. (Continued on", "next page)"}}, [2]float64{10, 31})
	right := rowContinuationPage(1, 70, [][]string{{"", "(Continued from previous page) Last.", ""}}, [2]float64{10, 31})
	for _, item := range []*pdf.TableItem{&left, &right} {
		item.Grid[0][1].Label = "table spanning cell"
		item.Grid[0][1].X0, item.Grid[0][1].X1 = 100, 300
	}
	lg, ld, _ := prepareLogicalPage(left, left.Grid)
	rg, rd, _ := prepareLogicalPage(right, right.Grid)
	tail, count, _, _ := pageRowContinuation(left, right, lg, rg, ld, rd, left.Positions[0], right.Positions[0], false, true, nil, nil, ld.Grid, nil, make(map[int]numberPattern))
	if count <= 0 {
		t.Fatalf("logical evidence control did not accept: %v %v (%+v, %+v)", tail, count, ld.Grid, rd.Grid)
	}
	got := MergeTablesAcrossPages([]pdf.TableItem{left, right}, nil, map[int]float64{0: 842, 1: 842}, nil)
	t.Logf("logical evidence accepts (%d,%d); raw initial screen=%v; merged=%q", tail, count, hasPotentialRowContinuation(ld.Grid, ld.Grid, rd.Grid), RowsToStrings(got[0].Grid))
	if len(got) != 1 || got[0].LogicalTable == nil {
		t.Fatal("potential evidence prefilter loses marker split across slots of an existing owner")
	}
}

func TestCanonicalIncomingMarkerSplitWithinOwner(t *testing.T) {
	left := rowContinuationPage(0, 750, [][]string{{"8", "First. (Continued on next page)", ""}}, [2]float64{10, 31})
	right := rowContinuationPage(1, 70, [][]string{{"", "(Continued from", "previous page) Last."}}, [2]float64{10, 31})
	for _, item := range []*pdf.TableItem{&left, &right} {
		item.Cells = append(item.Cells, pdf.TSRCell{Label: "table spanning cell", X0: 100, X1: 300, Y0: 10, Y1: 31})
		rebuildContinuationGrid(item)
	}
	merged := canonicalMergedPair(t, left, right)
	requireCanonicalOwner(t, merged.LogicalTable, 0, 1, 1, 2, "First. (Continued on next page) (Continued from previous page) Last.")
}
