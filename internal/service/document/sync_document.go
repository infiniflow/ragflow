//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package document

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"ragflow/internal/common"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/service/datasetversion"
	"ragflow/internal/storage"
	"ragflow/internal/utility"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

var syncFilenameUnsafeRE = regexp.MustCompile(`[\\/:*?"<>|]+`)

func syncDocumentParseContext(ctx context.Context, taskContext service.SyncTaskContext) (context.Context, error) {
	userID := strings.TrimSpace(taskContext.Connector.UserID)
	if userID == "" {
		return nil, fmt.Errorf("connector %s has no owner user_id", taskContext.Connector.ID)
	}
	tenantID := strings.TrimSpace(taskContext.Connector.TenantID)
	if tenantID == "" {
		return nil, fmt.Errorf("connector %s has no tenant_id", taskContext.Connector.ID)
	}
	return permission.WithIdentity(ctx, userID, tenantID), nil
}

// Upsert stores one normalized source document.
func (s *DocumentService) Upsert(ctx context.Context, input service.DocumentUpsertInput) (service.DocumentUpsertResult, error) {
	if input.DocumentID == "" {
		return service.DocumentUpsertResult{}, fmt.Errorf("document id is empty")
	}

	// get base info
	kb := &input.TaskContext.Knowledgebase
	tenantID := input.TaskContext.Connector.TenantID
	// return normalized filename
	filename := syncDocumentFilename(input.SourceDocument.SemanticIdentifier, input.SourceDocument.Extension, input.SourceDocument.SourceID)
	displayName := filename
	if name := input.SourceDocument.DisplayName; name != "" {
		if len(name) > 255 || !utf8.ValidString(name) || strings.ContainsAny(name, "\\\x00") {
			return service.DocumentUpsertResult{}, fmt.Errorf("source display name is invalid")
		}
		for _, segment := range strings.Split(name, "/") {
			if segment == "" || segment == "." || segment == ".." {
				return service.DocumentUpsertResult{}, fmt.Errorf("source display name contains an invalid path segment")
			}
		}
		displayName = name
	}
	filetype := utility.FilenameType(filename)
	if filetype == utility.FileTypeOTHER {
		return service.DocumentUpsertResult{}, fmt.Errorf("document type %q is not supported", filename)
	}

	// get storage
	storageImpl := storage.GetStorageFactory().GetStorage()
	if storageImpl == nil {
		return service.DocumentUpsertResult{}, fmt.Errorf("storage not initialized")
	}

	// get content hash
	contentHash := input.SourceDocument.Fingerprint
	if contentHash == "" {
		contentHash = contentHashHex(input.SourceDocument.Blob)
	}
	// Serialize publication and all dependent side effects, including the
	// unchanged-revision path. A final fingerprint CAS cannot undo stale
	// metadata written by an earlier concurrent revision.
	unlock, err := acquireSyncDocumentLock(ctx, input.DocumentID)
	if err != nil {
		return service.DocumentUpsertResult{}, err
	}
	defer unlock()

	// if the 'file' is existing
	existing, err := s.documentDAO.GetByID(ctx, dao.DB, input.DocumentID)
	if err != nil && !errorsIsRecordNotFound(err) {
		return service.DocumentUpsertResult{}, err
	}
	if existing != nil && existing.ContentHash != nil && *existing.ContentHash == contentHash {
		// Content is unchanged but the source may have renamed the document
		// (a moved node, or a name that only now resolves), so re-align the name.
		err := withSyncDocumentPublication(ctx, input, func(ctx context.Context, tx *gorm.DB) error {
			if existing.Name == nil || *existing.Name != displayName {
				if err := s.documentDAO.UpdateByID(ctx, tx, existing.ID, map[string]any{"name": displayName}); err != nil {
					return err
				}
				existing.Name = &displayName
			}
			return nil
		})
		if err != nil {
			return service.DocumentUpsertResult{}, err
		}
		if err := s.ensureSyncDocumentPostWrite(ctx, input, existing); err != nil {
			return service.DocumentUpsertResult{}, err
		}
		return service.DocumentUpsertResult{DocID: input.DocumentID, Action: service.DocumentActionSkipped}, nil
	}

	// store location
	location := syncDocumentStagedLocation(input.SourceType, input.DocumentID, filename)
	// Object storage has no transaction to join, so the record of the write goes
	// first, as in the upload path: a process killed between the blob and the row
	// that names it leaves an intent the startup sweep removes the object from.
	// The deferred cleanup below is no substitute - a defer does not survive a kill.
	blobIntents, intentErr := blobIntentBegin(ctx, []blobIntentRow{{
		DatasetID: kb.ID,
		TenantID:  tenantID,
		Bucket:    kb.ID,
		Location:  location,
		OwnerKind: blobOwnerDocument,
	}})
	if intentErr != nil {
		return service.DocumentUpsertResult{}, fmt.Errorf("record the staged blob of %s: %w", input.DocumentID, intentErr)
	}
	cleanupLocation := true
	defer func() {
		if !cleanupLocation {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupBatchTimeout)
		defer cancel()
		// A downstream failure can leave the staged key published. Only remove it
		// when the database confirms it is no longer referenced.
		current, lookupErr := s.documentDAO.GetByID(cleanupCtx, dao.DB, input.DocumentID)
		if lookupErr != nil && !errorsIsRecordNotFound(lookupErr) {
			return
		}
		if current != nil && current.Location != nil && *current.Location == location {
			// Published: the commit that did it settled the intent. Leave both.
			return
		}
		if rmErr := storage.RemoveBlob(cleanupCtx, storageImpl, kb.ID, location); rmErr != nil {
			// The object may still be there, so its intent stays for the sweep:
			// dropping the record now would leave a blob nothing can find again.
			common.Warn("SyncDocument: failed to remove the abandoned staged blob, keeping its intent",
				zap.String("docID", input.DocumentID),
				zap.String("location", location),
				zap.Error(rmErr))
			return
		}
		blobIntentDiscard(cleanupCtx, blobIntents)
	}()
	if err = storageImpl.Put(ctx, kb.ID, location, input.SourceDocument.Blob); err != nil {
		cleanupLocation = false
		// A failed put leaves no object, so the intent describes nothing.
		blobIntentDiscard(ctx, blobIntents)
		return service.DocumentUpsertResult{}, err
	}

	// not existing, insert a new 'file'
	if existing == nil {
		result, insertErr := s.insertSyncDocument(ctx, input, filename, displayName, location, string(filetype), contentHash, tenantID, blobIntents)
		if insertErr == nil {
			cleanupLocation = false
		}
		return result, insertErr
	}
	// just update the file
	result, updateErr := s.updateSyncDocument(ctx, input, existing, filename, displayName, location, string(filetype), contentHash, blobIntents)
	if updateErr == nil {
		cleanupLocation = false
	}
	return result, updateErr
}

