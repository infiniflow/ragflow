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
	"fmt"
	"io"
	"net/http"
	"reflect"
	"testing"

	"ragflow/internal/engine/types"
)

func TestChunkGroupQueryUsesNativeBucketsForScalarFields(t *testing.T) {
	fields := []string{"compile_kwd", "type_kwd"}
	body, composite, scriptedFields := chunkGroupQuery(types.ChunkGroupRequest{
		Fields:       fields,
		ScalarFields: fields,
	}, nil)
	if _, ok := body["derived"]; ok || len(scriptedFields) != 0 {
		t.Fatalf("scalar grouping added derived fields: %v", body["derived"])
	}
	if _, ok := body["runtime_mappings"]; ok {
		t.Fatalf("OpenSearch query must not use Elasticsearch runtime_mappings")
	}
	want := []map[string]any{
		{"compile_kwd": map[string]any{"terms": map[string]any{"field": "compile_kwd", "missing_bucket": true}}},
		{"type_kwd": map[string]any{"terms": map[string]any{"field": "type_kwd", "missing_bucket": true}}},
	}
	if !reflect.DeepEqual(composite["sources"], want) {
		t.Fatalf("composite sources = %#v, want %#v", composite["sources"], want)
	}
}

func TestChunkGroupQueryUsesDerivedFieldsForWholeListsAndNonEmptyContent(t *testing.T) {
	body, composite, scriptedFields := chunkGroupQuery(types.ChunkGroupRequest{
		Fields:                 []string{"topic_kwd", "source_doc_ids"},
		ScalarFields:           []string{"topic_kwd"},
		RequireNonEmptyContent: true,
	}, nil)
	if !reflect.DeepEqual(scriptedFields, []string{"source_doc_ids"}) {
		t.Fatalf("scripted fields = %v, want only source_doc_ids", scriptedFields)
	}
	if _, ok := body["runtime_mappings"]; ok {
		t.Fatalf("OpenSearch query must use derived, not runtime_mappings")
	}
	derived, ok := body["derived"].(map[string]any)
	if !ok || derived["ragflow_group_value_1"] == nil || derived[chunkGroupHasContent] == nil {
		t.Fatalf("derived fields = %#v, want ragflow_group_value_1 and %s", body["derived"], chunkGroupHasContent)
	}
	want := []map[string]any{
		{"topic_kwd": map[string]any{"terms": map[string]any{"field": "topic_kwd", "missing_bucket": true}}},
		{"source_doc_ids": map[string]any{"terms": map[string]any{"field": "ragflow_group_value_1", "missing_bucket": true}}},
	}
	if !reflect.DeepEqual(composite["sources"], want) {
		t.Fatalf("composite sources = %#v, want %#v", composite["sources"], want)
	}
}

func TestGroupChunksPaginatesAndDecodesCompositeBuckets(t *testing.T) {
	page1Buckets := make([]map[string]any, 0, chunkGroupPageSize)
	for i := range chunkGroupPageSize {
		page1Buckets = append(page1Buckets, map[string]any{
			"key": map[string]any{
				"topic_kwd":      fmt.Sprintf("topic-%d", i),
				"source_doc_ids": "lsdoc-a\nsa%0A%250A\n",
			},
			"doc_count": 2,
		})
	}
	page1Payload, _ := json.Marshal(map[string]any{
		"timed_out": false,
		"aggregations": map[string]any{
			chunkGroupAggregation: map[string]any{
				"after_key": map[string]any{"topic_kwd": "topic-499", "source_doc_ids": "lsdoc-a\nsa%0A%250A\n"},
				"buckets":   page1Buckets,
			},
		},
	})
	page2Payload, _ := json.Marshal(map[string]any{
		"timed_out": false,
		"aggregations": map[string]any{
			chunkGroupAggregation: map[string]any{
				"buckets": []map[string]any{
					{
						"key":       map[string]any{"topic_kwd": "topic-last", "source_doc_ids": "ssingle"},
						"doc_count": 5,
					},
				},
			},
		},
	})

	calls := 0
	var secondAfter map[string]any
	eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/ragflow_t/_search" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.URL.Query().Get("allow_partial_search_results") != "false" {
			t.Errorf("allow_partial_search_results = %q, want false", r.URL.Query().Get("allow_partial_search_results"))
		}
		var reqBody map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &reqBody)
		calls++
		if calls == 1 {
			return searchErrorResponse(200, string(page1Payload)), nil
		}
		aggs := reqBody["aggs"].(map[string]any)
		comp := aggs[chunkGroupAggregation].(map[string]any)["composite"].(map[string]any)
		secondAfter, _ = comp["after"].(map[string]any)
		return searchErrorResponse(200, string(page2Payload)), nil
	})

	var visited []types.ChunkGroup
	err := eng.GroupChunks(t.Context(), types.ChunkGroupRequest{
		IndexName:    "ragflow_t",
		DatasetID:    "kb-1",
		Fields:       []string{"topic_kwd", "source_doc_ids"},
		ScalarFields: []string{"topic_kwd"},
	}, func(g types.ChunkGroup) error {
		visited = append(visited, g)
		return nil
	})
	if err != nil {
		t.Fatalf("GroupChunks: %v", err)
	}
	if calls != 2 || len(visited) != chunkGroupPageSize+1 {
		t.Fatalf("calls=%d visited=%d, want 2 and %d", calls, len(visited), chunkGroupPageSize+1)
	}
	if secondAfter["topic_kwd"] != "topic-499" {
		t.Fatalf("second page after_key = %#v, want topic-499", secondAfter)
	}
	if got := visited[0].Fields["source_doc_ids"]; !reflect.DeepEqual(got, []any{"doc-a", "a\n%0A"}) {
		t.Fatalf("decoded list = %#v, want [doc-a a\\n%%0A]", got)
	}
	if got := visited[len(visited)-1].Fields["source_doc_ids"]; got != "single" || visited[len(visited)-1].Count != 5 {
		t.Fatalf("last group = %+v, want source_doc_ids=single count=5", visited[len(visited)-1])
	}
}

