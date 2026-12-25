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

	var newFolder *entity.File
	newFolder, err := s.fileDAO.CreateFolder(ctx, dao.DB, parentFolder.ID, tenantID, permission.UserIDFromContext(ctx), names[count], FileTypeFolder)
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

	existsInParent := func(candidate string) (bool, error) {
		return s.fileDAO.NameExists(ctx, dao.DB, candidate, parentID, tenantID, "")
	}
	var uniqueName string
	if fileType == FileTypeFolder {
		// A folder is not a file: append the counter to the whole name.
		uniqueName, err = common.UniqueName(name, common.NameLimit255, existsInParent)
	} else {
		uniqueName, err = common.UniqueFileName(name, common.NameLimit255, existsInParent)
	}
	if err != nil {
		return nil, err
	}
	name = uniqueName

	var folder *entity.File
	folder, err = s.fileDAO.CreateFolder(ctx, dao.DB, parentID, tenantID, userID, name, fileType)
	if err != nil {
		return nil, fmt.Errorf("failed to create folder: %w", err)
	}

	return s.toFileResponse(folder), nil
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

		targetParentID := file.ParentID
		if destFolder != nil {
			targetParentID = destFolder.ID
		}
		existsInTarget := func(candidate string) (bool, error) {
			return s.fileDAO.NameExists(ctx, dao.DB, candidate, targetParentID, file.TenantID, file.ID)
		}
		if targetParentID == file.ParentID {
			available, err := common.NameAvailable(file.Name, newName, existsInTarget)
			if err != nil {
				return fmt.Errorf("failed to query existing files: %w", err)
			}
			if !available {
				return errors.New("duplicated file name in the same folder")
			}
		} else {
			taken, err := existsInTarget(newName)
			if err != nil {
				return fmt.Errorf("failed to query existing files: %w", err)
			}
			if taken {
				return errors.New("duplicated file name in the same folder")
			}
		}
	} else if destFolder != nil {
		if err := s.checkMergeNames(ctx, files, false); err != nil {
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

	if destFolder != nil {
		for _, fileID := range srcFileIDs {
			if err := s.moveEntryRecursive(ctx, filesByID[fileID], destFolder, newName, false); err != nil {
				return err
			}
		}
		return nil
	}
	if newName == "" {
		return errors.New("new_name is required for rename")
	}
	if len(srcFileIDs) == 0 {
		return errors.New("Source files not found!")
	}
	file := filesByID[srcFileIDs[0]]
	if err := s.renameLinkedDocuments(ctx, dao.DB, file.ID, newName); err != nil {
		return fmt.Errorf("Database error (Document rename)!: %w", err)
	}
	return nil
}

// Only same-named folders will be merged. Check their overlapping subtrees
// before moving any sibling, since each file commits independently.
func (s *FileService) checkMergeNames(ctx context.Context, entries []*entity.File, nested bool) error {
	if len(entries) < 2 {
		return nil
	}
	groups := make(map[string][]*entity.File)
	for _, entry := range entries {
		name := strings.ToLower(entry.Name)
		groups[name] = append(groups[name], entry)
	}
	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		folders := group[0].Type == FileTypeFolder
		for _, entry := range group {
			if (entry.Type == FileTypeFolder) != folders || (!folders && !nested) {
				return errors.New("duplicated file name in the same folder")
			}
		}
		if !folders {
			continue // Same-named child files keep separate storage keys.
		}
		var children []*entity.File
		for _, entry := range group {
			files, err := s.fileDAO.ListAllFilesByParentID(ctx, dao.DB, entry.ID)
			if err != nil {
				return err
			}
			children = append(children, files...)
		}
		if err := s.checkMergeNames(ctx, children, true); err != nil {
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

// renameLinkedDocuments renames every knowledgebase document linked to the
// given file so the new name is reflected in all linked datasets. Only the
// document name is synced; no other denormalized field is updated on rename.
func (s *FileService) renameLinkedDocuments(ctx context.Context, db *gorm.DB, fileID, newName string) error {
	return s.withLockedFileLinks(ctx, db, fileID, permission.OperationUpdate, func(tx *gorm.DB, file *entity.File, links []*entity.File2Document) error {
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

func withLockedFolder(ctx context.Context, folderID, tenantID string, run func(*gorm.DB) error) error {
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
				return run(dao.DB)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-wait.(chan struct{}):
			}
		}
	}
	// Wait for a connection and the row lock under the request context. Once
	// copying starts, cancellation must not release the lock under the write.
	return dao.DB.WithContext(ctx).Connection(func(conn *gorm.DB) error {
		return conn.WithContext(context.WithoutCancel(ctx)).Transaction(func(tx *gorm.DB) error {
			if err := checkWriteFolder(tx.WithContext(ctx), folderID, tenantID); err != nil {
				return err
			}
			return run(tx)
		})
	})
}

func checkWriteFolder(db *gorm.DB, folderID, tenantID string) error {
	return db.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").
		Where("id = ? AND tenant_id = ? AND type = ?", folderID, tenantID, FileTypeFolder).Take(&entity.File{}).Error
}

func (s *FileService) checkEntryName(db *gorm.DB, entry *entity.File) error {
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
		if err := checkWriteFolder(tx, entry.ParentID, entry.TenantID); err != nil {
			return err
		}
		if !nested {
			return s.checkEntryName(tx, entry)
		}
		return nil
	})
}

// The callback returns the key only after a successful storage write. A commit
// error can mean the server committed but the acknowledgement was lost. Take
// the same reservation again and check the durable rows before compensating.
func writeFolderObject(ctx context.Context, store storage.Storage, folderID, tenantID string, write func(context.Context, *gorm.DB) (string, error)) error {
	var written string
	err := withLockedFolder(ctx, folderID, tenantID, func(db *gorm.DB) error {
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
		defer cancel()
		var err error
		written, err = write(writeCtx, db)
		return err
	})
	if err == nil || written == "" {
		return err
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	cleanupErr := withLockedFolder(cleanupCtx, folderID, tenantID, func(db *gorm.DB) error {
		var refs int64
		if err := db.WithContext(cleanupCtx).Model(&entity.File{}).
			Where("parent_id = ? AND location = ?", folderID, written).Count(&refs).Error; err != nil {
			return err
		}
		if refs != 0 {
			return nil
		}
		return store.Remove(cleanupCtx, folderID, written)
	})
	if cleanupErr != nil {
		common.Warn("Failed to reconcile file write", zap.String("bucket", folderID), zap.String("key", written), zap.Error(cleanupErr))
	}
	return err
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

// moveEntryRecursive recursively moves a file or folder entry
func (s *FileService) moveEntryRecursive(ctx context.Context, sourceFile *entity.File, destFolder *entity.File, overrideName string, nested bool) error {
	if sourceFile.Type == FileTypeFolder {
		effectiveName := overrideName
		if effectiveName == "" {
			effectiveName = sourceFile.Name
		}
		existingFolders, err := s.fileDAO.Query(ctx, dao.DB, effectiveName, destFolder.ID, sourceFile.TenantID)
		if err != nil {
			return fmt.Errorf("failed to query existing folders: %w", err)
		}
		var newFolder *entity.File
		if len(existingFolders) > 0 {
			if existingFolders[0].Type != FileTypeFolder {
				return errors.New("duplicated file name in the same folder")
			}
			// Prevent moving a folder into itself (self-target merge)
			if existingFolders[0].ID == sourceFile.ID {
				return fmt.Errorf("cannot move folder into itself")
			}
			newFolder = existingFolders[0]
			if err := checkFileAccess(ctx, newFolder, permission.OperationCreate); err != nil {
				return err
			}
		} else {
			// Create new folder
			var err error
			newFolder, err = s.fileDAO.CreateFolder(ctx, dao.DB, destFolder.ID, sourceFile.TenantID, permission.UserIDFromContext(ctx), effectiveName, FileTypeFolder)
			if err != nil {
				return fmt.Errorf("failed to create destination folder: %w", err)
			}
		}

		// Recursively move sub-files
		subFiles, err := s.fileDAO.ListAllFilesByParentID(ctx, dao.DB, sourceFile.ID)
		if err != nil {
			return err
		}
		for _, subFile := range subFiles {
			if err = s.moveEntryRecursive(ctx, subFile, newFolder, "", true); err != nil {
				return err
			}
		}

		// Delete the source folder
		return s.fileDAO.Delete(ctx, dao.DB, sourceFile.ID)
	}

	if destFolder.ID == sourceFile.ParentID {
		if overrideName != "" {
			if err := s.renameLinkedDocuments(ctx, dao.DB, sourceFile.ID, overrideName); err != nil {
				return fmt.Errorf("database error (Document rename): %w", err)
			}
		}
		return nil
	}
	return s.moveFile(ctx, sourceFile, destFolder.ID, overrideName, nested)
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
		if !nested {
			if err := s.checkEntryName(db.WithContext(ctx), &dest); err != nil {
				return "", err
			}
		}
		key, err := uniqueStorageLocation(ctx, store, destID, file.ID, dest.Name)
		if err != nil {
			return "", fmt.Errorf("check move destination: %w", err)
		}
		if !store.Copy(writeCtx, file.ParentID, *file.Location, destID, key) {
			return "", errors.New("move file failed at storage layer")
		}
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
				if err := s.renameLinkedDocuments(writeCtx, tx, file.ID, dest.Name); err != nil {
					return fmt.Errorf("database error (Document rename): %w", err)
				}
			}
			return nil
		})
	})
	if err != nil {
		return err
	}

	// Only a committed move owns source cleanup. Never undo a published
	// destination if deletion fails or the request was cancelled.
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := store.Remove(cleanupCtx, file.ParentID, *file.Location); err != nil {
		common.Warn("Failed to remove source after file move", zap.String("file_id", file.ID),
			zap.String("bucket", file.ParentID), zap.String("key", *file.Location), zap.Error(err))
	}
	return nil
}
