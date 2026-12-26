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

package knowledge_compile

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/engine/types"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/service/nav"
)

// walkWindowEngine models the Elasticsearch read contract used by the reader
// and writer: Search pages with from/size and rejects a window overflow unless
// the request carries a sort (which turns the deep request into a search_after
// walk whose skip phase re-reads the prefix in 1,000-row batches); Walk streams
// the matching rows through a scroll cursor without an offset or a sort.
type walkWindowEngine struct {
	*fakeEngine
	rows      []map[string]interface{}
	walkBatch int
	walkPages int
	requests  int
	updated   map[string]map[string]interface{}
}

func newWalkWindowEngine(engineType string, rows []map[string]interface{}) *walkWindowEngine {
	return &walkWindowEngine{
		fakeEngine: &fakeEngine{engineType: engineType},
		rows:       rows,
		walkBatch:  1000,
	}
}

func (e *walkWindowEngine) filteredRows(filter map[string]interface{}) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(e.rows))
	for _, row := range e.rows {
		if walkRowMatchesFilter(row, filter) {
			out = append(out, row)
		}
	}
	return out
}

func (e *walkWindowEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.searchCalls++
	e.lastSearchReq = req
	e.searchReqs = append(e.searchReqs, req)
	rows := e.filteredRows(req.Filter)
	offset := req.Offset
	if offset < 0 {
		offset = 0
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 30
	}
	sorted := req.OrderBy != nil && len(req.OrderBy.Fields) > 0
	if offset+limit > common.MAX_RESULT_WINDOW {
		if !sorted {
			return nil, fmt.Errorf("result window is too large, from + size must be less than or equal to: [%d]", common.MAX_RESULT_WINDOW)
		}
		// The deep sorted path starts a fresh cursor and walks its offset in
		// batches of SearchAfterBatchSize before taking the page.
		e.requests += (offset+common.SearchAfterBatchSize-1)/common.SearchAfterBatchSize + 1
	} else {
		e.requests++
	}
	if offset > len(rows) {
		offset = len(rows)
	}
	end := min(offset+limit, len(rows))
	page := make([]map[string]interface{}, end-offset)
	copy(page, rows[offset:end])
	return &types.SearchResult{Chunks: page, Total: int64(len(rows))}, nil
}

func (e *walkWindowEngine) Walk(_ context.Context, req *types.SearchRequest, visit func([]map[string]interface{}) error) error {
	batch := e.walkBatch
	if batch <= 0 {
		batch = 1000
	}
	rows := e.filteredRows(req.Filter)
	for start := 0; start < len(rows); start += batch {
		end := min(start+batch, len(rows))
		e.walkPages++
		e.requests++
		page := make([]map[string]interface{}, end-start)
		copy(page, rows[start:end])
		if err := visit(page); err != nil {
			return err
		}
	}
	return nil
}

func (e *walkWindowEngine) UpdateChunks(_ context.Context, condition, values map[string]interface{}, _, _ string) error {
	if e.updated == nil {
		e.updated = map[string]map[string]interface{}{}
	}
	if id, _ := condition["id"].(string); id != "" {
		e.updated[id] = values
	}
	return nil
}

func (e *walkWindowEngine) GetChunk(_ context.Context, _, id string, _ []string) (interface{}, error) {
	for _, row := range e.rows {
		if row["id"] == id {
			return row, nil
		}
	}
	return nil, nil
}

func walkRowMatchesFilter(row map[string]interface{}, filter map[string]interface{}) bool {
	for field, want := range filter {
		if field == "exists" {
			name, _ := want.(string)
			if _, ok := row[name]; !ok {
				return false
			}
			continue
		}
		if !walkFieldMatches(row[field], want) {
			return false
		}
	}
	return true
}

func walkFieldMatches(actual, want interface{}) bool {
	switch values := want.(type) {
	case []string:
		for _, value := range values {
			if walkValueContains(actual, value) {
				return true
			}
		}
		return false
	case []interface{}:
		for _, value := range values {
			if walkValueContains(actual, value) {
				return true
			}
		}
		return false
	default:
		return walkValueContains(actual, want)
	}
}

