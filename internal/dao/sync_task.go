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
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"sort"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// TaskTypeSync is the SYNC task type stored in sync_logs.
	TaskTypeSync = "sync"
	// TaskTypePrune is the PRUNE task type stored in sync_logs.
	TaskTypePrune = "prune"
	// SyncStatusSchedule is the scheduled TaskStatus value for sync_logs.
	SyncStatusSchedule = "5"
	// SyncStatusRunning is the running TaskStatus value for sync_logs.
	SyncStatusRunning = "1"
	// SyncStatusCancel is the cancelled TaskStatus value for sync_logs.
	SyncStatusCancel = "2"
	// SyncStatusDone is the completed TaskStatus value for sync_logs.
	SyncStatusDone = "3"
	// SyncStatusFail is the failed TaskStatus value for sync_logs.
	SyncStatusFail = "4"
)

// SyncTask represents a sync task row backed by sync_logs.
type SyncTask struct {
	entity.SyncLogs `gorm:"embedded"`
}

// TableName returns the database table name for SyncTask.
func (SyncTask) TableName() string {
	return "sync_logs"
}

// SyncTaskContext contains every database row required to execute one task.
type SyncTaskContext struct {
	Task          entity.SyncLogs
	Connector     entity.Connector
	Connector2Kb  entity.Connector2Kb
	Knowledgebase entity.Knowledgebase
}

// SyncTaskDAO reads and updates sync_logs tasks.
type SyncTaskDAO struct {
	db *gorm.DB
}

// NewSyncTaskDAO creates a syncer task DAO.
func NewSyncTaskDAO(db *gorm.DB) *SyncTaskDAO {
	if db == nil {
		db = GetDB()
	}
	return &SyncTaskDAO{db: db}
}

// DB returns the DAO database handle.
func (d *SyncTaskDAO) DB() *gorm.DB {
	return d.db
}

// LastPollScope returns the selection covered by the most recent successful sync.
func (d *SyncTaskDAO) LastPollScope(ctx context.Context, connectorID, kbID string) (string, error) {
	var last entity.SyncLogs
	err := d.db.WithContext(ctx).Select("poll_scope").Where("connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?", connectorID, kbID, TaskTypeSync, SyncStatusDone).Order("update_time DESC").Take(&last).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	return last.PollScope, err
}

// ListDatasetSyncTasks returns running sync tasks and the latest non-scheduled
// sync task for each connector still linked to the dataset. Newest rows come first.
func (d *SyncTaskDAO) ListDatasetSyncTasks(ctx context.Context, datasetID string) ([]entity.SyncLogs, error) {
	var tasks []entity.SyncLogs
	err := d.db.WithContext(ctx).Raw(`
		SELECT id, connector_id, kb_id, status, new_docs_indexed, error_count, error_class, update_time
		FROM (
			SELECT sync_logs.id, sync_logs.connector_id, sync_logs.kb_id, sync_logs.status,
				sync_logs.new_docs_indexed, sync_logs.error_count, sync_logs.error_class, sync_logs.update_time,
				ROW_NUMBER() OVER (
					PARTITION BY sync_logs.connector_id
					ORDER BY COALESCE(sync_logs.update_time, 0) DESC, sync_logs.id DESC
				) AS row_num
			FROM sync_logs
			WHERE sync_logs.kb_id = ? AND sync_logs.task_type = ? AND sync_logs.status <> ?
				AND EXISTS (
					SELECT 1 FROM connector2kb
					WHERE connector2kb.connector_id = sync_logs.connector_id
						AND connector2kb.kb_id = sync_logs.kb_id
				)
		) AS ranked
		WHERE status = ? OR row_num = 1
		ORDER BY COALESCE(update_time, 0) DESC, id DESC`,
		datasetID, TaskTypeSync, SyncStatusSchedule, SyncStatusRunning).
		Scan(&tasks).Error
	return tasks, err
}

type dueSyncTaskRow struct {
	entity.SyncLogs
	ConnectorRefreshFreq int64          `gorm:"column:connector_refresh_freq"`
	ConnectorPruneFreq   int64          `gorm:"column:connector_prune_freq"`
	ConnectorConfig      entity.JSONMap `gorm:"column:connector_config"`
	ConnectorSource      string         `gorm:"column:connector_source"`
}

// ScheduledSyncTask contains one scheduled task and its connector scheduling settings.
type ScheduledSyncTask struct {
	entity.SyncLogs
	ConnectorRefreshFreq int64
	ConnectorPruneFreq   int64
	ConnectorConfig      entity.JSONMap
	ConnectorSource      string
}

// ScheduledSyncTaskCursor identifies the last row from a scheduled task page.
type ScheduledSyncTaskCursor struct {
	UpdateTime int64
	ID         string
}

// Cursor returns the keyset cursor for the task.
func (t ScheduledSyncTask) Cursor() ScheduledSyncTaskCursor {
	updateTime := int64(0)
	if t.UpdateTime != nil {
		updateTime = *t.UpdateTime
	}
	return ScheduledSyncTaskCursor{UpdateTime: updateTime, ID: t.ID}
}

