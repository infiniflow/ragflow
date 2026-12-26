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

package file

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/storage"
	"ragflow/internal/utility"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// GetRootFolder gets or creates root folder for the active tenant.
func (s *FileService) GetRootFolder(ctx context.Context) (map[string]interface{}, error) {
	userID := permission.UserIDFromContext(ctx)
	if userID == "" {
		return nil, permission.ErrUnauthenticated
	}
	tenantID := permission.TenantIDFromContext(ctx)
	if tenantID == "" {
		tenantID = userID
	}
	file, err := s.fileDAO.GetRootFolder(ctx, dao.DB, tenantID)
	if err != nil {
		return nil, err
	}
	if err = checkFileAccess(ctx, file, permission.OperationRead); err != nil {
		return nil, err
	}
	return s.toFileResponse(file), nil
}

// lookupError classifies a file lookup failure: a missing row is a client-facing
// not-found (CodeNotFound), while any other error (connection loss, timeout,
// etc.) is returned unchanged so handlers keep reporting it as a server error.
func lookupError(err error, message string) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return common.NewCodedError(common.CodeNotFound, message)
	}
	return err
}

// ListFilesForTenant allows active tenant members to browse files owned by an active member.
func (s *FileService) ListFilesForTenant(ctx context.Context, tenantID, accessUserID, pfID string, page, pageSize int, terms []dao.OrderTerm, keywords string) (*ListFilesResponse, error) {
	userID := permission.UserIDFromContext(ctx)
	if userID == "" {
		return nil, permission.ErrUnauthenticated
	}
	if accessUserID == "" {
		accessUserID = userID
	}
	if tenantID != currentFileTenantID(ctx) {
		return nil, permission.ErrResourceNotFound
	}
	if userID != tenantID {
		if err := permission.NewDatabaseChecker(dao.DB).CheckTenant(ctx, tenantID, permission.TenantMember); err != nil {
			return nil, err
		}
	}
	if err := s.validateFileAccessOwner(ctx, tenantID, userID, accessUserID); err != nil {
		return nil, err
	}
	return s.listFiles(ctx, tenantID, accessUserID, pfID, page, pageSize, terms, keywords)
}

func (s *FileService) listFiles(ctx context.Context, tenantID, accessUserID, pfID string, page, pageSize int, terms []dao.OrderTerm, keywords string) (*ListFilesResponse, error) {
	if tenantID == "" {
		return nil, permission.ErrInvalidPermission
	}
	ctx = permission.WithTenantID(ctx, tenantID)
	// If pfID is empty, get root folder and initialize dataset docs
	if pfID == "" {
		rootFolder, err := s.fileDAO.GetRootFolder(ctx, dao.DB, tenantID)
		if err != nil {
			return nil, fmt.Errorf("failed to get root folder: %w", err)
		}
		if err := checkFileAccessForOwner(ctx, rootFolder, permission.OperationRead, accessUserID); err != nil {
			return nil, err
		}
		pfID = rootFolder.ID

		// Dataset document entries are attributed to their dataset owner, then
		// filtered below by accessUserID.
		if tenantID == accessUserID {
			// Initialize skills folder (matching Python init_skills_folder logic)
			if err = s.initSkillsFolder(ctx, pfID, tenantID); err != nil {
				return nil, fmt.Errorf("failed to initialize skills folder: %w", err)
			}
		}
		if err = s.initDatasetDocs(ctx, pfID, tenantID); err != nil {
			return nil, fmt.Errorf("failed to initialize dataset docs: %w", err)
		}
	}

	// Check if parent folder exists
	folder, err := s.fileDAO.GetByID(ctx, dao.DB, pfID)
	if err != nil {
		return nil, lookupError(err, "folder not found")
	}
	if folder.Type != FileTypeFolder {
		return nil, permission.ErrResourceNotFound
	}
	if folder.TenantID != tenantID {
		return nil, permission.ErrResourceNotFound
	}
	if err := s.checkFilePathAccessForOwner(ctx, tenantID, folder.ID, accessUserID); err != nil {
		return nil, err
	}

	// Filter by file owner in SQL before counting and paginating.
	excludeSkills := folder.ID == folder.ParentID
	files, total, err := s.fileDAO.GetByPfIDForOwner(ctx, dao.DB, tenantID, accessUserID, pfID, page, pageSize, terms, keywords, excludeSkills, func(query *gorm.DB) *gorm.DB {
		return permission.ApplyDatasetFileAvailability(ctx, dao.DB, query)
	})
	if err != nil {
		return nil, err
	}

	// Get parent folder
	parentFolder, err := s.fileDAO.GetParentFolder(ctx, dao.DB, pfID)
	if err != nil {
		return nil, fmt.Errorf("folder not found")
	}
	if parentFolder.TenantID != tenantID {
		return nil, permission.ErrResourceNotFound
	}

	// Process files to add additional info, deduplicating by ID as a safety net
	// against any leftover duplicate rows (e.g. duplicate 'skills' or '.knowledgebase' folders).
	fileResponses := make([]map[string]interface{}, 0, len(files))
	seenIDs := make(map[string]struct{})
	for _, file := range files {
		if _, ok := seenIDs[file.ID]; ok {
			continue
		}
		seenIDs[file.ID] = struct{}{}
		fileInfo := s.toFileInfo(file)

		// If folder, calculate size and check for child folders
		if file.Type == FileTypeFolder {
			folderSize, err := s.fileDAO.GetFolderSize(ctx, dao.DB, file.ID)
			if err == nil {
				fileInfo.Size = folderSize
			}
			hasChild, err := s.fileDAO.HasChildFolder(ctx, dao.DB, file.ID)
			if err == nil {
				fileInfo.HasChildFolder = hasChild
			}
			fileInfo.KbsInfo = []map[string]interface{}{}
		} else {
			// Get KB info for non-folder files
			kbsInfo, err := s.file2DocumentDAO.GetKBInfoByFileID(ctx, dao.DB, file.ID)
			if err != nil {
				kbsInfo = []map[string]interface{}{}
			}
			fileInfo.KbsInfo = kbsInfo
		}

		fileResponses = append(fileResponses, s.fileInfoToResponse(fileInfo))
	}

	return &ListFilesResponse{
		Total:        total,
		Files:        fileResponses,
		ParentFolder: s.toFileResponse(parentFolder),
	}, nil
}

