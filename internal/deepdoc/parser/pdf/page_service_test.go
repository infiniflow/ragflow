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

// fakePageParser records the requests it receives and returns one text box per
// page, standing in for the Deep Doc Parser docker's page service.
type fakePageParser struct {
	mu    sync.Mutex
	calls []doctype.PageInput
}

func (f *fakePageParser) ParsePage(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, in)
	f.mu.Unlock()
	return doctype.PageParseResult{
		PageNumber: in.PageNumber,
		PageHeight: in.Zoom * 10,
		PageWidth:  in.Zoom * 8,
		Boxes: []pdf.TextBox{{
			Text: "page-text", X0: 1, X1: 20, Top: 1, Bottom: 8,
			PageNumber: in.PageNumber, HasPageNumber: true,
		}},
	}, nil
}

// TestParseWithPageClient drives the ragflow-side page pipeline: open PDF →
// render + extract chars per page → POST to the page service → assemble the
// page results into a document ParseResult. It is the RED test for S4 parseFn.
func TestParseWithPageClient(t *testing.T) {
	engine := &MockEngine{NumPages: 2, RenderW: 300, RenderH: 300}
	fp := &fakePageParser{}
	cfg := pdf.DefaultParserConfig()
	p := NewParser(cfg)

	res, err := p.ParseWithPageClient(t.Context(), engine, fp)
	if err != nil {
		t.Fatalf("ParseWithPageClient: %v", err)
	}
	if len(fp.calls) != 2 {
		t.Fatalf("page service called %d times, want 2", len(fp.calls))
	}
	// Pages are processed concurrently, so call order is not deterministic;
	// assert the set of page numbers and that each carried a rendered image.
	seen := map[int]bool{}
	fp.mu.Lock()
	calls := append([]doctype.PageInput(nil), fp.calls...)
	fp.mu.Unlock()
	for _, c := range calls {
		seen[c.PageNumber] = true
		if c.Image == nil {
			t.Errorf("page %d image is nil (rendered page not sent)", c.PageNumber)
		}
		if c.Zoom <= 0 {
			t.Errorf("page %d zoom = %v, want > 0", c.PageNumber, c.Zoom)
		}
	}
	for pg := 0; pg < 2; pg++ {
		if !seen[pg] {
			t.Errorf("page %d was not sent to the page service", pg)
		}
	}
	if len(res.Sections) == 0 {
		t.Fatalf("no sections assembled from page results: %+v", res)
	}
}
