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
	"sort"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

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
	// ErrLinkFileNotFound indicates the target file does not exist.
	ErrLinkFileNotFound = errors.New("File not found!")
	// ErrLinkDatasetNotFound indicates the target dataset does not exist.
	ErrLinkDatasetNotFound = errors.New("Can't find this dataset!")
)

// File2DocumentService handles linking files to datasets.
type File2DocumentService struct {
	fileDAO          *dao.FileDAO
	file2DocumentDAO *dao.File2DocumentDAO
	kbDAO            *dao.KnowledgebaseDAO
	userTenantDAO    *dao.UserTenantDAO
	documentSvc      *DocumentService
	documentDAO      *dao.DocumentDAO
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
	FileIDs     []string `json:"file_ids"`
	KbIDs       []string `json:"kb_ids"`
	RemoveKbIDs []string `json:"remove_kb_ids"`
}

// LinkToDatasets validates all affected resources before converting files.
//
// Missing resources return sentinel errors; runtime failures retain their cause.
func (s *File2DocumentService) LinkToDatasets(ctx context.Context, req *LinkToDatasetsRequest, mode string) error {
	if mode == "add" && len(req.RemoveKbIDs) > 0 {
		return common.NewCodedError(common.CodeArgumentError, "add cannot remove datasets")
	}
	removedKBIDs := make(map[string]bool, len(req.RemoveKbIDs))
	for _, id := range req.RemoveKbIDs {
		removedKBIDs[id] = true
	}
	for _, id := range req.KbIDs {
		if removedKBIDs[id] {
			return common.NewCodedError(common.CodeArgumentError, "a dataset cannot be added and removed together")
		}
	}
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
	kbMap := make(map[string]*entity.Knowledgebase, len(req.KbIDs))
	for _, kbID := range req.KbIDs {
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
		if err := permission.CheckDatasetFileAccess(ctx, dao.DB, file); err != nil {
			return err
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

	// Omitted removals preserve the public replace contract; an explicit list
	// is a scoped delta and leaves all unmentioned links alone.
	replaceAll := mode == "replace" && req.RemoveKbIDs == nil
	removeKbIDs := append([]string(nil), req.RemoveKbIDs...)
	targetKBIDs := make(map[string]bool, len(req.KbIDs))
	for _, id := range req.KbIDs {
		targetKBIDs[id] = true
	}
	// Validate every removal before any conversion can mutate documents.
	checker := permission.NewDatabaseChecker(dao.DB)
	for _, fileID := range allFileIDs {
		if !replaceAll && len(removedKBIDs) == 0 {
			break
		}
		mappings, err := s.file2DocumentDAO.GetByFileID(ctx, dao.DB, fileID)
		if err != nil {
			return err
		}
		for _, mapping := range mappings {
			if mapping.DocumentID == nil {
				continue
			}
			doc, err := s.documentDAO.GetByID(ctx, dao.DB, *mapping.DocumentID)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue // Conversion cleans up historical links to deleted documents.
			}
			if err != nil {
				return err
			}
			if replaceAll && !targetKBIDs[doc.KbID] && !removedKBIDs[doc.KbID] {
				removedKBIDs[doc.KbID] = true
				removeKbIDs = append(removeKbIDs, doc.KbID)
			}
			if removedKBIDs[doc.KbID] {
				if err := checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDocument, ID: doc.ID}, permission.OperationDeleteContent); err != nil {
					return err
				}
			}
		}
	}

	return s.convertFiles(ctx, allFileIDs, req.KbIDs, removeKbIDs)
}

