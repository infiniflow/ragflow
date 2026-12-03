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

package knowledge_compile

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

// The three lease operations below resolve the process-wide dao.DB. They are
// package-level APIs and their only production caller is the content restore in
// internal/service/datasetcontent, an out-of-scope service package that owns the
// canonical DAO handle in the API server process and carries no compile handle
// to thread through. The access is declared in globalAccessWhitelist
// (internal/ingestion/arch_test.go).

// ErrRestoreLeaseBusy means the dataset's scheduling row could not be taken
// because another writer holds it - a row that appeared between the lookup and
// the insert, a lock wait, or a deadlock. It is a conflict the caller may retry,
// not a failure of the restore itself.
var ErrRestoreLeaseBusy = errors.New("knowledge_compile: the dataset is held by another writer")

// isLeaseConflict separates contention from a database that is not answering. The
// distinction is what the caller reports: a 409 tells the user to retry once the
// other operation finishes, and answering that for a dead connection sends them
// to wait for something that is not running.
func isLeaseConflict(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	var dbErr *mysql.MySQLError
	if errors.As(err, &dbErr) {
		// 1205 lock wait timeout, 1213 deadlock.
		return dbErr.Number == 1205 || dbErr.Number == 1213
	}
	return false
}

// RestoreLeaseOwnerPrefix marks the claim owner a restore leaves behind. The
// scheduler skips a dataset whose lease is live whatever the owner says
// (findClaimableID reads only claim_expires_at), so taking the lease is all the
// exclusion a restore needs.
const RestoreLeaseOwnerPrefix = "restore:"

// RestoreLeaseTTL is how long one restore lease survives without a touch. A
// restore renews it while it runs; a crashed one lets it lapse, and the scheduler
// reclaims the dataset by itself.
const RestoreLeaseTTL = 30 * time.Minute

// BeginRestoreLease takes the dataset's compile lease for a restore and returns
// the token End and Touch check.
//
// The batch a worker had in flight is requeued first, whichever lease it held:
// that worker's merge must not write after the restore starts, and requeuing is
// what keeps its documents from being lost when the lease changes hands. No
// inflight row is created, so reclaimOne - which only acts on a dataset that has
// one - cannot mistake the restore for a crashed worker.
//
// The row lock is held only for this transaction. The exclusion itself lives in
// claim_expires_at, not in a long-lived row lock, because the content phase that
// follows touches the engine, the object store and the page histories, none of
// which participates in a database transaction.
func BeginRestoreLease(ctx context.Context, datasetID string, ttl time.Duration) (string, error) {
	db := dao.DB
	if db == nil || datasetID == "" {
		return "", nil
	}
	if ttl <= 0 {
		ttl = RestoreLeaseTTL
	}
	token := generateHolder()
	expires := time.Now().Add(ttl)
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row entity.KnowledgeCompileDataset
		found := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("dataset_id = ?", datasetID).Limit(1).Find(&row)
		if found.Error != nil {
			return found.Error
		}
		if found.RowsAffected == 0 {
			row = entity.KnowledgeCompileDataset{DatasetID: datasetID}
			// Two restores can pass the lookup together. The second insert is a
			// no-op, and reading the row back after it is what keeps the Save below
			// from writing a half-initialized record over the one that won.
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
				return err
			}
			read := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("dataset_id = ?", datasetID).Limit(1).Find(&row)
			if read.Error != nil {
				return read.Error
			}
			if read.RowsAffected == 0 {
				return fmt.Errorf("knowledge_compile: take the restore lease of %s: the scheduling row disappeared", datasetID)
			}
		}
		if _, err := requeueInflight(tx, datasetID); err != nil {
			return err
		}
		row.ClaimOwner = RestoreLeaseOwnerPrefix + token
		row.ClaimToken = token
		row.ClaimExpiresAt = &expires
		return tx.Save(&row).Error
	})
	if err != nil {
		if isLeaseConflict(err) {
			return "", fmt.Errorf("%w: %s: %v", ErrRestoreLeaseBusy, datasetID, err)
		}
		return "", fmt.Errorf("knowledge_compile: take the restore lease of %s: %w", datasetID, err)
	}
	return token, nil
}

// TouchRestoreLease extends the lease while the restore runs. It reports false
// when the token no longer matches - the lease lapsed and someone claimed the
// dataset, or a rebuild cleared it - which the caller has to treat as the
// exclusion being gone rather than as an error.
func TouchRestoreLease(ctx context.Context, datasetID, token string, ttl time.Duration) (bool, error) {
	db := dao.DB
	if db == nil || datasetID == "" || token == "" {
		return false, nil
	}
	if ttl <= 0 {
		ttl = RestoreLeaseTTL
	}
	res := db.WithContext(ctx).Model(&entity.KnowledgeCompileDataset{}).
		Where("dataset_id = ? AND claim_token = ?", datasetID, token).
		Update("claim_expires_at", time.Now().Add(ttl))
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// EndRestoreLease releases the lease the token names and returns the dataset to
// the state its backlog implies. A token that no longer matches is left alone:
// whoever holds the dataset now is not this restore's to unlock.
func EndRestoreLease(ctx context.Context, datasetID, token string) error {
	db := dao.DB
	if db == nil || datasetID == "" || token == "" {
		return nil
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row entity.KnowledgeCompileDataset
		found := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("dataset_id = ?", datasetID).Limit(1).Find(&row)
		if found.Error != nil {
			return found.Error
		}
		if found.RowsAffected == 0 || row.ClaimToken != token {
			return nil
		}
		var backlog int64
		if err := tx.Model(&entity.KnowledgeCompileBacklog{}).
			Where("dataset_id = ?", datasetID).Count(&backlog).Error; err != nil {
			return err
		}
		state := DatasetStateIdle
		if backlog > 0 {
			state = DatasetStatePending
		}
		if err := tx.Model(&entity.KnowledgeCompileDataset{}).
			Where("dataset_id = ? AND claim_token = ?", datasetID, token).
			Updates(map[string]any{
				"claim_owner": "",
				"claim_token": "",
				"state":       state,
			}).Error; err != nil {
			return err
		}
		// Nulled in a statement of its own: a map update and a struct save both
		// leave the column alone for a nil pointer depending on how the field is
		// tagged, and the scheduler decides from this column alone.
		// RowsAffected is not checked: MySQL reports changed rows here, so a value
		// that is already NULL answers 0 and would look like a failed release. The
		// row was read under the lock and its token matched, so the write is the
		// one this call intends.
		return tx.Model(&entity.KnowledgeCompileDataset{}).
			Where("dataset_id = ?", datasetID).
			UpdateColumn("claim_expires_at", gorm.Expr("NULL")).Error
	})
}
