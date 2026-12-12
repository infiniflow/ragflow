package pdf

import (
	"cmp"
	"context"
	"image"
	"reflect"
	"slices"
	"strings"
	"testing"

	tbl "ragflow/internal/deepdoc/parser/pdf/table"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func cropRegion(top, bottom float64) pdf.DLARegion {
	return pdf.DLARegion{X0: 30, X1: 320, Y0: top, Y1: bottom, Label: pdf.LayoutTypeTable}
}

func cropText(x, y float64, text string) pdf.TextBox {
	return pdf.TextBox{X0: x, X1: x + 20, Top: y, Bottom: y + 12, Text: text}
}

// Supply page-space detections; exercise the normal offset, grouping,
// selection and annotation path for each independently recognized crop.
func extractCrops(t *testing.T, boxes []pdf.TextBox, regions []pdf.DLARegion, recognize func(pdf.DLARegion) []pdf.TSRCell) []pdf.TableItem {
	t.Helper()
	doc := &tableRegionAnalyzer{cellsForCrop: func(ctx context.Context) []pdf.TSRCell {
		region, part := ctx.Value(tablePartRegionCtxKey).(pdf.DLARegion)
		if !part {
			region = regions[ctx.Value(tableIdxCtxKey).(int)]
		}
		return recognize(region)
	}}
	p := NewParser(pdf.DefaultParserConfig())
	matches := tbl.MatchTableRegions(boxes, regions, 1)
	items := p.extractPageTables(t.Context(), image.NewGray(image.Rect(0, 0, 360, 680)), boxes, 0, doc, tbl.NewDeepDocTableBuilder(doc), 1, matches)
	// Matching and selection must never publish a source in two tables.
	owners := make(map[[4]float64]int)
	for i, item := range items {
		for _, pos := range item.Positions {
			key := [4]float64{pos.Left, pos.Right, pos.Top, pos.Bottom}
			if prev, ok := owners[key]; ok && prev != i {
				t.Errorf("source %v occurs in tables %d and %d", key, prev, i)
			}
			owners[key] = i
		}
	}
	slices.SortStableFunc(items, func(a, b pdf.TableItem) int { return cmp.Compare(a.RegionTop, b.RegionTop) })
	for _, item := range items {
		t.Logf("page y=%g..%g, sources=%d, rows=%q", item.RegionTop, item.RegionBottom, len(item.Positions), tbl.RowsToStrings(item.Grid))
	}
	return items
}

func cropGrid(rows []float64, edges ...float64) []pdf.TSRCell {
	var cells []pdf.TSRCell
	for _, y := range rows {
		cells = append(cells, pdf.TSRCell{X0: 30, X1: 320, Y0: y - 5, Y1: y + 20, Label: "table row"})
	}
	for i := 1; i < len(edges); i++ {
		cells = append(cells, pdf.TSRCell{X0: edges[i-1], X1: edges[i], Y0: rows[0] - 5, Y1: rows[len(rows)-1] + 20, Label: "table column"})
	}
	return cells
}

func TestTailTrimPreservesFields(t *testing.T) {
	parent, lower := cropRegion(20, 540), cropRegion(380, 540)
	for _, tc := range []struct {
		name   string
		values []pdf.TextBox
		edges  []float64
		want   [][]string
		accept bool
	}{
		{"merge below full header", []pdf.TextBox{cropText(60, 160, "1"), cropText(160, 160, "2"), cropText(219, 160, "3")}, []float64{40, 120, 240, 310}, [][]string{{"A", "B", "C"}, {"1", "2", "3"}, {"end", "", ""}}, false},
		{"move B to vacant C", []pdf.TextBox{cropText(60, 160, "1"), cropText(181, 160, "2")}, []float64{40, 120, 182, 310}, [][]string{{"A", "B", "C"}, {"1", "2", ""}, {"end", "", ""}}, false},
		{"same text different boxes", []pdf.TextBox{cropText(219, 160, "2"), cropText(160, 160, "2")}, []float64{40, 120, 240, 310}, [][]string{{"A", "B", "C"}, {"", "2", "2"}, {"end", "", ""}}, false},
		{"unchanged with contained fragment", []pdf.TextBox{cropText(60, 160, "1"), cropText(160, 160, "2"), cropText(160, 160, "2"), cropText(219, 160, "3")}, []float64{40, 120, 200, 310}, [][]string{{"A", "B", "C"}, {"1", "2", "3"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boxes := []pdf.TextBox{cropText(60, 100, "A"), cropText(160, 100, "B"), cropText(260, 100, "C")}
			boxes = append(boxes, tc.values...)
			boxes = append(boxes, cropText(60, 420, "end"))
			items := extractCrops(t, boxes, []pdf.DLARegion{parent, lower}, func(r pdf.DLARegion) []pdf.TSRCell {
				switch r {
				case parent:
					return cropGrid([]float64{100, 160, 420}, 40, 120, 200, 310)
				case lower:
					return cropGrid([]float64{420})
				default:
					return cropGrid([]float64{100, 160}, tc.edges...)
				}
			})
			if len(items) == 0 || len(items) > 2 || (len(items) == 2) != tc.accept || !reflect.DeepEqual(tbl.RowsToStrings(items[0].Grid), tc.want) {
				t.Fatalf("want trim=%v, first grid=%q", tc.accept, tc.want)
			}
		})
	}
}

func TestTailTrimComparesRetainedRows(t *testing.T) {
	parent, lower := cropRegion(20, 540), cropRegion(380, 540)
	boxes := []pdf.TextBox{cropText(160, 100, "one"), cropText(60, 420, "left"), cropText(160, 420, "right")}
	items := extractCrops(t, boxes, []pdf.DLARegion{parent, lower}, func(r pdf.DLARegion) []pdf.TSRCell {
		switch r {
		case parent:
			return cropGrid([]float64{100, 420}, 40, 120, 310)
		case lower:
			return cropGrid([]float64{420}, 40, 120, 310)
		default:
			return cropGrid([]float64{100})
		}
	})
	if len(items) != 2 || !reflect.DeepEqual(tbl.RowsToStrings(items[0].Grid), [][]string{{"one"}}) ||
		!reflect.DeepEqual(tbl.RowsToStrings(items[1].Grid), [][]string{{"left", "right"}}) ||
		len(items[0].Positions) != 1 || len(items[1].Positions) != 2 {
		t.Fatal("expected one retained field over two independent lower fields")
	}
}

func TestNestedTableCoverage(t *testing.T) {
	outer, middle, upper, lower := cropRegion(20, 630), cropRegion(60, 540), cropRegion(80, 210), cropRegion(380, 490)
	for _, tc := range []struct {
		name    string
		regions []pdf.DLARegion
		extra   string
		split   bool
	}{
		{"flat", []pdf.DLARegion{outer, upper, lower}, "", true},
		{"redundant middle", []pdf.DLARegion{outer, middle, upper, lower}, "", true},
		{"shuffled", []pdf.DLARegion{lower, middle, upper, outer}, "", true},
		{"gap caption", []pdf.DLARegion{middle, lower, outer, upper}, pdf.DLALabelTableCaption, true},
		{"extra body row", []pdf.DLARegion{outer, middle, upper, lower}, pdf.LayoutTypeTable, false},
		{"competing children", []pdf.DLARegion{outer, middle, upper, upper, lower}, "", false},
		{"single original", []pdf.DLARegion{outer}, "", false},
		{"missing lower coverage", []pdf.DLARegion{outer, upper}, "", false},
		{"no usable children", []pdf.DLARegion{outer, upper, lower}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boxes := []pdf.TextBox{cropText(60, 100, "top"), cropText(60, 420, "bottom")}
			if tc.extra != "" {
				gap := cropText(60, 280, "gap")
				gap.LayoutType = tc.extra
				boxes = slices.Insert(boxes, 1, gap)
			}
			items := extractCrops(t, boxes, tc.regions, func(r pdf.DLARegion) []pdf.TSRCell {
				if tc.name == "no usable children" && r != outer {
					return nil
				}
				switch r {
				case upper:
					return cropGrid([]float64{100})
				case lower:
					return cropGrid([]float64{420})
				default:
					return cropGrid([]float64{100, 280, 420})
				}
			})
			if tc.split {
				if len(items) != 2 || !reflect.DeepEqual(tbl.RowsToStrings(items[0].Grid), [][]string{{"top"}}) ||
					!reflect.DeepEqual(tbl.RowsToStrings(items[1].Grid), [][]string{{"bottom"}}) {
					t.Fatal("want two disjoint tables in page order")
				}
				if tc.extra != "" {
					output := tbl.ExtractTableAndReplace(boxes, items)
					if len(output) != 3 || output[1].Text != "gap" || output[1].LayoutType != tc.extra {
						t.Fatalf("missing gap caption: %+v", output)
					}
				}
			} else if len(items) != 1 || len(items[0].Positions) != len(boxes) || len(items[0].Grid) != len(boxes) {
				t.Fatal("ambiguous children must leave one complete table")
			}
		})
	}
}

func TestReplacementChecksEachPart(t *testing.T) {
	parent, upper, lower := cropRegion(20, 620), cropRegion(80, 210), cropRegion(380, 540)
	for _, tc := range []struct {
		name     string
		regions  []pdf.DLARegion
		direct   bool
		degraded pdf.DLARegion
		want     int
	}{
		{"single collapsed", []pdf.DLARegion{parent, upper}, false, upper, 1},
		{"single intact", []pdf.DLARegion{parent, upper}, false, pdf.DLARegion{}, 1},
		{"two children", []pdf.DLARegion{parent, upper, lower}, false, lower, 1},
		{"two outlines", []pdf.DLARegion{parent}, true, cropRegion(20, 210), 1},
		{"reused lower", []pdf.DLARegion{lower, parent}, true, lower, 1},
		{"intact outlines", []pdf.DLARegion{parent}, true, pdf.DLARegion{}, 2},
		{"collapsed trimmed upper", []pdf.DLARegion{parent, cropRegion(380, 620)}, false, cropRegion(20, 380), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boxes := []pdf.TextBox{cropText(60, 100, "A"), cropText(160, 100, "B")}
			single := !tc.direct && len(tc.regions) == 2 && tc.regions[1] == upper
			if !single {
				boxes = append(boxes, cropText(60, 420, "1"), cropText(160, 420, "2"))
			}
			items := extractCrops(t, boxes, tc.regions, func(r pdf.DLARegion) []pdf.TSRCell {
				rows := []float64{100}
				if r.Y0 >= 380 {
					rows = []float64{420}
				} else if r == parent && !single {
					rows = append(rows, 420)
				}
				if r == tc.degraded {
					return cropGrid(rows, 40, 240, 310)
				}
				cells := cropGrid(rows, 40, 120, 310)
				if tc.direct && r == parent {
					cells = append(cells, pdf.TSRCell{X0: 30, X1: 320, Y0: 80, Y1: 210, Label: "table"}, pdf.TSRCell{X0: 30, X1: 320, Y0: 380, Y1: 490, Label: "table"})
				}
				return cells
			})
			var rows [][]string
			for _, item := range items {
				rows = append(rows, tbl.RowsToStrings(item.Grid)...)
			}
			want := [][]string{{"A", "B"}}
			if !single {
				want = append(want, []string{"1", "2"})
			}
			if len(items) != tc.want || !reflect.DeepEqual(rows, want) {
				t.Fatalf("want %d tables with rows %q", tc.want, want)
			}
			if single && tc.degraded != upper && items[0].RegionTop != upper.Y0 {
				t.Fatal("expected intact, tighter detection")
			}
		})
	}
}