// initDatasetDocs initializes dataset documents for tenant.
func (s *FileService) initDatasetDocs(ctx context.Context, rootID, tenantID string) error {
	return s.fileDAO.InitDatasetDocs(ctx, dao.DB, rootID, tenantID, s.file2DocumentDAO)
}

// initSkillsFolder initializes the skills folder under the root folder.
// Deduplicates duplicate entries that may have been created by
// concurrent race conditions (TOCTOU).
func (s *FileService) initSkillsFolder(ctx context.Context, rootID, tenantID string) error {
	existing, err := s.fileDAO.Query(ctx, dao.DB, SkillsFolderName, rootID, tenantID)
	if err != nil {
		return err
	}
	if len(existing) > 0 {
		if len(existing) > 1 {
			common.Logger.Warn(fmt.Sprintf(
				"Found %d duplicate '%s' folders under root %s, keeping only the first",
				len(existing), SkillsFolderName, rootID,
			))
			keepID := existing[0].ID
			for _, dup := range existing[1:] {
				children, _ := s.fileDAO.ListAllFilesByParentID(ctx, dao.DB, dup.ID)
				for _, child := range children {
					if err := s.fileDAO.UpdateByID(ctx, dao.DB, child.ID, map[string]interface{}{"parent_id": keepID}); err != nil {
						common.Logger.Warn(fmt.Sprintf("Failed to update child folder %s: %v", child.ID, err))
					}
				}
				if err := s.fileDAO.Delete(ctx, dao.DB, dup.ID); err != nil {
					common.Logger.Warn(fmt.Sprintf("Failed to delete duplicate skills folder %s: %v", dup.ID, err))
				}
			}
		}
		return nil
	}

	folder := &entity.File{
		ID:         common.GenerateToken(),
		ParentID:   rootID,
		UserID:     tenantID,
		TenantID:   tenantID,
		CreatedBy:  tenantID,
		Name:       SkillsFolderName,
		Type:       FileTypeFolder,
		Size:       0,
		SourceType: "",
	}
	return s.fileDAO.Insert(ctx, dao.DB, folder)
}

// toFileResponse converts file model to response format
func (s *FileService) toFileResponse(file *entity.File) map[string]interface{} {
	result := map[string]interface{}{
		"id":          file.ID,
		"parent_id":   file.ParentID,
		"tenant_id":   file.TenantID,
		"created_by":  file.CreatedBy,
		"name":        file.Name,
		"size":        file.Size,
		"type":        file.Type,
		"create_time": file.CreateTime,
		"update_time": file.UpdateTime,
	}

	if file.Location != nil {
		result["location"] = *file.Location
	}
	result["source_type"] = file.SourceType

	return result
}

// toFileInfo converts file model to FileInfo
func (s *FileService) toFileInfo(file *entity.File) *FileInfo {
	return &FileInfo{
		File:           file,
		Size:           file.Size,
		KbsInfo:        []map[string]interface{}{},
		HasChildFolder: false,
	}
}

// fileInfoToResponse converts FileInfo to response map
func (s *FileService) fileInfoToResponse(info *FileInfo) map[string]interface{} {
	result := map[string]interface{}{
		"id":          info.File.ID,
		"parent_id":   info.File.ParentID,
		"tenant_id":   info.File.TenantID,
		"created_by":  info.File.CreatedBy,
		"name":        info.File.Name,
		"size":        info.Size,
		"type":        info.File.Type,
		"create_time": info.File.CreateTime,
		"update_time": info.File.UpdateTime,
		"kbs_info":    info.KbsInfo,
	}

	if info.File.Location != nil {
		result["location"] = *info.File.Location
	}
	result["source_type"] = info.File.SourceType

	if info.File.Type == "folder" {
		result["has_child_folder"] = info.HasChildFolder
	}

	return result
}

// GetParentFolder gets parent folder of a file with permission check
func (s *FileService) GetParentFolder(ctx context.Context, fileID string) (map[string]interface{}, error) {
	// Get file
	file, err := s.fileDAO.GetByID(ctx, dao.DB, fileID)
	if err != nil {
		return nil, lookupError(err, "file or folder not found")
	}

	// Permission check
	if err := checkFileAccess(ctx, file, permission.OperationRead); err != nil {
		return nil, err
	}

	// Get parent folder
	parentFolder, err := s.fileDAO.GetParentFolder(ctx, dao.DB, fileID)
	if err != nil {
		return nil, err
	}
	if err := checkFileAccess(ctx, parentFolder, permission.OperationRead); err != nil {
		return nil, err
	}

	return s.toFileResponse(parentFolder), nil
}