// scheduledTasksQuery builds the shared eligibility query for scheduled tasks.
// The connector status is deliberately not required to be SCHEDULE: a sibling
// task of the same connector can claim and mark the connector RUNNING before a
// handoff lookup or startup scan reaches this scheduled row. Only a paused
// (CANCEL) connector, a removed binding, or a removed dataset makes the row
// ineligible.
func (d *SyncTaskDAO) scheduledTasksQuery(ctx context.Context) *gorm.DB {
	return d.db.WithContext(ctx).
		Model(&entity.SyncLogs{}).
		Select("sync_logs.*, connector.refresh_freq AS connector_refresh_freq, connector.prune_freq AS connector_prune_freq, connector.config AS connector_config, connector.source AS connector_source").
		Joins("JOIN connector ON sync_logs.connector_id = connector.id").
		Joins("JOIN connector2kb ON sync_logs.connector_id = connector2kb.connector_id AND sync_logs.kb_id = connector2kb.kb_id").
		Joins("JOIN knowledgebase ON sync_logs.kb_id = knowledgebase.id").
		Where("sync_logs.status = ? AND connector.status <> ? AND sync_logs.task_type IN ?", SyncStatusSchedule, SyncStatusCancel, []string{TaskTypeSync, TaskTypePrune})
}

// ListScheduledTasks returns one page of scheduled tasks with connector scheduling settings.
func (d *SyncTaskDAO) ListScheduledTasks(ctx context.Context, limit int, cursor *ScheduledSyncTaskCursor) ([]ScheduledSyncTask, error) {
	var rows []dueSyncTaskRow
	query := d.scheduledTasksQuery(ctx)
	if cursor != nil {
		query = query.Where("COALESCE(sync_logs.update_time, 0) < ? OR (COALESCE(sync_logs.update_time, 0) = ? AND sync_logs.id < ?)", cursor.UpdateTime, cursor.UpdateTime, cursor.ID)
	}
	if err := query.
		Order("COALESCE(sync_logs.update_time, 0) DESC, sync_logs.id DESC").
		Limit(limit).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	tasks := make([]ScheduledSyncTask, 0, len(rows))
	for _, row := range rows {
		tasks = append(tasks, ScheduledSyncTask{
			SyncLogs:             row.SyncLogs,
			ConnectorRefreshFreq: row.ConnectorRefreshFreq,
			ConnectorPruneFreq:   row.ConnectorPruneFreq,
			ConnectorConfig:      row.ConnectorConfig,
			ConnectorSource:      row.ConnectorSource,
		})
	}
	return tasks, nil
}

// GetScheduledTask returns one scheduled task with connector scheduling settings.
func (d *SyncTaskDAO) GetScheduledTask(ctx context.Context, taskID string) (ScheduledSyncTask, error) {
	var row dueSyncTaskRow
	if err := d.scheduledTasksQuery(ctx).
		Where("sync_logs.id = ?", taskID).
		First(&row).Error; err != nil {
		return ScheduledSyncTask{}, err
	}
	return ScheduledSyncTask{
		SyncLogs:             row.SyncLogs,
		ConnectorRefreshFreq: row.ConnectorRefreshFreq,
		ConnectorPruneFreq:   row.ConnectorPruneFreq,
		ConnectorConfig:      row.ConnectorConfig,
		ConnectorSource:      row.ConnectorSource,
	}, nil
}

// lockSyncTaskRowForWrite acquires the SQLite database write lock before any
// SELECT in the transaction. SQLite ignores clause.Locking and does not honor
// busy_timeout on SHARED-to-RESERVED upgrade conflicts (immediate SQLITE_BUSY
// or SQLITE_BUSY_SNAPSHOT 517); leading with a write lets contenders wait on
// busy_timeout instead.
func lockSyncTaskRowForWrite(tx *gorm.DB, taskID string) error {
	if tx.Dialector.Name() != "sqlite" {
		return nil
	}
	return tx.Exec("UPDATE sync_logs SET id = id WHERE id = ?", taskID).Error
}

