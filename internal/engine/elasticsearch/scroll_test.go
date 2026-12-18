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
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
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

// TestWalkMetadataScansWithScrollNotOffset pins the metadata scan on the doc-meta
// index: SearchMetadata's from/size paging is refused past
// index.max_result_window, so a caller that must read the whole store has to be
// given a cursor walk instead.
func TestWalkMetadataScansWithScrollNotOffset(t *testing.T) {
	const indexName = "ragflow_doc_meta_tenant-a"

	var openBody map[string]interface{}
	opens, nexts, closes := 0, 0, 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		switch {
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/_search/scroll"):
			closes++
			_, _ = w.Write([]byte(`{"succeeded":true}`))
		case r.URL.Path == "/_search/scroll":
			nexts++
			_, _ = w.Write([]byte(`{"_scroll_id":"c2","hits":{"total":{"value":2},"hits":[]}}`))
		case r.URL.Path == "/"+indexName+"/_search":
			opens++
			if r.URL.Query().Get("scroll") == "" {
				t.Errorf("search must open a cursor, query = %q", r.URL.RawQuery)
			}
			raw, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(raw, &openBody); err != nil {
				t.Errorf("decode search body: %v", err)
			}
			_, _ = w.Write([]byte(`{"_scroll_id":"c1","hits":{"total":{"value":2},"hits":[` +
				`{"_id":"doc-1","_index":"` + indexName + `","_source":{"meta_fields":{"author":"Alice"}}},` +
				`{"_id":"doc-2","_index":"` + indexName + `","_source":{"meta_fields":{"author":"Bob"}}}]}}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	engine := newTestEngine(t, server.URL)
	var rows []map[string]interface{}
	if err := engine.WalkMetadata(t.Context(), "tenant-a", []string{"kb-1"}, func(page []map[string]interface{}) error {
		rows = append(rows, page...)
		return nil
	}); err != nil {
		t.Fatalf("WalkMetadata: %v", err)
	}

	if opens != 1 || nexts != 1 || closes != 1 {
		t.Fatalf("opens/nexts/closes = %d/%d/%d, want 1/1/1", opens, nexts, closes)
	}
	if len(rows) != 2 || rows[0]["id"] != "doc-1" || rows[1]["id"] != "doc-2" {
		t.Fatalf("rows = %v, want doc-1 and doc-2 shimmed from _id", rows)
	}
	fields, _ := rows[0]["meta_fields"].(map[string]interface{})
	if fields["author"] != "Alice" {
		t.Fatalf("meta_fields = %v, want the document metadata", rows[0]["meta_fields"])
	}
	if openBody["size"] != float64(allRowsBatch) {
		t.Fatalf("size = %v, want %d", openBody["size"], allRowsBatch)
	}
	if _, paged := openBody["from"]; paged {
		t.Fatal("the metadata scan must not page with from")
	}
	query, _ := openBody["query"].(map[string]interface{})
	terms, _ := query["terms"].(map[string]interface{})
	if got, ok := terms["kb_id"]; !ok || !reflect.DeepEqual(got, []interface{}{"kb-1"}) {
		t.Fatalf("query = %v, want the datasets' kb_id terms filter", query)
	}
}

// TestWalkProjectsVectorFields verifies that Walk requests *_vec projections
// via the top-level "fields" parameter so Elasticsearch 9.x returns
// dense_vector values that are omitted from _source by default, and omits
// "fields" when no *_vec field is requested.
func TestWalkProjectsVectorFields(t *testing.T) {
	const indexName = "ragflow_tenant-a"

	t.Run("requests *_vec via fields and merges hit.fields", func(t *testing.T) {
		var openBody map[string]interface{}
		opens, nexts, closes := 0, 0, 0

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Elastic-Product", "Elasticsearch")
			switch {
			case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/_search/scroll"):
				closes++
				_, _ = w.Write([]byte(`{"succeeded":true}`))
			case r.URL.Path == "/_search/scroll":
				nexts++
				_, _ = w.Write([]byte(`{"_scroll_id":"s2","hits":{"total":{"value":1},"hits":[]}}`))
			case r.URL.Path == "/"+indexName+"/_search":
				opens++
				if r.URL.Query().Get("scroll") == "" {
					t.Errorf("search must open a cursor, query = %q", r.URL.RawQuery)
				}
				raw, _ := io.ReadAll(r.Body)
				if err := json.Unmarshal(raw, &openBody); err != nil {
					t.Errorf("decode search body: %v", err)
				}
				_, _ = w.Write([]byte(`{"_scroll_id":"s1","hits":{"total":{"value":1},"hits":[` +
					`{"_id":"prod-1","_index":"` + indexName + `",` +
					`"_source":{"compile_kwd":"tree"},` +
					`"fields":{"q_1024_vec":[[0.25,0.75]]}}]}}`))
			default:
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer server.Close()

		engine := newTestEngine(t, server.URL)
		var rows []map[string]interface{}
		err := engine.Walk(t.Context(), &types.SearchRequest{
			IndexNames:   []string{indexName},
			KbIDs:        []string{"kb-1"},
			SelectFields: []string{"id", "compile_kwd", "q_*_vec"},
		}, func(page []map[string]interface{}) error {
			rows = append(rows, page...)
			return nil
		})
		if err != nil {
			t.Fatalf("Walk: %v", err)
		}
		server.Close()

		if opens != 1 || nexts != 1 || closes != 1 {
			t.Fatalf("opens/nexts/closes = %d/%d/%d, want 1/1/1", opens, nexts, closes)
		}
		wantSource := []interface{}{"id", "compile_kwd", "q_*_vec"}
		if !reflect.DeepEqual(openBody["_source"], wantSource) {
			t.Fatalf("_source = %#v, want %#v", openBody["_source"], wantSource)
		}
		wantFields := []interface{}{"q_*_vec"}
		if !reflect.DeepEqual(openBody["fields"], wantFields) {
			t.Fatalf("fields = %#v, want %#v", openBody["fields"], wantFields)
		}
		if len(rows) != 1 {
			t.Fatalf("len(rows) = %d, want 1", len(rows))
		}
		if rows[0]["id"] != "prod-1" || rows[0]["compile_kwd"] != "tree" {
			t.Fatalf("row = %#v, want id=prod-1 and compile_kwd=tree", rows[0])
		}
		wantVec := []interface{}{0.25, 0.75}
		if !reflect.DeepEqual(rows[0]["q_1024_vec"], wantVec) {
			t.Fatalf("q_1024_vec = %#v, want %#v", rows[0]["q_1024_vec"], wantVec)
		}
	})

	t.Run("omits fields key when SelectFields has no *_vec", func(t *testing.T) {
		var openBody map[string]interface{}
		opens, closes := 0, 0

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Elastic-Product", "Elasticsearch")
			switch {
			case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/_search/scroll"):
				closes++
				_, _ = w.Write([]byte(`{"succeeded":true}`))
			case r.URL.Path == "/"+indexName+"/_search":
				opens++
				raw, _ := io.ReadAll(r.Body)
				if err := json.Unmarshal(raw, &openBody); err != nil {
					t.Errorf("decode search body: %v", err)
				}
				_, _ = w.Write([]byte(`{"_scroll_id":"s1","hits":{"total":{"value":0},"hits":[]}}`))
			default:
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer server.Close()

		engine := newTestEngine(t, server.URL)
		err := engine.Walk(t.Context(), &types.SearchRequest{
			IndexNames:   []string{indexName},
			KbIDs:        []string{"kb-1"},
			SelectFields: []string{"id", "compile_kwd"},
		}, func([]map[string]interface{}) error {
			return nil
		})
		if err != nil {
			t.Fatalf("Walk: %v", err)
		}
		server.Close()

		if opens != 1 || closes != 1 {
			t.Fatalf("opens/closes = %d/%d, want 1/1", opens, closes)
		}
		wantSource := []interface{}{"id", "compile_kwd"}
		if !reflect.DeepEqual(openBody["_source"], wantSource) {
			t.Fatalf("_source = %#v, want %#v", openBody["_source"], wantSource)
		}
		if _, exists := openBody["fields"]; exists {
			t.Fatalf("fields = %#v, want omitted when no *_vec field is requested", openBody["fields"])
		}
	})
}
