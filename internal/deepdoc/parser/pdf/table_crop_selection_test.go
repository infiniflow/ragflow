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

func TestCrossingTablesRetainUnclaimedText(t *testing.T) {
	for _, tc := range []struct{ x, y float64 }{{101, 160}, {80, 173}} {
		a, b := cropRegion(80, 172), cropRegion(150, 230)
		a.X1, b.X0, b.X1 = 100, 75, 160
		boxes := []pdf.TextBox{cropText(40, 100, "Left"), cropText(40, 160, "Code"),
			cropText(80, 160, "Shared"), cropText(tc.x, tc.y, "Unique")}
		markTableTestBoxes(boxes)
		items := extractCrops(t, boxes, []pdf.DLARegion{a, b}, func(r pdf.DLARegion) []pdf.TSRCell {
			if r == a {
				return cropGrid([]float64{100, 160}, 30, 70, 100)
			}
			return cropGrid([]float64{160}, 75, 100, 160)
		})
		result := &pdf.ParseResult{Tables: items, PageHeight: map[int]float64{0: 680}}
		p := NewParser(pdf.DefaultParserConfig())
		if err := p.buildLayout(t.Context(), result, boxes, nil, map[int]float64{0: 12}, nil, nil, 0, 1); err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		for _, section := range result.Sections {
			out.WriteString(section.Text)
		}
		if len(items) != 1 || strings.Count(out.String(), "Shared") != 1 || strings.Count(out.String(), "Unique") != 1 {
			t.Fatalf("at %v: expected one shared value and one independent value, got %s", tc, out.String())
		}
	}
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

func TestTailTrimWithExtraLowerSources(t *testing.T) {
	parent, lower := cropRegion(20, 540), cropRegion(380, 540)
	lower.X0, lower.X1 = 84, 374
	for _, divider := range []float64{150, 240, -1} {
		boxes := []pdf.TextBox{cropText(102, 100, "Top"), cropText(102, 420, "Code"), cropText(185, 420, "Price"),
			cropText(330, 420, "Side"), cropText(330, 460, "Outside")}
		markTableTestBoxes(boxes)
		items := extractCrops(t, boxes, []pdf.DLARegion{lower, parent}, func(r pdf.DLARegion) []pdf.TSRCell {
			switch r {
			case parent:
				return cropGrid([]float64{100, 420}, 84, 150, 315)
			case lower:
				if divider < 0 {
					return cropGrid([]float64{420, 460}, 84, 150, 315, 374)
				}
				return cropGrid([]float64{420, 460}, 84, divider, 315, 374)
			default:
				if divider < 0 {
					return nil
				}
				return cropGrid([]float64{100}, 84, 315)
			}
		})
		var text string
		for _, b := range tbl.ExtractTableAndReplace(boxes, items) {
			text += b.Text
		}
		if divider < 0 && !strings.Contains(text, ">Top<") {
			t.Errorf("failed upper TSR must leave Top inside the parent table: %s", text)
		}
		if (divider == 150) != (len(items) == 2) || !strings.Contains(text, ">Code<") || !strings.Contains(text, ">Price<") || strings.Count(text, "Side") != 1 || strings.Count(text, "Outside") != 1 {
			t.Errorf("divider %v: expected independent fields with extra sources once, got %s", divider, text)
		}
	}
}

func TestNestedTableCoverage(t *testing.T) {
	outer, middle, upper, lower := cropRegion(20, 630), cropRegion(60, 540), cropRegion(80, 210), cropRegion(380, 490)
	competingUpper := upper
	competingUpper.X0++
	competingUpper.X1++
	for _, tc := range []struct {
		name    string
		regions []pdf.DLARegion
		extra   string
		split   bool
	}{
		{"flat", []pdf.DLARegion{outer, upper, lower}, "", true},
		{"identical upper", []pdf.DLARegion{outer, middle, upper, upper, lower}, "", true},
		{"redundant middle", []pdf.DLARegion{outer, middle, upper, lower}, "", true},
		{"gap caption", []pdf.DLARegion{middle, lower, outer, upper}, pdf.DLALabelTableCaption, true},
		{"extra body row", []pdf.DLARegion{outer, middle, upper, lower}, pdf.LayoutTypeTable, false},
		{"competing children", []pdf.DLARegion{outer, middle, upper, competingUpper, lower}, "", false},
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
				case upper, competingUpper:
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
		{"identical parents", []pdf.DLARegion{parent, parent}, true, pdf.DLARegion{}, 2},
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
	markTableTestBoxes(boxes)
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
		{"rowspan", vertical, "measure two", false},
		{"same span in both", horizontal, "measure two", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boxes := []pdf.TextBox{cropText(60, 100, "Field A"), cropText(160, 100, "Field B"),
				cropText(60, 160, "measure one"), cropText(160, 160, tc.value)}
			markTableTestBoxes(boxes)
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

func TestReplacementKeepsHeadingCoverage(t *testing.T) {
	parent, child := cropRegion(20, 620), cropRegion(80, 230)
	for _, tc := range []struct {
		span pdf.TSRCell
		x, y float64
		attr string
	}{
		{pdf.TSRCell{X0: 40, X1: 240, Y0: 95, Y1: 120}, 60, 160, "colspan"},
		{pdf.TSRCell{X0: 40, X1: 120, Y0: 95, Y1: 180}, 160, 100, "rowspan"},
	} {
		for _, keep := range []bool{true, false} {
			boxes := []pdf.TextBox{cropText(60, 100, "Heading"), cropText(tc.x, tc.y, "First"), cropText(160, 160, "Second")}
			markTableTestBoxes(boxes)
			items := extractCrops(t, boxes, []pdf.DLARegion{parent, child}, func(r pdf.DLARegion) []pdf.TSRCell {
				cells := cropGrid([]float64{100, 160}, 40, 120, 240)
				if r == parent || keep {
					tc.span.Label = "table spanning cell"
					cells = append(cells, tc.span)
				}
				return cells
			})
			out := tbl.ExtractTableAndReplace(boxes, items)
			if len(items) != 1 || (items[0].RegionTop == child.Y0) != keep || len(out) != 1 ||
				!strings.Contains(out[0].Text, tc.attr+`="2">Heading`) {
				t.Fatalf("%s retained by child=%v, got %+v", tc.attr, keep, out)
			}
		}
	}
}

func TestPartialCoverRejectsNewSpanWithoutDuplicatingBody(t *testing.T) {
	parent, upper, lower := cropRegion(100, 610), cropRegion(80, 230), cropRegion(380, 550)
	boxes := []pdf.TextBox{cropText(60, 82, "heading"), cropText(60, 160, "first"), cropText(175, 160, "second"),
		cropText(60, 420, "code"), cropText(175, 420, "amount"),
		cropText(60, 470, "item"), cropText(175, 470, "price")}
	markTableTestBoxes(boxes)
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

func TestPartialTableRecordOwnership(t *testing.T) {
	parent, upper, lower := cropRegion(100, 610), cropRegion(80, 230), cropRegion(380, 550)
	full := []pdf.DLARegion{parent, upper, lower}
	for _, tc := range []struct {
		name            string
		regions         []pdf.DLARegion
		coarse, missing pdf.DLARegion
		wantTables      int
		mixedParent     bool
	}{
		{"complete panels", full, pdf.DLARegion{}, pdf.DLARegion{}, 2, false},
		{"two records in one row", full, lower, pdf.DLARegion{}, 1, false},
		{"split record must not merge into next", full, lower, pdf.DLARegion{}, 2, true},
		{"missing lower detection", []pdf.DLARegion{upper, parent}, pdf.DLARegion{}, pdf.DLARegion{}, 1, false},
		{"missing lower grid", []pdf.DLARegion{lower, parent, upper}, pdf.DLARegion{}, lower, 1, false},
		{"missing parent grid", full, pdf.DLARegion{}, parent, 2, false},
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
			markTableTestBoxes(boxes)
			items := extractCrops(t, boxes, tc.regions, func(r pdf.DLARegion) []pdf.TSRCell {
				switch r {
				case tc.missing:
					return nil
				case tc.coarse:
					if tc.mixedParent {
						cells := cropGrid([]float64{400, 435, 470}, 40, 120, 240)
						cells[2].Y1 = 528
						return cells
					}
					cells := cropGrid([]float64{400, 435, 505}, 40, 120, 240)
					cells[1].Y1 = 489
					return cells
				case upper:
					return cropGrid([]float64{82, 160}, 40, 120, 240)
				case lower:
					return cropGrid([]float64{400, 435, 470, 505}, 40, 120, 240)
				default:
					if tc.mixedParent {
						cells := cropGrid([]float64{160, 400, 435, 505}, 40, 120, 240)
						cells[2].Y1 = 489
						return cells
					}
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
	for _, tc := range []struct {
		name, label, value, extra string
		x, y                      float64
		wrap                      bool
	}{
		{"wrapped description", "Blue", "12", "pencils", 60, 452, true},
		{"independent amount", "Blue", "12", "86", 175, 452, false},
		{"independent labels", "beans", "12", "rice", 60, 452, false},
		{"amount on the left", "12", "Blue", "86", 60, 452, false},
		{"repeat", "Blue", "12", "Blue", 60, 452, false},
		{"identifiers", "A-1", "12", "A-2", 60, 452, false},
		{"wrapped CJK", "蓝色书写用", "12", "铅笔", 60, 452, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent, upper, lower := cropRegion(100, 610), cropRegion(80, 230), cropRegion(380, 550)
			boxes := []pdf.TextBox{cropText(60, 82, "Heading"), cropText(60, 160, "Summary"),
				cropText(60, 400, "Description"), cropText(175, 400, "Count"),
				cropText(60, 435, tc.label), cropText(175, 435, tc.value), cropText(tc.x, tc.y, tc.extra),
				cropText(60, 495, "Folders"), cropText(175, 495, "8")}
			if tc.wrap {
				boxes[4].X1 = 116
			}
			markTableTestBoxes(boxes)
			items := extractCrops(t, boxes, []pdf.DLARegion{parent, lower, upper}, func(r pdf.DLARegion) []pdf.TSRCell {
				switch r {
				case upper:
					return cropGrid([]float64{82, 160}, 40, 120, 240)
				case lower:
					cells := cropGrid([]float64{400, 435, 495}, 40, 120, 240)
					cells[1].Y1 = 470
					return cells
				default:
					return cropGrid([]float64{160, 400, 435, tc.y, 495}, 40, 120, 240)
				}
			})
			out := tbl.ExtractTableAndReplace(boxes, items)
			if !tc.wrap {
				if len(items) != 1 || len(out) != 2 || !strings.Contains(out[1].Text, ">"+tc.extra+"<") ||
					!strings.Contains(out[1].Text, "<td>"+tc.label+"</td><td>"+tc.value+"</td>") {
					t.Fatalf("expected two independent records, got %+v", out)
				}
				return
			}
			if len(out) != 2 || !strings.Contains(out[1].Text, "<td>"+tc.label+" "+tc.extra+"</td><td>"+tc.value+"</td>") ||
				!strings.Contains(out[1].Text, "<td>Folders</td><td>8</td>") {
				t.Fatalf("expected multiline description and separate records: %+v", out)
			}
		})
	}
}

func TestSplitTitleAppearsOnce(t *testing.T) {
	for _, inside := range []bool{false, true} {
		t.Run(map[bool]string{false: "in gap", true: "inside table"}[inside], func(t *testing.T) {
			y := 260.0
			if inside {
				y = 100
			}
			boxes := []pdf.TextBox{cropText(60, 100, "upper"), cropText(95, y, "Subheading"), cropText(60, 420, "lower")}
			markTableTestBoxes(boxes)
			boxes[1].LayoutType = pdf.LayoutTypeTitle
			parent := cropRegion(20, 540)
			items := extractCrops(t, boxes, []pdf.DLARegion{parent}, func(part pdf.DLARegion) []pdf.TSRCell {
				switch {
				case part == parent:
					return append(cropGrid([]float64{100, 420}, 35, 315),
						pdf.TSRCell{X0: 35, X1: 315, Y0: 80, Y1: 190, Label: "table"},
						pdf.TSRCell{X0: 35, X1: 315, Y0: 380, Y1: 490, Label: "table"})
				case part.Y0 < 300:
					return cropGrid([]float64{100}, 35, 315)
				default:
					return cropGrid([]float64{420}, 35, 315)
				}
			})
			if len(items) != 2 {
				t.Fatalf("want two split tables, got %d", len(items))
			}
			result := &pdf.ParseResult{Tables: items, PageHeight: map[int]float64{0: 680}}
			if err := NewParser(pdf.DefaultParserConfig()).buildLayout(t.Context(), result, boxes, nil, map[int]float64{0: 12}, nil, nil, 0, 1); err != nil {
				t.Fatal(err)
			}
			var all strings.Builder
			inTable := false
			for _, section := range result.Sections {
				all.WriteString(section.Text)
				inTable = inTable || strings.Contains(section.Text, "<table>") && strings.Contains(section.Text, "Subheading")
			}
			if inTable != inside || strings.Count(all.String(), "Subheading") != 1 {
				t.Fatalf("expected heading exactly once at its original location, got %s", all.String())
			}
		})
	}
}

func markTableTestBoxes(boxes []pdf.TextBox) {
	for i := range boxes {
		boxes[i].LayoutType, boxes[i].HasPageNumber = pdf.LayoutTypeTable, true
	}
}

func assemblePanelFixture(page *image.Gray, tb pdf.TableBuilder, boxes []pdf.TextBox, region pdf.DLARegion, columnY [2]float64, rows [][2]float64, idx ...int) pageTableCrop {
	x, y := tableCropOrigin(region)
	cells := make([]pdf.TSRCell, 0, 2+len(rows))
	for _, edge := range [][2]float64{{30, 125}, {125, 320}} {
		cells = append(cells, pdf.TSRCell{X0: edge[0] - x, X1: edge[1] - x, Y0: columnY[0] - y, Y1: columnY[1] - y, Label: "table column"})
	}
	for _, row := range rows {
		cells = append(cells, pdf.TSRCell{X0: 30 - x, X1: 320 - x, Y0: row[0] - y, Y1: row[1] - y, Label: "table row"})
	}
	img := page.SubImage(image.Rect(30, int(region.Y0), 320, int(region.Y1)))
	return assembleTableCrop(img, boxes, 0, tb, tbl.TableMatch{Region: region, BoxIdx: idx}, 1, cells)
}

func TestPanelKeepsSplitRecordSeparate(t *testing.T) {
	for _, tc := range []struct {
		name         string
		lastY        float64
		parentEnd    float64
		upper, lower string
		wantRows     []string
	}{
		{"separate_records", 170, 148, "B", "C", []string{"Panel", "A", "B", "C"}},
		{"close_fragment", 151, 148, "quiet", "field", []string{"Panel", "A", "quiet field"}},
		{"tight_numeric_records", 151, 148, "27", "86", []string{"Panel", "A", "27", "86"}},
		{"tight_decimal_records", 151, 148, "-27.5", "86.3", []string{"Panel", "A", "-27.5", "86.3"}},
		{"broken_number", 151, 148, "27", ".86", []string{"Panel", "A", "27 .86"}},
		{"no_observed_boundary", 151, 150, "27", "86", []string{"Panel", "A", "27 86"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boxes := []pdf.TextBox{cropText(60, 60, "Panel"), cropText(60, 100, "A"),
				cropText(60, 135, tc.upper), cropText(60, tc.lastY, tc.lower)}
			page := image.NewGray(image.Rect(0, 0, 360, 680))
			tb := tbl.NewDeepDocTableBuilder(nil)

			parent := assemblePanelFixture(page, tb, boxes, cropRegion(90, 220), [2]float64{40, 205}, [][2]float64{{95, tc.parentEnd}, {tc.lastY - 2, tc.lastY + 15}}, 1, 2, 3)
			child := assemblePanelFixture(page, tb, boxes, cropRegion(40, 220), [2]float64{40, 205}, [][2]float64{{55, 76}, {95, 117}, {130, 190}}, 0, 1, 2, 3)
			if parent.byBox[1].row != parent.byBox[2].row || parent.byBox[2].row == parent.byBox[3].row ||
				child.byBox[1].row == child.byBox[2].row || child.byBox[2].row != child.byBox[3].row {
				t.Fatalf("test box assignments do not exercise the failure: parent=%v, child=%v", parent.byBox, child.byBox)
			}
			bands := tb.GroupCells(parent.Cells)[0]
			// Run the same refinement used after verifyTableChildren has
			// validated the original panel. The old code accepted both.
			if !child.preservesRecords(parent, boxes, bands) || !child.matchesPanel(child, parent, bands, boxes) {
				t.Fatal("original panel was rejected before row refinement")
			}
			repaired := repairSplitRecord(parent, child, bands, boxes, page, tb)
			var got []string
			for _, r := range tbl.RowsToStrings(repaired.Grid) {
				got = append(got, strings.Join(strings.Fields(strings.Join(r, " ")), " "))
			}
			if !slices.Equal(got, tc.wantRows) {
				t.Fatalf("got %q, want %q", got, tc.wantRows)
			}
		})
	}
}

func TestPanelRepairsAllSplitRecords(t *testing.T) {
	page := image.NewGray(image.Rect(0, 0, 360, 680))
	tb := tbl.NewDeepDocTableBuilder(nil)
	for _, tc := range []struct {
		name   string
		merged int
	}{{"none", 0}, {"one", 1}, {"two", 2}, {"three", 3}} {
		t.Run(tc.name, func(t *testing.T) {
			boxes := []pdf.TextBox{cropText(60, 60, "Panel")}
			parentRows := [][2]float64{}
			panelRows := [][2]float64{{55, 76}}
			want := []string{"Panel"}
			for i := range 3 {
				y := float64(100 + 105*i)
				for line := range 3 {
					text := string(rune('A' + 3*i + line))
					boxes = append(boxes, cropText(60, y+35*float64(line), text))
					want = append(want, text)
				}
				parentRows = append(parentRows, [2]float64{y - 5, y + 51}, [2]float64{y + 68, y + 85})
				panelRows = append(panelRows, [2]float64{y - 5, y + 17})
				if i < tc.merged {
					panelRows = append(panelRows, [2]float64{y + 30, y + 85})
				} else {
					panelRows = append(panelRows, [2]float64{y + 30, y + 52}, [2]float64{y + 68, y + 85})
				}
			}
			indices := make([]int, len(boxes))
			for i := range indices {
				indices[i] = i
			}

			parent := assemblePanelFixture(page, tb, boxes, cropRegion(90, 430), [2]float64{50, 420}, parentRows, indices[1:]...)
			panel := assemblePanelFixture(page, tb, boxes, cropRegion(40, 430), [2]float64{50, 420}, panelRows, indices...)
			if count := len(panel.Grid); count != len(want)-tc.merged {
				t.Fatalf("fixture starts with %d rows, expected %d", count, len(want)-tc.merged)
			}
			bands := tb.GroupCells(parent.Cells)[0]
			fixed := repairSplitRecord(parent, panel, bands, boxes, page, tb)
			var got []string
			for _, row := range tbl.RowsToStrings(fixed.Grid) {
				got = append(got, strings.TrimSpace(strings.Join(row, " ")))
			}
			if !slices.Equal(got, want) {
				t.Fatalf("got %q, want %q", got, want)
			}
			if len(fixed.byBox) != len(panel.byBox) || !reflect.DeepEqual(fixed.Positions, panel.Positions) {
				t.Fatal("row refinement changed source positions")
			}
			for idx, old := range panel.byBox {
				if pos, ok := fixed.byBox[idx]; !ok || pos.col != old.col {
					t.Fatalf("source %d changed columns", idx)
				}
			}
			again := repairSplitRecord(parent, fixed, bands, boxes, page, tb)
			if !reflect.DeepEqual(fixed, again) {
				t.Fatal("an already repaired panel changed when scanned again")
			}
		})
	}
}

func TestRejectedParentDoesNotSuppressDisjointChild(t *testing.T) {
	boxes := []pdf.TextBox{cropText(60, 50, "Child"), cropText(60, 140, "Shared"),
		cropText(60, 200, "Other1"), cropText(60, 245, "Other2")}
	makeCrop := func(region pdf.DLARegion, ids ...int) pageTableCrop {
		own := make(map[int]cropCell)
		grid := make([][]pdf.TSRCell, len(ids))
		for i, id := range ids {
			own[id] = cropCell{i, 0}
			grid[i] = []pdf.TSRCell{{Text: boxes[id].Text}}
		}
		return pageTableCrop{TableItem: pdf.TableItem{Grid: grid, Cells: []pdf.TSRCell{{Label: "table row"}}, Scale: 1},
			match: tbl.TableMatch{Region: region, BoxIdx: ids}, byBox: own}
	}
	parent := makeCrop(cropRegion(20, 165), 0, 1)
	child := makeCrop(cropRegion(40, 80), 0)
	winner := makeCrop(cropRegion(130, 270), 1, 2, 3)
	got := selectPageTableCrops([]pageTableCrop{parent, child}, boxes, nil, nil)
	if len(got) != 1 || !slices.Equal(got[0].match.BoxIdx, []int{0, 1}) {
		t.Fatal("a surviving parent should still suppress its child")
	}
	failed := makeCrop(cropRegion(5, 210), 0)
	failed.Grid = nil
	got = selectPageTableCrops([]pageTableCrop{parent, child, winner, failed}, boxes, nil, nil)
	if len(got) != 2 || len(got[0].Grid) == 0 || !slices.Equal(got[0].match.BoxIdx, []int{0}) ||
		!slices.Equal(got[1].match.BoxIdx, []int{1, 2, 3}) {
		t.Fatalf("expected disjoint child beside winner, got %d crops", len(got))
	}
}
