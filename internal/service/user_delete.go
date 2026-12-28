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

package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/knowledge_compile"
	"ragflow/internal/storage"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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

// UserDeletionService removes a user and their associated data. Its zero value uses configured backends.
type UserDeletionService struct {
	engine  engine.DocEngine
	storage storage.Storage
}

type userDeletionData struct {
	userID        string
	ownedTenantID string
	datasets      []entity.Knowledgebase
	documents     []entity.Document
	files         []entity.File
	memories      []entity.Memory
	datasetIDs    []string
	documentIDs   []string
	fileIDs       []string
	docTenants    map[string]string
	datasetNames  map[string]string
	cleanupRoutes map[string]string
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

// DeleteTx deletes a user's database rows through the caller-supplied db handle
// and returns a snapshot of the external resources to clean up. It performs DB
// mutations only — storage objects, engine data and deletion events are left to
// CleanupUserExternal, which the caller must invoke after db has really committed.
// Pass dao.DB for a standalone delete (committed on return), or a transaction
// handle to join a larger unit of work; if the caller rolls back, discard the
// snapshot so no external cleanup runs. This keeps a rolled-back delete from
// leaving external data removed while the DB rows survive.
func (s UserDeletionService) DeleteTx(ctx context.Context, db *gorm.DB, user *entity.User) (*userDeletionData, *DeleteUserResult, error) {
	data, err := loadUserDeletionData(ctx, db, user.ID)
	if err != nil {
		return nil, nil, err
	}

	result := &DeleteUserResult{
		Username:       user.Email,
		DeletedDetails: []string{fmt.Sprintf("Drop user: %s", user.Email)},
	}
	for attempt := 1; ; attempt++ {
		err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := data.reloadDeletionSnapshot(ctx, tx); err != nil {
				return err
			}
			return data.deleteDatabaseRows(ctx, tx, user.ID, result)
		})
		if !errors.Is(err, errDeletionLockSetChanged) || attempt == deletionLockAttempts {
			break
		}
	}
	if err != nil {
		return nil, nil, fmt.Errorf("failed to delete user data: %w", err)
	}
	result.DeletedDetails = append(result.DeletedDetails, "Delete done!")
	common.Info("Delete user success with all related data")
	return data, result, nil
}

