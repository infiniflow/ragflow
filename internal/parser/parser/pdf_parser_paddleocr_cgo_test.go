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

//go:build cgo

package parser

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
)

func TestPaddleOCRPDFResultPageGeometry(t *testing.T) {
	data, err := os.ReadFile("testdata/paddleocr_pages.pdf")
	if err != nil {
		t.Fatal(err)
	}
	text := "body"
	response := &models.OCRFileResponse{Text: &text, Pages: []models.OCRPage{
		{Index: 0, Width: 1191, Height: 1684, Blocks: []models.OCRBlock{{Text: "first", Label: "text", BBox: []float64{174, 146, 1015, 240}}}},
		{Index: 1, Width: 900, Height: 1200},
		{Index: 2, Width: 600, Height: 800, Blocks: []models.OCRBlock{{Text: "third", Label: "text", BBox: []float64{30, 40, 300, 160}}, {Text: "<table><tr><td>42</td></tr></table>", Label: "table", BBox: []float64{30, 200, 300, 400}}}},
	}}
	result := OCRPDFResult(t.Context(), "PaddleOCR", "sample.pdf", data, response)
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if result.File["page_count"] != 3 || len(result.JSON) != 3 {
		t.Fatalf("result=%+v", result)
	}
	third := result.JSON[1].ToMap()
	if !reflect.DeepEqual(third["positions"], [][]any{{3, float64(15), float64(150), float64(20), float64(80)}}) {
		t.Fatalf("third positions=%v", third["positions"])
	}
	table := result.JSON[2].ToMap()
	// TableData must carry the same source page as the highlight boxes.
	if table["table"].(*entity.TableData).Page != 3 {
		t.Fatalf("table data page=%v", table["table"])
	}
	if table["page_number"] != 3 {
		t.Fatalf("table page=%v", table)
	}
}

// Normalized boxes land in PDF points of their own page: page 3 of the
// fixture is 300x400 points. OCR dimensions with another aspect ratio
// (1000x1000) do not drop the geometry of a Normalized page.
func TestPaddleOCRPDFResultNormalizedPageGeometry(t *testing.T) {
	data, err := os.ReadFile("testdata/paddleocr_pages.pdf")
	if err != nil {
		t.Fatal(err)
	}
	response := &models.OCRFileResponse{Pages: []models.OCRPage{{Index: 2, Normalized: true, Width: 1000, Height: 1000, Blocks: []models.OCRBlock{{Text: "body", Label: "text", BBox: []float64{0.25, 0.5, 0.75, 0.75}}}}}}
	result := OCRPDFResult(t.Context(), "Nace", "sample.pdf", data, response)
	if result.Err != nil || len(result.JSON) != 1 || strings.Contains(strings.Join(result.Warnings, "\n"), "aspect ratio") {
		t.Fatalf("result=%+v", result)
	}
	if got := result.JSON[0].ToMap()["positions"]; !reflect.DeepEqual(got, [][]any{{3, float64(75), float64(225), float64(200), float64(300)}}) {
		t.Fatalf("positions=%v", got)
	}
}

func TestPaddleOCRPDFResultLocatesUnstructuredTableText(t *testing.T) {
	data, err := os.ReadFile("testdata/paddleocr_pages.pdf")
	if err != nil {
		t.Fatal(err)
	}
	response := &models.OCRFileResponse{Pages: []models.OCRPage{{Index: 0, Width: 1191, Height: 1684, Blocks: []models.OCRBlock{{Text: "Item: 42", Label: "table", BBox: []float64{20, 40, 100, 120}}}}}}
	result := OCRPDFResult(t.Context(), "PaddleOCR", "sample.pdf", data, response)
	if result.Err != nil || len(result.JSON) != 1 {
		t.Fatalf("result=%+v", result)
	}
	item := result.JSON[0].ToMap()
	if item["doc_type_kwd"] != "text" || item["text"] != "Item: 42" || item["positions"] == nil {
		t.Fatalf("item=%v", item)
	}
}