func TestTailTrimWithUnrelatedDetection(t *testing.T) {
	regions := []pdf.DLARegion{
		{X0: 0, X1: 100, Y0: 20, Y1: 540, Label: pdf.LayoutTypeTable},
		{X0: 0, X1: 100, Y0: 380, Y1: 540, Label: pdf.LayoutTypeTable},
		{X0: 20, X1: 120, Y0: 380, Y1: 540, Label: pdf.LayoutTypeTable},
	}
	boxes := []pdf.TextBox{
		{X0: 3, X1: 10, Top: 100, Bottom: 112, Text: "upper"},
		{X0: 3, X1: 10, Top: 420, Bottom: 432, Text: "lower"},
		{X0: 105, X1: 115, Top: 460, Bottom: 472, Text: "other"},
	}
	items := extractCrops(t, boxes, regions, func(r pdf.DLARegion) []pdf.TSRCell {
		return []pdf.TSRCell{{X0: r.X0, X1: r.X1, Y0: r.Y0, Y1: r.Y1, Label: "table row"}}
	})
	if len(items) != 3 || items[0].RegionBottom != 380 {
		t.Fatal("want separate upper, lower and independent tables")
	}
	for i, item := range items {
		if len(item.Positions) != 1 || !reflect.DeepEqual(tbl.RowsToStrings(item.Grid), [][]string{{boxes[i].Text}}) {
			t.Fatalf("unexpected ownership for table %d", i)
		}
	}
}

