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
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	return &Engine{client: client}
}

// searchErrorResponse builds a synthetic backend response for the injected
// transport.
func searchErrorResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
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

func TestSearchRejectsIncompleteExactLookup(t *testing.T) {
	const partial = `{"timed_out":false,"_shards":{"total":2,"successful":1,"failed":1},"hits":{"total":{"value":1},"hits":[{"_id":"p","_source":{"id":"p"}}]}}`
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		strict    bool
		wantError bool
		wantHits  int
	}{
		{"failed shard", 200, partial, true, true, 0},
		{"timeout", 200, `{"timed_out":true,"_shards":{"total":2,"successful":2,"failed":0},"hits":{"total":{"value":0},"hits":[]}}`, true, true, 0},
		{"unavailable shard", 200, `{"timed_out":false,"_shards":{"total":3,"successful":2,"skipped":1,"failed":0},"hits":{"total":{"value":0},"hits":[]}}`, true, true, 0},
		{"missing parent with pre-filtered shard", 200, `{"timed_out":false,"_shards":{"total":2,"successful":2,"skipped":1,"failed":0},"hits":{"total":{"value":0},"hits":[]}}`, true, false, 0},
		{"missing index", 404, `{"error":{"type":"index_not_found_exception"},"status":404}`, true, false, 0},
		{"ordinary search retains cluster policy", 200, partial, false, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
				query := r.URL.Query()
				if tc.strict {
					if got := query.Get("allow_partial_search_results"); got != "false" {
						t.Errorf("allow_partial_search_results = %q, want false", got)
					}
				} else if query.Has("allow_partial_search_results") {
					t.Error("ordinary search overrides cluster partial-results policy")
				}
				return searchErrorResponse(tc.status, tc.body), nil
			})
			result, err := engine.Search(t.Context(), &types.SearchRequest{
				IndexNames:           []string{"tenant"},
				Limit:                2,
				Filter:               map[string]any{"id": []string{"p", "q"}},
				RejectPartialResults: tc.strict,
			})
			if tc.wantError {
				if result != nil || err == nil || !strings.Contains(err.Error(), "incomplete search results") {
					t.Fatalf("result=%+v err=%v, want incomplete search error without results", result, err)
				}
				chunks := []map[string]any{{"_index": "tenant", "_id": "p"}}
				scores, err := engine.KNNScores(t.Context(), chunks, []float64{1, 0}, 1)
				if err != nil || scores == nil {
					t.Fatalf("ordinary KNN should retain the response, got scores=%v err=%v", scores, err)
				}
				if _, ok := engine.GetScores(scores)["p"]; tc.name == "failed shard" && !ok {
					t.Fatal("ordinary KNN lost the returned hit")
				}
				scores, err = engine.CompleteKNNScores(t.Context(), chunks, []float64{1, 0}, 1)
				if scores != nil || err == nil || !strings.Contains(err.Error(), "incomplete search results") {
					t.Fatalf("expected incomplete KNN error for dataset retrieval, got scores=%v err=%v", scores, err)
				}
			} else if err != nil || result == nil || result.Total != int64(tc.wantHits) || len(result.Chunks) != tc.wantHits {
				t.Fatalf("result=%+v err=%v, want %d hits", result, err, tc.wantHits)
			}
		})
	}
}