// insertSyncDocument inserts a new synced document and file-manager link, retiring
// the intents of the object it names inside the same transaction.
func (s *DocumentService) insertSyncDocument(ctx context.Context, input service.DocumentUpsertInput, filename, displayName, location, filetype, contentHash, tenantID string, blobIntents []string) (service.DocumentUpsertResult, error) {
	// The settings and values the document is created with are recorded under the
	// upload version this request allocates at the end (see InsertDocument and
	// afterSyncDocumentUpsert): the sink holds them until the number exists.
	ctx = datasetversion.WithStateSink(ctx)
	// base info
	kb := &input.TaskContext.Knowledgebase
	kbFolder, err := s.ensureKBFolder(ctx, kb, tenantID)
	if err != nil {
		return service.DocumentUpsertResult{}, err
	}

	// create the 'doc'
	selection, parserConfig := resolveDocumentParser(ctx, kb, filename, utility.FileType(filetype), kb.ParserConfig)
	doc := s.newDatasetDocument(kb, tenantID, filename, "", filetype, selection, parserConfig, input.SourceType, int64(len(input.SourceDocument.Blob)), input.SourceDocument.Blob)
	if ownerID := strings.TrimSpace(kb.CreatedBy); ownerID != "" {
		doc.CreatedBy = ownerID
	}
	doc.ID = input.DocumentID
	doc.Name = &displayName
	// A fingerprint is acknowledged only after all dependent work succeeds.
	doc.ContentHash = nil

	// The row, its location, the file-manager link and the version that records
	// the addition commit together. A synced document is an added document: the
	// dataset's history should show that its content grew even when nobody
	// uploaded it by hand, and a version that cannot be written must take the row
	// with it rather than leave content no restore can reach.
	err = withSyncDocumentPublication(ctx, input, func(ctx context.Context, tx *gorm.DB) error {
		if err := s.insertDocumentTx(ctx, tx, doc); err != nil {
			return err
		}
		if err := s.publishSyncDocumentTx(ctx, tx, doc, location); err != nil {
			return err
		}
		if err := s.addFileFromKBTx(ctx, tx, doc, kbFolder.ID, kb.TenantID, kbFolder.UserID); err != nil {
			return err
		}
		version, verr := datasetversion.RecordContentVersionChanges(ctx, tx, kb.ID, entity.DatasetVersionKindUpload,
			[]entity.DatasetVersionChange{documentVersionChange(entity.DatasetVersionChangeActionAdd, doc)})
		if verr != nil {
			return verr
		}
		if err := datasetversion.FlushStates(ctx, tx, kb.ID, version); err != nil {
			return err
		}
		// The row that names this object is in this commit, so retiring the
		// intent here is what makes "recorded" mean "the document exists".
		return blobIntentRecord(ctx, tx, blobIntents)
	})
	if err != nil {
		return service.DocumentUpsertResult{}, err
	}
	// write metadata and do `auto_parse` (or not): the store and the task queue
	// are outside the transaction, so they follow the commit.
	if err = s.afterSyncDocumentUpsert(ctx, input, doc, false, contentHash); err != nil {
		return service.DocumentUpsertResult{}, err
	}

	return service.DocumentUpsertResult{DocID: doc.ID, Action: service.DocumentActionAdded}, nil
}

