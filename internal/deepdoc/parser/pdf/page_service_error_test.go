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
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	doctype "ragflow/internal/deepdoc/parser/type"
)

// scriptedPageParser returns a per-page result so tests can inject a page-level
// failure (Err/Cancelled) while keeping a valid box payload for assembly.
type scriptedPageParser struct {
	resultFor func(pg int) doctype.PageParseResult
}

func (s *scriptedPageParser) ParsePage(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
	if s.resultFor != nil {
		return s.resultFor(in.PageNumber), nil
	}
	return doctype.PageParseResult{PageNumber: in.PageNumber}, nil
}

func okScriptedPage(pg int) doctype.PageParseResult {
	return doctype.PageParseResult{
		PageNumber: pg,
		PageHeight: 300, PageWidth: 300,
		Boxes: []pdf.TextBox{{
			Text: "page-text", X0: 1, X1: 20, Top: 1, Bottom: 8,
			PageNumber: pg, HasPageNumber: true,
		}},
	}
}

// TestParseWithPageClient_PropagatesPageError is RED: a page-service result
// carrying a fatal Err must surface as a non-nil error. The partial document
// (successful pages) must still be assembled, matching processPages semantics.
func TestParseWithPageClient_PropagatesPageError(t *testing.T) {
	engine := &MockEngine{NumPages: 2, RenderW: 300, RenderH: 300}
	sp := &scriptedPageParser{resultFor: func(pg int) doctype.PageParseResult {
		r := okScriptedPage(pg)
		if pg == 1 {
			r.Err = "tsr inference failed"
		}
		return r
	}}
	p := NewParser(pdf.DefaultParserConfig())

	res, err := p.ParseWithPageClient(t.Context(), engine, sp)
	if err == nil {
		t.Fatal("ParseWithPageClient returned nil error despite a page result carrying Err; page error was swallowed")
	}
	if res == nil {
		t.Fatal("ParseWithPageClient returned nil result; want the assembled partial document")
	}
	if len(res.Sections) == 0 {
		t.Fatal("partial document has no sections; successful page content was dropped")
	}
}

// TestParseWithPageClient_CancelledPagePropagates is RED: a cancelled page
// result must surface as a non-nil error, not be silently dropped.
func TestParseWithPageClient_CancelledPagePropagates(t *testing.T) {
	engine := &MockEngine{NumPages: 1, RenderW: 300, RenderH: 300}
	sp := &scriptedPageParser{resultFor: func(pg int) doctype.PageParseResult {
		r := okScriptedPage(pg)
		r.Err = "context canceled"
		r.Cancelled = true
		return r
	}}
	p := NewParser(pdf.DefaultParserConfig())

	_, err := p.ParseWithPageClient(t.Context(), engine, sp)
	if err == nil {
		t.Fatal("cancelled page result produced nil error; cancellation was swallowed")
	}
}

// TestParseWithPageClient_SubmitFailurePropagates is RED: a pre-cancelled
// context makes SubmitTo fail; that failure must be recorded and returned.
func TestParseWithPageClient_SubmitFailurePropagates(t *testing.T) {
	engine := &MockEngine{NumPages: 2, RenderW: 300, RenderH: 300}
	sp := &scriptedPageParser{resultFor: okScriptedPage}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p := NewParser(pdf.DefaultParserConfig())

	_, err := p.ParseWithPageClient(ctx, engine, sp)
	if err == nil {
		t.Fatal("pre-cancelled context produced nil error; SubmitTo failure was swallowed")
	}
}