func TestCompleteKNNRequiresActualScoreForEachCandidate(t *testing.T) {
	for _, tc := range []struct {
		name, hits string
		wantError  bool
	}{
		{"complete including zero", `[{"_id":"p","_score":0},{"_id":"q","_score":0.5}]`, false},
		{"missing hit", `[{"_id":"p","_score":0}]`, true},
		{"missing score", `[{"_id":"p","_score":0},{"_id":"q"}]`, true},
		{"null score", `[{"_id":"p","_score":0},{"_id":"q","_score":null}]`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"_shards":{"total":1,"successful":1,"failed":0},"hits":{"hits":` + tc.hits + `}}`
			eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Query().Get("allow_partial_search_results") != "false" {
					t.Errorf("expected complete request: %s", r.URL)
				}
				return searchErrorResponse(200, body), nil
			})
			chunks := []map[string]any{{"_index": "idx", "_id": "p"}, {"_index": "idx", "_id": "q"}}
			result, err := eng.CompleteKNNScores(t.Context(), chunks, []float64{1, 0}, 2)
			if tc.wantError {
				if result != nil || err == nil || !strings.Contains(err.Error(), "incomplete KNN scores") {
					t.Fatalf("result=%v err=%v, expected incomplete scores", result, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			scores := eng.GetScores(result)
			if zero, ok := scores["p"]; !ok || zero != 0 || scores["q"] != 0.5 {
				t.Fatalf("unexpected scores %v", scores)
			}
		})
	}
}

func TestStrictKNNVerifiesMissingVectorOnExactCandidate(t *testing.T) {
	const scoreP = `{"_id":"p","_score":0.75}`
	const rowQ = `{"_id":"q","_index":"idx","_source":{"id":"q","kb_id":"kb","doc_id":"doc"}}`
	for _, tc := range []struct {
		name      string
		initial   string
		followup  string
		status    int
		projected bool
		cancel    bool
		wantCalls int
		wantError bool
	}{
		{"confirmed absent vector", scoreP, rowQ, 200, false, false, 2, false},
		{"vector exists or row disappeared", scoreP, ``, 200, false, false, 2, true},
		{"wrong document", scoreP, `{"_id":"q","_index":"idx","_source":{"id":"q","kb_id":"kb","doc_id":"other"}}`, 200, false, false, 2, true},
		{"unexpected 404", scoreP, ``, 404, false, false, 2, true},
		{"partial verification", scoreP, rowQ, 200, false, false, 2, true},
		{"cancelled verification", scoreP, rowQ, 200, false, true, 2, true},
		{"projected vector but missing score", scoreP, rowQ, 200, true, false, 1, true},
		{"returned hit without score", scoreP + `,{"_id":"q","_score":null}`, rowQ, 200, false, false, 1, true},
		{"actual zero score", scoreP + `,{"_id":"q","_score":0}`, rowQ, 200, false, false, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Path != "/idx/_search" || r.URL.Query().Get("allow_partial_search_results") != "false" {
					t.Fatalf("unexpected request scope: %s", r.URL)
				}
				if calls == 1 {
					return searchErrorResponse(200, `{"_shards":{"total":1,"successful":1,"failed":0},"hits":{"hits":[`+tc.initial+`]}}`), nil
				}
				if calls > 2 {
					t.Fatalf("unexpected extra request: %d", calls)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				query, err := json.Marshal(body["query"])
				if err != nil || !strings.Contains(string(query), `"kb_id":["kb"]`) || !strings.Contains(string(query), `"doc_id":"doc"`) || !strings.Contains(string(query), `"q"`) || !strings.Contains(string(query), `"must_not"`) || !strings.Contains(string(query), `"exists":{"field":"q_2_vec"}`) {
					t.Fatalf("verification is not scoped to original candidate/absent vector: %s", query)
				}
				if body["size"] != float64(1) {
					t.Fatalf("expected one candidate, got %v", body["size"])
				}
				if tc.cancel {
					return nil, context.Canceled
				}
				if tc.status != 200 {
					return searchErrorResponse(tc.status, `{"error":{"type":"other"}}`), nil
				}
				shards := `{"total":1,"successful":1,"failed":0}`
				if tc.name == "partial verification" {
					shards = `{"total":2,"successful":1,"failed":1}`
				}
				total := "1"
				if tc.followup == "" {
					total = "0"
				}
				return searchErrorResponse(200, `{"_shards":`+shards+`,"hits":{"total":{"value":`+total+`},"hits":[`+tc.followup+`]}}`), nil
			})
			chunks := []map[string]any{{"_index": "idx", "_id": "p", "kb_id": "kb", "doc_id": "doc"}, {"_index": "idx", "_id": "q", "kb_id": "kb", "doc_id": "doc"}}
			if tc.projected {
				chunks[1]["q_2_vec"] = []float64{1, 0}
			}
			result, err := eng.CompleteKNNScores(t.Context(), chunks, []float64{1, 0}, 2)
			if calls != tc.wantCalls {
				t.Fatalf("calls=%d want %d, err=%v", calls, tc.wantCalls, err)
			}
			if tc.wantError {
				if result != nil || err == nil {
					t.Fatalf("expected incomplete scoring, got result=%v err=%v", result, err)
				}
				if tc.cancel && !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation lost: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			scores := eng.GetScores(result)
			if zero, ok := scores["q"]; !ok || zero != 0 || scores["p"] != 0.75 {
				t.Fatalf("unexpected scores %v", scores)
			}
		})
	}
}

func TestStrictKNNMissingVectorVerificationBatchesSameDocument(t *testing.T) {
	// A routine multi-chunk document with legacy lexical-only records should
	// not need one network round trip for every missing vector.
	for _, failure := range []string{"", "short total", "duplicate row", "changed document", "partial", "cancel"} {
		name := failure
		if name == "" {
			name = "complete bounded batches"
		}
		t.Run(name, func(t *testing.T) {
			chunks := []map[string]any{{"_index": "idx", "_id": "scored", "kb_id": "kb", "doc_id": "doc"}}
			var batches [][]string
			for start := 0; start < 130; start += 64 {
				var ids []string
				for i := start; i < min(start+64, 130); i++ {
					id := fmt.Sprintf("chunk-%03d", i)
					ids = append(ids, id)
					chunks = append(chunks, map[string]any{"_index": "idx", "_id": id, "kb_id": "kb", "doc_id": "doc"})
				}
				batches = append(batches, ids)
			}
			batches = append(batches, []string{"other-a", "other-b"})
			for _, id := range batches[3] {
				chunks = append(chunks, map[string]any{"_index": "idx", "_id": id, "kb_id": "kb", "doc_id": "other"})
			}
			calls := 0
			eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Path != "/idx/_search" || r.URL.Query().Get("allow_partial_search_results") != "false" {
					t.Fatalf("unexpected request scope %s", r.URL)
				}
				if calls == 1 {
					return searchErrorResponse(200, ` {"_shards":{"total":1,"successful":1,"failed":0},"hits":{"hits":[{"_id":"scored","_score":0.75}]}} `), nil
				}
				if calls > len(batches)+1 {
					t.Fatalf("unexpected extra request %d", calls)
				}
				ids := batches[calls-2]
				doc := "doc"
				if calls-2 == 3 {
					doc = "other"
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				query, err := json.Marshal(body["query"])
				termIDs, _ := json.Marshal(ids)
				if err != nil || body["size"] != float64(len(ids)) ||
					!strings.Contains(string(query), `"id":`+string(termIDs)) ||
					!strings.Contains(string(query), `"kb_id":["kb"]`) ||
					!strings.Contains(string(query), `"doc_id":"`+doc+`"`) ||
					!strings.Contains(string(query), `"must_not":[{"range":{"available_int":{"lt":1}}}]`) ||
					!strings.Contains(string(query), `"must_not"`) ||
					!strings.Contains(string(query), `"exists":{"field":"q_2_vec"}`) {
					t.Fatalf("verification batch not scoped as expected: %s", query)
				}
				if failure == "cancel" {
					return nil, context.Canceled
				}
				var rows []map[string]any
				// Return a different ordering from the requested IDs.
				for i := len(ids) - 1; i >= 0; i-- {
					id := ids[i]
					rows = append(rows, map[string]any{"_id": id, "_index": "idx", "_source": map[string]any{"id": id, "doc_id": doc, "kb_id": "kb"}})
				}
				total := len(ids)
				shards := map[string]int{"total": 1, "successful": 1, "failed": 0}
				switch failure {
				case "short total":
					total--
				case "duplicate row":
					rows[0] = rows[1]
				case "changed document":
					rows[0]["_source"].(map[string]any)["doc_id"] = "changed"
				case "partial":
					shards["successful"], shards["failed"] = 0, 1
				}
				response, err := json.Marshal(map[string]any{"_shards": shards, "hits": map[string]any{"total": map[string]int{"value": total}, "hits": rows}})
				if err != nil {
					t.Fatal(err)
				}
				return searchErrorResponse(200, string(response)), nil
			})

			result, err := eng.CompleteKNNScores(t.Context(), chunks, []float64{1, 0}, len(chunks))
			if failure != "" {
				if err == nil || result != nil || calls != 2 {
					t.Fatalf("failed verification must reject result and stop: calls=%d err=%v", calls, err)
				}
				if failure == "cancel" && !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation lost: %v", err)
				}
				return
			}
			if err != nil || calls != 5 {
				t.Fatalf("132 missing vectors should need four bounded reads after KNN: calls=%d err=%v", calls, err)
			}
			scores := eng.GetScores(result)
			if len(scores) != len(chunks) || scores["scored"] != 0.75 {
				t.Fatalf("incorrect scoring: %v", scores)
			}
			for _, chunk := range chunks[1:] {
				id := chunk["_id"].(string)
				if score, ok := scores[id]; !ok || score != 0 {
					t.Fatalf("confirmed missing vector %s has score %v present %v", id, score, ok)
				}
			}
		})
	}
}
