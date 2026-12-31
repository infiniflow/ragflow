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
	"errors"
	"fmt"
	"sort"
	"time"

	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/knowledge_compile"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/service"
	"ragflow/internal/service/billing"
	"ragflow/internal/service/chunkversion"
	"ragflow/internal/service/datasetversion"
	"ragflow/internal/storage"
	"ragflow/internal/transaction"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ResolveDocumentBlob maps a document to the place its bytes live: an object
// in RAGFlow's storage, or a locator at a zero-copy source. Callers read the
// bytes with storage.Fetch, which handles both kinds.
func (s *DocumentService) ResolveDocumentBlob(ctx context.Context, doc *entity.Document) (storage.Ref, error) {
	if doc == nil {
		return storage.Ref{}, fmt.Errorf("document is nil")
	}
	return storage.Resolve(ctx, dao.DB, doc)
}

func (s *DocumentService) DownloadDocument(ctx context.Context, datasetID, docID string) (*DownloadDocumentResp, error) {
	if docID == "" {
		return nil, fmt.Errorf("specify document_id please")
	}
	doc, err := s.documentDAO.GetByID(ctx, dao.DB, docID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return nil, ErrDocumentNotFound
		}
		return nil, fmt.Errorf("failed to get document %s: %w", docID, err)
	}
	if doc == nil || doc.KbID != datasetID {
		return nil, ErrDocumentNotFound
	}
	ref, err := s.ResolveDocumentBlob(ctx, doc)
	if err != nil {
		return nil, err
	}

	data, err := storage.Fetch(ctx, ref)
	if err != nil {
		return nil, err
	}

	fileName := ""
	if doc.Name != nil {
		fileName = *doc.Name
	}

	return &DownloadDocumentResp{
		Data:        data,
		FileName:    fileName,
		ContentType: "application/octet-stream",
	}, nil
}

// GetDocumentByID get document by ID
func (s *DocumentService) GetDocumentByID(ctx context.Context, id string) (*DocumentResponse, error) {
	document, err := s.documentDAO.GetByID(ctx, dao.DB, id)
	if err != nil {
		return nil, err
	}

	return s.toResponse(ctx, document)
}

// UpdateDocument update document
func (s *DocumentService) UpdateDocument(ctx context.Context, id string, req *UpdateDocumentRequest) (common.ErrorCode, error) {
	if req == nil {
		return common.CodeDataError, errors.New("invalid request payload")
	}

	document, err := s.documentDAO.GetByID(ctx, dao.DB, id)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return common.CodeDataError, errors.New("document not found")
		}
		return common.CodeServerError, err
	}

	if err = validateImmutableDocumentFields(document, immutableDocumentFields{
		chunkNum:            req.ChunkNum,
		chunkNumRequestName: "chunk_num",
		tokenNum:            req.TokenNum,
		tokenNumRequestName: "token_num",
		progress:            req.Progress,
		progressMsg:         req.ProgressMsg,
	}); err != nil {
		return common.CodeDataError, err
	}

	if req.Name == nil {
		return common.CodeSuccess, nil
	}
	if code, err := s.validateDocumentName(ctx, document, *req.Name); err != nil {
		return code, err
	}
	kb, err := s.kbDAO.GetByID(ctx, dao.DB, document.KbID)
	if err != nil {
		return common.CodeServerError, err
	}
	if err = s.updateDocumentNameOnly(ctx, document, kb, *req.Name); err != nil {
		return common.CodeServerError, err
	}
	return common.CodeSuccess, nil
}

// ApplyDocCounts records a pipeline run's chunk/token/duration counts on the
// document and rolls the change into its knowledge base aggregate. It is
// idempotent per document: the document row holds this document's own counts, so
// re-applying the same run - e.g. an at-least-once task redelivery that re-runs
// the pipeline - sets the same document values and adjusts the knowledge base by
// a zero delta. It also carries a changed count (a re-parse producing a
// different result) correctly, since only the delta reaches the aggregate. The
// document row is locked so the read-modify-write of its current counts is
// atomic against a concurrent apply, and the aggregate is clamped at zero.
func (s *DocumentService) ApplyDocCounts(ctx context.Context, docID, kbID string, chunkNum, tokenNum int, duration float64) error {
	return dao.RetryWrite(ctx, func() error {
		return dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			// Lock KB before document, matching removal and settings writers.
			if err := dao.LockDatasetRow(ctx, tx, kbID); err != nil {
				return err
			}
			if tx.Dialector.Name() == "sqlite" {
				if err := tx.Exec("UPDATE document SET id = id WHERE id = ?", docID).Error; err != nil {
					return err
				}
			}
			var doc entity.Document
			if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
				Select("chunk_num", "token_num").
				Where("id = ? AND kb_id = ?", docID, kbID).
				First(&doc).Error; err != nil {
				return err
			}

			chunkDelta := int64(chunkNum) - doc.ChunkNum
			tokenDelta := int64(tokenNum) - doc.TokenNum

			// Set the document to this run's absolute counts.
			if err := tx.WithContext(ctx).Model(&entity.Document{}).
				Where("id = ? AND kb_id = ?", docID, kbID).
				Updates(map[string]interface{}{
					"chunk_num":        int64(chunkNum),
					"token_num":        int64(tokenNum),
					"process_duration": duration,
				}).Error; err != nil {
				return err
			}

			// Roll only the delta into the knowledge base aggregate; a re-applied run
			// contributes zero. Clamp at zero so a stale aggregate cannot go negative.
			if chunkDelta == 0 && tokenDelta == 0 {
				return nil
			}
			return tx.WithContext(ctx).Model(&entity.Knowledgebase{}).
				Where("id = ?", kbID).
				Updates(map[string]interface{}{
					"chunk_num": gorm.Expr("CASE WHEN chunk_num + ? >= 0 THEN chunk_num + ? ELSE 0 END", chunkDelta, chunkDelta),
					"token_num": gorm.Expr("CASE WHEN token_num + ? >= 0 THEN token_num + ? ELSE 0 END", tokenDelta, tokenDelta),
				}).Error
		})
	})
}

