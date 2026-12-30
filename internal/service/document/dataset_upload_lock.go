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

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/storage"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func lockDatasetProfile(ctx context.Context, tx *gorm.DB, kbID string) (string, error) {
	var locked entity.Knowledgebase
	if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id", "storage_profile").
		Where("id = ?", kbID).
		First(&locked).Error; err != nil {
		return "", err
	}
	return locked.StorageProfile, nil
}

// snapshotDatasetProfile reads the dataset route under the row lock, then
// releases the lock so blob staging does not hold the database connection.
func snapshotDatasetProfile(ctx context.Context, kb *entity.Knowledgebase) error {
	if kb == nil || kb.ID == "" {
		return fmt.Errorf("dataset is required")
	}
	return dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		profile, err := lockDatasetProfile(ctx, tx, kb.ID)
		if err != nil {
			return err
		}
		kb.StorageProfile = profile
		return nil
	})
}

func assertDatasetProfileUnchanged(ctx context.Context, tx *gorm.DB, kbID, expected string) error {
	profile, err := lockDatasetProfile(ctx, tx, kbID)
	if err != nil {
		return err
	}
	if profile != expected {
		return fmt.Errorf("resource_group changed during upload")
	}
	return nil
}

func prepareDatasetUpload(ctx context.Context, kb *entity.Knowledgebase) (storage.Storage, string, error) {
	if err := snapshotDatasetProfile(ctx, kb); err != nil {
		return nil, "", err
	}
	impl, err := storageForUpload(kb)
	if err != nil {
		return nil, "", err
	}
	return impl, kb.StorageProfile, nil
}

func storageForUpload(kb *entity.Knowledgebase) (storage.Storage, error) {
	if kb == nil {
		return nil, fmt.Errorf("dataset is required")
	}
	return storage.StorageForProfile(kb.StorageProfile)
}

func assertSyncDatasetProfile(ctx context.Context, tx *gorm.DB, kb *entity.Knowledgebase) error {
	if kb == nil {
		return fmt.Errorf("dataset is required")
	}
	return assertDatasetProfileUnchanged(ctx, tx, kb.ID, kb.StorageProfile)
}

func lockDatasetRow(ctx context.Context, tx *gorm.DB, kbID string) error {
	var locked entity.Knowledgebase
	return tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id").
		Where("id = ?", kbID).
		First(&locked).Error
}