func walkValueContains(actual, want interface{}) bool {
	switch values := actual.(type) {
	case []string:
		for _, value := range values {
			if walkScalarMatches(value, want) {
				return true
			}
		}
		return false
	case []interface{}:
		for _, value := range values {
			if walkScalarMatches(value, want) {
				return true
			}
		}
		return false
	default:
		return walkScalarMatches(actual, want)
	}
}

func walkScalarMatches(actual, want interface{}) bool {
	if actual == nil || want == nil {
		return actual == want
	}
	if a, ok := actual.(string); ok {
		if w, ok := want.(string); ok {
			return a == w
		}
	}
	return fmt.Sprint(actual) == fmt.Sprint(want)
}

// structureDocumentRows builds a completed structure document whose compiled
// rows exceed index.max_result_window.
func structureDocumentRows(docID string, n int) []map[string]interface{} {
	rows := make([]map[string]interface{}, 0, n)
	for i := 0; i < n; i++ {
		rows = append(rows, map[string]interface{}{
			"id":                            fmt.Sprintf("structure-%05d", i),
			"doc_id":                        docID,
			"kb_id":                         "kb-1",
			"available_int":                 0,
			"scope_kwd":                     "doc",
			"compile_kwd":                   "graph",
			"type_kwd":                      "entity",
			"knowledge_graph_kwd":           "entity",
			"name_kwd":                      fmt.Sprintf("entity %05d", i),
			"entity_type_kwd":               "component",
			"content_with_weight":           fmt.Sprintf(`{"name":"Entity %05d","type":"component","description":"description %05d"}`, i, i),
			"source_doc_ids":                []string{docID},
			"source_chunk_ids":              []string{fmt.Sprintf("chunk-%05d", i)},
			"compilation_template_ids":      []string{"tpl-1"},
			"compilation_template_kind_kwd": "knowledge_graph",
		})
	}
	return rows
}

// TestCompletedStructureDocumentPastResultWindowThroughReaderAndConsumer
// drives a completed structure document with more than 10,000 compiled rows
// through the real engineReader and Consumer.processBatch path. The reader must
// read the full set through the cursor instead of failing at from=10000.
func TestCompletedStructureDocumentPastResultWindowThroughReaderAndConsumer(t *testing.T) {
	const total = common.MAX_RESULT_WINDOW + 1234
	const docID = "doc-structure-large"
	eng := newWalkWindowEngine("elasticsearch", structureDocumentRows(docID, total))

	previousNav := nav.GetNavService()
	nav.SetNavService(&recordingNavService{})
	t.Cleanup(func() { nav.SetNavService(previousNav) })

	fw := &fakeWriter{}
	consumer := NewConsumer(NewFakeScheduler(),
		WithReader(engineReader{eng: eng}),
		WithWriter(fw),
		withWikiContributionStore(&memoryWikiContributionStore{items: map[string]wikiDocumentContribution{}}),
		WithDeduperFactory(func(context.Context, string) (Deduper, error) { return NewNoopDeduper(), nil }),
	)
	err := consumer.processBatch(context.Background(), "tenant-1", "kb-1", "",
		[]BacklogEntry{{DocID: docID, EventType: string(EventTypeCompleted), Variants: []string{"structure"}}},
		[]string{kccommon.TaskTypeGraph})
	if err != nil {
		t.Fatalf("processBatch on a %d-product structure document: %v", total, err)
	}
	if len(fw.buckets) != total {
		t.Fatalf("structure buckets = %d, want %d (document products were truncated or the merge was aborted)", len(fw.buckets), total)
	}
	wantFar := fmt.Sprintf("Entity %05d", total-1)
	foundFar := false
	for _, bucket := range fw.buckets {
		if strings.EqualFold(bucket.Name, wantFar) {
			foundFar = true
			break
		}
	}
	if !foundFar {
		t.Fatalf("far entity %q missing from merged buckets", wantFar)
	}
	if eng.walkPages == 0 {
		t.Fatal("the window-safe reader never used the engine row walk")
	}
}

