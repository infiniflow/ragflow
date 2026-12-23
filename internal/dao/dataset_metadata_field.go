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
	"strings"

	"ragflow/internal/entity"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DatasetMetadataFieldDAO data access for the per-dataset metadata field types.
type DatasetMetadataFieldDAO struct{}

// NewDatasetMetadataFieldDAO creates the DAO.
func NewDatasetMetadataFieldDAO() *DatasetMetadataFieldDAO {
	return &DatasetMetadataFieldDAO{}
}

// ListByKBs returns the registered fields of the given datasets. An empty keys
// slice means "every field of those datasets"; a non-empty one narrows the read
// to those keys, which is what a single write needs.
//
// An unwired database answers an empty list rather than an error: the callers
// (write validation, the filter UI) degrade to the declarations alone, and a
// test service has no database.
func (dao *DatasetMetadataFieldDAO) ListByKBs(ctx context.Context, db *gorm.DB, kbIDs, keys []string) ([]entity.DatasetMetadataField, error) {
	if db == nil || len(kbIDs) == 0 {
		return nil, nil
	}
	query := db.WithContext(ctx).Model(&entity.DatasetMetadataField{}).
		Where("kb_id IN ?", kbIDs)
	if len(keys) > 0 {
		query = query.Where("metadata_key IN ?", keys)
	}
	var rows []entity.DatasetMetadataField
	if err := query.Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// GetTypesByKB returns key -> type for one dataset, optionally narrowed to the
// given keys.
func (dao *DatasetMetadataFieldDAO) GetTypesByKB(ctx context.Context, db *gorm.DB, kbID string, keys []string) (map[string]string, error) {
	if strings.TrimSpace(kbID) == "" {
		return map[string]string{}, nil
	}
	rows, err := dao.ListByKBs(ctx, db, []string{kbID}, keys)
	if err != nil {
		return nil, err
	}
	types := make(map[string]string, len(rows))
	for _, row := range rows {
		if row.Type != "" {
			types[row.Key] = row.Type
		}
	}
	return types, nil
}

// InsertIfAbsent records the types that are not there yet.
//
// The primary key (kb_id, metadata_key) picks the winner when two writers
// declare the same key at once. An existing row is never rewritten: changing a
// field's type is an explicit operation, not a side effect of a value write.
func (dao *DatasetMetadataFieldDAO) InsertIfAbsent(ctx context.Context, db *gorm.DB, rows []*entity.DatasetMetadataField) error {
	if db == nil || len(rows) == 0 {
		return nil
	}
	return db.WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(rows).Error
}

// DeleteByKeys removes the recorded type of specific fields. It is what the
// write path calls after the dataset's last value of a field is gone: a field
// no document of the dataset holds any more is not part of the dataset, so its
// type contract goes with it and a later add decides the type again.
//
// Only the named keys are touched: the same key in another dataset, or another
// key of this dataset, keeps its row.
func (dao *DatasetMetadataFieldDAO) DeleteByKeys(ctx context.Context, db *gorm.DB, kbID string, keys []string) error {
	kbID = strings.TrimSpace(kbID)
	if db == nil || kbID == "" || len(keys) == 0 {
		return nil
	}
	return db.WithContext(ctx).
		Where("kb_id = ? AND metadata_key IN ?", kbID, keys).
		Delete(&entity.DatasetMetadataField{}).Error
}

// DeleteByKB removes a dataset's registry: the dataset is going away, so the
// contract it declared goes with it.
func (dao *DatasetMetadataFieldDAO) DeleteByKB(ctx context.Context, db *gorm.DB, kbID string) error {
	if db == nil || strings.TrimSpace(kbID) == "" {
		return nil
	}
	return db.WithContext(ctx).
		Where("kb_id = ?", kbID).
		Delete(&entity.DatasetMetadataField{}).Error
}
