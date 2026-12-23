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

package infinity

import (
	"context"
	"reflect"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/engine/types"

	infinity "github.com/infiniflow/infinity-go-sdk"
)

func TestGroupChunksInfinity(t *testing.T) {
	ctx, eng := newTestEngine(t)
	index, dataset := "ragflow_group_test_"+common.GenerateUUID(), "kb"
	db, release, err := eng.client.checkoutDatabase(ctx, "TestGroupChunksInfinity")
	if err != nil {
		t.Fatal(err)
	}
	table, err := db.CreateTable(buildChunkTableName(index, dataset), infinity.TableSchema{
		{Name: "doc_id", DataType: "varchar"},
		{Name: "available_int", DataType: "integer", Default: 1},
		{Name: "topic_kwd", DataType: "varchar", Default: ""},
		{Name: "compile_kwd", DataType: "varchar", Default: ""},
		{Name: "content", DataType: "varchar", Default: ""},
		{Name: "compilation_template_ids", DataType: "json", Default: "[]"},
	}, infinity.ConflictTypeError)
	if err != nil {
		release()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := eng.DropChunkStore(cleanupCtx, index, dataset); err != nil {
			t.Error(err)
		}
	})
	_, err = table.Insert([]map[string]any{
		{"doc_id": "doc-1", "topic_kwd": "shared", "compile_kwd": "graph", "compilation_template_ids": `["","z","a"]`},
		{"doc_id": "doc-1", "topic_kwd": "shared", "compile_kwd": "graph", "compilation_template_ids": `["","z","a"]`},
		{"doc_id": "doc-1", "topic_kwd": "plain", "content": "body"},
		{"doc_id": "doc-1", "topic_kwd": "hidden", "compile_kwd": "graph", "available_int": 0},
		{"doc_id": "doc-2", "topic_kwd": "shared", "compile_kwd": "graph", "compilation_template_ids": `["","z","a"]`},
	})
	release()
	if err != nil {
		t.Fatal(err)
	}

	var groups []types.ChunkGroup
	err = eng.GroupChunks(ctx, types.ChunkGroupRequest{
		IndexName: index, DatasetID: dataset, Filter: map[string]any{"doc_id": "doc-1", "available_int": 1},
		Fields: []string{"topic_kwd", "compilation_template_ids"}, RequireAnyField: []string{"compile_kwd", "compilation_template_kind_kwd"},
	}, func(group types.ChunkGroup) error {
		groups = append(groups, group)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Count != 2 || groups[0].Fields["topic_kwd"] != "shared" {
		t.Fatalf("groups = %#v, want only the two compiled rows of doc-1", groups)
	}
	if got := groups[0].Fields["compilation_template_ids"]; !reflect.DeepEqual(got, []any{"", "z", "a"}) {
		t.Fatalf("template IDs = %#v, want original source order", got)
	}

	groups = nil
	err = eng.GroupChunks(ctx, types.ChunkGroupRequest{
		IndexName: index, DatasetID: dataset, Fields: []string{"source_doc_ids"},
		Filter: map[string]any{"doc_id": "doc-1"},
	}, func(group types.ChunkGroup) error {
		groups = append(groups, group)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Count != 4 || len(groups[0].Fields) != 0 {
		t.Fatalf("groups for missing field = %#v, want one group for all four rows", groups)
	}

	groups = nil
	err = eng.GroupChunks(ctx, types.ChunkGroupRequest{
		IndexName: index, DatasetID: dataset, Fields: []string{"topic_kwd"},
		RequireNonEmptyContent: true,
	}, func(group types.ChunkGroup) error {
		groups = append(groups, group)
		return nil
	})
	if err != nil || len(groups) != 1 || groups[0].Count != 1 || groups[0].Fields["topic_kwd"] != "plain" {
		t.Fatalf("groups with non-empty content = %#v, err = %v", groups, err)
	}
}
