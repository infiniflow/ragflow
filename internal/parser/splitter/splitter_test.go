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

package splitter

import (
	"fmt"
	"reflect"
	"testing"

	doctype "ragflow/internal/deepdoc/parser/type"
	"ragflow/internal/entity"
	"ragflow/internal/parser/parser"
	"ragflow/internal/parser/tableutil"
)

func TestPlanAdaptiveChapters_BelowThreshold(t *testing.T) {
	opts := SplitOptions{
		MinPages:       30,
		MaxPages:       120,
		ThresholdPages: 200,
	}

	plans := PlanAdaptiveChapters(150, nil, opts)
	if len(plans) != 1 {
		t.Fatalf("expected 1 chapter for 150 pages below threshold, got %d", len(plans))
	}
	if plans[0].StartPage != 0 || plans[0].EndPage != 149 || plans[0].PageCount != 150 {
		t.Fatalf("unexpected plan: %+v", plans[0])
	}
}

func TestPlanAdaptiveChapters_NoOutlines(t *testing.T) {
	opts := SplitOptions{
		MinPages:       30,
		MaxPages:       100,
		ThresholdPages: 200,
	}

	plans := PlanAdaptiveChapters(250, nil, opts)
	if len(plans) != 3 {
		t.Fatalf("expected 3 chapters for 250 pages with max 100, got %d", len(plans))
	}

	expectedRanges := [][2]int{
		{0, 99},
		{100, 199},
		{200, 249},
	}
	for i, exp := range expectedRanges {
		if plans[i].StartPage != exp[0] || plans[i].EndPage != exp[1] {
			t.Errorf("plan %d: got [%d, %d], want [%d, %d]", i, plans[i].StartPage, plans[i].EndPage, exp[0], exp[1])
		}
		if plans[i].PageCount != exp[1]-exp[0]+1 {
			t.Errorf("plan %d: got PageCount %d, want %d", i, plans[i].PageCount, exp[1]-exp[0]+1)
		}
	}
}

func TestPlanAdaptiveChapters_HierarchicalTOC(t *testing.T) {
	opts := SplitOptions{
		MinPages:       30,
		MaxPages:       100,
		ThresholdPages: 200,
	}

	// 260 total pages with TOC
	outlines := []doctype.Outline{
		{Title: "Chapter 1", Level: 0, PageNumber: 1},
		{Title: "Chapter 2 (Small)", Level: 0, PageNumber: 41},
		{Title: "Chapter 3 (Large)", Level: 0, PageNumber: 61},
		{Title: "Section 3.1", Level: 1, PageNumber: 61},
		{Title: "Section 3.2", Level: 1, PageNumber: 131},
		{Title: "Chapter 4", Level: 0, PageNumber: 201},
	}

	plans := PlanAdaptiveChapters(260, outlines, opts)
	if len(plans) == 0 {
		t.Fatal("expected plans, got none")
	}

	// Verify continuous coverage
	curr := 0
	for i, p := range plans {
		if p.StartPage != curr {
			t.Errorf("plan %d (%s): start page %d != expected %d", i, p.Title, p.StartPage, curr)
		}
		if p.EndPage < p.StartPage {
			t.Errorf("plan %d (%s): invalid range [%d, %d]", i, p.Title, p.StartPage, p.EndPage)
		}
		if p.PageCount != p.EndPage-p.StartPage+1 {
			t.Errorf("plan %d: pageCount %d != %d", i, p.PageCount, p.EndPage-p.StartPage+1)
		}
		curr = p.EndPage + 1
	}
	if curr != 260 {
		t.Errorf("final page covered %d != 260", curr)
	}

	// Chapter 1 (1-40: 40 pages) and Chapter 2 (41-60: 20 pages) should coalesce into 0-59 (60 pages <= 100)
	if plans[0].StartPage != 0 || plans[0].EndPage != 59 {
		t.Errorf("expected plan 0 to coalesce Ch1+Ch2 into [0, 59], got [%d, %d]", plans[0].StartPage, plans[0].EndPage)
	}
}

