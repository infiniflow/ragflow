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
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	pipelinepkg "ragflow/internal/ingestion/pipeline"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/service/datasetversion"
	"ragflow/internal/storage"
	"ragflow/internal/utility"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// UploadLocalDocuments stores each uploaded file in object storage and inserts a
// matching Document row into the dataset. It derives parser_id by filetype,
// merges the optional parser_config override into the dataset config,
// dedup-renames the filename, records size + xxhash content hash, and links
// each document into the file manager (a File row under the dataset folder + a
// file2document mapping) so it surfaces in the dataset's document list.
// Chunking/embedding happen later in the parse step, so nothing here touches
// the doc store index.
func (s *DocumentService) UploadLocalDocuments(ctx context.Context, kb *entity.Knowledgebase, files []*multipart.FileHeader, parentPath string, parserConfigOverride map[string]interface{}, status string) ([]map[string]interface{}, []string) {
	userID := permission.UserIDFromContext(ctx)
	if userID == "" {
		return nil, []string{permission.ErrUnauthenticated.Error()}
	}
	storageImpl := storage.GetStorageFactory().GetStorage()
	if storageImpl == nil {
		return nil, []string{"storage not initialized"}
	}

	// The parse settings each document is created under are recorded under the
	// upload's version, which this request allocates at the end (see
	// InsertDocument): the sink holds them until the number exists.
	ctx = datasetversion.WithStateSink(ctx)

	// Resolve (and create if needed) the dataset's file-manager folder up front.
	// Without the File / file2document linkage the document list (which inner-joins
	// file2document + file) would never surface the uploaded files.
	kbFolder, err := s.ensureKBFolder(ctx, kb, uploadTenantID(kb, userID))
	if err != nil {
		return nil, []string{err.Error()}
	}

	// Merge parser_config override (allow-listed keys only) over the dataset config.
	merged := entity.JSONMap{}
	for k, v := range kb.ParserConfig {
		merged[k] = v
	}
	for k, v := range parserConfigOverride {
		merged[k] = v
	}

	safeParent := utility.SanitizeFilename(parentPath)

	// Everything that reads the metadata database happens first, outside the
	// transaction: the parser lookup walks the pipeline tables, and a read through
	// the service's own connection while a write transaction is open would wait on
	// it (one connection per test database, a lock per file database).
	type preparedUpload struct {
		name     string
		location string
		doc      *entity.Document
	}
	// stagedBlob pairs an object this request wrote with the intent that records it.
	type stagedBlob struct {
		location string
		intents  []string
	}
	var (
		prepared    []preparedUpload
		staged      []stagedBlob
		blobIntents []string
		errMsgs     []string
	)
	// Names handed out earlier in this request: rows only become visible to
	// NameExistsInKB when the transaction commits, so without this a batch
	// carrying two "same.txt" would name both of them "same.txt".
	reservedNames := make(map[string]bool, len(files))
	// discardBlobs removes the objects this request staged and settles only the
	// intents whose object is actually gone: an intent that outlives its object is
	// what lets the sweep finish a removal this process could not.
	discardBlobs := func() {
		cleanupCtx := context.WithoutCancel(ctx)
		for _, blob := range staged {
			if rmErr := storage.RemoveBlob(cleanupCtx, storageImpl, kb.ID, blob.location); rmErr != nil {
				common.Warn(fmt.Sprintf("UploadLocalDocuments: failed to remove blob %s/%s, keeping its intent: %v", kb.ID, blob.location, rmErr))
				continue
			}
			blobIntentDiscard(cleanupCtx, blob.intents)
		}
	}
	for _, fh := range files {
		blob, readErr := readFileHeaderBytes(fh)
		if readErr != nil {
			errMsgs = append(errMsgs, fh.Filename+": "+readErr.Error())
			continue
		}

		filename, nameErr := common.UniqueFileName(fh.Filename, common.NameLimit255, func(candidate string) (bool, error) {
			if reservedNames[candidate] {
				return true, nil
			}
			return s.documentDAO.NameExistsInKB(ctx, dao.DB, kb.ID, candidate)
		})
		if nameErr != nil {
			errMsgs = append(errMsgs, fh.Filename+": "+nameErr.Error())
			continue
		}

		filetype := utility.FilenameType(filename)
		if filetype == utility.FileTypeOTHER {
			errMsgs = append(errMsgs, fh.Filename+": This type of file has not been supported yet!")
			continue
		}

		var location string
		for attempt := 0; ; attempt++ {
			location = storageObjectPath(safeParent, filename, attempt)
			if !storageImpl.ObjExist(ctx, kb.ID, location) {
				break
			}
		}
		// The object is written before the transaction that names it exists, and
		// storage has nothing to roll back with. The intent is the record that
		// lets a later sweep tell an object this request abandoned from one it
		// committed; it has to be durable before the blob, or a process that dies
		// in between leaves a file nothing can find.
		intentIDs, intentErr := blobIntentBegin(ctx, []blobIntentRow{{
			DatasetID: kb.ID,
			TenantID:  kb.TenantID,
			Bucket:    kb.ID,
			Location:  location,
			OwnerKind: blobOwnerDocument,
		}})
		if intentErr != nil {
			errMsgs = append(errMsgs, fh.Filename+": "+intentErr.Error())
			continue
		}
		if putErr := storageImpl.Put(ctx, kb.ID, location, blob); putErr != nil {
			// This file never reached storage, so its intent has no object to
			// outlive; the files already staged stay, they are still part of the
			// batch the transaction below commits.
			blobIntentDiscard(context.WithoutCancel(ctx), intentIDs)
			errMsgs = append(errMsgs, fh.Filename+": "+putErr.Error())
			continue
		}
		staged = append(staged, stagedBlob{location: location, intents: intentIDs})
		blobIntents = append(blobIntents, intentIDs...)
		reservedNames[filename] = true

		selection, parserConfig := resolveDocumentParser(ctx, kb, filename, filetype, merged)
		doc := s.newDatasetDocument(kb, userID, filename, location, string(filetype), selection, parserConfig, "local", int64(len(blob)), blob)
		// An upload may ask for the row to be born disabled ("status=0"). The
		// staging path does: a revision that no release names yet should not be
		// described as enabled by the document API, and "create, then disable" is a
		// second instruction that can fail, be skipped, or be reordered. An empty
		// value keeps the historical default ("1", enabled) so every existing caller
		// is unaffected.
		if status != "" {
			doc.Status = &status
		}
		prepared = append(prepared, preparedUpload{name: filename, location: location, doc: doc})

	}

	// A rejected file does not take the rest of the request with it: the batch
	// that survives still becomes one version, and the failures ride along as
	// messages (Python upload_document reports the same shape).
	if len(prepared) == 0 {
		return nil, errMsgs
	}

	// The whole request is one change: every document it carries, their file
	// links and the version that names them commit together, so a batch that fails
	// half way leaves neither a document nor a history entry behind - and a
	// version that cannot be written takes the documents with it instead of
	// producing content no restore can reach.
	txErr := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The dataset may predate the version history: record its baseline from
		// the state the upload started from, before the documents below exist.
		if err := datasetversion.EnsureBaseline(ctx, tx, kb.ID, userID); err != nil {
			return err
		}
		for _, p := range prepared {
			if err := s.insertDocumentTx(ctx, tx, p.doc); err != nil {
				return fmt.Errorf("%s: %w", p.name, err)
			}
			if err := s.addFileFromKBTx(ctx, tx, p.doc, kbFolder.ID, kb.TenantID, kbFolder.UserID); err != nil {
				return fmt.Errorf("%s: %w", p.name, err)
			}
		}
		// One version per request, not per file: a batch upload is one change to the
		// dataset's content, and one row per file would bury the configuration
		// history it sits next to. The change set keeps the per-file detail the
		// version's counters cannot show.
		changes := make([]entity.DatasetVersionChange, 0, len(prepared))
		for _, p := range prepared {
			changes = append(changes, documentVersionChange(entity.DatasetVersionChangeActionAdd, p.doc))
		}
		version, verr := datasetversion.RecordContentVersionChanges(ctx, tx, kb.ID, entity.DatasetVersionKindUpload, changes)
		if verr != nil {
			return verr
		}
		// The parked settings the inserts recorded belong to this version: flushing
		// them here keeps them in the same commit as the rows they describe.
		if err := datasetversion.FlushStates(ctx, tx, kb.ID, version); err != nil {
			return err
		}
		// The documents that name these objects are in this commit, so retiring
		// their intents here is what makes "recorded" mean "the rows exist".
		return blobIntentRecord(ctx, tx, blobIntents)
	})
	if txErr != nil {
		// Object storage is not part of the transaction: the blobs this request
		// wrote have to be removed by hand once the database has rolled back, and
		// each removal settles its own intent (see discardBlobs).
		discardBlobs()
		return nil, append(errMsgs, txErr.Error())
	}

	results := make([]map[string]interface{}, 0, len(prepared))
	for _, p := range prepared {
		results = append(results, docToRawMap(p.doc))
	}
	return results, errMsgs
}