func TestPaddleOCRPDFResultKeepsGeometryAfterOnePageFails(t *testing.T) {
	data, err := os.ReadFile("testdata/paddleocr_pages.pdf")
	if err != nil {
		t.Fatal(err)
	}
	block := models.OCRBlock{Label: "text", Text: "body", BBox: []float64{10, 20, 100, 200}}
	response := &models.OCRFileResponse{Pages: []models.OCRPage{{Index: 0, Width: 1191, Height: 1684, Blocks: []models.OCRBlock{block}}, {Index: 99, Width: 1191, Height: 1684, Blocks: []models.OCRBlock{block}}}}
	result := OCRPDFResult(t.Context(), "PaddleOCR", "sample.pdf", data, response)
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if result.File["page_count"] != 3 {
		t.Fatalf("source page count=%v", result.File["page_count"])
	}
	if len(result.Warnings) == 0 || result.JSON[0].ToMap()["positions"] == nil || result.JSON[1].ToMap()["positions"] != nil {
		t.Fatalf("result=%+v", result)
	}
}

func TestPaddleOCRPDFResultLocatesMediaRegions(t *testing.T) {
	data, err := os.ReadFile("testdata/paddleocr_pages.pdf")
	if err != nil {
		t.Fatal(err)
	}
	response := &models.OCRFileResponse{Pages: []models.OCRPage{{Index: 0, Width: 1191, Height: 1684, Blocks: []models.OCRBlock{
		{Label: "figure", Text: "![pipeline](https://example.invalid/p.png)", BBox: []float64{10, 20, 100, 120}},
		{Label: "image", Text: "Figure 1: pipeline", BBox: []float64{10, 130, 100, 230}},
	}}}}
	result := OCRPDFResult(t.Context(), "PaddleOCR", "sample.pdf", data, response)
	if result.Err != nil || len(result.JSON) != 2 {
		t.Fatalf("result=%+v", result)
	}
	for i, want := range [][]any{
		{1, float64(5), float64(50), float64(10), float64(60)},
		{1, float64(5), float64(50), float64(65), float64(115)},
	} {
		fields := result.JSON[i].ToMap()
		positions, ok := fields["_pdf_positions"].([][]any)
		if !ok || len(positions) != 1 || !reflect.DeepEqual(positions[0], want) {
			t.Fatalf("item %d positions = %v, want %v", i, fields["_pdf_positions"], want)
		}
		if !reflect.DeepEqual(fields["positions"], fields["_pdf_positions"]) {
			t.Fatalf("item %d positions mismatch: %v vs %v", i, fields["positions"], fields["_pdf_positions"])
		}
	}
}

func TestPaddleOCRPDFResultDropsMismatchedPageGeometry(t *testing.T) {
	data, err := os.ReadFile("testdata/paddleocr_pages.pdf")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name          string
		index         int
		width, height float64
		located       bool
	}{
		{"resized", 0, 1191, 1684, true},
		{"pixel rounding", 0, 1192, 1684, true},
		{"cropped proportions", 0, 1191, 1400, false},
		{"post-rotation proportions", 2, 600, 800, true},
		{"unrotated OCR", 2, 800, 600, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := &models.OCRFileResponse{Pages: []models.OCRPage{{
				Index: tc.index, Width: tc.width, Height: tc.height,
				Blocks: []models.OCRBlock{
					{Text: "body", BBox: []float64{30, 40, 100, 160}},
					{Text: "second", BBox: []float64{30, 200, 100, 240}},
				},
			}}}
			result := OCRPDFResult(t.Context(), "PaddleOCR", "sample.pdf", data, response)
			if result.Err != nil || len(result.JSON) != 2 {
				t.Fatalf("result=%+v", result)
			}
			for _, item := range result.JSON {
				fields := item.ToMap()
				if fields["page_number"] != tc.index+1 || (fields["positions"] != nil) != tc.located {
					t.Fatalf("item=%v", fields)
				}
			}
			warnings := 0
			for _, warning := range result.Warnings {
				if strings.Contains(warning, "aspect ratio") {
					warnings++
				}
			}
			wantWarnings := 0
			if !tc.located {
				wantWarnings = 1
			}
			if warnings != wantWarnings {
				t.Fatalf("warnings=%v", result.Warnings)
			}
		})
	}
}

