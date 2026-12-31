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

package esoscommon

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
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

func (f *fakeScroll) walk(t *testing.T) (int, error) {
	t.Helper()
	pages := 0
	err := scrollPaginate(t.Context(), f.fetch, f.close, func([]map[string]any) error {
		pages++
		return nil
	})
	return pages, err
}

func TestScrollPaginateWalksEveryPageUntilEmpty(t *testing.T) {
	fake := &fakeScroll{errAt: -1, pages: []scrollPage{
		{rows: []map[string]any{{"id": "a"}, {"id": "b"}}, scrollID: "s1"},
		{rows: []map[string]any{{"id": "c"}}, scrollID: "s2"},
		{scrollID: "s2"},
	}}
	var sizes []int
	err := scrollPaginate(t.Context(), fake.fetch, fake.close, func(page []map[string]any) error {
		sizes = append(sizes, len(page))
		if len(fake.askedFor) != len(sizes) {
			t.Fatalf("page %d arrived after %d requests, want one at a time", len(sizes), len(fake.askedFor))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sizes, []int{2, 1}) {
		t.Fatalf("page sizes = %v, want [2 1]", sizes)
	}
	if !slices.Equal(fake.askedFor, []string{"", "s1", "s2"}) {
		t.Fatalf("unexpected cursor sequence %v", fake.askedFor)
	}
	if !slices.Equal(fake.closedFor, []string{"s2"}) {
		t.Fatalf("closed = %v, want the last cursor once", fake.closedFor)
	}
}

// TestScrollPaginateClearsCursorOnFailure keeps a failed walk from leaving the
// server holding a cursor until the keep-alive expires.
func TestScrollPaginateClearsCursorOnFailure(t *testing.T) {
	boom := errors.New("scroll exploded")
	fake := &fakeScroll{errAt: 1, err: boom, pages: []scrollPage{
		{rows: []map[string]any{{"id": "a"}}, scrollID: "s1"},
		{},
	}}
	_, err := fake.walk(t)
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
		{rows: []map[string]any{{"id": "a"}}, scrollID: "s1"},
		{rows: []map[string]any{{"id": "b"}}, scrollID: "s2"},
		{rows: nil, scrollID: "s2"},
	}}
	calls := 0
	visit := func([]map[string]interface{}) error {
		calls++
		return types.ErrStopWalk
	}

	if err := scrollPaginate(t.Context(), fake.fetch, fake.close, visit); err != nil {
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
	pages, err := fake.walk(t)
	if err != nil {
		t.Fatalf("scrollPaginate: %v", err)
	}
	if pages != 0 {
		t.Fatalf("pages = %v, want none", pages)
	}
	if len(fake.closedFor) != 0 {
		t.Fatalf("closed = %v, want no clear without a cursor", fake.closedFor)
	}
}

func TestScrollUsesConfiguredInitialMethod(t *testing.T) {
	var methods []string
	var firstQuery string
	walker := ChunkWalker{
		InitialScrollMethod: http.MethodGet,
		Perform: func(r *http.Request) (*http.Response, error) {
			methods = append(methods, r.Method)
			if len(methods) == 1 {
				firstQuery = r.URL.RawQuery
			}
			body := `{"_scroll_id":"s1","timed_out":false,"terminated_early":false,"_shards":{"failed":0},"hits":{"hits":[]}}`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
		},
	}
	err := walker.Scroll(t.Context(), []string{"idx"}, nil, nil, func([]map[string]any) error { return nil })
	if err != nil {
		t.Fatalf("Scroll() error = %v", err)
	}
	if len(methods) == 0 || methods[0] != http.MethodGet {
		t.Fatalf("initial scroll method = %v, want GET", methods)
	}
	if !strings.Contains(firstQuery, "scroll=1m") {
		t.Fatalf("initial scroll query = %q, want scroll=1m", firstQuery)
	}
}