// ClaimTask conditionally marks a scheduled task as running.
func (d *SyncTaskDAO) ClaimTask(ctx context.Context, taskID string, now time.Time) (bool, error) {
	var claimed bool
	err := RetryWrite(ctx, func() error {
		claimed = false
		return d.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := lockSyncTaskRowForWrite(tx, taskID); err != nil {
				return err
			}
			var task entity.SyncLogs
			query := tx.WithContext(ctx)
			if tx.Dialector.Name() != "sqlite" {
				query = query.Clauses(clause.Locking{Strength: "UPDATE"})
			}
			if err := query.Where("id = ?", taskID).First(&task).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil
				}
				return err
			}
			if task.Status != SyncStatusSchedule {
				return nil
			}

			var mapping entity.Connector2Kb
			lockQuery := tx.WithContext(ctx)
			if tx.Dialector.Name() != "sqlite" {
				lockQuery = lockQuery.Clauses(clause.Locking{Strength: "UPDATE"})
			}
			if err := lockQuery.
				Where("connector_id = ? AND kb_id = ?", task.ConnectorID, task.KbID).
				First(&mapping).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}

			var running int64
			if err := tx.WithContext(ctx).Model(&entity.SyncLogs{}).
				Where("id <> ? AND connector_id = ? AND kb_id = ? AND status = ? AND task_type IN ?", taskID, task.ConnectorID, task.KbID, SyncStatusRunning, []string{TaskTypeSync, TaskTypePrune}).
				Count(&running).Error; err != nil {
				return err
			}
			if running > 0 {
				return nil
			}

			result := tx.Model(&entity.SyncLogs{}).
				Where("id = ? AND status = ?", taskID, SyncStatusSchedule).
				Updates(map[string]any{"status": SyncStatusRunning, "time_started": now})
			if result.Error != nil {
				return result.Error
			}
			claimed = result.RowsAffected == 1
			return nil
		})
	})
	return claimed, err
}

// GetTaskContext loads a task with connector, mapping, and knowledgebase rows.
func (d *SyncTaskDAO) GetTaskContext(ctx context.Context, taskID string) (SyncTaskContext, error) {
	var task entity.SyncLogs
	if err := d.db.WithContext(ctx).Where("id = ?", taskID).First(&task).Error; err != nil {
		return SyncTaskContext{}, err
	}
	// get connector
	var connector entity.Connector
	if err := d.db.WithContext(ctx).Where("id = ?", task.ConnectorID).First(&connector).Error; err != nil {
		return SyncTaskContext{}, err
	}
	// get relation
	var connector2Kb entity.Connector2Kb
	if err := d.db.WithContext(ctx).Where("connector_id = ? AND kb_id = ?", task.ConnectorID, task.KbID).First(&connector2Kb).Error; err != nil {
		return SyncTaskContext{}, err
	}
	// get KB
	var kb entity.Knowledgebase
	if err := d.db.WithContext(ctx).Where("id = ?", task.KbID).First(&kb).Error; err != nil {
		return SyncTaskContext{}, err
	}

	return SyncTaskContext{Task: task, Connector: connector, Connector2Kb: connector2Kb, Knowledgebase: kb}, nil
}

// IsTaskCanceled reports whether a sync_logs task has been canceled.
func (d *SyncTaskDAO) IsTaskCanceled(ctx context.Context, taskID string) (bool, error) {
	var task entity.SyncLogs
	if err := d.db.WithContext(ctx).Select("status").Where("id = ?", taskID).First(&task).Error; err != nil {
		return false, err
	}
	return task.Status == SyncStatusCancel, nil
}

// GetTaskStatus returns the current status of a sync task. found is false when
// the task no longer exists, allowing consumers to acknowledge stale messages.
func (d *SyncTaskDAO) GetTaskStatus(ctx context.Context, taskID string) (status string, found bool, err error) {
	var task entity.SyncLogs
	err = d.db.WithContext(ctx).Select("status").Where("id = ?", taskID).Take(&task).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return task.Status, true, nil
}

// MarkConnectorRunning marks a connector running unless it is disabled. A
// claim commits before this mirror runs; without the guard a disable that
// lands in between would be overwritten with RUNNING and the connector would
// silently re-enable.
func (d *SyncTaskDAO) MarkConnectorRunning(ctx context.Context, connectorID string) error {
	return d.db.WithContext(ctx).Model(&entity.Connector{}).
		Where("id = ? AND status <> ?", connectorID, SyncStatusCancel).
		Update("status", SyncStatusRunning).Error
}

// RescheduleClaimed puts a claimed task back into schedule state. When
// startedAt is non-nil, only the worker that owns that exact claim may restore
// it, so a delayed retry cannot overwrite a newer claim.
func (d *SyncTaskDAO) RescheduleClaimed(ctx context.Context, taskID string, startedAt *time.Time) (bool, error) {
	var restored bool
	err := RetryWrite(ctx, func() error {
		restored = false
		return d.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := lockSyncTaskRowForWrite(tx, taskID); err != nil {
				return err
			}
			var task entity.SyncLogs
			query := tx.WithContext(ctx).Where("id = ? AND status = ?", taskID, SyncStatusRunning)
			if startedAt != nil {
				query = query.Where("time_started = ?", *startedAt)
			}
			if err := query.First(&task).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil
				}
				return err
			}
			update := tx.Model(&entity.SyncLogs{}).Where("id = ? AND status = ?", taskID, SyncStatusRunning)
			if startedAt != nil {
				update = update.Where("time_started = ?", *startedAt)
			}
			result := update.Update("status", SyncStatusSchedule)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return nil
			}
			// Restoring the task makes it discoverable only if the connector is not
			// left in a terminal state. Only an explicit disable (CANCEL) may block
			// the mirror; FAIL and DONE were settled before this row was rescheduled.
			if err := tx.Model(&entity.Connector{}).Where("id = ? AND status <> ?", task.ConnectorID, SyncStatusCancel).Update("status", SyncStatusSchedule).Error; err != nil {
				return err
			}
			restored = true
			return nil
		})
	})
	return restored, err
}