// A large detector can start below the first panel's header. Keeping it
// alongside that panel would emit its body twice. The lower detector's
// coarse columns must not erase the fields visible in the larger crop.
func TestPartialTableCoverKeepsHeaderAndSeparateColumns(t *testing.T) {
	parent, upper, lower := cropRegion(100, 610), cropRegion(80, 230), cropRegion(380, 550)
	boxes := []pdf.TextBox{cropText(60, 82, "A"), cropText(160, 82, "B"),
		cropText(60, 160, "1"), cropText(160, 160, "2"),
		cropText(60, 420, "3"), cropText(160, 420, "4")}
	items := extractCrops(t, boxes, []pdf.DLARegion{lower, parent, upper}, func(r pdf.DLARegion) []pdf.TSRCell {
		switch r {
		case upper:
			return cropGrid([]float64{82, 160}, 40, 120, 240, 310)
		case lower:
			return cropGrid([]float64{420}, 40, 240, 310)
		default:
			return cropGrid([]float64{160, 420}, 40, 120, 240, 310)
		}
	})
	if len(items) != 2 || len(items[0].Positions) != 4 || len(items[1].Positions) != 2 ||
		!reflect.DeepEqual(tbl.RowsToStrings(items[0].Grid), [][]string{{"A", "B"}, {"1", "2"}}) ||
		!reflect.DeepEqual(tbl.RowsToStrings(items[1].Grid), [][]string{{"3", "4"}}) {
		t.Fatal("expected two complete, disjoint tables with original fields")
	}

	// A divider borrowed from the parent is not independent evidence
	// that the next page repeats the lower panel's columns.
	next := extractCrops(t, []pdf.TextBox{cropText(60, 82, "5"), cropText(160, 82, "6")},
		[]pdf.DLARegion{upper}, func(pdf.DLARegion) []pdf.TSRCell {
			return cropGrid([]float64{82}, 40, 120, 240, 310)
		})[0]
	// No header was flagged by TSR on either page.
	items[1].HeaderRows, next.HeaderRows = 0, 0
	next.Page = 1
	for i := range next.Positions {
		next.Positions[i].PageNumbers = []int{1}
	}
	merged := tbl.MergeTablesAcrossPages(append(items, next), nil, map[int]float64{0: 580}, nil)
	if len(merged) != 3 {
		t.Fatalf("inferred columns joined distinct panels across pages, got %d tables", len(merged))
	}
}