// convertFiles applies the additions and removals validated by LinkToDatasets.
func (s *File2DocumentService) convertFiles(ctx context.Context, fileIDs, kbIDs, removeKbIDs []string) error {
	// The settings the created documents run under are recorded under the upload
	// version each dataset allocates at the end: the sink holds them until then.
	ctx = datasetversion.WithStateSink(ctx)
	userID := permission.UserIDFromContext(ctx)
	kbIDs = dedupeStrings(kbIDs)
	removedKBIDs := make(map[string]struct{}, len(removeKbIDs))
	for _, kbID := range removeKbIDs {
		removedKBIDs[kbID] = struct{}{}
	}
	// Datasets this request actually added documents to. The version is
	// recorded per dataset at the end: one request is one change, however many
	// files it carried.
	touchedKBIDs := make(map[string]struct{})
	// One version per dataset per request, so the change set is collected per
	// dataset while the files are converted and written with that version.
	changesByKB := make(map[string][]entity.DatasetVersionChange)
	// The rows are prepared here - reading the datasets, numbering the names and
	// resolving the parsers all touch the metadata database - and written by a
	// single transaction below.
	type preparedConversion struct {
		kbID    string
		fileID  string
		docName string
		doc     *entity.Document
		mapping *entity.File2Document
	}
	var prepared []preparedConversion
	for _, fileID := range fileIDs {
		mappings, err := s.file2DocumentDAO.GetByFileID(ctx, dao.DB, fileID)
		if err != nil {
			return fmt.Errorf("load file links: %w", err)
		}

		existingKBIDs := make(map[string]struct{})
		for _, m := range mappings {
			if m.DocumentID == nil {
				continue
			}
			doc, getErr := s.documentDAO.GetByID(ctx, dao.DB, *m.DocumentID)
			if errors.Is(getErr, gorm.ErrRecordNotFound) {
				// Only retire this stale mapping, never a newly restored document's link.
				missing := dao.DB.Model(&entity.Document{}).Select("1").Where("id = ?", *m.DocumentID)
				if err := dao.DB.WithContext(ctx).Where("id = ? AND NOT EXISTS (?)", m.ID, missing).
					Delete(&entity.File2Document{}).Error; err != nil {
					return fmt.Errorf("remove stale document link: %w", err)
				}
				continue
			}
			if getErr != nil {
				return fmt.Errorf("load linked document: %w", getErr)
			}
			if doc == nil {
				return permission.ErrResourceNotFound
			}
			existingKBIDs[doc.KbID] = struct{}{}
			if _, remove := removedKBIDs[doc.KbID]; remove {
				if err := permission.NewDatabaseChecker(dao.DB).CheckResource(permission.WithoutRequestCache(ctx),
					permission.ResourceRef{Kind: permission.ResourceKindDocument, ID: doc.ID}, permission.OperationDeleteContent); err != nil {
					return err
				}
				if err = s.documentSvc.RemoveLinkedDocument(ctx, doc.ID); err != nil {
					return fmt.Errorf("remove linked document %s: %w", doc.ID, err)
				}
			}
		}

		// Reload the source file.
		file, err := s.fileDAO.GetByID(ctx, dao.DB, fileID)
		if err != nil {
			return err
		}
		if file == nil {
			return ErrLinkFileNotFound
		}

		// Create a document + mapping in each target KB.
		for _, kbID := range kbIDs {
			if _, exists := existingKBIDs[kbID]; exists {
				continue
			}
			kb, err := s.kbDAO.GetByID(ctx, dao.DB, kbID)
			if err != nil {
				return err
			}
			if kb == nil {
				return ErrLinkDatasetNotFound
			}

			// Generate a non-colliding document name within the dataset so that
			// linking does not silently create duplicate-name documents in the
			// same KB.
			docName, err := s.documentSvc.UniqueDocumentName(ctx, kbID, file.Name)
			if err != nil {
				return fmt.Errorf("name linked document: %w", err)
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

			touchedKBIDs[kbID] = struct{}{}
			changesByKB[kbID] = append(changesByKB[kbID],
				documentVersionChange(entity.DatasetVersionChangeActionAdd, doc))
			prepared = append(prepared, preparedConversion{
				kbID:    kbID,
				fileID:  fileID,
				docName: docName,
				doc:     doc,
				mapping: &entity.File2Document{
					ID:         common.GenerateUUID(),
					FileID:     &fileID,
					DocumentID: &doc.ID,
				},
			})
		}
	}
	// Every document this request adds, their file links and one version per
	// dataset commit together: a conversion is one change to all the datasets it
	// touches, and half of it would be documents whose addition nothing recorded.
	if len(prepared) > 0 {
		if err := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			// Lock files before dataset counters, matching File Manager deletion.
			var sources []entity.File
			if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id").
				Where("id IN ?", fileIDs).Order("id").Find(&sources).Error; err != nil {
				return err
			}
			if len(sources) != len(fileIDs) {
				return ErrLinkFileNotFound
			}
			// Seed every touched dataset's baseline before the first document
			// goes in, so version 0 holds the set the conversion started from.
			targets := make([]string, 0, len(touchedKBIDs))
			for kbID := range touchedKBIDs {
				targets = append(targets, kbID)
			}
			sort.Strings(targets)
			for _, kbID := range targets {
				if err := datasetversion.EnsureBaseline(ctx, tx, kbID, ""); err != nil {
					return fmt.Errorf("convertFiles: record the baseline of dataset %s: %w", kbID, err)
				}
			}
			for _, p := range prepared {
				if err := s.documentSvc.insertDocumentTx(ctx, tx, p.doc); err != nil {
					return fmt.Errorf("convertFiles: create document %s in dataset %s: %w", p.docName, p.kbID, err)
				}
				if err := s.file2DocumentDAO.Create(ctx, tx, p.mapping); err != nil {
					return fmt.Errorf("convertFiles: link file %s to document %s: %w", p.fileID, p.doc.ID, err)
				}
			}
			for kbID := range touchedKBIDs {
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
			return err
		}
	}
	return nil
}

// getAllInnermostFileIDs recursively collects all non-folder file IDs under a folder.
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