// UpdateRunState mirrors live progress into the document row when
// the existing progress log cannot be read. It intentionally leaves the log
// untouched so a later event can retry seeding and append it safely.
func (s *DocumentService) UpdateRunState(ctx context.Context, docID string, progress float64) error {
	updates := map[string]interface{}{
		"progress": progress,
	}
	if doc, err := s.documentDAO.GetByID(ctx, dao.DB, docID); err != nil {
		return err
	} else if doc != nil && doc.ProcessBeginAt != nil {
		duration := time.Since(*doc.ProcessBeginAt).Seconds()
		if duration < 0 {
			duration = 0
		}
		updates["process_duration"] = duration
	}
	return s.documentDAO.UpdateByID(ctx, dao.DB, docID, updates)
}

// ensureLegacyChunkBaseline captures a pre-history document's chunk baseline
// before removal or re-parse. Destructive callers refuse to overwrite or delete
// chunks when the baseline could not be recorded, so v0 stays restorable.
func (s *DocumentService) ensureLegacyChunkBaseline(ctx context.Context, doc *entity.Document, kb *entity.Knowledgebase) error {
	if s == nil || s.docEngine == nil || doc == nil || doc.ID == "" || kb == nil || kb.ID == "" {
		return nil
	}
	// Seed v0 before capture so membership in v0 can be checked before rows move.
	if err := ensureDatasetBaselineForCapture(ctx, kb.ID); err != nil {
		return fmt.Errorf("ensure the dataset baseline before capturing document %s chunks: %w", doc.ID, err)
	}
	return s.captureLegacyChunkBaseline(ctx, doc, kb)
}

// captureLegacyChunkBaseline runs only the chunk-level baseline capture, for
// callers (such as batch removal) that already ensured the v0 dataset baseline
// once for the whole batch.
func (s *DocumentService) captureLegacyChunkBaseline(ctx context.Context, doc *entity.Document, kb *entity.Knowledgebase) error {
	if s == nil || s.docEngine == nil || doc == nil || doc.ID == "" || kb == nil || kb.ID == "" {
		return nil
	}
	if err := chunkversion.EnsureLegacyBaseline(ctx, dao.DB, s.docEngine, kb, doc.ID); err != nil {
		return fmt.Errorf("capture the legacy chunk baseline of document %s before changing its chunks: %w", doc.ID, err)
	}
	return nil
}

// recordPreHistoryChunksMarker records the fallback marker when a document is
// removed without having captured chunk history.
func recordPreHistoryChunksMarker(ctx context.Context, tx *gorm.DB, doc *entity.Document) error {
	if doc == nil || doc.ChunkNum <= 0 {
		return nil
	}
	if err := chunkversion.MarkPreHistoryChunksRemoved(ctx, tx, doc.KbID, doc.ID, 0); err != nil {
		return fmt.Errorf("record the pre-history chunks marker of document %s: %w", doc.ID, err)
	}
	return nil
}

// DeleteDocument delete document — delegates to full cleanup logic.
func (s *DocumentService) DeleteDocument(ctx context.Context, id string) error {
	// The dataset is resolved before the delete: once the document row is gone
	// there is nothing left to read the owning dataset from, and the version
	// would have nowhere to attach. Its name is captured here for the same
	// reason.
	doc, _, err := s.resolveDocAndKB(ctx, id)
	if err != nil {
		return err
	}
	change := documentVersionChange(entity.DatasetVersionChangeActionDelete, doc)
	// The version is allocated inside the removal transaction, under the dataset
	// lock, so its document set and number follow the commit order of concurrent
	// document changes.
	return s.removeDocumentVersioned(ctx, id, []entity.DatasetVersionChange{change})
}

// DeleteDocuments deletes multiple documents under a dataset.
//
//	ids: specific document IDs; deleteAll: delete all docs in the dataset.
//	Returns the number of successfully deleted documents.
func (s *DocumentService) DeleteDocuments(ctx context.Context, ids []string, deleteAll bool, datasetID string) (int, error) {
	return s.deleteDocuments(ctx, ids, deleteAll, datasetID, true)
}

// DeleteDocumentsForRestore removes documents as part of a content restore
// rather than because the user asked to. The restore records the whole
// transition in its own version, so a delete version here would put a
// "documents deleted" entry in the history that no one requested, describing an
// intermediate state that never existed outside the restore. The documents are
// still removed, so the checkpoint the restore wrote can bring them back.
func (s *DocumentService) DeleteDocumentsForRestore(ctx context.Context, ids []string, datasetID string) (int, error) {
	return s.deleteDocuments(ctx, ids, false, datasetID, false)
}

