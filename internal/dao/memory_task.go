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

var activeMemoryTaskStates = []entity.MemoryTaskState{
	entity.MemoryTaskStatePreparing,
	entity.MemoryTaskStatePending,
	entity.MemoryTaskStateExtracted,
	entity.MemoryTaskStateStored,
}

// MemoryTaskDAO persists durable memory extraction checkpoints and leases.
type MemoryTaskDAO struct{}

// NewMemoryTaskDAO creates a memory task DAO.
func NewMemoryTaskDAO() *MemoryTaskDAO { return &MemoryTaskDAO{} }

// CreateWithTask creates the UI task and its durable execution record in one
// transaction so workers never observe only one side of the pair.
func (d *MemoryTaskDAO) CreateWithTask(ctx context.Context, db *gorm.DB, task *entity.Task, memoryTask *entity.MemoryTask) error {
	if db == nil {
		return errors.New("memory task: nil database")
	}
	if task == nil || memoryTask == nil {
		return errors.New("memory task: task and execution record are required")
	}
	if task.ID == "" || memoryTask.TaskID == "" || task.ID != memoryTask.TaskID {
		return errors.New("memory task: task ids must be non-empty and equal")
	}

	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(task).Error; err != nil {
			return err
		}
		return tx.Create(memoryTask).Error
	})
}

// WithMemoryLock serializes scheduling and terminal transitions for one
// memory, including its first consolidation, when no state row exists yet.
// A missing memory can still have tasks whose terminal state must be saved.
func (d *MemoryTaskDAO) WithMemoryLock(ctx context.Context, db *gorm.DB, memoryID string, fn func(*gorm.DB, *entity.Memory) error) error {
	if db == nil || memoryID == "" {
		return errors.New("memory task: database and memory id are required")
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var memory entity.Memory
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "tenant_id", "memory_type").Where("id = ?", memoryID).Take(&memory).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fn(tx, nil)
		}
		if err != nil {
			return err
		}
		return fn(tx, &memory)
	})
}

// FindActiveByMemory prefers a previously attempted task when recovering legacy duplicates.
func (d *MemoryTaskDAO) FindActiveByMemory(ctx context.Context, db *gorm.DB, memoryID, kind string) (*entity.MemoryTask, error) {
	if db == nil {
		return nil, errors.New("memory task: nil database")
	}
	if memoryID == "" || kind == "" {
		return nil, errors.New("memory task: memory id and kind are required")
	}
	var task entity.MemoryTask
	err := db.WithContext(ctx).Select("task_id", "memory_id", "kind", "state", "attempt_count", "last_error", "next_retry_at").
		Where("memory_id = ? AND kind = ?", memoryID, kind).Scopes(runnableMemoryTasks).
		Order("attempt_count DESC, create_time ASC, task_id ASC").
		Take(&task).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &task, nil
}

// CountOutstanding includes source writes, extractions and consolidation
// passes, including tasks waiting for a worker or a retry.
func (d *MemoryTaskDAO) CountOutstanding(ctx context.Context, db *gorm.DB, memoryID string) (int64, error) {
	if db == nil {
		return 0, errors.New("memory task: nil database")
	}
	if memoryID == "" {
		return 0, errors.New("memory task: memory id is required")
	}
	var count int64
	err := db.WithContext(ctx).
		Model(&entity.MemoryTask{}).
		Where("memory_id = ?", memoryID).Scopes(runnableMemoryTasks).
		Count(&count).Error
	if err != nil {
		return 0, err
	}
	return count, nil
}

// HasCompletedSource reports whether any source of this kind completed,
// including sources later forgotten or disabled.
func (d *MemoryTaskDAO) HasCompletedSource(ctx context.Context, db *gorm.DB, memoryID, kind string) (bool, error) {
	if memoryID == "" || kind == "" {
		return false, errors.New("memory task: memory id and kind are required")
	}
	return memoryTaskExists(db.WithContext(ctx), "memory_id = ? AND kind = ? AND state = ? AND source_id > 0",
		memoryID, kind, entity.MemoryTaskStateCompleted)
}