// updateSyncDocument updates an existing synced document and file-manager row. The
// intents of the new object are retired by the transaction that publishes the
// location, which is the commit that makes them true.
func (s *DocumentService) updateSyncDocument(ctx context.Context, input service.DocumentUpsertInput, doc *entity.Document, filename, displayName, location, filetype, contentHash string, blobIntents []string) (service.DocumentUpsertResult, error) {
	previousSource := *doc
	suffix := strings.TrimPrefix(strings.ToLower(filepath.Ext(filename)), ".")
	updates := map[string]any{
		"name":        displayName,
		"size":        int64(len(input.SourceDocument.Blob)),
		"type":        filetype,
		"suffix":      suffix,
		"source_type": input.SourceType,
	}
	if err := withSyncDocumentPublication(ctx, input, func(ctx context.Context, tx *gorm.DB) error {
		if err := s.documentDAO.UpdateByID(ctx, tx, doc.ID, updates); err != nil {
			return err
		}
		if err := s.publishSyncDocumentTx(ctx, tx, doc, location); err != nil {
			return err
		}
		return blobIntentRecord(ctx, tx, blobIntents)
	}); err != nil {
		return service.DocumentUpsertResult{}, err
	}
	doc.Name = &displayName
	doc.Size = int64(len(input.SourceDocument.Blob))
	doc.Type = filetype
	doc.Suffix = suffix
	doc.SourceType = input.SourceType
	cleanupPreviewArtifacts(ctx, &previousSource)
	// update new updated file
	if err := s.updateSyncDocumentFile(ctx, input, doc); err != nil {
		return service.DocumentUpsertResult{}, err
	}
	// write metadata and do `auto_parse`
	if err := s.afterSyncDocumentUpsert(ctx, input, doc, true, contentHash); err != nil {
		return service.DocumentUpsertResult{}, err
	}
	return service.DocumentUpsertResult{DocID: doc.ID, Action: service.DocumentActionUpdated}, nil
}