// storageObjectPath builds the persisted object key for an upload. Display
// names are limited by Unicode code points, while filesystem-backed storage
// limits each path segment by bytes.
func storageObjectPath(parent, filename string, attempt int) string {
	key := utility.StorageObjectName(filename, attempt, utility.StorageKeyMaxBytes)
	if parent == "" {
		return key
	}
	return parent + "/" + key
}

// UploadEmptyDocument inserts a zero-byte "virtual" document into the dataset.
func (s *DocumentService) UploadEmptyDocument(ctx context.Context, kb *entity.Knowledgebase, name string) (map[string]interface{}, common.ErrorCode, error) {
	userID := permission.UserIDFromContext(ctx)
	if userID == "" {
		return nil, common.CodeUnauthorized, permission.ErrUnauthenticated
	}
	// The settings the document is created under are recorded under the upload's
	// version, allocated at the end of the request (see InsertDocument).
	ctx = datasetversion.WithStateSink(ctx)
	// Fall back to a numbered name when the requested one is already taken.
	name, err := common.UniqueFileName(name, common.NameLimit255, func(candidate string) (bool, error) {
		return s.documentDAO.NameExistsInKB(ctx, dao.DB, kb.ID, candidate)
	})
	if err != nil {
		return nil, common.CodeServerError, err
	}

	kbFolder, err := s.ensureKBFolder(ctx, kb, uploadTenantID(kb, userID))
	if err != nil {
		return nil, common.CodeServerError, err
	}

	// Virtual documents have no file type to route on, so they inherit the
	// dataset's configured parser.
	doc := s.newDatasetDocument(kb, userID, name, "", "virtual", service.CurrentSelection(kb.ParserID, kb.PipelineID), kb.ParserConfig, "local", 0, nil)
	// Row, file link, version and the settings the document starts under are one
	// commit: an addition the history cannot name would be content no restore can
	// reach.
	err = dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := datasetversion.EnsureBaseline(ctx, tx, kb.ID, userID); err != nil {
			return err
		}
		if err := s.insertDocumentTx(ctx, tx, doc); err != nil {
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
		return datasetversion.FlushStates(ctx, tx, kb.ID, version)
	})
	if err != nil {
		return nil, common.CodeServerError, err
	}
	return docToRawMap(doc), common.CodeSuccess, nil
}

