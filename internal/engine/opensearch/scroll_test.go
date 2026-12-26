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

package opensearch

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"testing"

	"ragflow/internal/engine/types"
)

func TestWalkScrollsMultiplePagesAndClearsCursor(t *testing.T) {
	var openBody map[string]any
	var nextScrollIDs []string
	var closedScrollIDs []string
	page := 0

	eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/ragflow_tenant-a/_search":
			if got := r.URL.Query().Get("scroll"); got != allRowsScrollKeepAlive {
				t.Errorf("scroll query param = %q, want %q", got, allRowsScrollKeepAlive)
			}
			if got := r.URL.Query().Get("allow_partial_search_results"); got != "false" {
				t.Errorf("allow_partial_search_results = %q, want false", got)
			}
			if got := r.URL.Query().Get("ignore_unavailable"); got != "" {
				t.Errorf("ignore_unavailable = %q, want empty (closed indices must error)", got)
			}
			raw, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(raw, &openBody); err != nil {
				t.Errorf("decode open body: %v", err)
			}
			return searchErrorResponse(200, `{"_scroll_id":"s1","hits":{"total":{"value":3},"hits":[`+
				`{"_id":"c1","_index":"ragflow_tenant-a","_score":1.0,"_source":{"doc_id":"d1"},"fields":{"extra":["v1"]}},`+
				`{"_id":"c2","_index":"ragflow_tenant-a","_score":1.0,"_source":{"doc_id":"d1"}}]}}`), nil
		case r.Method == http.MethodPost && r.URL.Path == "/_search/scroll":
			var body map[string]string
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
			nextScrollIDs = append(nextScrollIDs, body["scroll_id"])
			page++
			if page == 1 {
				return searchErrorResponse(200, `{"_scroll_id":"s2","hits":{"total":{"value":3},"hits":[`+
					`{"_id":"c3","_index":"ragflow_tenant-a","_score":1.0,"_source":{"doc_id":"d2"}}]}}`), nil
			}
			return searchErrorResponse(200, `{"_scroll_id":"s2","hits":{"total":{"value":3},"hits":[]}}`), nil
		case r.Method == http.MethodDelete && r.URL.Path == "/_search/scroll":
			var body struct {
				ScrollID []string `json:"scroll_id"`
			}
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
			closedScrollIDs = append(closedScrollIDs, body.ScrollID...)
			return searchErrorResponse(200, `{"succeeded":true}`), nil
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			return searchErrorResponse(404, `{}`), nil
		}
	})

	var rows []map[string]any
	err := eng.Walk(t.Context(), &types.SearchRequest{
		IndexNames:   []string{"ragflow_tenant-a"},
		KbIDs:        []string{"kb-1"},
		SelectFields: []string{"doc_id"},
		Offset:       999,
		Limit:        5,
	}, func(p []map[string]any) error {
		rows = append(rows, p...)
		return nil
	})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	if len(rows) != 3 || rows[0]["id"] != "c1" || rows[0]["extra"] != "v1" || rows[2]["id"] != "c3" {
		t.Fatalf("rows = %+v, want c1(extra=v1), c2, c3", rows)
	}
	if _, paged := openBody["from"]; paged {
		t.Fatal("Walk must not send from offset")
	}
	if openBody["size"] != float64(allRowsBatch) {
		t.Fatalf("size = %v, want %d", openBody["size"], allRowsBatch)
	}
	if !reflect.DeepEqual(nextScrollIDs, []string{"s1", "s2"}) {
		t.Fatalf("next scroll IDs = %v, want [s1 s2]", nextScrollIDs)
	}
	if !reflect.DeepEqual(closedScrollIDs, []string{"s2"}) {
		t.Fatalf("closed scroll IDs = %v, want [s2]", closedScrollIDs)
	}
}

func TestWalkStopsEarlyAndClearsCursor(t *testing.T) {
	closed := 0
	eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/ragflow_t/_search":
			return searchErrorResponse(200, `{"_scroll_id":"s1","hits":{"total":{"value":2},"hits":[{"_id":"c1","_index":"ragflow_t","_source":{}}]}}`), nil
		case r.Method == http.MethodDelete && r.URL.Path == "/_search/scroll":
			closed++
			return searchErrorResponse(200, `{"succeeded":true}`), nil
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			return searchErrorResponse(500, `{}`), nil
		}
	})

	visited := 0
	err := eng.Walk(t.Context(), &types.SearchRequest{IndexNames: []string{"ragflow_t"}}, func([]map[string]any) error {
		visited++
		return types.ErrStopWalk
	})
	if err != nil {
		t.Fatalf("Walk(ErrStopWalk) = %v, want nil", err)
	}
	if visited != 1 || closed != 1 {
		t.Fatalf("visited=%d closed=%d, want 1 and 1", visited, closed)
	}
}

