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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/engine/internal/esoscommon"
	"ragflow/internal/engine/types"

	"github.com/elastic/go-elasticsearch/v8"
)

// makeResponse builds a SearchResponse with `n` synthetic hits whose id
// is the index in the batch ("h-0", "h-1", ...) and whose sort cursor is
// ["h-0", "h-1", ...] so each iteration's cursor advances deterministically.
func makeResponse(n int, startID int, total int64) SearchResponse {
	resp := SearchResponse{}
	resp.Hits.Total.Value = total
	if n == 0 {
		return resp
	}
	hits := make([]struct {
		ID        string                 `json:"_id"`
		Index     string                 `json:"_index"`
		Score     float64                `json:"_score"`
		Source    map[string]interface{} `json:"_source"`
		Fields    map[string]interface{} `json:"fields"`
		Highlight map[string]interface{} `json:"highlight,omitempty"`
		Sort      []interface{}          `json:"sort,omitempty"`
	}, n)
	for i := 0; i < n; i++ {
		id := startID + i
		hits[i].ID = "h-" + itoa(id)
		hits[i].Source = map[string]interface{}{"id": id}
		hits[i].Sort = []interface{}{"h-" + itoa(id)}
	}
	resp.Hits.Hits = hits
	return resp
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	neg := false
	if i < 0 {
		neg = true
		i = -i
	}
	var buf [20]byte
	pos := len(buf)
	for i > 0 {
		pos--
		buf[pos] = byte('0' + i%10)
		i /= 10
	}
	if neg {
		pos--
		buf[pos] = '-'
	}
	return string(buf[pos:])
}

// mockFetcher returns searchAfterFetcher implementations that draw
// from a pre-loaded sequence of (batch, hits) responses and record
// every call so tests can assert against them.
//
// The mock honours the `batch` argument the way a real ES client
// would: it returns at most `min(batch, scriptedHitsRemaining)` hits
// per call. This makes the loop's "did we ask for more than ES gave
// us?" branch observable.
type mockFetcher struct {
	// scripted: each entry is the FULL response the fetcher would
	// return for one request. The hits inside it are pre-truncated to
	// the size the test wants the fetcher to deliver.
	scripted      []SearchResponse
	scriptedTotal int64
	idx           int
	// calls records every (batch, cursor, trackTotalHits) tuple the
	// pagination loop sent.
	calls []mockCall
}

type mockCall struct {
	batch          int
	cursor         []interface{}
	trackTotalHits bool
}

func (m *mockFetcher) fetch(_ context.Context, _ map[string]interface{}, batch int, cursor []interface{}, trackTotalHits bool) (SearchResponse, error) {
	m.calls = append(m.calls, mockCall{batch: batch, cursor: cursor, trackTotalHits: trackTotalHits})
	if m.idx >= len(m.scripted) {
		return SearchResponse{}, nil
	}
	resp := m.scripted[m.idx]
	m.idx++
	// Honour `batch` like a real ES: trim the hit list to the
	// requested size so the loop's "short batch" branch is reachable.
	if batch > 0 && len(resp.Hits.Hits) > batch {
		resp.Hits.Hits = resp.Hits.Hits[:batch]
	}
	// Only the first request is asked to track the exact total. The
	// scripted response may already carry a total; the fetcher fills
	// in scriptedTotal only when the response's total is zero AND the
	// caller asked for the exact count.
	if trackTotalHits && resp.Hits.Total.Value == 0 && m.scriptedTotal > 0 {
		resp.Hits.Total.Value = m.scriptedTotal
	}
	return resp, nil
}

