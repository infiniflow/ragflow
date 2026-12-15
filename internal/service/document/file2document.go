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
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/service/datasetversion"
	"ragflow/internal/utility"
)

// Sentinel errors returned by File2DocumentService for missing resources.
var (
	// ErrLinkFileNotFound mirrors Python "File not found!".
	ErrLinkFileNotFound = errors.New("File not found!")
	// ErrLinkDatasetNotFound mirrors Python "Can't find this dataset!".
	ErrLinkDatasetNotFound = errors.New("Can't find this dataset!")
)

// convertTimeout caps one background conversion. It is a ceiling against stuck
// backends, not an expected duration, and is generous so large folder links are
// not silently truncated after the HTTP response has already returned.
const convertTimeout = 30 * time.Minute

type fileConvertLock struct {
	sem  chan struct{}
	refs int
}

var fileConvertLocks = struct {
	sync.Mutex
	locks map[string]*fileConvertLock
}{
	locks: make(map[string]*fileConvertLock),
}

// lockFiles acquires per-file conversion locks in sorted, deduplicated order so
// concurrent conversions touching overlapping files serialize without deadlocking.
// It respects ctx cancellation while waiting and releases any already-acquired
// locks if waiting is interrupted.
func lockFiles(ctx context.Context, fileIDs []string) (func(), error) {
	ids := dedupeStrings(fileIDs)
	if len(ids) == 0 {
		return func() {}, nil
	}
	slices.Sort(ids)

	type heldLock struct {
		id   string
		lock *fileConvertLock
	}
	held := make([]heldLock, 0, len(ids))
	release := func() {
		for i := len(held) - 1; i >= 0; i-- {
			h := held[i]
			<-h.lock.sem
			fileConvertLocks.Lock()
			h.lock.refs--
			if h.lock.refs == 0 {
				delete(fileConvertLocks.locks, h.id)
			}
			fileConvertLocks.Unlock()
		}
	}

	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			release()
			return nil, err
		}
		fileConvertLocks.Lock()
		lock := fileConvertLocks.locks[id]
		if lock == nil {
			lock = &fileConvertLock{sem: make(chan struct{}, 1)}
			fileConvertLocks.locks[id] = lock
		}
		lock.refs++
		fileConvertLocks.Unlock()

		select {
		case lock.sem <- struct{}{}:
			held = append(held, heldLock{id: id, lock: lock})
		case <-ctx.Done():
			fileConvertLocks.Lock()
			lock.refs--
			if lock.refs == 0 {
				delete(fileConvertLocks.locks, id)
			}
			fileConvertLocks.Unlock()
			release()
			return nil, ctx.Err()
		}
	}
	return release, nil
}

// File2DocumentService handles linking files to datasets.
type File2DocumentService struct {
	fileDAO          *dao.FileDAO
	file2DocumentDAO *dao.File2DocumentDAO
	kbDAO            *dao.KnowledgebaseDAO
	userTenantDAO    *dao.UserTenantDAO
	documentSvc      *DocumentService
	documentDAO      *dao.DocumentDAO
	convertFilesFn   func(ctx context.Context, fileIDs, kbIDs []string, mode string) error
}

// NewFile2DocumentService creates a File2DocumentService.
func NewFile2DocumentService() *File2DocumentService {
	return &File2DocumentService{
		fileDAO:          dao.NewFileDAO(),
		file2DocumentDAO: dao.NewFile2DocumentDAO(),
		kbDAO:            dao.NewKnowledgebaseDAO(),
		userTenantDAO:    dao.NewUserTenantDAO(),
		documentSvc:      NewDocumentService(),
		documentDAO:      dao.NewDocumentDAO(),
	}
}

// LinkToDatasetsRequest is the body for POST /files/link-to-datasets.
type LinkToDatasetsRequest struct {
	FileIDs []string `json:"file_ids"`
	KbIDs   []string `json:"kb_ids"`
}