func TestOffsetPositions(t *testing.T) {
	offset := 50

	table := &entity.TableData{
		Page: 2,
	}
	tableItem := parser.TableItem{
		Table: table,
		Positions: parser.Positions{
			parser.AbsoluteBox{PageNumber: 2, Left: 10, Right: 50, Top: 20, Bottom: 80},
		},
		Extra: map[string]any{
			"page_number": 2,
			"positions":   [][]any{{2, 10.0, 50.0, 20.0, 80.0}},
		},
	}

	imageItem := parser.ImageItem{
		Text: "Test Image",
		Positions: parser.Positions{
			parser.AbsoluteBox{PageNumber: 3, Left: 15, Right: 60, Top: 25, Bottom: 90},
		},
		Extra: map[string]any{
			"page_number": 3,
			"positions":   [][]float64{{3.0, 15.0, 60.0, 25.0, 90.0}},
		},
	}

	textItem := parser.TextItem{
		Text: "Sample text",
		Extra: map[string]any{
			"page_number": 4,
			"positions":   []float64{4.0, 5.0, 100.0, 10.0, 20.0},
		},
	}

	rawItem := parser.RawItem{
		M: map[string]any{
			"doc_type_kwd": "custom",
			"page_number":  5,
			"positions":    [][]any{{5, 1.0, 2.0, 3.0, 4.0}},
		},
	}

	items := []parser.DocItem{tableItem, imageItem, textItem, rawItem}
	offsetItems := OffsetPositions(items, offset)

	if len(offsetItems) != 4 {
		t.Fatalf("expected 4 offset items, got %d", len(offsetItems))
	}

	// 1. TableItem check
	resTable, ok := offsetItems[0].(parser.TableItem)
	if !ok {
		t.Fatalf("expected TableItem, got %T", offsetItems[0])
	}
	if resTable.Table.Page != 2+offset {
		t.Errorf("Table.Page = %d, want %d", resTable.Table.Page, 2+offset)
	}
	box0 := resTable.Positions[0].(parser.AbsoluteBox)
	if box0.PageNumber != 2+offset {
		t.Errorf("Table Positions[0].PageNumber = %d, want %d", box0.PageNumber, 2+offset)
	}
	if resTable.Extra["page_number"] != 2+offset {
		t.Errorf("Table Extra[page_number] = %v, want %d", resTable.Extra["page_number"], 2+offset)
	}
	extraPos := resTable.Extra["positions"].([][]any)
	if extraPos[0][0] != 2+offset {
		t.Errorf("Table Extra[positions][0][0] = %v, want %d", extraPos[0][0], 2+offset)
	}

	// 2. ImageItem check
	resImage, ok := offsetItems[1].(parser.ImageItem)
	if !ok {
		t.Fatalf("expected ImageItem, got %T", offsetItems[1])
	}
	imgBox := resImage.Positions[0].(parser.AbsoluteBox)
	if imgBox.PageNumber != 3+offset {
		t.Errorf("Image Positions[0].PageNumber = %d, want %d", imgBox.PageNumber, 3+offset)
	}
	imgPos := resImage.Extra["positions"].([][]float64)
	if imgPos[0][0] != float64(3+offset) {
		t.Errorf("Image Extra[positions][0][0] = %v, want %f", imgPos[0][0], float64(3+offset))
	}

	// 3. TextItem check
	resText, ok := offsetItems[2].(parser.TextItem)
	if !ok {
		t.Fatalf("expected TextItem, got %T", offsetItems[2])
	}
	if resText.Extra["page_number"] != 4+offset {
		t.Errorf("Text Extra[page_number] = %v, want %d", resText.Extra["page_number"], 4+offset)
	}
	textTuple := resText.Extra["positions"].([]float64)
	if textTuple[0] != float64(4+offset) {
		t.Errorf("Text Extra[positions][0] = %v, want %f", textTuple[0], float64(4+offset))
	}

	// 4. RawItem check
	resRaw, ok := offsetItems[3].(parser.RawItem)
	if !ok {
		t.Fatalf("expected RawItem, got %T", offsetItems[3])
	}
	if resRaw.M["page_number"] != 5+offset {
		t.Errorf("Raw page_number = %v, want %d", resRaw.M["page_number"], 5+offset)
	}
	rawPos := resRaw.M["positions"].([][]any)
	if rawPos[0][0] != 5+offset {
		t.Errorf("Raw positions[0][0] = %v, want %d", rawPos[0][0], 5+offset)
	}
}

func TestConcatenateResults(t *testing.T) {
	ch1 := parser.ParseResult{
		File: map[string]any{"page_count": 50, "format": "pdf"},
		JSON: []parser.DocItem{
			parser.TextItem{Text: "Chapter 1 text", Extra: map[string]any{"page_number": 1}},
		},
		Warnings: []string{"warning 1"},
	}
	ch2 := parser.ParseResult{
		File: map[string]any{"page_count": 50, "format": "pdf"},
		JSON: []parser.DocItem{
			parser.TextItem{Text: "Chapter 2 text", Extra: map[string]any{"page_number": 1}},
		},
		Warnings: []string{"warning 2"},
	}

	plans := []ChapterPlan{
		{Index: 0, Title: "Ch 1", StartPage: 0, EndPage: 49, PageCount: 50},
		{Index: 1, Title: "Ch 2", StartPage: 50, EndPage: 99, PageCount: 50},
	}

	final := ConcatenateResults([]parser.ParseResult{ch1, ch2}, plans)
	if final.Err != nil {
		t.Fatalf("unexpected error: %v", final.Err)
	}
	if len(final.JSON) != 2 {
		t.Fatalf("expected 2 items, got %d", len(final.JSON))
	}

	// Verify page_count in File
	if final.File["page_count"] != 100 {
		t.Errorf("final page_count = %v, want 100", final.File["page_count"])
	}

	// Item 1 page_number should remain 1
	it0 := final.JSON[0].(parser.TextItem)
	if it0.Extra["page_number"] != 1 {
		t.Errorf("item 0 page_number = %v, want 1", it0.Extra["page_number"])
	}

	// Item 2 page_number should be 1 + 50 = 51
	it1 := final.JSON[1].(parser.TextItem)
	if it1.Extra["page_number"] != 51 {
		t.Errorf("item 1 page_number = %v, want 51", it1.Extra["page_number"])
	}

	if !reflect.DeepEqual(final.Warnings, []string{"warning 1", "warning 2"}) {
		t.Errorf("warnings = %v, want [warning 1, warning 2]", final.Warnings)
	}
}

