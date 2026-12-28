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
	"strings"
	"testing"
)

func TestPDFParser_ParseWithResult_CGOInvalidPDF(t *testing.T) {
	ctx := t.Context()

	pdf := NewPDFParser()
	res := pdf.ParseWithResult(ctx, "bad.pdf", []byte("not a valid pdf"))
	if res.Err == nil {
		t.Fatal("want parse error for invalid PDF bytes, got nil")
	}
}

func TestPDFParser_ParseWithResult_CGOEmpty(t *testing.T) {
	ctx := t.Context()
	pdf := NewPDFParser()
	res := pdf.ParseWithResult(ctx, "empty.pdf", nil)
	if res.Err != nil {
		t.Fatalf("empty input: want nil err, got %v", res.Err)
	}
	if !res.Produced() {
		t.Fatalf("produced = %t, want true", res.Produced())
	}
	if got, want := res.File["name"], "empty.pdf"; got != want {
		t.Fatalf("File.name = %v, want %v", got, want)
	}
	if got := res.File["page_count"]; got != 0 {
		t.Fatalf("File.page_count = %v, want 0", got)
	}
	outline, ok := res.File["outline"].([]map[string]any)
	if !ok {
		t.Fatalf("File.outline type = %T, want []map[string]any", res.File["outline"])
	}
	if len(outline) != 0 {
		t.Fatalf("File.outline len = %d, want 0", len(outline))
	}
	if len(res.JSON) != 1 {
		t.Fatalf("JSON len = %d, want 1", len(res.JSON))
	}
	if text, _ := res.JSON[0].ToMap()["text"].(string); strings.TrimSpace(text) != "" {
		t.Fatalf("JSON[0].text = %q, want empty", text)
	}
}