func structureMergeScanRows(n int) ([]map[string]interface{}, string) {
	const targetOffsetFromEnd = 500
	rows := make([]map[string]interface{}, 0, n)
	targetID := "stale-target"
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("Filler %05d", i)
		row := map[string]interface{}{
			"id":                            fmt.Sprintf("old-%05d", i),
			"kb_id":                         "kb-1",
			"scope_kwd":                     "dataset",
			"compile_kwd":                   "graph",
			"compilation_template_ids":      []string{"tpl-1"},
			"compilation_template_kind_kwd": "knowledge_graph",
			"type_kwd":                      "entity",
			"knowledge_graph_kwd":           "entity",
			"name_kwd":                      strings.ToLower(name),
			"entity_type_kwd":               "other",
			"content_with_weight":           fmt.Sprintf(`{"name":%q,"type":"other","description":"filler"}`, name),
			"source_doc_ids":                []string{"filler-doc"},
			"source_chunk_ids":              []string{"filler-chunk"},
		}
		if i == n-targetOffsetFromEnd {
			row["id"] = targetID
			row["name_kwd"] = "target entity"
			row["entity_type_kwd"] = "component"
			row["content_with_weight"] = `{"name":"Target Entity","type":"component","description":"existing"}`
			row["source_doc_ids"] = []string{"existing-doc"}
			row["source_chunk_ids"] = []string{"existing-chunk"}
		}
		rows = append(rows, row)
	}
	return rows, targetID
}

func runStructureMergeScan(t *testing.T, n int) (*walkWindowEngine, []StructureBucket, string) {
	t.Helper()
	rows, staleID := structureMergeScanRows(n)
	eng := newWalkWindowEngine("elasticsearch", rows)
	buckets := []StructureBucket{{
		Name: "Target Entity", Type: "component", Description: "incoming description",
		CompileKwd: "graph", TemplateID: "tpl-1", TemplateKind: "knowledge_graph",
		SourceDocIDs: []string{"new-doc"}, SourceChunkIDs: []string{"new-chunk"},
	}}
	if err := (engineWriter{eng: eng}).WriteMergedStructure(context.Background(), "tenant-1", "kb-1", buckets); err != nil {
		t.Fatalf("WriteMergedStructure(%d rows): %v", n, err)
	}
	return eng, buckets, staleID
}

// TestWriteMergedStructureWalkScanCompletenessAndRequestGrowth checks both the
// completeness of the existing-row scan past the result window and that the
// request count follows the number of pages instead of re-reading the prefix
// for each deep page.
func TestWriteMergedStructureWalkScanCompletenessAndRequestGrowth(t *testing.T) {
	const smallRows = common.MAX_RESULT_WINDOW + 2000
	const largeRows = 2*common.MAX_RESULT_WINDOW + 4000

	smallEng, smallBuckets, staleID := runStructureMergeScan(t, smallRows)
	largeEng, largeBuckets, _ := runStructureMergeScan(t, largeRows)
	assertScanRequestGrowth(t, "WriteMergedStructure", smallEng, smallRows, largeEng, largeRows)

	for _, tc := range []struct {
		name    string
		buckets []StructureBucket
		eng     *walkWindowEngine
	}{
		{"small", smallBuckets, smallEng},
		{"large", largeBuckets, largeEng},
	} {
		if got := tc.buckets[0].SourceDocIDs; !containsString(got, "existing-doc") || !containsString(got, "new-doc") {
			t.Fatalf("%s: bucket source docs = %v, want union of existing and incoming docs", tc.name, got)
		}
		if got := tc.buckets[0].SourceChunkIDs; !containsString(got, "existing-chunk") || !containsString(got, "new-chunk") {
			t.Fatalf("%s: bucket source chunks = %v, want union of existing and incoming chunks", tc.name, got)
		}
		foundEntity := false
		for _, row := range tc.eng.insertedChunks {
			if row["type_kwd"] != "entity" || row["name_kwd"] != "target entity" {
				continue
			}
			foundEntity = true
			if docs := firstStringSlice(row["source_doc_ids"]); !containsString(docs, "existing-doc") || !containsString(docs, "new-doc") {
				t.Fatalf("%s: inserted entity source docs = %v, want union of existing and incoming docs", tc.name, docs)
			}
		}
		if !foundEntity {
			t.Fatalf("%s: merged target entity row was not inserted", tc.name)
		}
		foundStaleDelete := false
		for _, cond := range tc.eng.deleteConds {
			if ids, ok := cond["id"].([]string); ok && containsString(ids, staleID) {
				foundStaleDelete = true
			}
		}
		if !foundStaleDelete {
			t.Fatalf("%s: stale structure row %q was not deleted", tc.name, staleID)
		}
	}
}