// uploadTenantID scopes a dataset's file-manager tree to the dataset tenant,
// not the uploading member, so files uploaded by a team member live in the
// same tenant-owned tree as the dataset.
func uploadTenantID(kb *entity.Knowledgebase, userID string) string {
	if kb != nil {
		if tenantID := strings.TrimSpace(kb.TenantID); tenantID != "" {
			return tenantID
		}
	}
	return userID
}

// ensureKBFolder resolves (creating as needed) the per-dataset file-manager
// folder: root -> .knowledgebase -> <dataset name>.
func (s *DocumentService) ensureKBFolder(ctx context.Context, kb *entity.Knowledgebase, tenantID string) (*entity.File, error) {
	var kbFolder *entity.File
	err := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Use the same lock order as dataset rename and refresh the caller's stale name.
		var current entity.Knowledgebase
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND tenant_id = ?", kb.ID, kb.TenantID).Take(&current).Error; err != nil {
			return err
		}
		root, err := s.fileDAO.GetRootFolder(ctx, tx, tenantID)
		if err != nil {
			return err
		}
		kbRoot, err := s.newAFileFromKB(ctx, tx, tenantID, "", knowledgebaseFolderName, root.ID, "")
		if err != nil {
			return err
		}
		ownerUserID := current.UserID
		if ownerUserID == "" {
			ownerUserID = current.CreatedBy
		}
		kbFolder, err = s.newAFileFromKB(ctx, tx, current.TenantID, ownerUserID, current.Name, kbRoot.ID, current.ID)
		return err
	})
	return kbFolder, err
}

