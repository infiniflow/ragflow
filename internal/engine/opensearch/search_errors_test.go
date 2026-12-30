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
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"ragflow/internal/engine/types"

	"github.com/opensearch-project/opensearch-go/v4"
)

type searchErrorTransport func(*http.Request) (*http.Response, error)

// RoundTrip supplies controlled responses and failures through the injected transport.
func (f searchErrorTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// newSearchErrorEngine uses the injected transport and disables retries so
// each index query makes a single controlled request.
func newSearchErrorEngine(t *testing.T, transport searchErrorTransport) *Engine {
	t.Helper()
	client, err := opensearch.NewClient(opensearch.Config{
		Addresses:    []string{"http://search.test"},
		DisableRetry: true,
		Transport:    transport,
	})
	if err != nil {
		t.Fatal(err)
	}
	return newEngineWithClient(client, nil, nil)
}

// searchErrorResponse builds a synthetic backend response for the injected
// transport.
func searchErrorResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestWalkMissingIndices(t *testing.T) {
	const missing = `{"error":{"type":"index_not_found_exception"}}`
	const empty = `{"timed_out":false,"_shards":{"failed":0},"hits":{"hits":[]}}`
	const first = `{"_scroll_id":"s1","timed_out":false,"_shards":{"failed":0},"hits":{"hits":[{"_id":"owner","_index":"populated"}]}}`
	for _, tc := range []struct {
		name     string
		indices  []string
		status   int
		body     string
		wantRows int
		wantErr  bool
	}{
		{"one missing", []string{"populated", "missing"}, 200, first, 1, false},
		{"all missing", []string{"missing", "absent"}, 200, empty, 0, false},
		{"ambiguous 404", []string{"populated", "missing"}, 404, missing, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/_search/scroll" {
					return searchErrorResponse(200, empty), nil
				}
				if r.URL.Path != "/"+strings.Join(tc.indices, ",")+"/_search" || r.URL.Query().Get("allow_partial_search_results") != "false" {
					t.Fatalf("expected a complete multi-index search, got %s", r.URL)
				}
				if r.URL.Query().Get("ignore_unavailable") != "true" {
					return searchErrorResponse(404, missing), nil
				}
				return searchErrorResponse(tc.status, tc.body), nil
			})
			var rows []map[string]any
			err := eng.Walk(t.Context(), &types.SearchRequest{IndexNames: tc.indices, KbIDs: []string{"kb"}}, func(page []map[string]any) error {
				rows = append(rows, page...)
				return nil
			})
			if (err != nil) != tc.wantErr || len(rows) != tc.wantRows || (len(rows) == 1 && rows[0]["id"] != "owner") {
				t.Fatalf("rows=%v err=%v, want %d rows and error=%t", rows, err, tc.wantRows, tc.wantErr)
			}
		})
	}
}

func TestWalkRejectsPartialOpenSearchPage(t *testing.T) {
	var visits, requests int
	eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
		requests++
		switch requests {
		case 1:
			if r.URL.Path != "/chunks/_search" || r.URL.Query().Get("scroll") == "" || r.URL.Query().Get("allow_partial_search_results") != "false" {
				t.Fatalf("expected a complete scroll, got %s", r.URL)
			}
			var body struct {
				Query map[string]any `json:"query"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if _, ok := body.Query["match_all"].(map[string]any); !ok {
				t.Errorf("unfiltered walk query = %v, want match_all", body.Query)
			}
			return searchErrorResponse(200, `{"_scroll_id":"s1","timed_out":false,"_shards":{"failed":0},"hits":{"hits":[{"_id":"old"}]}}`), nil
		case 2:
			if r.URL.Path != "/_search/scroll" {
				t.Fatalf("expected scroll continuation, got %s", r.URL)
			}
			return searchErrorResponse(200, `{"_scroll_id":"s2","timed_out":false,"_shards":{"failed":1},"hits":{"hits":[{"_id":"partial"}]}}`), nil
		default:
			if r.Method != http.MethodDelete {
				t.Fatalf("expected cursor cleanup, got %s", r.Method)
			}
			return searchErrorResponse(200, `{"succeeded":true}`), nil
		}
	})
	err := eng.Walk(t.Context(), &types.SearchRequest{IndexNames: []string{"chunks"}}, func(rows []map[string]any) error {
		if len(rows) != 1 || rows[0]["id"] != "old" {
			t.Fatalf("unexpected rows %v", rows)
		}
		visits++
		return nil
	})
	if err == nil || visits != 1 || requests != 3 {
		t.Fatalf("visits=%d requests=%d err=%v", visits, requests, err)
	}
}

// TestSearchPropagatesIndexErrors forbids returning apparently complete results after any requested index fails.
func TestSearchPropagatesIndexErrors(t *testing.T) {
	for _, test := range []struct {
		name    string
		indexes []string
		status  int
		body    string
	}{
		{"backend", []string{"failed"}, 400, `{"error":{"reason":"controlled failure"},"status":400}`},
		{"decode", []string{"failed"}, 200, `not-json`},
		{"unrelated_404", []string{"failed"}, 404, `{"error":{"type":"route_not_found"},"status":404}`},
		{"partial", []string{"ok", "failed"}, 400, `{"error":{"reason":"controlled failure"},"status":400}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			engine := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
				if strings.HasPrefix(r.URL.Path, "/ok/") {
					return searchErrorResponse(200, `{"hits":{"total":{"value":1},"hits":[{"_id":"one","_source":{"id":"one"}}]}}`), nil
				}
				return searchErrorResponse(test.status, test.body), nil
			})
			result, err := engine.Search(t.Context(), &types.SearchRequest{IndexNames: test.indexes, Limit: 10})
			if err == nil || result != nil || !strings.Contains(err.Error(), "failed") {
				t.Fatalf("result=%+v err=%v, want scoped error and no partial result", result, err)
			}
		})
	}
}