func TestPartialTableCoverKeepsWideFields(t *testing.T) {
	parent, upper, lower := cropRegion(100, 610), cropRegion(80, 230), cropRegion(380, 550)
	wide := cropText(60, 420, "wide value")
	wide.X1 = 170 // Covers both column centers but belongs to the left field.
	boxes := []pdf.TextBox{
		cropText(50, 82, "Heading A"), cropText(175, 82, "Heading B"),
		cropText(50, 160, "A"), cropText(175, 160, "B"),
		wide, cropText(175, 420, "right value"),
		cropText(50, 470, "anchor A"), cropText(175, 470, "anchor B"),
	}
	for i := range boxes {
		boxes[i].LayoutType = pdf.LayoutTypeTable
		boxes[i].HasPageNumber = true
	}
	infer := func(r pdf.DLARegion) []pdf.TSRCell {
		switch r {
		case upper:
			return cropGrid([]float64{82, 160}, 40, 120, 200, 310)
		case lower:
			return cropGrid([]float64{420, 470}, 10, 82, 200, 310)
		default:
			return cropGrid([]float64{160, 420, 470}, 40, 120, 200, 310)
		}
	}
	control := extractCrops(t, slices.Clone(boxes), []pdf.DLARegion{parent}, infer)
	want := [][]string{{"wide value", "right value"}, {"anchor A", "anchor B"}}
	if len(control) != 1 || !reflect.DeepEqual(tbl.RowsToStrings(control[0].Grid)[1:], want) {
		t.Fatal("expected two distinct source fields in the parent")
	}
	items := extractCrops(t, boxes, []pdf.DLARegion{parent, upper, lower}, infer)
	if len(items) != 2 || len(items[0].Positions) != 4 || len(items[1].Positions) != 4 ||
		!reflect.DeepEqual(tbl.RowsToStrings(items[1].Grid), want) {
		t.Fatal("expected separate fields and one owner per source")
	}
	out := tbl.ExtractTableAndReplace(boxes, items)
	if len(out) != 2 || !strings.Contains(out[0].Text, "<th>Heading A</th><th>Heading B</th>") ||
		!strings.Contains(out[1].Text, "<th>wide value</th><th>right value</th>") {
		t.Fatalf("unexpected rendered panels: %+v", out)
	}
}