// GetAllParentFolders gets all parent folders in path with permission check
func (s *FileService) GetAllParentFolders(ctx context.Context, fileID string) ([]map[string]interface{}, error) {
	return s.getAllParentFolders(ctx, "", permission.UserIDFromContext(ctx), fileID)
}

// GetAllParentFoldersForTenant allows active tenant members to resolve file paths owned by an active member.
func (s *FileService) GetAllParentFoldersForTenant(ctx context.Context, tenantID, accessUserID, fileID string) ([]map[string]interface{}, error) {
	if tenantID == "" {
		return nil, permission.ErrInvalidPermission
	}
	userID := permission.UserIDFromContext(ctx)
	if userID == "" {
		return nil, permission.ErrUnauthenticated
	}
	if accessUserID == "" {
		accessUserID = userID
	}
	if tenantID != currentFileTenantID(ctx) {
		return nil, permission.ErrResourceNotFound
	}
	if userID != tenantID {
		if err := permission.NewDatabaseChecker(dao.DB).CheckTenant(ctx, tenantID, permission.TenantMember); err != nil {
			return nil, err
		}
	}
	if err := s.validateFileAccessOwner(ctx, tenantID, userID, accessUserID); err != nil {
		return nil, err
	}
	return s.getAllParentFolders(ctx, tenantID, accessUserID, fileID)
}

func (s *FileService) getAllParentFolders(ctx context.Context, tenantID, accessUserID, fileID string) ([]map[string]interface{}, error) {
	// Get file
	file, err := s.fileDAO.GetByID(ctx, dao.DB, fileID)
	if err != nil {
		return nil, lookupError(err, "file or folder not found")
	}
	if tenantID != "" && file.TenantID != tenantID {
		return nil, permission.ErrResourceNotFound
	}

	// Permission check
	if err := checkFileAccessForOwner(ctx, file, permission.OperationRead, accessUserID); err != nil {
		return nil, err
	}

	// Get all parent folders
	parentFolders, err := s.fileDAO.GetAllParentFolders(ctx, dao.DB, fileID)
	if err != nil {
		return nil, err
	}
	for _, folder := range parentFolders {
		if tenantID != "" && folder.TenantID != tenantID {
			return nil, permission.ErrResourceNotFound
		}
		if err := checkFileAccessForOwner(ctx, folder, permission.OperationRead, accessUserID); err != nil {
			return nil, err
		}
	}

	// Convert to response format
	result := make([]map[string]interface{}, len(parentFolders))
	for i, folder := range parentFolders {
		result[i] = s.toFileResponse(folder)
	}

	return result, nil
}

func (s *FileService) checkFilePathAccessForOwner(ctx context.Context, tenantID, fileID, accessUserID string) error {
	folders, err := s.fileDAO.GetAllParentFolders(ctx, dao.DB, fileID)
	if err != nil {
		return err
	}
	for _, folder := range folders {
		if folder.TenantID != tenantID {
			return permission.ErrResourceNotFound
		}
		if err = checkFileAccessForOwner(ctx, folder, permission.OperationRead, accessUserID); err != nil {
			return err
		}
	}
	return nil
}

func (s *FileService) validateFileAccessOwner(ctx context.Context, tenantID, userID, accessUserID string) error {
	if accessUserID == userID {
		return nil
	}
	if tenantID == userID {
		return permission.ErrResourceNotFound
	}
	if _, err := s.userTenantDAO.FilterByUserIDAndTenantID(ctx, dao.DB, accessUserID, tenantID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return permission.ErrResourceNotFound
		}
		return err
	}
	return nil
}

func (s *FileService) createFolderRecursive(ctx context.Context, parentFolder *entity.File, names []string, count int, tenantID string) (*entity.File, error) {
	if count > len(names)-2 {
		return parentFolder, nil
	}

	newFolder, _, err := s.destinationFolder(ctx, parentFolder.ID, tenantID, names[count])
	if err != nil {
		return nil, err
	}

	return s.createFolderRecursive(ctx, newFolder, names, count+1, tenantID)
}

