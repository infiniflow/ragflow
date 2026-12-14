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

// MemoryConsolidationDAO persists the per-memory consolidation state. It never
// schedules work: the durable memory_task row (kind=consolidate) does, and this
// row only reports what happened.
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

// Request marks a memory as having rows to consolidate. A running pass keeps
// running: the pass that already holds the memory will fold these rows before
// it finishes, so flipping it back to pending would only queue a redundant
// pass.
func (d *MemoryConsolidationDAO) Request(ctx context.Context, db *gorm.DB, memoryID string, now time.Time) error {
	if db == nil {
		return errors.New("memory consolidation: nil database")
	}
	if memoryID == "" {
		return errors.New("memory consolidation: memory id is required")
	}
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "memory_id"}},
		DoUpdates: clause.Assignments(map[string]any{
			"status": gorm.Expr("CASE WHEN status = ? THEN status ELSE ? END",
				entity.MemoryConsolidationRunning, entity.MemoryConsolidationPending),
			"last_error":  "",
			"update_time": now.UnixMilli(),
			"update_date": now,
		}),
	}).Create(&entity.MemoryConsolidation{
		MemoryID: memoryID,
		Status:   entity.MemoryConsolidationPending,
		BaseModel: entity.BaseModel{
			CreateTime: memoryConsolidationMillisPtr(now.UnixMilli()),
			CreateDate: memoryConsolidationTimePtr(now),
		},
	}).Error
}

// MarkRunning claims the memory for one pass owned by taskID. It returns false
// when a live pass already holds the memory, so the caller can finish its task
// without doing the work twice.
//
// A running state whose owning task no longer holds a lease is stale (the
// worker crashed mid-pass), so this task takes it over instead of waiting for a
// state that nobody will clear.
func (d *MemoryConsolidationDAO) MarkRunning(ctx context.Context, db *gorm.DB, memoryID, taskID string, now time.Time) (bool, error) {
	if db == nil {
		return false, errors.New("memory consolidation: nil database")
	}
	if memoryID == "" || taskID == "" {
		return false, errors.New("memory consolidation: memory id and task id are required")
	}
	updates := func() map[string]any {
		return map[string]any{
			"status":        entity.MemoryConsolidationRunning,
			"owner_task_id": taskID,
			"attempt_count": gorm.Expr("attempt_count + 1"),
			"last_error":    "",
			"update_time":   now.UnixMilli(),
			"update_date":   now,
		}
	}
	result := db.WithContext(ctx).Model(&entity.MemoryConsolidation{}).
		Where("memory_id = ? AND (status IN ? OR (status = ? AND owner_task_id = ?))",
			memoryID,
			[]entity.MemoryConsolidationStatus{entity.MemoryConsolidationPending, entity.MemoryConsolidationFailed},
			entity.MemoryConsolidationRunning, taskID).
		Updates(updates())
	if result.Error != nil || result.RowsAffected == 1 {
		return result.RowsAffected == 1, result.Error
	}

	var state entity.MemoryConsolidation
	if err := db.WithContext(ctx).Where("memory_id = ?", memoryID).Take(&state).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	if state.Status != entity.MemoryConsolidationRunning || state.OwnerTaskID == "" {
		return false, nil
	}
	ownerActive, err := d.ownerTaskIsActive(ctx, db, state.OwnerTaskID, now)
	if err != nil {
		return false, err
	}
	if ownerActive {
		return false, nil
	}
	result = db.WithContext(ctx).Model(&entity.MemoryConsolidation{}).
		Where("memory_id = ? AND status = ? AND owner_task_id = ?",
			memoryID, entity.MemoryConsolidationRunning, state.OwnerTaskID).
		Updates(updates())
	return result.RowsAffected == 1, result.Error
}

// ownerTaskIsActive reports whether the task that owns the running pass still
// exists in a working state with a live lease.
func (d *MemoryConsolidationDAO) ownerTaskIsActive(ctx context.Context, db *gorm.DB, taskID string, now time.Time) (bool, error) {
	var task entity.MemoryTask
	err := db.WithContext(ctx).Where("task_id = ?", taskID).Take(&task).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if task.State != entity.MemoryTaskStatePending {
		return false, nil
	}
	return task.LeaseExpiresAt != nil && task.LeaseExpiresAt.After(now), nil
}

// ListStale returns memories whose consolidation state has not moved for longer
// than the caller's cutoff, oldest first.
//
// A pending row only turns into a task when extraction (or an operator) asks for
// one. If that wake-up is lost — the queue dropped it, the process died between
// the two writes — nothing would ever look at the rows again. This query is what
// makes the state recoverable.
//
// A running row is listed too. It usually means its owning pass is alive and the
// caller is expected to skip it after checking the owner task's lease (see
// ownerTaskIsActive), but the same row is what a pass leaves behind when its
// worker dies between MarkRunning and the final write: the task either still
// exists (and is republished on its own) or was already completed elsewhere, and
// without this arm the state would read "running" forever — the poller in front
// of it never settles and the memory never re-consolidates.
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
			entity.MemoryConsolidationRunning,
		}).
		Where("update_time IS NOT NULL AND update_time < ?", staleBefore.UnixMilli()).
		Order("update_date ASC").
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

// OwnerTaskActive reports whether the task holding a running pass is still
// alive: it must exist, still be waiting to run, and hold a lease that has not
// expired.
func (d *MemoryConsolidationDAO) OwnerTaskActive(ctx context.Context, db *gorm.DB, taskID string, now time.Time) (bool, error) {
	if db == nil {
		return false, errors.New("memory consolidation: nil database")
	}
	if taskID == "" {
		return false, nil
	}
	return d.ownerTaskIsActive(ctx, db, taskID, now)
}