func TestReplacementPreservesRenderedCells(t *testing.T) {
	parent, child := cropRegion(20, 620), cropRegion(80, 230)
	horizontal := pdf.TSRCell{X0: 40, X1: 240, Y0: 155, Y1: 180, Label: "table spanning cell"}
	vertical := pdf.TSRCell{X0: 40, X1: 120, Y0: 95, Y1: 180, Label: "table spanning cell"}
	for _, tc := range []struct {
		name   string
		span   pdf.TSRCell
		value  string
		shared bool
	}{
		{"colspan", horizontal, "measure two", false},
		{"equal text", horizontal, "measure one", false},
		{"rowspan", vertical, "measure two", false},
		{"same span in both", horizontal, "measure two", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boxes := []pdf.TextBox{cropText(60, 100, "Field A"), cropText(160, 100, "Field B"),
				cropText(60, 160, "measure one"), cropText(160, 160, tc.value)}
			for i := range boxes {
				boxes[i].LayoutType = pdf.LayoutTypeTable
				boxes[i].HasPageNumber = true
			}
			infer := func(r pdf.DLARegion) []pdf.TSRCell {
				cells := cropGrid([]float64{100, 160}, 40, 120, 240)
				if r == child || tc.shared {
					cells = append(cells, tc.span)
				}
				return cells
			}
			control := slices.Clone(boxes)
			original := tbl.ExtractTableAndReplace(control, extractCrops(t, control, []pdf.DLARegion{parent}, infer))
			want := "<td>measure one</td><td>" + tc.value + "</td>"
			wantTop := parent.Y0
			if tc.shared {
				want = `<td colspan="2">measure one measure two</td>`
				wantTop = child.Y0
			}
			if len(original) != 1 || !strings.Contains(original[0].Text, want) {
				t.Fatalf("unexpected parent HTML: %+v", original)
			}
			items := extractCrops(t, boxes, []pdf.DLARegion{parent, child}, infer)
			out := tbl.ExtractTableAndReplace(boxes, items)
			if len(items) != 1 || items[0].RegionTop != wantTop || len(out) != 1 || out[0].Text != original[0].Text {
				t.Fatalf("expected crop at %g and unchanged HTML %q, got %+v", wantTop, original[0].Text, out)
			}
		})
	}
}