// CreateFolder creates a new folder or virtual file
func (s *FileService) CreateFolder(ctx context.Context, name, parentID, fileType string) (map[string]interface{}, error) {
	userID := permission.UserIDFromContext(ctx)
	if userID == "" {
		return nil, permission.ErrUnauthenticated
	}
	tenantID := permission.TenantIDFromContext(ctx)
	if tenantID == "" {
		tenantID = userID
	}
	var err error
	// "/" is the root folder name and the path separator used by recursive
	// folder creation, so names containing it collide with the root folder
	// and break path-based lookups.
	if strings.Contains(name, "/") {
		return nil, errors.New(`folder name cannot contain "/"`)
	}

	if parentID == "" {
		rootFolder, err := s.fileDAO.GetRootFolder(ctx, dao.DB, tenantID)
		if err != nil {
			return nil, fmt.Errorf("failed to get root folder: %w", err)
		}
		parentID = rootFolder.ID
	}

	parentFolder, err := s.fileDAO.GetByID(ctx, dao.DB, parentID)
	if err != nil || parentFolder == nil || parentFolder.Type != FileTypeFolder {
		return nil, fmt.Errorf("parent folder not found")
	}
	if parentFolder.TenantID != tenantID {
		return nil, permission.ErrResourceNotFound
	}
	if err = checkFileAccess(ctx, parentFolder, permission.OperationCreate); err != nil {
		return nil, err
	}

	if fileType == "" {
		fileType = FileTypeVirtual
	}
	if fileType != FileTypeFolder {
		fileType = FileTypeVirtual
	}

	var folder *entity.File
	err = withFolderMetadata(ctx, parentID, tenantID, func(db *gorm.DB) error {
		existsInParent := func(candidate string) (bool, error) {
			return s.fileDAO.NameExists(ctx, db, candidate, parentID, tenantID, "")
		}
		unique := common.UniqueFileName
		if fileType == FileTypeFolder {
			unique = common.UniqueName
		}
		uniqueName, err := unique(name, common.NameLimit255, existsInParent)
		if err != nil {
			return err
		}
		folder, err = s.fileDAO.CreateFolder(ctx, db, parentID, tenantID, userID, uniqueName, fileType)
		if err != nil {
			return fmt.Errorf("failed to create folder: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return s.toFileResponse(folder), nil
}

// ErrMoveCleanup indicates that metadata committed but at least one old
// object may remain. Callers should surface the warning without retrying the move.
var ErrMoveCleanup = errors.New("move committed with incomplete source cleanup")

// ErrPartialMoveCleanup accompanies a failed batch. Only earlier items
// committed, so this warning must never turn the failure into success.
var ErrPartialMoveCleanup = errors.New("an old copy of a moved file may still be in storage")

// A later error takes precedence over a cleanup warning. Keep the original
// cause so the handler cannot mistake a partially failed batch for success.
func moveResult(err, warning error) error {
	if err == nil {
		return warning
	}
	if warning != nil && !errors.Is(err, ErrPartialMoveCleanup) {
		return fmt.Errorf("%w (%w)", err, ErrPartialMoveCleanup)
	}
	return err
}

// MoveFiles moves and/or renames files
// Follows Linux mv semantics:
// - new_name only: rename in place (no storage operation)
// - dest_file_id only: move to new folder (keep names)
// - both: move and rename simultaneously
func (s *FileService) MoveFiles(ctx context.Context, srcFileIDs []string, destFileID string, newName string) error {
	userID := permission.UserIDFromContext(ctx)
	if userID == "" {
		return permission.ErrUnauthenticated
	}
	files, err := s.fileDAO.GetByIDs(ctx, dao.DB, srcFileIDs)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errors.New("source files not found")
	}
	filesByID := make(map[string]*entity.File, len(files))
	for _, file := range files {
		filesByID[file.ID] = file
	}

	for _, fileID := range srcFileIDs {
		file, ok := filesByID[fileID]
		if !ok {
			return errors.New("file or folder not found")
		}
		if file.TenantID == "" {
			return errors.New("tenant not found")
		}
		documentOperation := permission.Operation("")
		if newName != "" {
			documentOperation = permission.OperationUpdate
		}
		if err := s.checkFileTreeAccess(ctx, file, permission.OperationUpdate, documentOperation); err != nil {
			return err
		}
		if destFileID != "" && file.Type == FileTypeFolder {
			entries, err := s.fileDAO.ListDescendants(ctx, dao.DB, file.ID)
			if err != nil {
				return err
			}
			entries = append(entries, *file)
			for _, entry := range entries {
				if entry.Type == FileTypeFolder && (entry.SourceType == string(entity.FileSourceKnowledgebase) || entry.DatasetID != nil && *entry.DatasetID != "") {
					return errors.New("dataset-managed folders cannot be moved")
				}
			}
		}
	}

	if ok, msg := s.checkSourcesDisjoint(ctx, files); !ok {
		return errors.New(msg)
	}

	var destFolder *entity.File
	if destFileID != "" {
		destFolder, err = s.fileDAO.GetByID(ctx, dao.DB, destFileID)
		if err != nil || destFolder == nil || destFolder.Type != FileTypeFolder {
			return errors.New("parent folder not found")
		}
		if err := checkFileAccess(ctx, destFolder, permission.OperationCreate); err != nil {
			return err
		}

		destAncestors, err := s.fileDAO.GetAllParentFolders(ctx, dao.DB, destFolder.ID)
		if err != nil {
			return errors.New("parent folder not found")
		}
		destAncestorIDs := make(map[string]struct{}, len(destAncestors))
		for _, folder := range destAncestors {
			destAncestorIDs[folder.ID] = struct{}{}
		}
		for _, file := range files {
			if file.Type != FileTypeFolder {
				continue
			}
			if file.ID == destFolder.ID {
				return errors.New("cannot move a folder to itself")
			}
			if _, ok := destAncestorIDs[file.ID]; ok {
				return errors.New("cannot move a folder into its own subfolder")
			}
		}
	}

	trimmedName := strings.TrimSpace(newName)
	if newName != "" && trimmedName == "" {
		return errors.New("new_name must not be blank")
	}
	newName = trimmedName
	if newName != "" {
		if err := common.ValidateNameRunes(newName, common.NameLimit255); err != nil {
			return err
		}
		if len(srcFileIDs) > 1 {
			return errors.New("new name can only be used with a single file")
		}
		if strings.Contains(newName, "/") {
			return errors.New(`Name cannot contain "/"`)
		}

		file := filesByID[srcFileIDs[0]]
		if file.Type != FileTypeFolder && utility.GetFileExtension(file.Name) != utility.GetFileExtension(newName) {
			return errors.New("The extension of file can't be changed")
		}

		if destFolder == nil || destFolder.ID == file.ParentID {
			return s.renameInPlace(ctx, file, newName)
		}
		taken, err := s.fileDAO.NameExists(ctx, dao.DB, newName, destFolder.ID, file.TenantID, file.ID)
		if err != nil {
			return fmt.Errorf("failed to query existing files: %w", err)
		}
		if taken {
			return errors.New("duplicated file name in the same folder")
		}
	} else if destFolder != nil {
		if err := checkMergeNames(ctx, srcFileIDs, false); err != nil {
			return err
		}
		for _, file := range files {
			exists, err := s.fileDAO.NameExists(ctx, dao.DB, file.Name, destFolder.ID, file.TenantID, file.ID)
			if err != nil {
				return fmt.Errorf("failed to query existing files: %w", err)
			}
			if exists {
				return errors.New("Duplicated file name in the same folder.")
			}
		}
	}

	if destFolder == nil {
		return errors.New("new_name is required for rename")
	}
	var warning error
	for _, fileID := range srcFileIDs {
		err := s.moveEntryRecursive(ctx, filesByID[fileID], destFolder, newName, false)
		if errors.Is(err, ErrMoveCleanup) {
			warning = ErrMoveCleanup
		} else if err != nil {
			return moveResult(err, warning)
		}
	}
	return warning
}

// Use the same column collation as the folder lookup during a move. At the
// top level IDs select entries. For overlapping folders, compare their children.
func checkMergeNames(ctx context.Context, ids []string, nested bool) error {
	if len(ids) < 2 {
		return nil
	}
	entries := dao.DB.WithContext(ctx).Model(&entity.File{})
	if nested {
		entries = entries.Where("parent_id IN ? AND id <> parent_id", ids)
	} else {
		entries = entries.Where("id IN ?", ids)
	}
	entries = entries.Session(&gorm.Session{})
	if !nested {
		// Top-level file moves use NameExists, which folds case even on
		// databases where two folders differing only by case stay separate.
		var conflict int
		if err := entries.Select("1").Group("LOWER(name)").
			Having("COUNT(*) > 1 AND SUM(CASE WHEN type = ? THEN 0 ELSE 1 END) > 0", FileTypeFolder).
			Limit(1).Scan(&conflict).Error; err != nil {
			return err
		}
		if conflict != 0 {
			return errors.New("duplicated file name in the same folder")
		}
	}
	var groups []struct {
		Name    string
		Total   int64
		Folders int64
	}
	if err := entries.Select("name, COUNT(*) AS total, SUM(CASE WHEN type = ? THEN 1 ELSE 0 END) AS folders", FileTypeFolder).
		Group("name").Having("COUNT(*) > 1").Scan(&groups).Error; err != nil {
		return err
	}
	for _, group := range groups {
		if nested && group.Folders == 0 {
			continue // Same-named child files keep separate storage keys.
		}
		if group.Folders != group.Total {
			return errors.New("duplicated file name in the same folder")
		}
		var folders []string
		if err := entries.Where("name = ? AND type = ?", group.Name, FileTypeFolder).Pluck("id", &folders).Error; err != nil {
			return err
		}
		if err := checkMergeNames(ctx, folders, true); err != nil {
			return err
		}
	}
	return nil
}

// checkSourcesDisjoint reports false with a message when a selected source
// entry is an ancestor or descendant of another selected source entry.
// moveEntryRecursive already relocates and deletes an entire subtree, so a
// descendant selected alongside its ancestor would otherwise be processed
// twice, recreating a duplicate folder or moving an already-removed object.
func (s *FileService) checkSourcesDisjoint(ctx context.Context, files []*entity.File) (bool, string) {
	if len(files) < 2 {
		return true, ""
	}

	srcIDs := make(map[string]struct{}, len(files))
	for _, f := range files {
		srcIDs[f.ID] = struct{}{}
	}

	for _, file := range files {
		ancestors, err := s.fileDAO.GetAllParentFolders(ctx, dao.DB, file.ID)
		if err != nil {
			return false, "failed to check source folder hierarchy: " + err.Error()
		}
		for _, ancestor := range ancestors {
			if ancestor.ID == file.ID {
				// GetAllParentFolders includes the entry itself.
				continue
			}
			if _, ok := srcIDs[ancestor.ID]; ok {
				return false, "cannot move a folder together with its descendant"
			}
		}
	}

	return true, ""
}

// In-place renames share the destination reservation with moves and uploads.
// Cross-folder moves already hold it when they rename linked documents.
func (s *FileService) renameInPlace(ctx context.Context, file *entity.File, name string) error {
	return withFolderMetadata(ctx, file.ParentID, file.TenantID, func(db *gorm.DB) error {
		if err := s.renameLinkedDocuments(ctx, db, file.ID, file.ParentID, name); err != nil {
			return fmt.Errorf("Document rename: %w", err)
		}
		return nil
	})
}

// renameLinkedDocuments renames every knowledgebase document linked to the
// given file so the new name is reflected in all linked datasets. Only the
// document name is synced; no other denormalized field is updated on rename.
func (s *FileService) renameLinkedDocuments(ctx context.Context, db *gorm.DB, fileID, parentID, newName string) error {
	return s.withLockedFileLinks(ctx, db, fileID, permission.OperationUpdate, func(tx *gorm.DB, file *entity.File, links []*entity.File2Document) error {
		if file.ParentID != parentID {
			return errors.New("file changed during rename, retry the operation")
		}
		available, err := common.NameAvailable(file.Name, newName, func(candidate string) (bool, error) {
			return s.fileDAO.NameExists(ctx, tx, candidate, parentID, file.TenantID, file.ID)
		})
		if err != nil {
			return err
		}
		if !available {
			return errors.New("duplicated file name in the same folder")
		}
		if err := s.fileDAO.UpdateByID(ctx, tx, file.ID, map[string]interface{}{"name": newName}); err != nil {
			return err
		}
		documentDAO := dao.NewDocumentDAO()
		for _, link := range links {
			if link.DocumentID == nil {
				continue
			}
			if err := documentDAO.UpdateByID(ctx, tx, *link.DocumentID, map[string]interface{}{"name": newName}); err != nil {
				return err
			}
		}
		return nil
	})
}

// The desktop process is the only SQLite writer. Reserve the destination in
// process so slow object I/O never holds SQLite's database-wide writer lock.
var sqliteFolderWrites sync.Map // folder ID -> chan struct{} closed on release

// Cross-process writers need a database row lock during storage I/O. Leave
// at least half of each bounded pool available to other metadata requests.
var folderWriteSlots sync.Map // configured pool size -> chan struct{}

func withLockedFolder(ctx context.Context, folderID, tenantID string, allowDeleted bool, run func(*gorm.DB) error) error {
	if dao.DB.Name() == "sqlite" {
		done := make(chan struct{})
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			wait, busy := sqliteFolderWrites.LoadOrStore(folderID, done)
			if !busy {
				defer close(done)
				defer sqliteFolderWrites.Delete(folderID)
				if allowDeleted {
					if err := checkWriteFolder(dao.DB.WithContext(ctx), folderID, tenantID, true); err != nil {
						return err
					}
				}
				return run(dao.DB)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-wait.(chan struct{}):
			}
		}
	}
	pool, err := dao.DB.DB()
	if err != nil {
		return err
	}
	if limit := pool.Stats().MaxOpenConnections; limit > 1 {
		slots, _ := folderWriteSlots.LoadOrStore(limit, make(chan struct{}, limit/2))
		budget := slots.(chan struct{})
		select {
		case budget <- struct{}{}:
			defer func() { <-budget }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	// Wait for a connection and the row lock under the request context. Once
	// copying starts, cancellation must not release the lock under the write.
	return dao.DB.WithContext(ctx).Connection(func(conn *gorm.DB) error {
		return conn.WithContext(context.WithoutCancel(ctx)).Transaction(func(tx *gorm.DB) error {
			if err := checkWriteFolder(tx.WithContext(ctx), folderID, tenantID, allowDeleted); err != nil {
				return err
			}
			return run(tx)
		})
	})
}

func checkWriteFolder(db *gorm.DB, folderID, tenantID string, allowDeleted bool) error {
	// Only cleanup may proceed after a folder disappears. Folder IDs are
	// generated on creation and new writes require a live parent. Distinguish
	// a deleted row from one belonging to another tenant or a regular file.
	var folder entity.File
	result := db.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "tenant_id", "type").
		Where("id = ?", folderID).Limit(1).Find(&folder)
	if result.Error != nil {
		return result.Error
	}
	if allowDeleted && result.RowsAffected == 0 {
		return nil
	}
	if folder.ID != folderID || folder.TenantID != tenantID || folder.Type != FileTypeFolder {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// Reserve the SQLite writer before the first read. An unrelated WAL commit
// would otherwise invalidate the snapshot before an insert or delete. These
// short transactions contain metadata changes only, never object I/O.
func withFolderMetadata(ctx context.Context, folderID, tenantID string, run func(*gorm.DB) error) error {
	return withLockedFolder(ctx, folderID, tenantID, false, func(db *gorm.DB) error {
		if db.Name() != "sqlite" {
			return run(db)
		}
		return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			result := tx.Model(&entity.File{}).
				Where("id = ? AND tenant_id = ? AND type = ?", folderID, tenantID, FileTypeFolder).
				UpdateColumn("id", gorm.Expr("id"))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return gorm.ErrRecordNotFound
			}
			return run(tx)
		})
	})
}

func (s *FileService) checkEntryName(db *gorm.DB, entry *entity.File, nested bool) error {
	if nested {
		// Only other files can share the name of a merged child.
		var folders int64
		if err := db.Model(&entity.File{}).Where("name = ? AND parent_id = ? AND tenant_id = ? AND type = ?",
			entry.Name, entry.ParentID, entry.TenantID, FileTypeFolder).Count(&folders).Error; err != nil {
			return err
		}
		if folders > 0 {
			return errors.New("duplicated file name in the same folder")
		}
		return nil
	}
	taken, err := s.fileDAO.NameExists(db.Statement.Context, db, entry.Name, entry.ParentID, entry.TenantID, entry.ID)
	if err != nil {
		return err
	}
	if taken {
		return errors.New("duplicated file name in the same folder")
	}
	return nil
}

func (s *FileService) saveFolderEntry(db *gorm.DB, entry *entity.File, nested bool, save func(*gorm.DB) error) error {
	if db.Name() != "sqlite" {
		return save(db) // Already in the transaction holding the folder row.
	}
	// Write first to avoid upgrading a stale SQLite read snapshot. Roll back
	// if a delete or rename changed the destination during the object write.
	return db.Transaction(func(tx *gorm.DB) error {
		if err := save(tx); err != nil {
			return err
		}
		if err := checkWriteFolder(tx, entry.ParentID, entry.TenantID, false); err != nil {
			return err
		}
		return s.checkEntryName(tx, entry, nested)
	})
}

// Return the attempted key even when the storage response is lost. Either
// the storage write or the database commit may have succeeded on the server.
func writeFolderObject(ctx context.Context, store storage.Storage, folderID, tenantID string, write func(context.Context, *gorm.DB) (string, error)) error {
	var written string
	err := withLockedFolder(ctx, folderID, tenantID, false, func(db *gorm.DB) error {
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
		defer cancel()
		var err error
		written, err = write(writeCtx, db)
		return err
	})
	if err != nil && written != "" {
		_ = removeUnreferencedObject(ctx, store, folderID, tenantID, written) // Logged separately from the write error.
	}
	return err
}

// Compensation and source cleanup can race to delete the same key. Reserve
// its folder through the entire delete (including retries) so a newer write
// cannot reuse the key between the reference check and the last attempt.
func removeUnreferencedObject(ctx context.Context, store storage.Storage, folderID, tenantID, key string) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	cleanupErr := withLockedFolder(cleanupCtx, folderID, tenantID, true, func(db *gorm.DB) error {
		var refs int64
		query := db.WithContext(cleanupCtx).Model(&entity.File{}).Where("parent_id = ? AND location = ?", folderID, key)
		if db.Name() == "mysql" {
			// Object keys are byte-exact even under a case-insensitive collation.
			query = query.Where("CAST(location AS BINARY) = CAST(? AS BINARY)", key)
		}
		if err := query.Count(&refs).Error; err != nil {
			return err
		}
		if refs != 0 {
			return nil
		}
		return storage.RemoveBlob(cleanupCtx, store, folderID, key)
	})
	if cleanupErr != nil {
		common.Warn("Failed to clean up file object", zap.String("bucket", folderID), zap.String("key", key), zap.Error(cleanupErr))
	}
	return cleanupErr
}

// Moves preserve a free name that fits, then use a flat ID prefix. A bare
// file ID may itself be a regular file on desktop. Uploads use numbered names.
func uniqueStorageLocation(ctx context.Context, store storage.Storage, bucket, fileID, name string) (string, error) {
	const limit = utility.StorageKeyMaxBytes
	prefix := ""
	if fileID != "" {
		if len(name) <= limit {
			exists, err := store.ObjectExists(ctx, bucket, name)
			if err != nil || !exists {
				return name, err
			}
		}
		prefix = fileID + "-"
	}
	for attempt := 0; ; attempt++ {
		key := prefix + utility.StorageObjectName(name, attempt, limit-len(prefix))
		exists, err := store.ObjectExists(ctx, bucket, key)
		if err != nil || !exists {
			return key, err
		}
	}
}

// Resolve a path component under its parent's reservation. Release it before
// descending to avoid holding two folder locks during a recursive operation.
func (s *FileService) destinationFolder(ctx context.Context, parentID, tenantID, name string) (*entity.File, bool, error) {
	var folder *entity.File
	var existing bool
	err := withFolderMetadata(ctx, parentID, tenantID, func(db *gorm.DB) error {
		matches, err := s.fileDAO.Query(ctx, db, name, parentID, tenantID)
		if err != nil {
			return fmt.Errorf("failed to query existing folders: %w", err)
		}
		for _, match := range matches {
			if match.Type != FileTypeFolder {
				return errors.New("duplicated file name in the same folder")
			}
		}
		if len(matches) != 0 {
			folder, existing = matches[0], true
			return checkFileAccessWithDB(ctx, db, folder, permission.OperationCreate, permission.UserIDFromContext(ctx))
		}
		folder, err = s.fileDAO.CreateFolder(ctx, db, parentID, tenantID, permission.UserIDFromContext(ctx), name, FileTypeFolder)
		if err != nil {
			return fmt.Errorf("failed to create destination folder: %w", err)
		}
		return nil
	})
	return folder, existing, err
}

// moveEntryRecursive recursively moves a file or folder entry
func (s *FileService) moveEntryRecursive(ctx context.Context, sourceFile *entity.File, destFolder *entity.File, overrideName string, nested bool) error {
	if sourceFile.Type == FileTypeFolder {
		effectiveName := overrideName
		if effectiveName == "" {
			effectiveName = sourceFile.Name
		}
		newFolder, existing, err := s.destinationFolder(ctx, destFolder.ID, sourceFile.TenantID, effectiveName)
		if err != nil {
			return err
		}
		if existing {
			// Prevent moving a folder into itself (self-target merge)
			if newFolder.ID == sourceFile.ID {
				return fmt.Errorf("cannot move folder into itself")
			}
			if err := checkMergeNames(ctx, []string{sourceFile.ID, newFolder.ID}, true); err != nil {
				return err
			}
		}

		// Recursively move sub-files
		subFiles, err := s.fileDAO.ListAllFilesByParentID(ctx, dao.DB, sourceFile.ID)
		if err != nil {
			return err
		}
		var warning error
		for _, subFile := range subFiles {
			err := s.moveEntryRecursive(ctx, subFile, newFolder, "", true)
			if errors.Is(err, ErrMoveCleanup) {
				warning = ErrMoveCleanup
			} else if err != nil {
				return moveResult(err, warning)
			}
		}

		// A new child may have arrived while earlier children were copying.
		// Check and delete under the same reservation as uploads and creates.
		err = withFolderMetadata(ctx, sourceFile.ID, sourceFile.TenantID, func(db *gorm.DB) error {
			var children int64
			if err := db.WithContext(ctx).Model(&entity.File{}).Where("parent_id = ?", sourceFile.ID).Count(&children).Error; err != nil {
				return err
			}
			if children != 0 {
				return errors.New("source folder changed during move. Move the remaining items into the destination folder separately")
			}
			return s.fileDAO.Delete(ctx, db, sourceFile.ID)
		})
		return moveResult(err, warning)
	}

	if destFolder.ID == sourceFile.ParentID {
		if overrideName != "" {
			return s.renameInPlace(ctx, sourceFile, overrideName)
		}
		return nil
	}
	return s.moveFile(ctx, sourceFile, destFolder.ID, overrideName, nested)
}

// Record the old location before metadata publication can make it unreachable.
// A marker can outlive a rollback or successful cleanup. Its digest identifies
// a reusable key across versions. Never replay it as a delete. See the storage
// administrator guidance in docs/guides/file/file_operations.md.
const (
	pendingMoveCleanup = "file-move-source-cleanup:"
	moveCleanupTTL     = 24 * time.Hour
)

type moveCleanupRecord struct {
	Bucket    string `json:"bucket"`
	KeyDigest string `json:"key_digest"`
}

func (s *FileService) recordMoveSource(ctx context.Context, file *entity.File) string {
	// Keep the bucket for a targeted inventory check. Match a candidate
	// object by hashing the marker name, a zero byte and the exact object key.
	// Each marker expires independently, even if later moves keep succeeding.
	marker := pendingMoveCleanup + common.GenerateToken()
	record := moveCleanupRecord{
		Bucket:    file.ParentID,
		KeyDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(marker+"\x00"+*file.Location))),
	}
	data, err := json.Marshal(record)
	saveCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err != nil || s.moveCleanup == nil || !s.moveCleanup.Set(saveCtx, marker, string(data), moveCleanupTTL) {
		// Preserve the operator's recovery information during a queue outage.
		common.Warn("Unable to record pending file move cleanup", zap.String("marker", marker), zap.Any("source", record))
		return ""
	}
	return marker
}

