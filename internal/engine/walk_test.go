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

package engine

import (
	"context"
	"errors"
	"testing"

	"ragflow/internal/engine/types"
)

// cursorEngine advertises the cursor capability; its Search must never be reached
// or the walk fell back to paging for an engine that has a cursor.
type cursorEngine struct {
	DocEngine
	page    []map[string]interface{}
	walked  bool
	walkErr error
}

func (e *cursorEngine) Search(context.Context, *types.SearchRequest) (*types.SearchResult, error) {
	return nil, errors.New("cursor engine reached through Search")
}

func (e *cursorEngine) Walk(_ context.Context, _ *types.SearchRequest, visit func(page []map[string]interface{}) error) error {
	e.walked = true
	if e.walkErr != nil {
		return e.walkErr
	}
	return visit(e.page)
}

// pagingEngine has no cursor: rows are handed out by offset, capped at cap rows per
// response so a test can make the engine return less than it was asked for.
type pagingEngine struct {
	DocEngine
	rows    []map[string]interface{}
	total   int64
	cap     int
	offsets []int
	err     error
}

func (e *pagingEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	if e.err != nil {
		return nil, e.err
	}
	e.offsets = append(e.offsets, req.Offset)
	limit := req.Limit
	if e.cap > 0 && limit > e.cap {
		limit = e.cap
	}
	start := min(req.Offset, len(e.rows))
	end := min(start+limit, len(e.rows))
	return &types.SearchResult{Chunks: e.rows[start:end], Total: e.total}, nil
}

func walkRows(n int) []map[string]interface{} {
	rows := make([]map[string]interface{}, 0, n)
	for i := 0; i < n; i++ {
		rows = append(rows, map[string]interface{}{"id": i})
	}
	return rows
}

func collectIDs(t *testing.T, docEngine DocEngine, req *types.SearchRequest) []interface{} {
	t.Helper()
	ids := make([]interface{}, 0)
	if err := WalkRows(context.Background(), docEngine, req, func(page []map[string]interface{}) error {
		for _, row := range page {
			ids = append(ids, row["id"])
		}
		return nil
	}); err != nil {
		t.Fatalf("WalkRows: %v", err)
	}
	return ids
}

func TestWalkRowsPrefersTheCursor(t *testing.T) {
	docEngine := &cursorEngine{page: []map[string]interface{}{{"id": "a"}, {"id": "b"}}}
	ids := collectIDs(t, docEngine, &types.SearchRequest{IndexNames: []string{"ragflow_t"}, Limit: 10})
	if !docEngine.walked {
		t.Fatal("the engine offers a cursor and the walk did not use it")
	}
	if len(ids) != 2 {
		t.Fatalf("visited %v, want both rows", ids)
	}
}

func TestWalkRowsFallsBackToOffsetPaging(t *testing.T) {
	docEngine := &pagingEngine{rows: walkRows(5), total: 5}
	ids := collectIDs(t, docEngine, &types.SearchRequest{IndexNames: []string{"ragflow_t"}, Limit: 2})
	if len(ids) != 5 {
		t.Fatalf("visited %v, want all 5 rows", ids)
	}
	if want := []int{0, 2, 4}; len(docEngine.offsets) != len(want) {
		t.Fatalf("offsets = %v, want %v", docEngine.offsets, want)
	}
}

// TestWalkRowsFallbackAdvancesByReturnedRows pins why the fallback steps by
// len(page): an engine that caps a page below the request would otherwise leave the
// rows between the cap and the next offset unread.
func TestWalkRowsFallbackAdvancesByReturnedRows(t *testing.T) {
	docEngine := &pagingEngine{rows: walkRows(6), total: 6, cap: 2}
	ids := collectIDs(t, docEngine, &types.SearchRequest{IndexNames: []string{"ragflow_t"}, Limit: 4})
	if len(ids) != 6 {
		t.Fatalf("visited %v, want all 6 rows", ids)
	}
	for i, id := range ids {
		if id != i {
			t.Fatalf("visited %v, want ids in order", ids)
		}
	}
}

func TestWalkRowsFallbackStopsWithoutTotal(t *testing.T) {
	docEngine := &pagingEngine{rows: walkRows(3), total: 0}
	ids := collectIDs(t, docEngine, &types.SearchRequest{IndexNames: []string{"ragflow_t"}, Limit: 3})
	if len(ids) != 3 {
		t.Fatalf("visited %v, want all 3 rows", ids)
	}
	if len(docEngine.offsets) != 2 {
		t.Fatalf("offsets = %v, want the full page then the empty one that ends the walk", docEngine.offsets)
	}
}

// TestWalkRowsMatchExprsSkipTheCursor: a ranked read is not a scan, so the cursor
// contract (filter-only) is not offered for it.
func TestWalkRowsMatchExprsSkipTheCursor(t *testing.T) {
	docEngine := &cursorEngine{page: []map[string]interface{}{{"id": "a"}}}
	req := &types.SearchRequest{
		IndexNames: []string{"ragflow_t"},
		MatchExprs: []interface{}{"some match"},
		Limit:      1,
	}
	// The cursor engine has no rows to page, so the fallback fails; what matters is
	// that the cursor was not taken.
	_ = WalkRows(context.Background(), docEngine, req, func([]map[string]interface{}) error { return nil })
	if docEngine.walked {
		t.Fatal("a request with match expressions took the cursor path")
	}
}

func TestWalkRowsReturnsCursorError(t *testing.T) {
	stop := errors.New("cursor broke")
	docEngine := &cursorEngine{walkErr: stop}
	err := WalkRows(context.Background(), docEngine, &types.SearchRequest{IndexNames: []string{"ragflow_t"}}, func([]map[string]interface{}) error {
		return nil
	})
	if !errors.Is(err, stop) {
		t.Fatalf("err = %v, want %v", err, stop)
	}
}

func TestWalkRowsReturnsPagingError(t *testing.T) {
	docEngine := &pagingEngine{err: errors.New("engine down")}
	if err := WalkRows(context.Background(), docEngine, &types.SearchRequest{IndexNames: []string{"ragflow_t"}, Limit: 2}, func([]map[string]interface{}) error {
		return nil
	}); err == nil {
		t.Fatal("WalkRows hid the search error")
	}
}

func TestWalkRowsNilEngine(t *testing.T) {
	if err := WalkRows(context.Background(), nil, &types.SearchRequest{}, func([]map[string]interface{}) error {
		return nil
	}); err == nil {
		t.Fatal("WalkRows accepted a nil engine")
	}
}