func TestPartialCoverRejectsNewSpanWithoutDuplicatingBody(t *testing.T) {
	parent, upper, lower := cropRegion(100, 610), cropRegion(80, 230), cropRegion(380, 550)
	boxes := []pdf.TextBox{cropText(60, 82, "heading"), cropText(60, 160, "first"), cropText(175, 160, "second"),
		cropText(60, 420, "code"), cropText(175, 420, "amount"),
		cropText(60, 470, "item"), cropText(175, 470, "price")}
	for i := range boxes {
		boxes[i].LayoutType = pdf.LayoutTypeTable
		boxes[i].HasPageNumber = true
	}
	items := extractCrops(t, boxes, []pdf.DLARegion{lower, upper, parent}, func(r pdf.DLARegion) []pdf.TSRCell {
		switch r {
		case upper:
			return cropGrid([]float64{82, 160}, 40, 120, 240)
		case lower:
			return append(cropGrid([]float64{420, 470}, 40, 120, 240), pdf.TSRCell{X0: 40, X1: 240, Y0: 465, Y1: 490, Label: "table spanning cell"})
		default:
			return cropGrid([]float64{160, 420, 470}, 40, 120, 240)
		}
	})
	out := tbl.ExtractTableAndReplace(boxes, items)
	if len(items) != 1 || len(items[0].Positions) != 6 || len(out) != 2 || out[0].Text != "heading" ||
		!strings.Contains(out[1].Text, "<td>item</td><td>price</td>") {
		t.Fatalf("expected the heading and one intact parent, got %+v", out)
	}
}

func TestMixedCellOwnershipAcrossLayouts(t *testing.T) {
	// Move the same ambiguity across a grid of unequal-width columns.
	// A box spanning two centers never licenses absorbing the other value.
	edges := []float64{10, 88, 135, 256, 320}
	bands := cropGrid([]float64{90}, edges...)[1:]
	for col := 0; col+1 < len(bands); col++ {
		for _, reversed := range []bool{false, true} {
			from, to := col, col+1
			if reversed {
				from, to = to, from
			}
			for _, tc := range []struct {
				name                           string
				split, collision, narrow, want bool
			}{
				{"different lines in one cell", true, false, false, true},
				{"occupied destination", true, true, false, false},
				{"no row split", false, false, false, false},
				{"outside box", true, false, true, false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					boxes := []pdf.TextBox{cropText(edges[from], 80, "unit"), cropText(edges[col], 110, "same"), cropText(edges[to], 110, "same")}
					if !tc.narrow {
						boxes[1].X1 = edges[col+2]
					}
					grid := [][]pdf.TSRCell{make([]pdf.TSRCell, len(bands))}
					parent := pageTableCrop{TableItem: pdf.TableItem{Grid: grid, Scale: 1}, byBox: map[int]cropCell{0: {0, from}, 1: {0, from}, 2: {0, to}}}
					panel := pageTableCrop{TableItem: pdf.TableItem{Grid: grid}, match: tbl.TableMatch{BoxIdx: []int{0, 1}}, byBox: map[int]cropCell{0: {0, from}, 1: {1, to}}}
					if !tc.split {
						parent.byBox[0] = cropCell{1, from}
					}
					if tc.collision {
						panel.match.BoxIdx = append(panel.match.BoxIdx, 2)
						panel.byBox[2] = cropCell{1, to}
					}
					if got := panel.resolvesMixedCells(parent, bands, boxes); got != tc.want {
						t.Fatalf("from %d to %d: got %t, want %t", from, to, got, tc.want)
					}
				})
			}
		}
	}
}

