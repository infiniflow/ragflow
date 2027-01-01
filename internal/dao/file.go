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

package dao

import (
	"context"
	"errors"
	"fmt"
	"ragflow/internal/common"
	"ragflow/internal/entity"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// FileDAO file data access object
type FileDAO struct{}

// NewFileDAO create file DAO
func NewFileDAO() *FileDAO {
	return &FileDAO{}
}

// GetByID gets file by ID
func (dao *FileDAO) GetByID(ctx context.Context, db *gorm.DB, id string) (*entity.File, error) {
	var file entity.File
	err := db.WithContext(ctx).Where("id = ?", id).First(&file).Error
	if err != nil {
		return nil, err
	}
	return &file, nil
}

// GetByIDAndTenant gets a file by ID scoped to the given tenant. Callers that
// resolve a user-supplied file ID (e.g. parser_config.tags.tag_file_id, which
// the dataset update API accepts from the client) MUST use this instead of
// GetByID: an unscoped ID lookup crosses tenant boundaries and is an IDOR
// (CWE-639). An empty id or tenantID fails closed with gorm.ErrRecordNotFound
// so callers see the same "not found" as a missing row.
func (dao *FileDAO) GetByIDAndTenant(ctx context.Context, db *gorm.DB, id, tenantID string) (*entity.File, error) {
	if id == "" || tenantID == "" {
		return nil, gorm.ErrRecordNotFound
	}
	var file entity.File
	err := db.WithContext(ctx).Where("id = ? AND tenant_id = ?", id, tenantID).First(&file).Error
	if err != nil {
		return nil, err
	}
	return &file, nil
}

// GetByPfID gets files by parent folder ID with pagination and filtering.
// When keywords is empty, only direct children of pfID are listed; when
// keywords is non-empty, the search covers the whole subtree under pfID so
// files and folders nested in sub-folders can be found too.
func (dao *FileDAO) GetByPfID(ctx context.Context, db *gorm.DB, tenantID, pfID string, page, pageSize int, terms []OrderTerm, keywords string, excludeSkills bool, visibilityScopes ...func(*gorm.DB) *gorm.DB) ([]*entity.File, int64, error) {
	return dao.getByPfID(ctx, db, tenantID, "", pfID, page, pageSize, terms, keywords, excludeSkills, visibilityScopes...)
}

func (dao *FileDAO) GetByPfIDForOwner(ctx context.Context, db *gorm.DB, tenantID, ownerUserID, pfID string, page, pageSize int, terms []OrderTerm, keywords string, excludeSkills bool, visibilityScopes ...func(*gorm.DB) *gorm.DB) ([]*entity.File, int64, error) {
	return dao.getByPfID(ctx, db, tenantID, ownerUserID, pfID, page, pageSize, terms, keywords, excludeSkills, visibilityScopes...)
}

func (dao *FileDAO) getByPfID(ctx context.Context, db *gorm.DB, tenantID, ownerUserID, pfID string, page, pageSize int, terms []OrderTerm, keywords string, excludeSkills bool, visibilityScopes ...func(*gorm.DB) *gorm.DB) ([]*entity.File, int64, error) {
	var files []*entity.File
	var total int64
	query, err := dao.fileListQuery(ctx, db, tenantID, pfID, keywords, excludeSkills)
	if err != nil {
		return nil, 0, err
	}
	if ownerUserID != "" {
		query = query.Where("(user_id = ? OR (type = ? AND source_type = ? AND name = ?))", ownerUserID, "folder", "knowledgebase", DatasetFolderName)
	}
	if len(visibilityScopes) > 0 {
		if visibilityScopes[0] == nil {
			query = query.Where("1 = 0")
		} else {
			query = visibilityScopes[0](query)
		}
	}

	// Count total
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// Apply ordering. Route orderBy through fileOrderClause so a user-supplied
	// query param can never reach Order() verbatim: the helper validates
	// against fileOrderableColumns (a closed allowlist) and falls back to
	// "create_time" on a miss.
	// codeql[go/sql-injection] False positive: fileOrderClause
	query = query.Order(fileOrderClause(terms))

	// Apply pagination
	if page > 0 && pageSize > 0 {
		offset := (page - 1) * pageSize
		if err := query.Offset(offset).Limit(pageSize).Find(&files).Error; err != nil {
			return nil, 0, err
		}
	} else {
		if err := query.Find(&files).Error; err != nil {
			return nil, 0, err
		}
	}

	return files, total, nil
}

func (dao *FileDAO) fileListQuery(ctx context.Context, db *gorm.DB, tenantID, pfID, keywords string, excludeSkills bool) (*gorm.DB, error) {
	query := db.WithContext(ctx).Model(&entity.File{}).
		Where("tenant_id = ? AND id != ?", tenantID, pfID)
	if keywords != "" {
		descendantIDs, err := dao.GetSubtreeIDs(ctx, db, tenantID, pfID)
		if err != nil {
			return nil, err
		}
		query = query.Where("parent_id IN ?", descendantIDs).
			Where("LOWER(name) LIKE ?", "%"+strings.ToLower(keywords)+"%")
	} else {
		query = query.Where("parent_id = ?", pfID)
	}
	if excludeSkills {
		query = query.Where("NOT (parent_id = ? AND name = ?)", pfID, SkillsFolderName)
	}
	return query, nil
}

// ListDescendants loads every direct and nested entry under a folder. It walks
// folder levels in batches so the caller can authorize a whole tree without a
// database round trip for every node. Parent IDs are chunked to stay below
// database parameter limits.
func (dao *FileDAO) ListDescendants(ctx context.Context, db *gorm.DB, folderID string) ([]entity.File, error) {
	const parentBatchSize = 500
	if folderID == "" {
		return nil, nil
	}
	seen := map[string]struct{}{folderID: {}}
	frontier := []string{folderID}
	descendants := make([]entity.File, 0)
	for len(frontier) > 0 {
		next := make([]string, 0)
		for start := 0; start < len(frontier); start += parentBatchSize {
			end := start + parentBatchSize
			if end > len(frontier) {
				end = len(frontier)
			}
			var children []entity.File
			if err := db.WithContext(ctx).Model(&entity.File{}).
				Select("id", "parent_id", "type", "tenant_id", "user_id", "created_by", "source_type", "dataset_id").
				Where("parent_id IN ?", frontier[start:end]).
				Find(&children).Error; err != nil {
				return nil, err
			}
			for i := range children {
				child := children[i]
				if _, exists := seen[child.ID]; exists {
					continue
				}
				seen[child.ID] = struct{}{}
				descendants = append(descendants, child)
				if child.Type == "folder" {
					next = append(next, child.ID)
				}
			}
		}
		frontier = next
	}
	return descendants, nil
}

// GetSubtreeIDs returns pfID itself plus the IDs of all entries nested under
// it (folders and files), used to scope recursive keyword searches.
func (dao *FileDAO) GetSubtreeIDs(ctx context.Context, db *gorm.DB, tenantID, pfID string) ([]string, error) {
	var rows []struct {
		ID       string
		ParentID string
	}
	if err := db.WithContext(ctx).Model(&entity.File{}).
		Select("id", "parent_id").
		Where("tenant_id = ?", tenantID).
		Find(&rows).Error; err != nil {
		return nil, err
	}

	children := make(map[string][]string, len(rows))
	for _, row := range rows {
		children[row.ParentID] = append(children[row.ParentID], row.ID)
	}

	ids := []string{pfID}
	inTree := map[string]struct{}{pfID: {}}
	queue := []string{pfID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, child := range children[cur] {
			if _, ok := inTree[child]; ok {
				continue
			}
			inTree[child] = struct{}{}
			ids = append(ids, child)
			queue = append(queue, child)
		}
	}
	return ids, nil
}

// FindRootFolder looks up a tenant's root folder without creating one.
// It queries the indexed (tenant_id, name) pair with name = '/' first so
// callers holding row locks avoid scanning every file in the tenant, and falls
// back to the legacy parent_id = id scan only when no '/' root exists (for
// example, a root renamed before rename guards were introduced).
func (dao *FileDAO) FindRootFolder(ctx context.Context, db *gorm.DB, tenantID string) (*entity.File, error) {
	var file entity.File
	err := db.WithContext(ctx).
		Where("tenant_id = ? AND name = ? AND parent_id = id", tenantID, "/").
		Take(&file).Error
	if err == nil {
		return &file, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	err = db.WithContext(ctx).
		Where("tenant_id = ? AND parent_id = id", tenantID).
		Take(&file).Error
	if err != nil {
		return nil, err
	}
	return &file, nil
}

// GetRootFolder gets or creates root folder for tenant
func (dao *FileDAO) GetRootFolder(ctx context.Context, db *gorm.DB, tenantID string) (*entity.File, error) {
	existing, err := dao.FindRootFolder(ctx, db, tenantID)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	// Create root folder if not exists
	fileID := common.GenerateToken()
	file := entity.File{
		ID:        fileID,
		ParentID:  fileID,
		UserID:    tenantID,
		TenantID:  tenantID,
		CreatedBy: tenantID,
		Name:      "/",
		Type:      "folder",
		Size:      0,
	}
	file.SourceType = ""

	if err = db.WithContext(ctx).Create(&file).Error; err != nil {
		return nil, err
	}
	return &file, nil
}

// GetParentFolder gets parent folder of a file
func (dao *FileDAO) GetParentFolder(ctx context.Context, db *gorm.DB, fileID string) (*entity.File, error) {
	var file entity.File
	err := db.WithContext(ctx).Where("id = ?", fileID).First(&file).Error
	if err != nil {
		return nil, err
	}

	var parentFile entity.File
	err = db.WithContext(ctx).Where("id = ?", file.ParentID).First(&parentFile).Error
	if err != nil {
		return nil, err
	}
	return &parentFile, nil
}

// ListByParentID lists all files by parent ID (including subfolders)
func (dao *FileDAO) ListByParentID(ctx context.Context, db *gorm.DB, parentID string) ([]*entity.File, error) {
	var files []*entity.File
	err := db.WithContext(ctx).Where("parent_id = ? AND id != ?", parentID, parentID).Find(&files).Error
	return files, err
}

// GetFolderSize calculates folder size recursively
func (dao *FileDAO) GetFolderSize(ctx context.Context, db *gorm.DB, folderID string) (int64, error) {
	var size int64

	var dfs func(parentID string) error
	dfs = func(parentID string) error {
		var files []*entity.File
		if err := db.WithContext(ctx).Select("id", "size", "type").
			Where("parent_id = ? AND id != ?", parentID, parentID).
			Find(&files).Error; err != nil {
			return err
		}

		for _, f := range files {
			size += f.Size
			if f.Type == "folder" {
				if err := dfs(f.ID); err != nil {
					return err
				}
			}
		}
		return nil
	}

	if err := dfs(folderID); err != nil {
		return 0, err
	}
	return size, nil
}

// HasChildFolder checks if folder has child folders
func (dao *FileDAO) HasChildFolder(ctx context.Context, db *gorm.DB, folderID string) (bool, error) {
	var count int64
	err := db.WithContext(ctx).Model(&entity.File{}).
		Where("parent_id = ? AND id != ? AND type = ?", folderID, folderID, "folder").
		Count(&count).Error
	return count > 0, err
}

// GetAllParentFolders gets all parent folders in path (from current to root)
func (dao *FileDAO) GetAllParentFolders(ctx context.Context, db *gorm.DB, startID string) ([]*entity.File, error) {
	var parentFolders []*entity.File
	currentID := startID

	for currentID != "" {
		var file entity.File
		err := db.WithContext(ctx).Where("id = ?", currentID).First(&file).Error
		if err != nil {
			return nil, err
		}

		parentFolders = append(parentFolders, &file)

		// Stop if we've reached the root folder (parent_id == id)
		if file.ParentID == file.ID {
			break
		}
		currentID = file.ParentID
	}

	return parentFolders, nil
}

// Create creates a new file
func (dao *FileDAO) Create(ctx context.Context, db *gorm.DB, file *entity.File) error {
	if file.UserID == "" {
		file.UserID = file.CreatedBy
	}
	return db.WithContext(ctx).Create(file).Error
}

// UpdateByID updates a file by ID
func (dao *FileDAO) UpdateByID(ctx context.Context, db *gorm.DB, id string, updates map[string]interface{}) error {
	return db.WithContext(ctx).Model(&entity.File{}).Where("id = ?", id).Updates(updates).Error
}

// DeleteByIDs deletes files by IDs (hard delete)
func (dao *FileDAO) DeleteByIDs(ctx context.Context, db *gorm.DB, ids []string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	result := db.WithContext(ctx).Unscoped().Where("id IN ?", ids).Delete(&entity.File{})
	return result.RowsAffected, result.Error
}

// GetAllIDsByTenantID gets all file IDs by tenant ID
func (dao *FileDAO) GetAllIDsByTenantID(ctx context.Context, db *gorm.DB, tenantID string) ([]string, error) {
	var ids []string
	err := db.WithContext(ctx).Model(&entity.File{}).Where("tenant_id = ?", tenantID).Pluck("id", &ids).Error
	return ids, err
}

// GetByIDs gets files by multiple IDs
func (dao *FileDAO) GetByIDs(ctx context.Context, db *gorm.DB, ids []string) ([]*entity.File, error) {
	var files []*entity.File
	if len(ids) == 0 {
		return files, nil
	}
	err := db.WithContext(ctx).Where("id IN ?", ids).Find(&files).Error
	return files, err
}

// ListAllFilesByParentID lists all files by parent folder ID
func (dao *FileDAO) ListAllFilesByParentID(ctx context.Context, db *gorm.DB, parentID string) ([]*entity.File, error) {
	var files []*entity.File
	err := db.WithContext(ctx).Where("parent_id = ? AND id != ?", parentID, parentID).Find(&files).Error
	return files, err
}

// ListNonFolderByParentID lists non-folder files directly under a parent folder.
func (dao *FileDAO) ListNonFolderByParentID(ctx context.Context, db *gorm.DB, parentID string) ([]*entity.File, error) {
	var files []*entity.File
	err := db.WithContext(ctx).Where("parent_id = ? AND id != ? AND type != ?", parentID, parentID, "folder").Find(&files).Error
	return files, err
}

// ListFolderByParentID lists sub-folders directly under a parent folder.
func (dao *FileDAO) ListFolderByParentID(ctx context.Context, db *gorm.DB, parentID string) ([]*entity.File, error) {
	var files []*entity.File
	err := db.WithContext(ctx).Where("parent_id = ? AND type = ?", parentID, "folder").Find(&files).Error
	return files, err
}

// GetByParentIDAndName gets file by parent folder ID and name
func (dao *FileDAO) GetByParentIDAndName(ctx context.Context, db *gorm.DB, parentID, name string) (*entity.File, error) {
	var file entity.File
	err := db.WithContext(ctx).Where("parent_id = ? AND name = ?", parentID, name).First(&file).Error
	if err != nil {
		return nil, err
	}
	return &file, nil
}

// GetIDListByID recursively gets list of file IDs by traversing folder structure
func (dao *FileDAO) GetIDListByID(ctx context.Context, db *gorm.DB, id string, names []string, count int, res []string) ([]string, error) {
	if count < len(names) {
		file, err := dao.GetByParentIDAndName(ctx, db, id, names[count])
		if err != nil {
			return res, nil
		}
		res = append(res, file.ID)
		return dao.GetIDListByID(ctx, db, file.ID, names, count+1, res)
	}
	return res, nil
}

// CreateFolder creates a folder in the database
func (dao *FileDAO) CreateFolder(ctx context.Context, db *gorm.DB, parentID, tenantID, createdBy, name, fileType string) (*entity.File, error) {
	file := &entity.File{
		ID:         common.GenerateToken(),
		ParentID:   parentID,
		UserID:     createdBy,
		TenantID:   tenantID,
		CreatedBy:  createdBy,
		Name:       name,
		Type:       fileType,
		Size:       0,
		SourceType: "",
	}
	if err := db.WithContext(ctx).Create(file).Error; err != nil {
		return nil, err
	}
	return file, nil
}

// Insert inserts a new file record
func (dao *FileDAO) Insert(ctx context.Context, db *gorm.DB, file *entity.File) error {
	if file.UserID == "" {
		file.UserID = file.CreatedBy
	}
	return db.WithContext(ctx).Create(file).Error
}

// IsParentFolderExist checks if parent folder exists
func (dao *FileDAO) IsParentFolderExist(ctx context.Context, db *gorm.DB, parentID string) bool {
	var count int64
	err := db.WithContext(ctx).Model(&entity.File{}).Where("id = ?", parentID).Count(&count).Error
	if err != nil || count == 0 {
		return false
	}
	return true
}

// Query retrieves files by conditions
func (dao *FileDAO) Query(ctx context.Context, db *gorm.DB, name string, parentID string, tenantID string) ([]*entity.File, error) {
	var files []*entity.File
	query := db.WithContext(ctx).Model(&entity.File{})
	if name != "" {
		query = query.Where("name = ?", name)
	}
	if parentID != "" {
		query = query.Where("parent_id = ?", parentID)
	}
	if tenantID != "" {
		query = query.Where("tenant_id = ?", tenantID)
	}
	if err := query.Find(&files).Error; err != nil {
		return nil, err
	}
	return files, nil
}

// NameExists reports whether a file or folder with the given name already
// exists under parentID for the tenant, comparing names case-insensitively.
// excludeID, when non-empty, omits that entry from the check so moving or
// renaming an entry does not collide with itself.
func (dao *FileDAO) NameExists(ctx context.Context, db *gorm.DB, name, parentID, tenantID, excludeID string) (bool, error) {
	q := db.WithContext(ctx).Model(&entity.File{}).
		Where("LOWER(name) = LOWER(?) AND parent_id = ? AND tenant_id = ?", name, parentID, tenantID)
	if excludeID != "" {
		q = q.Where("id <> ?", excludeID)
	}
	var count int64
	err := q.Count(&count).Error
	return count > 0, err
}

// Delete deletes a file by ID (hard delete)
func (dao *FileDAO) Delete(ctx context.Context, db *gorm.DB, id string) error {
	return db.WithContext(ctx).Unscoped().Where("id = ?", id).Delete(&entity.File{}).Error
}

// GetDatasetIDByFileID gets dataset ID by file ID
func (dao *FileDAO) GetDatasetIDByFileID(ctx context.Context, db *gorm.DB, fileID string) ([]string, error) {
	var datasetIDs []string
	rows, err := db.WithContext(ctx).Model(&entity.File{}).
		Select("knowledgebase.id").
		Joins("JOIN file2document ON file2document.file_id = ?", fileID).
		Joins("JOIN document ON document.id = file2document.document_id").
		Joins("JOIN knowledgebase ON knowledgebase.id = document.kb_id").
		Where("file.id = ?", fileID).
		Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var kbID string
		if err := rows.Scan(&kbID); err != nil {
			continue
		}
		datasetIDs = append(datasetIDs, kbID)
	}

	return datasetIDs, nil
}

// reparentAndDeleteFolder safely removes a duplicate folder by first
// reparenting any child records to the kept folder, then hard-deleting
// the duplicate row. This prevents orphaned children when cleaning up
// duplicates created by race conditions.
func reparentAndDeleteFolder(ctx context.Context, db *gorm.DB, dupID, keepID string) error {
	// Reparent any child files/folders from the duplicate to the kept folder
	if err := db.WithContext(ctx).Model(&entity.File{}).
		Where("parent_id = ?", dupID).
		Update("parent_id", keepID).Error; err != nil {
		return fmt.Errorf("failed to reparent children from %s to %s: %w", dupID, keepID, err)
	}

	// Hard-delete the duplicate folder row
	if err := db.WithContext(ctx).Unscoped().Where("id = ?", dupID).Delete(&entity.File{}).Error; err != nil {
		return fmt.Errorf("failed to delete duplicate folder %s: %w", dupID, err)
	}

	return nil
}

// DatasetFolderName is the folder name for dataset
const DatasetFolderName = ".knowledgebase"

// SkillsFolderName is the folder name for skills
const SkillsFolderName = "skills"

// InitDatasetDocs initializes dataset documents for tenant and
// deduplicates duplicate entries that may have been created by
// concurrent race conditions (TOCTOU).
func (dao *FileDAO) InitDatasetDocs(ctx context.Context, db *gorm.DB, rootID, tenantID string, file2DocumentDAO *File2DocumentDAO) error {
	var datasets []entity.Knowledgebase
	if err := db.WithContext(ctx).Select("id", "name", "user_id", "created_by").
		Where("tenant_id = ?", tenantID).
		Find(&datasets).Error; err != nil {
		return err
	}
	if len(datasets) == 0 {
		return nil
	}

	var existing []*entity.File
	err := db.WithContext(ctx).Where("name = ? AND parent_id = ? AND tenant_id = ? AND source_type = ?", DatasetFolderName, rootID, tenantID, "knowledgebase").
		Order("create_time ASC").
		Find(&existing).Error
	if err != nil {
		return err
	}

	if len(existing) > 0 {
		if len(existing) > 1 {
			common.Warn("Found duplicate folders under root, keeping only the first",
				zap.Int("duplicates", len(existing)), zap.String("name", DatasetFolderName), zap.String("root_id", rootID))
			keepID := existing[0].ID
			for _, dup := range existing[1:] {
				if err := reparentAndDeleteFolder(ctx, db, dup.ID, keepID); err != nil {
					common.Error("Failed to deduplicate folder", err, zap.String("folder_id", dup.ID))
				}
			}
		}
		if err := db.WithContext(ctx).Model(&entity.File{}).Where("id = ?", existing[0].ID).Updates(map[string]interface{}{"user_id": "", "dataset_id": ""}).Error; err != nil {
			return err
		}
		existing[0].UserID = ""
	}

	var datasetFolder *entity.File
	if len(existing) > 0 {
		datasetFolder = existing[0]
	} else {
		datasetFolder, err = dao.newAFileFromDataset(ctx, db, tenantID, "", DatasetFolderName, rootID, "")
		if err != nil {
			return err
		}
	}

	pending, err := dao.datasetsNeedingSync(ctx, db, tenantID, datasetFolder.ID, datasets)
	if err != nil {
		return err
	}
	if len(pending) == 0 {
		return nil
	}

	for _, ds := range datasets {
		if _, ok := pending[ds.ID]; !ok {
			continue
		}
		ownerUserID := ds.UserID
		if ownerUserID == "" {
			ownerUserID = ds.CreatedBy
		}
		var datasetFolderForDataset *entity.File
		datasetFolderForDataset, err = dao.newAFileFromDataset(ctx, db, tenantID, ownerUserID, ds.Name, datasetFolder.ID, ds.ID)
		if err != nil {
			continue
		}

		var documents []entity.Document
		err = db.WithContext(ctx).Where("kb_id = ?", ds.ID).Find(&documents).Error
		if err != nil {
			continue
		}

		for _, doc := range documents {
			if err = dao.addFileFromKB(ctx, db, &doc, datasetFolderForDataset.ID, tenantID, ownerUserID, file2DocumentDAO); err != nil {
				return err
			}
		}
	}

	return nil
}

// datasetsNeedingSync returns the subset of datasets whose file-tree mirror is
// missing or stale, using set-based queries instead of walking every dataset
// and document. InitDatasetDocs runs on every root listing of the Files page,
// so the steady state (everything already mirrored) must not issue per-row
// queries or writes.
func (dao *FileDAO) datasetsNeedingSync(ctx context.Context, db *gorm.DB, tenantID, datasetFolderID string, datasets []entity.Knowledgebase) (map[string]struct{}, error) {
	pending := make(map[string]struct{})

	// Datasets without a folder bound to them under .knowledgebase, or with a
	// folder whose owner newAFileFromDataset would rewrite.
	var folders []entity.File
	if err := db.WithContext(ctx).
		Select("dataset_id", "user_id").
		Where("tenant_id = ? AND parent_id = ? AND type = ?", tenantID, datasetFolderID, "folder").
		Find(&folders).Error; err != nil {
		return nil, err
	}
	type folderKey struct{ datasetID, owner string }
	have := make(map[folderKey]struct{}, len(folders))
	owners := make(map[string]map[string]struct{}, len(folders))
	for _, f := range folders {
		if f.DatasetID == nil || *f.DatasetID == "" {
			continue
		}
		have[folderKey{*f.DatasetID, f.UserID}] = struct{}{}
		if owners[*f.DatasetID] == nil {
			owners[*f.DatasetID] = make(map[string]struct{})
		}
		owners[*f.DatasetID][f.UserID] = struct{}{}
	}
	for _, ds := range datasets {
		owner := ds.UserID
		if owner == "" {
			owner = ds.CreatedBy
		}
		if _, ok := have[folderKey{ds.ID, owner}]; !ok {
			pending[ds.ID] = struct{}{}
			continue
		}
		for got := range owners[ds.ID] {
			if got != owner {
				pending[ds.ID] = struct{}{}
				break
			}
		}
	}

	// Datasets that still have documents without any file2document mapping.
	var kbIDs []string
	if err := db.WithContext(ctx).Raw(`
		SELECT DISTINCT d.kb_id
		FROM document d
		JOIN knowledgebase k ON k.id = d.kb_id
		WHERE k.tenant_id = ?
		  AND NOT EXISTS (SELECT 1 FROM file2document f2d WHERE f2d.document_id = d.id)`,
		tenantID).Scan(&kbIDs).Error; err != nil {
		return nil, err
	}
	for _, id := range kbIDs {
		pending[id] = struct{}{}
	}

	// Non-mirrored documents: mapped file rows must already sit under their
	// dataset folder with the owner addFileFromKB would set.
	kbIDs = nil
	if err := db.WithContext(ctx).Raw(`
		SELECT DISTINCT k.id
		FROM file2document f2d
		JOIN document d ON d.id = f2d.document_id
		JOIN knowledgebase k ON k.id = d.kb_id
		JOIN file f ON f.id = f2d.file_id
		LEFT JOIN file df ON df.tenant_id = k.tenant_id
			AND df.type = 'folder'
			AND df.dataset_id = k.id
			AND df.parent_id = ?
		WHERE k.tenant_id = ?
		  AND (d.source_locator IS NULL OR d.source_locator = '')
		  AND f.tenant_id = k.tenant_id
		  AND f.source_type = 'knowledgebase'
		  AND (df.id IS NULL
		       OR f.parent_id <> df.id
		       OR f.user_id <> COALESCE(NULLIF(k.user_id, ''), k.created_by))`,
		datasetFolderID, tenantID).Scan(&kbIDs).Error; err != nil {
		return nil, err
	}
	for _, id := range kbIDs {
		pending[id] = struct{}{}
	}

	// Mirrored documents: addFileFromKB only fills an empty owner on rows that
	// match the mirror's source type; any such row means there is work to do.
	kbIDs = nil
	if err := db.WithContext(ctx).Raw(`
		SELECT DISTINCT k.id
		FROM file2document f2d
		JOIN document d ON d.id = f2d.document_id
		JOIN knowledgebase k ON k.id = d.kb_id
		JOIN file f ON f.id = f2d.file_id
		WHERE k.tenant_id = ?
		  AND d.source_locator IS NOT NULL AND d.source_locator <> ''
		  AND f.tenant_id = k.tenant_id
		  AND f.source_type = d.source_type
		  AND f.source_locator IS NOT NULL
		  AND (f.user_id IS NULL OR f.user_id = '')
		  AND COALESCE(NULLIF(k.user_id, ''), k.created_by) <> ''`,
		tenantID).Scan(&kbIDs).Error; err != nil {
		return nil, err
	}
	for _, id := range kbIDs {
		pending[id] = struct{}{}
	}

	return pending, nil
}

// newAFileFromDataset resolves a dataset folder by identity, or the generated root by name.
func (dao *FileDAO) newAFileFromDataset(ctx context.Context, db *gorm.DB, tenantID, ownerUserID, name, parentID, datasetID string) (*entity.File, error) {
	var existingFiles []*entity.File
	err := db.WithContext(ctx).Where("tenant_id = ? AND parent_id = ? AND type = ? AND ((dataset_id = ? AND dataset_id <> ?) OR (name = ? AND ? = ? AND source_type = ?))", tenantID, parentID, "folder", datasetID, "", name, datasetID, "", string(entity.FileSourceKnowledgebase)).Order("create_time ASC").Find(&existingFiles).Error
	if err != nil {
		return nil, err
	}

	if len(existingFiles) > 0 {
		for _, existing := range existingFiles {
			if existing.DatasetID != nil && *existing.DatasetID == datasetID || existing.UserID == ownerUserID || (existing.UserID == tenantID && existing.CreatedBy == ownerUserID) {
				if existing.UserID != ownerUserID || existing.DatasetID == nil {
					if err := db.WithContext(ctx).Model(&entity.File{}).Where("id = ?", existing.ID).Updates(map[string]interface{}{"user_id": ownerUserID, "dataset_id": datasetID}).Error; err != nil {
						return nil, err
					}
					existing.UserID = ownerUserID
					existing.DatasetID = &datasetID
				}
				return existing, nil
			}
		}
	}

	fileID := common.GenerateToken()
	file := &entity.File{
		ID:         fileID,
		ParentID:   parentID,
		UserID:     ownerUserID,
		TenantID:   tenantID,
		CreatedBy:  ownerUserID,
		Name:       name,
		Type:       "folder",
		Size:       0,
		SourceType: "knowledgebase",
		DatasetID:  &datasetID,
	}

	if err = db.WithContext(ctx).Create(file).Error; err != nil {
		return nil, err
	}
	return file, nil
}

// addFileFromKB adds a file record from knowledgebase document.
//
// A mirrored document (one whose bytes stay at a zero-copy source) keeps the
// folder that mirrors its source path: re-parenting it to the dataset folder on
// every listing would flatten the tree. Everything else keeps the historical
// behaviour of living directly under the dataset folder.
func (dao *FileDAO) addFileFromKB(ctx context.Context, db *gorm.DB, doc *entity.Document, datasetFolderID, tenantID, ownerUserID string, file2DocumentDAO *File2DocumentDAO) error {
	mirrored := doc.SourceLocator != nil && *doc.SourceLocator != ""

	var f2dCount int64
	err := db.WithContext(ctx).Model(&entity.File2Document{}).
		Where("document_id = ?", doc.ID).
		Count(&f2dCount).Error
	if err != nil {
		return err
	}

	if f2dCount > 0 {
		mappings, err := file2DocumentDAO.GetByDocumentID(ctx, db, doc.ID)
		if err != nil {
			return err
		}
		for _, mapping := range mappings {
			if mapping.FileID == nil {
				continue
			}
			if mirrored {
				// A mirrored row belongs to the dataset whose source created it
				// (its folder, source_type and owner). A second dataset that
				// links the same file must not re-parent it or take its
				// ownership; only fill an empty owner.
				if err := db.WithContext(ctx).Model(&entity.File{}).
					Where("id = ? AND tenant_id = ? AND source_type = ? AND source_locator IS NOT NULL AND (user_id IS NULL OR user_id = '')",
						*mapping.FileID, tenantID, doc.SourceType).
					Update("user_id", ownerUserID).Error; err != nil {
					return err
				}
				continue
			}
			// Linking an uploaded file must preserve its folder and owner.
			updates := map[string]interface{}{"user_id": ownerUserID, "parent_id": datasetFolderID}
			if err := db.WithContext(ctx).Model(&entity.File{}).
				Where("id = ? AND tenant_id = ? AND source_type = ?", *mapping.FileID, tenantID, string(entity.FileSourceKnowledgebase)).
				Updates(updates).Error; err != nil {
				return err
			}
		}
		return nil
	}

	docName := ""
	if doc.Name != nil {
		docName = *doc.Name
	}

	parentID := datasetFolderID
	sourceType := string(entity.FileSourceKnowledgebase)
	file := &entity.File{
		ID:         common.GenerateToken(),
		UserID:     ownerUserID,
		TenantID:   tenantID,
		CreatedBy:  doc.CreatedBy,
		Name:       docName,
		Type:       doc.Type,
		Size:       doc.Size,
		SourceType: sourceType,
	}
	if mirrored {
		sourceType = doc.SourceType
		file.SourceType = sourceType
		parentID = dao.ensureMirrorFolders(ctx, db, doc, datasetFolderID, tenantID, ownerUserID)
		locator := *doc.SourceLocator
		file.SourceLocator = &locator
		identity := "path:" + locator
		file.SourceIdentity = &identity
	} else {
		docLocation := ""
		if doc.Location != nil {
			docLocation = *doc.Location
		}
		file.Location = &docLocation
	}
	file.ParentID = parentID

	if err = db.WithContext(ctx).Create(file).Error; err != nil {
		return err
	}

	f2dID := common.GenerateToken()
	f2d := &entity.File2Document{
		ID:         f2dID,
		FileID:     &file.ID,
		DocumentID: &doc.ID,
	}

	if err = file2DocumentDAO.Create(ctx, db, f2d); err != nil {
		return err
	}

	return nil
}

// AddMirroredFile creates the file row (and its folder chain) for a document
// whose bytes stay at a zero-copy source. The document service delegates here so
// a synced document lands in the mirrored tree, not flat under the dataset.
func (dao *FileDAO) AddMirroredFile(ctx context.Context, db *gorm.DB, doc *entity.Document, datasetFolderID, tenantID, ownerUserID string) error {
	return dao.AddMirroredFileTx(ctx, db, doc, datasetFolderID, tenantID, ownerUserID)
}

// AddMirroredFileTx is AddMirroredFile inside the caller's transaction, which is
// how an upload commits its document, file row and dataset version together.
func (dao *FileDAO) AddMirroredFileTx(ctx context.Context, db *gorm.DB, doc *entity.Document, datasetFolderID, tenantID, ownerUserID string) error {
	return dao.addFileFromKB(ctx, db, doc, datasetFolderID, tenantID, ownerUserID, NewFile2DocumentDAO())
}

// IsMirrorRow reports whether a file-manager row was created to mirror a
// zero-copy source entry (a document's file row or one of its folders). Such a
// row owns no blob and carries the source path, which is what tells it apart
// from a file that merely links into the dataset from the user's file space.
func IsMirrorRow(file *entity.File) bool {
	if file == nil || file.SourceLocator == nil || *file.SourceLocator == "" {
		return false
	}
	return file.Location == nil || *file.Location == ""
}

// RemoveMirroredFile deletes a mirrored file row and then walks up the mirror
// folders, deleting each parent that no longer holds any child. It stops at the
// first folder that is not a mirror folder (the dataset folder) or still has
// children, so a folder shared with another document survives until its last
// document goes.
func (dao *FileDAO) RemoveMirroredFile(ctx context.Context, db *gorm.DB, file *entity.File) error {
	if !IsMirrorRow(file) {
		return nil
	}
	if _, err := dao.DeleteByIDs(ctx, db, []string{file.ID}); err != nil {
		return err
	}
	return dao.pruneEmptyMirrorAncestors(ctx, db, file.ParentID, file.SourceType)
}

// pruneEmptyMirrorAncestors walks up from a removed mirror row and deletes each
// mirror folder that no longer holds a child. It stops at a folder with
// children, at a folder owned by another source, or at the dataset folder.
func (dao *FileDAO) pruneEmptyMirrorAncestors(ctx context.Context, db *gorm.DB, parentID, sourceType string) error {
	for parentID != "" {
		var folder entity.File
		if err := db.WithContext(ctx).Where("id = ?", parentID).First(&folder).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if folder.Type != "folder" || folder.SourceType != sourceType || !IsMirrorRow(&folder) {
			return nil
		}
		var children int64
		if err := db.WithContext(ctx).Model(&entity.File{}).
			Where("parent_id = ?", folder.ID).Count(&children).Error; err != nil {
			return err
		}
		if children > 0 {
			return nil
		}
		if _, err := dao.DeleteByIDs(ctx, db, []string{folder.ID}); err != nil {
			return err
		}
		parentID = folder.ParentID
	}
	return nil
}

// PruneOrphanMirrorRows deletes mirrored file rows of one source type that no
// document mapping references any more and then removes the folders they left
// empty. It heals rows left behind by deletions made before the document
// removal learned to clean its mirror view.
func (dao *FileDAO) PruneOrphanMirrorRows(ctx context.Context, db *gorm.DB, sourceType string) (int64, error) {
	var rows []entity.File
	if err := db.WithContext(ctx).
		Where("source_type = ? AND type <> ?", sourceType, "folder").
		Find(&rows).Error; err != nil {
		return 0, err
	}
	var removed int64
	for i := range rows {
		file := &rows[i]
		if !IsMirrorRow(file) {
			continue
		}
		var refs int64
		if err := db.WithContext(ctx).Model(&entity.File2Document{}).
			Where("file_id = ?", file.ID).Count(&refs).Error; err != nil {
			return removed, err
		}
		if refs > 0 {
			continue
		}
		if _, err := dao.DeleteByIDs(ctx, db, []string{file.ID}); err != nil {
			return removed, err
		}
		removed++
		if err := dao.pruneEmptyMirrorAncestors(ctx, db, file.ParentID, sourceType); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

// MoveMirrorFile re-points a mirrored file row at the folder that mirrors its
// new source path. It is the file-tree half of "a rename is not a re-parse".
func (dao *FileDAO) MoveMirrorFile(ctx context.Context, db *gorm.DB, doc *entity.Document, datasetFolderID, tenantID, ownerUserID string) error {
	var mapping entity.File2Document
	err := db.WithContext(ctx).Where("document_id = ?", doc.ID).First(&mapping).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if mapping.FileID == nil {
		return nil
	}
	updates := map[string]interface{}{
		"parent_id": dao.ensureMirrorFolders(ctx, db, doc, datasetFolderID, tenantID, ownerUserID),
	}
	if doc.Name != nil {
		updates["name"] = *doc.Name
	}
	if doc.SourceLocator != nil {
		updates["source_locator"] = *doc.SourceLocator
	}
	if err := db.WithContext(ctx).Model(&entity.File{}).Where("id = ?", *mapping.FileID).Updates(updates).Error; err != nil {
		return err
	}
	if doc.SourceLocator != nil {
		// A document linked into another dataset resolves through the same file
		// row, so its stored address must follow the source move too.
		return dao.PropagateMirrorLocator(ctx, db, *mapping.FileID, *doc.SourceLocator, doc.ID)
	}
	return nil
}

// PropagateMirrorLocator copies a mirrored file's current locator onto every
// document mapped to that file row (including documents linked into another
// dataset), except the one that was just updated by the caller. Copies without
// a source locator are untouched.
func (dao *FileDAO) PropagateMirrorLocator(ctx context.Context, db *gorm.DB, fileID, locator, exceptDocID string) error {
	var mappings []entity.File2Document
	if err := db.WithContext(ctx).Where("file_id = ?", fileID).Find(&mappings).Error; err != nil {
		return err
	}
	dir := ""
	if index := strings.LastIndex(locator, "/"); index > 0 {
		dir = locator[:index]
	}
	for _, mapping := range mappings {
		if mapping.DocumentID == nil || *mapping.DocumentID == "" || *mapping.DocumentID == exceptDocID {
			continue
		}
		if err := db.WithContext(ctx).Model(&entity.Document{}).
			Where("id = ? AND source_locator IS NOT NULL", *mapping.DocumentID).
			Updates(map[string]interface{}{
				"source_locator": locator,
				"source_dir":     dir,
			}).Error; err != nil {
			return err
		}
	}
	return nil
}

// ensureMirrorFolders creates the folder rows that mirror a source document's
// directory, and returns the folder the file row belongs to. Folders are
// matched by source provenance so local folders never acquire dataset ownership.
func (dao *FileDAO) ensureMirrorFolders(ctx context.Context, db *gorm.DB, doc *entity.Document, rootID, tenantID, ownerUserID string) string {
	locator := strings.Trim(*doc.SourceLocator, "/")
	parts := strings.Split(locator, "/")
	if len(parts) <= 1 {
		return rootID
	}
	parentID := rootID
	for index := 0; index < len(parts)-1; index++ {
		name := parts[index]
		prefix := strings.Join(parts[:index+1], "/")
		identity := "path:" + prefix
		var existing entity.File
		err := db.WithContext(ctx).
			Where("tenant_id = ? AND parent_id = ? AND name = ? AND type = ? AND source_type = ? AND source_identity = ? AND source_locator = ? AND (dataset_id IS NULL OR dataset_id = ?)",
				tenantID, parentID, name, "folder", doc.SourceType, identity, prefix, doc.KbID).
			First(&existing).Error
		if err == nil {
			if existing.DatasetID == nil {
				if err := db.WithContext(ctx).Model(&existing).Update("dataset_id", doc.KbID).Error; err != nil {
					return parentID
				}
			}
			parentID = existing.ID
			continue
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return parentID
		}
		folderLocator := prefix
		folder := &entity.File{
			ID:             common.GenerateToken(),
			ParentID:       parentID,
			UserID:         ownerUserID,
			TenantID:       tenantID,
			CreatedBy:      doc.CreatedBy,
			Name:           name,
			Type:           "folder",
			SourceType:     doc.SourceType,
			SourceIdentity: &identity,
			SourceLocator:  &folderLocator,
			DatasetID:      &doc.KbID,
		}
		if err := db.WithContext(ctx).Create(folder).Error; err != nil {
			return parentID
		}
		parentID = folder.ID
	}
	return parentID
}