func TestPaddleOCRPDFResultKeepsMediaItems(t *testing.T) {
	data, err := os.ReadFile("testdata/paddleocr_pages.pdf")
	if err != nil {
		t.Fatal(err)
	}
	response := &models.OCRFileResponse{Pages: []models.OCRPage{{Index: 0, Width: 1191, Height: 1684, Blocks: []models.OCRBlock{
		{Label: "figure", Text: "![pipeline](https://example.invalid/p.png)", BBox: []float64{10, 20, 100, 120}},
		{Label: "image", Text: "Figure 1: pipeline", BBox: []float64{10, 130, 100, 230}},
		{Label: "chart", Text: "![chart](https://example.invalid/c.png)", BBox: []float64{10, 240, 100, 340}},
		{Label: "seal", Text: "![seal](https://example.invalid/s.png)", BBox: []float64{10, 350, 100, 450}},
		{Text: "![uncaptioned](https://example.invalid/u.png)", BBox: []float64{10, 460, 100, 560}},
	}}}}
	result := OCRPDFResult(t.Context(), "PaddleOCR", "sample.pdf", data, response)
	if result.Err != nil || len(result.JSON) != 5 {
		t.Fatalf("result=%+v", result)
	}
	for i, wantText := range []string{"", "Figure 1: pipeline", "", "", ""} {
		item := result.JSON[i].ToMap()
		gotText, _ := item["text"].(string)
		if item["doc_type_kwd"] != "image" || item["layout"] != "figure" || gotText != wantText {
			t.Fatalf("item %d = %v", i, item)
		}
		if item["page_number"] != 1 {
			t.Fatalf("item %d page_number = %v", i, item["page_number"])
		}
		if item["positions"] == nil {
			t.Fatalf("item %d lost its crop region: %v", i, item)
		}
	}
}

func TestPaddleOCRMediaItemsSurviveNormalize(t *testing.T) {
	data, err := os.ReadFile("testdata/paddleocr_pages.pdf")
	if err != nil {
		t.Fatal(err)
	}
	response := &models.OCRFileResponse{Pages: []models.OCRPage{{Index: 0, Width: 1191, Height: 1684, Blocks: []models.OCRBlock{
		{Label: "figure", Text: "![pipeline](https://example.invalid/p.png)", BBox: []float64{10, 20, 100, 120}},
		{Label: "image", Text: "Figure 1: pipeline", BBox: []float64{10, 130, 100, 230}},
	}}}}
	result := NewPDFParser().NormalizeResult(t.Context(), "sample.pdf", OCRPDFResult(t.Context(), "PaddleOCR", "sample.pdf", data, response))
	if result.Err != nil || len(result.JSON) != 2 {
		t.Fatalf("result=%+v", result)
	}
	for i, wantText := range []string{"", "Figure 1: pipeline"} {
		item := result.JSON[i].ToMap()
		gotText, _ := item["text"].(string)
		if item["doc_type_kwd"] != "image" || item["layout"] != "figure" || gotText != wantText || item["page_number"] != 1 {
			t.Fatalf("item %d = %v", i, item)
		}
	}
}

// A response may list the same page twice at different raster sizes. Each
// entry's blocks are scaled by that entry's raster, not by the last one seen.
func TestOCRPDFResultScalesRepeatedPageByItsOwnRaster(t *testing.T) {
	data, err := os.ReadFile("testdata/paddleocr_pages.pdf")
	if err != nil {
		t.Fatal(err)
	}
	response := &models.OCRFileResponse{Pages: []models.OCRPage{
		{Index: 0, Width: 1191, Height: 1684, Blocks: []models.OCRBlock{{Text: "first pass", Label: "text", BBox: []float64{174, 146, 1015, 240}}}},
		{Index: 0, Width: 2382, Height: 3368, Blocks: []models.OCRBlock{{Text: "second pass", Label: "text", BBox: []float64{348, 292, 2030, 480}}}},
	}}
	result := OCRPDFResult(t.Context(), "MiniCPM-OCR", "sample.pdf", data, response)
	if result.Err != nil || len(result.JSON) != 2 {
		t.Fatalf("result=%+v", result)
	}
	want := [][]any{{1, float64(87), 507.5, float64(73), float64(120)}}
	for i, item := range result.JSON {
		if got := item.ToMap()["_pdf_positions"]; !reflect.DeepEqual(got, want) {
			t.Fatalf("item %d positions = %v, want %v (the same region at either raster size)", i, got, want)
		}
	}
}
