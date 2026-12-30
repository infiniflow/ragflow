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

package esoscommon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/engine/types"
)

func TestBuildChunkGroupQueryDialects(t *testing.T) {
	cases := []struct {
		name             string
		scriptedFieldKey string
		otherFieldKey    string
		req              types.ChunkGroupRequest
		wantScripted     []string
		wantDefKeys      []string
	}{
		{
			name:             "elasticsearch scalar only omits runtime_mappings",
			scriptedFieldKey: "runtime_mappings",
			otherFieldKey:    "derived",
			req: types.ChunkGroupRequest{
				Fields:       []string{"compile_kwd", "type_kwd"},
				ScalarFields: []string{"compile_kwd", "type_kwd"},
			},
		},
		{
			name:             "opensearch scalar only omits derived",
			scriptedFieldKey: "derived",
			otherFieldKey:    "runtime_mappings",
			req: types.ChunkGroupRequest{
				Fields:       []string{"compile_kwd", "type_kwd"},
				ScalarFields: []string{"compile_kwd", "type_kwd"},
			},
		},
		{
			name:             "opensearch mixed list and non-empty content uses derived",
			scriptedFieldKey: "derived",
			otherFieldKey:    "runtime_mappings",
			req: types.ChunkGroupRequest{
				Fields:                 []string{"topic_kwd", "source_doc_ids"},
				ScalarFields:           []string{"topic_kwd"},
				RequireNonEmptyContent: true,
			},
			wantScripted: []string{"source_doc_ids"},
			wantDefKeys:  []string{"ragflow_group_value_1", ChunkGroupHasContent},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body, composite, scripted := BuildChunkGroupQuery(tc.req, map[string]any{"match_all": map[string]any{}}, tc.scriptedFieldKey)
			if _, ok := body[tc.otherFieldKey]; ok {
				t.Fatalf("unexpected %s key in body: %#v", tc.otherFieldKey, body[tc.otherFieldKey])
			}
			if !reflect.DeepEqual(scripted, tc.wantScripted) {
				t.Fatalf("scripted = %v, want %v", scripted, tc.wantScripted)
			}
			if len(tc.wantDefKeys) == 0 {
				if _, ok := body[tc.scriptedFieldKey]; ok {
					t.Fatalf("unexpected %s definitions: %#v", tc.scriptedFieldKey, body[tc.scriptedFieldKey])
				}
			} else {
				defs, ok := body[tc.scriptedFieldKey].(map[string]any)
				if !ok {
					t.Fatalf("missing %s definitions in body", tc.scriptedFieldKey)
				}
				for _, k := range tc.wantDefKeys {
					if defs[k] == nil {
						t.Fatalf("missing %s[%s] in %#v", tc.scriptedFieldKey, k, defs)
					}
				}
			}
			sources, _ := composite["sources"].([]map[string]any)
			if len(sources) != len(tc.req.Fields) {
				t.Fatalf("sources len = %d, want %d", len(sources), len(tc.req.Fields))
			}
		})
	}
}

func TestGroupChunksDetectsStalledCursor(t *testing.T) {
	buckets := make([]map[string]any, ChunkGroupPageSize)
	for i := range ChunkGroupPageSize {
		buckets[i] = map[string]any{"key": map[string]any{"topic_kwd": fmt.Sprintf("t-%d", i)}, "doc_count": 1}
	}
	payload, _ := json.Marshal(map[string]any{
		"timed_out": false,
		"aggregations": map[string]any{
			ChunkGroupAggregation: map[string]any{
				"after_key": map[string]any{"topic_kwd": "stuck"},
				"buckets":   buckets,
			},
		},
	})

	err := GroupChunks(t.Context(), GroupChunksConfig{
		EngineLabel:      "testengine",
		ScriptedFieldKey: "derived",
		BuildQuery: func(map[string]any, []string) map[string]any {
			return map[string]any{"match_all": map[string]any{}}
		},
		PerformSearch: func(context.Context, string, []byte) (int, string, io.ReadCloser, error) {
			return http.StatusOK, "200 OK", io.NopCloser(strings.NewReader(string(payload))), nil
		},
	}, types.ChunkGroupRequest{
		IndexName:    "ragflow_t",
		DatasetID:    "kb-1",
		Fields:       []string{"topic_kwd"},
		ScalarFields: []string{"topic_kwd"},
	}, func(types.ChunkGroup) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "did not advance") {
		t.Fatalf("err = %v, want stalled cursor error", err)
	}
}
