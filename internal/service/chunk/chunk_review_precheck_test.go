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

package chunk

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/service"
)

// dslNoTokenizer is a structurally valid pipeline whose reachable nodes stop at
// the chunker: there is no Tokenizer to derive a chunk's search fields. Manual
// add/edit must reject such a document synchronously rather than acknowledge a
// write the background derivation can never complete.
const dslNoTokenizer = `{
  "components": {
    "File": {"upstream": [], "downstream": ["Parser:p"], "obj": {"component_name": "File", "params": {}}},
    "Parser:p": {"upstream": ["File"], "downstream": ["GeneralChunker:c"], "obj": {"component_name": "Parser", "params": {}}},
    "GeneralChunker:c": {"upstream": ["Parser:p"], "downstream": [], "obj": {"component_name": "GeneralChunker", "params": {}}}
  }
}`

// reviewPrecheckSvc builds a service whose DSL loader returns the supplied DSL
// JSON, so precheck tests do not depend on a real registry or canvas row.
func reviewPrecheckSvc(t *testing.T, eng engine.DocEngine, dsl string) *ChunkService {
	t.Helper()
	svc := &ChunkService{
		docEngine:              eng,
		kbDAO:                  dao.NewKnowledgebaseDAO(),
		documentDAO:            dao.NewDocumentDAO(),
		postProcessDerivedFunc: noOpDerivedFunc(),
	}
	svc.loadPipelineDSLFunc = func(context.Context, bool, string, *string, *string) ([]byte, error) {
		return []byte(dsl), nil
	}
	svc.removeChunkImageFunc = func(string, string) error { return nil }
	return svc
}

// TestPrecheckAddChunkNoTokenizer pins review finding 1B for the add path: a
// document whose pipeline has no reachable Tokenizer must be rejected at the
// synchronous boundary with a coded error, because the background derivation
// would fail after the client already saw a "processing" acknowledgement.
func TestPrecheckAddChunkNoTokenizer(t *testing.T) {
	pushChunkTestDB(t, setupChunkTestDB(t))
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	svc := reviewPrecheckSvc(t, &addChunkTestEngine{}, dslNoTokenizer)
	err := svc.PrecheckAddChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.AddChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		Content:    "chunk body",
	})
	assertCodedError(t, err, common.CodeArgumentError, "Tokenizer")
}

// TestPrecheckUpdateChunkNoTokenizer is the same invariant for the edit path.
func TestPrecheckUpdateChunkNoTokenizer(t *testing.T) {
	pushChunkTestDB(t, setupChunkTestDB(t))
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	engine := &updateChunkTestEngine{existingChunk: map[string]interface{}{
		"doc_id":              "doc-1",
		"content_with_weight": "body",
	}}
	svc := reviewPrecheckSvc(t, engine, dslNoTokenizer)
	err := svc.PrecheckUpdateChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.UpdateChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		ChunkID:    "chunk-1",
	})
	assertCodedError(t, err, common.CodeArgumentError, "Tokenizer")
}

// TestPrecheckAddChunkUnloadableDSLRejected pins the concrete 1B instance:
// documents whose parser_id has no builtin template (e.g. knowledge_graph)
// fail DSL loading. The add path must reject that synchronously rather than
// acknowledging a write the background derivation will drop.
func TestPrecheckAddChunkUnloadableDSLRejected(t *testing.T) {
	pushChunkTestDB(t, setupChunkTestDB(t))
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	svc := reviewPrecheckSvc(t, &addChunkTestEngine{}, chainDSLWithExtractor)
	svc.loadPipelineDSLFunc = func(context.Context, bool, string, *string, *string) ([]byte, error) {
		return nil, errors.New("unknown builtin parser_id: knowledge_graph")
	}
	err := svc.PrecheckAddChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.AddChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		Content:    "chunk body",
	})
	assertCodedError(t, err, common.CodeArgumentError, "Tokenizer")
}

// TestPrecheckAcceptsDocumentWithTokenizer guards the happy path: a pipeline
// that does contain a reachable Tokenizer must still pass precheck. Without
// this, the new gate could reject every add/edit.
func TestPrecheckAcceptsDocumentWithTokenizer(t *testing.T) {
	pushChunkTestDB(t, setupChunkTestDB(t))
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	svc := reviewPrecheckSvc(t, &addChunkTestEngine{}, chainDSLWithExtractor)
	if err := svc.PrecheckAddChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.AddChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		Content:    "chunk body",
	}); err != nil {
		t.Fatalf("add precheck with a Tokenizer pipeline must pass, got %v", err)
	}
}

// TestDeriveFieldsClearsTokensOnEmptyLists pins review finding 2: when a user
// explicitly clears important_keywords/questions, the update must carry empty
// token columns, not the stale values restored from the pre-edit row. A target
// test who skips emitting *_tks for an empty joined string (as the production
// Tokenizer does) is used so the stale values would survive without the fix.
func TestDeriveFieldsClearsTokensOnEmptyLists(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	if err := db.AutoMigrate(&entity.UserCanvas{}); err != nil {
		t.Fatalf("migrate canvas: %v", err)
	}
	canvas := &entity.UserCanvas{DSL: dslFromJSON(t, chainDSLWithExtractor)}
	canvas.ID = "canvas-1"
	if err := db.Create(canvas).Error; err != nil {
		t.Fatalf("create canvas: %v", err)
	}

	svc := &ChunkService{
		loadPipelineDSLFunc: func(context.Context, bool, string, *string, *string) ([]byte, error) {
			return json.Marshal(canvas.DSL)
		},
		postChunkFactoryFunc: func(name string, _ map[string]any) (runtime.Component, error) {
			return &recordingComponent{name: name, seen: &[]string{}, invoke: func(in map[string]any) (map[string]any, error) {
				chunks := chunkMapsFromInputs(t, in)
				if name == "Tokenizer" {
					// Mirror the production Tokenizer: it skips question_tks and
					// important_tks when the joined input string is empty, so it
					// emits no token column for a cleared list.
					chunks[0]["content_ltks"] = "TOK"
					chunks[0]["q_3_vec"] = []float64{1, 2, 3}
				}
				return map[string]any{"chunks": chunks}, nil
			}}, nil
		},
		postChunkDirectFunc: func(_ context.Context, req component.PostChunkDirectRequest) (map[string]any, error) {
			return map[string]any{"chunks": req.Chunks}, nil
		},
	}
	pipelineID := "canvas-1"
	kb := &entity.Knowledgebase{ID: "kb-1", TenantID: "tenant-1"}
	doc := &entity.Document{PipelineID: &pipelineID}
	d := map[string]interface{}{
		"content_with_weight": "new content",
		"important_kwd":       []interface{}{},
		"question_kwd":        []interface{}{},
	}
	existing := map[string]interface{}{
		"important_kwd": []interface{}{"stale-keyword"},
		"question_kwd":  []interface{}{"stale-question"},
		"important_tks": "stale keyword tokens",
		"question_tks":  "stale question tokens",
	}

	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if got, _ := d["important_tks"].(string); got != "" {
		t.Fatalf("important_tks = %q, want empty after clearing important_keywords", got)
	}
	if got, _ := d["question_tks"].(string); got != "" {
		t.Fatalf("question_tks = %q, want empty after clearing questions", got)
	}
}