func TestWalkMissingIndexReturnsNil(t *testing.T) {
	eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
		return searchErrorResponse(404, `{"error":{"type":"index_not_found_exception"},"status":404}`), nil
	})
	called := false
	err := eng.Walk(t.Context(), &types.SearchRequest{IndexNames: []string{"ragflow_missing"}}, func([]map[string]any) error {
		called = true
		return nil
	})
	if err != nil || called {
		t.Fatalf("Walk(missing) err=%v called=%t, want nil/false", err, called)
	}
}

func TestWalkRejectsNonIndexNotFound404(t *testing.T) {
	eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
		return searchErrorResponse(404, `{"error":{"type":"route_not_found","reason":"no handler"},"status":404}`), nil
	})
	err := eng.Walk(t.Context(), &types.SearchRequest{IndexNames: []string{"ragflow_t"}}, func([]map[string]any) error {
		t.Fatal("visitor must not be called on non-index 404")
		return nil
	})
	if err == nil {
		t.Fatal("Walk returned nil for non-index 404 response")
	}
}

func TestWalkMultiIndexSkipsMissingSiblingAndRejectsClosedIndex(t *testing.T) {
	t.Run("missing sibling does not suppress healthy index", func(t *testing.T) {
		var closedIDs []string
		eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/ragflow_missing/_search":
				return searchErrorResponse(404, `{"error":{"type":"index_not_found_exception"},"status":404}`), nil
			case r.Method == http.MethodPost && r.URL.Path == "/ragflow_healthy/_search":
				return searchErrorResponse(200, `{"_scroll_id":"s1","hits":{"total":{"value":1},"hits":[{"_id":"c1","_index":"ragflow_healthy","_source":{"doc_id":"d1"}}]}}`), nil
			case r.Method == http.MethodPost && r.URL.Path == "/_search/scroll":
				return searchErrorResponse(200, `{"_scroll_id":"s1","hits":{"total":{"value":1},"hits":[]}}`), nil
			case r.Method == http.MethodDelete && r.URL.Path == "/_search/scroll":
				var body struct {
					ScrollID []string `json:"scroll_id"`
				}
				raw, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(raw, &body)
				closedIDs = append(closedIDs, body.ScrollID...)
				return searchErrorResponse(200, `{"succeeded":true}`), nil
			default:
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				return searchErrorResponse(500, `{}`), nil
			}
		})

		var rows []map[string]any
		err := eng.Walk(t.Context(), &types.SearchRequest{
			IndexNames: []string{"ragflow_missing", "ragflow_healthy"},
		}, func(page []map[string]any) error {
			rows = append(rows, page...)
			return nil
		})
		if err != nil {
			t.Fatalf("Walk(missing, healthy) = %v, want nil", err)
		}
		if len(rows) != 1 || rows[0]["id"] != "c1" {
			t.Fatalf("rows = %+v, want [c1]", rows)
		}
		if !reflect.DeepEqual(closedIDs, []string{"s1"}) {
			t.Fatalf("closed scroll IDs = %v, want [s1]", closedIDs)
		}
	})

	t.Run("closed index surfaces error", func(t *testing.T) {
		eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
			return searchErrorResponse(400, `{"error":{"type":"index_closed_exception","reason":"closed"},"status":400}`), nil
		})
		err := eng.Walk(t.Context(), &types.SearchRequest{
			IndexNames: []string{"ragflow_closed"},
		}, func([]map[string]any) error {
			t.Fatal("visitor must not be called on closed index")
			return nil
		})
		if err == nil {
			t.Fatal("Walk returned nil for closed index")
		}
	})

	t.Run("ErrStopWalk stops before opening subsequent indices", func(t *testing.T) {
		opened := []string{}
		eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/ragflow_first/_search":
				opened = append(opened, r.URL.Path)
				return searchErrorResponse(200, `{"_scroll_id":"s1","hits":{"total":{"value":1},"hits":[{"_id":"c1","_index":"ragflow_first","_source":{}}]}}`), nil
			case r.Method == http.MethodDelete && r.URL.Path == "/_search/scroll":
				return searchErrorResponse(200, `{"succeeded":true}`), nil
			default:
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				return searchErrorResponse(500, `{}`), nil
			}
		})
		err := eng.Walk(t.Context(), &types.SearchRequest{
			IndexNames: []string{"ragflow_first", "ragflow_second"},
		}, func([]map[string]any) error {
			return types.ErrStopWalk
		})
		if err != nil {
			t.Fatalf("Walk(ErrStopWalk) = %v, want nil", err)
		}
		if !reflect.DeepEqual(opened, []string{"/ragflow_first/_search"}) {
			t.Fatalf("opened = %v, want only /ragflow_first/_search", opened)
		}
	})
}