// MarkConsolidated records a successful pass: everything stored at that moment
// has been folded, so the memory is idle until new rows arrive.
func (d *MemoryConsolidationDAO) MarkConsolidated(ctx context.Context, db *gorm.DB, memoryID string, now time.Time) error {
	if db == nil {
		return errors.New("memory consolidation: nil database")
	}
	return db.WithContext(ctx).Model(&entity.MemoryConsolidation{}).
		Where("memory_id = ?", memoryID).
		Updates(map[string]any{
			"status":          entity.MemoryConsolidationIdle,
			"owner_task_id":   "",
			"consolidated_at": now,
			"last_error":      "",
			// A successful pass clears the failure budget. Without this the count
			// only ever grows: a healthy memory that failed six times over a week
			// would be retired as exhausted.
			"attempt_count": 0,
			"update_time":   now.UnixMilli(),
			"update_date":   now,
		}).Error
}

// MarkPending hands the memory back to the queue after a pass that folded its
// batch but left newer rows for the next one.
func (d *MemoryConsolidationDAO) MarkPending(ctx context.Context, db *gorm.DB, memoryID string, now time.Time) error {
	if db == nil {
		return errors.New("memory consolidation: nil database")
	}
	return db.WithContext(ctx).Model(&entity.MemoryConsolidation{}).
		Where("memory_id = ?", memoryID).
		Updates(map[string]any{
			"status":        entity.MemoryConsolidationPending,
			"owner_task_id": "",
			// A pass that finished its batch did not fail, even when it left
			// rows for the next one. Counting it would make a busy memory look
			// poisoned: a conversation split into eight merge groups retires
			// itself on the eighth pass. Only consecutive failures accumulate.
			"attempt_count": 0,
			"last_error":    "",
			"update_time":   now.UnixMilli(),
			"update_date":   now,
		}).Error
}

// MarkFailed records a failed pass. The durable task keeps the retry schedule;
// this row only tells the UI what the last error was.
func (d *MemoryConsolidationDAO) MarkFailed(ctx context.Context, db *gorm.DB, memoryID, lastError string, now time.Time) error {
	if db == nil {
		return errors.New("memory consolidation: nil database")
	}
	return db.WithContext(ctx).Model(&entity.MemoryConsolidation{}).
		Where("memory_id = ?", memoryID).
		Updates(map[string]any{
			"status":        entity.MemoryConsolidationFailed,
			"owner_task_id": "",
			"last_error":    lastError,
			"update_time":   now.UnixMilli(),
			"update_date":   now,
		}).Error
}

// MarkWaiting parks a pass that cannot run yet because extraction still owns
// part of the row set. The reconciler skips this status entirely; the last
// extraction of the memory promotes the row back to pending.
func (d *MemoryConsolidationDAO) MarkWaiting(ctx context.Context, db *gorm.DB, memoryID string, now time.Time) error {
	if db == nil {
		return errors.New("memory consolidation: nil database")
	}
	return db.WithContext(ctx).Model(&entity.MemoryConsolidation{}).
		Where("memory_id = ? AND status IN ?", memoryID, []entity.MemoryConsolidationStatus{
			entity.MemoryConsolidationPending,
			entity.MemoryConsolidationFailed,
			entity.MemoryConsolidationRunning,
		}).
		Updates(map[string]any{
			"status":        entity.MemoryConsolidationWaiting,
			"owner_task_id": "",
			"update_time":   now.UnixMilli(),
			"update_date":   now,
		}).Error
}

// MarkExhausted retires a row that has failed too often to be worth a timer.
// The error stays on the row so the reason is visible; a later extraction
// promotes it again with a fresh budget.
func (d *MemoryConsolidationDAO) MarkExhausted(ctx context.Context, db *gorm.DB, memoryID, lastError string, now time.Time) error {
	if db == nil {
		return errors.New("memory consolidation: nil database")
	}
	return db.WithContext(ctx).Model(&entity.MemoryConsolidation{}).
		Where("memory_id = ?", memoryID).
		Updates(map[string]any{
			"status":        entity.MemoryConsolidationExhausted,
			"owner_task_id": "",
			"last_error":    lastError,
			"update_time":   now.UnixMilli(),
			"update_date":   now,
		}).Error
}

// Promote moves a waiting or exhausted row back to pending with a fresh retry
// budget. It is the extraction's signal that the row set just changed, so a
// parked pass now has something new to fold.
func (d *MemoryConsolidationDAO) Promote(ctx context.Context, db *gorm.DB, memoryID string, now time.Time) (bool, error) {
	if db == nil {
		return false, errors.New("memory consolidation: nil database")
	}
	result := db.WithContext(ctx).Model(&entity.MemoryConsolidation{}).
		Where("memory_id = ? AND status IN ?", memoryID, []entity.MemoryConsolidationStatus{
			entity.MemoryConsolidationWaiting,
			entity.MemoryConsolidationExhausted,
			entity.MemoryConsolidationPending,
			entity.MemoryConsolidationFailed,
		}).
		Updates(map[string]any{
			"status":        entity.MemoryConsolidationPending,
			"owner_task_id": "",
			"attempt_count": 0,
			"last_error":    "",
			"update_time":   now.UnixMilli(),
			"update_date":   now,
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func memoryConsolidationTimePtr(value time.Time) *time.Time { return &value }

func memoryConsolidationMillisPtr(value int64) *int64 { return &value }