// HasUnfinishedSourceTask reports whether a raw write or fact extraction for
// one source message is unfinished, including tasks waiting for a retry.
// Consolidation and terminal tasks do not count.
func (d *MemoryTaskDAO) HasUnfinishedSourceTask(ctx context.Context, db *gorm.DB, memoryID string, sourceID int64) (bool, error) {
	if memoryID == "" || sourceID <= 0 {
		return false, errors.New("memory task: memory id and positive source id are required")
	}
	return memoryTaskExists(db.WithContext(ctx),
		"memory_id = ? AND source_id = ? AND ((kind = ? AND state = ?) OR (kind = ? AND state IN ?))",
		memoryID, sourceID, entity.MemoryTaskKindRaw, entity.MemoryTaskStatePreparing,
		entity.MemoryTaskKindExtract, []entity.MemoryTaskState{entity.MemoryTaskStatePending, entity.MemoryTaskStateExtracted, entity.MemoryTaskStateStored})
}

func memoryTaskExists(db *gorm.DB, cond string, args ...any) (bool, error) {
	var marker int
	err := db.Model(&entity.MemoryTask{}).Select("1").Where(cond, args...).Take(&marker).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil, err
}

// ListByIDsForMemory fetches task identity, kind, source and state for matching task IDs.
func (d *MemoryTaskDAO) ListByIDsForMemory(ctx context.Context, db *gorm.DB, memoryID string, taskIDs []string) ([]entity.MemoryTask, error) {
	if db == nil {
		return nil, errors.New("memory task: nil database")
	}
	tasks := []entity.MemoryTask{}
	err := db.WithContext(ctx).Select("task_id", "memory_id", "kind", "source_id", "state").
		Where("memory_id = ? AND task_id IN ?", memoryID, taskIDs).Find(&tasks).Error
	return tasks, err
}

// GetByID returns one durable memory task.
func (d *MemoryTaskDAO) GetByID(ctx context.Context, db *gorm.DB, taskID string) (*entity.MemoryTask, error) {
	if db == nil {
		return nil, errors.New("memory task: nil database")
	}
	var task entity.MemoryTask
	if err := db.WithContext(ctx).Where("task_id = ?", taskID).First(&task).Error; err != nil {
		return nil, err
	}
	return &task, nil
}

// MemoryTaskClaim distinguishes a final recovery lease from a new attempt.
type MemoryTaskClaim struct {
	*entity.MemoryTask
	FinalizeOnly bool
}

// Claim acquires an expired or unowned due task and increments its attempt
// count. It returns the current row with acquired=false when the task is not
// due, is terminal, or already has a live lease.
func (d *MemoryTaskDAO) Claim(ctx context.Context, db *gorm.DB, taskID, owner string, now time.Time, leaseTTL time.Duration, maxAttempts int) (*MemoryTaskClaim, bool, error) {
	if db == nil {
		return nil, false, errors.New("memory task: nil database")
	}
	if taskID == "" || owner == "" {
		return nil, false, errors.New("memory task: task id and lease owner are required")
	}
	if leaseTTL <= 0 || maxAttempts <= 0 {
		return nil, false, errors.New("memory task: lease TTL and attempt limit must be positive")
	}

	var (
		task                   entity.MemoryTask
		acquired, finalizeOnly bool
	)
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.WithContext(ctx)
		if tx.Dialector.Name() != "sqlite" {
			query = query.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := query.Where("task_id = ?", taskID).First(&task).Error; err != nil {
			return err
		}
		if !isRunnableMemoryTaskState(task.Kind, task.State) ||
			(task.NextRetryAt != nil && task.NextRetryAt.After(now)) ||
			(task.LeaseExpiresAt != nil && task.LeaseExpiresAt.After(now)) {
			return nil
		}

		// A crash on the last attempt still needs a lease to commit the
		// checkpoint or failure. Never charge or execute another attempt.
		finalizeOnly = task.AttemptCount >= maxAttempts
		if !finalizeOnly {
			task.AttemptCount++
		}
		expiresAt := now.Add(leaseTTL)
		result := tx.WithContext(ctx).Model(&entity.MemoryTask{}).
			Where("task_id = ?", taskID).
			Updates(map[string]any{
				"attempt_count":    task.AttemptCount,
				"lease_owner":      owner,
				"lease_expires_at": expiresAt,
				"next_retry_at":    nil,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return nil
		}
		acquired = true
		return tx.WithContext(ctx).Where("task_id = ?", taskID).First(&task).Error
	})
	if err != nil {
		return nil, false, err
	}
	return &MemoryTaskClaim{MemoryTask: &task, FinalizeOnly: finalizeOnly}, acquired, nil
}

