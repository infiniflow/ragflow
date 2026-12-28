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

package pdf

import (
	"context"
	"sync"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	doctype "ragflow/internal/deepdoc/parser/type"
)

// pageInputRecorder implements the NEW PageParser signature (ParsePage(ctx,
// PageInput)). It records the Go-level input so the test can observe what the
// page pipeline hands to the parser.
type pageInputRecorder struct {
	mu     sync.Mutex
	inputs []doctype.PageInput
}

func (r *pageInputRecorder) ParsePage(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
	r.mu.Lock()
	r.inputs = append(r.inputs, in)
	r.mu.Unlock()
	return doctype.PageParseResult{
		PageNumber: in.PageNumber,
		PageHeight: 100, PageWidth: 80,
		Boxes: []doctype.TextBox{{Text: "page-text", Top: 1, Bottom: 8}},
	}, nil
}

// TestParseWithPageClientPassesImageDirectly is the RED test for the page-parser
// signature migration: the PDF pipeline must pass the rendered image.Image
// straight into PageInput (no encode in the pipeline — encoding is the remote
// parser's job). This fake only satisfies the new signature, so before the
// interface is migrated the test cannot compile (signature contract unmet).
func TestParseWithPageClientPassesImageDirectly(t *testing.T) {
	engine := &MockEngine{NumPages: 2, RenderW: 300, RenderH: 300}
	rec := &pageInputRecorder{}
	p := NewParser(pdf.DefaultParserConfig())

	res, err := p.ParseWithPageClient(t.Context(), engine, rec)
	if err != nil {
		t.Fatalf("ParseWithPageClient: %v", err)
	}
	rec.mu.Lock()
	inputs := append([]doctype.PageInput(nil), rec.inputs...)
	rec.mu.Unlock()
	if len(inputs) != 2 {
		t.Fatalf("page parser called %d times, want 2", len(inputs))
	}
	seen := map[int]bool{}
	for _, in := range inputs {
		seen[in.PageNumber] = true
		if in.Image == nil {
			t.Errorf("page %d Image is nil; the rendered page must be passed as image.Image", in.PageNumber)
			continue
		}
		if b := in.Image.Bounds(); b.Dx() == 0 || b.Dy() == 0 {
			t.Errorf("page %d Image bounds = %v, want non-empty", in.PageNumber, b)
		}
		if in.Zoom != pdf.DlaScale {
			t.Errorf("page %d Zoom = %v, want %v", in.PageNumber, in.Zoom, pdf.DlaScale)
		}
	}
	for pg := 0; pg < 2; pg++ {
		if !seen[pg] {
			t.Errorf("page %d was not passed to the page parser", pg)
		}
	}
	if len(res.Sections) == 0 {
		t.Fatalf("no sections assembled: %+v", res)
	}
}