func (s *DocumentService) deleteDocuments(ctx context.Context, ids []string, deleteAll bool, datasetID string, recordVersion bool) (int, error) {
	// Deleting the entire dataset requires dataset-level access; deleting
	// explicit documents also accepts direct document grants.
	if deleteAll {
		if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationDeleteContent); err != nil {
			_, permissionErr := permissionresponse.Normalize(err)
			return 0, permissionErr
		}
		if err := dao.DB.Model(&entity.Document{}).
			Where("kb_id = ?", datasetID).
			Pluck("id", &ids).Error; err != nil {
			return 0, fmt.Errorf("failed to query documents: %w", err)
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationDeleteContent); err != nil &&
		!errors.Is(err, permission.ErrPermissionDenied) && !errors.Is(err, permission.ErrMembershipNotFound) {
		_, permissionErr := permissionresponse.Normalize(err)
		return 0, permissionErr
	}

	// 3. Deduplicate (before validation so dup count doesn't matter)
	ids = common.Deduplicate(ids)

	// Validate IDs and permissions before mutating any document.
	if !deleteAll {
		documents, err := s.validateDocsInDataset(ctx, ids, datasetID)
		if err != nil {
			return 0, err
		}
		for _, doc := range documents {
			if err := service.CheckDocumentAccess(ctx, doc.ID, datasetID, permission.OperationDeleteContent); err != nil {
				_, permissionErr := permissionresponse.Normalize(err)
				return 0, permissionErr
			}
		}
	}

	// 5. Prepare every removal, then commit them together.
	//
	// Preparation is per document and tolerates a failure: it writes the restorable
	// copy and settles the task, and a document that cannot be prepared is skipped
	// rather than failing the batch. The rows themselves commit in one transaction
	// below, so a document is either gone with the version that names it or left
	// exactly as it was.
	//
	// The names are read before the rows go: the version's change set shows
	// which documents were removed, and a removed row has no name left to read.
	// The open-source build keeps no history, so it reads no names either.
	var names map[string]string
	if documentHistoryEnabled && recordVersion {
		names = documentNamesByID(ctx, dao.DB, ids)
	}

	prepared := make([]preparedRemoval, 0, len(ids))
	// Preparation holds each document's parse lock until the batch commits, so the
	// ids are sorted first: two batches covering the same documents in different
	// orders would otherwise wait on each other.
	sort.Strings(ids)
	var unlocks []func()
	releaseLocks := func() {
		for i := len(unlocks) - 1; i >= 0; i-- {
			unlocks[i]()
		}
		unlocks = nil
	}
	defer releaseLocks()

	// Ensure the dataset v0 baseline once for the whole batch instead of opening
	// an ensure transaction per document inside the loop.
	batchBaselineOK := false
	if documentHistoryEnabled && len(ids) > 0 {
		batchBaselineErr := ensureDatasetBaselineForCapture(ctx, datasetID)
		if batchBaselineErr != nil {
			common.Warn("DeleteDocuments: batch baseline ensure failed, falling back per document",
				zap.String("dataset_id", datasetID), zap.Error(batchBaselineErr))
		}
		batchBaselineOK = batchBaselineErr == nil
	}

	for _, docID := range ids {
		doc, kb, err := s.resolveDocAndKB(ctx, docID)
		if err != nil {
			common.Warn(fmt.Sprintf("DeleteDocuments: failed to load %s: %v", docID, err))
			continue
		}
		unlocks = append(unlocks, lockDocumentParse(docID))
		if documentHistoryEnabled {
			var baselineErr error
			if batchBaselineOK {
				baselineErr = s.captureLegacyChunkBaseline(ctx, doc, kb)
			} else {
				// Batch ensure failed (or docEngine is nil): keep per-document
				// ensure semantics rather than skipping v0 capture silently.
				baselineErr = s.ensureLegacyChunkBaseline(ctx, doc, kb)
			}
			if baselineErr != nil {
				// Never delete a document whose v0 chunks could not be saved; skip
				// just this document rather than failing the whole batch.
				common.Warn("DeleteDocuments: skipping document because its legacy chunk baseline could not be captured",
					zap.String("document_id", docID), zap.Error(baselineErr))
				continue
			}
		}
		removal, prepErr := s.prepareDocumentRemoval(ctx, doc, kb, taskTerminalMessageDocumentDeleted)
		if prepErr != nil {
			common.Warn(fmt.Sprintf("DeleteDocuments: failed to prepare the removal of %s: %v", docID, prepErr))
			continue
		}
		prepared = append(prepared, removal)
	}

	// One transaction for the batch: the rows and the version that names them
	// commit together, so the history never describes a removal whose rows are
	// still there and a failure leaves every row where it was. One version per
	// request, because the caller asked for one deletion - the change set names
	// the documents it took with it. A restore-driven removal writes no version:
	// the restore's own version already describes where the dataset ended up.
	removedCount := 0
	if len(prepared) > 0 {
		txErr := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			// Lock the dataset row first to keep KB -> document lock order.
			if err := dao.LockDatasetRow(ctx, tx, datasetID); err != nil {
				return err
			}
			if err := datasetversion.EnsureBaseline(ctx, tx, datasetID, ""); err != nil {
				return err
			}
			committedChanges := make([]entity.DatasetVersionChange, 0, len(prepared))
			for i := range prepared {
				current, lookupErr := s.documentDAO.GetByIDForUpdate(ctx, tx, prepared[i].doc.ID)
				if errors.Is(lookupErr, gorm.ErrRecordNotFound) {
					// Another replica already removed this document; do not roll
					// back the rest of the batch for it.
					continue
				}
				if lookupErr != nil {
					return fmt.Errorf("reload document %s during batch removal: %w", prepared[i].doc.ID, lookupErr)
				}
				if current.KbID != datasetID {
					return fmt.Errorf("document %s changed dataset during batch removal", current.ID)
				}
				if documentHistoryEnabled && recordVersion {
					if err := recordPreHistoryChunksMarker(ctx, tx, current); err != nil {
						return err
					}
				}
				fileIDs, delErr := s.deleteDocRecordWithCountersTx(ctx, tx, current, prepared[i].kb.ID, true)
				if delErr != nil {
					return delErr
				}
				prepared[i].fileIDs = fileIDs
				removedCount++
				if documentHistoryEnabled && recordVersion {
					committedChanges = append(committedChanges, entity.DatasetVersionChange{
						Entity: entity.DatasetVersionChangeEntityDocument,
						Action: entity.DatasetVersionChangeActionDelete,
						DocID:  current.ID,
						Name:   names[current.ID],
					})
				}
			}
			if documentHistoryEnabled && recordVersion {
				return recordDeleteVersionTx(ctx, tx, datasetID, committedChanges)
			}
			return nil
		})
		if txErr != nil {
			return 0, txErr
		}
	}

	// The rows are committed, so the parse locks have done their job. They are
	// released before the engine cleanup, which can take a while and has nothing
	// left to protect.
	releaseLocks()

	// The engine cleanup is best effort and never reports an error: a refusal leaves
	// chunks nothing can reach, which a later pass can count, instead of a removal
	// that is reported as not having happened while the rows are gone.
	cleanupCtx := context.WithoutCancel(ctx)
	for _, removal := range prepared {
		if engineErr := s.deleteDocEngineData(cleanupCtx, removal); engineErr != nil {
			common.Warn("document removal: the row is gone but the engine cleanup failed, leaving unreachable chunks",
				zap.String("documentID", removal.doc.ID), zap.String("kbID", removal.doc.KbID), zap.Error(engineErr))
		}
		cleanupPreviewArtifacts(cleanupCtx, removal.doc)
		s.cleanupDocumentFiles(cleanupCtx, removal.doc.KbID, removal.fileIDs)
	}

	return removedCount, nil
}