// RenewLease extends a lease that is still valid after acquiring its row
// lock. It cannot revive the previous worker after the lease expires.
func (d *MemoryTaskDAO) RenewLease(ctx context.Context, db *gorm.DB, taskID, owner string, clock func() time.Time, leaseTTL time.Duration) (time.Time, error) {
	if db == nil || taskID == "" || owner == "" || leaseTTL <= 0 {
		return time.Time{}, errors.New("memory task: database, task id, lease owner and positive TTL are required")
	}
	var expiry time.Time
	err := d.WithOwnedTask(ctx, db, taskID, owner, clock, func(tx *gorm.DB, _ *entity.MemoryTask) error {
		expiry = clock().Add(leaseTTL)
		return tx.Model(&entity.MemoryTask{}).Where("task_id = ?", taskID).Update("lease_expires_at", expiry).Error
	})
	if err != nil {
		return time.Time{}, err
	}
	return expiry, nil
}

// PersistExtraction advances a leased task and records the materialized
// result that later attempts can store without a second model call.
func (d *MemoryTaskDAO) PersistExtraction(ctx context.Context, db *gorm.DB, taskID, owner string, clock func() time.Time, extraction entity.JSONSlice) (bool, error) {
	return d.saveOwnedCheckpoint(ctx, db, taskID, owner, clock, entity.MemoryTaskStatePending, entity.MemoryTaskStateExtracted,
		map[string]any{"extraction": extraction, "last_error": ""})
}

// MarkStored advances a leased task after its extracted rows are stored.
func (d *MemoryTaskDAO) MarkStored(ctx context.Context, db *gorm.DB, taskID, owner string, clock func() time.Time) (bool, error) {
	return d.saveOwnedCheckpoint(ctx, db, taskID, owner, clock, entity.MemoryTaskStateExtracted, entity.MemoryTaskStateStored, map[string]any{"last_error": ""})
}

func (d *MemoryTaskDAO) saveOwnedCheckpoint(ctx context.Context, db *gorm.DB, taskID, owner string, clock func() time.Time,
	from, to entity.MemoryTaskState, updates map[string]any) (bool, error) {
	var updated bool
	err := d.WithOwnedTask(ctx, db, taskID, owner, clock, func(tx *gorm.DB, _ *entity.MemoryTask) error {
		var err error
		updated, err = d.transition(ctx, tx, taskID, owner, clock(), from, to, updates)
		return err
	})
	if errors.Is(err, ErrMemoryTaskLeaseLost) {
		return false, nil
	}
	return updated && err == nil, err
}

// ScheduleRetry records the next execution time and releases the current
// lease. The task remains at its last durable checkpoint.
func (d *MemoryTaskDAO) ScheduleRetry(ctx context.Context, db *gorm.DB, taskID, owner string, now, nextRetryAt time.Time, lastError string) (bool, error) {
	if db == nil {
		return false, errors.New("memory task: nil database")
	}
	if taskID == "" || owner == "" {
		return false, errors.New("memory task: task id and lease owner are required")
	}
	result := db.WithContext(ctx).Model(&entity.MemoryTask{}).
		Where("task_id = ? AND state IN ? AND lease_owner = ? AND lease_expires_at > ?", taskID, activeMemoryTaskStates, owner, now).
		Updates(map[string]any{
			"next_retry_at":    nextRetryAt,
			"lease_owner":      "",
			"lease_expires_at": nil,
			"last_error":       lastError,
		})
	return result.RowsAffected == 1, result.Error
}

