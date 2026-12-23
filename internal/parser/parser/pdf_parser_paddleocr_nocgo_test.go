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

//go:build !cgo

package parser

import (
	"os"
	"strings"
	"testing"

	"ragflow/internal/entity/models"
)

func TestPaddleOCRPDFResultWithoutCGOKeepsTextAndPageIdentity(t *testing.T) {
	data, err := os.ReadFile("testdata/paddleocr_pages.pdf")
	if err != nil {
		t.Fatal(err)
	}
	response := &models.OCRFileResponse{Pages: []models.OCRPage{{Index: 2, Width: 900, Height: 800, Blocks: []models.OCRBlock{{Text: "body", Label: "text", BBox: []float64{30, 40, 300, 160}}}}}}
	result := OCRPDFResult(t.Context(), "PaddleOCR", "sample.pdf", data, response)
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if len(result.JSON) != 1 || result.File["page_count"] != 3 {
		t.Fatalf("result=%+v", result)
	}
	item := result.JSON[0].ToMap()
	if item["text"] != "body" || item["page_number"] != 3 || item["positions"] != nil || item["_pdf_positions"] != nil {
		t.Fatalf("degraded item=%v", item)
	}
	if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "requires cgo") {
		t.Fatalf("warnings=%v", result.Warnings)
	}
}
