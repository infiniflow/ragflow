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
	if _, ok := body["runtime_mappings"]; ok || len(scriptedFields) != 0 {
		t.Fatalf("scalar grouping added runtime fields: %v", body["runtime_mappings"])
	}
	want := []map[string]any{
		{"compile_kwd": map[string]any{"terms": map[string]any{"field": "compile_kwd", "missing_bucket": true}}},
		{"type_kwd": map[string]any{"terms": map[string]any{"field": "type_kwd", "missing_bucket": true}}},
	}
	if !reflect.DeepEqual(composite["sources"], want) {
		t.Fatalf("composite sources = %#v, want %#v", composite["sources"], want)
	}
}

func TestChunkGroupQueryScriptsOnlyWholeListsInMixedRequest(t *testing.T) {
	body, composite, scriptedFields := chunkGroupQuery(types.ChunkGroupRequest{
		Fields:       []string{"topic_kwd", "source_doc_ids"},
		ScalarFields: []string{"topic_kwd"},
	}, nil)
	if !reflect.DeepEqual(scriptedFields, []string{"source_doc_ids"}) {
		t.Fatalf("scripted fields = %v, want only source_doc_ids", scriptedFields)
	}
	mappings, ok := body["runtime_mappings"].(map[string]any)
	if !ok || len(mappings) != 1 || mappings["ragflow_group_value_1"] == nil {
		t.Fatalf("runtime mappings = %#v, want only the list mapping", body["runtime_mappings"])
	}
	want := []map[string]any{
		{"topic_kwd": map[string]any{"terms": map[string]any{"field": "topic_kwd", "missing_bucket": true}}},
		{"source_doc_ids": map[string]any{"terms": map[string]any{"field": "ragflow_group_value_1", "missing_bucket": true}}},
	}
	if !reflect.DeepEqual(composite["sources"], want) {
		t.Fatalf("composite sources = %#v, want %#v", composite["sources"], want)
	}
}