func makeTestMultiPagePDF(pages int) []byte {
	var buf []byte
	buf = append(buf, []byte("%PDF-1.4\n")...)
	buf = append(buf, []byte("1 0 obj\n<</Type /Catalog /Pages 2 0 R>>\nendobj\n")...)
	kids := ""
	for i := 0; i < pages; i++ {
		kids += fmt.Sprintf("%d 0 R ", 3+i)
	}
	buf = append(buf, []byte(fmt.Sprintf("2 0 obj\n<</Type /Pages /Kids [%s] /Count %d>>\nendobj\n", kids, pages))...)
	for i := 0; i < pages; i++ {
		buf = append(buf, []byte(fmt.Sprintf("%d 0 obj\n<</Type /Page /Parent 2 0 R /MediaBox [0 0 612 792]>>\nendobj\n", 3+i))...)
	}
	startxref := len(buf)
	buf = append(buf, []byte("xref\n0 1\n0000000000 65535 f \n")...)
	buf = append(buf, []byte(fmt.Sprintf("trailer\n<</Size %d /Root 1 0 R>>\nstartxref\n%d\n%%%%EOF", 3+pages, startxref))...)
	return buf
}

func TestPlanAdaptiveChapters_MinPagesRespected(t *testing.T) {
	opts := SplitOptions{
		MinPages:       40,
		MaxPages:       110,
		ThresholdPages: 100,
	}

	// Case 1: Three chapters of 50 pages each (total 150 pages > MaxPages 110).
	// Sec 1 (50 pages) + Sec 2 (50 pages) = 100 pages <= MaxPages (110).
	// Without MinPages enforcement, Sec 1 and Sec 2 would coalesce into 100 pages.
	// But because each section already satisfies MinPages (50 >= 40),
	// they should NOT coalesce and remain 3 distinct chapters.
	outlinesIndependent := []doctype.Outline{
		{Title: "Section 1", Level: 0, PageNumber: 1},
		{Title: "Section 2", Level: 0, PageNumber: 51},
		{Title: "Section 3", Level: 0, PageNumber: 101},
	}
	plans := PlanAdaptiveChapters(150, outlinesIndependent, opts)
	if len(plans) != 3 {
		t.Fatalf("expected 3 plans when each section >= MinPages, got %d", len(plans))
	}
	for i, p := range plans {
		if p.PageCount != 50 {
			t.Errorf("plan %d (%s) page count = %d, want 50", i, p.Title, p.PageCount)
		}
	}

	// Case 2: Small chapters (< MinPages) should be coalesced up to MaxPages.
	outlinesSmall := []doctype.Outline{
		{Title: "Small A", Level: 0, PageNumber: 1},
		{Title: "Small B", Level: 0, PageNumber: 21},
		{Title: "Small C", Level: 0, PageNumber: 41},
		{Title: "Big D", Level: 0, PageNumber: 61},
	}
	plansSmall := PlanAdaptiveChapters(120, outlinesSmall, opts)
	for i, p := range plansSmall {
		if p.PageCount < opts.MinPages {
			t.Errorf("plan %d (%s) page count %d < MinPages %d", i, p.Title, p.PageCount, opts.MinPages)
		}
	}
}