// FailTask marks a RUNNING task failed without advancing its poll waterline.
// The connector is resolved from the task row and its status mirror settles
// by pending work. Terminal or rescheduled tasks are left untouched: a late
// failure from an old claim must not rewrite a settled or re-claimed run.
func (d *SyncTaskDAO) FailTask(ctx context.Context, taskID, message string, errorCount int64) error {
	return RetryWrite(ctx, func() error {
		return d.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := lockSyncTaskRowForWrite(tx, taskID); err != nil {
				return err
			}
			var task entity.SyncLogs
			query := tx.WithContext(ctx)
			if tx.Dialector.Name() != "sqlite" {
				query = query.Clauses(clause.Locking{Strength: "UPDATE"})
			}
			if err := query.Where("id = ?", taskID).First(&task).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil
				}
				return err
			}
			if task.Status != SyncStatusRunning {
				return nil
			}
			result := tx.Model(&entity.SyncLogs{}).Where("id = ? AND status = ?", taskID, SyncStatusRunning).Updates(map[string]any{
				"status":      SyncStatusFail,
				"error_msg":   message,
				"error_count": errorCount,
			})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return nil
			}
			return settleConnectorStatus(ctx, tx, task.ConnectorID, SyncStatusFail)
		})
	})
}

// settleConnectorStatus mirrors a terminal task status onto the connector,
// keeping the connector SCHEDULE while any scheduled or running sync/prune task
// remains so the scheduler scan can still discover pending work. Running
// siblings count as pending: they may reschedule themselves, and a terminal
// status here would leave that rescheduled row undiscoverable.
//
// The connector row is locked before the count. Every path that creates or
// restores pending work updates the connector under that lock, so a sibling
// committed between the count and the status write cannot be overwritten with
// a terminal status.
func settleConnectorStatus(ctx context.Context, tx *gorm.DB, connectorID, terminalStatus string) error {
	if connectorID == "" {
		return nil
	}
	// Lock the connector row before the pending count so concurrent
	// settlements of sibling tasks serialize. A count cannot see another
	// transaction's uncommitted terminal update, so without the lock two
	// settlements could both observe the sibling as RUNNING and both write
	// SCHEDULE even though no pending work remains.
	lock := tx.WithContext(ctx)
	if tx.Dialector.Name() != "sqlite" {
		lock = lock.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var connector entity.Connector
	if err := lock.Select("id").Where("id = ?", connectorID).Take(&connector).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	var pending int64
	if err := tx.WithContext(ctx).Model(&entity.SyncLogs{}).
		Where("connector_id = ? AND status IN ? AND task_type IN ?", connectorID, []string{SyncStatusSchedule, SyncStatusRunning}, []string{TaskTypeSync, TaskTypePrune}).
		Count(&pending).Error; err != nil {
		return err
	}
	status := terminalStatus
	if pending > 0 {
		status = SyncStatusSchedule
	}
	return tx.WithContext(ctx).Model(&entity.Connector{}).Where("id = ?", connectorID).Update("status", status).Error
}

// HandleTransientFailure retries a running task until maxRetries for its error
// class is reached. errorClass identifies the current failure class; the
// class-scoped retry counter resets whenever the class changes, so failures of
// one class never consume another class's retry budget. ErrorCount is kept as
// the total failure count for diagnostics.
//
// When the budget is exhausted the failed round stays FAIL in the sync history.
// For a periodic binding that is still enabled, the next round is created in
// the same transaction from the failed round's own window, and its ID is
// returned so the worker can hand it to the scheduler.
func (d *SyncTaskDAO) HandleTransientFailure(ctx context.Context, taskID, connectorID, message, errorClass string, maxRetries int64) (int64, bool, string, error) {
	var attempts int64
	var failed bool
	var nextTaskID string
	err := RetryWrite(ctx, func() error {
		attempts = 0
		failed = false
		nextTaskID = ""
		return d.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := lockSyncTaskRowForWrite(tx, taskID); err != nil {
				return err
			}
			var task entity.SyncLogs
			query := tx.WithContext(ctx)
			if tx.Dialector.Name() != "sqlite" {
				query = query.Clauses(clause.Locking{Strength: "UPDATE"})
			}
			if err := query.Where("id = ? AND status = ?", taskID, SyncStatusRunning).First(&task).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil
				}
				return err
			}

			attempts = task.RetryCount + 1
			if task.ErrorClass != errorClass {
				// A different failure class starts a fresh retry budget.
				attempts = 1
			}
			status := SyncStatusSchedule
			connectorStatus := SyncStatusSchedule
			errorMsg := message
			if attempts >= maxRetries {
				failed = true
				status = SyncStatusFail
				connectorStatus = SyncStatusFail
				errorMsg = fmt.Sprintf("sync task failed after %d retries, last error: %s", attempts-1, message)
			}

			if err := tx.Model(&entity.SyncLogs{}).
				Where("id = ? AND status = ?", taskID, SyncStatusRunning).
				Updates(map[string]any{
					"status":      status,
					"error_msg":   errorMsg,
					"error_count": task.ErrorCount + 1,
					"retry_count": attempts,
					"error_class": errorClass,
				}).Error; err != nil {
				return err
			}

			// A paused connector is latched CANCEL; settling or chaining a round
			// must not lift that latch, so read it before settlement.
			paused := false
			if failed {
				lock := tx.WithContext(ctx)
				if tx.Dialector.Name() != "sqlite" {
					lock = lock.Clauses(clause.Locking{Strength: "UPDATE"})
				}
				var connector entity.Connector
				if err := lock.Select("status").Where("id = ?", task.ConnectorID).
					Take(&connector).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				paused = connector.Status == SyncStatusCancel
			}
			if !paused {
				if err := settleConnectorStatus(ctx, tx, connectorID, connectorStatus); err != nil {
					return err
				}
			}
			if !failed || paused {
				return nil
			}
			var err error
			nextTaskID, err = scheduleNextPeriodicRoundAfterFailure(ctx, tx, task)
			return err
		})
	})
	return attempts, failed, nextTaskID, err
}