// deleteDocumentFull performs full document cleanup, for a caller that records no
// version of its own. A failure that stops the row from going - document or KB not
// found, a refused transaction - is returned; the engine cleanup after the commit is
// best effort and only warns.
//
// A build that records no version passes none: the row still commits alone, and
// the engine is still cleaned up behind it.
func (s *DocumentService) deleteDocumentFull(ctx context.Context, docID string) error {
	return s.removeDocumentVersioned(ctx, docID, nil)
}

type preparedRemoval struct {
	doc       *entity.Document
	kb        *entity.Knowledgebase
	variants  []string
	taskTypes []string
	fileIDs   []string
	images    []entity.ImageRefOwner
}

func mergeRemovalImages(initial, final []entity.ImageRefOwner) []entity.ImageRefOwner {
	if len(final) == 0 {
		return initial
	}
	seen := make(map[entity.ImageRefOwner]struct{}, len(initial)+len(final))
	for _, owner := range initial {
		seen[owner] = struct{}{}
	}
	for _, owner := range final {
		if _, ok := seen[owner]; !ok {
			initial = append(initial, owner)
			seen[owner] = struct{}{}
		}
	}
	return initial
}

// prepareDocumentRemoval settles everything that has to happen before the row is
// deleted and cannot be undone by rolling the deletion back: the restorable copy,
// the task, and an uncommitted billing hold. The caller holds the document's parse
// lock. Collect image ownership while a failed read can still leave the document retriable.
func (s *DocumentService) prepareDocumentRemoval(ctx context.Context, doc *entity.Document, kb *entity.Knowledgebase, terminalMessage string) (preparedRemoval, error) {
	// Deletion wipes engine metadata without writing a state row; pin v0 metadata
	// first for baseline documents that have never had a metadata state.
	if documentHistoryEnabled {
		if metaErr := ensureLegacyDocumentMetadataBaseline(ctx, dao.DB, s, kb.ID, []string{doc.ID}); metaErr != nil {
			common.Warn("RemoveDocument: failed to capture legacy metadata baseline before removal",
				zap.String("document_id", doc.ID), zap.Error(metaErr))
		}
	}
	// Keep the row and its files restorable before anything irreversible runs.
	// A failure aborts the delete: the content history promises this document
	// can be put back, and it cannot be if its row was never copied.
	if err := recordDocumentRemovalEE(ctx, doc, kb); err != nil {
		return preparedRemoval{}, err
	}

	// Settle and delete the task before purging its cache state. A conditional
	// delete failure leaves the document and the newly active run intact.
	if err := s.cleanupDocumentTask(ctx, doc.ID, terminalMessage); err != nil {
		return preparedRemoval{}, err
	}

	// Release an uncommitted parse hold before the document disappears.
	if billingService := billing.Get(); billingService != nil && billingService.Enabled() {
		if releaseErr := billingService.ReleaseDocumentHold(ctx, doc.ID); releaseErr != nil {
			common.Warn(fmt.Sprintf("failed to release billing hold for doc %s: %v", doc.ID, releaseErr))
		}
	}

	return s.prepareEngineRemoval(ctx, doc, kb)
}

func (s *DocumentService) prepareEngineRemoval(ctx context.Context, doc *entity.Document, kb *entity.Knowledgebase) (preparedRemoval, error) {
	variants, taskTypes, err := s.documentKnowledgeCompileTypes(ctx, kb.TenantID, kb.ID, doc.ID)
	if err != nil {
		return preparedRemoval{}, fmt.Errorf("resolve knowledge compile types for document %s: %w", doc.ID, err)
	}
	collectCtx, cancel := context.WithTimeout(ctx, cleanupBatchTimeout)
	defer cancel()
	images, err := chunkversion.CollectImageRefs(collectCtx, s.docEngine, service.IndexName(kb.TenantID), doc.KbID, doc.ID)
	if err != nil {
		return preparedRemoval{}, fmt.Errorf("collect image references for document %s: %w", doc.ID, err)
	}
	return preparedRemoval{doc: doc, kb: kb, variants: variants, taskTypes: taskTypes, images: images}, nil
}

