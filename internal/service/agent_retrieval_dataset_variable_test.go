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

//go:build !desktop

package service

import (
	"context"
	"regexp"
	"slices"
	"testing"

	agenttool "ragflow/internal/agent/tool"
	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/service/nlp"
)

// oneChunkPerDataset is a document engine that returns one chunk, whose text is
// the dataset ID, for every dataset it is asked to search.
type oneChunkPerDataset struct{ fakeChatDocEngine }

func (oneChunkPerDataset) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	result := &types.SearchResult{Total: int64(len(req.KbIDs))}
	for _, id := range req.KbIDs {
		result.Chunks = append(result.Chunks, map[string]any{
			"id": "chunk-" + id, "kb_id": id, "doc_id": "doc-" + id, "docnm_kwd": id, "content_with_weight": id,
		})
	}
	return result, nil
}

func (oneChunkPerDataset) GetChunkIDs(chunks []map[string]any) []string {
	ids := make([]string, 0, len(chunks))
	for _, chunk := range chunks {
		ids = append(ids, chunk["id"].(string))
	}
	return ids
}

func (oneChunkPerDataset) GetFields(chunks []map[string]any, _ []string) map[string]map[string]any {
	fields := make(map[string]map[string]any, len(chunks))
	for _, chunk := range chunks {
		fields[chunk["id"].(string)] = chunk
	}
	return fields
}

var chunkText = regexp.MustCompile(`"content":\s*"([^"]+)"`)

// TestRunAgent_RetrievalDatasetVariables runs saved workflows whose Retrieval
// node selects its datasets through variables. Datasets named like the variables
// exist, and must not be searched in their place.
func TestRunAgent_RetrievalDatasetVariables(t *testing.T) {
	if err := nlp.InitQueryBuilder(""); err != nil {
		t.Fatalf("initialize query builder: %v", err)
	}
	pushServiceDB(t, setupServiceTestDB(t))
	valid := string(entity.StatusValid)
	for id, name := range map[string]string{
		"kb-north": "North", "kb-south": "South",
		"kb-env": "env.archive", "kb-sys": "SYS.Query", "kb-item": "item",
	} {
		if err := dao.DB.Create(&entity.Knowledgebase{
			ID: id, Name: name, TenantID: "tenant-1", CreatedBy: "user-1", EmbdID: "model@Builtin",
			Permission: string(entity.TenantPermissionTeam), Status: &valid,
		}).Error; err != nil {
			t.Fatalf("create dataset %s: %v", id, err)
		}
		insertTestDoc(t, "doc-"+id, id, 0, 1)
	}
	previous := agenttool.GetRetrievalService()
	agenttool.SetRetrievalService(agenttool.NewNLPRetrievalAdapterFromDeps(
		oneChunkPerDataset{}, dao.NewDocumentDAO(), agenttool.RetrievalModelConstructors{
			Embedding: func(context.Context, *entity.Knowledgebase) (*modelModule.EmbeddingModel, error) { return nil, nil },
		}, nil,
	))
	t.Cleanup(func() { agenttool.SetRetrievalService(previous) })

	node := func(name string, params map[string]any, parent string, upstream, downstream []any) map[string]any {
		return map[string]any{
			"obj":      map[string]any{"component_name": name, "params": params},
			"upstream": upstream, "downstream": downstream, "parent_id": parent,
		}
	}
	retrieval := func(selected []any) map[string]any {
		return map[string]any{
			"retrieval_from": "dataset", "dataset_ids": selected, "query": "vacation policy", "similarity_threshold": 0,
		}
	}
	single := func(selected ...any) map[string]any {
		return map[string]any{
			"begin":     node("Begin", map[string]any{}, "", nil, []any{"retrieval"}),
			"retrieval": node("Retrieval", retrieval(selected), "", []any{"begin"}, []any{"message"}),
			"message":   node("Message", map[string]any{"text": "{retrieval@chunks}"}, "", []any{"retrieval"}, nil),
		}
	}
	iteration := map[string]any{
		"begin": node("Begin", map[string]any{}, "", nil, []any{"loop"}),
		"loop": node("Parallel", map[string]any{
			"items_ref": "env.list", "outputs": map[string]any{"found": map[string]any{"ref": "retrieval@chunks"}},
		}, "", []any{"begin"}, []any{"message"}),
		"start":     node("IterationItem", map[string]any{}, "loop", []any{"loop"}, []any{"retrieval"}),
		"retrieval": node("Retrieval", retrieval([]any{"item"}), "loop", []any{"start"}, nil),
		"message":   node("Message", map[string]any{"text": "{loop@found}"}, "", []any{"loop"}, nil),
	}

	for _, tc := range []struct {
		name       string
		components map[string]any
		want       []string
	}{
		{"dataset ID", single("kb-north"), []string{"kb-north"}},
		{"environment variable", single("env.archive"), []string{"kb-south"}},
		{"environment list", single("env.list"), []string{"kb-north", "kb-south"}},
		{"run input", single("sys.query"), []string{"kb-north"}},
		{"dataset ID and variables", single("kb-south", "env.list", "env.archive"), []string{"kb-north", "kb-south"}},
		{"iteration item", iteration, []string{"kb-north", "kb-south"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			canvasID := "canvas-" + tc.name
			makeCanvasWithDSL(t, canvasID, "user-1", "tenant-1", "version-"+tc.name, map[string]any{
				"globals":    map[string]any{"env.archive": "kb-south", "env.list": []any{"kb-north", "kb-south"}},
				"components": tc.components,
				"path":       []any{"begin"},
			})
			// Whoever runs the canvas types a dataset name as the query.
			events, err := NewAgentService().RunAgent(
				WithAgentSessionID(serviceTestContext(t, "user-1", "tenant-1"), "session-"+tc.name),
				canvasID, "session-"+tc.name, "", "North", nil)
			if err != nil {
				t.Fatalf("RunAgent: %v", err)
			}
			messages, _, errs, _, _ := drainAgentEvents(t, events)
			if len(errs) != 0 || len(messages) != 1 {
				t.Fatalf("messages = %+v, errors = %+v", messages, errs)
			}
			var got []string
			for _, id := range chunkText.FindAllStringSubmatch(messages[0].Content, -1) {
				got = append(got, id[1])
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("searched datasets = %v, want %v; message = %s", got, tc.want, messages[0].Content)
			}
		})
	}
}
