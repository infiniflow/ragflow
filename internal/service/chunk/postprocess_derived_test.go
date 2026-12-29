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
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/service"
)

// TestUpdateChunk_UsesSharedDerivedFunc verifies that when the shared
// post-process seam is injected, UpdateChunk delegates derived-field
// computation (tokens + vector + extractor output) to it and writes the result
// atomically — instead of the hand-written tokenize/embed path.
func TestUpdateChunk_UsesSharedDerivedFunc(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)

	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-a", "kb-1")

	engine := &updateChunkTestEngine{
		existingChunk: map[string]interface{}{
			"doc_id":              "doc-a",
			"content_with_weight": "existing content",
		},
	}

	called := false
	svc := &ChunkService{
		docEngine: engine,
		kbDAO:     dao.NewKnowledgebaseDAO(),
		postProcessDerivedFunc: func(_ context.Context, _ *entity.Document, _ *entity.Knowledgebase, _ string, _ map[string]interface{}, _ map[string]interface{}) error {
			called = true
			return nil
		},
	}

	err := svc.UpdateChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.UpdateChunkRequest{
		DatasetID: "kb-1", DocumentID: "doc-a", ChunkID: "chunk-1",
		Content: strPtr("new content"),
	})
	if err != nil {
		t.Fatalf("UpdateChunk: %v", err)
	}
	if !called {
		t.Fatal("shared derived func was not called")
	}
	if len(engine.updateCalls) != 1 {
		t.Fatalf("update calls = %d, want 1", len(engine.updateCalls))
	}
}

// TestUpdateChunk_SharedDerivedFuncError_NoWrite verifies a failure in the
// shared derived stage aborts before the engine write (no partial state).
func TestUpdateChunk_SharedDerivedFuncError_NoWrite(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)

	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-a", "kb-1")

	engine := &updateChunkTestEngine{
		existingChunk: map[string]interface{}{
			"doc_id": "doc-a", "content_with_weight": "existing",
		},
	}
	want := context.DeadlineExceeded
	svc := &ChunkService{
		docEngine: engine,
		kbDAO:     dao.NewKnowledgebaseDAO(),
		postProcessDerivedFunc: func(context.Context, *entity.Document, *entity.Knowledgebase, string, map[string]interface{}, map[string]interface{}) error {
			return want
		},
	}

	err := svc.UpdateChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.UpdateChunkRequest{
		DatasetID: "kb-1", DocumentID: "doc-a", ChunkID: "chunk-1",
		Content: strPtr("new"),
	})
	if err == nil {
		t.Fatal("expected error from shared derived func")
	}
	if len(engine.updateCalls) != 0 {
		t.Fatalf("update calls = %d, want 0 on derived error", len(engine.updateCalls))
	}
}

// TestDeriveFieldsFromDSL_ContentEditReDerivesKeywords verifies that editing
// only the content does NOT feed the stale stored keywords/questions into the
// extractor: the extractor must be free to re-derive them from the new body.
func TestDeriveFieldsFromDSL_ContentEditReDerivesKeywords(t *testing.T) {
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

	var source string
	var extractorSawKeywords []string
	var tokenizerSawKeywords []string
	svc := &ChunkService{
		loadPipelineDSLFunc: func(context.Context, bool, string, *string, *string) ([]byte, error) {
			return json.Marshal(canvas.DSL)
		},
		postChunkFactoryFunc: func(name string, _ map[string]any) (runtime.Component, error) {
			return &recordingComponent{name: name, seen: &[]string{}, invoke: func(in map[string]any) (map[string]any, error) {
				chunks := chunkMapsFromInputs(t, in)
				if name == "Tokenizer" {
					tokenizerSawKeywords, _ = chunks[0]["keywords"].([]string)
					chunks[0]["content_ltks"] = "TOK"
					chunks[0]["q_3_vec"] = []float64{1, 2, 3}
				}
				return map[string]any{"chunks": chunks}, nil
			}}, nil
		},
		postChunkDirectFunc: func(_ context.Context, req component.PostChunkDirectRequest) (map[string]any, error) {
			ck := req.Chunks[0]
			source = entity.SourceImageID(ck)
			extractorSawKeywords, _ = ck["keywords"].([]string)
			// Mirror the real Extractor skip check: only derive when absent.
			if _, exists := ck["keywords"]; !exists {
				ck["keywords"] = []string{"rederived-kw"}
				ck["important_kwd"] = []string{"rederived-kw"}
			}
			return map[string]any{"chunks": req.Chunks}, nil
		},
	}
	pipelineID := "canvas-1"
	kb := &entity.Knowledgebase{ID: "kb-1", TenantID: "tenant-1"}
	doc := &entity.Document{PipelineID: &pipelineID}
	d := map[string]interface{}{
		"content_with_weight": "new content only",
	}
	existing := map[string]interface{}{
		"important_kwd": []interface{}{"kept-keyword"},
		"question_kwd":  []interface{}{"kept-question"},
	}

	err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing)
	if err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if len(extractorSawKeywords) != 0 {
		t.Fatalf("Extractor saw stale keywords %q, want none so it can re-derive", extractorSawKeywords)
	}
	if len(tokenizerSawKeywords) != 1 || tokenizerSawKeywords[0] != "rederived-kw" {
		t.Fatalf("Tokenizer saw keywords %q, want ['rederived-kw']", tokenizerSawKeywords)
	}
	existing["extra"] = map[string]any{"source_image_id": "kb-figure"}
	d = map[string]any{"content_with_weight": "edited description"}
	if err := svc.deriveFieldsFromDSL(t.Context(), doc, kb, "English", d, existing); err != nil || source != "kb-figure" {
		t.Fatalf("edited description source=%q err=%v", source, err)
	}
}
