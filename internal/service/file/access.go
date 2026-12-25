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

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func currentFileTenantID(ctx context.Context) string {
	tenantID := permission.TenantIDFromContext(ctx)
	if tenantID == "" {
		tenantID = permission.UserIDFromContext(ctx)
	}
	return tenantID
}

// FileOwnerUserID resolves ownership for current and legacy file rows.
func FileOwnerUserID(file *entity.File, userID, tenantID string) string {
	if file == nil {
		return ""
	}
	if file.UserID != "" {
		return file.UserID
	}
	if file.CreatedBy != "" {
		return file.CreatedBy
	}
	// Older OSS file rows were created before user_id was populated. In OSS,
	// the tenant ID is the user ID, so an otherwise unowned legacy row remains
	// attributable to that same user only.
	if file.TenantID == tenantID && userID == tenantID {
		return userID
	}
	return ""
}

func checkFileAccess(ctx context.Context, file *entity.File, operation permission.Operation) error {
	return checkFileAccessForOwner(ctx, file, operation, permission.UserIDFromContext(ctx))
}

func checkFileAccessForOwner(ctx context.Context, file *entity.File, operation permission.Operation, ownerUserID string) error {
	return checkFileAccessWithDB(ctx, dao.DB, file, operation, ownerUserID)
}

func checkFileAccessWithDB(ctx context.Context, db *gorm.DB, file *entity.File, operation permission.Operation, ownerUserID string) error {
	if file == nil {
		return permission.ErrResourceNotFound
	}
	userID := permission.UserIDFromContext(ctx)
	tenantID := currentFileTenantID(ctx)
	if userID == "" {
		return permission.ErrUnauthenticated
	}
	if file.TenantID != tenantID {
		return permission.ErrResourceNotFound
	}
	ctx = permission.WithTenantID(ctx, tenantID)
	if err := permission.CheckDatasetFileAccess(ctx, db, file); err != nil {
		return err
	}
	action := permission.ActionRead
	if operation != permission.OperationRead {
		action = permission.ActionWrite
	}
	if err := permission.NewDatabaseChecker(db).CheckFeature(ctx, "file", action); err != nil {
		return err
	}
	if file.ParentID == file.ID || (file.SourceType == string(entity.FileSourceKnowledgebase) && file.UserID == "") {
		if operation == permission.OperationRead || operation == permission.OperationCreate {
			return nil
		}
		return permission.ErrPermissionDenied
	}
	if FileOwnerUserID(file, userID, tenantID) != ownerUserID {
		return permission.ErrPermissionDenied
	}
	return nil
}

func (s *FileService) checkFileTreeAccess(ctx context.Context, file *entity.File, operation, documentOperation permission.Operation) error {
	if file == nil {
		return permission.ErrResourceNotFound
	}
	entries := []entity.File{*file}
	if file.Type == FileTypeFolder {
		descendants, err := s.fileDAO.ListDescendants(ctx, dao.DB, file.ID)
		if err != nil {
			return err
		}
		entries = append(entries, descendants...)
	}

	fileIDs := make([]string, 0, len(entries))
	for i := range entries {
		if err := checkFileAccess(ctx, &entries[i], operation); err != nil {
			return err
		}
		fileIDs = append(fileIDs, entries[i].ID)
	}
	if documentOperation == "" {
		return nil
	}
	if documentOperation == permission.OperationUpdate {
		// Renaming a folder does not rename its descendants' documents.
		fileIDs = []string{file.ID}
	}
	// File ownership does not authorize mutations to linked dataset documents.
	var documentIDs []string
	for start := 0; start < len(fileIDs); start += 500 {
		var chunk []string
		if err := dao.DB.WithContext(ctx).Model(&entity.File2Document{}).
			Where("file_id IN ?", fileIDs[start:min(start+500, len(fileIDs))]).
			Where("document_id IS NOT NULL").Pluck("document_id", &chunk).Error; err != nil {
			return err
		}
		documentIDs = append(documentIDs, chunk...)
	}
	refs := make([]permission.ResourceRef, 0, len(documentIDs))
	for _, id := range documentIDs {
		refs = append(refs, permission.ResourceRef{Kind: permission.ResourceKindDocument, ID: id})
	}
	return permission.CheckResources(ctx, permission.NewDatabaseChecker(dao.DB), refs, documentOperation)
}

func (s *FileService) withLockedFileLinks(ctx context.Context, db *gorm.DB, fileID string, operation permission.Operation, mutate func(*gorm.DB, *entity.File, []*entity.File2Document) error) error {
	ctx = permission.WithoutRequestCache(ctx)
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var file entity.File
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", fileID).Take(&file).Error; err != nil {
			return err
		}
		fileOperation := permission.OperationUpdate
		if operation == permission.OperationDeleteContent {
			fileOperation = permission.OperationDelete
		}
		if err := checkFileAccessWithDB(ctx, tx, &file, fileOperation, permission.UserIDFromContext(ctx)); err != nil {
			return err
		}
		links, err := s.file2DocumentDAO.GetByFileID(ctx, tx, fileID)
		if err != nil {
			return err
		}
		refs := make([]permission.ResourceRef, 0, len(links))
		for _, link := range links {
			if link.DocumentID != nil {
				refs = append(refs, permission.ResourceRef{Kind: permission.ResourceKindDocument, ID: *link.DocumentID})
			}
		}
		if err := permission.CheckResources(ctx, permission.NewDatabaseChecker(tx), refs, operation); err != nil {
			return err
		}
		return mutate(tx, &file, links)
	})
}