func TestPartialTableRecordOwnership(t *testing.T) {
	parent, upper, lower := cropRegion(100, 610), cropRegion(80, 230), cropRegion(380, 550)
	full := []pdf.DLARegion{parent, upper, lower}
	for _, tc := range []struct {
		name            string
		regions         []pdf.DLARegion
		coarse, missing pdf.DLARegion
		wantTables      int
	}{
		{"parent alone", []pdf.DLARegion{parent}, pdf.DLARegion{}, pdf.DLARegion{}, 1},
		{"complete panels", full, pdf.DLARegion{}, pdf.DLARegion{}, 2},
		{"two records in one row", full, lower, pdf.DLARegion{}, 1},
		{"same merge shuffled", []pdf.DLARegion{lower, upper, parent}, lower, pdf.DLARegion{}, 1},
		{"missing lower detection", []pdf.DLARegion{upper, parent}, pdf.DLARegion{}, pdf.DLARegion{}, 1},
		{"missing lower grid", []pdf.DLARegion{lower, parent, upper}, pdf.DLARegion{}, lower, 1},
		{"missing parent grid", full, pdf.DLARegion{}, parent, 2},
		{"only upper usable", []pdf.DLARegion{parent, upper}, pdf.DLARegion{}, parent, 1},
		{"duplicate detection", []pdf.DLARegion{upper, upper, lower}, pdf.DLARegion{}, pdf.DLARegion{}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boxes := []pdf.TextBox{
				cropText(60, 82, "Item"), cropText(175, 82, "Units"),
				cropText(60, 160, "Pencil"), cropText(175, 160, "11"),
				cropText(60, 400, "Code"), cropText(175, 400, "Price"),
				cropText(60, 435, "SKU-A"), cropText(175, 435, "27"),
				cropText(60, 470, "SKU-B"), cropText(175, 470, "86"),
				cropText(60, 505, "SKU-C"), cropText(175, 505, "27"),
			}
			for i := range boxes {
				boxes[i].LayoutType = pdf.LayoutTypeTable
				boxes[i].HasPageNumber = true
			}
			items := extractCrops(t, boxes, tc.regions, func(r pdf.DLARegion) []pdf.TSRCell {
				switch r {
				case tc.missing:
					return nil
				case tc.coarse:
					cells := cropGrid([]float64{400, 435, 505}, 40, 120, 240)
					cells[1].Y1 = 489
					return cells
				case upper:
					return cropGrid([]float64{82, 160}, 40, 120, 240)
				case lower:
					return cropGrid([]float64{400, 435, 470, 505}, 40, 120, 240)
				default:
					return cropGrid([]float64{160, 400, 435, 470, 505}, 40, 120, 240)
				}
			})
			var output strings.Builder
			for _, box := range tbl.ExtractTableAndReplace(boxes, items) {
				output.WriteString(box.Text)
				output.WriteByte('\n')
			}
			html := output.String()
			if len(items) != tc.wantTables || strings.Count(html, "<table>") != tc.wantTables {
				t.Errorf("want %d tables, got %d crops and output %s", tc.wantTables, len(items), html)
			}
			for _, text := range []string{"Item", "Units", "Pencil", "11", "Code", "Price", "SKU-A", "SKU-B", "SKU-C", "86"} {
				if strings.Count(html, text) != 1 {
					t.Errorf("expected %q once in %s", text, html)
				}
			}
			if strings.Count(html, "27") != 2 {
				t.Errorf("same value in different rows must survive twice: %s", html)
			}
			if tc.missing != parent || len(tc.regions) == 3 {
				for _, row := range []string{"SKU-A</td><td>27", "SKU-B</td><td>86", "SKU-C</td><td>27"} {
					if !strings.Contains(html, row) {
						t.Errorf("missing record %q in %s", row, html)
					}
				}
			}
		})
	}
}

func TestPartialTableKeepsMultilineField(t *testing.T) {
	parent, upper, lower := cropRegion(100, 610), cropRegion(80, 230), cropRegion(380, 550)
	boxes := []pdf.TextBox{cropText(60, 82, "Heading"), cropText(60, 160, "Summary"),
		cropText(60, 400, "Description"), cropText(175, 400, "Count"),
		cropText(60, 435, "Blue"), cropText(175, 435, "12"), cropText(60, 452, "pencils"),
		cropText(60, 495, "Folders"), cropText(175, 495, "8")}
	for i := range boxes {
		boxes[i].LayoutType = pdf.LayoutTypeTable
		boxes[i].HasPageNumber = true
	}
	items := extractCrops(t, boxes, []pdf.DLARegion{parent, lower, upper}, func(r pdf.DLARegion) []pdf.TSRCell {
		switch r {
		case upper:
			return cropGrid([]float64{82, 160}, 40, 120, 240)
		case lower:
			cells := cropGrid([]float64{400, 435, 495}, 40, 120, 240)
			cells[1].Y1 = 470
			return cells
		default:
			return cropGrid([]float64{160, 400, 435, 452, 495}, 40, 120, 240)
		}
	})
	out := tbl.ExtractTableAndReplace(boxes, items)
	if len(out) != 2 || !strings.Contains(out[1].Text, "<td>Blue pencils</td><td>12</td>") ||
		!strings.Contains(out[1].Text, "<td>Folders</td><td>8</td>") {
		t.Fatalf("expected multiline description and separate records: %+v", out)
	}
}