func TestConcatenateResults_CrossChapterTableStitching(t *testing.T) {
	// Chapter 1 covers pages 0..9 (pages 1..10 in 1-indexed)
	// Chapter 2 covers pages 10..19 (pages 11..20 in 1-indexed)
	plans := []ChapterPlan{
		{Index: 0, StartPage: 0, EndPage: 9, PageCount: 10},
		{Index: 1, StartPage: 10, EndPage: 19, PageCount: 10},
	}

	header := []entity.TableCell{{Text: "Col 1"}, {Text: "Col 2"}}
	row1 := []entity.TableCell{{Text: "Val A1"}, {Text: "Val A2"}}
	row2 := []entity.TableCell{{Text: "Val B1"}, {Text: "Val B2"}}

	// Table on page 10 (chapter 1 last page, local page 10)
	t1 := parser.TableItem{
		Table: &entity.TableData{
			Grid:       [][]entity.TableCell{header, row1},
			HeaderRows: 1,
			Caption:    "Financial Summary",
			Page:       9,
		},
		Positions: parser.Positions{
			parser.AbsoluteBox{PageNumber: 10, Left: 10, Top: 500, Right: 500, Bottom: 700},
		},
	}

	// Continuation on page 11 (chapter 2 first page, local page 1).
	// Repeats header row!
	t2 := parser.TableItem{
		Table: &entity.TableData{
			Grid:       [][]entity.TableCell{header, row2},
			HeaderRows: 1,
			Page:       0,
		},
		Positions: parser.Positions{
			parser.AbsoluteBox{PageNumber: 1, Left: 10, Top: 50, Right: 500, Bottom: 200},
		},
	}

	ch1 := parser.ParseResult{JSON: []parser.DocItem{t1}}
	ch2 := parser.ParseResult{JSON: []parser.DocItem{t2}}

	res := ConcatenateResults([]parser.ParseResult{ch1, ch2}, plans)
	if len(res.JSON) != 1 {
		t.Fatalf("expected 1 stitched table item, got %d items", len(res.JSON))
	}

	stitched, ok := res.JSON[0].(parser.TableItem)
	if !ok {
		t.Fatalf("expected TableItem, got %T", res.JSON[0])
	}

	// Expect 3 rows: header, row1, row2 (duplicate header in t2 trimmed)
	if len(stitched.Table.Grid) != 3 {
		t.Errorf("expected 3 rows in stitched table, got %d", len(stitched.Table.Grid))
	}
	if stitched.Table.Grid[0][0].Text != "Col 1" || stitched.Table.Grid[1][0].Text != "Val A1" || stitched.Table.Grid[2][0].Text != "Val B1" {
		t.Errorf("unexpected rows content: %#v", stitched.Table.Grid)
	}

	// Bounding boxes should have both pages (page 10 and page 11)
	if len(stitched.Positions) != 2 {
		t.Fatalf("expected 2 bounding boxes, got %d", len(stitched.Positions))
	}
	b1 := stitched.Positions[0].(parser.AbsoluteBox)
	b2 := stitched.Positions[1].(parser.AbsoluteBox)
	if b1.PageNumber != 10 {
		t.Errorf("box 1 PageNumber = %d, want 10", b1.PageNumber)
	}
	if b2.PageNumber != 11 {
		t.Errorf("box 2 PageNumber = %d, want 11", b2.PageNumber)
	}
}

func TestConcatenateResults_EndToEndContinuity(t *testing.T) {
	// 3 chapters:
	// Ch 0: pages 0..9 (10 pages)
	// Ch 1: pages 10..19 (10 pages)
	// Ch 2: pages 20..24 (5 pages)
	plans := []ChapterPlan{
		{Index: 0, StartPage: 0, EndPage: 9, PageCount: 10},
		{Index: 1, StartPage: 10, EndPage: 19, PageCount: 10},
		{Index: 2, StartPage: 20, EndPage: 24, PageCount: 5},
	}

	ch0Items := []parser.DocItem{
		parser.TextItem{Text: "Intro", Extra: map[string]any{"page_number": 1}},
		parser.TextItem{Text: "Sec 1", Extra: map[string]any{"page_number": 5}},
	}
	ch1Items := []parser.DocItem{
		parser.TextItem{Text: "Sec 2", Extra: map[string]any{"page_number": 2}},  // global 12
		parser.TextItem{Text: "Sec 3", Extra: map[string]any{"page_number": 10}}, // global 20
	}
	ch2Items := []parser.DocItem{
		parser.TextItem{Text: "Conclusion", Extra: map[string]any{"page_number": 5}}, // global 25
	}

	final := ConcatenateResults([]parser.ParseResult{
		{JSON: ch0Items},
		{JSON: ch1Items},
		{JSON: ch2Items},
	}, plans)

	if final.File == nil || final.File["page_count"] != 25 {
		t.Fatalf("expected total page_count 25, got %v", final.File["page_count"])
	}

	expectedPages := []int{1, 5, 12, 20, 25}
	if len(final.JSON) != len(expectedPages) {
		t.Fatalf("expected %d items, got %d", len(expectedPages), len(final.JSON))
	}

	for i, it := range final.JSON {
		m := it.ToMap()
		pg, ok := m["page_number"].(int)
		if !ok {
			t.Fatalf("item %d missing page_number", i)
		}
		if pg != expectedPages[i] {
			t.Errorf("item %d global page = %d, want %d", i, pg, expectedPages[i])
		}
	}
}

