package pdf

import (
	"cmp"
	"context"
	"image"
	"reflect"
	"slices"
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