// scheduleNextPeriodicRoundAfterFailure creates the next scheduled round for a
// periodic sync/prune binding whose round just exhausted its retries, so a
// temporary source outage does not stop periodic sync for good.
//
// The next round reuses the failed round's window (from_beginning and
// poll_range_start): partial ingestion in the failed round must not skip
// source records that were never committed. It returns "" when the binding is
// not periodic, is paused (connector CANCEL), or was removed.
func scheduleNextPeriodicRoundAfterFailure(ctx context.Context, tx *gorm.DB, task entity.SyncLogs) (string, error) {
	var connector entity.Connector
	lock := tx.WithContext(ctx)
	if tx.Dialector.Name() != "sqlite" {
		lock = lock.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := lock.Select("id", "status", "source", "config", "refresh_freq", "prune_freq").
		Where("id = ?", task.ConnectorID).Take(&connector).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	if connector.Status == SyncStatusCancel {
		return "", nil
	}
	switch task.TaskType {
	case TaskTypeSync:
		if connector.RefreshFreq <= 0 {
			return "", nil
		}
	case TaskTypePrune:
		if connector.PruneFreq <= 0 || !SyncDeletedFilesEnabled(connector.Source, connector.Config) {
			return "", nil
		}
	default:
		return "", nil
	}

	var binding entity.Connector2Kb
	if err := tx.WithContext(ctx).Select("id").
		Where("connector_id = ? AND kb_id = ?", task.ConnectorID, task.KbID).
		Take(&binding).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	var knowledgebase entity.Knowledgebase
	if err := tx.WithContext(ctx).Select("id").Where("id = ?", task.KbID).
		Take(&knowledgebase).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}

	var pollRangeStart *time.Time
	if task.PollRangeStart != nil {
		start := task.PollRangeStart.Time()
		pollRangeStart = &start
	}
	fromBeginning := task.FromBeginning != nil && strings.TrimSpace(*task.FromBeginning) == "1"
	nextTaskID, err := createScheduledTask(ctx, tx, task.ConnectorID, task.KbID, task.TaskType, fromBeginning, pollRangeStart, task.PollScope, task.FetchRetrySet, task.TotalDocsIndexed, true)
	if err != nil {
		return "", err
	}
	return nextTaskID, nil
}