// removeDocumentVersioned removes a document's row and history in one transaction,
// then cleans the engine up behind it.
//
// The row goes first. Both systems cannot be written in one transaction, so the
// order decides what a process that dies in between leaves behind: with the row
// first, the worst case is chunks nothing can reach any more - the document is gone
// from the list, and retrieval never looks at a document the list does not have.
// The other order leaves the reverse, a document in the list whose content is
// gone, which is what the note and its sweep existed to repair.
//
// The version commits with the row for the same reason. It is written inside the
// transaction, so a committed removal always carries the number it was made under,
// and a failure rolls both back - there is nothing left for a later repair to
// finish.
//
// The engine cleanup afterwards is best effort. Reporting its failure would be
// wrong: the document is already gone and the retry cannot reach it, so the error
// would describe a removal that did happen as one that did not.
func (s *DocumentService) removeDocumentVersioned(ctx context.Context, docID string, changes []entity.DatasetVersionChange) error {
	doc, kb, err := s.resolveDocAndKB(ctx, docID)
	if err != nil {
		return err
	}
	unlock := lockDocumentParse(docID)
	defer unlock()
	if documentHistoryEnabled {
		if err := s.ensureLegacyChunkBaseline(ctx, doc, kb); err != nil {
			return err
		}
	}

	var removal preparedRemoval
	var fileIDs []string
	connectorID, revision, scoped := service.PruneRevision(ctx)
	var task *entity.IngestionTask
	remove := func(tx *gorm.DB) error {
		// Keep KB -> document lock order.
		if err := dao.LockDatasetRow(ctx, tx, kb.ID); err != nil {
			return err
		}
		if documentHistoryEnabled {
			if err := datasetversion.EnsureBaseline(ctx, tx, kb.ID, ""); err != nil {
				return err
			}
		}
		// ApplyDocCounts may have committed new totals since resolveDocAndKB.
		// Match the document -> task lock order used when a parse starts.
		current, lookupErr := s.documentDAO.GetByIDForUpdate(ctx, tx, docID)
		if lookupErr != nil {
			return lookupErr
		}
		if current.KbID != kb.ID {
			return fmt.Errorf("document %s changed dataset during removal", docID)
		}
		if documentHistoryEnabled && len(changes) > 0 {
			if err := recordPreHistoryChunksMarker(ctx, tx, current); err != nil {
				return err
			}
		}
		if scoped {
			var taskErr error
			task, taskErr = s.ingestionTaskSvc.PruneDocumentTaskTx(ctx, tx, docID, taskTerminalMessageDocumentDeleted)
			if taskErr != nil {
				return taskErr
			}
		}
		ids, delErr := s.deleteDocRecordWithCountersTx(ctx, tx, current, kb.ID, true)
		if delErr != nil {
			return delErr
		}
		fileIDs = ids
		return recordDeleteVersionTx(ctx, tx, kb.ID, changes)
	}
	var txErr error
	if scoped {
		// Capture a fallback before committing, while scan errors are retriable.
		if documentHistoryEnabled {
			if metaErr := ensureLegacyDocumentMetadataBaseline(ctx, dao.DB, s, kb.ID, []string{doc.ID}); metaErr != nil {
				common.Warn("RemoveDocument: failed to capture legacy metadata baseline before removal",
					zap.String("document_id", doc.ID), zap.Error(metaErr))
			}
		}
		if err := recordDocumentRemovalEE(ctx, doc, kb); err != nil {
			return err
		}
		removal, err = s.prepareEngineRemoval(ctx, doc, kb)
		if err != nil {
			return err
		}
		txErr = transaction.WithConnectorRevisionLock(ctx, dao.DB, connectorID, revision, func(tx *gorm.DB, _ *entity.Connector) error { return remove(tx) })
	} else {
		removal, err = s.prepareDocumentRemoval(ctx, doc, kb, taskTerminalMessageDocumentDeleted)
		if err != nil {
			return err
		}
		txErr = dao.DB.WithContext(ctx).Transaction(remove)
	}
	if txErr != nil {
		return txErr
	}

	// Past this point the document is gone, so every step is best effort and none
	// of them reports an error. A dead client must not skip the cleanup either.
	cleanupCtx := context.WithoutCancel(ctx)
	if scoped {
		// A parse can finish after the first scan. Its task is now settled,
		// but its chunks still exist and can identify the remaining images.
		collectCtx, cancel := context.WithTimeout(cleanupCtx, cleanupBatchTimeout)
		final, collectErr := chunkversion.CollectImageRefs(collectCtx, s.docEngine, service.IndexName(kb.TenantID), kb.ID, docID)
		cancel()
		if collectErr != nil {
			common.Warn("refresh pruned document images", zap.String("documentID", docID), zap.Error(collectErr))
		}
		removal.images = mergeRemovalImages(removal.images, final)
		if task != nil {
			if err := s.purgeRemovedTask(cleanupCtx, docID, task); err != nil {
				common.Warn("purge removed task state", zap.Error(err))
			}
		}
		if b := billing.Get(); b != nil && b.Enabled() {
			if err := b.ReleaseDocumentHold(cleanupCtx, docID); err != nil {
				common.Warn("release pruned document hold", zap.Error(err))
			}
		}
	}

	// The engine rows are the only part that can be left behind: they are
	// unreachable once the list no longer shows the document, but they still
	// occupy the index. The warning is what makes the leftovers countable.
	if engineErr := s.deleteDocEngineData(cleanupCtx, removal); engineErr != nil {
		common.Warn("document removal: the row is gone but the engine cleanup failed, leaving unreachable chunks",
			zap.String("documentID", docID), zap.String("kbID", doc.KbID), zap.Error(engineErr))
	}

	// Preview artifacts are independent of the source-file cleanup. Remove them
	// before the fallible file cleanup so a file cleanup failure cannot orphan
	// them after the document row is gone.
	cleanupPreviewArtifacts(cleanupCtx, doc)

	// The mappings went with the document row, so what is left is best-effort:
	// removing the file rows and blobs no mapping references any more. A failure
	// here leaves an unreferenced file behind, which is recoverable. EE keeps the
	// blob for restore via keepFileBlobForDocumentRestore.
	s.cleanupDocumentFiles(cleanupCtx, doc.KbID, fileIDs)

	return nil
}

// RemoveDocumentKeepFile removes a document's chunks/metadata and the document
// row, decrementing the KB counters (doc_num/chunk_num/token_num), WITHOUT
// deleting the underlying file record, its storage blob, or its file2document
// mappings; the caller is responsible for cleaning up the file2document
// mappings separately.
//
// Chunk + metadata cleanup is delegated to deleteDocEngineData so the keep-
// file path matches deleteDocumentFull. The doc_deleted event is published
// from inside deleteDocEngineData; no separate PublishDeleted is needed here.
func (s *DocumentService) RemoveDocumentKeepFile(ctx context.Context, docID string) error {
	return s.removeDocumentKeepFile(ctx, docID, false)
}

