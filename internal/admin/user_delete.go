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

package admin

import (
	"context"
	"fmt"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/knowledge_compile"
	servicepkg "ragflow/internal/service"
	"ragflow/internal/storage"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// DeleteUserResult result of delete user operation
type DeleteUserResult struct {
	Username        string   `json:"username"`
	LangfuseCount   int      `json:"langfuse_count"`
	MetadataTable   string   `json:"metadata_table"`
	TenantCount     int      `json:"tenant_count"`
	UserTenantCount int      `json:"user_tenant_count"`
	UserCount       int      `json:"user_count"`
	DeletedDetails  []string `json:"deleted_details"`
}

// userDeletionService removes a user and their associated data. Its zero value uses configured backends.
type userDeletionService struct {
	engine  engine.DocEngine
	storage storage.Storage
	tables  map[string]bool
}

type userDeletionData struct {
	userID        string
	ownedTenantID string
	datasets      []entity.Knowledgebase
	documents     []entity.Document
	files         []entity.File
	memories      []entity.Memory
	skillSpaces   []entity.SkillSpace
	datasetIDs    []string
	documentIDs   []string
	fileIDs       []string
	docTenants    map[string]string
	datasetNames  map[string]string
}

// DeleteUser permanently deletes an inactive user and their associated data.
func (s *Service) DeleteUser(ctx context.Context, identifier string) (*DeleteUserResult, error) {
	return s.ConfirmUserDeletion(ctx, identifier, false)
}

func (s *Service) ConfirmUserDeletion(ctx context.Context, identifier string, keepAccount bool) (*DeleteUserResult, error) {
	user, err := s.getUserForMutation(ctx, identifier)
	if err != nil {
		return nil, err
	}
	if keepAccount && !canKeepUserAccount() {
		return nil, fmt.Errorf("keeping the account is not supported")
	}
	return (userDeletionService{}).confirm(ctx, dao.DB, user.ID, keepAccount, nil, nil)
}

func namedID(name, id string) string {
	if name == "" {
		return id
	}
	return fmt.Sprintf("%s (%s)", name, id)
}

func namedDocument(document entity.Document) string {
	if document.Name == nil {
		return document.ID
	}
	return namedID(*document.Name, document.ID)
}

func (s userDeletionService) publishDeletionEvents(ctx context.Context, data *userDeletionData) []string {
	var warnings []string
	datasetIDs := make(map[string]struct{}, len(data.datasetIDs))
	for _, id := range data.datasetIDs {
		datasetIDs[id] = struct{}{}
	}
	publishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	publishWarning := false
	for _, document := range data.documents {
		if _, deletingDataset := datasetIDs[document.KbID]; deletingDataset {
			continue
		}
		if err := publishCtx.Err(); err != nil {
			common.Warn("stopped publishing document deletions", zap.Error(err))
			publishWarning = true
			break
		}
		if err := knowledge_compile.PublishDeleted(publishCtx, data.docTenants[document.KbID], document.KbID, document.ID, nil, nil); err != nil {
			common.Warn("failed to publish document deletion", zap.String("document", namedDocument(document)), zap.String("document_id", document.ID), zap.String("dataset", namedID(data.datasetNames[document.KbID], document.KbID)), zap.Error(err))
			publishWarning = true
		}
	}
	if publishWarning {
		warnings = append(warnings, "- Warning: dataset artifact refresh could not be scheduled for some deleted documents.")
	}
	return warnings
}

func loadUserDeletionData(ctx context.Context, db *gorm.DB, userID string, tables map[string]bool) (*userDeletionData, error) {
	db = db.WithContext(ctx)
	tenants, err := dao.NewUserTenantDAO().GetOwnerRelationsByUserIDAll(ctx, db, userID)
	if err != nil {
		return nil, fmt.Errorf("load owned tenant: %w", err)
	}
	if len(tenants) > 1 {
		return nil, fmt.Errorf("user %s owns more than one tenant", userID)
	}
	data := &userDeletionData{userID: userID}
	if len(tenants) == 1 {
		data.ownedTenantID = tenants[0].TenantID
	}
	datasetQuery := db.Model(&entity.Knowledgebase{}).Select("id", "tenant_id", "created_by", "name").Where("created_by = ?", userID)
	if data.ownedTenantID != "" {
		datasetQuery = datasetQuery.Or("tenant_id = ?", data.ownedTenantID)
	}
	if err = datasetQuery.Find(&data.datasets).Error; err != nil {
		return nil, fmt.Errorf("load datasets: %w", err)
	}
	data.datasetNames = make(map[string]string, len(data.datasets))
	for _, dataset := range data.datasets {
		data.datasetIDs = append(data.datasetIDs, dataset.ID)
		data.datasetNames[dataset.ID] = dataset.Name
	}
	if err = db.Model(&entity.Document{}).Select("id", "kb_id", "name", "location", "token_num", "chunk_num").Where("created_by = ?", userID).Find(&data.documents).Error; err != nil {
		return nil, fmt.Errorf("load documents: %w", err)
	}
	seenDocuments := make(map[string]struct{}, len(data.documents))
	for _, document := range data.documents {
		seenDocuments[document.ID] = struct{}{}
	}
	for start := 0; start < len(data.datasetIDs); start += 1000 {
		end := min(start+1000, len(data.datasetIDs))
		var documents []entity.Document
		if err := db.Model(&entity.Document{}).Select("id", "kb_id", "name", "location", "token_num", "chunk_num").Where("kb_id IN ?", data.datasetIDs[start:end]).Find(&documents).Error; err != nil {
			return nil, fmt.Errorf("load dataset documents: %w", err)
		}
		for _, document := range documents {
			if _, seen := seenDocuments[document.ID]; !seen {
				data.documents = append(data.documents, document)
				seenDocuments[document.ID] = struct{}{}
			}
		}
	}
	for _, document := range data.documents {
		data.documentIDs = append(data.documentIDs, document.ID)
	}
	data.docTenants = make(map[string]string)
	if len(data.documents) > 0 {
		deletingDatasets := make(map[string]struct{}, len(data.datasetIDs))
		for _, id := range data.datasetIDs {
			deletingDatasets[id] = struct{}{}
		}
		remainingDatasetIDs := make(map[string]struct{})
		for _, document := range data.documents {
			if _, deleting := deletingDatasets[document.KbID]; !deleting {
				remainingDatasetIDs[document.KbID] = struct{}{}
			}
		}
		if len(remainingDatasetIDs) > 0 {
			ids := make([]string, 0, len(remainingDatasetIDs))
			for id := range remainingDatasetIDs {
				ids = append(ids, id)
			}
			for start := 0; start < len(ids); start += 1000 {
				end := min(start+1000, len(ids))
				var datasets []entity.Knowledgebase
				if err = db.Select("id", "tenant_id", "name").Where("id IN ?", ids[start:end]).Find(&datasets).Error; err != nil {
					return nil, fmt.Errorf("load document tenants: %w", err)
				}
				for _, dataset := range datasets {
					data.docTenants[dataset.ID] = dataset.TenantID
					data.datasetNames[dataset.ID] = dataset.Name
				}
			}
			if len(data.docTenants) != len(ids) {
				return nil, fmt.Errorf("some documents refer to missing datasets")
			}
		}
	}
	fileQuery := db.Model(&entity.File{}).Select("id", "parent_id", "tenant_id", "name", "location", "type", "source_type").Where("created_by = ?", userID)
	if data.ownedTenantID != "" {
		fileQuery = fileQuery.Or("tenant_id = ?", data.ownedTenantID)
	}
	if err = fileQuery.Find(&data.files).Error; err != nil {
		return nil, fmt.Errorf("load files: %w", err)
	}
	for _, file := range data.files {
		data.fileIDs = append(data.fileIDs, file.ID)
	}
	if data.ownedTenantID != "" {
		if err = db.Select("id", "tenant_id").Where("tenant_id = ?", data.ownedTenantID).Find(&data.memories).Error; err != nil {
			return nil, fmt.Errorf("load memories: %w", err)
		}
	}
	if tables["skill_spaces"] {
		q := db.Select("id", "tenant_id").Where("user_id = ?", userID)
		if data.ownedTenantID != "" {
			q = q.Or("tenant_id = ?", data.ownedTenantID)
		}
		if err := q.Find(&data.skillSpaces).Error; err != nil {
			return nil, err
		}
	}

	return data, nil
}

func (data *userDeletionData) deleteExternalData(ctx context.Context, docEngine engine.DocEngine, store storage.Storage) error {
	// External stores cannot join the SQL transaction. Confirmed deletion keeps the SQL references until cleanup succeeds.
	if docEngine == nil && (data.ownedTenantID != "" || len(data.datasets) > 0 || len(data.documents) > 0 || len(data.skillSpaces) > 0) {
		return fmt.Errorf("document engine is unavailable for user data cleanup")
	}
	if store == nil && len(data.storageObjects()) > 0 {
		return fmt.Errorf("storage is unavailable for user data cleanup")
	}
	datasetIDs := make(map[string]struct{}, len(data.datasetIDs))
	for _, id := range data.datasetIDs {
		datasetIDs[id] = struct{}{}
	}
	for _, document := range data.documents {
		if document.Location == nil || *document.Location == "" {
			continue
		}
		docNameID := namedDocument(document)
		if err := store.Remove(ctx, document.KbID, *document.Location); err != nil {
			return fmt.Errorf("remove document %s: %w", docNameID, err)
		}
		common.Info("Removed document object", zap.String("document", docNameID), zap.String("document_id", document.ID), zap.String("dataset", namedID(data.datasetNames[document.KbID], document.KbID)), zap.String("bucket", document.KbID))
	}
	for _, dataset := range data.datasets {
		datasetNameID := namedID(dataset.Name, dataset.ID)
		// Some backends refuse to remove a logical bucket outright. Skip the
		// call when the physical bucket is already gone, as the caller did
		// before bucket removal was made unconditional.
		exists, err := store.BucketExistsWithError(ctx, dataset.ID)
		if err != nil {
			return fmt.Errorf("check dataset bucket %s: %w", dataset.ID, err)
		}
		if !exists {
			continue
		}
		if err := store.RemoveBucket(ctx, dataset.ID); err != nil {
			return fmt.Errorf("remove dataset bucket %s: %w", datasetNameID, err)
		}
		common.Info("Removed dataset bucket", zap.String("dataset", datasetNameID), zap.String("bucket", dataset.ID))
	}
	if data.userID != "" {
		downloadBucket := fmt.Sprintf("%s-downloads", data.userID)
		exists, err := store.BucketExistsWithError(ctx, downloadBucket)
		if err != nil {
			return fmt.Errorf("check downloads bucket %s: %w", downloadBucket, err)
		}
		if !exists {
			common.Info("Downloads bucket already missing", zap.String("bucket", downloadBucket))
		} else {
			if err := store.RemoveBucket(ctx, downloadBucket); err != nil {
				return fmt.Errorf("remove downloads bucket %s: %w", downloadBucket, err)
			}
			common.Info("Removed downloads bucket", zap.String("bucket", downloadBucket))
		}
	}
	for _, file := range data.files {
		if file.SourceType != string(entity.FileSourceKnowledgebase) && file.Location != nil && *file.Location != "" && file.Type != "folder" {
			if err := store.Remove(ctx, file.ParentID, *file.Location); err != nil {
				return fmt.Errorf("remove file %s: %w", file.ID, err)
			}
			common.Info("Removed file object", zap.String("file", namedID(file.Name, file.ID)), zap.String("file_id", file.ID), zap.String("bucket", file.ParentID))
		}
	}
	for _, file := range data.files {
		if file.Type != "folder" || file.SourceType == string(entity.FileSourceKnowledgebase) || file.TenantID != data.ownedTenantID {
			continue
		}
		exists, err := store.BucketExistsWithError(ctx, file.ID)
		if err != nil {
			return err
		}
		if exists {
			if err := store.RemoveBucket(ctx, file.ID); err != nil {
				return fmt.Errorf("remove folder bucket %s: %w", file.ID, err)
			}
			common.Info("Removed folder bucket", zap.String("folder", namedID(file.Name, file.ID)), zap.String("bucket", file.ID))
		}

	}
	if docEngine == nil {
		return nil
	}
	if data.ownedTenantID != "" {
		ownedDatasetIDs := make([]string, 0)
		for _, dataset := range data.datasets {
			if dataset.TenantID == data.ownedTenantID {
				ownedDatasetIDs = append(ownedDatasetIDs, dataset.ID)
			}
		}
		if err := dropUserChunkStore(ctx, docEngine, servicepkg.IndexName(data.ownedTenantID), ownedDatasetIDs); err != nil {
			return fmt.Errorf("remove tenant chunks: %w", err)
		}
		if err := dropUserChunkStore(ctx, docEngine, servicepkg.MemoryIndexName(data.ownedTenantID), memoryIDs(data.memories)); err != nil {
			return fmt.Errorf("remove memory messages: %w", err)
		}
		if err := docEngine.DropMetadataStore(ctx, data.ownedTenantID); err != nil {
			return fmt.Errorf("remove tenant metadata: %w", err)
		}
	}
	if data.ownedTenantID != "" && docEngine.GetType() == string(engine.EngineElasticsearch) {
		for _, name := range editionUserIndices(data.ownedTenantID) {
			if err := docEngine.DropChunkStore(ctx, name, ""); err != nil {
				return err
			}
		}
	}
	for _, space := range data.skillSpaces {
		if err := docEngine.DropChunkStore(ctx, servicepkg.SkillIndexName(space.TenantID, space.ID), "skill"); err != nil {
			return err
		}
	}

	for _, dataset := range data.datasets {
		if dataset.TenantID != data.ownedTenantID {
			indexName := servicepkg.IndexName(dataset.TenantID)
			exists, err := docEngine.ChunkStoreExists(ctx, indexName, dataset.ID)
			if err != nil {
				return fmt.Errorf("check dataset chunks %s: %w", dataset.ID, err)
			}
			if exists {
				if _, err := docEngine.DeleteChunks(ctx, map[string]interface{}{"kb_id": dataset.ID}, indexName, dataset.ID); err != nil {
					return fmt.Errorf("remove dataset chunks %s: %w", dataset.ID, err)
				}
			}
			metadataExists, err := docEngine.MetadataStoreExists(ctx, dataset.TenantID)
			if err != nil {
				return err
			}
			if metadataExists {
				if _, err := docEngine.DeleteMetadata(ctx, map[string]interface{}{"kb_id": dataset.ID}, dataset.TenantID); err != nil {
					return fmt.Errorf("remove dataset metadata %s: %w", dataset.ID, err)
				}
			}
		}
	}
	documentsByDataset := make(map[string][]string)
	for _, document := range data.documents {
		if _, deletingDataset := datasetIDs[document.KbID]; !deletingDataset {
			documentsByDataset[document.KbID] = append(documentsByDataset[document.KbID], document.ID)
		}
	}
	for kbID, docIDs := range documentsByDataset {
		tenantID := data.docTenants[kbID]
		if tenantID == "" {
			return fmt.Errorf("dataset %s for documents not found", kbID)
		}
		indexName := servicepkg.IndexName(tenantID)
		exists, err := docEngine.ChunkStoreExists(ctx, indexName, kbID)
		if err != nil {
			return fmt.Errorf("check document chunks for dataset %s: %w", kbID, err)
		}
		if exists {
			for start := 0; start < len(docIDs); start += 1000 {
				end := min(start+1000, len(docIDs))
				if _, err := docEngine.DeleteChunks(ctx, map[string]interface{}{"doc_id": docIDs[start:end]}, indexName, kbID); err != nil {
					return fmt.Errorf("remove document chunks for dataset %s: %w", kbID, err)
				}
			}
		}
		metadataExists, err := docEngine.MetadataStoreExists(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("check document metadata for dataset %s: %w", kbID, err)
		}
		if metadataExists {
			for start := 0; start < len(docIDs); start += 1000 {
				end := min(start+1000, len(docIDs))
				if _, err := docEngine.DeleteMetadata(ctx, map[string]interface{}{"id": docIDs[start:end]}, tenantID); err != nil {
					return fmt.Errorf("remove document metadata for dataset %s: %w", kbID, err)
				}
			}
		}
	}
	return deleteEditionUserHistory(ctx, docEngine, data)
}

func dropUserChunkStore(ctx context.Context, docEngine engine.DocEngine, indexName string, ids []string) error {
	if docEngine.GetType() == string(engine.EngineInfinity) {
		for _, id := range ids {
			if err := docEngine.DropChunkStore(ctx, indexName, id); err != nil {
				return err
			}
		}
		return nil
	}
	return docEngine.DropChunkStore(ctx, indexName, "")
}

func memoryIDs(memories []entity.Memory) []string {
	ids := make([]string, 0, len(memories))
	for _, memory := range memories {
		ids = append(ids, memory.ID)
	}
	return ids
}

func (data *userDeletionData) updateRemainingDatasets(tx *gorm.DB) error {
	datasetIDs := make(map[string]struct{}, len(data.datasetIDs))
	for _, id := range data.datasetIDs {
		datasetIDs[id] = struct{}{}
	}
	counts := make(map[string]struct{ documents, chunks, tokens int64 })
	for _, document := range data.documents {
		if _, deletingDataset := datasetIDs[document.KbID]; deletingDataset {
			continue
		}
		count := counts[document.KbID]
		count.documents++
		count.chunks += document.ChunkNum
		count.tokens += document.TokenNum
		counts[document.KbID] = count
	}
	for kbID, count := range counts {
		if err := tx.Model(&entity.Knowledgebase{}).Where("id = ?", kbID).Updates(map[string]interface{}{
			"doc_num":   gorm.Expr("CASE WHEN doc_num >= ? THEN doc_num - ? ELSE 0 END", count.documents, count.documents),
			"chunk_num": gorm.Expr("CASE WHEN chunk_num >= ? THEN chunk_num - ? ELSE 0 END", count.chunks, count.chunks),
			"token_num": gorm.Expr("CASE WHEN token_num >= ? THEN token_num - ? ELSE 0 END", count.tokens, count.tokens),
		}).Error; err != nil {
			return fmt.Errorf("update dataset counters: %w", err)
		}
	}
	return nil
}
