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
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service"
)

// TestAddChunkUsesSharedDerivation pins finding #4: adding a chunk must derive
// its fields through the SAME path an edit uses (postProcessDerivedFunc), not a
// separate hand-written tokenize/embed block. A spy seam proves AddChunk routes
// through it and that the derived columns it writes reach the inserted row.
func TestAddChunkUsesSharedDerivation(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	engine := &addChunkTestEngine{}
	called := false
	svc := &ChunkService{
		docEngine:   engine,
		kbDAO:       dao.NewKnowledgebaseDAO(),
		documentDAO: dao.NewDocumentDAO(),
		getKnowledgebaseByIDFunc: func(id string) (*entity.Knowledgebase, error) {
			lang := "English"
			return &entity.Knowledgebase{ID: id, TenantID: "tenant-1", EmbdID: "embed-1", Language: &lang}, nil
		},
		incrementChunkStatsFunc: func(string, string, int64, int64, float64) error { return nil },
		postProcessDerivedFunc: func(_ context.Context, _ *entity.Document, _ *entity.Knowledgebase, _ string, d, existing map[string]interface{}) error {
			called = true
			// Existing must be empty for a brand-new chunk.
			if len(existing) != 0 {
				t.Fatalf("derived existing = %v, want empty for a new chunk", existing)
			}
			d["content_ltks"] = "derived_tokens"
			d[common.VectorColumnName(2)] = []float64{0.1, 0.2}
			return nil
		},
	}

	if _, err := svc.AddChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.AddChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		Content:    "chunk body",
	}); err != nil {
		t.Fatalf("AddChunk: %v", err)
	}
	if !called {
		t.Fatal("AddChunk did not use the shared derivation path")
	}
	if len(engine.insertedChunks) != 1 {
		t.Fatalf("inserted chunks = %d, want 1", len(engine.insertedChunks))
	}
	inserted := engine.insertedChunks[0]
	if inserted["content_ltks"] != "derived_tokens" {
		t.Fatalf("content_ltks = %v, want the shared derived value", inserted["content_ltks"])
	}
	if _, ok := inserted[common.VectorColumnName(2)]; !ok {
		t.Fatalf("inserted row missing derived vector: %#v", inserted)
	}
}

// TestAddChunkDerivationFailure_NoWrite pins that a derivation failure aborts
// the add before any row reaches the engine — the same atomicity the edit path
// guarantees.
func TestAddChunkDerivationFailure_NoWrite(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	engine := &addChunkTestEngine{}
	svc := &ChunkService{
		docEngine:   engine,
		kbDAO:       dao.NewKnowledgebaseDAO(),
		documentDAO: dao.NewDocumentDAO(),
		getKnowledgebaseByIDFunc: func(id string) (*entity.Knowledgebase, error) {
			lang := "English"
			return &entity.Knowledgebase{ID: id, TenantID: "tenant-1", EmbdID: "embed-1", Language: &lang}, nil
		},
		postProcessDerivedFunc: func(context.Context, *entity.Document, *entity.Knowledgebase, string, map[string]interface{}, map[string]interface{}) error {
			return context.DeadlineExceeded
		},
	}

	if _, err := svc.AddChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.AddChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		Content:    "chunk body",
	}); err == nil {
		t.Fatal("AddChunk must fail when derivation fails")
	}
	if len(engine.insertedChunks) != 0 {
		t.Fatalf("inserted chunks = %d, want 0 on derivation failure", len(engine.insertedChunks))
	}
}

// TestAddChunkWithdrawsChunkWhenEmbeddingSwitched pins the interleaving an
// embedding switch is allowed to win: the switch only refuses a dataset that
// already has chunks, so a chunk whose vector is still being derived is not
// counted yet. When the switch commits inside that window, the add must not
// keep a vector of the previous model in the store nor count the chunk.
func TestAddChunkWithdrawsChunkWhenEmbeddingSwitched(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	engine := &addChunkTestEngine{}
	svc := &ChunkService{
		docEngine:   engine,
		kbDAO:       dao.NewKnowledgebaseDAO(),
		documentDAO: dao.NewDocumentDAO(),
		getKnowledgebaseByIDFunc: func(id string) (*entity.Knowledgebase, error) {
			lang := "English"
			return &entity.Knowledgebase{ID: id, TenantID: "tenant-1", EmbdID: "embedding-model", Language: &lang}, nil
		},
		postProcessDerivedFunc: func(_ context.Context, _ *entity.Document, _ *entity.Knowledgebase, _ string, d, _ map[string]interface{}) error {
			d[common.VectorColumnName(2)] = []float64{0.1, 0.2}
			// The switch commits while this add sits between derivation and
			// insert: the dataset is still empty, so its guard lets it through.
			if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").
				Update("embd_id", "embedding-model-b").Error; err != nil {
				t.Fatalf("simulate the embedding switch: %v", err)
			}
			return nil
		},
	}

	if _, err := svc.AddChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.AddChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		Content:    "chunk body",
	}); err == nil {
		t.Fatal("AddChunk must fail when the dataset switched its embedding model mid-add")
	}

	if len(engine.insertedChunks) != 1 {
		t.Fatalf("inserted chunks = %d, want the one insert this add performed", len(engine.insertedChunks))
	}
	if engine.deleteChunksCalls != 1 {
		t.Fatalf("delete calls = %d, want the written chunk withdrawn", engine.deleteChunksCalls)
	}
	ids, ok := engine.deleteChunksCondition["id"].([]interface{})
	if !ok || len(ids) != 1 {
		t.Fatalf("withdrawal condition = %#v, want the inserted chunk id", engine.deleteChunksCondition)
	}
	if engine.deleteChunksCondition["doc_id"] != "doc-1" {
		t.Fatalf("withdrawal doc_id = %v, want doc-1", engine.deleteChunksCondition["doc_id"])
	}

	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").First(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.ChunkNum != 0 {
		t.Fatalf("dataset chunk_num = %d, want 0: the withdrawn chunk must not be counted", kb.ChunkNum)
	}
	if kb.EmbdID != "embedding-model-b" {
		t.Fatalf("dataset embd_id = %s, want the switch to stand", kb.EmbdID)
	}
	var doc entity.Document
	if err := dao.DB.Where("id = ?", "doc-1").First(&doc).Error; err != nil {
		t.Fatalf("reload document: %v", err)
	}
	if doc.ChunkNum != 7 {
		t.Fatalf("document chunk_num = %d, want the seeded 7 unchanged", doc.ChunkNum)
	}
}