func TestSplitOptions_NormalizeInversionSafe(t *testing.T) {
	opts := SplitOptions{
		MinPages: 200,
		MaxPages: 120,
	}.Normalize()

	if opts.MaxPages <= opts.MinPages {
		t.Fatalf("Normalize left inverted range: MinPages=%d, MaxPages=%d", opts.MinPages, opts.MaxPages)
	}
	if opts.MaxPages != 200+DefaultMaxPages {
		t.Errorf("opts.MaxPages = %d, want %d", opts.MaxPages, 200+DefaultMaxPages)
	}
}

func TestConcatenateResults_RejectUnrelatedTables(t *testing.T) {
	plans := []ChapterPlan{
		{Index: 0, StartPage: 0, EndPage: 9, PageCount: 10},
		{Index: 1, StartPage: 10, EndPage: 19, PageCount: 10},
	}

	header1 := []entity.TableCell{{Text: "Asset"}, {Text: "Value"}}
	row1 := []entity.TableCell{{Text: "Cash"}, {Text: "$100"}}

	header2 := []entity.TableCell{{Text: "Liability"}, {Text: "Due"}}
	row2 := []entity.TableCell{{Text: "Debt"}, {Text: "$50"}}

	t1 := parser.TableItem{
		Table: &entity.TableData{
			Grid:       [][]entity.TableCell{header1, row1},
			HeaderRows: 1,
			Caption:    "Assets Balance",
		},
		Positions: parser.Positions{
			parser.AbsoluteBox{PageNumber: 10, Left: 10, Top: 500, Right: 500, Bottom: 700},
		},
	}

	t2 := parser.TableItem{
		Table: &entity.TableData{
			Grid:       [][]entity.TableCell{header2, row2},
			HeaderRows: 1,
			Caption:    "Liabilities Schedule",
		},
		Positions: parser.Positions{
			parser.AbsoluteBox{PageNumber: 1, Left: 10, Top: 50, Right: 500, Bottom: 200},
		},
	}

	res := ConcatenateResults([]parser.ParseResult{{JSON: []parser.DocItem{t1}}, {JSON: []parser.DocItem{t2}}}, plans)
	if len(res.JSON) != 2 {
		t.Fatalf("expected 2 distinct tables preserved without false fusion, got %d", len(res.JSON))
	}
}

func TestConcatenateResults_MultiPageTableStitching(t *testing.T) {
	plans := []ChapterPlan{
		{Index: 0, StartPage: 0, EndPage: 9, PageCount: 10},
		{Index: 1, StartPage: 10, EndPage: 19, PageCount: 10},
	}

	header := []entity.TableCell{{Text: "Department"}, {Text: "Budget"}}
	row1 := []entity.TableCell{{Text: "Engineering"}, {Text: "$10M"}}
	row2 := []entity.TableCell{{Text: "Marketing"}, {Text: "$5M"}}

	// t1 spans pages 9 and 10 in chapter 1
	t1 := parser.TableItem{
		Table: &entity.TableData{
			Grid:       [][]entity.TableCell{header, row1},
			HeaderRows: 1,
		},
		Positions: parser.Positions{
			parser.AbsoluteBox{PageNumber: 9, Left: 10, Top: 100, Right: 500, Bottom: 700},
			parser.AbsoluteBox{PageNumber: 10, Left: 10, Top: 100, Right: 500, Bottom: 700},
		},
	}

	// t2 continues on page 11 (local page 1 in chapter 2) with repeated header
	t2 := parser.TableItem{
		Table: &entity.TableData{
			Grid:       [][]entity.TableCell{header, row2},
			HeaderRows: 1,
		},
		Positions: parser.Positions{
			parser.AbsoluteBox{PageNumber: 1, Left: 10, Top: 50, Right: 500, Bottom: 300},
		},
	}

	res := ConcatenateResults([]parser.ParseResult{{JSON: []parser.DocItem{t1}}, {JSON: []parser.DocItem{t2}}}, plans)
	if len(res.JSON) != 1 {
		t.Fatalf("expected multi-page table to stitch across boundary, got %d items", len(res.JSON))
	}

	stitched := res.JSON[0].(parser.TableItem)
	if len(stitched.Table.Grid) != 3 {
		t.Fatalf("expected 3 rows in stitched table, got %d", len(stitched.Table.Grid))
	}
}

