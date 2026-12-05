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
	"errors"
	"fmt"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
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
// embedding switch is allowed to win: the switch commits inside the derivation
// window, before the add reserves the chunk count. The add must fail and write
// nothing to the engine, so no vector of the previous model is ever stored.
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

	// The count is reserved before the engine write and the reservation fails
	// once the switch changed embd_id, so nothing reaches the engine at all —
	// no insert to withdraw and no delete-by-query to race a refresh.
	if len(engine.insertedChunks) != 0 {
		t.Fatalf("inserted chunks = %d, want 0 when the count reservation loses to the switch", len(engine.insertedChunks))
	}
	if engine.noRefreshCalls != 0 {
		t.Fatalf("no-refresh insert calls = %d, want 0 when the switch won", engine.noRefreshCalls)
	}
	if engine.deleteChunksCalls != 0 {
		t.Fatalf("delete calls = %d, want 0: nothing was written, so there is nothing to withdraw", engine.deleteChunksCalls)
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

// TestAddChunkReleasesCountWhenInsertFails pins the atomicity of the reordered
// add: the count is reserved before the engine write, so a rejected insert must
// release it with a DB-only inverse. No engine delete is involved — that path
// raced Elasticsearch refresh and crossed process boundaries. The counting
// stubs are deliberately left out: the assertions below must read the real
// reservation and release written by commitAddedChunk/decrementChunkStats.
func TestAddChunkReleasesCountWhenInsertFails(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	engine := &addChunkTestEngine{insertErr: errors.New("engine rejected the write")}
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
			return nil
		},
	}

	if _, err := svc.AddChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.AddChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		Content:    "chunk body",
	}); err == nil {
		t.Fatal("AddChunk must fail when the engine insert fails")
	}

	if engine.deleteChunksCalls != 0 {
		t.Fatalf("delete calls = %d, want 0: a failed insert must not reach the engine delete path", engine.deleteChunksCalls)
	}

	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").First(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.ChunkNum != 0 {
		t.Fatalf("dataset chunk_num = %d, want 0: a rejected insert must release the reservation", kb.ChunkNum)
	}
	var doc entity.Document
	if err := dao.DB.Where("id = ?", "doc-1").First(&doc).Error; err != nil {
		t.Fatalf("reload document: %v", err)
	}
	if doc.ChunkNum != 7 {
		t.Fatalf("document chunk_num = %d, want the seeded 7 unchanged", doc.ChunkNum)
	}
}

// TestAddChunkKeepsCountWhenInsertOutcomeUnknown pins the ambiguous-write rule:
// a bulk request that reached the engine can be applied even when reading its
// response fails, and a no-refresh insert is invisible to a read, so the add
// cannot tell whether the row exists. The reservation must then stay in place:
// the dataset remains non-empty, which is what keeps an embedding switch from
// committing while a row with the old model's vector may be stored.
func TestAddChunkKeepsCountWhenInsertOutcomeUnknown(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	insertChunkTestUserTenant(t, "user-1", "tenant-1")
	insertChunkTestKB(t, "kb-1", "tenant-1")
	insertChunkTestDoc(t, "doc-1", "kb-1")

	// The engine stores the row and only then fails to read the response.
	engine := &addChunkTestEngine{
		insertErr: fmt.Errorf("failed to parse bulk response: %w: %w", types.ErrInsertOutcomeUnknown, errors.New("unexpected EOF")),
	}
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
			return nil
		},
	}

	if _, err := svc.AddChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.AddChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		Content:    "chunk body",
	}); err == nil {
		t.Fatal("AddChunk must report the ambiguous insert as an error")
	}
	if len(engine.insertedChunks) != 1 {
		t.Fatalf("inserted chunks = %d, want 1: the row may be stored", len(engine.insertedChunks))
	}

	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", "kb-1").First(&kb).Error; err != nil {
		t.Fatalf("reload dataset: %v", err)
	}
	if kb.ChunkNum != 1 {
		t.Fatalf("dataset chunk_num = %d, want 1: an ambiguous insert must keep its reservation", kb.ChunkNum)
	}
	var doc entity.Document
	if err := dao.DB.Where("id = ?", "doc-1").First(&doc).Error; err != nil {
		t.Fatalf("reload document: %v", err)
	}
	if doc.ChunkNum != 8 {
		t.Fatalf("document chunk_num = %d, want the seeded 7 plus the kept reservation", doc.ChunkNum)
	}

	// With the count held, the switch guard (chunk_num = 0) cannot commit.
	result := dao.DB.Model(&entity.Knowledgebase{}).
		Where("id = ? AND chunk_num = ?", "kb-1", 0).
		Update("embd_id", "embedding-model-b")
	if result.Error != nil {
		t.Fatalf("probe the switch guard: %v", result.Error)
	}
	if result.RowsAffected != 0 {
		t.Fatal("a switch must not commit while an ambiguous insert may have stored a row")
	}
}
