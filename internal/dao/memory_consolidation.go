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
	"strings"
	"time"

	"ragflow/internal/entity"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// MemoryConsolidationDAO persists per-memory work and its UI projection.
// Writers run under WithMemoryLock so even the first insert is serialized.
type MemoryConsolidationDAO struct{}

// NewMemoryConsolidationDAO creates a consolidation state DAO.
func NewMemoryConsolidationDAO() *MemoryConsolidationDAO { return &MemoryConsolidationDAO{} }

// Get returns the state row, or nil when the memory never consolidated.
func (d *MemoryConsolidationDAO) Get(ctx context.Context, db *gorm.DB, memoryID string) (*entity.MemoryConsolidation, error) {
	if db == nil {
		return nil, errors.New("memory consolidation: nil database")
	}
	if memoryID == "" {
		return nil, errors.New("memory consolidation: memory id is required")
	}
	var row entity.MemoryConsolidation
	err := db.WithContext(ctx).Where("memory_id = ?", memoryID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// Save records the work still owed to a memory. Preserve the timestamp of
// the last successful pass across requests, failures and retries.
func (d *MemoryConsolidationDAO) Save(ctx context.Context, db *gorm.DB, row *entity.MemoryConsolidation, now time.Time) error {
	if db == nil || row == nil || row.MemoryID == "" {
		return errors.New("memory consolidation: database and memory id are required")
	}
	ms := now.UnixMilli()
	row.UpdateTime, row.UpdateDate = &ms, &now
	fields := []string{"status", "owner_task_id", "attempt_count", "last_error", "update_time", "update_date"}
	if row.ConsolidatedAt != nil {
		fields = append(fields, "consolidated_at")
	}
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "memory_id"}},
		DoUpdates: clause.AssignmentColumns(fields),
	}).Create(row).Error
}

// Request starts a fresh pass when no worker owns this memory.
func (d *MemoryConsolidationDAO) Request(ctx context.Context, db *gorm.DB, memoryID string, now time.Time) error {
	return d.Save(ctx, db, &entity.MemoryConsolidation{MemoryID: memoryID, Status: entity.MemoryConsolidationPending}, now)
}

// MarkRunning mirrors the durable task's attempt number. Keep the same
// task through backoff and lease expiry. A leftover duplicate cannot start
// a fresh round when the original task has finished or exhausted its budget.
func (d *MemoryConsolidationDAO) MarkRunning(ctx context.Context, db *gorm.DB, memoryID, taskID string, attempts int, now time.Time) (bool, error) {
	state, err := d.Get(ctx, db, memoryID)
	if err != nil {
		return false, err
	}
	if state != nil {
		if state.Status == entity.MemoryConsolidationIdle || state.Status == entity.MemoryConsolidationExhausted {
			return false, nil
		}
		if state.OwnerTaskID != "" && state.OwnerTaskID != taskID {
			active, err := d.ownerTaskIsActive(ctx, db, memoryID, state.OwnerTaskID)
			if err != nil || active {
				return false, err
			}
		}
	}
	err = d.Save(ctx, db, &entity.MemoryConsolidation{MemoryID: memoryID, Status: entity.MemoryConsolidationRunning,
		OwnerTaskID: taskID, AttemptCount: attempts}, now)
	return err == nil, err
}

// ownerTaskIsActive follows the durable task through lease takeovers and
// backoff. Only that task's worker lease can expire between attempts.
func (d *MemoryConsolidationDAO) ownerTaskIsActive(ctx context.Context, db *gorm.DB, memoryID, taskID string) (bool, error) {
	var task entity.MemoryTask
	err := db.WithContext(ctx).Select("task_id").
		Where("task_id = ? AND memory_id = ? AND kind = ? AND state = ?", taskID, memoryID, entity.MemoryTaskKindConsolidate, entity.MemoryTaskStatePending).
		Take(&task).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil, err
}

// ListStale includes legacy waiting rows. Skip memories already covered by
// the task scanner so a long-running backlog cannot starve orphan states.
func (d *MemoryConsolidationDAO) ListStale(ctx context.Context, db *gorm.DB, staleBefore time.Time, limit int) ([]*entity.MemoryConsolidation, error) {
	if db == nil {
		return nil, errors.New("memory consolidation: nil database")
	}
	if limit <= 0 {
		limit = 100
	}
	var rows []*entity.MemoryConsolidation
	err := db.WithContext(ctx).
		Where("status IN ?", []entity.MemoryConsolidationStatus{
			entity.MemoryConsolidationPending,
			entity.MemoryConsolidationFailed,
			entity.MemoryConsolidationWaiting,
			entity.MemoryConsolidationRunning,
		}).
		Where("update_time IS NOT NULL AND update_time < ?", staleBefore.UnixMilli()).
		Where("NOT EXISTS (?)", db.Model(&entity.MemoryTask{}).Select("1").
			Where("memory_task.memory_id = memory_consolidation.memory_id AND kind = ? AND state IN ?", entity.MemoryTaskKindConsolidate, activeMemoryTaskStates)).
		Order("update_time ASC, memory_id ASC").
		Limit(limit).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// Delete removes a memory's consolidation state row.
//
// It is what a reconciler calls for a memory that no longer exists: the row can
// outlive the memory (the state table has no foreign key), and a state row whose
// memory is gone is not retryable — every pass would fail on the missing config
// and be re-queued five minutes later, forever.
func (d *MemoryConsolidationDAO) Delete(ctx context.Context, db *gorm.DB, memoryID string) error {
	if db == nil {
		return errors.New("memory consolidation: nil database")
	}
	if strings.TrimSpace(memoryID) == "" {
		return nil
	}
	return db.WithContext(ctx).
		Where("memory_id = ?", memoryID).
		Delete(&entity.MemoryConsolidation{}).Error
}