func withSyncDocumentPublication(ctx context.Context, input service.DocumentUpsertInput, write func(context.Context, *gorm.DB) error) error {
	if input.IdentityPolicy != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	return dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if input.IdentityPolicy != nil {
			if err := input.IdentityPolicy.GuardPublication(ctx, tx, input.SourceDocument.SourceID, input.DocumentID); err != nil {
				return err
			}
		}
		if err := write(ctx, tx); err != nil {
			return err
		}
		if input.IdentityPolicy != nil {
			return input.IdentityPolicy.BindPublication(ctx, tx, input.SourceDocument.SourceID, input.DocumentID)
		}
		return nil
	})
}

// publishSyncDocumentTx points a synced document at its new blob inside the
// caller's transaction, so the insertion that records the version can carry the
// location with it.
func (s *DocumentService) publishSyncDocumentTx(ctx context.Context, tx *gorm.DB, doc *entity.Document, location string) error {
	// Invalidate the old fingerprint atomically with the location change so
	// runners and connectors cannot skip an incompletely processed revision.
	contentHash := ""
	if err := s.documentDAO.UpdateByID(ctx, tx, doc.ID, map[string]interface{}{
		"location":     location,
		"content_hash": contentHash,
	}); err != nil {
		return err
	}
	doc.Location = &location
	doc.ContentHash = &contentHash
	return nil
}

// storeSyncedDocumentMetadata writes the metadata a connector supplied and
// records the types it introduced. A source cannot be asked to match the
// dataset's field types, so a value they cannot hold is dropped rather than
// failing the sync (see coerceSyncedDocumentMetadata).
func (s *DocumentService) storeSyncedDocumentMetadata(ctx context.Context, doc *entity.Document, meta map[string]any, tenantID string) error {
	coerced := s.coerceSyncedDocumentMetadata(ctx, doc.KbID, meta)
	if len(coerced) == 0 {
		return nil
	}
	if err := s.SetDocumentMetadata(ctx, doc.ID, coerced); err != nil {
		return err
	}
	// The fields this sync introduced are recorded like any other write's, so the
	// next write of the field is held to the same contract.
	if strings.TrimSpace(tenantID) == "" {
		return nil
	}
	if err := s.RecordMetadataFieldTypes(ctx, doc.KbID, tenantID, coerced); err != nil {
		common.Warn("synced metadata: record the field types failed",
			zap.String("docID", doc.ID), zap.Error(err))
	}
	return nil
}

// afterSyncDocumentUpsert writes metadata and optionally enqueues parsing.
func (s *DocumentService) afterSyncDocumentUpsert(ctx context.Context, input service.DocumentUpsertInput, doc *entity.Document, rerun bool, contentHash string) error {
	// write metadata
	if len(input.SourceDocument.Metadata) > 0 && s.docEngine != nil {
		if err := s.storeSyncedDocumentMetadata(ctx, doc, input.SourceDocument.Metadata, input.TaskContext.Connector.TenantID); err != nil {
			return err
		}
	}
	// do auto_parse if enabled
	if input.AutoParse {
		parseCtx, err := syncDocumentParseContext(ctx, input.TaskContext)
		if err != nil {
			return err
		}
		if err := s.StartParseDocuments(parseCtx, doc, &input.TaskContext.Knowledgebase, StartParseOptions{RerunWithDelete: rerun}); err != nil {
			return err
		}
	}
	// Defend against non-sync writers replacing the document while metadata
	// or parsing was being prepared. Never acknowledge another blob's hash.
	ackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupBatchTimeout)
	defer cancel()
	result := dao.DB.WithContext(ackCtx).Model(&entity.Document{}).
		Where("id = ? AND location = ?", doc.ID, doc.Location).
		Updates(map[string]interface{}{"content_hash": contentHash})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("synced document %s changed before its fingerprint was committed", doc.ID)
	}
	doc.ContentHash = &contentHash
	return nil
}