// newAFileFromKB resolves a dataset folder by identity, or the generated root by name.
func (s *DocumentService) newAFileFromKB(ctx context.Context, db *gorm.DB, tenantID, ownerUserID, name, parentID, datasetID string) (*entity.File, error) {
	var existingFolders []*entity.File
	err := db.WithContext(ctx).Where("parent_id = ? AND tenant_id = ? AND type = ? AND ((dataset_id = ? AND dataset_id <> ?) OR (name = ? AND ? = ? AND source_type = ?))", parentID, tenantID, "folder", datasetID, "", name, datasetID, "", string(entity.FileSourceKnowledgebase)).
		Order("create_time ASC").Find(&existingFolders).Error
	if err != nil {
		return nil, err
	}
	requesterID := permission.UserIDFromContext(ctx)
	for _, f := range existingFolders {
		if ownerUserID == "" {
			isSharedRoot := f.SourceType == string(entity.FileSourceKnowledgebase) && f.UserID == ""
			isRequestersManualRoot := requesterID != "" && (f.UserID == requesterID || (f.UserID == "" && f.CreatedBy == requesterID))
			if isSharedRoot || isRequestersManualRoot {
				if !isSharedRoot || f.DatasetID == nil {
					if err := db.WithContext(ctx).Model(&entity.File{}).Where("id = ?", f.ID).Updates(map[string]interface{}{
						"user_id": "", "source_type": string(entity.FileSourceKnowledgebase), "dataset_id": datasetID,
					}).Error; err != nil {
						return nil, err
					}
					f.UserID = ""
					f.SourceType = string(entity.FileSourceKnowledgebase)
					f.DatasetID = &datasetID
				}
				return f, nil
			}
			continue
		}
		if f.DatasetID != nil && *f.DatasetID == datasetID || f.UserID == ownerUserID || (f.UserID == tenantID && f.CreatedBy == ownerUserID) || (f.UserID == "" && f.CreatedBy == ownerUserID) {
			if f.UserID != ownerUserID || f.DatasetID == nil {
				if err := db.WithContext(ctx).Model(&entity.File{}).Where("id = ?", f.ID).Updates(map[string]interface{}{"user_id": ownerUserID, "dataset_id": datasetID}).Error; err != nil {
					return nil, err
				}
				f.UserID = ownerUserID
				f.DatasetID = &datasetID
			}
			return f, nil
		}
	}
	loc := ""
	folder := &entity.File{
		ID:         common.GenerateToken(),
		ParentID:   parentID,
		UserID:     ownerUserID,
		TenantID:   tenantID,
		CreatedBy:  permission.UserIDFromContext(ctx),
		Name:       name,
		Type:       "folder",
		Size:       0,
		Location:   &loc,
		SourceType: string(entity.FileSourceKnowledgebase),
		DatasetID:  &datasetID,
	}
	if err := db.WithContext(ctx).Create(folder).Error; err != nil {
		return nil, err
	}
	return folder, nil
}

