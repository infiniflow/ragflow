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
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component"

	"gorm.io/gorm"
)

// TestDeriveFieldsFromDSL_ExtractorGetsExplicitParams proves the Extractor node
// is executed via the explicit-param direct executor with TenantID/LLMID from
// the request — NOT via a CanvasState smuggled through ctx. A wrong
// implementation that still uses Component.Invoke would leave directCalls=0.
func TestDeriveFieldsFromDSL_ExtractorGetsExplicitParams(t *testing.T) {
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

	directCalls := 0
	var gotTenant, gotLLMID string
	var gotDB *gorm.DB
	svc := &ChunkService{
		loadPipelineDSLFunc: func(context.Context, bool, string, *string, *string) ([]byte, error) {
			return json.Marshal(canvas.DSL)
		},
		// tokenizer stays on the registry factory; stub it so no real embedder.
		postChunkFactoryFunc: func(name string, _ map[string]any) (runtime.Component, error) {
			return &recordingComponent{name: name, seen: &[]string{}, invoke: func(in map[string]any) (map[string]any, error) {
				chunks := chunkMapsFromInputs(t, in)
				chunks[0]["content_ltks"] = "TOK"
				return map[string]any{"chunks": chunks}, nil
			}}, nil
		},
		postChunkDirectFunc: func(_ context.Context, req component.PostChunkDirectRequest) (map[string]any, error) {
			directCalls++
			gotTenant = req.TenantID
			gotLLMID = req.LLMID
			gotDB = req.DB
			return map[string]any{"chunks": req.Chunks}, nil
		},
	}
	pipelineID := "canvas-1"
	kb := &entity.Knowledgebase{ID: "kb-1", TenantID: "tenant-explicit"}
	doc := &entity.Document{PipelineID: &pipelineID}
	d := map[string]interface{}{"content_with_weight": "new"}

	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, nil); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if directCalls != 1 {
		t.Fatalf("direct executor calls = %d, want 1 (Extractor must use explicit-param executor)", directCalls)
	}
	if gotTenant != "tenant-explicit" {
		t.Fatalf("extractor tenant = %q, want tenant-explicit (explicit param, not ctx)", gotTenant)
	}
	if gotLLMID != "" {
		t.Fatalf("extractor llmID = %q, want empty (DSL has no llm_id)", gotLLMID)
	}
	if gotDB == nil {
		t.Fatal("extractor did not receive the DB handle (would panic on real model resolution)")
	}
}