func TestConcatenateResults_DiscreteImagesPreserved(t *testing.T) {
	plans := []ChapterPlan{
		{Index: 0, StartPage: 0, EndPage: 9, PageCount: 10},
		{Index: 1, StartPage: 10, EndPage: 19, PageCount: 10},
	}

	img1 := parser.ImageItem{
		Text: "Figure 1: Architecture",
		Positions: parser.Positions{
			parser.AbsoluteBox{PageNumber: 10, Left: 10, Top: 500, Right: 500, Bottom: 700},
		},
		Extra: map[string]any{"data": "img1_binary"},
	}

	img2 := parser.ImageItem{
		Text: "Figure 1: Architecture details",
		Positions: parser.Positions{
			parser.AbsoluteBox{PageNumber: 1, Left: 10, Top: 50, Right: 500, Bottom: 300},
		},
		Extra: map[string]any{"data": "img2_binary"},
	}

	res := ConcatenateResults([]parser.ParseResult{{JSON: []parser.DocItem{img1}}, {JSON: []parser.DocItem{img2}}}, plans)
	if len(res.JSON) != 2 {
		t.Fatalf("expected both images to remain discrete without dropping data, got %d", len(res.JSON))
	}

	outImg1 := res.JSON[0].(parser.ImageItem)
	outImg2 := res.JSON[1].(parser.ImageItem)
	if outImg1.Extra["data"] != "img1_binary" || outImg2.Extra["data"] != "img2_binary" {
		t.Fatalf("image payloads were corrupted or dropped: %+v, %+v", outImg1.Extra, outImg2.Extra)
	}
}

func TestConcatenateResults_HeaderlessTablePreservesFirstDataRow(t *testing.T) {
	plans := []ChapterPlan{
		{Index: 0, StartPage: 0, EndPage: 9, PageCount: 10},
		{Index: 1, StartPage: 10, EndPage: 19, PageCount: 10},
	}

	rowA := []entity.TableCell{{Text: "A"}, {Text: "1"}}
	rowB := []entity.TableCell{{Text: "B"}, {Text: "2"}}
	rowC := []entity.TableCell{{Text: "C"}, {Text: "3"}}
	rowD := []entity.TableCell{{Text: "D"}, {Text: "4"}}

	tests := []struct {
		name          string
		caption1      string
		caption2      string
		wantItems     int
		wantFirstCell []string
	}{
		{
			name:          "no continuation evidence keeps tables separate",
			wantItems:     2,
			wantFirstCell: []string{"A", "B", "A", "C", "D"},
		},
		{
			name:          "continuation caption stitches without dropping data rows",
			caption1:      "Financial Summary",
			caption2:      "Financial Summary (continued)",
			wantItems:     1,
			wantFirstCell: []string{"A", "B", "A", "C", "D"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t1 := parser.TableItem{
				Table: &entity.TableData{
					Grid:       [][]entity.TableCell{rowA, rowB},
					HeaderRows: 0,
					Caption:    tc.caption1,
					Page:       9,
				},
				Positions: parser.Positions{
					parser.AbsoluteBox{PageNumber: 10, Left: 10, Top: 500, Right: 500, Bottom: 700},
				},
			}
			t2 := parser.TableItem{
				Table: &entity.TableData{
					Grid:       [][]entity.TableCell{rowA, rowC, rowD},
					HeaderRows: 0,
					Caption:    tc.caption2,
					Page:       0,
				},
				Positions: parser.Positions{
					parser.AbsoluteBox{PageNumber: 1, Left: 10, Top: 50, Right: 500, Bottom: 200},
				},
			}

			res := ConcatenateResults([]parser.ParseResult{{JSON: []parser.DocItem{t1}}, {JSON: []parser.DocItem{t2}}}, plans)
			if len(res.JSON) != tc.wantItems {
				t.Fatalf("got %d table items, want %d", len(res.JSON), tc.wantItems)
			}

			var got []string
			for _, item := range res.JSON {
				tab, ok := item.(parser.TableItem)
				if !ok {
					t.Fatalf("expected TableItem, got %T", item)
				}
				if tab.Table.HeaderRows != 0 {
					t.Errorf("HeaderRows = %d, want 0", tab.Table.HeaderRows)
				}
				for _, row := range tab.Table.Grid {
					got = append(got, row[0].Text)
				}
			}
			if !reflect.DeepEqual(got, tc.wantFirstCell) {
				t.Errorf("first column data = %v, want %v", got, tc.wantFirstCell)
			}
		})
	}
}

