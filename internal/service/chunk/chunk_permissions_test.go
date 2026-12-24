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
	"errors"
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/service"
)

func TestRetrievalTestChecksDatasetUsePermission(t *testing.T) {
	db := setupChunkTestDB(t)
	pushChunkTestDB(t, db)
	insertChunkTestKB(t, "kb-1", "owner")
	if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").
		Update("permission", string(entity.TenantPermissionMe)).Error; err != nil {
		t.Fatalf("set dataset private: %v", err)
	}
	ctx := chunkTestContext(t, "outsider", "owner", "owner")

	_, err := (&ChunkService{kbDAO: dao.NewKnowledgebaseDAO()}).RetrievalTest(ctx, &service.RetrievalTestRequest{
		Question: "query",
		Datasets: []string{"kb-1"},
	})
	if !permissionresponse.IsPermissionError(err) || !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("RetrievalTest() error = %v, want permission denial", err)
	}
}

func TestChunkManagementDatasetPermissions(t *testing.T) {
	for _, tt := range []struct {
		name       string
		userID     string
		permission entity.TenantPermission
		allowed    bool
	}{
		{"owner private", "owner", entity.TenantPermissionMe, true},
		{"member private", "member", entity.TenantPermissionMe, false},
		{"member team", "member", entity.TenantPermissionTeam, true},
		{"unrelated team", "other", entity.TenantPermissionTeam, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := setupChunkTestDB(t)
			pushChunkTestDB(t, db)
			insertChunkTestUserTenant(t, "member", "owner")
			insertChunkTestKB(t, "kb-1", "owner")
			insertChunkTestDoc(t, "doc-1", "kb-1")
			if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").
				Update("permission", string(tt.permission)).Error; err != nil {
				t.Fatalf("set KB permission: %v", err)
			}

			if err := testsupport.PrepareEnterprisePermissionFixture(db, "owner", "owner", "member"); err != nil {
				t.Fatalf("prepare permission fixture: %v", err)
			}
			if tt.name == "member team" {
				grantChunkDocumentReadWrite(t, db, "owner", "member", "doc-1")
			}
			ctx := permission.WithIdentity(t.Context(), tt.userID, "owner")
			for _, op := range []struct {
				name string
				run  func(*ChunkService) error
			}{
				{"get", func(s *ChunkService) error {
					s.docEngine = &getChunkTestEngine{chunk: map[string]interface{}{
						"id": "chunk-1", "doc_id": "doc-1", "content_with_weight": "body",
					}}
					_, err := s.Get(ctx, &service.GetChunkRequest{
						DatasetID: "kb-1", DocumentID: "doc-1", ChunkID: "chunk-1",
					})
					return err
				}},
				{"list", func(s *ChunkService) error {
					s.docEngine = &listChunksSearchEngine{}
					_, err := s.List(ctx, &service.ListChunksRequest{DatasetID: "kb-1", DocID: "doc-1"})
					return err
				}},
				{"switch", func(s *ChunkService) error {
					s.docEngine = &updateChunkTestEngine{}
					return s.SwitchChunks(ctx, "kb-1", "doc-1", 0, []string{"chunk-1"})
				}},
				{"update", func(s *ChunkService) error {
					s.docEngine = &updateChunkTestEngine{existingChunk: map[string]interface{}{
						"id": "chunk-1", "doc_id": "doc-1", "content_with_weight": "body",
					}}
					return s.UpdateChunk(ctx, &service.UpdateChunkRequest{
						DatasetID: "kb-1", DocumentID: "doc-1", ChunkID: "chunk-1",
					})
				}},
				{"remove", func(s *ChunkService) error {
					s.docEngine = &parseTestDocEngine{}
					_, err := s.RemoveChunks(ctx, &service.RemoveChunksRequest{DatasetID: "kb-1", DocID: "doc-1", DeleteAll: true})
					return err
				}},
				{"add", func(s *ChunkService) error {
					s.docEngine = &addChunkTestEngine{}
					s.getKnowledgebaseByIDFunc = func(id string) (*entity.Knowledgebase, error) {
						return &entity.Knowledgebase{ID: id, TenantID: "owner", EmbdID: "embedding"}, nil
					}
					s.numTokensFunc = func(text string) int { return len(text) }
					s.incrementChunkStatsFunc = func(string, string, int64, int64, float64) error { return nil }
					s.markWikiDirtyFunc = func(string, string, string, []string, int64) {}
					_, err := s.AddChunk(ctx, &service.AddChunkRequest{
						DatasetID: "kb-1", DocumentID: "doc-1", Content: "chunk body",
					})
					return err
				}},
			} {
				t.Run(op.name, func(t *testing.T) {
					svc := &ChunkService{
						kbDAO:             dao.NewKnowledgebaseDAO(),
						documentDAO:       dao.NewDocumentDAO(),
						markWikiDirtyFunc: func(string, string, string, []string, int64) {},
						// These cases test authorization only, not derivation.
						postProcessDerivedFunc: noOpDerivedFunc(),
					}
					err := op.run(svc)
					if tt.allowed {
						if err != nil {
							t.Fatalf("authorized operation failed: %v", err)
						}
					} else if !permissionresponse.IsPermissionError(err) {
						t.Fatalf("unauthorized operation error = %v, want access denied", err)
					}
				})
			}
		})
	}
}
