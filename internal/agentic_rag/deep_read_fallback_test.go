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

package agentic_rag

import (
	"context"
	"errors"
	"testing"

	"ragflow/internal/agent/runtime"
)

// deepReadFixture is one document, out of reading order on purpose so the
// ordering assertion means something.
func deepReadFixture() []map[string]interface{} {
	return []map[string]interface{}{
		{"id": "c2", "content_with_weight": "second", "doc_id": "d1", "docnm_kwd": "doc", "kb_id": "kb1", "chunk_order_int": 2},
		{"id": "c1", "content_with_weight": "first", "doc_id": "d1", "docnm_kwd": "doc", "kb_id": "kb1", "chunk_order_int": 1},
	}
}

// TestFetchScopedUsesMetadataFilterWithoutRegexp pins that scoped deep reads
// query by doc_id/id metadata alone and never run a regexp over
// content_with_weight, which silently drops chunks exceeding an engine's
// keyword ignore_above ceiling (e.g. 10 000 chars on ES).
func TestFetchScopedUsesMetadataFilterWithoutRegexp(t *testing.T) {
	fe := &grepFakeEngine{
		// Simulate an engine whose regexp index omits oversized chunks (empty
		// regexpChunks) or rejects regexp queries altogether: fetchScoped must
		// never call SearchByRegexp, so neither can affect deep-read recall.
		searchByRegexpErr: errors.New(`regexp pushdown must not be called for scoped deep reads`),
		searchChunks:      deepReadFixture(),
	}
	adapter := NewGrepAdapter(fe)

	got, err := adapter.fetchScoped(context.Background(), runtime.GrepRequest{
		DatasetIDs: []string{"kb1"},
		DocScope:   []string{"d1"},
	}, []string{"id", "content_with_weight", "doc_id", "docnm_kwd", "kb_id", "chunk_order_int"}, true)
	if err != nil {
		t.Fatalf("fetchScoped: %v", err)
	}
	if fe.lastRegexpReq != nil {
		t.Fatalf("SearchByRegexp was called (%+v); scoped deep read must use metadata filter only", fe.lastRegexpReq)
	}
	if fe.searchCalls != 1 {
		t.Errorf("Search called %d times, want 1", fe.searchCalls)
	}
	if len(got) != 2 || got[0].ID != "c1" || got[1].ID != "c2" {
		t.Fatalf("chunks = %v, want [c1 c2] in reading order", chunkIDs(got))
	}
	if fe.lastReq == nil || fe.lastReq.Filter["doc_id"] == nil {
		t.Errorf("metadata filter request lost the doc scope: %+v", fe.lastReq)
	}
}

// TestListByDocIDsUsesMetadataFilterWithoutRegexp pins that ListByDocIDs shares
// the same metadata-filter path as fetchScoped, keeping chunks beyond
// ignore_above readable and excluding graph payloads.
func TestListByDocIDsUsesMetadataFilterWithoutRegexp(t *testing.T) {
	fe := &grepFakeEngine{
		searchByRegexpErr: errors.New(`regexp pushdown must not be called for ListByDocIDs`),
		searchChunks: append(deepReadFixture(), map[string]interface{}{
			"id": "g1", "content_with_weight": `{"head":"A","tail":"B","type":"relation"}`,
			"doc_id": "d1", "docnm_kwd": "doc", "kb_id": "kb1", "chunk_order_int": 0,
		}),
	}
	adapter := NewGrepAdapter(fe)

	got, err := adapter.ListByDocIDs(context.Background(), runtime.GrepRequest{
		DatasetIDs: []string{"kb1"},
		DocScope:   []string{"d1"},
	})
	if err != nil {
		t.Fatalf("ListByDocIDs: %v", err)
	}
	if fe.lastRegexpReq != nil {
		t.Fatalf("SearchByRegexp was called (%+v); ListByDocIDs must use metadata filter only", fe.lastRegexpReq)
	}
	if fe.searchCalls != 1 {
		t.Errorf("Search called %d times, want 1", fe.searchCalls)
	}
	if len(got) != 2 || got[0].ID != "c1" || got[1].ID != "c2" {
		t.Fatalf("chunks = %v, want [c1 c2] in reading order without graph chunk", chunkIDs(got))
	}
}

func chunkIDs(chunks []runtime.RetrievalChunk) []string {
	out := make([]string, 0, len(chunks))
	for _, c := range chunks {
		out = append(out, c.ID)
	}
	return out
}
