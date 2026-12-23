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
	"sync/atomic"
	"testing"
	"time"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	doctype "ragflow/internal/deepdoc/parser/type"
)

// overlapPageParser briefly sleeps in each ParsePage and records the peak
// number of simultaneous calls. It never blocks on a channel, so the test
// cannot deadlock regardless of whether the pipeline is serial or concurrent.
type overlapPageParser struct {
	active atomic.Int32
	peak   atomic.Int32
}

func (o *overlapPageParser) ParsePage(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
	n := o.active.Add(1)
	for {
		cur := o.peak.Load()
		if n <= cur || o.peak.CompareAndSwap(cur, n) {
			break
		}
	}
	time.Sleep(60 * time.Millisecond)
	o.active.Add(-1)
	return doctype.PageParseResult{PageNumber: in.PageNumber, PageHeight: 100, PageWidth: 100}, nil
}

// TestParseWithPageClientRunsPagesConcurrently is the RED test for keeping
// PageConcurrency meaningful on the unified PageParser path: with several
// pages, more than one ParsePage must be in flight at once. A serial pipeline
// yields peak==1 and fails this assertion.
func TestParseWithPageClientRunsPagesConcurrently(t *testing.T) {
	orig := PageConcurrency()
	SetPageConcurrency(3)
	t.Cleanup(func() { SetPageConcurrency(orig) })

	const pages = 3
	op := &overlapPageParser{}
	engine := &MockEngine{NumPages: pages, RenderW: 100, RenderH: 100}
	p := NewParser(pdf.DefaultParserConfig())

	if _, err := p.ParseWithPageClient(t.Context(), engine, op); err != nil {
		t.Fatalf("ParseWithPageClient: %v", err)
	}
	if got := op.peak.Load(); got < 2 {
		t.Fatalf("peak concurrent ParsePage = %d, want >= 2 (page parsing must honor PageConcurrency)", got)
	}
}
