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
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/engine/types"
)

func walkIncompleteScroll(t *testing.T, page string, status int, body string) (int, string, error) {
	t.Helper()
	const first = `{"_scroll_id":"c1","timed_out":false,"_shards":{"failed":0},"hits":{"hits":[{"_id":"old"}]}}`
	var closed string
	eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodDelete {
			var clear struct {
				IDs []string `json:"scroll_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&clear); err != nil || len(clear.IDs) != 1 {
				t.Errorf("invalid clear scroll request: %v", err)
			} else {
				closed = clear.IDs[0]
			}
			return searchErrorResponse(200, `{"succeeded":true}`), nil
		}
		if r.URL.Path == "/chunks/_search" {
			if r.URL.Query().Get("allow_partial_search_results") != "false" {
				t.Error("partial search results must be disabled")
			}
			if page == "next" {
				return searchErrorResponse(200, first), nil
			}
		}
		return searchErrorResponse(status, body), nil
	})
	visits := 0
	err := eng.Walk(t.Context(), &types.SearchRequest{IndexNames: []string{"chunks"}}, func(rows []map[string]any) error {
		if len(rows) != 1 || rows[0]["id"] != "old" || visits != 0 {
			t.Fatalf("unexpected rows %v", rows)
		}
		visits++
		return nil
	})
	return visits, closed, err
}

func TestWalkRejectsIncompleteScroll(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		cursor string
	}{
		{"timed out", 200, `{"_scroll_id":"c2","timed_out":true,"_shards":{"failed":0},"hits":{"hits":[]}}`, "c2"},
		{"failed shard", 200, `{"_scroll_id":"c2","timed_out":false,"_shards":{"failed":1},"hits":{"hits":[]}}`, "c2"},
		{"terminated early", 200, `{"_scroll_id":"c2","timed_out":false,"terminated_early":true,"_shards":{"failed":0},"hits":{"hits":[]}}`, "c2"},
		{"missing cursor", 200, `{"timed_out":false,"_shards":{"failed":0},"hits":{"hits":[{"_id":"unsafe"}]}}`, ""},
		{"missing hits", 200, `{"_scroll_id":"c2","timed_out":false,"_shards":{"failed":0}}`, "c2"},
		{"missing status", 200, `{"_scroll_id":"c2","hits":{"hits":[]}}`, "c2"},
		{"expired cursor", 404, `{"error":{"type":"search_context_missing_exception"}}`, ""},
		{"missing index", 404, `{"error":{"type":"index_not_found_exception"}}`, ""},
	} {
		for _, page := range []string{"first", "next"} {
			t.Run(page+"/"+tc.name, func(t *testing.T) {
				visits, closed, err := walkIncompleteScroll(t, page, tc.status, tc.body)
				empty := page == "first" && tc.name == "missing index"
				if (err == nil) != empty {
					t.Errorf("expected empty=%t, got %v", empty, err)
				}
				wantVisits, wantCursor := 0, tc.cursor
				if page == "next" {
					wantVisits = 1
					if wantCursor == "" {
						wantCursor = "c1"
					}
				}
				if visits != wantVisits || closed != wantCursor {
					t.Errorf("visits=%d closed=%q, want %d and %q", visits, closed, wantVisits, wantCursor)
				}
			})
		}
	}
}

func TestWalkRequestsVectorFields(t *testing.T) {
	var body map[string]any
	engine := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodDelete {
			return searchErrorResponse(http.StatusOK, `{"succeeded":true}`), nil
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		return searchErrorResponse(http.StatusOK, `{"_scroll_id":"c1","timed_out":false,"_shards":{"failed":0},
			"hits":{"hits":[{"_id":"a","_source":{"doc_id":"doc"},"fields":{"q_2_vec":[[1,2]]}}]}}`), nil
	})
	req := &types.SearchRequest{IndexNames: []string{"ragflow_tenant"}, SelectFields: []string{"doc_id", "q_*_vec"}}
	var rows []map[string]any
	if err := engine.Walk(t.Context(), req, func(page []map[string]any) error {
		rows = append(rows, page...)
		return types.ErrStopWalk
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(body["_source"], []any{"doc_id", "q_*_vec"}) {
		t.Fatalf("_source = %v, want all selected fields", body["_source"])
	}
	if !reflect.DeepEqual(body["fields"], []any{"q_*_vec"}) {
		t.Fatalf("fields = %v, want only the vector projection", body["fields"])
	}
	if len(rows) != 1 || rows[0]["doc_id"] != "doc" || !reflect.DeepEqual(rows[0]["q_2_vec"], []any{1.0, 2.0}) {
		t.Fatalf("expected a row with its source and unwrapped vector, got %v", rows)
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
			_, _ = w.Write([]byte(`{"_scroll_id":"c2","timed_out":false,"_shards":{"failed":0},"hits":{"total":{"value":2},"hits":[]}}`))
		case r.URL.Path == "/"+indexName+"/_search":
			opens++
			if r.URL.Query().Get("scroll") == "" {
				t.Errorf("search must open a cursor, query = %q", r.URL.RawQuery)
			}
			raw, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(raw, &openBody); err != nil {
				t.Errorf("decode search body: %v", err)
			}
			_, _ = w.Write([]byte(`{"_scroll_id":"c1","timed_out":false,"_shards":{"failed":0},"hits":{"total":{"value":2},"hits":[` +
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
	if openBody["size"] != float64(1000) {
		t.Fatalf("size = %v, want %d", openBody["size"], 1000)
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
