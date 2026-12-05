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

package elasticsearch

import (
	"context"
	"errors"
	"testing"

	"ragflow/internal/engine/types"
)

// fakeScroll serves canned pages and records the cursor each request asked for,
// so a test can assert the walk advances on scroll ids rather than on an offset.
type fakeScroll struct {
	pages     []scrollPage
	errAt     int
	err       error
	askedFor  []string
	closedFor []string
	calls     int
}

func (f *fakeScroll) fetch(_ context.Context, scrollID string) (scrollPage, error) {
	f.askedFor = append(f.askedFor, scrollID)
	if f.errAt >= 0 && f.calls == f.errAt {
		return scrollPage{}, f.err
	}
	page := f.pages[f.calls]
	f.calls++
	return page, nil
}

func (f *fakeScroll) close(_ context.Context, scrollID string) {
	f.closedFor = append(f.closedFor, scrollID)
}

func fetchRows(ids ...string) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(ids))
	for _, id := range ids {
		out = append(out, map[string]interface{}{"id": id})
	}
	return out
}

func collect(t *testing.T, pages *[][]map[string]interface{}) func([]map[string]interface{}) error {
	t.Helper()
	return func(page []map[string]interface{}) error {
		*pages = append(*pages, page)
		return nil
	}
}

// TestScrollPaginateWalksEveryPageUntilEmpty is the point of the contract: the
// walk ends when the engine returns an empty page, not when an offset reaches a
// window, so the number of rows is not bounded by index.max_result_window.
func TestScrollPaginateWalksEveryPageUntilEmpty(t *testing.T) {
	fake := &fakeScroll{errAt: -1, pages: []scrollPage{
		{rows: fetchRows("a", "b"), scrollID: "s1"},
		{rows: fetchRows("c", "d"), scrollID: "s2"},
		{rows: nil, scrollID: "s2"},
	}}
	var pages [][]map[string]interface{}

	if err := scrollPaginate(context.Background(), fake.fetch, fake.close, collect(t, &pages)); err != nil {
		t.Fatalf("scrollPaginate: %v", err)
	}
	if len(pages) != 2 {
		t.Fatalf("pages handed over = %d, want 2", len(pages))
	}
	// The first request opens the walk, the rest follow the cursor the previous
	// page returned.
	wantAsked := []string{"", "s1", "s2"}
	if len(fake.askedFor) != len(wantAsked) {
		t.Fatalf("requests = %v, want %v", fake.askedFor, wantAsked)
	}
	for i := range wantAsked {
		if fake.askedFor[i] != wantAsked[i] {
			t.Fatalf("requests = %v, want %v", fake.askedFor, wantAsked)
		}
	}
	if len(fake.closedFor) != 1 || fake.closedFor[0] != "s2" {
		t.Fatalf("closed = %v, want the last cursor once", fake.closedFor)
	}
}

// TestScrollPaginateHandsOverOnePageAtATime is why the streaming shape exists: a
// caller aggregating over a set of any size only ever holds one page.
func TestScrollPaginateHandsOverOnePageAtATime(t *testing.T) {
	fake := &fakeScroll{errAt: -1, pages: []scrollPage{
		{rows: fetchRows("a", "b"), scrollID: "s1"},
		{rows: fetchRows("c"), scrollID: "s2"},
		{rows: nil, scrollID: "s2"},
	}}
	seen, maxPage := 0, 0
	visit := func(page []map[string]interface{}) error {
		seen++
		if len(page) > maxPage {
			maxPage = len(page)
		}
		// The point of the contract: a page arrives before the next request is
		// made, so the walk never materializes the whole set.
		if len(fake.askedFor) != seen {
			t.Fatalf("page %d arrived after %d requests, want one at a time", seen, len(fake.askedFor))
		}
		return nil
	}

	if err := scrollPaginate(context.Background(), fake.fetch, fake.close, visit); err != nil {
		t.Fatalf("scrollPaginate: %v", err)
	}
	if seen != 2 || maxPage != 2 {
		t.Fatalf("pages = %d, largest = %d, want 2 and 2", seen, maxPage)
	}
}

// TestScrollPaginateClearsCursorOnFailure keeps a failed walk from leaving the
// server holding a cursor until the keep-alive expires.
func TestScrollPaginateClearsCursorOnFailure(t *testing.T) {
	boom := errors.New("scroll exploded")
	fake := &fakeScroll{errAt: 1, err: boom, pages: []scrollPage{
		{rows: fetchRows("a"), scrollID: "s1"},
		{},
	}}
	var pages [][]map[string]interface{}

	err := scrollPaginate(context.Background(), fake.fetch, fake.close, collect(t, &pages))
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if len(fake.closedFor) != 1 || fake.closedFor[0] != "s1" {
		t.Fatalf("closed = %v, want the open cursor cleared", fake.closedFor)
	}
}

// TestScrollPaginateStopsEarly covers a caller that has what it needs from the
// first page: ErrStopWalk ends the walk without an error and still clears the
// cursor.
func TestScrollPaginateStopsEarly(t *testing.T) {
	fake := &fakeScroll{errAt: -1, pages: []scrollPage{
		{rows: fetchRows("a"), scrollID: "s1"},
		{rows: fetchRows("b"), scrollID: "s2"},
		{rows: nil, scrollID: "s2"},
	}}
	calls := 0
	visit := func([]map[string]interface{}) error {
		calls++
		return types.ErrStopWalk
	}

	if err := scrollPaginate(context.Background(), fake.fetch, fake.close, visit); err != nil {
		t.Fatalf("scrollPaginate: %v", err)
	}
	if calls != 1 || fake.calls != 1 {
		t.Fatalf("visit calls = %d, fetches = %d, want 1 and 1", calls, fake.calls)
	}
	if len(fake.closedFor) != 1 || fake.closedFor[0] != "s1" {
		t.Fatalf("closed = %v, want the cursor cleared on early exit", fake.closedFor)
	}
}

// TestScrollPaginateEmptyFirstPageClosesNothing covers a set with no rows: the
// engine may not hand out a cursor at all, and there is nothing to clear.
func TestScrollPaginateEmptyFirstPageClosesNothing(t *testing.T) {
	fake := &fakeScroll{errAt: -1, pages: []scrollPage{{rows: nil}}}
	var pages [][]map[string]interface{}

	if err := scrollPaginate(context.Background(), fake.fetch, fake.close, collect(t, &pages)); err != nil {
		t.Fatalf("scrollPaginate: %v", err)
	}
	if len(pages) != 0 {
		t.Fatalf("pages = %v, want none", pages)
	}
	if len(fake.closedFor) != 0 {
		t.Fatalf("closed = %v, want no clear without a cursor", fake.closedFor)
	}
}