// ensureSyncDocumentPostWrite retries dependent work before an unchanged document is skipped.
func (s *DocumentService) ensureSyncDocumentPostWrite(ctx context.Context, input service.DocumentUpsertInput, doc *entity.Document) error {
	if err := s.updateSyncDocumentFile(ctx, input, doc); err != nil {
		return err
	}
	if len(input.SourceDocument.Metadata) > 0 && s.docEngine != nil {
		if err := s.storeSyncedDocumentMetadata(ctx, doc, input.SourceDocument.Metadata, input.TaskContext.Connector.TenantID); err != nil {
			return err
		}
	}
	if !input.AutoParse {
		return nil
	}
	task, err := s.ingestionTaskDAO.GetByDocumentID(ctx, dao.DB, doc.ID)
	if err != nil {
		return err
	}
	if task != nil {
		return nil
	}
	parseCtx, err := syncDocumentParseContext(ctx, input.TaskContext)
	if err != nil {
		return err
	}
	return s.StartParseDocuments(parseCtx, doc, &input.TaskContext.Knowledgebase, StartParseOptions{})
}

// updateSyncDocumentFile updates the file-manager row linked to a synced document.
func (s *DocumentService) updateSyncDocumentFile(ctx context.Context, input service.DocumentUpsertInput, doc *entity.Document) error {
	mappings, err := s.file2DocumentDAO.GetByDocumentID(ctx, dao.DB, doc.ID)
	if err != nil {
		return err
	}

	// no updates
	if len(mappings) == 0 || mappings[0].FileID == nil {
		kbFolder, folderErr := s.ensureKBFolder(ctx, &input.TaskContext.Knowledgebase, input.TaskContext.Connector.TenantID)
		if folderErr != nil {
			return folderErr
		}
		return s.addFileFromKB(ctx, doc, kbFolder.ID, input.TaskContext.Knowledgebase.TenantID, kbFolder.UserID)
	}

	name := ""
	if doc.Name != nil {
		name = *doc.Name
	}

	location := ""
	if doc.Location != nil {
		location = *doc.Location
	}

	return s.fileDAO.UpdateByID(ctx, dao.DB, *mappings[0].FileID, map[string]interface{}{
		"name":     name,
		"location": location,
		"size":     doc.Size,
		"type":     doc.Type,
	})
}

// syncDocumentFilename returns a bounded filename for a synced source document.
func syncDocumentFilename(name, extension, fallback string) string {
	name = strings.TrimSpace(syncFilenameUnsafeRE.ReplaceAllString(name, "_"))
	if name == "" {
		name = strings.TrimSpace(syncFilenameUnsafeRE.ReplaceAllString(fallback, "_"))
	}
	if name == "" {
		name = "document"
	}

	extension = strings.TrimSpace(extension)
	if extension == "" {
		extension = ".txt"
	}

	if !strings.HasPrefix(extension, ".") {
		extension = "." + extension
	}
	if !strings.HasSuffix(strings.ToLower(name), strings.ToLower(extension)) {
		name += extension
	}

	return utility.TruncateFilename(name, 255)
}

// syncDocumentStagedLocation returns a unique object-storage key for unpublished synced content.
func syncDocumentStagedLocation(sourceType, docID, filename string) string {
	ext := filepath.Ext(filename)
	sourceType = strings.Trim(strings.ReplaceAll(sourceType, "/", "_"), "_")
	if sourceType == "" {
		sourceType = "sync"
	}
	return fmt.Sprintf("sync/%s/.staged/%s/%s%s", sourceType, common.GenerateToken(), docID, ext)
}

// errorsIsRecordNotFound reports whether an error is GORM's not-found error.
func errorsIsRecordNotFound(err error) bool {
	return errors.Is(err, gorm.ErrRecordNotFound)
}