// CleanupUserExternal removes the non-transactional resources of a deleted
// user: storage objects and buckets, engine chunks/metadata, and deletion
// events. The snapshot comes from DeleteTx. Call this only after the handle
// behind the snapshot has really committed. The operation is idempotent —
// already-missing objects and buckets are tolerated — so a caller may replay it.
// Failures are logged and returned as warnings rather than errors: the DB delete
// is already committed and cannot be undone.
func (s UserDeletionService) CleanupUserExternal(ctx context.Context, data *userDeletionData) []string {
	var warnings []string
	docEngine := s.engine
	if docEngine == nil {
		docEngine = engine.Get()
	}
	store := s.storage
	if store == nil {
		store = storage.GetStorageFactory().GetStorage()
	}
	if err := data.deleteExternalData(ctx, docEngine, store); err != nil {
		common.Warn("user external cleanup failed", zap.Error(err))
		warnings = append(warnings, fmt.Sprintf("- Warning: external data cleanup failed: %v", err))
	}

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

func loadUserDeletionData(ctx context.Context, db *gorm.DB, userID string) (*userDeletionData, error) {
	db = db.WithContext(ctx)
	data := &userDeletionData{userID: userID}
	tenants, err := dao.NewUserTenantDAO().GetOwnerRelationsByUserIDAll(ctx, db, userID)
	if err != nil {
		return nil, fmt.Errorf("load owned tenant: %w", err)
	}
	if len(tenants) > 1 {
		return nil, fmt.Errorf("user %s owns more than one tenant", userID)
	}
	if len(tenants) == 1 {
		data.ownedTenantID = tenants[0].TenantID
	}
	datasetQuery := db.Model(&entity.Knowledgebase{}).Select("id", "tenant_id", "created_by", "name", "storage_profile").Where("created_by = ?", userID)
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
	return data, nil
}

func (data *userDeletionData) deleteExternalData(ctx context.Context, docEngine engine.DocEngine, store storage.Storage) error {
	// External stores cannot join the SQL transaction. The user row is already committed before external cleanup
	// runs, so a failure is reported as a warning rather than reverting the deletion.
	if docEngine == nil && (data.ownedTenantID != "" || len(data.datasets) > 0 || len(data.documents) > 0) {
		return fmt.Errorf("document engine is unavailable for user data cleanup")
	}
	if store == nil && (data.ownedTenantID != "" || len(data.datasets) > 0 || len(data.documents) > 0 || len(data.files) > 0) {
		return fmt.Errorf("storage is unavailable for user data cleanup")
	}
	datasetIDs := make(map[string]struct{}, len(data.datasetIDs))
	for _, id := range data.datasetIDs {
		datasetIDs[id] = struct{}{}
	}
	ctx = common.WithDatasetPlacements(ctx, data.cleanupRoutes)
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
	if data.ownedTenantID != "" {
		downloadBucket := fmt.Sprintf("%s-downloads", data.ownedTenantID)
		exists, err := store.BucketExistsWithError(ctx, downloadBucket)
		if err != nil {
			return fmt.Errorf("check downloads bucket %s: %w", downloadBucket, err)
		}
		if !exists {
			common.Warn("Downloads bucket already missing", zap.String("bucket", downloadBucket))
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
		if err := store.RemoveEmptyBucket(ctx, file.ID); err != nil {
			common.Warn("Failed to remove empty folder bucket", zap.String("folder", namedID(file.Name, file.ID)), zap.String("bucket", file.ID), zap.Error(err))
		} else {
			common.Info("Removed empty folder bucket", zap.String("folder", namedID(file.Name, file.ID)), zap.String("bucket", file.ID))
		}
	}
	if docEngine == nil {
		return nil
	}
	var tenantCleanupErr error
	if data.ownedTenantID != "" {
		ownedDatasetIDs := make([]string, 0)
		for _, dataset := range data.datasets {
			if dataset.TenantID == data.ownedTenantID {
				ownedDatasetIDs = append(ownedDatasetIDs, dataset.ID)
			}
		}
		if err := dropUserChunkStore(ctx, docEngine, IndexName(data.ownedTenantID), ownedDatasetIDs); err != nil {
			tenantCleanupErr = fmt.Errorf("remove tenant chunks: %w", err)
		}
		if err := dropUserChunkStore(ctx, docEngine, MemoryIndexName(data.ownedTenantID), memoryIDs(data.memories)); err != nil && tenantCleanupErr == nil {
			tenantCleanupErr = fmt.Errorf("remove memory messages: %w", err)
		}
		if err := docEngine.DropMetadataStore(ctx, data.ownedTenantID); err != nil && tenantCleanupErr == nil {
			tenantCleanupErr = fmt.Errorf("remove tenant metadata: %w", err)
		}
	}
	for _, dataset := range data.datasets {
		if dataset.TenantID != data.ownedTenantID {
			indexName := IndexName(dataset.TenantID)
			exists, err := docEngine.ChunkStoreExists(ctx, indexName, dataset.ID)
			if err != nil {
				return fmt.Errorf("check dataset chunks %s: %w", dataset.ID, err)
			}
			if !exists {
				continue
			}
			if _, err := docEngine.DeleteChunks(ctx, map[string]interface{}{"kb_id": dataset.ID}, indexName, dataset.ID); err != nil {
				return fmt.Errorf("remove dataset chunks %s: %w", dataset.ID, err)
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
		indexName := IndexName(tenantID)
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
		metadataEngine, err := engine.ForDataset(ctx, docEngine, kbID)
		if err != nil {
			return fmt.Errorf("resolve document metadata for dataset %s: %w", kbID, err)
		}
		metadataExists, err := metadataEngine.MetadataStoreExists(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("check document metadata for dataset %s: %w", kbID, err)
		}
		if metadataExists {
			for start := 0; start < len(docIDs); start += 1000 {
				end := min(start+1000, len(docIDs))
				if _, err := metadataEngine.DeleteMetadata(ctx, map[string]interface{}{"id": docIDs[start:end]}, tenantID); err != nil {
					return fmt.Errorf("remove document metadata for dataset %s: %w", kbID, err)
				}
			}
		}
	}
	return tenantCleanupErr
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

const deletionLockAttempts = 3

// errDeletionLockSetChanged reports a document whose dataset was not locked
// before the document rows were.
var errDeletionLockSetChanged = errors.New("user documents changed datasets during deletion")

func (data *userDeletionData) reloadDeletionSnapshot(ctx context.Context, tx *gorm.DB) error {
	deleting := make(map[string]struct{}, len(data.datasetIDs))
	locked := make(map[string]struct{}, len(data.datasetIDs))
	lockIDs := make([]string, 0, len(data.datasetIDs))
	addLock := func(id string) {
		if _, seen := locked[id]; seen {
			return
		}
		locked[id] = struct{}{}
		lockIDs = append(lockIDs, id)
	}
	for _, id := range data.datasetIDs {
		deleting[id] = struct{}{}
		addLock(id)
	}
	for _, document := range data.documents {
		addLock(document.KbID)
	}
	if data.userID != "" {
		var current []string
		if err := tx.WithContext(ctx).Model(&entity.Document{}).
			Where("created_by = ?", data.userID).
			Distinct().Pluck("kb_id", &current).Error; err != nil {
			return fmt.Errorf("list document datasets for deletion: %w", err)
		}
		for _, id := range current {
			addLock(id)
		}
	}
	sort.Strings(lockIDs)
	data.cleanupRoutes = make(map[string]string, len(lockIDs))
	if len(lockIDs) > 0 {
		var datasets []entity.Knowledgebase
		if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "tenant_id", "created_by", "name", "storage_profile").
			Where("id IN ?", lockIDs).
			Order("id").
			Find(&datasets).Error; err != nil {
			return fmt.Errorf("lock datasets for deletion: %w", err)
		}
		lockedDeleting := make([]entity.Knowledgebase, 0, len(data.datasetIDs))
		if data.datasetNames == nil {
			data.datasetNames = map[string]string{}
		}
		for _, dataset := range datasets {
			data.datasetNames[dataset.ID] = dataset.Name
			data.cleanupRoutes[dataset.ID] = dataset.StorageProfile
			if _, gone := deleting[dataset.ID]; gone {
				lockedDeleting = append(lockedDeleting, dataset)
			}
		}
		data.datasets = lockedDeleting
	}
	query := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id", "kb_id", "name", "location", "token_num", "chunk_num")
	switch {
	case len(data.datasetIDs) > 0 && data.userID != "":
		query = query.Where("kb_id IN ? OR created_by = ?", data.datasetIDs, data.userID)
	case len(data.datasetIDs) > 0:
		query = query.Where("kb_id IN ?", data.datasetIDs)
	case data.userID != "":
		query = query.Where("created_by = ?", data.userID)
	default:
		return nil
	}
	var documents []entity.Document
	if err := query.Find(&documents).Error; err != nil {
		return fmt.Errorf("lock documents for deletion: %w", err)
	}
	data.documents = documents
	data.documentIDs = data.documentIDs[:0]
	for _, document := range documents {
		if _, ok := locked[document.KbID]; !ok {
			return errDeletionLockSetChanged
		}
		data.documentIDs = append(data.documentIDs, document.ID)
	}
	return data.refreshDocTenants(ctx, tx)
}

func (data *userDeletionData) refreshDocTenants(ctx context.Context, tx *gorm.DB) error {
	data.docTenants = make(map[string]string)
	if len(data.documents) == 0 {
		return nil
	}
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
	if len(remainingDatasetIDs) == 0 {
		return nil
	}
	ids := make([]string, 0, len(remainingDatasetIDs))
	for id := range remainingDatasetIDs {
		ids = append(ids, id)
	}
	if data.datasetNames == nil {
		data.datasetNames = map[string]string{}
	}
	for start := 0; start < len(ids); start += 1000 {
		end := start + 1000
		if end > len(ids) {
			end = len(ids)
		}
		var datasets []entity.Knowledgebase
		if err := tx.WithContext(ctx).Select("id", "tenant_id", "name").Where("id IN ?", ids[start:end]).Find(&datasets).Error; err != nil {
			return fmt.Errorf("load document tenants: %w", err)
		}
		for _, dataset := range datasets {
			data.docTenants[dataset.ID] = dataset.TenantID
			data.datasetNames[dataset.ID] = dataset.Name
		}
	}
	if len(data.docTenants) != len(ids) {
		return fmt.Errorf("some documents refer to missing datasets")
	}
	return nil
}

func (data *userDeletionData) deleteDatabaseRows(ctx context.Context, tx *gorm.DB, userID string, result *DeleteUserResult) error {
	selectIDs := func(model interface{}, condition string, args ...interface{}) ([]string, error) {
		var ids []string
		err := tx.WithContext(ctx).Model(model).Where(condition, args...).Pluck("id", &ids).Error
		return ids, err
	}
	remove := func(label string, model interface{}, condition string, args ...interface{}) (int64, error) {
		deleted := tx.WithContext(ctx).Unscoped().Where(condition, args...).Delete(model)
		if deleted.Error != nil {
			return 0, fmt.Errorf("delete %s: %w", label, deleted.Error)
		}
		if deleted.RowsAffected > 0 {
			result.DeletedDetails = append(result.DeletedDetails, fmt.Sprintf("- Deleted %d %s records.", deleted.RowsAffected, label))
		}
		return deleted.RowsAffected, nil
	}
	removeIDs := func(label string, model interface{}, column string, ids []string) error {
		var total int64
		for start := 0; start < len(ids); start += 1000 {
			end := min(start+1000, len(ids))
			deleted := tx.WithContext(ctx).Unscoped().Where(column+" IN ?", ids[start:end]).Delete(model)
			if deleted.Error != nil {
				return fmt.Errorf("delete %s: %w", label, deleted.Error)
			}
			total += deleted.RowsAffected
		}
		if total > 0 {
			result.DeletedDetails = append(result.DeletedDetails, fmt.Sprintf("- Deleted %d %s records.", total, label))
		}
		return nil
	}
	if err := deleteEvaluationsEE(ctx, tx, userID, data.ownedTenantID, result); err != nil {
		return err
	}
	owner := data.ownedTenantID
	var chatIDs, canvasIDs, searchIDs, conversationIDs, apiConversationIDs []string
	var connectorIDs, providerIDs, instanceIDs, modelIDs []string
	var ingestionTaskIDs, pipelineLogIDs, memoryTaskIDs []string
	var err error
	if owner != "" {
		if chatIDs, err = selectIDs(&entity.Chat{}, "tenant_id = ?", owner); err != nil {
			return err
		}
		if connectorIDs, err = selectIDs(&entity.Connector{}, "tenant_id = ?", owner); err != nil {
			return err
		}
		if providerIDs, err = selectIDs(&entity.TenantModelProvider{}, "tenant_id = ?", owner); err != nil {
			return err
		}
	}
	searchQuery := tx.Model(&entity.Search{}).Where("created_by = ?", userID)
	if owner != "" {
		searchQuery = searchQuery.Or("tenant_id = ?", owner)
	}
	if err = searchQuery.Pluck("id", &searchIDs).Error; err != nil {
		return err
	}
	if canvasIDs, err = selectIDs(&entity.UserCanvas{}, "user_id = ?", userID); err != nil {
		return err
	}
	if len(chatIDs) > 0 {
		conversationIDs, err = selectIDs(&entity.ChatSession{}, "dialog_id IN ? OR user_id = ?", chatIDs, userID)
		if err != nil {
			return err
		}
	} else {
		conversationIDs, err = selectIDs(&entity.ChatSession{}, "user_id = ?", userID)
		if err != nil {
			return err
		}
	}
	apiDialogIDs := append(append([]string{}, chatIDs...), canvasIDs...)
	if len(apiDialogIDs) > 0 {
		apiConversationIDs, err = selectIDs(&entity.API4Conversation{}, "dialog_id IN ? OR user_id = ?", apiDialogIDs, userID)
	} else {
		apiConversationIDs, err = selectIDs(&entity.API4Conversation{}, "user_id = ?", userID)
	}
	if err != nil {
		return err
	}
	if len(providerIDs) > 0 {
		if instanceIDs, err = selectIDs(&entity.TenantModelInstance{}, "provider_id IN ?", providerIDs); err != nil {
			return err
		}
		if modelIDs, err = selectIDs(&entity.TenantModel{}, "provider_id IN ?", providerIDs); err != nil {
			return err
		}
	}
	if len(data.documentIDs) > 0 || len(data.datasetIDs) > 0 {
		query := tx.Model(&entity.IngestionTask{}).Where("user_id = ?", userID)
		if len(data.documentIDs) > 0 {
			query = query.Or("document_id IN ?", data.documentIDs)
		}
		if len(data.datasetIDs) > 0 {
			query = query.Or("dataset_id IN ?", data.datasetIDs)
		}
		err = query.Pluck("id", &ingestionTaskIDs).Error
	} else {
		ingestionTaskIDs, err = selectIDs(&entity.IngestionTask{}, "user_id = ?", userID)
	}
	if err != nil {
		return err
	}
	if owner != "" || len(data.documentIDs) > 0 || len(data.datasetIDs) > 0 {
		pipelineLogQuery := tx.Model(&entity.PipelineOperationLog{})
		switch {
		case owner != "":
			pipelineLogQuery = pipelineLogQuery.Where("tenant_id = ?", owner)
			if len(data.documentIDs) > 0 {
				pipelineLogQuery = pipelineLogQuery.Or("document_id IN ?", data.documentIDs)
			}
			if len(data.datasetIDs) > 0 {
				pipelineLogQuery = pipelineLogQuery.Or("kb_id IN ?", data.datasetIDs)
			}
		case len(data.documentIDs) > 0:
			pipelineLogQuery = pipelineLogQuery.Where("document_id IN ?", data.documentIDs)
			if len(data.datasetIDs) > 0 {
				pipelineLogQuery = pipelineLogQuery.Or("kb_id IN ?", data.datasetIDs)
			}
		default:
			pipelineLogQuery = pipelineLogQuery.Where("kb_id IN ?", data.datasetIDs)
		}
		if err = pipelineLogQuery.Pluck("id", &pipelineLogIDs).Error; err != nil {
			return err
		}
	}
	if len(data.memories) > 0 {
		if err = tx.Model(&entity.MemoryTask{}).Where("memory_id IN ?", memoryIDs(data.memories)).Pluck("task_id", &memoryTaskIDs).Error; err != nil {
			return err
		}
	}
	if len(conversationIDs) > 0 {
		var locked []string
		if err := tx.Model(&entity.ChatSession{}).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id IN ?", conversationIDs).Order("id").Pluck("id", &locked).Error; err != nil {
			return err
		}
		conversationIDs = locked
	}
	for _, child := range []struct {
		label string
		model interface{}
		ids   []string
	}{
		{"conversation messages", &entity.ConversationMessage{}, conversationIDs},
		{"API conversation messages", &entity.API4ConversationMessage{}, apiConversationIDs},
	} {
		if err := removeIDs(child.label, child.model, "conversation_id", child.ids); err != nil {
			return err
		}
	}
	if err := dao.DeleteChatTurns(tx, conversationIDs); err != nil {
		return err
	}
	if err := removeIDs("conversations", &entity.ChatSession{}, "id", conversationIDs); err != nil {
		return err
	}
	if err := removeIDs("API conversations", &entity.API4Conversation{}, "id", apiConversationIDs); err != nil {
		return err
	}
	if err := removeIDs("chat channels", &entity.ChatChannel{}, "chat_id", chatIDs); err != nil {
		return err
	}
	if err := removeIDs("chats", &entity.Chat{}, "id", chatIDs); err != nil {
		return err
	}
	if err := removeIDs("agent versions", &entity.UserCanvasVersion{}, "user_canvas_id", canvasIDs); err != nil {
		return err
	}
	if err := removeIDs("agents", &entity.UserCanvas{}, "id", canvasIDs); err != nil {
		return err
	}
	if err := removeIDs("ingestion task logs", &entity.IngestionTaskLog{}, "task_id", ingestionTaskIDs); err != nil {
		return err
	}
	if err := removeIDs("ingestion task logs", &entity.IngestionTaskLog{}, "pipeline_log_id", pipelineLogIDs); err != nil {
		return err
	}
	if err := removeIDs("ingestion tasks", &entity.IngestionTask{}, "id", ingestionTaskIDs); err != nil {
		return err
	}
	if err := removeIDs("memory tasks", &entity.MemoryTask{}, "memory_id", memoryIDs(data.memories)); err != nil {
		return err
	}
	if err := removeIDs("memory task records", &entity.Task{}, "id", memoryTaskIDs); err != nil {
		return err
	}
	if err := removeIDs("document tasks", &entity.Task{}, "doc_id", data.documentIDs); err != nil {
		return err
	}
	if err := removeIDs("document file links", &entity.File2Document{}, "document_id", data.documentIDs); err != nil {
		return err
	}
	if err := removeIDs("file document links", &entity.File2Document{}, "file_id", data.fileIDs); err != nil {
		return err
	}
	if err := removeIDs("documents", &entity.Document{}, "id", data.documentIDs); err != nil {
		return err
	}
	if err := deleteFileCommitsEE(ctx, tx, userID, data.fileIDs, data.datasetIDs, result); err != nil {
		return err
	}
	if err := removeIDs("files", &entity.File{}, "id", data.fileIDs); err != nil {
		return err
	}
	if err := removeIDs("connector dataset links", &entity.Connector2Kb{}, "connector_id", connectorIDs); err != nil {
		return err
	}
	if err := removeIDs("connector dataset links", &entity.Connector2Kb{}, "kb_id", data.datasetIDs); err != nil {
		return err
	}
	if err := removeIDs("sync logs", &entity.SyncLogs{}, "connector_id", connectorIDs); err != nil {
		return err
	}
	if err := removeIDs("sync logs", &entity.SyncLogs{}, "kb_id", data.datasetIDs); err != nil {
		return err
	}
	if err := removeIDs("connectors", &entity.Connector{}, "id", connectorIDs); err != nil {
		return err
	}
	if err := removeIDs("knowledge compile records", &entity.KnowledgeCompileDataset{}, "dataset_id", data.datasetIDs); err != nil {
		return err
	}
	if err := removeIDs("wiki document records", &entity.WikiDocumentDirty{}, "document_id", data.documentIDs); err != nil {
		return err
	}
	if err := removeIDs("wiki document records", &entity.WikiDocumentDirty{}, "dataset_id", data.datasetIDs); err != nil {
		return err
	}
	if err := removeIDs("pipeline logs", &entity.PipelineOperationLog{}, "document_id", data.documentIDs); err != nil {
		return err
	}
	if err := removeIDs("pipeline logs", &entity.PipelineOperationLog{}, "kb_id", data.datasetIDs); err != nil {
		return err
	}
	if err := removeIDs("datasets", &entity.Knowledgebase{}, "id", data.datasetIDs); err != nil {
		return err
	}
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
	if err := removeIDs("models", &entity.TenantModel{}, "id", modelIDs); err != nil {
		return err
	}
	if err := removeIDs("model instances", &entity.TenantModelInstance{}, "id", instanceIDs); err != nil {
		return err
	}
	if err := removeIDs("model providers", &entity.TenantModelProvider{}, "id", providerIDs); err != nil {
		return err
	}
	if owner != "" {
		for _, item := range []struct {
			label string
			model interface{}
		}{
			{"chat channels", &entity.ChatChannel{}},
			{"searches", &entity.Search{}},
			{"memories", &entity.Memory{}},
			{"MCP servers", &entity.MCPServer{}},
			{"skill search configurations", &entity.SkillSearchConfig{}},
			{"compilation templates", &entity.CompilationTemplate{}},
			{"compilation template groups", &entity.CompilationTemplateGroup{}},
			{"pipeline logs", &entity.PipelineOperationLog{}},
			{"knowledge compile records", &entity.KnowledgeCompileDataset{}},
			{"wiki document records", &entity.WikiDocumentDirty{}},
			{"API tokens", &entity.APIToken{}},
		} {
			if _, err := remove(item.label, item.model, "tenant_id = ?", owner); err != nil {
				return err
			}
		}
		langfuseCount, err := remove("Langfuse credentials", &entity.TenantLangfuse{}, "tenant_id = ?", owner)
		if err != nil {
			return err
		}
		result.LangfuseCount = int(langfuseCount)
		result.MetadataTable = BuildMetadataIndexName(owner)
		ownerMemberships, err := remove("tenant memberships", &entity.UserTenant{}, "tenant_id = ?", owner)
		if err != nil {
			return err
		}
		result.UserTenantCount += int(ownerMemberships)
		count, err := remove("tenants", &entity.Tenant{}, "id = ?", owner)
		if err != nil {
			return err
		}
		result.TenantCount = int(count)
	}
	if _, err := remove("searches", &entity.Search{}, "created_by = ?", userID); err != nil {
		return err
	}
	if err := deleteUserBotExecutionAccessEE(ctx, tx, chatIDs, canvasIDs, searchIDs); err != nil {
		return err
	}
	invitationCondition := "user_id = ?"
	invitationArgs := []interface{}{userID}
	if owner != "" {
		invitationCondition += " OR tenant_id = ?"
		invitationArgs = append(invitationArgs, owner)
	}
	if _, err := remove("invitations", &entity.InvitationCode{}, invitationCondition, invitationArgs...); err != nil {
		return err
	}
	count, err := remove("user tenant memberships", &entity.UserTenant{}, "user_id = ?", userID)
	if err != nil {
		return err
	}
	result.UserTenantCount += int(count)
	count, err = remove("users", &entity.User{}, "id = ?", userID)
	if err != nil {
		return err
	}
	result.UserCount = int(count)
	return nil
}