// A failed or timed-out DEL is logged by the client. The marker can remain
// until its 24-hour expiry even after successful source cleanup.
func (s *FileService) clearMoveSource(ctx context.Context, record string) {
	if record == "" {
		return
	}
	clearCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	s.moveCleanup.Delete(clearCtx, record)
}

// A commit error can mean that only the acknowledgement was lost. Require
// a new transaction because SQLite can still expose the failed transaction's
// uncommitted changes on a reused connection. Release it before source cleanup.
func (s *FileService) moveWasCommitted(ctx context.Context, dest *entity.File) bool {
	lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	tx := dao.DB.WithContext(lookupCtx).Begin()
	if tx.Error != nil {
		return false
	}
	defer tx.Rollback()
	current, err := s.fileDAO.GetByIDAndTenant(lookupCtx, tx, dest.ID, dest.TenantID)
	return err == nil && current.ID == dest.ID && current.TenantID == dest.TenantID &&
		current.ParentID == dest.ParentID && current.Name == dest.Name &&
		current.Location != nil && dest.Location != nil && *current.Location == *dest.Location
}

func (s *FileService) moveFile(ctx context.Context, file *entity.File, destID, overrideName string, nested bool) error {
	if file.Location == nil || *file.Location == "" {
		return errors.New("file location is empty")
	}
	store := storage.GetStorageFactory().GetStorage()
	if store == nil {
		return errors.New("storage not initialized")
	}

	dest := *file
	dest.ParentID = destID
	if overrideName != "" {
		dest.Name = overrideName
	}
	var record string
	var mayHaveCommitted bool
	err := writeFolderObject(ctx, store, destID, file.TenantID, func(writeCtx context.Context, db *gorm.DB) (string, error) {
		// A second move may have finished while we waited for the folder.
		source := func(tx *gorm.DB) *gorm.DB {
			return tx.Model(&entity.File{}).Where("id = ? AND tenant_id = ? AND parent_id = ? AND location = ? AND name = ?",
				file.ID, file.TenantID, file.ParentID, *file.Location, file.Name)
		}
		if err := source(db.WithContext(ctx)).Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Take(&entity.File{}).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return "", errors.New("file changed during move; retry")
			}
			return "", err
		}
		// Top-level moves reject duplicates. Folder merges retain both child
		// names and disambiguate their storage keys instead.
		if err := s.checkEntryName(db.WithContext(ctx), &dest, nested); err != nil {
			return "", err
		}
		key, err := uniqueStorageLocation(ctx, store, destID, file.ID, dest.Name)
		if err != nil {
			return "", fmt.Errorf("check move destination: %w", err)
		}
		if !store.Copy(writeCtx, file.ParentID, *file.Location, destID, key) {
			return key, errors.New("move file failed at storage layer")
		}
		dest.Location = &key
		record = s.recordMoveSource(writeCtx, file)
		return key, s.saveFolderEntry(db.WithContext(writeCtx), &dest, nested, func(tx *gorm.DB) error {
			// On desktop the source could have changed during the copy.
			result := source(tx).Updates(map[string]any{"parent_id": destID, "location": key})
			if result.Error != nil {
				return fmt.Errorf("database error (File update): %w", result.Error)
			}
			if result.RowsAffected != 1 {
				return errors.New("file changed during move; retry")
			}
			if overrideName != "" {
				if err := s.renameLinkedDocuments(writeCtx, tx, file.ID, destID, dest.Name); err != nil {
					return fmt.Errorf("database error (Document rename): %w", err)
				}
			}
			mayHaveCommitted = true
			return nil
		})
	})
	if err != nil {
		if !mayHaveCommitted {
			s.clearMoveSource(ctx, record)
			return err
		}
		if !s.moveWasCommitted(ctx, &dest) {
			return err
		}
	}

	if err := removeUnreferencedObject(ctx, store, file.ParentID, file.TenantID, *file.Location); err != nil {
		return ErrMoveCleanup
	}
	s.clearMoveSource(ctx, record)
	return nil
}