// RemoveLinkedDocument retires document links atomically while retaining its file.
func (s *DocumentService) RemoveLinkedDocument(ctx context.Context, docID string) error {
	return s.removeDocumentKeepFile(ctx, docID, true)
}

func (s *DocumentService) removeDocumentKeepFile(ctx context.Context, docID string, dropMappings bool) error {
	doc, kb, err := s.resolveDocAndKB(ctx, docID)
	if err != nil {
		return err
	}
	unlock := lockDocumentParse(docID)
	defer unlock()
	if documentHistoryEnabled {
		if err := s.ensureLegacyChunkBaseline(ctx, doc, kb); err != nil {
			return err
		}
	}

	// Settle and delete the task before purging its cache state. Active workers
	// must be stopped before this path can run.
	if err := s.cleanupDocumentTask(ctx, docID, taskTerminalMessageDocumentRemoved); err != nil {
		return err
	}
	removal, err := s.prepareEngineRemoval(ctx, doc, kb)
	if err != nil {
		return err
	}
	if _, delErr := s.taskDAO.DeleteByDocIDs(ctx, dao.DB, []string{docID}); delErr != nil {
		if errors.Is(delErr, context.Canceled) || errors.Is(delErr, context.DeadlineExceeded) {
			return fmt.Errorf("RemoveDocumentKeepFile: failed to delete tasks for %s: %w", docID, delErr)
		}
		common.Warn(fmt.Sprintf("RemoveDocumentKeepFile: failed to delete tasks for %s: %v", docID, delErr))
	}
	// The row and the version commit first, exactly as in the full removal, and the
	// engine is cleaned up behind them. File Manager removes mappings with the
	// document; other callers retain them. Both paths keep the file and blob alive.
	txErr := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Keep KB -> document lock order.
		if err := dao.LockDatasetRow(ctx, tx, kb.ID); err != nil {
			return err
		}
		if documentHistoryEnabled {
			if err := datasetversion.EnsureBaseline(ctx, tx, kb.ID, ""); err != nil {
				return err
			}
		}
		current, lookupErr := s.documentDAO.GetByIDForUpdate(ctx, tx, docID)
		if lookupErr != nil {
			return fmt.Errorf("reload document %s for removal: %w", docID, lookupErr)
		}
		if current.KbID != kb.ID {
			return fmt.Errorf("document %s changed dataset during removal", docID)
		}
		if documentHistoryEnabled {
			if err := recordPreHistoryChunksMarker(ctx, tx, current); err != nil {
				return err
			}
		}
		if _, delErr := s.deleteDocRecordWithCountersTx(ctx, tx, current, kb.ID, dropMappings); delErr != nil {
			return delErr
		}
		return recordDeleteVersionTx(ctx, tx, kb.ID,
			[]entity.DatasetVersionChange{documentVersionChange(entity.DatasetVersionChangeActionDelete, doc)})
	})
	if txErr != nil {
		return txErr
	}

	cleanupCtx := context.WithoutCancel(ctx)
	// Same as the full removal: the row is gone, so a refused engine write leaves
	// unreachable chunks rather than an error the retry could act on.
	if engineErr := s.deleteDocEngineData(cleanupCtx, removal); engineErr != nil {
		common.Warn("document removal (keeping the file): the row is gone but the engine cleanup failed, leaving unreachable chunks",
			zap.String("documentID", docID), zap.String("kbID", doc.KbID), zap.Error(engineErr))
	}
	cleanupPreviewArtifacts(cleanupCtx, doc)
	return nil
}

// InsertDocument creates a document row and increments the owning KB's doc_num
// counter in a single transaction. The document's ID and timestamps are
// populated by the caller / model hooks before insertion.
func (s *DocumentService) InsertDocument(ctx context.Context, doc *entity.Document) error {
	return dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return s.insertDocumentTx(ctx, tx, doc)
	})
}

