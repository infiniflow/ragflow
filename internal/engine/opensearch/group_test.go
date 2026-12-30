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

	"ragflow/internal/engine/internal/esoscommon"
	"ragflow/internal/engine/types"
)

func encodeCompositePage(afterKey map[string]any, buckets []map[string]any) string {
	agg := map[string]any{"buckets": buckets}
	if afterKey != nil {
		agg["after_key"] = afterKey
	}
	raw, _ := json.Marshal(map[string]any{
		"timed_out":    false,
		"aggregations": map[string]any{esoscommon.ChunkGroupAggregation: agg},
	})
	return string(raw)
}

func TestGroupChunksPaginatesAndUsesDerivedFields(t *testing.T) {
	page1Buckets := make([]map[string]any, 0, esoscommon.ChunkGroupPageSize)
	for i := range esoscommon.ChunkGroupPageSize {
		page1Buckets = append(page1Buckets, map[string]any{
			"key":       map[string]any{"topic_kwd": fmt.Sprintf("topic-%d", i), "source_doc_ids": "lsdoc-a\nsa%0A%250A\n"},
			"doc_count": 2,
		})
	}
	pages := []string{
		encodeCompositePage(map[string]any{"topic_kwd": "topic-499", "source_doc_ids": "lsdoc-a\nsa%0A%250A\n"}, page1Buckets),
		encodeCompositePage(nil, []map[string]any{{"key": map[string]any{"topic_kwd": "topic-last", "source_doc_ids": "ssingle"}, "doc_count": 5}}),
	}

	var requests []map[string]any
	eng := newSearchErrorEngine(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/ragflow_t/_search" || r.URL.Query().Get("allow_partial_search_results") != "false" {
			t.Errorf("unexpected search request %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		idx := len(requests)
		requests = append(requests, body)
		return searchErrorResponse(http.StatusOK, pages[idx]), nil
	})

	var visited []types.ChunkGroup
	err := eng.GroupChunks(t.Context(), types.ChunkGroupRequest{
		IndexName:              "ragflow_t",
		DatasetID:              "kb-1",
		Fields:                 []string{"topic_kwd", "source_doc_ids"},
		ScalarFields:           []string{"topic_kwd"},
		RequireNonEmptyContent: true,
	}, func(g types.ChunkGroup) error {
		visited = append(visited, g)
		return nil
	})
	if err != nil {
		t.Fatalf("GroupChunks: %v", err)
	}
	if len(requests) != 2 || len(visited) != esoscommon.ChunkGroupPageSize+1 {
		t.Fatalf("requests=%d visited=%d, want 2 and %d", len(requests), len(visited), esoscommon.ChunkGroupPageSize+1)
	}
	if _, hasDerived := requests[0]["derived"]; !hasDerived {
		t.Fatalf("first request missing derived fields: %#v", requests[0])
	}
	if _, hasRuntime := requests[0]["runtime_mappings"]; hasRuntime {
		t.Fatalf("OpenSearch must not send runtime_mappings: %#v", requests[0])
	}
	comp := requests[1]["aggs"].(map[string]any)[esoscommon.ChunkGroupAggregation].(map[string]any)["composite"].(map[string]any)
	if after, _ := comp["after"].(map[string]any); after["topic_kwd"] != "topic-499" {
		t.Fatalf("second page after_key = %#v, want topic-499", after)
	}
	if got := visited[0].Fields["source_doc_ids"]; !reflect.DeepEqual(got, []any{"doc-a", "a\n%0A"}) {
		t.Fatalf("decoded list = %#v, want [doc-a a\\n%%0A]", got)
	}
	if last := visited[len(visited)-1]; last.Fields["source_doc_ids"] != "single" || last.Count != 5 {
		t.Fatalf("last group = %+v, want source_doc_ids=single count=5", last)
	}
}

func TestGroupChunksMissingIndexReturnsNil(t *testing.T) {
	eng := newSearchErrorEngine(t, func(*http.Request) (*http.Response, error) {
		return searchErrorResponse(http.StatusNotFound, `{"error":{"type":"index_not_found_exception","reason":"no such index"}}`), nil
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

func TestGroupChunksDerivedErrorClassification(t *testing.T) {
	cases := []struct {
		name            string
		status          int
		body            string
		wantUnsupported bool
	}{
		{
			name:            "parsing_exception unknown key derived",
			status:          http.StatusBadRequest,
			body:            `{"error":{"type":"parsing_exception","reason":"Unknown key for a START_OBJECT in [derived]."}}`,
			wantUnsupported: true,
		},
		{
			name:            "x_content_parse_exception in root_cause",
			status:          http.StatusBadRequest,
			body:            `{"error":{"type":"search_phase_execution_exception","reason":"all shards failed","root_cause":[{"type":"x_content_parse_exception","reason":"unknown field [derived]"}]}}`,
			wantUnsupported: true,
		},
		{
			name:            "action_request_validation_exception disabled derived fields",
			status:          http.StatusBadRequest,
			body:            `{"error":{"type":"action_request_validation_exception","reason":"Validation Failed: derived fields are disabled"}}`,
			wantUnsupported: true,
		},
		{
			name:            "not implemented derived fields",
			status:          http.StatusNotImplemented,
			body:            `{"error":{"type":"unsupported_operation_exception","reason":"derived field not supported"}}`,
			wantUnsupported: true,
		},
		{
			name:            "unrelated 400 error does not degrade",
			status:          http.StatusBadRequest,
			body:            `{"error":{"type":"illegal_argument_exception","reason":"Fielddata is disabled on text fields"}}`,
			wantUnsupported: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := newSearchErrorEngine(t, func(*http.Request) (*http.Response, error) {
				return searchErrorResponse(tc.status, tc.body), nil
			})
			err := eng.GroupChunks(t.Context(), types.ChunkGroupRequest{
				IndexName: "ragflow_t",
				DatasetID: "kb-1",
				Fields:    []string{"source_doc_ids"},
			}, func(types.ChunkGroup) error { return nil })
			if err == nil {
				t.Fatal("expected error")
			}
			if got := errors.Is(err, types.ErrChunkGroupingUnsupported); got != tc.wantUnsupported {
				t.Fatalf("errors.Is(ErrChunkGroupingUnsupported) = %t (err=%v), want %t", got, err, tc.wantUnsupported)
			}
		})
	}
}