// LinkToDatasets validates inputs, expands folders, checks permissions, and
// schedules convertFiles in a goroutine — mirroring Python convert().
//
// Missing resources return sentinel errors; runtime failures retain their cause.
func (s *File2DocumentService) LinkToDatasets(ctx context.Context, req *LinkToDatasetsRequest, mode string) error {
	// ── 1. Validate files exist ───────────────────────────────────────────────
	files, err := s.fileDAO.GetByIDs(ctx, dao.DB, req.FileIDs)
	if err != nil {
		common.Warn("LinkToDatasets: GetByIDs failed", zap.Error(err))
		return fmt.Errorf("load files: %w", err)
	}
	filesSet := make(map[string]*entity.File, len(files))
	for _, f := range files {
		filesSet[f.ID] = f
	}
	for _, id := range req.FileIDs {
		if filesSet[id] == nil {
			return ErrLinkFileNotFound
		}
	}

	// ── 2. Validate KBs exist ────────────────────────────────────────────────
	// Clone so the background goroutine never shares a backing array with the
	// caller's request.
	kbIDs := slices.Clone(req.KbIDs)
	kbMap := make(map[string]*entity.Knowledgebase, len(kbIDs))
	for _, kbID := range kbIDs {
		kb, err := s.kbDAO.GetByID(ctx, dao.DB, kbID)
		if err != nil || kb == nil {
			return ErrLinkDatasetNotFound
		}
		kbMap[kbID] = kb
	}

	// ── 3. Expand folders to leaf files, then deduplicate ─────────────────────
	userID := permission.UserIDFromContext(ctx)
	tenantID := permission.TenantIDFromContext(ctx)
	if tenantID == "" {
		tenantID = userID
	}
	checkFileRead := func(file *entity.File) error {
		if userID == "" {
			return permission.ErrUnauthenticated
		}
		if file == nil || file.TenantID != tenantID {
			return permission.ErrResourceNotFound
		}
		if file.ParentID == file.ID || (file.SourceType == string(entity.FileSourceKnowledgebase) && file.UserID == "") {
			return nil
		}
		if file.UserID != userID {
			return permission.ErrPermissionDenied
		}
		return nil
	}
	// Mixed folder + direct file inputs (or overlapping folders) can yield the
	// same leaf file more than once; dedupe so each file is converted exactly
	// once.
	expanded := make([]string, 0, len(req.FileIDs))
	for _, id := range req.FileIDs {
		file := filesSet[id]
		if file.Type == "folder" {
			if err := checkFileRead(file); err != nil {
				_, permissionErr := permissionresponse.Normalize(err)
				return permissionErr
			}
			inner, err := s.getAllInnermostFileIDs(ctx, id)
			if err != nil {
				common.Warn("LinkToDatasets: folder expansion failed", zap.String("fileID", id), zap.Error(err))
				return fmt.Errorf("expand folder: %w", err)
			}
			expanded = append(expanded, inner...)
		} else {
			expanded = append(expanded, id)
		}
	}
	allFileIDs := dedupeStrings(expanded)

	// ── 4. Validate expanded file permissions ─────────────────────────────────
	for _, id := range allFileIDs {
		file, err := s.fileDAO.GetByID(ctx, dao.DB, id)
		if err != nil || file == nil {
			return ErrLinkFileNotFound
		}
		if err := checkFileRead(file); err != nil {
			_, permissionErr := permissionresponse.Normalize(err)
			return permissionErr
		}
	}

	// ── 5. Validate KB permissions ────────────────────────────────────────────
	for _, kb := range kbMap {
		if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: kb.ID}, permission.OperationUpdate); err != nil {
			_, permissionErr := permissionresponse.Normalize(err)
			return permissionErr
		}
	}

	// ── 6. Run conversion in background (fire-and-forget) ────────────────────
	go s.runConversion(ctx, allFileIDs, kbIDs, mode)

	return nil
}

// runConversion runs convertFiles detached from the request lifecycle, bounded
// by convertTimeout and guarded against panics. It is synchronous so callers
// and tests decide how to schedule it.
func (s *File2DocumentService) runConversion(ctx context.Context, fileIDs, kbIDs []string, mode string) {
	defer func() {
		if r := recover(); r != nil {
			common.Error("file2document: convertFiles panic", fmt.Errorf("panic: %v", r),
				zap.Strings("file_ids", fileIDs),
				zap.Strings("kb_ids", kbIDs),
				zap.String("stack", string(debug.Stack())),
			)
		}
	}()

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), convertTimeout)
	defer cancel()

	convert := s.convertFiles
	if s.convertFilesFn != nil {
		convert = s.convertFilesFn
	}
	if err := convert(ctx, fileIDs, kbIDs, mode); err != nil {
		common.Warn("file2document.convertFiles failed",
			zap.Strings("file_ids", fileIDs),
			zap.Strings("kb_ids", kbIDs),
			zap.Error(err))
	}
}

type preparedConversion struct {
	kbID    string
	fileID  string
	docName string
	doc     *entity.Document
	mapping *entity.File2Document
}