// addFileFromKB links a document into the file manager: a File row under the
// dataset folder plus an idempotent file2document mapping.
func (s *DocumentService) addFileFromKB(ctx context.Context, doc *entity.Document, kbFolderID, tenantID, ownerUserID string) error {
	return dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return s.addFileFromKBTx(ctx, tx, doc, kbFolderID, tenantID, ownerUserID)
	})
}

// addFileFromKBTx links a document to a file-manager file inside the caller's
// transaction, so an upload that records its version can commit the document, its
// file row and that version together.
func (s *DocumentService) addFileFromKBTx(ctx context.Context, tx *gorm.DB, doc *entity.Document, kbFolderID, tenantID, ownerUserID string) error {
	// A mirrored document belongs in the folder tree that mirrors its source
	// path; the flat dataset folder is for documents RAGFlow holds a copy of.
	if doc.SourceLocator != nil && *doc.SourceLocator != "" {
		return dao.NewFileDAO().AddMirroredFileTx(ctx, tx, doc, kbFolderID, tenantID, ownerUserID)
	}
	if existing, err := s.file2DocumentDAO.GetByDocumentID(ctx, tx, doc.ID); err == nil && len(existing) > 0 {
		for _, mapping := range existing {
			if mapping.FileID == nil {
				continue
			}
			// Linking an uploaded file must preserve its folder and owner.
			if err := tx.WithContext(ctx).Model(&entity.File{}).
				Where("id = ? AND tenant_id = ? AND source_type = ?", *mapping.FileID, tenantID, string(entity.FileSourceKnowledgebase)).
				Updates(map[string]interface{}{"user_id": ownerUserID, "parent_id": kbFolderID}).Error; err != nil {
				return err
			}
		}
		return nil
	} else if err != nil {
		return err
	}
	name := ""
	if doc.Name != nil {
		name = *doc.Name
	}
	loc := ""
	if doc.Location != nil {
		loc = *doc.Location
	}
	fileID := common.GenerateToken()
	file := &entity.File{
		ID:         fileID,
		ParentID:   kbFolderID,
		UserID:     ownerUserID,
		TenantID:   tenantID,
		CreatedBy:  doc.CreatedBy,
		Name:       name,
		Type:       doc.Type,
		Size:       doc.Size,
		Location:   &loc,
		SourceType: string(entity.FileSourceKnowledgebase),
	}
	if err := s.fileDAO.Create(ctx, tx, file); err != nil {
		return err
	}
	docID := doc.ID
	if err := s.file2DocumentDAO.Create(ctx, tx, &entity.File2Document{
		ID:         common.GenerateToken(),
		FileID:     &fileID,
		DocumentID: &docID,
	}); err != nil {
		// The file row goes with the failed link; inside the transaction the
		// delete is only there for a caller that keeps the transaction open.
		_ = s.fileDAO.Delete(ctx, tx, fileID)
		return err
	}
	return nil
}

