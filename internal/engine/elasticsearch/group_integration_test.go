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

//go:build integration

package elasticsearch

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/engine/types"
)

func TestGroupChunksElasticsearch(t *testing.T) {
	if common.GetEnv(common.EnvESTest) != "1" {
		t.Skip("set ES_TEST=1 to run")
	}
	common.InitLogger("error", common.FileOutput{}, "group_chunks")
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	eng, err := NewEngine(ctx, getESTestConfig())
	if err != nil {
		t.Fatal(err)
	}
	index := "ragflow_group_test_" + common.GenerateUUID()
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := eng.DropChunkStore(cleanupCtx, index, "kb"); err != nil {
			t.Error(err)
		}
	})

	const duplicateCount = 10001
	const distinctCount = 501
	rows := make([]map[string]any, 0, duplicateCount+distinctCount+1)
	for i := range duplicateCount + distinctCount {
		topic := "shared"
		if i >= duplicateCount {
			topic = fmt.Sprintf("topic-%d", i)
		}
		rows = append(rows, map[string]any{
			"id": fmt.Sprintf("row-%d", i), "doc_id": "doc-1", "topic_kwd": topic, "compile_kwd": "graph",
			"compilation_template_ids": []string{"", "z", "a\n%0A"}, "source_doc_ids": []string{"doc-a", "doc-b"},
		})
	}
	rows = append(rows, map[string]any{"id": "legacy", "doc_id": "doc-1", "compilation_template_kind_kwd": "tree", "content_with_weight": ""})
	rows = append(rows, map[string]any{"id": "source", "doc_id": "doc-1", "topic_kwd": "plain", "content_with_weight": "body"})
	if _, err := eng.InsertChunksNoRefresh(ctx, rows, index, "kb", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.InsertChunksNoRefresh(ctx, []map[string]any{
		{"id": "other", "doc_id": "doc-1", "topic_kwd": "shared", "source_doc_ids": []string{"other-tenant-doc"}},
	}, index, "other-kb", ""); err != nil {
		t.Fatal(err)
	}
	refresh, err := eng.client.Indices.Refresh(eng.client.Indices.Refresh.WithContext(ctx), eng.client.Indices.Refresh.WithIndex(index))
	if err != nil {
		t.Fatal(err)
	}
	refresh.Body.Close()
	if refresh.IsError() {
		t.Fatalf("refresh index: %s", refresh.Status())
	}

	groups := make(map[string]types.ChunkGroup)
	err = eng.GroupChunks(ctx, types.ChunkGroupRequest{
		IndexName: index, DatasetID: "kb", Filter: map[string]any{"doc_id": "doc-1"},
		Fields:          []string{"topic_kwd", "compilation_template_ids"},
		ScalarFields:    []string{"topic_kwd"},
		RequireAnyField: []string{"compile_kwd", "compilation_template_kind_kwd"},
	}, func(group types.ChunkGroup) error {
		groups[common.FirstEngineString(group.Fields["topic_kwd"])] = group
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != distinctCount+2 || groups["shared"].Count != duplicateCount || groups[""].Count != 1 {
		t.Fatalf("group count=%d, shared=%+v, missing=%+v", len(groups), groups["shared"], groups[""])
	}
	if got := groups["shared"].Fields["compilation_template_ids"]; !reflect.DeepEqual(got, []any{"", "z", "a\n%0A"}) {
		t.Fatalf("template IDs = %#v, want original source order and escaping", got)
	}

	sources := make(map[string]bool)
	err = eng.GroupChunks(ctx, types.ChunkGroupRequest{
		IndexName: index, DatasetID: "kb", Fields: []string{"source_doc_ids"}, GroupByMember: true,
	}, func(group types.ChunkGroup) error {
		if id := common.FirstEngineString(group.Fields["source_doc_ids"]); id != "" {
			sources[id] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sources, map[string]bool{"doc-a": true, "doc-b": true}) {
		t.Fatalf("source IDs = %#v", sources)
	}

	clear(groups)
	err = eng.GroupChunks(ctx, types.ChunkGroupRequest{
		IndexName: index, DatasetID: "kb", Fields: []string{"topic_kwd"}, ScalarFields: []string{"topic_kwd"},
		RequireNonEmptyContent: true,
	}, func(group types.ChunkGroup) error {
		groups[common.FirstEngineString(group.Fields["topic_kwd"])] = group
		return nil
	})
	if err != nil || len(groups) != 1 || groups["plain"].Count != 1 {
		t.Fatalf("groups with non-empty content = %#v, err = %v", groups, err)
	}
}