// MarkFailed records a terminal failure and projects it onto the generic task
// row when that row still exists.
func (d *MemoryTaskDAO) MarkFailed(ctx context.Context, db *gorm.DB, taskID, owner, progressMsg string, now time.Time) (bool, error) {
	if db == nil {
		return false, errors.New("memory task: nil database")
	}
	if taskID == "" || owner == "" {
		return false, errors.New("memory task: task id and lease owner are required")
	}
	var updated bool
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.WithContext(ctx).Model(&entity.MemoryTask{}).
			Where("task_id = ? AND state IN ? AND lease_owner = ? AND lease_expires_at > ?", taskID, activeMemoryTaskStates, owner, now).
			Updates(map[string]any{
				"state":            entity.MemoryTaskStateFailed,
				"next_retry_at":    nil,
				"lease_owner":      "",
				"lease_expires_at": nil,
				"last_error":       progressMsg,
			})
		if result.Error != nil || result.RowsAffected != 1 {
			return result.Error
		}
		updated = true
		return tx.WithContext(ctx).Model(&entity.Task{}).Where("id = ?", taskID).Updates(map[string]any{
			"progress":     -1,
			"progress_msg": progressMsg,
		}).Error
	})
	if err != nil {
		return false, err
	}
	return updated, nil
}

// ErrMemoryTaskLeaseLost means that an update cannot be committed by this worker.
var ErrMemoryTaskLeaseLost = errors.New("memory task lease is no longer owned by this worker")

// WithOwnedTask checks expiration after taking the row lock and again before
// commit. A timestamp bound before waiting on a lock can already be stale.
func (d *MemoryTaskDAO) WithOwnedTask(ctx context.Context, db *gorm.DB, taskID, owner string, clock func() time.Time, apply func(*gorm.DB, *entity.MemoryTask) error) error {
	if db == nil || taskID == "" || owner == "" {
		return errors.New("memory task: database, task id and lease owner are required")
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var task entity.MemoryTask
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("task_id", "memory_id", "kind", "state", "input", "lease_expires_at", "attempt_count", "last_error").
			Where("task_id = ? AND state IN ? AND lease_owner = ?", taskID, activeMemoryTaskStates, owner).Take(&task).Error
		if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && (task.LeaseExpiresAt == nil || !task.LeaseExpiresAt.After(clock()))) {
			return ErrMemoryTaskLeaseLost
		}
		if err != nil {
			return err
		}
		if err := apply(tx, &task); err != nil {
			return err
		}
		if !task.LeaseExpiresAt.After(clock()) {
			return ErrMemoryTaskLeaseLost
		}
		return nil
	})
}

// UpdateProgress fences intermediate UI updates against takeover and completion.
func (d *MemoryTaskDAO) UpdateProgress(ctx context.Context, db *gorm.DB, taskID, owner string, clock func() time.Time, progress float64, msg string) error {
	return d.WithOwnedTask(ctx, db, taskID, owner, clock, func(tx *gorm.DB, _ *entity.MemoryTask) error {
		return tx.Model(&entity.Task{}).Where("id = ?", taskID).Updates(map[string]any{"progress": progress, "progress_msg": msg}).Error
	})
}

// SetConsolidationInput records scheduling or recovery data under the memory row lock.
func (d *MemoryTaskDAO) SetConsolidationInput(ctx context.Context, db *gorm.DB, taskID, key string, value any) error {
	var task entity.MemoryTask
	if err := db.WithContext(ctx).Select("task_id", "input").Where("task_id = ?", taskID).Take(&task).Error; err != nil {
		return err
	}
	if task.Input == nil {
		task.Input = entity.JSONMap{}
	}
	task.Input[key] = value
	return db.WithContext(ctx).Model(&entity.MemoryTask{}).Where("task_id = ? AND state = ?", taskID, entity.MemoryTaskStatePending).
		Update("input", task.Input).Error
}

// Complete atomically advances a leased task and its UI projection. Raw tasks
// finish from preparing and retain only their request_hash; extraction has an
// intermediate stored checkpoint; consolidation finishes from pending.
func (d *MemoryTaskDAO) Complete(ctx context.Context, db *gorm.DB, task *entity.MemoryTask, owner, progressMsg string, now time.Time) (bool, error) {
	if db == nil || task == nil || task.TaskID == "" || owner == "" {
		return false, errors.New("memory task: database, task and lease owner are required")
	}
	from := entity.MemoryTaskStateStored
	updates := map[string]any{
		"next_retry_at": nil, "lease_owner": "", "lease_expires_at": nil, "last_error": "",
	}
	switch task.Kind {
	case entity.MemoryTaskKindConsolidate:
		from = entity.MemoryTaskStatePending
	case entity.MemoryTaskKindRaw:
		from = entity.MemoryTaskStatePreparing
		updates["input"] = entity.JSONMap{"request_hash": task.Input["request_hash"]}
	case entity.MemoryTaskKindExtract:
	default:
		return false, errors.New("memory task: unknown kind " + task.Kind)
	}
	var completed bool
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		updated, err := d.transition(ctx, tx, task.TaskID, owner, now, from, entity.MemoryTaskStateCompleted, updates)
		if err != nil || !updated {
			return err
		}
		completed = true
		return tx.Model(&entity.Task{}).Where("id = ?", task.TaskID).Updates(map[string]any{
			"progress": 1.0, "progress_msg": progressMsg,
		}).Error
	})
	return completed && err == nil, err
}