func TestGroupChunksMissingIndexReturnsNil(t *testing.T) {
	eng := newSearchErrorEngine(t, func(*http.Request) (*http.Response, error) {
		return searchErrorResponse(404, `{"error":{"type":"index_not_found_exception","reason":"no such index"}}`), nil
	})
	called := false
	err := eng.GroupChunks(t.Context(), types.ChunkGroupRequest{
		IndexName:    "ragflow_missing",
		DatasetID:    "kb-1",
		Fields:       []string{"topic_kwd"},
		ScalarFields: []string{"topic_kwd"},
	}, func(types.ChunkGroup) error {
		called = true
		return nil
	})
	if err != nil || called {
		t.Fatalf("GroupChunks(missing) err=%v called=%t, want nil/false", err, called)
	}
}

func TestGroupChunksDegradesToUnsupportedWhenDerivedRejected(t *testing.T) {
	eng := newSearchErrorEngine(t, func(*http.Request) (*http.Response, error) {
		return searchErrorResponse(400, `{"error":{"type":"parsing_exception","reason":"Unknown key for a START_OBJECT in [derived]."}}`), nil
	})
	err := eng.GroupChunks(t.Context(), types.ChunkGroupRequest{
		IndexName: "ragflow_t",
		DatasetID: "kb-1",
		Fields:    []string{"source_doc_ids"},
	}, func(types.ChunkGroup) error { return nil })
	if !errors.Is(err, types.ErrChunkGroupingUnsupported) {
		t.Fatalf("err = %v, want ErrChunkGroupingUnsupported", err)
	}
}

func TestGroupChunksDetectsStalledCursor(t *testing.T) {
	buckets := make([]map[string]any, chunkGroupPageSize)
	for i := range chunkGroupPageSize {
		buckets[i] = map[string]any{"key": map[string]any{"topic_kwd": fmt.Sprintf("t-%d", i)}, "doc_count": 1}
	}
	payload, _ := json.Marshal(map[string]any{
		"timed_out": false,
		"aggregations": map[string]any{
			chunkGroupAggregation: map[string]any{
				"after_key": map[string]any{"topic_kwd": "stuck"},
				"buckets":   buckets,
			},
		},
	})
	eng := newSearchErrorEngine(t, func(*http.Request) (*http.Response, error) {
		return searchErrorResponse(200, string(payload)), nil
	})
	err := eng.GroupChunks(t.Context(), types.ChunkGroupRequest{
		IndexName:    "ragflow_t",
		DatasetID:    "kb-1",
		Fields:       []string{"topic_kwd"},
		ScalarFields: []string{"topic_kwd"},
	}, func(types.ChunkGroup) error { return nil })
	if err == nil {
		t.Fatal("expected error when composite after_key does not advance")
	}
}
