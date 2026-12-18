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

// TestParseOrderByExprEmitsIDSort verifies that a caller-marked stored `id`
// field produces a real ES sort entry. RAGFlow's index mappings declare `id`
// as `keyword` (see conf/mapping.json's dynamic `kwd` template and the
// explicit `conf/doc_meta_es_mapping.json`), so callers that rely on `id` as
// the cursor for search_after mark it with AscStored("id") (#19649).
func TestParseOrderByExprEmitsIDSort(t *testing.T) {
	sort := esoscommon.ParseOrderByExpr((&types.OrderByExpr{}).AscStored("id"))
	if len(sort) != 1 {
		t.Fatalf("AscStored(\"id\") produced %d sort entries, want 1: %#v", len(sort), sort)
	}
	entry, ok := sort[0]["id"].(map[string]interface{})
	if !ok {
		t.Fatalf("AscStored(\"id\") entry missing `id` key: %#v", sort[0])
	}
	if entry["order"] != "asc" {
		t.Errorf("AscStored(\"id\") entry order = %v, want \"asc\"", entry["order"])
	}
	if entry["unmapped_type"] != "keyword" {
		t.Errorf("AscStored(\"id\") entry unmapped_type = %v, want \"keyword\" (id is keyword per conf/mapping.json)", entry["unmapped_type"])
	}
}

// TestParseOrderByExprDescStoredID confirms a stored id sort keeps its
// direction when the caller marks it as stored.
func TestParseOrderByExprDescStoredID(t *testing.T) {
	expr := &types.OrderByExpr{Fields: []types.OrderByField{{Field: "id", Type: types.SortDesc, Stored: true}}}
	sort := esoscommon.ParseOrderByExpr(expr)
	if len(sort) != 1 {
		t.Fatalf("stored Desc(id) produced %d sort entries, want 1: %#v", len(sort), sort)
	}
	entry := sort[0]["id"].(map[string]interface{})
	if entry["order"] != "desc" {
		t.Errorf("stored Desc(id) entry order = %v, want \"desc\"", entry["order"])
	}
}

// TestParseOrderByExprMixedIDAndKeyword makes sure the guard removal doesn't
// change how other keyword fields are emitted when `id` is part of the chain.
func TestParseOrderByExprMixedIDAndKeyword(t *testing.T) {
	sort := esoscommon.ParseOrderByExpr((&types.OrderByExpr{}).Asc("slug_kwd").AscStored("id").Asc("doc_id"))
	if len(sort) != 3 {
		t.Fatalf("3-field order produced %d entries, want 3: %#v", len(sort), sort)
	}
	if _, ok := sort[0]["slug_kwd"]; !ok {
		t.Errorf("first entry missing slug_kwd: %#v", sort[0])
	}
	if _, ok := sort[1]["id"]; !ok {
		t.Errorf("second entry missing id: %#v", sort[1])
	}
	if _, ok := sort[2]["doc_id"]; !ok {
		t.Errorf("third entry missing doc_id: %#v", sort[2])
	}
}

// TestParseOrderByExprNilAndEmpty guards the trivial "no order" paths so
// removing the id guard cannot regress them.
func TestParseOrderByExprNilAndEmpty(t *testing.T) {
	if got := esoscommon.ParseOrderByExpr(nil); got != nil {
		t.Errorf("nil OrderByExpr produced %#v, want nil", got)
	}
	if got := esoscommon.ParseOrderByExpr(&types.OrderByExpr{}); got != nil {
		t.Errorf("empty OrderByExpr produced %#v, want nil", got)
	}
}

// TestSearchAfterPaginateSkipErrorsWithoutSortCursor pins the loud-failure
// half of #19649: when the skip phase still has rows to skip and a hit
// carries no sort values (the request's sort was dropped, or the field is
// missing from the documents), pagination must error instead of silently
// restarting the take phase from row 0 and returning a wrong page.
func TestSearchAfterPaginateSkipErrorsWithoutSortCursor(t *testing.T) {
	// Full batch of hits, none with a Sort cursor. The old code broke out of
	// the skip phase and the take phase fetched from a nil cursor — i.e. page 0.
	noCursor := makeResponse(1000, 0, 5000)
	for i := range noCursor.Hits.Hits {
		noCursor.Hits.Hits[i].Sort = nil
	}
	m := &mockFetcher{scripted: []SearchResponse{noCursor}, scriptedTotal: 5000}
	_, _, err := searchAfterPaginate(t.Context(), map[string]interface{}{}, 500, 10, m.fetch)
	if err == nil {
		t.Fatalf("expected an error when the skip phase cannot advance, got nil (silent page-0 restart)")
	}
	if !strings.Contains(err.Error(), "cannot advance past offset") {
		t.Errorf("error does not mention the stuck offset: %v", err)
	}
}

