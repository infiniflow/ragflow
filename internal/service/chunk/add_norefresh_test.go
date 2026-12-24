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

// TestAddChunkUsesNoRefreshInsert pins the fix for the ES no_shard_available
// race: AddChunk now runs in a background task, so it must NOT use the plain
// InsertChunks (refresh=wait_for) that the synchronous API used. It must go
// through the engine's no-refresh inserter when available, the same contract
// ingestion uses, so the background write does not force an index refresh
// while the caller is polling the index for the new chunk.
func TestAddChunkUsesNoRefreshInsert(t *testing.T) {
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
		incrementChunkStatsFunc: func(string, string, int64, int64, float64) error { return nil },
		postProcessDerivedFunc: func(_ context.Context, _ *entity.Document, _ *entity.Knowledgebase, _ string, d, existing map[string]interface{}) error {
			d["content_ltks"] = "derived_tokens"
			d[common.VectorColumnName(2)] = []float64{0.1, 0.2}
			return nil
		},
	}
	_, err := svc.AddChunk(chunkTestContext(t, "user-1", "tenant-1"), &service.AddChunkRequest{
		DatasetID:  "kb-1",
		DocumentID: "doc-1",
		Content:    "background write must not refresh",
	})
	if err != nil {
		t.Fatalf("AddChunk: %v", err)
	}
	if engine.noRefreshCalls != 1 {
		t.Fatalf("InsertChunksNoRefresh calls = %d, want 1 (background add must avoid wait_for refresh)", engine.noRefreshCalls)
	}
	if len(engine.noRefreshChunks) != 1 {
		t.Fatalf("no-refresh wrote %d chunks, want 1", len(engine.noRefreshChunks))
	}
}

// TestInsertChunksForBackground_FallsBackWithoutNoRefresh is the adversarial
// companion: an engine that does not implement InsertChunksNoRefresh (e.g.
// Infinity, which has no forced refresh) must still be written through the
// plain inserter. The helper must not assume every engine supports the narrow
// interface.
func TestInsertChunksForBackground_FallsBackWithoutNoRefresh(t *testing.T) {
	eng := &plainInsertOnlyEngine{}
	chunks := []map[string]interface{}{{"id": "c1"}}
	if _, err := insertChunksForBackground(eng, context.Background(), chunks, "idx", "ds", "English"); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if eng.calls != 1 {
		t.Fatalf("plain InsertChunks calls = %d, want 1 (fallback path)", eng.calls)
	}
}

// plainInsertOnlyEngine deliberately implements only DocEngine's InsertChunks,
// not the narrow no-refresh interface.
type plainInsertOnlyEngine struct {
	parseTestDocEngine
	calls int
}

func (e *plainInsertOnlyEngine) InsertChunks(_ context.Context, _ []map[string]interface{}, _ string, _ string, _ string) ([]string, error) {
	e.calls++
	return nil, nil
}