// Only raw writes prepare sources. Count and schedule the same task states.
func runnableMemoryTasks(db *gorm.DB) *gorm.DB {
	return db.Where("(kind = ? AND state = ?) OR (kind = ? AND state IN ?) OR (kind = ? AND state = ?)",
		entity.MemoryTaskKindRaw, entity.MemoryTaskStatePreparing,
		entity.MemoryTaskKindExtract, []entity.MemoryTaskState{
			entity.MemoryTaskStatePending, entity.MemoryTaskStateExtracted, entity.MemoryTaskStateStored,
		},
		entity.MemoryTaskKindConsolidate, entity.MemoryTaskStatePending)
}

// ListDue scans runnable tasks across all three kinds.
func (d *MemoryTaskDAO) ListDue(ctx context.Context, db *gorm.DB, now time.Time, limit int) ([]*entity.MemoryTask, error) {
	if db == nil {
		return nil, errors.New("memory task: nil database")
	}
	if limit <= 0 {
		return nil, errors.New("memory task: positive list limit is required")
	}

	var tasks []*entity.MemoryTask
	err := db.WithContext(ctx).Select("task_id", "memory_id", "kind", "state", "source_id").
		Scopes(runnableMemoryTasks).
		Where("next_retry_at IS NULL OR next_retry_at <= ?", now).
		Where("lease_expires_at IS NULL OR lease_expires_at <= ?", now).
		Order("next_retry_at ASC, create_time ASC, task_id ASC").
		Limit(limit).
		Find(&tasks).Error
	return tasks, err
}

// transition applies a lease-guarded checkpoint change.
func (d *MemoryTaskDAO) transition(ctx context.Context, db *gorm.DB, taskID, owner string, now time.Time, from, to entity.MemoryTaskState, updates map[string]any) (bool, error) {
	if db == nil {
		return false, errors.New("memory task: nil database")
	}
	if taskID == "" || owner == "" {
		return false, errors.New("memory task: task id and lease owner are required")
	}
	updates["state"] = to
	result := db.WithContext(ctx).Model(&entity.MemoryTask{}).
		Where("task_id = ? AND state = ? AND lease_owner = ? AND lease_expires_at > ?", taskID, from, owner, now).
		Updates(updates)
	return result.RowsAffected == 1, result.Error
}

// DeleteByMemoryID removes all durable execution rows for a memory.
func (d *MemoryTaskDAO) DeleteByMemoryID(ctx context.Context, db *gorm.DB, memoryID string) error {
	if db == nil {
		return errors.New("memory task: nil database")
	}
	if strings.TrimSpace(memoryID) == "" {
		return nil
	}
	return db.WithContext(ctx).Where("memory_id = ?", memoryID).Delete(&entity.MemoryTask{}).Error
}

// isRunnableMemoryTaskState reports whether a task of this kind can be claimed
// in this state. Raw tasks prepare once; extraction resumes from checkpoints;
// consolidation has no intermediate state.
func isRunnableMemoryTaskState(kind string, state entity.MemoryTaskState) bool {
	switch kind {
	case entity.MemoryTaskKindRaw:
		return state == entity.MemoryTaskStatePreparing
	case entity.MemoryTaskKindExtract:
		return state == entity.MemoryTaskStatePending ||
			state == entity.MemoryTaskStateExtracted ||
			state == entity.MemoryTaskStateStored
	case entity.MemoryTaskKindConsolidate:
		return state == entity.MemoryTaskStatePending
	default:
		return false
	}
}