// TestSearchPreservesTransportError lets callers distinguish transport failures through errors.Is.
func TestSearchPreservesTransportError(t *testing.T) {
	controlled := errors.New("controlled transport failure")
	engine := newSearchErrorEngine(t, func(*http.Request) (*http.Response, error) { return nil, controlled })
	result, err := engine.Search(t.Context(), &types.SearchRequest{IndexNames: []string{"failed"}, Limit: 10})
	if result != nil || !errors.Is(err, controlled) {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

// TestSearchSuccessfulIndicesRemainAggregated checks fresh request bodies and a genuine empty response.
func TestSearchSuccessfulIndicesRemainAggregated(t *testing.T) {
	for _, empty := range []bool{false, true} {
		t.Run(map[bool]string{false: "hits", true: "empty"}[empty], func(t *testing.T) {
			requests := 0
			engine := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				requests++
				if empty {
					return searchErrorResponse(200, `{"hits":{"total":{"value":0},"hits":[]}}`), nil
				}
				return searchErrorResponse(200, `{"hits":{"total":{"value":1},"hits":[{"_id":"one","_source":{"id":"one"}}]}}`), nil
			})
			result, err := engine.Search(t.Context(), &types.SearchRequest{IndexNames: []string{"first", "second"}, Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			want := 2
			if empty {
				want = 0
			}
			if requests != 2 || len(result.Chunks) != want || result.Total != int64(want) {
				t.Fatalf("requests=%d result=%+v", requests, result)
			}
		})
	}
}

// TestSearchMissingIndexRemainsEmpty preserves the unindexed-tenant case alongside populated indices.
func TestSearchMissingIndexRemainsEmpty(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty", true: "mixed"}[mixed], func(t *testing.T) {
			engine := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
				if strings.HasPrefix(r.URL.Path, "/missing/") {
					return searchErrorResponse(404, `{"error":{"type":"index_not_found_exception","reason":"no such index"},"status":404}`), nil
				}
				return searchErrorResponse(200, `{"hits":{"total":{"value":1},"hits":[{"_id":"one","_source":{"id":"one"}}]}}`), nil
			})
			names := []string{"missing"}
			want := 0
			if mixed {
				names = append(names, "populated")
				want = 1
			}
			result, err := engine.Search(t.Context(), &types.SearchRequest{IndexNames: names, Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Chunks) != want || result.Total != int64(want) {
				t.Fatalf("result=%+v", result)
			}
		})
	}
}

// TestSearchPreservesResponseReadError rejects a truncated error response even when its prefix names a missing index.
func TestSearchPreservesResponseReadError(t *testing.T) {
	controlled := errors.New("controlled response read failure")
	engine := newSearchErrorEngine(t, func(*http.Request) (*http.Response, error) {
		response := searchErrorResponse(404, "")
		response.Body = io.NopCloser(io.MultiReader(strings.NewReader(`{"error":{"type":"index_not_found_exception"}}`), failedSearchReader{controlled}))
		return response, nil
	})
	result, err := engine.Search(t.Context(), &types.SearchRequest{IndexNames: []string{"failed"}, Limit: 10})
	if result != nil || !errors.Is(err, controlled) {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

type failedSearchReader struct{ err error }

// Read surfaces the injected error after any preceding response prefix has been read.
func (r failedSearchReader) Read([]byte) (int, error) { return 0, r.err }

// TestGetMemoryMessageMissingIndexReturnsNil treats only a missing index as no message.
func TestGetMemoryMessageMissingIndexReturnsNil(t *testing.T) {
	transportErr := errors.New("controlled transport failure")
	for _, test := range []struct {
		name, want string
		status     int
		body       string
	}{
		{"missing index", "nil", 404, `{"error":{"type":"index_not_found_exception"},"status":404}`},
		{"found", "hit", 200, `{"hits":{"hits":[{"_id":"memory_t1_42","_source":{"message_id":42}}]}}`},
		{"backend error", "err", 400, `{"error":{"reason":"controlled"},"status":400}`},
		{"transport error", "err", 0, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			engine := newSearchErrorEngine(t, func(*http.Request) (*http.Response, error) {
				if test.status == 0 {
					return nil, transportErr
				}
				return searchErrorResponse(test.status, test.body), nil
			})
			got, err := engine.GetChunk(t.Context(), "memory_t1", "memory_t1_42", nil)
			switch test.want {
			case "nil":
				if got != nil || err != nil {
					t.Fatalf("got (%v, %v)", got, err)
				}
			case "hit":
				row, ok := got.(map[string]interface{})
				if err != nil || !ok || row["message_id"] != int64(42) || row["id"] != "memory_t1_42" {
					t.Fatalf("hit (%v, %v)", got, err)
				}
			default:
				if got != nil || err == nil || (test.status == 0 && !errors.Is(err, transportErr)) {
					t.Fatalf("expected propagated error, got (%v, %v)", got, err)
				}
			}
		})
	}
}