func ghostScanRows(n int) ([]map[string]interface{}, string) {
	ghostIndex := n - 300
	ghostID := fmt.Sprintf("ghost-row-%05d", ghostIndex)
	rows := make([]map[string]interface{}, 0, n)
	for i := 0; i < n; i++ {
		sources := []string{"kept-doc"}
		if i == ghostIndex {
			sources = []string{"gone-doc"}
		}
		rows = append(rows, map[string]interface{}{
			"id":                  fmt.Sprintf("ghost-row-%05d", i),
			"kb_id":               "kb-1",
			"scope_kwd":           "dataset",
			"compile_kwd":         "graph",
			"type_kwd":            "entity",
			"knowledge_graph_kwd": "entity",
			"source_doc_ids":      sources,
		})
	}
	return rows, ghostID
}

func runGhostScan(t *testing.T, n int) (*walkWindowEngine, string) {
	t.Helper()
	rows, ghostID := ghostScanRows(n)
	eng := newWalkWindowEngine("elasticsearch", rows)
	if err := (engineWriter{eng: eng}).DeleteStructureForDocs(context.Background(), "tenant-1", "kb-1", []string{"gone-doc"}); err != nil {
		t.Fatalf("DeleteStructureForDocs(%d rows): %v", n, err)
	}
	return eng, ghostID
}

// TestDeleteStructureForDocsWalkScanCompletenessAndRequestGrowth covers the
// ghost scan past the result window: the ghost row must be found and removed,
// and the scan must walk the matching rows once.
func TestDeleteStructureForDocsWalkScanCompletenessAndRequestGrowth(t *testing.T) {
	const smallRows = common.MAX_RESULT_WINDOW + 2000
	const largeRows = 2*common.MAX_RESULT_WINDOW + 4000

	smallEng, smallGhost := runGhostScan(t, smallRows)
	largeEng, largeGhost := runGhostScan(t, largeRows)
	assertScanRequestGrowth(t, "DeleteStructureForDocs", smallEng, smallRows, largeEng, largeRows)

	for _, tc := range []struct {
		name  string
		eng   *walkWindowEngine
		ghost string
	}{
		{"small", smallEng, smallGhost},
		{"large", largeEng, largeGhost},
	} {
		found := false
		for _, cond := range tc.eng.deleteConds {
			if ids, ok := cond["id"].([]string); ok {
				for _, id := range ids {
					if id == tc.ghost {
						found = true
					}
				}
			}
		}
		if !found {
			t.Fatalf("%s: ghost row %q past the result window was not deleted", tc.name, tc.ghost)
		}
	}
}

func stripScanRows(n int) ([]map[string]interface{}, string) {
	survivorIndex := n - 200
	survivorID := fmt.Sprintf("strip-row-%05d", survivorIndex)
	rows := make([]map[string]interface{}, 0, n)
	for i := 0; i < n; i++ {
		sources := []string{"gone-doc"}
		if i == survivorIndex {
			sources = []string{"gone-doc", "kept-doc"}
		}
		rows = append(rows, map[string]interface{}{
			"id":             fmt.Sprintf("strip-row-%05d", i),
			"kb_id":          "kb-1",
			"available_int":  1,
			"scope_kwd":      "dataset",
			"compile_kwd":    "graph",
			"type_kwd":       "entity",
			"source_doc_ids": sources,
		})
	}
	return rows, survivorID
}