// TestConcatenateResults_MixedHeaderHTMLPreservesRowScopedFirstDataRow covers
// the mixed-header HTML case: t1 declares a column header A/1, while t2's
// first row is explicitly row-scoped data whose text also reads A/1. The parser
// signals this via RowScopedFirstRow so stitchTables must not trim that row as
// a repeated column header, even when there is continuation evidence.
func TestConcatenateResults_MixedHeaderHTMLPreservesRowScopedFirstDataRow(t *testing.T) {
	plans := []ChapterPlan{
		{Index: 0, StartPage: 0, EndPage: 9, PageCount: 10},
		{Index: 1, StartPage: 10, EndPage: 19, PageCount: 10},
	}

	t1Table, err := tableutil.ParseTableHTML(
		`<table><tr><th>A</th><th>1</th></tr><tr><th scope="row">B</th><td>2</td></tr></table>`)
	if err != nil {
		t.Fatalf("ParseTableHTML(t1): %v", err)
	}
	t1Table.Caption = "Financial Summary"
	t1Table.Page = 9
	if t1Table.HeaderRows != 1 || t1Table.RowScopedFirstRow {
		t.Fatalf("t1 headerRows=%d rowScopedFirstRow=%v, want 1/false", t1Table.HeaderRows, t1Table.RowScopedFirstRow)
	}

	t2Table, err := tableutil.ParseTableHTML(
		`<table><tr><th scope="row">A</th><td>1</td></tr>` +
			`<tr><th scope="row">C</th><td>3</td></tr>` +
			`<tr><th scope="row">D</th><td>4</td></tr></table>`)
	if err != nil {
		t.Fatalf("ParseTableHTML(t2): %v", err)
	}
	t2Table.Page = 0
	if t2Table.HeaderRows != 0 || !t2Table.RowScopedFirstRow {
		t.Fatalf("t2 headerRows=%d rowScopedFirstRow=%v, want 0/true", t2Table.HeaderRows, t2Table.RowScopedFirstRow)
	}

	t1 := parser.TableItem{
		Table: t1Table,
		Positions: parser.Positions{
			parser.AbsoluteBox{PageNumber: 10, Left: 10, Top: 500, Right: 500, Bottom: 700},
		},
	}

	cases := []struct {
		name      string
		caption2  string
		wantItems int
	}{
		{name: "header text match without caption keeps tables separate", wantItems: 2},
		{name: "header text match with continuation caption stitches without dropping data", caption2: "Financial Summary (continued)", wantItems: 1},
	}
	wantFirstCol := []string{"A", "B", "A", "C", "D"}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tableCopy := *t2Table
			tableCopy.Caption = tc.caption2
			t2 := parser.TableItem{
				Table: &tableCopy,
				Positions: parser.Positions{
					parser.AbsoluteBox{PageNumber: 1, Left: 10, Top: 50, Right: 500, Bottom: 200},
				},
			}

			res := ConcatenateResults([]parser.ParseResult{{JSON: []parser.DocItem{t1}}, {JSON: []parser.DocItem{t2}}}, plans)
			if len(res.JSON) != tc.wantItems {
				t.Fatalf("got %d table items, want %d", len(res.JSON), tc.wantItems)
			}
			var got []string
			for i, item := range res.JSON {
				tab, ok := item.(parser.TableItem)
				if !ok {
					t.Fatalf("expected TableItem, got %T", item)
				}
				wantHeaderRows := 1
				if tc.wantItems == 2 && i == 1 {
					wantHeaderRows = 0
				}
				if tab.Table.HeaderRows != wantHeaderRows {
					t.Errorf("table %d HeaderRows = %d, want %d", i, tab.Table.HeaderRows, wantHeaderRows)
				}
				for _, row := range tab.Table.Grid {
					got = append(got, row[0].Text)
				}
			}
			if !reflect.DeepEqual(got, wantFirstCol) {
				t.Errorf("first column data = %v, want %v", got, wantFirstCol)
			}
		})
	}
}

// TestConcatenateResults_MixedScopeFirstRowRepeatedHeaderIsTrimmed covers a
// first row containing both a row-scoped <th> and a column-header <th>: it is
// a column header, so a continuation repeating it must still be trimmed.
func TestConcatenateResults_MixedScopeFirstRowRepeatedHeaderIsTrimmed(t *testing.T) {
	plans := []ChapterPlan{
		{Index: 0, StartPage: 0, EndPage: 9, PageCount: 10},
		{Index: 1, StartPage: 10, EndPage: 19, PageCount: 10},
	}

	t1Table, err := tableutil.ParseTableHTML(
		`<table><tr><th scope="row">Metric</th><th scope="col">Value</th></tr>` +
			`<tr><td>Rows</td><td>42</td></tr></table>`)
	if err != nil {
		t.Fatalf("ParseTableHTML(t1): %v", err)
	}
	if t1Table.HeaderRows != 1 || t1Table.RowScopedFirstRow {
		t.Fatalf("t1 headerRows=%d rowScopedFirstRow=%v, want 1/false", t1Table.HeaderRows, t1Table.RowScopedFirstRow)
	}
	t2Table, err := tableutil.ParseTableHTML(
		`<table><tr><th scope="row">Metric</th><th scope="col">Value</th></tr>` +
			`<tr><td>Calls</td><td>7</td></tr></table>`)
	if err != nil {
		t.Fatalf("ParseTableHTML(t2): %v", err)
	}
	if t2Table.HeaderRows != 1 || t2Table.RowScopedFirstRow {
		t.Fatalf("t2 headerRows=%d rowScopedFirstRow=%v, want 1/false", t2Table.HeaderRows, t2Table.RowScopedFirstRow)
	}

	t1 := parser.TableItem{
		Table: t1Table,
		Positions: parser.Positions{
			parser.AbsoluteBox{PageNumber: 10, Left: 10, Top: 500, Right: 500, Bottom: 700},
		},
	}
	t2 := parser.TableItem{
		Table: t2Table,
		Positions: parser.Positions{
			parser.AbsoluteBox{PageNumber: 1, Left: 10, Top: 50, Right: 500, Bottom: 200},
		},
	}

	res := ConcatenateResults([]parser.ParseResult{{JSON: []parser.DocItem{t1}}, {JSON: []parser.DocItem{t2}}}, plans)
	if len(res.JSON) != 1 {
		t.Fatalf("got %d table items, want 1", len(res.JSON))
	}
	stitched, ok := res.JSON[0].(parser.TableItem)
	if !ok {
		t.Fatalf("expected TableItem, got %T", res.JSON[0])
	}
	var got []string
	for _, row := range stitched.Table.Grid {
		got = append(got, row[0].Text)
	}
	want := []string{"Metric", "Rows", "Calls"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("first column data = %v, want %v", got, want)
	}
}