// TestSearchPagesPastResultWindowSortedByID covers the dataset structure
// scans end to end: they page a sorted-by-id result set with offset/limit,
// and past index.max_result_window the engine walks it with search_after,
// which only advances when the request carries the sort. With the legacy
// "skip id" guard the request went out without a sort, the take phase
// restarted at row 0, and the caller silently got the wrong page (#19649).
// Adapted from the field report on PR #20408.
func TestSearchPagesPastResultWindowSortedByID(t *testing.T) {
	common.InitLogger("info", common.FileOutput{}, "elasticsearch_test")
	const total = common.MAX_RESULT_WINDOW + 2
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		w.Header().Set("Content-Type", "application/json")
		// The id-sort mapping resolution reads the index mapping before the
		// first sorted search; this index maps `id` as keyword (current
		// mappings), so the sort stays on the direct field.
		if strings.HasSuffix(r.URL.Path, "/_mapping") {
			_, _ = w.Write([]byte(`{"ragflow_tenant":{"mappings":{"properties":{"id":{"type":"keyword"}}}}}`))
			return
		}
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode search query: %v", err)
		}
		_, sorted := body["sort"]
		start := 0
		if after, ok := body["search_after"].([]interface{}); ok && len(after) == 1 {
			start = int(after[0].(float64)) + 1
		}
		size := int(body["size"].(float64))
		hits := []map[string]interface{}{}
		for i := start; i < total && i < start+size; i++ {
			hit := map[string]interface{}{"_id": fmt.Sprintf("row-%05d", i), "_source": map[string]interface{}{}}
			if sorted {
				hit["sort"] = []int{i}
			}
			hits = append(hits, hit)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"hits": map[string]interface{}{"total": map[string]int{"value": total}, "hits": hits}})
	}))
	defer server.Close()

	engine := newTestEngine(t, server.URL)
	res, err := engine.Search(t.Context(), &types.SearchRequest{
		IndexNames: []string{"ragflow_tenant"},
		KbIDs:      []string{"kb-1"},
		Offset:     common.MAX_RESULT_WINDOW,
		Limit:      5000,
		OrderBy:    (&types.OrderByExpr{}).AscStored("id"),
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(res.Chunks) != 2 {
		t.Fatalf("got %d rows past the result window, want 2", len(res.Chunks))
	}
}

// TestIDSortFieldFromMapping pins the mapping rules for the sortable form of
// `id`: current mappings type it as keyword (direct sort); indices created
// before the keyword dynamic template covered `id` type it as text with an
// `id.keyword` sub-field, which must sort on the sub-field; anything else
// falls back to the direct field.
func TestIDSortFieldFromMapping(t *testing.T) {
	cases := []struct {
		name       string
		properties map[string]interface{}
		want       string
	}{
		{
			name:       "keyword mapping sorts directly",
			properties: map[string]interface{}{"id": map[string]interface{}{"type": "keyword"}},
			want:       "id",
		},
		{
			name: "legacy text mapping with keyword sub-field sorts on the sub-field",
			properties: map[string]interface{}{
				"id": map[string]interface{}{
					"type":   "text",
					"fields": map[string]interface{}{"keyword": map[string]interface{}{"type": "keyword"}},
				},
			},
			want: "id.keyword",
		},
		{
			name:       "text mapping without keyword sub-field falls back to direct",
			properties: map[string]interface{}{"id": map[string]interface{}{"type": "text"}},
			want:       "id",
		},
		{
			name:       "text mapping with non-keyword sub-field falls back to direct",
			properties: map[string]interface{}{"id": map[string]interface{}{"type": "text", "fields": map[string]interface{}{"keyword": map[string]interface{}{"type": "text"}}}},
			want:       "id",
		},
		{
			name:       "missing id property falls back to direct",
			properties: map[string]interface{}{},
			want:       "id",
		},
		{
			name:       "nil properties fall back to direct",
			properties: nil,
			want:       "id",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := idSortFieldFromMapping(tc.properties); got != tc.want {
				t.Errorf("idSortFieldFromMapping = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestRewriteIDSortEntries verifies the sort-clause rewrite: `id` entries are
// retargeted to the resolved field with their order spec intact, other fields
// pass through, and "id" (or empty) is a no-op.
func TestRewriteIDSortEntries(t *testing.T) {
	build := func() []map[string]interface{} {
		return []map[string]interface{}{
			{"id": map[string]interface{}{"order": "asc", "unmapped_type": "keyword"}},
			{"slug_kwd": map[string]interface{}{"order": "desc", "unmapped_type": "keyword"}},
		}
	}

	rewritten := rewriteIDSortEntries(build(), "id.keyword")
	if got, ok := rewritten[0]["id.keyword"].(map[string]interface{}); !ok || got["order"] != "asc" {
		t.Errorf("rewritten first entry = %#v, want the id spec under id.keyword", rewritten[0])
	}
	if _, ok := rewritten[0]["id"]; ok {
		t.Errorf("rewritten first entry still targets id: %#v", rewritten[0])
	}
	if _, ok := rewritten[1]["slug_kwd"]; !ok {
		t.Errorf("non-id entry was altered: %#v", rewritten[1])
	}

	direct := rewriteIDSortEntries(build(), "id")
	if _, ok := direct[0]["id"]; !ok {
		t.Errorf("direct rewrite dropped the id entry: %#v", direct[0])
	}

	empty := rewriteIDSortEntries(build(), "")
	if _, ok := empty[0]["id"]; !ok {
		t.Errorf("empty sortField must be a no-op, got: %#v", empty[0])
	}
}

// TestSearchRewritesIDSortForLegacyMapping drives Search end to end against a
// stub cluster whose index still maps `id` as text with an `id.keyword`
// sub-field: the emitted sort must target `id.keyword` (a direct `id` sort
// fails there with a fielddata error), while a keyword-mapped index keeps the
// direct field. Uses per-test index names because the resolved form is cached
// process-wide.
func TestSearchRewritesIDSortForLegacyMapping(t *testing.T) {
	common.InitLogger("info", common.FileOutput{}, "elasticsearch_test")

	for _, tc := range []struct {
		name        string
		index       string
		mapping     string
		wantSortKey string
	}{
		{
			name:        "legacy index sorts on id.keyword",
			index:       "ragflow_legacy_id_sort_a",
			mapping:     `{"mappings":{"properties":{"id":{"type":"text","fields":{"keyword":{"type":"keyword","ignore_above":256}}}}}}`,
			wantSortKey: "id.keyword",
		},
		{
			name:        "keyword index keeps direct id",
			index:       "ragflow_legacy_id_sort_b",
			mapping:     `{"mappings":{"properties":{"id":{"type":"keyword"}}}}`,
			wantSortKey: "id",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(func() { idSortFieldCache.Delete(tc.index) })
			var sortBodies []map[string]interface{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Elastic-Product", "Elasticsearch")
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.HasSuffix(r.URL.Path, "/_mapping"):
					index := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/_mapping")
					_, _ = w.Write([]byte(`{"` + index + `":` + tc.mapping + "}"))
				case strings.HasSuffix(r.URL.Path, "/_search"):
					var body map[string]interface{}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode search body: %v", err)
					}
					sortBodies = append(sortBodies, body)
					_ = json.NewEncoder(w).Encode(map[string]interface{}{
						"hits": map[string]interface{}{"total": map[string]int{"value": 0}, "hits": []interface{}{}},
					})
				default:
					t.Errorf("unexpected request path %s", r.URL.Path)
				}
			}))
			defer server.Close()

			engine := newTestEngine(t, server.URL)
			for range 2 { // second pass must hit the cache, same sort field
				res, err := engine.Search(t.Context(), &types.SearchRequest{
					IndexNames: []string{tc.index},
					KbIDs:      []string{"kb-1"},
					Offset:     0,
					Limit:      10,
					OrderBy:    (&types.OrderByExpr{}).AscStored("id"),
				})
				if err != nil {
					t.Fatalf("Search: %v", err)
				}
				if len(res.Chunks) != 0 {
					t.Fatalf("got %d rows from an empty index, want 0", len(res.Chunks))
				}
			}
			if len(sortBodies) != 2 {
				t.Fatalf("captured %d search bodies, want 2", len(sortBodies))
			}
			for i, body := range sortBodies {
				sort, ok := body["sort"].([]interface{})
				if !ok || len(sort) != 1 {
					t.Fatalf("search %d carried sort %#v, want one entry", i, body["sort"])
				}
				entry, ok := sort[0].(map[string]interface{})
				if !ok {
					t.Fatalf("search %d sort entry has wrong shape: %#v", i, sort[0])
				}
				spec, ok := entry[tc.wantSortKey].(map[string]interface{})
				if !ok {
					t.Fatalf("search %d sorted by %v, want %q", i, entry, tc.wantSortKey)
				}
				if spec["order"] != "asc" {
					t.Errorf("search %d sort order = %v, want asc", i, spec["order"])
				}
			}
		})
	}
}

// TestSearchMissingIndexKeepsDirectIDSort pins the failure path: when the
// mapping lookup finds no physical index (404) the sort stays on the direct
// `id` field and nothing is cached, so a post-creation request resolves
// normally.
func TestSearchMissingIndexKeepsDirectIDSort(t *testing.T) {
	common.InitLogger("info", common.FileOutput{}, "elasticsearch_test")
	const index = "ragflow_legacy_id_sort_missing"
	t.Cleanup(func() { idSortFieldCache.Delete(index) })

	var sawMappingLookup bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/_mapping") {
			sawMappingLookup = true
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"type":"index_not_found_exception"},"status":404}`))
			return
		}
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode search body: %v", err)
		}
		sort, ok := body["sort"].([]interface{})
		if !ok || len(sort) != 1 {
			t.Fatalf("sort = %#v, want one entry", body["sort"])
		}
		entry := sort[0].(map[string]interface{})
		if _, ok := entry["id"]; !ok {
			t.Errorf("sort targeted %v, want the direct id field", entry)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"hits": map[string]interface{}{"total": map[string]int{"value": 0}, "hits": []interface{}{}},
		})
	}))
	defer server.Close()

	engine := newTestEngine(t, server.URL)
	if _, err := engine.Search(t.Context(), &types.SearchRequest{
		IndexNames: []string{index},
		KbIDs:      []string{"kb-1"},
		Offset:     0,
		Limit:      10,
		OrderBy:    (&types.OrderByExpr{}).AscStored("id"),
	}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if !sawMappingLookup {
		t.Fatal("the engine never consulted the index mapping")
	}
	if _, cached := idSortFieldCache.Load(index); cached {
		t.Error("a failed mapping lookup must not be cached")
	}
}

// TestDropIndexClearsIDSortFieldCache pins that dropping an index drops the
// memoized sort field with it: the cache is keyed by index name, so a later
// index reusing the name can map `id` differently and a stale entry would
// sort on a field the new index does not have.
func TestDropIndexClearsIDSortFieldCache(t *testing.T) {
	common.InitLogger("info", common.FileOutput{}, "elasticsearch_test")
	const index = "ragflow_legacy_id_sort_dropped"
	t.Cleanup(func() { idSortFieldCache.Delete(index) })

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case http.MethodDelete:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"acknowledged":true}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	// A legacy index resolved to the keyword sub-field.
	idSortFieldCache.Store(index, idSortSubField)

	engine := newTestEngine(t, server.URL)
	if err := engine.dropIndex(t.Context(), index); err != nil {
		t.Fatalf("dropIndex: %v", err)
	}
	if _, cached := idSortFieldCache.Load(index); cached {
		t.Error("dropping an index must drop its memoized id sort field")
	}
}

// TestDropIndexKeepsIDSortFieldCacheOnFailure pins that a failed delete keeps
// the memoized sort field: the index is still there, so its mapping has not
// changed either.
func TestDropIndexKeepsIDSortFieldCacheOnFailure(t *testing.T) {
	common.InitLogger("info", common.FileOutput{}, "elasticsearch_test")
	const index = "ragflow_legacy_id_sort_drop_failed"
	t.Cleanup(func() { idSortFieldCache.Delete(index) })

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case http.MethodDelete:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"type":"illegal_state_exception","reason":"boom"},"status":500}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	idSortFieldCache.Store(index, idSortSubField)

	engine := newTestEngine(t, server.URL)
	if err := engine.dropIndex(t.Context(), index); err == nil {
		t.Fatal("a failed delete must report the error")
	}
	if _, cached := idSortFieldCache.Load(index); !cached {
		t.Error("a failed delete must keep the memoized id sort field")
	}
}

// TestDropIndexClearsIDSortFieldCacheWhenIndexIsGone pins that an index
// dropped elsewhere still drops the memoized sort field: the cache is keyed
// by index name, so an entry left behind would outlive the index it was
// resolved for.
func TestDropIndexClearsIDSortFieldCacheWhenIndexIsGone(t *testing.T) {
	common.InitLogger("info", common.FileOutput{}, "elasticsearch_test")
	const index = "ragflow_legacy_id_sort_already_gone"
	t.Cleanup(func() { idSortFieldCache.Delete(index) })

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodHead {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	idSortFieldCache.Store(index, idSortSubField)

	engine := newTestEngine(t, server.URL)
	if err := engine.dropIndex(t.Context(), index); err != nil {
		t.Fatalf("dropIndex: %v", err)
	}
	if _, cached := idSortFieldCache.Load(index); cached {
		t.Error("an index that is already gone must not keep its memoized id sort field")
	}
}

// TestConvertESResponseMergesHitFields covers ES 9.x, where dense_vector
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