// insertDocumentTx writes the document row, the dataset counter and the parked
// first states inside the caller's transaction.
//
// The states are parked rather than written: they belong to the version that
// records the addition, and a caller that writes that version in the same
// transaction (an upload) gives them their number when it commits.
func (s *DocumentService) insertDocumentTx(ctx context.Context, tx *gorm.DB, doc *entity.Document) error {
	if err := service.RejectDatasetWriteDuringOwnershipTransfer(ctx, tx, doc.KbID); err != nil {
		return err
	}
	if doc.UserID == "" {
		doc.UserID = doc.CreatedBy
	}
	if err := tx.Create(doc).Error; err != nil {
		return fmt.Errorf("failed to create document: %w", err)
	}
	// Guard the counter bump with RowsAffected: documents.kb_id has no DB-level
	// FK, so Create can succeed against a non-existent KB and the Update would
	// then report a nil error with 0 rows touched, silently desyncing doc_num.
	// Roll the whole transaction back in that case (mirrors the counter checks
	// in deleteDocRecordWithCounters).
	result := tx.Model(&entity.Knowledgebase{}).
		Where("id = ?", doc.KbID).
		Update("doc_num", gorm.Expr("doc_num + 1"))
	if result.Error != nil {
		return fmt.Errorf("failed to increment doc_num for KB %s: %w", doc.KbID, result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("knowledgebase %s not found", doc.KbID)
	}
	if err := grantDocumentOwnerEE(ctx, tx, doc); err != nil {
		return fmt.Errorf("grant document owner: %w", err)
	}
	// The settings the document is created with are its first recorded state:
	// without them a restore to a version that predates the next edit would
	// have nothing to put back. They are parked for the version that records the
	// addition - written here they would have no number to carry.
	parkDocumentParserSettingStates(ctx, tx, []*entity.Document{doc})
	// The metadata is the other half of that first state, and it is empty: a
	// document is created without values, so a restore to the version that
	// added it has to put an empty map back instead of leaving whatever a
	// later edit wrote.
	parkDocumentMetadataState(ctx, []*entity.Document{doc})
	// The visibility the document is created with is its first status state.
	parkDocumentStatusState(ctx, []*entity.Document{doc})
	return nil
}

// UniqueDocumentName returns a non-colliding document name within the dataset,
// mirroring Python duplicate_name(DocumentService.query, name=..., kb_id=...).
// Returns an error when the existing-name lookup fails so callers never write
// blind and risk duplicated document names.
func (s *DocumentService) UniqueDocumentName(ctx context.Context, kbID, name string) (string, error) {
	return common.UniqueFileName(name, common.NameLimit255, func(candidate string) (bool, error) {
		return s.documentDAO.NameExistsInKB(ctx, dao.DB, kbID, candidate)
	})
}

// resolveDocAndKB loads the document and its knowledgebase, returning both or
// an error.
func (s *DocumentService) resolveDocAndKB(ctx context.Context, docID string) (*entity.Document, *entity.Knowledgebase, error) {
	doc, err := s.documentDAO.GetByID(ctx, dao.DB, docID)
	if err != nil {
		return nil, nil, fmt.Errorf("document not found: %w", err)
	}
	kb, err := s.kbDAO.GetByID(ctx, dao.DB, doc.KbID)
	if err != nil {
		return nil, nil, fmt.Errorf("knowledgebase not found: %w", err)
	}
	return doc, kb, nil
}

// A failed delete may have removed some rows. Recheck live owners on every exit.
func (s *DocumentService) reclaimDocumentImages(ctx context.Context, index, kbID, docID string, images []entity.ImageRefOwner) {
	if len(images) == 0 {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupBatchTimeout)
	defer cancel()
	if err := chunkversion.ReclaimImageRefs(cleanupCtx, s.docEngine, index, kbID, docID, images); err != nil {
		common.Warn("Could not reclaim document image references", zap.String("document_id", docID), zap.Error(err))
	}
}

// deleteDocEngineData removes chunks and metadata from the document engine.
func (s *DocumentService) deleteDocEngineData(ctx context.Context, removal preparedRemoval) error {
	if s.docEngine == nil {
		return nil
	}
	docID, tenantID, kbID := removal.doc.ID, removal.kb.TenantID, removal.doc.KbID
	indexName := service.IndexName(tenantID)
	defer s.reclaimDocumentImages(ctx, indexName, kbID, docID, removal.images)
	deleteCtx, cancel := context.WithTimeout(ctx, cleanupBatchTimeout)
	_, delErr := s.docEngine.DeleteChunks(deleteCtx, map[string]interface{}{"doc_id": docID}, indexName, kbID)
	if delErr != nil && deleteCtx.Err() == nil {
		// Retry once under a fresh deadline: reusing deleteCtx would start the
		// second attempt with whatever time the first attempt left over.
		retryCtx, retryCancel := context.WithTimeout(ctx, cleanupBatchTimeout)
		_, delErr = s.docEngine.DeleteChunks(retryCtx, map[string]interface{}{"doc_id": docID}, indexName, kbID)
		retryCancel()
	}
	cancel()
	if delErr != nil {
		common.Warn(fmt.Sprintf("deleteDocEngineData: failed to delete chunks for %s: %v", docID, delErr))
		return fmt.Errorf("delete chunks for document %s: %w", docID, delErr)
	}
	// The chunk history is deliberately kept: a content version recorded before
	// this delete can put the document back, and the chunks it restores are read
	// from that history. The removed-document cleanup drops both when the owner
	// deletes the removal row.
	if len(removal.variants) == 0 {
		if err := s.deleteDocumentAllMetadataInKB(ctx, docID, kbID); err != nil {
			return err
		}
		return nil
	}
	// Notify the dataset-level post-processing consumer that this document's
	// source + per-doc compiled chunks are gone. The consumer removes the
	// dataset-scoped merged products and triggers incremental re-dedup. Best-
	// effort, non-fatal: the synchronous deletion above already removed the
	// source/per-doc chunks, so the consumer only owns merged-product cleanup.
	// Bound the publish with a timeout so a stalled scheduler (MySQL/NATS) can
	// never block the document delete, which already succeeded above.
	pubCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := knowledge_compile.PublishDeleted(pubCtx, tenantID, kbID, docID, removal.variants, removal.taskTypes); err != nil {
		common.Warn(fmt.Sprintf("deleteDocEngineData: publish doc_deleted for %s failed: %v", docID, err))
	}
	if err := s.deleteDocumentAllMetadataInKB(ctx, docID, kbID); err != nil {
		return err
	}
	return nil
}

// deleteDocRecordWithCounters hard-deletes the document row and decrements the
// KB counters in a single transaction. Counters are only decremented when a
// document row was actually removed (RowsAffected > 0), guarding against
// double-decrement on retries or concurrent deletes.
//
// When dropMappings is set, the document's file2document rows are deleted in
// the same transaction and the referenced file ids are returned for the
// caller's best-effort cleanup. The mappings belong in this transaction because
// they are the only thing that keeps the file rows and their blobs reachable:
// deleting them after the document row has already committed turned a mapping
// failure into "the delete reports an error although the document is gone",
// and the retry cannot do anything about it because the row is gone.
func (s *DocumentService) deleteDocRecordWithCounters(ctx context.Context, doc *entity.Document, kbID string, dropMappings bool) ([]string, error) {
	var fileIDs []string
	err := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Keep KB -> document lock order.
		if err := dao.LockDatasetRow(ctx, tx, kbID); err != nil {
			return err
		}
		if documentHistoryEnabled {
			if err := datasetversion.EnsureBaseline(ctx, tx, kbID, ""); err != nil {
				return err
			}
		}
		var delErr error
		fileIDs, delErr = s.deleteDocRecordWithCountersTx(ctx, tx, doc, kbID, dropMappings)
		return delErr
	})
	if err != nil {
		return nil, err
	}
	return fileIDs, nil
}