func (s *DocumentService) UploadWebDocument(ctx context.Context, kb *entity.Knowledgebase, name, url string) (map[string]interface{}, common.ErrorCode, error) {
	userID := permission.UserIDFromContext(ctx)
	if userID == "" {
		return nil, common.CodeUnauthorized, permission.ErrUnauthenticated
	}
	storageImpl := storage.GetStorageFactory().GetStorage()
	if storageImpl == nil {
		return nil, common.CodeServerError, fmt.Errorf("storage not initialized")
	}
	// The settings the document is created under are recorded under the upload's
	// version, allocated at the end of the request (see InsertDocument).
	ctx = datasetversion.WithStateSink(ctx)

	kbFolder, err := s.ensureKBFolder(ctx, kb, uploadTenantID(kb, userID))
	if err != nil {
		return nil, common.CodeServerError, err
	}

	blob, headers, _, err := utility.FetchRemoteFileSafely(ctx, url, common.GetMaxDocumentUploadBytes())
	if err != nil {
		return nil, common.CodeDataError, err
	}
	contentType := ""
	if headers != nil {
		contentType = headers.Get("Content-Type")
	}
	filename, ok := normalizeWebDocumentName(name, contentType, blob)
	if !ok {
		return nil, common.CodeArgumentError, fmt.Errorf("file name cannot be empty")
	}
	filename, _, blob = utility.NormalizeUploadInfoContent(filename, contentType, blob)
	filename, err = common.UniqueFileName(filename, common.NameLimit255, func(candidate string) (bool, error) {
		return s.documentDAO.NameExistsInKB(ctx, dao.DB, kb.ID, candidate)
	})
	if err != nil {
		return nil, common.CodeServerError, err
	}

	filetype := utility.FilenameType(filename)
	if filetype == utility.FileTypeOTHER {
		return nil, common.CodeDataError, fmt.Errorf("this type of file has not been supported yet")
	}

	location := ""
	for attempt := 0; ; attempt++ {
		location = storageObjectPath("", filename, attempt)
		if !storageImpl.ObjExist(ctx, kb.ID, location) {
			break
		}
	}
	// The same intent as a local upload: the object lands before the row that
	// names it, so a process that dies in between must leave a record behind.
	intentIDs, intentErr := blobIntentBegin(ctx, []blobIntentRow{{
		DatasetID: kb.ID,
		TenantID:  kb.TenantID,
		Bucket:    kb.ID,
		Location:  location,
		OwnerKind: blobOwnerDocument,
	}})
	if intentErr != nil {
		return nil, common.CodeServerError, intentErr
	}
	if err = storageImpl.Put(ctx, kb.ID, location, blob); err != nil {
		blobIntentDiscard(context.WithoutCancel(ctx), intentIDs)
		return nil, common.CodeServerError, err
	}

	selection, parserConfig := resolveDocumentParser(ctx, kb, filename, filetype, kb.ParserConfig)
	doc := s.newDatasetDocument(kb, userID, filename, location, string(filetype), selection, parserConfig, "web", int64(len(blob)), blob)
	err = dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := datasetversion.EnsureBaseline(ctx, tx, kb.ID, userID); err != nil {
			return err
		}
		if err := s.insertDocumentTx(ctx, tx, doc); err != nil {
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
		return blobIntentRecord(ctx, tx, intentIDs)
	})
	if err != nil {
		// The blob is outside the transaction: remove it once the rows have
		// rolled back, so a refused upload leaves nothing in storage either. A
		// removal that does not finish keeps its intent - the sweep is then what
		// takes the object, and dropping the record would leave it unfindable.
		cleanupCtx := context.WithoutCancel(ctx)
		if rmErr := storage.RemoveBlob(cleanupCtx, storageImpl, kb.ID, location); rmErr != nil {
			common.Warn(fmt.Sprintf("UploadWebDocument: failed to remove blob %s/%s, keeping its intent: %v", kb.ID, location, rmErr))
		} else {
			blobIntentDiscard(cleanupCtx, intentIDs)
		}
		return nil, common.CodeServerError, err
	}
	return docToRawMap(doc), common.CodeSuccess, nil
}

func normalizeWebDocumentName(name, contentType string, blob []byte) (string, bool) {
	filename := utility.SanitizeFilename(name)
	if filename == "" {
		return "", false
	}
	if filepath.Ext(filename) != "" {
		return filename, true
	}
	lowerCT := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	switch {
	case lowerCT == "application/pdf" || http.DetectContentType(blob) == "application/pdf" || utility.BytesLooksLikePDF(blob):
		return filename + ".pdf", true
	case lowerCT == "text/html" || lowerCT == "application/xhtml+xml" || utility.LooksLikeHTML(blob):
		return filename + ".html", true
	default:
		return filename, true
	}
}

