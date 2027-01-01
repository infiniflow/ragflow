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

package document

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"ragflow/internal/common"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/service/datasetversion"
	"ragflow/internal/storage"
	"ragflow/internal/transaction"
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

// syncWrite is what one upsert stores about a document's bytes.
type syncWrite struct {
	// reference means the bytes stay at the source: nothing is written to
	// object storage, Location stays empty, and the source locator is
	// published instead.
	reference   bool
	locator     string
	dir         string
	location    string
	fingerprint string
}

// syncDocumentSourceDir returns the folder part of a source locator. The empty
// string means the source root.
func syncDocumentSourceDir(locator string) string {
	if i := strings.LastIndex(locator, "/"); i > 0 {
		return locator[:i]
	}
	return ""
}

// syncDocumentSize returns the size the connector reported, falling back to the
// fetched blob for sources that only send bytes.
func syncDocumentSize(input service.DocumentUpsertInput) int64 {
	if input.SourceDocument.SizeBytes > 0 {
		return input.SourceDocument.SizeBytes
	}
	if input.SourceDocument.Blob != nil {
		return int64(len(input.SourceDocument.Blob))
	}
	return 0
}

// syncDocumentUnchanged reports whether the stored row already describes this
// source revision, at this address.
func syncDocumentUnchanged(doc *entity.Document, w syncWrite) bool {
	if doc == nil {
		return false
	}
	if w.reference {
		if doc.SourceLocator == nil || *doc.SourceLocator != w.locator {
			return false
		}
		// source_revision records the source side; content_hash is the
		// acknowledgement that file maintenance and parse preparation finished.
		// A crash between them must be retried, not skipped as unchanged.
		if doc.ContentHash == nil || *doc.ContentHash != w.fingerprint {
			return false
		}
		return doc.SourceRevision != nil && *doc.SourceRevision == w.fingerprint
	}
	return doc.ContentHash != nil && *doc.ContentHash == w.fingerprint
}

// syncDocumentMoved reports whether the row describes the same revision at a
// different address. Only reference documents can move: a copy's address is
// generated per write.
func syncDocumentMoved(doc *entity.Document, w syncWrite) bool {
	if doc == nil || !w.reference {
		return false
	}
	if doc.ContentHash == nil || *doc.ContentHash != w.fingerprint {
		return false
	}
	if doc.SourceRevision == nil || *doc.SourceRevision != w.fingerprint {
		return false
	}
	return doc.SourceLocator == nil || *doc.SourceLocator != w.locator
}