// TestSortValuesEqual pins down the cursor-equality helper. The
// pagination loop uses it to detect "ES didn't advance" — when the
// cursor between two consecutive responses is unchanged, the index is
// exhausted and the loop must stop. False negatives here would loop
// forever; false positives would terminate early and miss data.
func TestSortValuesEqual(t *testing.T) {
	tests := []struct {
		name string
		a, b []interface{}
		want bool
	}{
		{name: "both_nil", a: nil, b: nil, want: true},
		{name: "first_nil", a: nil, b: []interface{}{"x"}, want: false},
		{name: "second_nil", a: []interface{}{"x"}, b: nil, want: false},
		{name: "equal_strings", a: []interface{}{"a", "b"}, b: []interface{}{"a", "b"}, want: true},
		{name: "different_strings", a: []interface{}{"a"}, b: []interface{}{"b"}, want: false},
		{name: "different_lengths", a: []interface{}{"a"}, b: []interface{}{"a", "b"}, want: false},
		{name: "mixed_types_equal", a: []interface{}{"x", float64(1)}, b: []interface{}{"x", float64(1)}, want: true},
		{name: "mixed_types_differ", a: []interface{}{"x", float64(1)}, b: []interface{}{"x", float64(2)}, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := esoscommon.SortValuesEqual(tc.a, tc.b); got != tc.want {
				t.Errorf("esoscommon.SortValuesEqual(%#v, %#v) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

// TestSearchAfterPaginateSimpleFirstPage exercises the trivial case:
// offset=0, limit=N, N hits available in one response. The loop must
// send one request, return the hits, and report the total.
func TestSearchAfterPaginateSimpleFirstPage(t *testing.T) {
	m := &mockFetcher{
		scripted:      []SearchResponse{makeResponse(5, 0, 5)},
		scriptedTotal: 5,
	}
	ctx := t.Context()
	got, total, err := searchAfterPaginate(ctx, map[string]interface{}{}, 0, 5, m.fetch)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if total != 5 {
		t.Errorf("total = %d, want 5", total)
	}
	if len(got) != 5 {
		t.Fatalf("len(hits) = %d, want 5", len(got))
	}
	if m.idx != 1 {
		t.Errorf("expected 1 fetch call, got %d", m.idx)
	}
}

// TestSearchAfterPaginateSkipsDeepOffset covers the regression the
// `useSearchAfter` bug report flagged: offset=10_500 (past the
// MAX_RESULT_WINDOW of 10_000) with limit=10 must NOT return the
// first page — it must walk the result set and return the right slice.
//
// We simulate 10,510 total hits, asking for offset=10_500 + limit=10.
// The mock returns full 1000-hit batches with advancing cursors; the
// loop should issue 11 batches (10 to skip + 1 to take) and return
// the last 10 hits (h-10500..h-10509).
func TestSearchAfterPaginateSkipsDeepOffset(t *testing.T) {
	const total = 10510
	const offset = 10500
	const limit = 10

	// 10 full skip batches: each 1000 hits, cursor advances.
	// The 11th batch has 510 hits — the skip phase asks for 500
	// (the remaining 500 to skip), the take phase picks up the
	// leftover 10. So 11 fetches total cover both phases.
	m := &mockFetcher{scriptedTotal: total}
	for i := 0; i < 10; i++ {
		m.scripted = append(m.scripted, makeResponse(common.SearchAfterBatchSize, i*common.SearchAfterBatchSize, 0))
	}
	// Partial batch: 510 hits (10*1000..10*1000+509). Skip uses
	// the first 500, take uses the last 10.
	m.scripted = append(m.scripted, makeResponse(510, 10*common.SearchAfterBatchSize, 0))
	// Defensive: if the loop miscounts and asks for another take
	// batch, this would surface as a 12th fetch.
	m.scripted = append(m.scripted, makeResponse(10, 10500, 0))
	ctx := t.Context()

	got, totalHits, err := searchAfterPaginate(ctx, map[string]interface{}{}, offset, limit, m.fetch)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if totalHits != total {
		t.Errorf("total = %d, want %d", totalHits, total)
	}
	if len(got) != limit {
		t.Fatalf("len(hits) = %d, want %d", len(got), limit)
	}
	// The first returned hit must be h-10500, not h-0 — that is the
	// entire point of the search_after path.
	wantFirstID := "h-" + itoa(offset)
	if id, _ := got[0]["id"].(string); id != wantFirstID {
		t.Errorf("first hit id = %s, want %s (search_after must skip the deep offset)", id, wantFirstID)
	}
	wantLastID := "h-" + itoa(offset+limit-1)
	if id, _ := got[limit-1]["id"].(string); id != wantLastID {
		t.Errorf("last hit id = %s, want %s", id, wantLastID)
	}
	// 12 fetches: 10 full skip + 1 partial-skip (trims scripted 510
	// down to 500) + 1 partial-take (the 10 leftover hits the take
	// phase still needs). The 12th batch in scripted is a defensive
	// sentinel; if the loop miscounts, that fetch would not be hit.
	if m.idx != 12 {
		t.Errorf("expected 12 fetches, got %d", m.idx)
	}
}

// TestSearchAfterPaginateExhaustsIndex: when the skip phase reaches
// the end of the index, the loop must stop, not loop forever waiting
// for non-empty hits. We simulate a small index that runs out mid-skip.
func TestSearchAfterPaginateExhaustsIndex(t *testing.T) {
	// 500 total hits, offset=400, limit=10.
	// Skip phase: one batch of 500 (the whole index). remainingSkip
	// becomes 400-500 = -100, loop ends.
	m := &mockFetcher{
		scripted: []SearchResponse{
			makeResponse(500, 0, 500),
			// We don't expect a second call; if we get one the
			// loop failed to terminate. Return empty to make
			// that visible.
		},
		scriptedTotal: 500,
	}
	ctx := t.Context()
	got, total, err := searchAfterPaginate(ctx, map[string]interface{}{}, 400, 10, m.fetch)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if total != 500 {
		t.Errorf("total = %d, want 500", total)
	}
	// After skipping all 500 hits, the take phase should issue one
	// fetch and find 0 hits, returning empty. We check call count
	// (not m.idx) because the empty response path in the mock
	// fetcher returns early without incrementing idx.
	if len(got) != 0 {
		t.Errorf("len(hits) = %d, want 0 (index exhausted past offset)", len(got))
	}
	if len(m.calls) != 2 {
		t.Errorf("expected 2 fetches (skip+take-empty), got %d", len(m.calls))
	}
}

// TestSearchAfterPaginateEmptyResult: zero total hits means the very
// first response is empty; loop must not loop forever and must
// return total=0.
func TestSearchAfterPaginateEmptyResult(t *testing.T) {
	m := &mockFetcher{
		scripted:      []SearchResponse{makeResponse(0, 0, 0)},
		scriptedTotal: 0,
	}
	ctx := t.Context()
	got, total, err := searchAfterPaginate(ctx, map[string]interface{}{}, 50, 10, m.fetch)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if total != 0 {
		t.Errorf("total = %d, want 0", total)
	}
	if len(got) != 0 {
		t.Errorf("len(hits) = %d, want 0", len(got))
	}
	if m.idx != 1 {
		t.Errorf("expected 1 fetch, got %d", m.idx)
	}
}

// TestSearchAfterPaginateStopOnUnchangedCursor: the loop must detect
// the "ES didn't advance" signal (next sort cursor == previous) and
// stop, rather than spinning. This is a defensive break in case
// search_after returns identical hits on consecutive requests.
func TestSearchAfterPaginateStopOnUnchangedCursor(t *testing.T) {
	// First response advances the cursor; second response is the
	// same cursor — loop should stop, NOT call a third time.
	resp1 := makeResponse(1000, 0, 5000)
	resp1.Hits.Hits[999].Sort = []interface{}{"cursor-1"}
	resp2 := makeResponse(1000, 1000, 0)
	resp2.Hits.Hits[999].Sort = []interface{}{"cursor-1"} // same as resp1's last
	m := &mockFetcher{
		scripted:      []SearchResponse{resp1, resp2},
		scriptedTotal: 5000,
	}
	// offset=500, limit=10.
	ctx := t.Context()
	_, _, err := searchAfterPaginate(ctx, map[string]interface{}{}, 500, 10, m.fetch)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// 2 fetches: 1 skip, 1 take that hit the unchanged-cursor
	// termination. A 3rd fetch would mean we failed to stop.
	if m.idx != 2 {
		t.Errorf("expected 2 fetches (loop must stop on unchanged cursor), got %d", m.idx)
	}
}

// TestSearchAfterPaginateLimitLargerThanBatchSize: when limit exceeds
// SearchAfterBatchSize, the take phase must issue multiple iterations.
func TestSearchAfterPaginateLimitLargerThanBatchSize(t *testing.T) {
	const limit = 2500 // > 2 * common.SearchAfterBatchSize
	m := &mockFetcher{
		scripted: []SearchResponse{
			// Skip phase empty (offset=0).
			makeResponse(1000, 0, 10000),
			makeResponse(1000, 1000, 0),
			makeResponse(1000, 2000, 0),
		},
		scriptedTotal: 10000,
	}
	ctx := t.Context()
	got, total, err := searchAfterPaginate(ctx, map[string]interface{}{}, 0, limit, m.fetch)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if total != 10000 {
		t.Errorf("total = %d, want 10000", total)
	}
	if len(got) != limit {
		t.Errorf("len(hits) = %d, want %d", len(got), limit)
	}
	// offset=0 means the skip loop doesn't run; the take loop
	// issues 3 fetches (1000 + 1000 + 500 = 2500). The third fetch
	// is "short" (500 < 1000), which the loop uses to stop early
	// without over-collecting.
	if m.idx != 3 {
		t.Errorf("expected 3 take fetches, got %d", m.idx)
	}
	// Hits should be in order h-0..h-2499.
	for i, h := range got {
		wantID := "h-" + itoa(i)
		if id, _ := h["id"].(string); id != wantID {
			t.Errorf("hit[%d].id = %s, want %s", i, id, wantID)
			break
		}
	}
}

func TestBuildBoolQueryFromConditionUsesLegacyGraphFallback(t *testing.T) {
	got := buildBoolQueryFromCondition(map[string]interface{}{"knowledge_graph_kwd": "entity"}, nil, false, false)
	outer, ok := got["bool"].(map[string]interface{})
	if !ok {
		t.Fatalf("missing bool wrapper: %v", got)
	}
	filters, ok := outer["filter"].([]interface{})
	if !ok || len(filters) != 1 {
		t.Fatalf("graph filter = %#v, want one compatibility clause", outer["filter"])
	}
	encoded, err := json.Marshal(filters[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"type_kwd", "knowledge_graph_kwd"} {
		if !strings.Contains(string(encoded), "\""+field+"\":\"entity\"") {
			t.Errorf("graph filter %s does not match %s: %s", field, field, encoded)
		}
	}
}

// TestBuildBoolQueryFromConditionIDFilter is the regression for the
// "id filter encoded as a nested array inside bool.should" bug.
//
// Each branch of the `k == "id"` clause used to append a
// `[]map[string]interface{}` literal as a single element, so the emitted
// JSON was `should: [[{...}, {...}]]` (a nested array) instead of
// `should: [{...}, {...}]`. ES rejects the nested form as malformed.
// This test pins down the flat shape for the list, string, and int
// branches.
//
// The id restriction must also stay out of the top-level bool.should:
// Search appends rank_feature clauses to that slot, and a top-level
// minimum_should_match=1 then let any rank-feature-carrying document satisfy
// the id scope. id is emitted as a mandatory filter clause whose nested bool
// keeps the id/_id alternative, exactly as the Python reference does
// (rag/utils/es_conn.py: scalar id -> term, list -> terms).
func TestBuildBoolQueryFromConditionIDFilter(t *testing.T) {
	check := func(name string, cond map[string]interface{}, wantFields []string, wantOp string) {
		t.Helper()
		got := buildBoolQueryFromCondition(cond, nil, false, false)
		outer, ok := got["bool"].(map[string]interface{})
		if !ok {
			t.Fatalf("%s: missing bool wrapper: %v", name, got)
		}
		if _, exists := outer["should"]; exists {
			t.Fatalf("%s: id leaked into the top-level should slot: %v", name, outer["should"])
		}
		if _, exists := outer["minimum_should_match"]; exists {
			t.Fatalf("%s: top-level minimum_should_match would also bind rank_feature clauses", name)
		}
		filter, ok := outer["filter"].([]interface{})
		if !ok || len(filter) != 1 {
			t.Fatalf("%s: filter = %v, want the single id restriction", name, outer["filter"])
		}
		wrapper, ok := filter[0].(map[string]interface{})
		if !ok {
			t.Fatalf("%s: filter[0] is %T, want map[string]interface{}", name, filter[0])
		}
		inner, ok := wrapper["bool"].(map[string]interface{})
		if !ok {
			t.Fatalf("%s: filter[0] carries no bool: %v", name, wrapper)
		}
		if inner["minimum_should_match"] != 1 {
			t.Fatalf("%s: id bool minimum_should_match = %v, want 1", name, inner["minimum_should_match"])
		}
		should, ok := inner["should"].([]interface{})
		if !ok {
			t.Fatalf("%s: should is not []interface{}: %T", name, inner["should"])
		}
		if len(should) != len(wantFields) {
			t.Fatalf("%s: should length = %d, want %d (raw=%v)", name, len(should), len(wantFields), should)
		}
		// Every element must be a map (not another slice). A nested slice
		// would be the bug we're guarding against.
		seenFields := make(map[string]bool, len(wantFields))
		for i, el := range should {
			m, ok := el.(map[string]interface{})
			if !ok {
				t.Fatalf("%s: should[%d] is %T, want map[string]interface{} (nested array bug) — raw=%v", name, i, el, el)
			}
			clause, ok := m[wantOp].(map[string]interface{})
			if !ok {
				t.Fatalf("%s: should[%d] = %v, want %q clause", name, i, m, wantOp)
			}
			for f := range clause {
				seenFields[f] = true
			}
		}
		for _, want := range wantFields {
			if !seenFields[want] {
				t.Errorf("%s: expected field %q in should clauses, got %v", name, want, seenFields)
			}
		}
	}

	check("list_value", map[string]interface{}{
		"id": []interface{}{"a", "b", "c"},
	}, []string{"id", "_id"}, "terms")

	check("string_list_value", map[string]interface{}{
		"id": []string{"a", "b", "c"},
	}, []string{"id", "_id"}, "terms")

	check("string_value", map[string]interface{}{
		"id": "doc-42",
	}, []string{"id", "_id"}, "term")

	check("int_value", map[string]interface{}{
		"id": 42,
	}, []string{"id", "_id"}, "term")

	// A typed []string must be handled too: callers built from typed helpers
	// (e.g. list_chunks' ChunkScope) pass []string, and the generic loop below
	// skips the "id" key — without this branch the query carries NO id filter
	// and a scoped read silently fetches the whole document (an 11-chunk
	// window returned 3.8MB instead of ~17KB).
	check("string_slice_value", map[string]interface{}{
		"id": []string{"a", "b", "c"},
	}, []string{"id", "_id"}, "terms")
}

func TestSearchRejectsIncompleteExactLookup(t *testing.T) {
	for _, tc := range []struct {
		name      string
		body      string
		wantError bool
	}{
		{"failed shard", `{"timed_out":false,"_shards":{"total":2,"successful":1,"failed":1},"hits":{"total":{"value":1},"hits":[{"_id":"p","_source":{"id":"p"}}]}}`, true},
		{"unavailable shard", `{"timed_out":false,"_shards":{"total":3,"successful":2,"skipped":1,"failed":0},"hits":{"total":{"value":0},"hits":[]}}`, true},
		{"pre-filtered shard", `{"timed_out":false,"_shards":{"total":2,"successful":2,"skipped":1,"failed":0},"hits":{"total":{"value":0},"hits":[]}}`, false},
		{"timeout", `{"timed_out":true,"_shards":{"total":2,"successful":2,"failed":0},"hits":{"total":{"value":0},"hits":[]}}`, true},
		{"missing parent in complete response", `{"timed_out":false,"_shards":{"total":2,"successful":2,"failed":0},"hits":{"total":{"value":0},"hits":[]}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.URL.Query().Get("allow_partial_search_results"); got != "false" {
					t.Errorf("allow_partial_search_results = %q, want false", got)
				}
				w.Header().Set("X-Elastic-Product", "Elasticsearch")
				w.Header().Set("Content-Type", "application/json")
				if _, err := w.Write([]byte(tc.body)); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()

			client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{server.URL}})
			if err != nil {
				t.Fatal(err)
			}
			eng := &Engine{client: client}
			result, err := eng.Search(context.Background(), &types.SearchRequest{
				IndexNames:           []string{"ragflow_t1"},
				Limit:                2,
				Filter:               map[string]interface{}{"id": []string{"p", "q"}},
				RejectPartialResults: true,
			})
			if tc.wantError {
				if result != nil || err == nil || !strings.Contains(err.Error(), "incomplete search results") {
					t.Fatalf("expected incomplete search error without a result, got result=%+v err=%v", result, err)
				}
				chunks := []map[string]any{{"_index": "ragflow_t1", "_id": "p"}}
				scores, err := eng.KNNScores(t.Context(), chunks, []float64{1, 0}, 1)
				if err != nil || scores == nil {
					t.Fatalf("ordinary KNN should retain the response, got scores=%v err=%v", scores, err)
				}
				if _, ok := eng.GetScores(scores)["p"]; tc.name == "failed shard" && !ok {
					t.Fatal("ordinary KNN lost the returned hit")
				}
				scores, err = eng.CompleteKNNScores(t.Context(), chunks, []float64{1, 0}, 1)
				if scores != nil || err == nil || !strings.Contains(err.Error(), "incomplete search results") {
					t.Fatalf("expected incomplete KNN error for dataset retrieval, got scores=%v err=%v", scores, err)
				}
			} else if err != nil || result == nil || result.Total != 0 || len(result.Chunks) != 0 {
				t.Fatalf("expected successful empty result, got result=%+v err=%v", result, err)
			}
		})
	}
}

// TestMemoryIndexMessageIDFilterKeepsNumericTerms pins the graph arm's id read.
// message_id is a long on the memory mapping and the arm hands over int64 ids,
// so the terms values must stay numbers (a quoted string would not match) and
// the field must not be renamed by the memory mapping.
func TestMemoryIndexMessageIDFilterKeepsNumericTerms(t *testing.T) {
	query := buildBoolQueryFromCondition(map[string]interface{}{
		"memory_id":  []string{"mem-1"},
		"message_id": []interface{}{int64(11), int64(12)},
	}, nil, false, true)
	boolQuery, ok := query["bool"].(map[string]interface{})
	if !ok {
		t.Fatalf("query = %#v, want a bool query", query)
	}
	clauses, ok := boolQuery["filter"].([]interface{})
	if !ok {
		t.Fatalf("filter = %#v", boolQuery["filter"])
	}
	found := false
	for _, clause := range clauses {
		terms := clause.(map[string]interface{})["terms"]
		termsMap, ok := terms.(map[string]interface{})
		if !ok {
			continue
		}
		values, ok := termsMap["message_id"].([]interface{})
		if !ok {
			continue
		}
		found = true
		if len(values) != 2 {
			t.Fatalf("message_id terms = %v", values)
		}
		for index, want := range []int64{11, 12} {
			if got, ok := values[index].(int64); !ok || got != want {
				t.Fatalf("message_id terms[%d] = %#v, want int64 %d", index, values[index], want)
			}
		}
	}
	if !found {
		t.Fatalf("no terms clause on message_id: %#v", clauses)
	}
}

// TestRankFeatureDoesNotWidenChunkIDScope pins why id must be a filter clause:
// Search appends rank_feature queries to bool.should, so an id restriction
// living in that slot is satisfied by the rank feature alone once
// minimum_should_match=1 is set, and a chunk-id-scoped read returns unrelated
// chunks.
func TestRankFeatureDoesNotWidenChunkIDScope(t *testing.T) {
	var captured map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
			t.Error(err)
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]interface{}{
			"hits": map[string]interface{}{
				"total": map[string]interface{}{"value": 0},
				"hits":  []interface{}{},
			},
		}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{server.URL}})
	if err != nil {
		t.Fatal(err)
	}
	eng := &Engine{client: client}
	if _, err := eng.Search(context.Background(), &types.SearchRequest{
		IndexNames:  []string{"ragflow_t1"},
		KbIDs:       []string{"kb1"},
		Limit:       10,
		Filter:      map[string]interface{}{"id": []string{"chunk-a"}},
		RankFeature: map[string]float64{common.PAGERANK_FLD: 1},
	}); err != nil {
		t.Fatal(err)
	}
	query, ok := captured["query"].(map[string]interface{})
	if !ok {
		t.Fatalf("captured body carries no query: %v", captured)
	}
	boolMap, ok := query["bool"].(map[string]interface{})
	if !ok {
		t.Fatalf("query carries no bool: %v", query)
	}
	if _, exists := boolMap["minimum_should_match"]; exists {
		t.Fatalf("top-level minimum_should_match also binds the rank_feature clauses: %v", boolMap)
	}
	encoded, err := json.Marshal(boolMap["filter"])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"id":["chunk-a"]`) {
		t.Fatalf("id restriction is not a mandatory filter clause: %s", encoded)
	}
	if !strings.Contains(string(encoded), `"minimum_should_match":1`) {
		t.Fatalf("id filter lost the id/_id alternative: %s", encoded)
	}
}

// paginationGRID mirrors the (page_size, top) grid from
// rag/nlp/search.py::Dealer._rerank_window tests. It covers the common page
// sizes that do NOT divide 64 (the exact case the legacy min(..., 64) clamp
// broke) plus tiny / large / page-aligned tops.
var paginationGRID = func() []struct{ size, topK int } {
	sizes := []int{1, 5, 7, 10, 30, 50, 64}
	tops := []int{0, 5, 30, 50, 55, 64, 100, 1024}
	out := make([]struct{ size, topK int }, 0, len(sizes)*len(tops))
	for _, s := range sizes {
		for _, t := range tops {
			out = append(out, struct{ size, topK int }{s, t})
		}
	}
	return out
}()

func TestFormatOrderedTagFeas(t *testing.T) {
	tagFeas := map[string]any{
		"价格咨询": 4,
		"活动咨询": 9,
		"正面评价": 3,
		"服务投诉": 6,
		"质量投诉": 3,
	}

	raw, ok := esoscommon.FormatOrderedTagFeas(tagFeas)
	if !ok {
		t.Fatal("expected formatOrderedTagFeas to succeed")
	}

	expectedJSON := `{"活动咨询":9,"服务投诉":6,"价格咨询":4,"正面评价":3,"质量投诉":3}`
	if string(raw) != expectedJSON {
		t.Fatalf("formatOrderedTagFeas output mismatch:\ngot:  %s\nwant: %s", string(raw), expectedJSON)
	}

	// Verify that jsonIterator preserves the raw byte order inside docCopy
	docCopy := map[string]any{
		"doc_id":   "doc-1",
		"tag_feas": raw,
	}
	var buf bytes.Buffer
	if err := jsonIterator.NewEncoder(&buf).Encode(docCopy); err != nil {
		t.Fatalf("jsonIterator Encode failed: %v", err)
	}

	encodedStr := buf.String()
	if !strings.Contains(encodedStr, `"tag_feas":{"活动咨询":9,"服务投诉":6,"价格咨询":4,"正面评价":3,"质量投诉":3}`) {
		t.Fatalf("encoded JSON does not preserve score-descending order:\n%s", encodedStr)
	}
}

func TestBuildQueryStringQueryMinimumShouldMatchHalfUp(t *testing.T) {
	tests := []struct {
		fraction float64
		want     string
	}{
		{0.29, "29%"},
		{0.125, "13%"},
		{0.135, "14%"},
		{0.0, "0%"},
		{1.0, "100%"},
	}
	for _, tc := range tests {
		query := esoscommon.BuildQueryStringQuery(&types.MatchTextExpr{
			MatchingText: "hello",
			ExtraOptions: map[string]interface{}{"minimum_should_match": tc.fraction},
		}, false, false)
		got := query["query_string"].(map[string]interface{})["minimum_should_match"].(string)
		if got != tc.want {
			t.Errorf("buildQueryStringQuery minimum_should_match for %g = %q, want %q", tc.fraction, got, tc.want)
		}
	}
}

// TestConvertESResponseMergesHitFields covers ES 9.x, where dense_vector
// values live in the hit's `fields` projection instead of _source. Without
// the merge, FetchChunkVectors reads no vector and citations score as zeros.
func TestConvertESResponseMergesHitFields(t *testing.T) {
	resp := makeResponse(1, 0, 1)
	resp.Hits.Hits[0].Source = map[string]interface{}{"content_with_weight": "body"}
	resp.Hits.Hits[0].Fields = map[string]interface{}{
		"q_3_vec":  []interface{}{[]interface{}{0.1, 0.2, 0.3}},
		"name_kwd": []interface{}{"guide.md"},
	}

	chunks := convertESResponse(&resp, "")

	assertEqual(t, chunks[0]["q_3_vec"], []interface{}{0.1, 0.2, 0.3})
	// A one-element scalar list keeps its list shape; only the extra
	// array level around a vector is unwrapped.
	assertEqual(t, chunks[0]["name_kwd"], []interface{}{"guide.md"})
	assertEqual(t, chunks[0]["content_with_weight"], "body")
	assertEqual(t, chunks[0]["id"], "h-0")
}

func TestConvertESResponseSourceWinsOverHitFields(t *testing.T) {
	resp := makeResponse(1, 0, 1)
	resp.Hits.Hits[0].Source = map[string]interface{}{
		"q_3_vec": []interface{}{9.0, 8.0},
	}
	resp.Hits.Hits[0].Fields = map[string]interface{}{
		"q_3_vec": []interface{}{[]interface{}{0.1, 0.2}},
	}

	chunks := convertESResponse(&resp, "")

	assertEqual(t, chunks[0]["q_3_vec"], []interface{}{9.0, 8.0})
}

func TestConvertESResponseWithoutHitFieldsIsUnchanged(t *testing.T) {
	resp := makeResponse(1, 7, 1)
	resp.Hits.Hits[0].Source = map[string]interface{}{"content_with_weight": "body"}

	chunks := convertESResponse(&resp, "")

	if len(chunks) != 1 {
		t.Fatalf("len(chunks) = %d, want 1", len(chunks))
	}
	assertEqual(t, chunks[0]["content_with_weight"], "body")
	assertEqual(t, chunks[0]["_id"], "h-7")
	assertEqual(t, chunks[0]["id"], "h-7")
	assertEqual(t, chunks[0]["_score"], float64(0))
	if _, ok := chunks[0]["fields"]; ok {
		t.Fatalf("chunk gained a fields key: %#v", chunks[0])
	}
}

// TestSearchAfterPaginateMergesHitFields keeps the deep-pagination path in
// sync with convertESResponse: it has its own hit conversion, so a vector
// search past the result window must not silently drop the vector either.
func TestSearchAfterPaginateMergesHitFields(t *testing.T) {
	resp := makeResponse(1, 0, 1)
	resp.Hits.Hits[0].Fields = map[string]interface{}{
		"q_3_vec": []interface{}{[]interface{}{0.5, 0.25}},
	}
	m := &mockFetcher{scripted: []SearchResponse{resp}, scriptedTotal: 1}

	got, _, err := searchAfterPaginate(t.Context(), map[string]interface{}{}, 0, 1, m.fetch)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len(hits) = %d, want 1", len(got))
	}
	assertEqual(t, got[0]["q_3_vec"], []interface{}{0.5, 0.25})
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

func TestStrictKNNIncludesCandidatesWithNegativeCosine(t *testing.T) {
	chunks := []map[string]any{{"_index": "idx", "_id": "p"}, {"_index": "idx", "_id": "q"}}
	for _, strict := range []bool{true, false} {
		eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			knn, ok := body["knn"].(map[string]any)
			if !ok {
				t.Fatalf("missing KNN query: %v", body)
			}
			threshold, exists := knn["similarity"]
			if strict && exists {
				t.Fatalf("strict scoring must not set a cosine threshold: %v", threshold)
			}
			if !strict && (!exists || threshold != float64(0)) {
				t.Fatalf("ordinary threshold changed: %v", threshold)
			}
			// Cosine -0.5 maps to score 0.25 in Elasticsearch; both candidate scores matter.
			hits := `[{"_id":"p","_score":0.75},{"_id":"q","_score":0.25}]`
			if exists {
				hits = `[{"_id":"p","_score":0.75}]`
			}
			return searchErrorResponse(200, `{"_shards":{"total":1,"successful":1,"failed":0},"hits":{"hits":`+hits+`}}`), nil
		})
		score := eng.KNNScores
		if strict {
			score = eng.CompleteKNNScores
		}
		result, err := score(t.Context(), chunks, []float64{1, 0}, 2)
		if err != nil {
			t.Fatal(err)
		}
		scores := eng.GetScores(result)
		if scores["p"] != 0.75 {
			t.Fatalf("unexpected scores %v", scores)
		}
		q, present := scores["q"]
		if strict && (!present || q != 0.25) {
			t.Fatalf("strict candidate score missing: %v", scores)
		}
		if !strict && present {
			t.Fatalf("ordinary behavior changed: %v", scores)
		}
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