// CompleteSyncTask marks SYNC done and creates the next schedule task. The
// fetch retry set rides on the next task row inside the same transaction, so a
// crash can never advance the watermark past a failure without keeping its
// retry obligation.
func (d *SyncTaskDAO) CompleteSyncTask(ctx context.Context, taskContext SyncTaskContext, pollRangeEnd time.Time, fetchRetrySet string, processedSources map[string]struct{}, newDocs, totalDocs, errorCount int64, errorMsg string) (string, error) {
	var nextTaskID string
	err := RetryWrite(ctx, func() error {
		nextTaskID = ""
		return d.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := lockSyncTaskRowForWrite(tx, taskContext.Task.ID); err != nil {
				return err
			}
			// A sibling scheduled row may carry retries another scan failed to
			// fetch. Lock it before touching the completing row so the merge sees
			// the current obligation, and reuse the same lock order as
			// createScheduledTask (scheduled row, then connector/KB mapping).
			var pending entity.SyncLogs
			pendingQuery := tx.WithContext(ctx)
			if tx.Dialector.Name() != "sqlite" {
				pendingQuery = pendingQuery.Clauses(clause.Locking{Strength: "UPDATE"})
			}
			pendingErr := pendingQuery.
				Where("connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?", taskContext.Connector.ID, taskContext.Knowledgebase.ID, TaskTypeSync, SyncStatusSchedule).
				Order("update_time DESC").
				First(&pending).Error
			if pendingErr != nil && !errors.Is(pendingErr, gorm.ErrRecordNotFound) {
				return pendingErr
			}
			pendingRetrySet := ""
			if pendingErr == nil {
				pendingRetrySet = pending.FetchRetrySet
			}
			mergedRetrySet, err := mergePendingFetchRetrySet(pendingRetrySet, fetchRetrySet, processedSources)
			if err != nil {
				return err
			}

			result := tx.Model(&entity.SyncLogs{}).Where("id = ? AND status = ?", taskContext.Task.ID, SyncStatusRunning).Updates(map[string]any{
				"status":             SyncStatusDone,
				"poll_range_end":     entity.FlexibleTime(pollRangeEnd),
				"poll_scope":         taskContext.Task.PollScope,
				"new_docs_indexed":   newDocs,
				"total_docs_indexed": totalDocs,
				"error_msg":          errorMsg,
				"error_count":        errorCount,
				// The completing row keeps the merged retry set as well: a
				// reschedule cancels the next scheduled row and builds a
				// replacement from this row's watermark, so the obligation has to
				// travel with it.
				"fetch_retry_set": mergedRetrySet,
			})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return nil
			}
			if err := settleConnectorStatus(ctx, tx, taskContext.Connector.ID, SyncStatusDone); err != nil {
				return err
			}

			nextTaskID, err = createScheduledTask(ctx, tx, taskContext.Connector.ID, taskContext.Knowledgebase.ID, TaskTypeSync, false, &pollRangeEnd, taskContext.Task.PollScope, mergedRetrySet, taskContext.Task.TotalDocsIndexed+totalDocs, false)
			return err
		})
	})
	return nextTaskID, err
}

// mergePendingFetchRetrySet keeps the pending retries of a scheduled row that
// the completing run never processed. An older task resumed while a fresher
// scan's next task is already scheduled must not overwrite that task's retry
// set with its own: its scan never visited those sources, so their entries and
// failure counts stay. Entries this run processed are governed by its own
// result (recovered entries drop out, repeated failures carry their new
// count). Entries are kept as raw JSON so every field round-trips unchanged.
func mergePendingFetchRetrySet(pendingRaw, completedRaw string, processed map[string]struct{}) (string, error) {
	if pendingRaw == "" {
		return completedRaw, nil
	}
	var pending []json.RawMessage
	if err := json.Unmarshal([]byte(pendingRaw), &pending); err != nil {
		return "", fmt.Errorf("decode pending fetch retry set: %w", err)
	}
	if len(pending) == 0 {
		return completedRaw, nil
	}
	var completed []json.RawMessage
	if completedRaw != "" {
		if err := json.Unmarshal([]byte(completedRaw), &completed); err != nil {
			return "", fmt.Errorf("decode completed fetch retry set: %w", err)
		}
	}

	type retryEntry struct {
		SourceID string `json:"SourceID"`
	}
	type mergedRetry struct {
		sourceID string
		raw      json.RawMessage
	}
	seen := make(map[string]struct{}, len(completed)+len(processed))
	for sourceID := range processed {
		seen[sourceID] = struct{}{}
	}
	entries := make([]mergedRetry, 0, len(completed)+len(pending))
	for _, raw := range completed {
		var entry retryEntry
		if err := json.Unmarshal(raw, &entry); err != nil {
			return "", fmt.Errorf("decode completed fetch retry entry: %w", err)
		}
		if entry.SourceID != "" {
			seen[entry.SourceID] = struct{}{}
		}
		entries = append(entries, mergedRetry{sourceID: entry.SourceID, raw: raw})
	}
	for _, raw := range pending {
		var entry retryEntry
		if err := json.Unmarshal(raw, &entry); err != nil {
			return "", fmt.Errorf("decode pending fetch retry entry: %w", err)
		}
		if entry.SourceID != "" {
			if _, ok := seen[entry.SourceID]; ok {
				continue
			}
			seen[entry.SourceID] = struct{}{}
		}
		entries = append(entries, mergedRetry{sourceID: entry.SourceID, raw: raw})
	}
	if len(entries) == 0 {
		return "", nil
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].sourceID < entries[j].sourceID })
	merged := make([]json.RawMessage, len(entries))
	for i, entry := range entries {
		merged[i] = entry.raw
	}
	encoded, err := json.Marshal(merged)
	if err != nil {
		return "", fmt.Errorf("encode merged fetch retry set: %w", err)
	}
	return string(encoded), nil
}