// convertFiles keeps existing links, atomically inserts any missing links with
// dataset versions, and then removes obsolete links outside the requested KBs
// in replace mode. Preparing before committing and committing new links before
// removing old ones ensures a lookup error, deadline expiry, or insert failure
// never leaves a file without its existing dataset links. Failures on one file
// do not stop the others; all errors are returned joined.
func (s *File2DocumentService) convertFiles(ctx context.Context, fileIDs, kbIDs []string, mode string) error {
	unlock, err := lockFiles(ctx, fileIDs)
	if err != nil {
		return err
	}
	defer unlock()

	// The settings the created documents run under are recorded under the upload
	// version each dataset allocates at the end: the sink holds them until then.
	ctx = datasetversion.WithStateSink(ctx)
	userID := permission.UserIDFromContext(ctx)
	replaceExisting := mode != "add"
	kbIDs = dedupeStrings(kbIDs)
	requestedKBIDs := make(map[string]struct{}, len(kbIDs))
	for _, kbID := range kbIDs {
		requestedKBIDs[kbID] = struct{}{}
	}
	// Datasets this request actually added documents to. The version is
	// recorded per dataset at the end: one request is one change, however many
	// files it carried.
	touchedKBIDs := make(map[string]struct{})
	// One version per dataset per request, so the change set is collected per
	// dataset while the files are converted and written with that version.
	changesByKB := make(map[string][]entity.DatasetVersionChange)
	// Phase 1 (prepare): read existing mappings, collect obsolete docs to remove
	// in replace mode, and prepare new document + mapping rows without deleting
	// any existing links yet.
	var prepared []preparedConversion
	var obsoleteDocIDs []string
	var errs []error
	for _, fileID := range fileIDs {
		if ctx.Err() != nil {
			break
		}
		filePrepared, fileObsolete, err := s.prepareFileConversion(ctx, fileID, kbIDs, requestedKBIDs, userID, replaceExisting)
		if err != nil {
			errs = append(errs, err)
		}
		for _, p := range filePrepared {
			touchedKBIDs[p.kbID] = struct{}{}
			changesByKB[p.kbID] = append(changesByKB[p.kbID],
				documentVersionChange(entity.DatasetVersionChangeActionAdd, p.doc))
			prepared = append(prepared, p)
		}
		obsoleteDocIDs = append(obsoleteDocIDs, fileObsolete...)
	}
	if err := ctx.Err(); err != nil {
		errs = append(errs, err)
		return errors.Join(errs...)
	}
	// Phase 2a: commit every new document, its file link, and one version per
	// dataset atomically before touching any obsolete links. If this transaction
	// fails, existing links remain intact.
	if len(prepared) > 0 {
		if err := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			for _, p := range prepared {
				if err := s.documentSvc.insertDocumentTx(ctx, tx, p.doc); err != nil {
					return fmt.Errorf("convertFiles: create document %s in dataset %s: %w", p.docName, p.kbID, err)
				}
				if err := s.file2DocumentDAO.Create(ctx, tx, p.mapping); err != nil {
					return fmt.Errorf("convertFiles: link file %s to document %s: %w", p.fileID, p.doc.ID, err)
				}
			}
			for _, kbID := range kbIDs {
				if _, touched := touchedKBIDs[kbID]; !touched {
					continue
				}
				// One version per dataset: the states the sink holds for that
				// dataset go in with it, and the states of the other datasets
				// wait for their own.
				version, verr := datasetversion.RecordContentVersionChanges(ctx, tx, kbID, entity.DatasetVersionKindUpload, changesByKB[kbID])
				if verr != nil {
					return verr
				}
				if verr := datasetversion.FlushStates(ctx, tx, kbID, version); verr != nil {
					return verr
				}
			}
			return nil
		}); err != nil {
			errs = append(errs, err)
			return errors.Join(errs...)
		}
	}
	// Phase 2b: now that all replacement links are durably committed (or this is
	// an unlink-all replace with no target KBs), remove obsolete documents and
	// their mappings.
	for _, docID := range obsoleteDocIDs {
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		if err := s.documentSvc.RemoveDocumentKeepFile(ctx, docID); err != nil {
			errs = append(errs, fmt.Errorf("remove doc %s: %w", docID, err))
			continue
		}
		if err := s.file2DocumentDAO.DeleteByDocumentID(ctx, dao.DB, docID); err != nil {
			errs = append(errs, fmt.Errorf("delete mapping for doc %s: %w", docID, err))
		}
	}
	return errors.Join(errs...)
}