func TestWalkRejectsPartialAndTimedOutPagesAndClearsLatestCursor(t *testing.T) {
	cases := []struct {
		name     string
		nextBody string
	}{
		{"timed_out", `{"_scroll_id":"s-latest","timed_out":true,"_shards":{"failed":0},"hits":{"hits":[{"_id":"c2","_source":{}}]}}`},
		{"shard_failure", `{"_scroll_id":"s-latest","timed_out":false,"_shards":{"failed":1},"hits":{"hits":[{"_id":"c2","_source":{}}]}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var closedIDs []string
			visitedPages := 0
			eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/ragflow_t/_search":
					return searchErrorResponse(200, `{"_scroll_id":"s1","timed_out":false,"_shards":{"failed":0},"hits":{"hits":[{"_id":"c1","_source":{}}]}}`), nil
				case r.Method == http.MethodPost && r.URL.Path == "/_search/scroll":
					return searchErrorResponse(200, tc.nextBody), nil
				case r.Method == http.MethodDelete && r.URL.Path == "/_search/scroll":
					var body struct {
						ScrollID []string `json:"scroll_id"`
					}
					raw, _ := io.ReadAll(r.Body)
					_ = json.Unmarshal(raw, &body)
					closedIDs = append(closedIDs, body.ScrollID...)
					return searchErrorResponse(200, `{"succeeded":true}`), nil
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					return searchErrorResponse(500, `{}`), nil
				}
			})

			err := eng.Walk(t.Context(), &types.SearchRequest{IndexNames: []string{"ragflow_t"}}, func([]map[string]any) error {
				visitedPages++
				return nil
			})
			if err == nil {
				t.Fatalf("Walk(%s) returned nil, want error", tc.name)
			}
			if visitedPages != 1 {
				t.Fatalf("visitedPages = %d, want 1 (partial second page must not reach visitor)", visitedPages)
			}
			if !reflect.DeepEqual(closedIDs, []string{"s-latest"}) {
				t.Fatalf("closed scroll IDs = %v, want [s-latest]", closedIDs)
			}
		})
	}
}

func TestWalkRejectsInvalidInputs(t *testing.T) {
	eng := newSearchErrorEngine(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("transport should not be called for invalid inputs")
		return nil, nil
	})
	noop := func([]map[string]any) error { return nil }
	if err := eng.Walk(t.Context(), &types.SearchRequest{IndexNames: []string{"ragflow_t"}}, nil); err == nil {
		t.Fatal("expected error for nil visitor")
	}
	if err := eng.Walk(t.Context(), nil, noop); err == nil {
		t.Fatal("expected error for nil request")
	}
	if err := eng.Walk(t.Context(), &types.SearchRequest{IndexNames: []string{"ragflow_t"}, MatchExprs: []any{"q"}}, noop); err == nil {
		t.Fatal("expected error for MatchExprs")
	}
	if err := eng.Walk(t.Context(), &types.SearchRequest{}, noop); err == nil {
		t.Fatal("expected error for empty IndexNames")
	}
}

func TestWalkMetadataScansWithScrollNotOffset(t *testing.T) {
	const indexName = "ragflow_doc_meta_tenant-a"
	var openBody map[string]any
	opens, nexts, closes := 0, 0, 0

	eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
		switch {
		case r.Method == http.MethodDelete && r.URL.Path == "/_search/scroll":
			closes++
			return searchErrorResponse(200, `{"succeeded":true}`), nil
		case r.Method == http.MethodPost && r.URL.Path == "/_search/scroll":
			nexts++
			return searchErrorResponse(200, `{"_scroll_id":"m2","hits":{"total":{"value":2},"hits":[]}}`), nil
		case r.Method == http.MethodPost && r.URL.Path == "/"+indexName+"/_search":
			opens++
			if r.URL.Query().Get("scroll") == "" {
				t.Errorf("search must open scroll cursor, query = %q", r.URL.RawQuery)
			}
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &openBody)
			return searchErrorResponse(200, `{"_scroll_id":"m1","hits":{"total":{"value":2},"hits":[`+
				`{"_id":"doc-1","_index":"`+indexName+`","_source":{"meta_fields":{"author":"Alice"}}},`+
				`{"_id":"doc-2","_index":"`+indexName+`","_source":{"meta_fields":{"author":"Bob"}}}]}}`), nil
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			return searchErrorResponse(404, `{}`), nil
		}
	})

	var rows []map[string]any
	if err := eng.WalkMetadata(t.Context(), "tenant-a", []string{"kb-1"}, func(page []map[string]any) error {
		rows = append(rows, page...)
		return nil
	}); err != nil {
		t.Fatalf("WalkMetadata: %v", err)
	}
	if opens != 1 || nexts != 1 || closes != 1 {
		t.Fatalf("opens/nexts/closes = %d/%d/%d, want 1/1/1", opens, nexts, closes)
	}
	if len(rows) != 2 || rows[0]["id"] != "doc-1" || rows[1]["id"] != "doc-2" {
		t.Fatalf("rows = %v, want doc-1 and doc-2", rows)
	}
	if _, paged := openBody["from"]; paged {
		t.Fatal("WalkMetadata must not page with from")
	}
	query, _ := openBody["query"].(map[string]any)
	terms, _ := query["terms"].(map[string]any)
	if got, ok := terms["kb_id"]; !ok || !reflect.DeepEqual(got, []any{"kb-1"}) {
		t.Fatalf("query = %v, want kb_id terms filter", query)
	}
}