// applySyncDocumentMove re-points a moved document without re-parsing it. The
// file-manager row follows: it moves into the folder that mirrors the new path,
// so the tree the user browses is the tree on disk.
func (s *DocumentService) applySyncDocumentMove(ctx context.Context, input service.DocumentUpsertInput, doc *entity.Document, filename string, w syncWrite) error {
	kb := &input.TaskContext.Knowledgebase
	kbFolder, err := s.ensureKBFolder(ctx, kb, input.TaskContext.Connector.TenantID)
	if err != nil {
		return err
	}
	// The document address and its file-manager row commit together: a crash
	// between them would leave the next scan seeing the new address as already
	// current and never move the mirror row.
	return withSyncDocumentPublication(ctx, input, func(ctx context.Context, tx *gorm.DB) error {
		if err := s.documentDAO.UpdateByID(ctx, tx, doc.ID, map[string]any{
			"name":           filename,
			"source_locator": w.locator,
			"source_dir":     w.dir,
		}); err != nil {
			return err
		}
		doc.Name = &filename
		locator := w.locator
		dir := w.dir
		doc.SourceLocator = &locator
		doc.SourceDir = &dir
		if err := s.updateSyncDocumentFileTx(ctx, tx, input, doc); err != nil {
			return err
		}
		return s.fileDAO.MoveMirrorFile(ctx, tx, doc, kbFolder.ID, kb.TenantID, kbFolder.UserID)
	})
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
	if filetype == utility.FileTypeOTHER || rejectSyncVideoForLocalFolder(input.TaskContext.Connector.Source, filename) {
		return service.DocumentUpsertResult{}, fmt.Errorf("%w: %q", service.ErrUnsupportedDocumentType, filename)
	}

	// What this revision looks like on the source side.
	w := syncWrite{fingerprint: input.SourceDocument.Fingerprint}
	if w.fingerprint == "" {
		w.fingerprint = contentHashHex(input.SourceDocument.Blob)
	}
	w.reference = input.ImportMode == entity.ImportModeReference
	if w.reference {
		// The locator is the path itself: trimming it would collapse
		// " report.md" into "report.md" and read another file. Only an actually
		// empty value is missing.
		w.locator = input.SourceDocument.Locator
		w.dir = syncDocumentSourceDir(w.locator)
		if w.locator == "" {
			return service.DocumentUpsertResult{}, fmt.Errorf("reference import needs a source locator for %s", input.DocumentID)
		}
	}

	if w.reference {
		// Admission uses the size the scanner reported; a file that grows after
		// scanning is still stopped by the read-side limit in OpenLocator.
		if size := syncDocumentSize(input); size > 0 {
			if limit := syncDocumentMaxBytes(input.TaskContext.Connector.Config); limit > 0 && size > limit {
				return service.DocumentUpsertResult{}, fmt.Errorf("%w: %s is %d bytes (limit %d)", service.ErrSourceDocumentTooLarge, w.locator, size, limit)
			}
		}
	}

	// get storage (only the copy path writes to it)
	storageImpl := storage.GetStorageFactory().GetStorage()
	if !w.reference && storageImpl == nil {
		return service.DocumentUpsertResult{}, fmt.Errorf("storage not initialized")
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
	if syncDocumentUnchanged(existing, w) {
		// Nothing changed at the source. The display name may still have moved
		// (a folder rename), so re-align it without touching parse results.
		err := withSyncDocumentPublication(ctx, input, func(ctx context.Context, tx *gorm.DB) error {
			updates := map[string]any{}
			if existing.Name == nil || *existing.Name != displayName {
				updates["name"] = displayName
				existing.Name = &displayName
			}
			// Align the folder column with the locator: rows written before the
			// column existed (or before a rename) would otherwise stay behind.
			if w.reference && (existing.SourceDir == nil || *existing.SourceDir != w.dir) {
				updates["source_dir"] = w.dir
				dir := w.dir
				existing.SourceDir = &dir
			}
			if len(updates) > 0 {
				if err := s.documentDAO.UpdateByID(ctx, tx, existing.ID, updates); err != nil {
					return err
				}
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
	if syncDocumentMoved(existing, w) {
		// Same revision, different path: the source renamed or moved the file.
		// Update the address without discarding healthy chunks and vectors; if
		// the previous parse failed, the retry check below can still enqueue it.
		if err := s.applySyncDocumentMove(ctx, input, existing, filename, w); err != nil {
			return service.DocumentUpsertResult{}, err
		}
		if input.AutoParse {
			task, taskErr := s.ingestionTaskDAO.GetByDocumentID(ctx, dao.DB, existing.ID)
			if taskErr != nil {
				return service.DocumentUpsertResult{}, taskErr
			}
			if err := s.retryFailedSyncParseIfNeeded(ctx, input, existing, task); err != nil {
				return service.DocumentUpsertResult{}, err
			}
		}
		return service.DocumentUpsertResult{DocID: input.DocumentID, Action: service.DocumentActionUpdated}, nil
	}

	// A copy is staged under a unique key, recorded as an intent before the
	// write. Reference imports publish an address instead and never touch
	// storage, so neither the intent nor the cleanup below applies to them.
	var location string
	var blobIntents []string
	cleanupLocation := false
	if !w.reference {
		location = syncDocumentStagedLocation(input.SourceType, input.DocumentID, filename)
		w.location = location
		blobIntents, err = blobIntentBegin(ctx, []blobIntentRow{{
			DatasetID: kb.ID,
			TenantID:  tenantID,
			Bucket:    kb.ID,
			Location:  location,
			OwnerKind: blobOwnerDocument,
		}})
		if err != nil {
			return service.DocumentUpsertResult{}, fmt.Errorf("record the staged blob of %s: %w", input.DocumentID, err)
		}
		// Object storage has no transaction to join, so the record of the write
		// goes first, as in the upload path: a process killed between the blob
		// and the row that names it leaves an intent the startup sweep removes
		// the object from. The deferred cleanup below is no substitute - a defer
		// does not survive a kill.
		cleanupLocation = true
		defer func() {
			if !cleanupLocation {
				return
			}
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupBatchTimeout)
			defer cancel()
			// A downstream failure can leave the staged key published. Only
			// remove it when the database confirms it is no longer referenced.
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
	}

	// not existing, insert a new 'file'
	if existing == nil {
		result, insertErr := s.insertSyncDocument(ctx, input, filename, displayName, w, string(filetype), w.fingerprint, tenantID, blobIntents)
		if insertErr == nil {
			cleanupLocation = false
		}
		return result, insertErr
	}
	// just update the file
	result, updateErr := s.updateSyncDocument(ctx, input, existing, filename, displayName, w, string(filetype), w.fingerprint, blobIntents)
	if updateErr == nil {
		cleanupLocation = false
	}
	return result, updateErr
}

// insertSyncDocument inserts a new synced document and file-manager link, retiring
// the intents of the object it names inside the same transaction.
func (s *DocumentService) insertSyncDocument(ctx context.Context, input service.DocumentUpsertInput, filename, displayName string, w syncWrite, filetype, contentHash, tenantID string, blobIntents []string) (service.DocumentUpsertResult, error) {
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
	doc := s.newDatasetDocument(kb, tenantID, filename, "", filetype, selection, parserConfig, input.SourceType, syncDocumentSize(input), input.SourceDocument.Blob)
	if ownerID := strings.TrimSpace(kb.CreatedBy); ownerID != "" {
		doc.CreatedBy = ownerID
	}
	doc.ID = input.DocumentID
	doc.Name = &displayName
	// A fingerprint is acknowledged only after all dependent work succeeds.
	doc.ContentHash = nil

	// The row, its address, the file-manager link and the version that records
	// the addition commit together. A synced document is an added document: the
	// dataset's history should show that its content grew even when nobody
	// uploaded it by hand, and a version that cannot be written must take the row
	// with it rather than leave content no restore can reach.
	if err = withSyncDocumentPublication(ctx, input, func(ctx context.Context, tx *gorm.DB) error {
		if err := s.insertDocumentTx(ctx, tx, doc); err != nil {
			return err
		}
		if err := s.publishSyncDocumentTx(ctx, tx, doc, w); err != nil {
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
	}); err != nil {
		return service.DocumentUpsertResult{}, err
	}
	// write metadata and do `auto_parse` (or not): the store and the task queue
	// are outside the transaction, so they follow the commit.
	if err = s.afterSyncDocumentUpsert(ctx, input, doc, false, contentHash, w); err != nil {
		return service.DocumentUpsertResult{}, err
	}

	return service.DocumentUpsertResult{DocID: doc.ID, Action: service.DocumentActionAdded}, nil
}

// updateSyncDocument updates an existing synced document and file-manager row. The
// intents of the new object are retired by the transaction that publishes the
// address, which is the commit that makes them true.
func (s *DocumentService) updateSyncDocument(ctx context.Context, input service.DocumentUpsertInput, doc *entity.Document, filename, displayName string, w syncWrite, filetype, contentHash string, blobIntents []string) (service.DocumentUpsertResult, error) {
	previousSource := *doc
	suffix := strings.TrimPrefix(strings.ToLower(filepath.Ext(filename)), ".")
	size := syncDocumentSize(input)
	updates := map[string]any{
		"name":        displayName,
		"size":        size,
		"type":        filetype,
		"suffix":      suffix,
		"source_type": input.SourceType,
	}
	if err := withSyncDocumentPublication(ctx, input, func(ctx context.Context, tx *gorm.DB) error {
		if err := s.documentDAO.UpdateByID(ctx, tx, doc.ID, updates); err != nil {
			return err
		}
		if err := s.publishSyncDocumentTx(ctx, tx, doc, w); err != nil {
			return err
		}
		return blobIntentRecord(ctx, tx, blobIntents)
	}); err != nil {
		return service.DocumentUpsertResult{}, err
	}

	doc.Name = &displayName
	doc.Size = size
	doc.Type = filetype
	doc.Suffix = suffix
	doc.SourceType = input.SourceType

	cleanupPreviewArtifacts(ctx, &previousSource)
	// update new updated file
	if err := s.updateSyncDocumentFile(ctx, input, doc); err != nil {
		return service.DocumentUpsertResult{}, err
	}
	// A changed revision can also change the directory. The file-manager row
	// mirrors the source path, so it must follow the move here too, not only on
	// the pure-rename branch.
	if w.reference && (previousSource.SourceLocator == nil || *previousSource.SourceLocator != w.locator) {
		kb := &input.TaskContext.Knowledgebase
		kbFolder, folderErr := s.ensureKBFolder(ctx, kb, input.TaskContext.Connector.TenantID)
		if folderErr != nil {
			return service.DocumentUpsertResult{}, folderErr
		}
		if err := s.fileDAO.MoveMirrorFile(ctx, dao.DB, doc, kbFolder.ID, kb.TenantID, kbFolder.UserID); err != nil {
			return service.DocumentUpsertResult{}, err
		}
	}
	// write metadata and do `auto_parse`
	if err := s.afterSyncDocumentUpsert(ctx, input, doc, true, contentHash, w); err != nil {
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
		if tx.Dialector.Name() == "sqlite" {
			// SQLite ignores FOR UPDATE: take the writer lock before
			// GuardPublication and the write closure read, so deferred snapshot
			// upgrades cannot fail with SQLITE_BUSY / SQLITE_BUSY_SNAPSHOT.
			if err := tx.Exec("UPDATE document SET id = id WHERE id = ?", input.DocumentID).Error; err != nil {
				return err
			}
		}
		connector := input.TaskContext.Connector
		if strings.EqualFold(connector.Source, "sharepoint") {
			current, err := transaction.LockConnectorRevision(ctx, tx, connector.ID)
			if err != nil {
				return err
			}
			if current.ConfigRevision != connector.ConfigRevision {
				return errors.New("SharePoint configuration changed before publication")
			}
		}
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

// publishSyncDocumentTx points a synced document at its new address inside the
// caller's transaction, so the insertion that records the version can carry it.
func (s *DocumentService) publishSyncDocumentTx(ctx context.Context, tx *gorm.DB, doc *entity.Document, w syncWrite) error {
	// Invalidate the old fingerprint atomically with the address change so
	// runners and connectors cannot skip an incompletely processed revision.
	contentHash := ""
	updates := map[string]interface{}{"content_hash": contentHash}
	if w.reference {
		updates["source_locator"] = w.locator
		updates["source_dir"] = w.dir
		updates["location"] = nil
		// source_revision is the completion acknowledgement written by
		// afterSyncDocumentUpsert after file maintenance and parse preparation.
		// Writing it here would make a failed later step look unchanged to the
		// next scan, so that step would never be retried.
	} else {
		updates["location"] = w.location
	}
	if err := s.documentDAO.UpdateByID(ctx, tx, doc.ID, updates); err != nil {
		return err
	}
	doc.ContentHash = &contentHash
	if w.reference {
		locator := w.locator
		dir := w.dir
		doc.SourceLocator = &locator
		doc.SourceDir = &dir
		doc.Location = nil
	} else {
		location := w.location
		doc.Location = &location
	}
	return nil
}

// storeSyncedDocumentMetadata writes the metadata a connector supplied and
// records the types it introduced. A source cannot be asked to match the
// dataset's field types, so a value they cannot hold is dropped rather than
// failing the sync (see ConformProducedMetadata).
//
// A dropped value counts as not sent. The write replaces the metadata of the
// document, so a field that is not sent loses its old value. A source that sends
// no metadata at all leaves the stored metadata as it is, and so does one whose
// values are all dropped.
func (s *DocumentService) storeSyncedDocumentMetadata(ctx context.Context, doc *entity.Document, meta map[string]any, tenantID string) error {
	coerced := s.ConformProducedMetadata(ctx, doc.KbID, meta)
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
func (s *DocumentService) afterSyncDocumentUpsert(ctx context.Context, input service.DocumentUpsertInput, doc *entity.Document, rerun bool, contentHash string, w syncWrite) error {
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
	// or parsing was being prepared. Never acknowledge another revision's hash.
	ackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupBatchTimeout)
	defer cancel()
	ack := dao.DB.WithContext(ackCtx).Model(&entity.Document{}).Where("id = ?", doc.ID)
	ackUpdates := map[string]interface{}{"content_hash": contentHash}
	if w.reference {
		// location is NULL for a reference document, and "location = NULL" is
		// never true in SQL, so the CAS keys on the locator instead.
		ack = ack.Where("source_locator = ?", w.locator)
		ackUpdates["source_revision"] = w.fingerprint
	} else {
		ack = ack.Where("location = ?", w.location)
	}
	result := ack.Updates(ackUpdates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("synced document %s changed before its fingerprint was committed", doc.ID)
	}
	doc.ContentHash = &contentHash
	if w.reference {
		revision := w.fingerprint
		locator := w.locator
		doc.SourceRevision = &revision
		doc.SourceLocator = &locator
	}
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
	return s.retryFailedSyncParseIfNeeded(ctx, input, doc, task)
}

// retryFailedSyncParseIfNeeded enqueues parsing for an unchanged or moved
// document when it has no task row yet, or when its last parse ended FAILED and
// the retry cooldown has elapsed. Tasks in any other state, and FAILED tasks
// still inside their cooldown, are left untouched.
func (s *DocumentService) retryFailedSyncParseIfNeeded(ctx context.Context, input service.DocumentUpsertInput, doc *entity.Document, task *entity.IngestionTask) error {
	if !input.AutoParse {
		return nil
	}
	if task != nil && !service.ShouldRetryFailedParse(task, time.Now()) {
		return nil
	}
	parseCtx, err := syncDocumentParseContext(ctx, input.TaskContext)
	if err != nil {
		return err
	}
	// A FAILED task may have left partial chunks behind; clear them together
	// with the terminal task row so the retry runs under a fresh identity.
	//
	// Cleanup deletes the FAILED task row before purging caches and engine
	// chunks, and enqueue happens after cleanup. Clear the content_hash
	// acknowledgement first (the same contract as publishSyncDocumentTx): if
	// cleanup or enqueue fails, no FAILED row remains, so an acknowledged hash
	// would make the next scan skip the document forever. Restore it only after
	// parse enqueue succeeds, even if the caller's context was canceled meanwhile.
	previousHash := ""
	if doc.ContentHash != nil {
		previousHash = *doc.ContentHash
	}
	if err := dao.DB.WithContext(ctx).Model(&entity.Document{}).
		Where("id = ?", doc.ID).
		Update("content_hash", "").Error; err != nil {
		return err
	}
	if err := s.StartParseDocuments(parseCtx, doc, &input.TaskContext.Knowledgebase, StartParseOptions{RerunWithDelete: task != nil}); err != nil {
		return err
	}
	ackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupBatchTimeout)
	defer cancel()
	if err := dao.DB.WithContext(ackCtx).Model(&entity.Document{}).
		Where("id = ?", doc.ID).
		Update("content_hash", previousHash).Error; err != nil {
		return err
	}
	doc.ContentHash = &previousHash
	return nil
}

// updateSyncDocumentFile updates the file-manager row linked to a synced document.
func (s *DocumentService) updateSyncDocumentFile(ctx context.Context, input service.DocumentUpsertInput, doc *entity.Document) error {
	return s.updateSyncDocumentFileTx(ctx, dao.DB, input, doc)
}

func (s *DocumentService) updateSyncDocumentFileTx(ctx context.Context, db *gorm.DB, input service.DocumentUpsertInput, doc *entity.Document) error {
	mappings, err := s.file2DocumentDAO.GetByDocumentID(ctx, db, doc.ID)
	if err != nil {
		return err
	}

	// no updates
	if len(mappings) == 0 || mappings[0].FileID == nil {
		kbFolder, folderErr := s.ensureKBFolder(ctx, &input.TaskContext.Knowledgebase, input.TaskContext.Connector.TenantID)
		if folderErr != nil {
			return folderErr
		}
		return s.addFileFromKBTx(ctx, db, doc, kbFolder.ID, input.TaskContext.Knowledgebase.TenantID, kbFolder.UserID)
	}

	name := ""
	if doc.Name != nil {
		name = *doc.Name
	}

	updates := map[string]interface{}{
		"name": name,
		"size": doc.Size,
		"type": doc.Type,
	}
	// A reference document has no object key; writing an empty string there
	// would make a later cleanup try to delete "".
	if doc.Location != nil && *doc.Location != "" {
		updates["location"] = *doc.Location
	}
	if doc.SourceLocator != nil {
		updates["source_locator"] = *doc.SourceLocator
	}
	if err := s.fileDAO.UpdateByID(ctx, db, *mappings[0].FileID, updates); err != nil {
		return err
	}
	if doc.SourceLocator != nil {
		return s.fileDAO.PropagateMirrorLocator(ctx, db, *mappings[0].FileID, *doc.SourceLocator, doc.ID)
	}
	return nil
}

// syncDocumentMaxBytes reads the source's max_document_bytes setting, which is
// what the filesystem reader enforces. Missing or invalid values use the
// connector default (128 MiB).
func syncDocumentMaxBytes(config entity.ConnectorConfig) int64 {
	const defaultMax = 128 << 20
	value, ok := config["max_document_bytes"]
	if !ok {
		return defaultMax
	}
	var parsed int64
	switch typed := value.(type) {
	case int:
		parsed = int64(typed)
	case int64:
		parsed = typed
	case float64:
		parsed = int64(typed)
	case json.Number:
		if v, err := typed.Int64(); err == nil {
			parsed = v
		}
	case string:
		if v, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64); err == nil {
			parsed = v
		}
	default:
		return defaultMax
	}
	if parsed <= 0 {
		return defaultMax
	}
	return parsed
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