// newDatasetDocument builds a Document row for an upload, deriving suffix and
// content hash. selection/parserConfig are resolved by the caller (see
// resolveDocumentParser); blob may be nil for the empty/virtual document.
func (s *DocumentService) newDatasetDocument(kb *entity.Knowledgebase, createdByID, filename, location, filetype string, selection *service.ParserSelection, parserConfig entity.JSONMap, src string, size int64, blob []byte) *entity.Document {
	docID := common.GenerateToken()
	parserConfig = cloneParserConfigForDocument(parserConfig)
	status := "1"
	suffix := ""
	if i := strings.LastIndex(filename, "."); i >= 0 {
		suffix = filename[i+1:]
	}
	parserID, pipelineID := parserSelectionColumns(selection)
	loc := location
	doc := &entity.Document{
		ID:                docID,
		KbID:              kb.ID,
		UserID:            datasetOwnerUserID(kb),
		ParserID:          parserID,
		PipelineID:        pipelineID,
		PipelineVersionID: kb.PipelineVersionID,
		ParserConfig:      parserConfig,
		CreatedBy:         createdByID,
		Type:              filetype,
		SourceType:        src,
		Name:              &filename,
		Location:          &loc,
		Size:              size,
		Suffix:            suffix,
		Status:            &status,
	}
	if blob != nil {
		hash := contentHashHex(blob)
		doc.ContentHash = &hash
	}
	return doc
}

func datasetOwnerUserID(kb *entity.Knowledgebase) string {
	if kb == nil {
		return ""
	}
	if userID := strings.TrimSpace(kb.UserID); userID != "" {
		return userID
	}
	return strings.TrimSpace(kb.CreatedBy)
}

// cloneParserConfigForDocument copies a dataset's parser_config for a new
// document row. A configuration loaded from the database hands out live nested
// maps, so a component entry written for one document would otherwise be
// written for the dataset and every sibling document too.
func cloneParserConfigForDocument(config entity.JSONMap) entity.JSONMap {
	return entity.JSONMap(common.DeepMergeMaps(config, nil))
}

// docToRawMap serialises a freshly created Document into the raw key shape the
// handler remaps (chunk_num→chunk_count, kb_id→dataset_id).
func docToRawMap(doc *entity.Document) map[string]interface{} {
	m := map[string]interface{}{
		"id":               doc.ID,
		"kb_id":            doc.KbID,
		"parser_id":        doc.ParserID,
		"parser_config":    map[string]interface{}(pipelinepkg.NormalizeBuiltinParserConfig(doc.ParserID, doc.PipelineID, doc.ParserConfig)),
		"created_by":       doc.CreatedBy,
		"type":             doc.Type,
		"source_type":      doc.SourceType,
		"size":             doc.Size,
		"chunk_num":        doc.ChunkNum,
		"token_num":        doc.TokenNum,
		"suffix":           doc.Suffix,
		"ingestion_status": "UNSTART",
	}
	if doc.Name != nil {
		m["name"] = *doc.Name
	}
	if doc.Location != nil {
		m["location"] = *doc.Location
	}
	if doc.PipelineID != nil {
		m["pipeline_id"] = *doc.PipelineID
	}
	if doc.ContentHash != nil {
		m["content_hash"] = *doc.ContentHash
	}
	return m
}

func readFileHeaderBytes(fh *multipart.FileHeader) ([]byte, error) {
	maxBytes := common.GetMaxDocumentUploadBytes()
	if fh.Size > maxBytes {
		return nil, fmt.Errorf("file exceeds the maximum allowed size of %d bytes", maxBytes)
	}
	src, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer src.Close()
	blob, err := io.ReadAll(io.LimitReader(src, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(blob)) > maxBytes {
		return nil, fmt.Errorf("file exceeds the maximum allowed size of %d bytes", maxBytes)
	}
	return blob, nil
}