// CompletePruneTask marks PRUNE done and creates the next schedule task.
func (d *SyncTaskDAO) CompletePruneTask(ctx context.Context, taskContext SyncTaskContext, removed int64) (string, error) {
	var nextTaskID string
	err := RetryWrite(ctx, func() error {
		nextTaskID = ""
		return d.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := lockSyncTaskRowForWrite(tx, taskContext.Task.ID); err != nil {
				return err
			}
			result := tx.Model(&entity.SyncLogs{}).Where("id = ? AND status = ?", taskContext.Task.ID, SyncStatusRunning).Updates(map[string]any{
				"status":                  SyncStatusDone,
				"error_msg":               "",
				"docs_removed_from_index": gorm.Expr("docs_removed_from_index + ?", removed),
			})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return nil
			}
			if err := settleConnectorStatus(ctx, tx, taskContext.Connector.ID, SyncStatusDone); err != nil {
				return err
			}
			if !SyncDeletedFilesEnabled(taskContext.Connector.Source, taskContext.Connector.Config) {
				return nil
			}
			var err error
			nextTaskID, err = createScheduledTask(ctx, tx, taskContext.Connector.ID, taskContext.Knowledgebase.ID, TaskTypePrune, false, nil, "", "", taskContext.Task.TotalDocsIndexed, false)
			return err
		})
	})
	return nextTaskID, err
}

// RecoverRunning restores running sync tasks during syncer startup.
func (d *SyncTaskDAO) RecoverRunning(ctx context.Context) (int64, error) {
	type runningTaskRow struct {
		ID          string `gorm:"column:id"`
		ConnectorID string `gorm:"column:connector_id"`
	}

	var rows []runningTaskRow
	if err := d.db.WithContext(ctx).
		Model(&entity.SyncLogs{}).
		Select("id, connector_id").
		Where("status = ? AND task_type IN ?", SyncStatusRunning, []string{TaskTypeSync, TaskTypePrune}).
		Scan(&rows).Error; err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}

	connectorIDs := map[string]struct{}{}
	var recoveredRows int64
	var recovered int64
	err := d.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		dueAt := time.Unix(0, 0).Local()
		for _, row := range rows {
			result := tx.Model(&entity.SyncLogs{}).
				Where("id = ? AND status = ?", row.ID, SyncStatusRunning).
				Updates(map[string]any{
					"status":      SyncStatusSchedule,
					"update_time": dueAt.UnixMilli(),
					"update_date": dueAt,
				})
			if result.Error != nil {
				return result.Error
			}
			// A worker may have settled the row after the scan; only rows this
			// transaction actually rescheduled count as recovered and may
			// mirror the connector.
			if result.RowsAffected == 0 {
				continue
			}
			recoveredRows++
			connectorIDs[row.ConnectorID] = struct{}{}
		}

		if len(connectorIDs) == 0 {
			return nil
		}
		recovered = recoveredRows
		ids := make([]string, 0, len(connectorIDs))
		for connectorID := range connectorIDs {
			ids = append(ids, connectorID)
		}
		return tx.Model(&entity.Connector{}).Where("id IN ? AND status <> ?", ids, SyncStatusCancel).Update("status", SyncStatusSchedule).Error
	})
	if err != nil {
		// recovered counts committed rows; after a rollback none persisted.
		return 0, err
	}
	return recovered, nil
}