func runStripScan(t *testing.T, n int) (*walkWindowEngine, string) {
	t.Helper()
	rows, survivorID := stripScanRows(n)
	eng := newWalkWindowEngine("elasticsearch", rows)
	if err := (engineWriter{eng: eng}).StripMergedSources(context.Background(), "tenant-1", "kb-1", []string{"gone-doc"}); err != nil {
		t.Fatalf("StripMergedSources(%d rows): %v", n, err)
	}
	return eng, survivorID
}

// TestStripMergedSourcesWalkScanCompletenessAndRequestGrowth covers the
// source-stripping scan past the result window: every matched row has to be
// rewritten or deleted, and the scan must walk the matching rows once.
func TestStripMergedSourcesWalkScanCompletenessAndRequestGrowth(t *testing.T) {
	const smallRows = common.MAX_RESULT_WINDOW + 2000
	const largeRows = 2*common.MAX_RESULT_WINDOW + 4000

	smallEng, _ := runStripScan(t, smallRows)
	largeEng, _ := runStripScan(t, largeRows)
	assertScanRequestGrowth(t, "StripMergedSources", smallEng, smallRows, largeEng, largeRows)

	for _, tc := range []struct {
		name string
		eng  *walkWindowEngine
		rows int
	}{{"small", smallEng, smallRows}, {"large", largeEng, largeRows}} {
		_, survivorID := stripScanRows(tc.rows)
		values, ok := tc.eng.updated[survivorID]
		if !ok {
			t.Fatalf("%s: survivor row %q past the result window was not rewritten", tc.name, survivorID)
		}
		if kept := kccommon.MetaStringSlice(values, "source_doc_ids"); len(kept) != 1 || kept[0] != "kept-doc" {
			t.Fatalf("%s: survivor source docs = %v, want [kept-doc]", tc.name, kept)
		}
		deleteIDs := map[string]bool{}
		for _, cond := range tc.eng.deleteConds {
			if ids, ok := cond["id"].([]string); ok {
				for _, id := range ids {
					deleteIDs[id] = true
				}
			}
		}
		if len(deleteIDs) != tc.rows-1 {
			t.Fatalf("%s: deleted ids = %d, want %d", tc.name, len(deleteIDs), tc.rows-1)
		}
		if deleteIDs[survivorID] {
			t.Fatalf("%s: survivor row %q was deleted", tc.name, survivorID)
		}
		farID := fmt.Sprintf("strip-row-%05d", tc.rows-1)
		if !deleteIDs[farID] {
			t.Fatalf("%s: far row %q past the result window was not deleted", tc.name, farID)
		}
	}
}

func assertScanRequestGrowth(t *testing.T, label string, small *walkWindowEngine, smallRows int, large *walkWindowEngine, largeRows int) {
	t.Helper()
	smallPages := (smallRows + small.walkBatch - 1) / small.walkBatch
	largePages := (largeRows + large.walkBatch - 1) / large.walkBatch
	if small.requests > smallPages+2 {
		t.Fatalf("%s: %d engine requests for %d rows (%d walk pages), want at most %d: the scan is re-reading its prefix", label, small.requests, smallRows, smallPages, smallPages+2)
	}
	if large.requests > largePages+2 {
		t.Fatalf("%s: %d engine requests for %d rows (%d walk pages), want at most %d: the scan is re-reading its prefix", label, large.requests, largeRows, largePages, largePages+2)
	}
	if large.requests <= small.requests {
		t.Fatalf("%s: requests did not grow with the row set: small=%d large=%d", label, small.requests, large.requests)
	}
	if large.requests > 2*small.requests+4 {
		t.Fatalf("%s: request growth is superlinear: small=%d large=%d", label, small.requests, large.requests)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
