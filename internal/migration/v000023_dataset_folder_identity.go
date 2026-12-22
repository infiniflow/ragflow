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

package migration

import (
	"context"
	"fmt"
	"slices"

	"ragflow/internal/entity"

	"gorm.io/gorm"
)

func init() {
	register("Bind generated folders to datasets", migrateDatasetFolderIdentity)
}

func migrateDatasetFolderIdentity(ctx context.Context, db *gorm.DB) error {
	db = db.WithContext(ctx)
	tables, err := db.Migrator().GetTables()
	if err != nil {
		return fmt.Errorf("inspect file table: %w", err)
	}
	if !slices.Contains(tables, "file") {
		return nil
	}
	if !db.Migrator().HasColumn(&entity.File{}, "DatasetID") {
		if err := db.Migrator().AddColumn(&entity.File{}, "DatasetID"); err != nil {
			return fmt.Errorf("add file dataset identity: %w", err)
		}
	}
	if !db.Migrator().HasIndex(&entity.File{}, "DatasetID") {
		if err := db.Migrator().CreateIndex(&entity.File{}, "DatasetID"); err != nil {
			return fmt.Errorf("index file dataset identity: %w", err)
		}
	}
	var folders []entity.File
	if err := db.Where("type = ?", "folder").Find(&folders).Error; err != nil {
		return err
	}
	var datasets []entity.Knowledgebase
	if err := db.Find(&datasets).Error; err != nil {
		return err
	}
	type datasetName struct{ tenantID, name string }
	datasetsByName := make(map[datasetName][]entity.Knowledgebase)
	for _, dataset := range datasets {
		key := datasetName{dataset.TenantID, dataset.Name}
		datasetsByName[key] = append(datasetsByName[key], dataset)
	}
	byID := make(map[string]*entity.File, len(folders))
	children := make(map[string][]*entity.File)
	for i := range folders {
		folder := &folders[i]
		byID[folder.ID] = folder
		children[folder.ParentID] = append(children[folder.ParentID], folder)
	}
	// Document links can veto a name match, but cannot establish folder ownership.
	var links []struct{ ParentID, DatasetID string }
	if err := db.Table("file").Select("DISTINCT file.parent_id, document.kb_id AS dataset_id").
		Joins("JOIN file2document ON file2document.file_id = file.id").
		Joins("JOIN document ON document.id = file2document.document_id").
		Joins("JOIN knowledgebase ON knowledgebase.id = document.kb_id AND knowledgebase.tenant_id = file.tenant_id").
		Scan(&links).Error; err != nil {
		return err
	}
	evidence := make(map[string]string)
	for _, link := range links {
		seen := make(map[string]bool)
		for folder := byID[link.ParentID]; folder != nil && !seen[folder.ID]; folder = byID[folder.ParentID] {
			seen[folder.ID] = true
			if folder.ParentID == folder.ID || folder.SourceType == string(entity.FileSourceLocal) {
				break
			}
			if prior, found := evidence[folder.ID]; !found {
				evidence[folder.ID] = link.DatasetID
			} else if prior != link.DatasetID {
				evidence[folder.ID] = ""
			}
		}
	}
	queue := make([]*entity.File, 0, len(folders))
	for i := range folders {
		root := &folders[i]
		parent := byID[root.ParentID]
		if root.SourceType != string(entity.FileSourceKnowledgebase) || root.Name != ".knowledgebase" || parent == nil || parent.ID != parent.ParentID || parent.TenantID != root.TenantID {
			continue
		}
		empty := ""
		if err := db.Model(root).Update("dataset_id", empty).Error; err != nil {
			return err
		}
		for _, folder := range children[root.ID] {
			if folder.DatasetID != nil && *folder.DatasetID != "" {
				queue = append(queue, folder)
				continue
			}
			if folder.SourceType != string(entity.FileSourceKnowledgebase) {
				continue
			}
			var matches []string
			for _, dataset := range datasetsByName[datasetName{folder.TenantID, folder.Name}] {
				owner := dataset.UserID
				if owner == "" {
					owner = dataset.CreatedBy
				}
				if folder.UserID == owner || folder.CreatedBy != "" && folder.CreatedBy == dataset.CreatedBy {
					matches = append(matches, dataset.ID)
				}
			}
			linkedID, linked := evidence[folder.ID]
			if len(matches) == 1 && (!linked || linkedID == matches[0]) {
				folder.DatasetID = &matches[0]
			}
			if folder.DatasetID != nil {
				queue = append(queue, folder)
			}
		}
	}
	seen := make(map[string]bool)
	for len(queue) > 0 {
		folder := queue[0]
		queue = queue[1:]
		if seen[folder.ID] {
			continue
		}
		seen[folder.ID] = true
		if err := db.Model(folder).Update("dataset_id", *folder.DatasetID).Error; err != nil {
			return err
		}
		for _, child := range children[folder.ID] {
			if child.TenantID == folder.TenantID && child.SourceType != string(entity.FileSourceLocal) {
				if child.DatasetID == nil {
					child.DatasetID = folder.DatasetID
				}
				if *child.DatasetID == *folder.DatasetID {
					queue = append(queue, child)
				}
			}
		}
	}
	return nil
}