// createScheduledTask creates the next scheduled task row in sync_logs.
func createScheduledTask(ctx context.Context, tx *gorm.DB, connectorID, kbID, taskType string, fromBeginning bool, pollRangeStart *time.Time, pollScope, fetchRetrySet string, totalDocsIndexed int64, preserveExistingRetries bool) (string, error) {
	var existing entity.SyncLogs
	err := tx.WithContext(ctx).
		Where("connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?", connectorID, kbID, taskType, SyncStatusSchedule).
		Order("update_time DESC").
		First(&existing).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	if err == nil {
		// Lock the reused row before the connector-to-KB mapping. ClaimTask
		// takes that pair in this order, so locking the mapping first here
		// would let a competing claim and this completion deadlock.
		lockQuery := tx.WithContext(ctx)
		if tx.Dialector.Name() != "sqlite" {
			lockQuery = lockQuery.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := lockQuery.Where("id = ?", existing.ID).First(&existing).Error; err != nil {
			return "", err
		}
		if err := lockConnectorKbMapping(ctx, tx, connectorID, kbID); err != nil {
			return "", err
		}
		// The scheduled row is reused, so it must carry this run's retry set:
		// leaving the previous value would re-select documents that already
		// succeeded, and dropping the update would lose the new failures. When
		// an exhausted failure reuses a newer scheduled row, it resolved none
		// of that row's pending retries, so merge both retry sets under the
		// scheduled-row lock.
		nextRetrySet := fetchRetrySet
		if preserveExistingRetries {
			var mergeErr error
			nextRetrySet, mergeErr = mergePendingFetchRetrySet(fetchRetrySet, existing.FetchRetrySet, nil)
			if mergeErr != nil {
				return "", mergeErr
			}
		}
		updates := map[string]any{"fetch_retry_set": nextRetrySet}
		// A prune following this completion can invalidate the older selection's
		// lower bound, even if the user restores that selection before the next run.
		if existing.PollScope != pollScope {
			updates["poll_scope"] = ""
			updates["poll_range_start"] = nil
		}
		// An exhausted full scan hands its full-scan request to a reused
		// incremental sibling so older uncommitted records are not skipped.
		if preserveExistingRetries && fromBeginning {
			updates["from_beginning"] = "1"
			updates["poll_range_start"] = nil
		}
		if updateErr := tx.WithContext(ctx).Model(&entity.SyncLogs{}).
			Where("id = ?", existing.ID).
			Updates(updates).Error; updateErr != nil {
			return "", updateErr
		}
		return existing.ID, nil
	}

	// No scheduled row can be claimed yet, so the mapping lock alone serializes
	// the create against a concurrent scheduler.
	if err := lockConnectorKbMapping(ctx, tx, connectorID, kbID); err != nil {
		return "", err
	}

	identities, err := LoadSyncLogIdentities(ctx, tx, connectorID, []string{kbID})
	if err != nil {
		return "", err
	}

	reindex := "0"
	if fromBeginning {
		reindex = "1"
	}

	now := time.Now().Local()
	if err := tx.WithContext(ctx).Model(&entity.Connector{}).
		Where("id = ?", connectorID).
		Update("status", SyncStatusSchedule).Error; err != nil {
		return "", err
	}
	taskID := common.GenerateToken()
	return taskID, CreateSyncLog(ctx, tx, &entity.SyncLogs{
		ID:               taskID,
		ConnectorID:      connectorID,
		KbID:             kbID,
		TaskType:         taskType,
		Status:           SyncStatusSchedule,
		FromBeginning:    &reindex,
		PollRangeStart:   entity.NewFlexibleTime(pollRangeStart),
		PollScope:        pollScope,
		TimeStarted:      &now,
		ErrorMsg:         "",
		FetchRetrySet:    fetchRetrySet,
		TotalDocsIndexed: totalDocsIndexed,
	}, identities[kbID])
}

// lockConnectorKbMapping serializes task creation for one connector/KB pair by
// holding the mapping row until the transaction ends.
func lockConnectorKbMapping(ctx context.Context, tx *gorm.DB, connectorID, kbID string) error {
	var lockRow entity.Connector2Kb
	query := tx.WithContext(ctx)
	if tx.Dialector.Name() != "sqlite" {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	return query.
		Where("connector_id = ? AND kb_id = ?", connectorID, kbID).
		First(&lockRow).Error
}

type SyncLogIdentity struct {
	ConnectorName *string `gorm:"column:connector_name"`
	DatasetName   *string `gorm:"column:dataset_name"`
	OwnerUserID   *string `gorm:"column:owner_user_id"`
	OwnerNickname *string `gorm:"column:owner_nickname"`
	OwnerEmail    *string `gorm:"column:owner_email"`
}

// LoadSyncLogIdentities captures metadata once for all logs created in a scheduling operation.
func LoadSyncLogIdentities(ctx context.Context, tx *gorm.DB, connectorID string, kbIDs []string) (map[string]SyncLogIdentity, error) {
	statement := &gorm.Statement{DB: tx}
	var snapshots []struct {
		ConnectorName *string `gorm:"column:connector_name"`
		DatasetName   *string `gorm:"column:dataset_name"`
		OwnerUserID   *string `gorm:"column:owner_user_id"`
		OwnerNickname *string `gorm:"column:owner_nickname"`
		OwnerEmail    *string `gorm:"column:owner_email"`
		KbID          string  `gorm:"column:kb_id"`
	}
	if err := tx.WithContext(ctx).Table("connector AS connector").
		Select("connector.name AS connector_name, kb.name AS dataset_name, connector.user_id AS owner_user_id, usr.nickname AS owner_nickname, usr.email AS owner_email, kb.id AS kb_id").
		Joins("JOIN knowledgebase AS kb ON kb.id IN ?", kbIDs).
		Joins("LEFT JOIN "+statement.Quote("user")+" AS usr ON usr.id = connector.user_id").
		Where("connector.id = ?", connectorID).Find(&snapshots).Error; err != nil {
		return nil, err
	}
	identities := make(map[string]SyncLogIdentity, len(snapshots))
	for _, snapshot := range snapshots {
		identities[snapshot.KbID] = SyncLogIdentity{
			ConnectorName: snapshot.ConnectorName,
			DatasetName:   snapshot.DatasetName,
			OwnerUserID:   snapshot.OwnerUserID,
			OwnerNickname: snapshot.OwnerNickname,
			OwnerEmail:    snapshot.OwnerEmail,
		}
	}
	return identities, nil
}

// CreateSyncLog persists the identity captured for this scheduling operation.
func CreateSyncLog(ctx context.Context, tx *gorm.DB, task *entity.SyncLogs, identity SyncLogIdentity) error {
	task.ConnectorName = identity.ConnectorName
	task.DatasetName = identity.DatasetName
	task.OwnerUserID = identity.OwnerUserID
	task.OwnerNickname = identity.OwnerNickname
	task.OwnerEmail = identity.OwnerEmail
	return tx.WithContext(ctx).Create(task).Error
}