// deleteDocRecordWithCountersTx is the row work without a transaction of its own,
// for the removals that must commit the row together with the version that names
// it. A removal commits the row first now: the engine is cleaned up after the
// commit, so the row and its history are the only things that have to agree
// atomically.
func (s *DocumentService) deleteDocRecordWithCountersTx(ctx context.Context, tx *gorm.DB, doc *entity.Document, kbID string, dropMappings bool) ([]string, error) {
	if err := service.RejectDatasetWriteDuringOwnershipTransfer(ctx, tx, kbID); err != nil {
		return nil, err
	}
	var fileIDs []string
	if dropMappings {
		mappings, mapErr := s.file2DocumentDAO.GetByDocumentID(ctx, tx, doc.ID)
		if mapErr != nil {
			return nil, fmt.Errorf("load the file mappings of document %s: %w", doc.ID, mapErr)
		}
		fileIDs = uniqueFileIDs(mappings)
	}

	result := tx.Where("id = ?", doc.ID).Delete(&entity.Document{})
	if result.Error != nil {
		return nil, fmt.Errorf("failed to delete document %s: %w", doc.ID, result.Error)
	}

	if result.RowsAffected > 0 {
		result = tx.Model(&entity.Knowledgebase{}).
			Where("id = ?", kbID).
			Updates(map[string]interface{}{
				"doc_num":   gorm.Expr("doc_num - 1"),
				"chunk_num": gorm.Expr("chunk_num - ?", doc.ChunkNum),
				"token_num": gorm.Expr("token_num - ?", doc.TokenNum),
			})
		if result.Error != nil {
			return nil, fmt.Errorf("failed to decrement counters for KB %s: %w", kbID, result.Error)
		}
		if result.RowsAffected == 0 {
			return nil, fmt.Errorf("knowledgebase %s not found", kbID)
		}
	}

	if dropMappings {
		// Idempotent, and still right when the row was already gone: the
		// mappings have to go either way, otherwise nothing references the
		// file rows and nothing can find them again.
		if delErr := s.file2DocumentDAO.DeleteByDocumentID(ctx, tx, doc.ID); delErr != nil {
			return nil, fmt.Errorf("delete the file mappings of document %s: %w", doc.ID, delErr)
		}
	}
	return fileIDs, nil
}

// uniqueFileIDs lists the distinct file ids a document's mappings point at.
func uniqueFileIDs(mappings []*entity.File2Document) []string {
	seen := make(map[string]bool, len(mappings))
	fileIDs := make([]string, 0, len(mappings))
	for _, m := range mappings {
		if m == nil || m.FileID == nil || seen[*m.FileID] {
			continue
		}
		seen[*m.FileID] = true
		fileIDs = append(fileIDs, *m.FileID)
	}
	return fileIDs
}

// cleanupDocumentFiles drops the file rows and storage blobs of files no
// document references any more. It receives the ids read while the document's
// mappings were deleted inside the delete transaction, so the mappings are
// already gone and every step here is best-effort: a failure leaves an
// unreferenced file behind, which a later sweep can collect, instead of a
// document that reports a failed delete while being gone.
//
// A file is only hard-deleted when it is a knowledgebase-owned upload
// (source_type == knowledgebase); files linked from file management keep their
// row and blob, only the mapping is removed.
func (s *DocumentService) cleanupDocumentFiles(ctx context.Context, kbID string, fileIDs []string) {
	// For each file, only delete the record and blob when it is a
	// knowledgebase-owned upload and no other doc references it
	for _, fileID := range fileIDs {
		remaining, remErr := s.file2DocumentDAO.GetByFileID(ctx, dao.DB, fileID)
		if remErr != nil {
			common.Warn(fmt.Sprintf("Document file cleanup: failed to check remaining f2d for %s: %v", fileID, remErr))
			continue
		}
		if len(remaining) > 0 {
			continue
		}

		fileDAO := dao.NewFileDAO()
		file, fErr := fileDAO.GetByID(ctx, dao.DB, fileID)
		if fErr != nil || file == nil {
			common.Warn(fmt.Sprintf("Document file cleanup: file not found %s: %v", fileID, fErr))
			continue
		}
		if entity.FileSource(file.SourceType) != entity.FileSourceKnowledgebase {
			// A mirrored row (zero-copy source) exists only as this document's
			// view; it goes with the document, together with the empty folders
			// that held it. A file linked from the user's file manager keeps its
			// row: only the mapping was dropped.
			if !dao.IsMirrorRow(file) {
				continue
			}
			if err := fileDAO.RemoveMirroredFile(ctx, dao.DB, file); err != nil {
				common.Warn("Document file cleanup: failed to remove mirrored file " + fileID + ": " + err.Error())
			}
			continue
		}
		if _, delErr := fileDAO.DeleteByIDs(ctx, dao.DB, []string{fileID}); delErr != nil {
			common.Warn(fmt.Sprintf("Document file cleanup: failed to delete file %s: %v", fileID, delErr))
			continue // keep the blob so the live file row still has its object
		}
		// An edition that keeps content history leaves the blob in storage: the
		// removal row records where it lives, and removing the removed document
		// deletes it.
		if file.Location != nil && *file.Location != "" && !keepFileBlobForDocumentRestore() {
			storageImpl := storage.GetStorageFactory().GetStorage()
			if storageImpl != nil {
				// Dataset uploads use the KB ID; ParentID is the file-manager folder.
				rmErr := storage.RemoveBlob(ctx, storageImpl, kbID, *file.Location)
				if rmErr != nil {
					common.Warn(fmt.Sprintf("Document file cleanup: failed to remove blob %s/%s: %v", kbID, *file.Location, rmErr))
				}
			}
		}
	}
}