// TestConcatenateResults_FewerContinuationHeadersAvoidsOverTrimming covers a
// continuation that declares one header row while t1 declares two, with a
// row-scoped data row in t2 matching t1's second header. Trimming t1's full
// header run would delete that data row, so the rows must be kept instead.
func TestConcatenateResults_FewerContinuationHeadersAvoidsOverTrimming(t *testing.T) {
	plans := []ChapterPlan{
		{Index: 0, StartPage: 0, EndPage: 9, PageCount: 10},
		{Index: 1, StartPage: 10, EndPage: 19, PageCount: 10},
	}

	t1Table, err := tableutil.ParseTableHTML(
		`<table><tr><th>Col A</th><th>Col B</th></tr>` +
			`<tr><th>Sub A</th><th>Sub B</th></tr>` +
			`<tr><td>r1c1</td><td>r1c2</td></tr></table>`)
	if err != nil {
		t.Fatalf("ParseTableHTML(t1): %v", err)
	}
	t1Table.Caption = "Financial Summary"
	t1Table.Page = 9
	if t1Table.HeaderRows != 2 || t1Table.RowScopedFirstRow {
		t.Fatalf("t1 headerRows=%d rowScopedFirstRow=%v, want 2/false", t1Table.HeaderRows, t1Table.RowScopedFirstRow)
	}

	t2Table, err := tableutil.ParseTableHTML(
		`<table><tr><th scope="col">Col A</th><th scope="col">Col B</th></tr>` +
			`<tr><th scope="row">Sub A</th><td>Sub B</td></tr>` +
			`<tr><th scope="row">r2c1</th><td>r2c2</td></tr></table>`)
	if err != nil {
		t.Fatalf("ParseTableHTML(t2): %v", err)
	}
	t2Table.Page = 0
	if t2Table.HeaderRows != 1 || t2Table.RowScopedFirstRow {
		t.Fatalf("t2 headerRows=%d rowScopedFirstRow=%v, want 1/false", t2Table.HeaderRows, t2Table.RowScopedFirstRow)
	}

	t1 := parser.TableItem{
		Table: t1Table,
		Positions: parser.Positions{
			parser.AbsoluteBox{PageNumber: 10, Left: 10, Top: 500, Right: 500, Bottom: 700},
		},
	}

	cases := []struct {
		name         string
		caption2     string
		wantItems    int
		wantHeaderRs []int
	}{
		{name: "no caption keeps both tables separate", wantItems: 2, wantHeaderRs: []int{2, 1}},
		{name: "continuation caption stitches without trimming", caption2: "Financial Summary (continued)", wantItems: 1, wantHeaderRs: []int{2}},
	}
	wantFirstCol := []string{"Col A", "Sub A", "r1c1", "Col A", "Sub A", "r2c1"}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tableCopy := *t2Table
			tableCopy.Caption = tc.caption2
			t2 := parser.TableItem{
				Table: &tableCopy,
				Positions: parser.Positions{
					parser.AbsoluteBox{PageNumber: 1, Left: 10, Top: 50, Right: 500, Bottom: 200},
				},
			}

			res := ConcatenateResults([]parser.ParseResult{{JSON: []parser.DocItem{t1}}, {JSON: []parser.DocItem{t2}}}, plans)
			if len(res.JSON) != tc.wantItems {
				t.Fatalf("got %d table items, want %d", len(res.JSON), tc.wantItems)
			}
			var got []string
			for i, item := range res.JSON {
				tab, ok := item.(parser.TableItem)
				if !ok {
					t.Fatalf("expected TableItem, got %T", item)
				}
				if tab.Table.HeaderRows != tc.wantHeaderRs[i] {
					t.Errorf("table %d HeaderRows = %d, want %d", i, tab.Table.HeaderRows, tc.wantHeaderRs[i])
				}
				for _, row := range tab.Table.Grid {
					got = append(got, row[0].Text)
				}
			}
			if !reflect.DeepEqual(got, wantFirstCol) {
				t.Errorf("first column data = %v, want %v", got, wantFirstCol)
			}
		})
	}
}
