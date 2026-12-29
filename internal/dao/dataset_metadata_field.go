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

	"ragflow/internal/common"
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

// InsertIfAbsent records the types that are not there yet, and reports how many
// rows it added.
//
// The primary key (kb_id, metadata_key) picks the winner when two writers
// declare the same key at once. An existing row is never rewritten: changing a
// field's type is an explicit operation, not a side effect of a value write.
func (dao *DatasetMetadataFieldDAO) InsertIfAbsent(ctx context.Context, db *gorm.DB, rows []*entity.DatasetMetadataField) (int64, error) {
	if db == nil || len(rows) == 0 {
		return 0, nil
	}
	result := db.WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		CreateInBatches(rows, metadataFieldInsertBatch)
	return result.RowsAffected, result.Error
}

// metadataFieldInsertBatch bounds one INSERT: a legacy dataset can hold far more
// keys than one write brings.
const metadataFieldInsertBatch = 200

// SetTimePrecisions records the declared precision of the fields that already
// have a row. Only a time field has one, so other rows are left alone.
func (dao *DatasetMetadataFieldDAO) SetTimePrecisions(ctx context.Context, db *gorm.DB, kbID string, precisions map[string]string) error {
	if db == nil || strings.TrimSpace(kbID) == "" {
		return nil
	}
	keysByPrecision := map[string][]string{}
	for key, precision := range precisions {
		keysByPrecision[precision] = append(keysByPrecision[precision], key)
	}
	for precision, keys := range keysByPrecision {
		if err := db.WithContext(ctx).Model(&entity.DatasetMetadataField{}).
			Where("kb_id = ? AND type = ? AND metadata_key IN ?", kbID, common.MetadataTypeTime, keys).
			Update("time_precision", precision).Error; err != nil {
			return err
		}
	}
	return nil
}

// RequestCheck queues a check of the dataset's stored values. A request that is
// already queued gets a new token, so a check that is running starts over.
func (dao *DatasetMetadataFieldDAO) RequestCheck(ctx context.Context, db *gorm.DB, kbID string) error {
	if db == nil || strings.TrimSpace(kbID) == "" {
		return nil
	}
	return db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "kb_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"token"}),
		}).
		Create(&entity.DatasetMetadataCheck{KBID: kbID, Token: common.GenerateUUID()}).Error
}

// ClearVerified withdraws the check result of fields a write left with a value
// outside their contract, and queues a new check. The request goes first: it is
// the row a running check locks, so the two cannot interleave.
func (dao *DatasetMetadataFieldDAO) ClearVerified(ctx context.Context, db *gorm.DB, kbID string, keys []string) error {
	if db == nil || strings.TrimSpace(kbID) == "" || len(keys) == 0 {
		return nil
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := dao.RequestCheck(ctx, tx, kbID); err != nil {
			return err
		}
		return tx.Model(&entity.DatasetMetadataField{}).
			Where("kb_id = ? AND metadata_key IN ?", kbID, keys).
			Update("verified_contract", "").Error
	})
}

// ListChecks returns queued checks in dataset order, after the given dataset.
func (dao *DatasetMetadataFieldDAO) ListChecks(ctx context.Context, db *gorm.DB, afterKBID string, limit int) ([]entity.DatasetMetadataCheck, error) {
	if db == nil {
		return nil, nil
	}
	var checks []entity.DatasetMetadataCheck
	err := db.WithContext(ctx).Where("kb_id > ?", afterKBID).Order("kb_id").Limit(limit).Find(&checks).Error
	return checks, err
}

// PendingChecks returns which of the given datasets have a check queued.
func (dao *DatasetMetadataFieldDAO) PendingChecks(ctx context.Context, db *gorm.DB, kbIDs []string) (map[string]bool, error) {
	pending := map[string]bool{}
	if db == nil || len(kbIDs) == 0 {
		return pending, nil
	}
	var ids []string
	if err := db.WithContext(ctx).Model(&entity.DatasetMetadataCheck{}).
		Where("kb_id IN ?", kbIDs).Pluck("kb_id", &ids).Error; err != nil {
		return nil, err
	}
	for _, id := range ids {
		pending[id] = true
	}
	return pending, nil
}

// FinishCheck commits the result of a check: the rows of fields that had none,
// and the precision and check result of the others. It reports false and writes
// nothing when the request was renewed or dropped while the check ran.
func (dao *DatasetMetadataFieldDAO) FinishCheck(ctx context.Context, db *gorm.DB, check entity.DatasetMetadataCheck, missing []*entity.DatasetMetadataField, changed []entity.DatasetMetadataField) (bool, error) {
	if db == nil {
		return false, nil
	}
	finished := false
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Where("kb_id = ? AND token = ?", check.KBID, check.Token).Delete(&entity.DatasetMetadataCheck{})
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		if _, err := dao.InsertIfAbsent(ctx, tx, missing); err != nil {
			return err
		}
		for _, row := range changed {
			if err := tx.Model(&entity.DatasetMetadataField{}).
				Where("kb_id = ? AND metadata_key = ?", row.KBID, row.Key).
				Updates(map[string]any{
					"time_precision":    row.TimePrecision,
					"verified_contract": row.VerifiedContract,
				}).Error; err != nil {
				return err
			}
		}
		finished = true
		return nil
	})
	return finished && err == nil, err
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
