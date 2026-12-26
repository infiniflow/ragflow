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

package knowledge_compile

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"ragflow/internal/engine/types"
)

// rowWalkerFakeEngine embeds fakeEngine and implements types.RowWalker to
// model Elasticsearch Scroll / Infinity Walk while keeping windowed=true
// active on Search (so any accidental fallback to offset Search past
// MAX_RESULT_WINDOW fails loudly).
type rowWalkerFakeEngine struct {
	*fakeEngine
	walkBatchSize int
	walkCalls     int
	lastWalkReq   *types.SearchRequest
}

var _ types.RowWalker = (*rowWalkerFakeEngine)(nil)

func (w *rowWalkerFakeEngine) Walk(ctx context.Context, req *types.SearchRequest, visit func(page []map[string]interface{}) error) error {
	w.walkCalls++
	w.lastWalkReq = req
	chunks := applyEngineFilters(w.searchChunks, req.Filter)
	batchSize := w.walkBatchSize
	if batchSize <= 0 {
		batchSize = 1000
	}
	for start := 0; start < len(chunks); start += batchSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := start + batchSize
		if end > len(chunks) {
			end = len(chunks)
		}
		if err := visit(chunks[start:end]); err != nil {
			if errors.Is(err, types.ErrStopWalk) {
				return nil
			}
			return err
		}
	}
	return nil
}

// TestLoadDocProductsRowWalkerExceedsWindow verifies that a single large
// document with > MAX_RESULT_WINDOW (10,000) compiled rows plus thousands of
// ordinary source chunks is read completely via RowWalker without triggering
// Elasticsearch's from+size result-window error.
func TestLoadDocProductsRowWalkerExceedsWindow(t *testing.T) {
	const (
		docID         = "doc-large"
		compiledCount = 12000
		sourceCount   = 6000
	)
	chunks := make([]map[string]interface{}, 0, compiledCount+sourceCount)
	for i := 0; i < compiledCount; i++ {
		chunks = append(chunks, map[string]interface{}{
			"id":                  fmt.Sprintf("prod_%d", i),
			"doc_id":              docID,
			"compile_kwd":         "tree",
			"available_int":       0,
			"content_with_weight": fmt.Sprintf("summary %d", i),
		})
	}
	for i := 0; i < sourceCount; i++ {
		chunks = append(chunks, map[string]interface{}{
			"id":                  fmt.Sprintf("src_%d", i),
			"doc_id":              docID,
			"available_int":       1,
			"content_with_weight": "raw source chunk",
		})
	}

	eng := &rowWalkerFakeEngine{
		fakeEngine:    &fakeEngine{searchChunks: chunks, windowed: true},
		walkBatchSize: 1000,
	}
	r := engineReader{eng: eng}
	got, err := r.LoadDocProducts(context.Background(), "tenant", "kb", docID)
	if err != nil {
		t.Fatalf("LoadDocProducts failed on >10k doc with RowWalker: %v", err)
	}
	if eng.walkCalls != 1 {
		t.Fatalf("walkCalls = %d, want 1", eng.walkCalls)
	}
	if eng.searchCalls != 0 {
		t.Fatalf("searchCalls = %d, want 0 (RowWalker must bypass offset Search)", eng.searchCalls)
	}
	if eng.lastWalkReq == nil || eng.lastWalkReq.Filter["exists"] != "compile_kwd" {
		t.Fatalf("LoadDocProducts must send exists:compile_kwd filter, got %#v", eng.lastWalkReq)
	}
	if len(got) != compiledCount {
		t.Fatalf("recovered products = %d, want %d", len(got), compiledCount)
	}
	seen := make(map[string]int, compiledCount)
	for _, p := range got {
		seen[p.ID]++
	}
	if len(seen) != compiledCount {
		t.Fatalf("distinct product IDs = %d, want %d", len(seen), compiledCount)
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("product %s recovered %d times, want 1", id, n)
		}
	}
}

// TestLoadDocProductsByDocsRowWalkerStreamsPastWindow verifies that a batched
// read exceeding MAX_RESULT_WINDOW streams in a single Walk call on a
// RowWalker engine instead of falling back to per-document queries.
func TestLoadDocProductsByDocsRowWalkerStreamsPastWindow(t *testing.T) {
	const nDocs = 500
	const compiledPerDoc = 30 // 15,000 compiled rows > MAX_RESULT_WINDOW (10,000)
	docIDs, chunks := buildCompiledOnlyChunks(nDocs, compiledPerDoc)

	eng := &rowWalkerFakeEngine{
		fakeEngine:    &fakeEngine{searchChunks: chunks, windowed: true},
		walkBatchSize: loadDocProductsLimit,
	}
	r := engineReader{eng: eng}
	got, err := r.LoadDocProductsByDocs(context.Background(), "tenant", "kb", docIDs)
	if err != nil {
		t.Fatalf("LoadDocProductsByDocs failed on RowWalker: %v", err)
	}
	if eng.walkCalls != 1 {
		t.Fatalf("walkCalls = %d, want 1 (no per-doc fallback on RowWalker)", eng.walkCalls)
	}
	if eng.searchCalls != 0 {
		t.Fatalf("searchCalls = %d, want 0", eng.searchCalls)
	}
	count := 0
	seen := make(map[string]int, nDocs*compiledPerDoc)
	for _, ps := range got {
		for _, p := range ps {
			count++
			seen[p.ID]++
		}
	}
	if count != nDocs*compiledPerDoc || len(seen) != nDocs*compiledPerDoc {
		t.Fatalf("recovered %d products (%d unique), want %d", count, len(seen), nDocs*compiledPerDoc)
	}
}

// TestLoadDocProductsExistsFilterSkipsSourceChunksOnFallbackEngine verifies
// that even on non-RowWalker engines, LoadDocProducts sends exists:compile_kwd
// so thousands of ordinary source chunks do not count toward the result window.
func TestLoadDocProductsExistsFilterSkipsSourceChunksOnFallbackEngine(t *testing.T) {
	const (
		docID         = "doc-mixed"
		compiledCount = 4500
		sourceCount   = 6000 // 10,500 total > MAX_RESULT_WINDOW if unfiltered
	)
	chunks := make([]map[string]interface{}, 0, compiledCount+sourceCount)
	for i := 0; i < compiledCount; i++ {
		chunks = append(chunks, map[string]interface{}{
			"id":                  fmt.Sprintf("c_%d", i),
			"doc_id":              docID,
			"compile_kwd":         "structure",
			"available_int":       0,
			"content_with_weight": fmt.Sprintf(`{"name":"e%d"}`, i),
		})
	}
	for i := 0; i < sourceCount; i++ {
		chunks = append(chunks, map[string]interface{}{
			"id":                  fmt.Sprintf("s_%d", i),
			"doc_id":              docID,
			"available_int":       1,
			"content_with_weight": "source chunk",
		})
	}

	eng := &fakeEngine{searchChunks: chunks, windowed: true}
	r := engineReader{eng: eng}
	got, err := r.LoadDocProducts(context.Background(), "tenant", "kb", docID)
	if err != nil {
		t.Fatalf("LoadDocProducts must stay within window via exists:compile_kwd: %v", err)
	}
	if eng.lastSearchReq == nil || eng.lastSearchReq.Filter["exists"] != "compile_kwd" {
		t.Fatalf("LoadDocProducts must send exists:compile_kwd, got Filter=%#v", eng.lastSearchReq)
	}
	if len(got) != compiledCount {
		t.Fatalf("recovered products = %d, want %d", len(got), compiledCount)
	}
}
