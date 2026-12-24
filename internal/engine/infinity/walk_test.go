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

package infinity

import (
	"context"
	"errors"
	"testing"

	"ragflow/internal/engine/types"
)

// fakePager serves canned pages by offset and records the requests, so a test can
// assert the walk advances by page rather than by anything the caller holds.
type fakePager struct {
	pages     map[int][]map[string]interface{}
	total     int64
	err       error
	requested []int
}

func (f *fakePager) search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	f.requested = append(f.requested, req.Offset)
	if f.err != nil {
		return nil, f.err
	}
	return &types.SearchResult{Chunks: f.pages[req.Offset], Total: f.total}, nil
}

func rowsOf(ids ...string) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(ids))
	for _, id := range ids {
		out = append(out, map[string]interface{}{"id": id})
	}
	return out
}

// TestWalkPagesPagesUntilShortPage covers the termination that does not rely on
// the engine reporting a total: a page smaller than the requested size is the
// last one.
func TestWalkPagesPagesUntilShortPage(t *testing.T) {
	pager := &fakePager{pages: map[int][]map[string]interface{}{
		0: rowsOf("a", "b"),
		2: rowsOf("c", "d"),
		4: rowsOf("e"),
	}}
	var sizes []int

	err := walkPages(context.Background(), pager.search, types.SearchRequest{Limit: 2}, func(page []map[string]interface{}) error {
		sizes = append(sizes, len(page))
		return nil
	})
	if err != nil {
		t.Fatalf("walkPages: %v", err)
	}
	if len(sizes) != 3 || sizes[0] != 2 || sizes[1] != 2 || sizes[2] != 1 {
		t.Fatalf("pages = %v, want [2 2 1]", sizes)
	}
	if len(pager.requested) != 3 || pager.requested[0] != 0 || pager.requested[1] != 2 || pager.requested[2] != 4 {
		t.Fatalf("offsets = %v, want [0 2 4]", pager.requested)
	}
}

// TestWalkPagesStopsAtReportedTotal covers the other termination: the engine says
// how many rows exist, so a full last page does not cost another request.
func TestWalkPagesStopsAtReportedTotal(t *testing.T) {
	pager := &fakePager{pages: map[int][]map[string]interface{}{0: rowsOf("a", "b")}, total: 2}
	calls := 0

	err := walkPages(context.Background(), pager.search, types.SearchRequest{Limit: 2}, func([]map[string]interface{}) error {
		calls++
		return nil
	})
	if err != nil {
		t.Fatalf("walkPages: %v", err)
	}
	if calls != 1 || len(pager.requested) != 1 {
		t.Fatalf("visits = %d, requests = %d, want 1 and 1", calls, len(pager.requested))
	}
}

// TestWalkPagesStopsOnSentinel keeps an early exit from being reported as a
// failure.
func TestWalkPagesStopsOnSentinel(t *testing.T) {
	pager := &fakePager{pages: map[int][]map[string]interface{}{
		0: rowsOf("a", "b"),
		2: rowsOf("c", "d"),
	}}

	err := walkPages(context.Background(), pager.search, types.SearchRequest{Limit: 2}, func([]map[string]interface{}) error {
		return types.ErrStopWalk
	})
	if err != nil {
		t.Fatalf("walkPages: %v", err)
	}
	if len(pager.requested) != 1 {
		t.Fatalf("requests = %v, want one before stopping", pager.requested)
	}
}

// TestWalkPagesPropagatesFailure makes a backend error visible instead of reading
// as an empty set.
func TestWalkPagesPropagatesFailure(t *testing.T) {
	boom := errors.New("infinity exploded")
	pager := &fakePager{err: boom}

	err := walkPages(context.Background(), pager.search, types.SearchRequest{Limit: 2}, func([]map[string]interface{}) error {
		return nil
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
}

// TestWalkRejectsRankedRequests keeps a ranked search from being walked as if
// it were a scan: the rows would come back in score order per page, which is not
// the set the caller asked for.
func TestWalkRejectsRankedRequests(t *testing.T) {
	engine := &Engine{}
	err := engine.Walk(context.Background(), &types.SearchRequest{
		IndexNames: []string{"ragflow_t1"},
		MatchExprs: []interface{}{&types.MatchTextExpr{MatchingText: "q"}},
	}, func([]map[string]interface{}) error { return nil })
	if err == nil {
		t.Fatal("Walk accepted a ranked request")
	}
}