// prepareFileConversion inspects a single file's existing mappings, self-heals
// dangling mappings pointing to deleted documents, collects obsolete document
// IDs to remove in replace mode, and builds the document and mapping rows for
// every target KB not yet linked. It performs no removals of live documents; a
// lookup failure or context cancellation aborts the file with zero removals so
// existing links stay intact.
func (s *File2DocumentService) prepareFileConversion(ctx context.Context, fileID string, kbIDs []string, requestedKBIDs map[string]struct{}, userID string, replaceExisting bool) ([]preparedConversion, []string, error) {
	mappings, err := s.file2DocumentDAO.GetByFileID(ctx, dao.DB, fileID)
	if err != nil {
		return nil, nil, fmt.Errorf("get mappings for file %s: %w", fileID, err)
	}

	var errs []error
	existingKBIDs := make(map[string]struct{})
	var obsoleteDocIDs []string
	for _, m := range mappings {
		if ctx.Err() != nil {
			return nil, nil, errors.Join(append(errs, ctx.Err())...)
		}
		if m.DocumentID == nil {
			continue
		}
		doc, getErr := s.documentDAO.GetByID(ctx, dao.DB, *m.DocumentID)
		if errors.Is(getErr, gorm.ErrRecordNotFound) {
			// The mapping points to a deleted document; drop it so it does not
			// accumulate.
			if delErr := s.file2DocumentDAO.DeleteByDocumentID(ctx, dao.DB, *m.DocumentID); delErr != nil {
				errs = append(errs, fmt.Errorf("delete dangling mapping for doc %s: %w", *m.DocumentID, delErr))
			}
			continue
		}
		if getErr != nil {
			return nil, nil, errors.Join(append(errs, fmt.Errorf("get doc %s for file %s: %w", *m.DocumentID, fileID, getErr))...)
		}

		existingKBIDs[doc.KbID] = struct{}{}
		if !replaceExisting {
			continue
		}
		if _, keep := requestedKBIDs[doc.KbID]; keep {
			continue
		}
		obsoleteDocIDs = append(obsoleteDocIDs, doc.ID)
	}

	if len(kbIDs) == 0 {
		return nil, obsoleteDocIDs, errors.Join(errs...)
	}

	file, err := s.fileDAO.GetByID(ctx, dao.DB, fileID)
	if err != nil {
		return nil, nil, errors.Join(append(errs, fmt.Errorf("get file %s: %w", fileID, err))...)
	}

	var prepared []preparedConversion
	prepFailed := false
	for _, kbID := range kbIDs {
		if ctx.Err() != nil {
			return nil, nil, errors.Join(append(errs, ctx.Err())...)
		}
		if _, exists := existingKBIDs[kbID]; exists {
			continue
		}
		kb, err := s.kbDAO.GetByID(ctx, dao.DB, kbID)
		if err != nil {
			errs = append(errs, fmt.Errorf("get kb %s: %w", kbID, err))
			prepFailed = true
			continue
		}

		docName, err := s.documentSvc.UniqueDocumentName(ctx, kbID, file.Name)
		if err != nil {
			errs = append(errs, fmt.Errorf("unique name for file %s in kb %s: %w", file.ID, kbID, err))
			prepFailed = true
			continue
		}

		selection, parserConfig := resolveDocumentParser(ctx, kb, docName, utility.FileType(file.Type), cloneParserConfigForDocument(kb.ParserConfig))
		parserID, pipelineID := parserSelectionColumns(selection)
		suffix := strings.TrimPrefix(filepath.Ext(docName), ".")
		doc := &entity.Document{
			ID:                common.GenerateUUID(),
			KbID:              kb.ID,
			UserID:            datasetOwnerUserID(kb),
			ParserID:          parserID,
			PipelineID:        pipelineID,
			PipelineVersionID: kb.PipelineVersionID,
			ParserConfig:      parserConfig,
			CreatedBy:         userID,
			Type:              file.Type,
			Name:              &docName,
			Suffix:            suffix,
			Size:              file.Size,
		}
		// A mirrored file has no object key: the document must carry the
		// same source address, or it would be created unreadable.
		if file.SourceLocator != nil && *file.SourceLocator != "" {
			locator := *file.SourceLocator
			dir := syncDocumentSourceDir(locator)
			doc.SourceLocator = &locator
			doc.SourceDir = &dir
			doc.SourceType = file.SourceType
		} else if file.Location != nil {
			doc.Location = file.Location
		}

		prepared = append(prepared, preparedConversion{
			kbID:    kbID,
			fileID:  file.ID,
			docName: docName,
			doc:     doc,
			mapping: &entity.File2Document{
				ID:         common.GenerateUUID(),
				FileID:     &file.ID,
				DocumentID: &doc.ID,
			},
		})
	}
	if replaceExisting && prepFailed {
		return nil, nil, errors.Join(errs...)
	}
	return prepared, obsoleteDocIDs, errors.Join(errs...)
}

// getAllInnermostFileIDs recursively collects all non-folder file IDs under a folder.
// Mirrors Python FileService.get_all_innermost_file_ids.
func (s *File2DocumentService) getAllInnermostFileIDs(ctx context.Context, folderID string) ([]string, error) {
	children, err := s.fileDAO.ListByParentID(ctx, dao.DB, folderID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, child := range children {
		if child.Type == "folder" {
			sub, err := s.getAllInnermostFileIDs(ctx, child.ID)
			if err != nil {
				return nil, err
			}
			ids = append(ids, sub...)
		} else {
			ids = append(ids, child.ID)
		}
	}
	return ids, nil
}

// dedupeStrings returns the input slice with duplicates removed, preserving the
// first-seen order.
func dedupeStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return common.Deduplicate(in)
}