func TestPartialTableSeparatesRecords(t *testing.T) {
	parent, upper, lower := cropRegion(100, 610), cropRegion(80, 230), cropRegion(380, 550)
	for _, tc := range []struct {
		name   string
		edges  []float64
		otherX float64
	}{
		{"one column", []float64{40, 240}, 0},
		{"overlapping text bounds", []float64{40, 120, 240}, 175},
		{"sparse rows below a full header", []float64{40, 120, 240}, 0},
		{"sparse columns", []float64{40, 120, 200, 310}, 250},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boxes := []pdf.TextBox{cropText(60, 82, "Header"), cropText(60, 160, "Upper"),
				cropText(60, 400, "Products"), cropText(60, 435, "First"), cropText(60, 470, "Second")}
			if tc.otherX == 0 && len(tc.edges) > 2 {
				boxes = append(boxes, cropText(175, 400, "Cost"))
			}
			if tc.otherX > 0 {
				boxes = append(boxes, cropText(175, 435, "Same"), cropText(tc.otherX, 470, "Same"))
				boxes[3].Bottom = 472 // OCR boxes can overlap at their edges.
			}
			items := extractCrops(t, boxes, []pdf.DLARegion{lower, upper, parent}, func(r pdf.DLARegion) []pdf.TSRCell {
				switch r {
				case upper:
					return cropGrid([]float64{82, 160}, tc.edges...)
				case lower:
					cells := cropGrid([]float64{400, 435}, tc.edges...)
					cells[1].Y1 = 490
					return cells
				default:
					return cropGrid([]float64{160, 400, 435, 470}, tc.edges...)
				}
			})
			if len(items) != 1 || len(items[0].Grid) != 4 || items[0].Grid[2][0].Text != "First" || items[0].Grid[3][0].Text != "Second" {
				t.Fatal("the parent must retain the two independent records")
			}
		})
	}
}

func TestPartialTableRowAssignments(t *testing.T) {
	// The source indices, not the text or extraction order, identify fields.
	boxes := []pdf.TextBox{cropText(60, 50, "x"), cropText(160, 50, "x"), cropText(60, 80, "x"), cropText(160, 80, "x")}
	parent := pageTableCrop{byBox: map[int]cropCell{0: {0, 0}, 1: {0, 1}, 2: {1, 0}, 3: {1, 1}}}
	for _, tc := range []struct {
		name    string
		targets [4]int
		want    bool
	}{
		{"renumbered", [4]int{2, 2, 5, 5}, true},
		{"swapped", [4]int{3, 3, 2, 2}, false},
		{"one field moved", [4]int{2, 2, 2, 3}, false},
		{"two records merged", [4]int{2, 2, 2, 2}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			panel := pageTableCrop{match: tbl.TableMatch{BoxIdx: []int{0, 1, 2, 3}}, byBox: make(map[int]cropCell)}
			for i, row := range tc.targets {
				panel.byBox[i] = cropCell{row, parent.byBox[i].col}
			}
			if panel.preservesRecords(parent, boxes) != tc.want {
				t.Fatalf("unexpected decision for rows %v", tc.targets)
			}
		})
	}
	// A broad detection can also put the last field of one physical
	// line and the first of the next into the same row. Their OCR
	// bounds overlap slightly, but each center is on its own line.
	boxes[1].Bottom = 82
	mixed := pageTableCrop{byBox: map[int]cropCell{0: {0, 0}, 1: {1, 1}, 2: {1, 0}, 3: {2, 1}}}
	panel := pageTableCrop{match: tbl.TableMatch{BoxIdx: []int{0, 1, 2, 3}}, byBox: parent.byBox}
	if !panel.preservesRecords(mixed, boxes) {
		t.Fatal("the panel should be allowed to restore the two physical lines")
	}
}
