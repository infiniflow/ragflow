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
	"fmt"
	"ragflow/internal/common"
	"ragflow/internal/entity"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type IngestionTaskDAO struct{}

func NewIngestionTaskDAO() *IngestionTaskDAO {
	return &IngestionTaskDAO{}
}

func (dao *IngestionTaskDAO) Create(ctx context.Context, db *gorm.DB, ingestionTask *entity.IngestionTask) (*entity.IngestionTask, error) {
	existing, err := dao.GetByDocumentID(ctx, db, ingestionTask.DocumentID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, fmt.Errorf("document id %s already exists, status: %s, task id: %s", ingestionTask.DocumentID, existing.Status, existing.ID)
	}
	if ingestionTask.ID == "" {
		ingestionTask.ID = common.GenerateUUID()
	}
	if err = db.WithContext(ctx).Create(ingestionTask).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			existing, getErr := dao.GetByDocumentID(ctx, db, ingestionTask.DocumentID)
			if getErr != nil {
				return nil, getErr
			}
			if existing != nil {
				return nil, fmt.Errorf("document id %s already exists, status: %s, task id: %s", ingestionTask.DocumentID, existing.Status, existing.ID)
			}
		}
		return nil, err
	}
	return ingestionTask, nil
}

// ErrStaleIngestionRun means the delivery no longer owns this task. It can
// be acknowledged without executing or settling the replacement.
var ErrStaleIngestionRun = errors.New("ingestion task is bound to another run")

type ingestionRunKey struct{ taskID string }

// WithIngestionRun scopes worker reads and transitions to one published run.
// A context can also carry work for other tasks, so key the binding by task ID.
func WithIngestionRun(ctx context.Context, taskID, runID string) context.Context {
	key := ingestionRunKey{taskID}
	if runID == "" || ctx.Value(key) == runID {
		return ctx
	}
	return context.WithValue(ctx, key, runID)
}

func checkedIngestionRun(ctx context.Context, task *entity.IngestionTask, err error) (*entity.IngestionTask, error) {
	if err != nil {
		return nil, err
	}
	expected, bound := ctx.Value(ingestionRunKey{task.ID}).(string)
	if bound && (task.PipelineLogID == nil || *task.PipelineLogID != expected) {
		return nil, ErrStaleIngestionRun
	}
	return task, nil
}

// UpdateStatusIfCurrent checks both the status and any run bound to this delivery.
// A retry can reach the same status between a worker's read and its write.
func (dao *IngestionTaskDAO) UpdateStatusIfCurrent(ctx context.Context, db *gorm.DB, taskID string, fromStatuses []string, toStatus string) (bool, error) {
	if len(fromStatuses) == 0 {
		return false, nil
	}
	if runID, ok := ctx.Value(ingestionRunKey{taskID}).(string); ok {
		db = db.Where("pipeline_log_id = ?", runID)
	}
	result := db.WithContext(ctx).Model(&entity.IngestionTask{}).
		Where("id = ? AND status IN (?)", taskID, fromStatuses).
		Update("status", toStatus)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
}

// UpdateComponentTotal records the number of components in the task's DSL
// graph. It is the authoritative denominator for progress percentage.
func (dao *IngestionTaskDAO) UpdateComponentTotal(ctx context.Context, db *gorm.DB, taskID string, total int) error {
	return db.WithContext(ctx).Model(&entity.IngestionTask{}).Where("id = ?", taskID).Update("component_total", total).Error
}

// UpdatePipelineLogID binds the task to the pipeline_operation_log row its
// current run owns. The terminal writer updates exactly that row, so a
// superseded run whose row was deleted or replaced cannot adopt the
// replacement run's row.
func (dao *IngestionTaskDAO) UpdatePipelineLogID(ctx context.Context, db *gorm.DB, taskID, logID string) error {
	return db.WithContext(ctx).Model(&entity.IngestionTask{}).Where("id = ?", taskID).Update("pipeline_log_id", logID).Error
}

// ClearPipelineLogID detaches a terminal task from its completed run before a
// user-initiated retry receives a new immutable run identity.
func (dao *IngestionTaskDAO) ClearPipelineLogID(ctx context.Context, db *gorm.DB, taskID string) error {
	return db.WithContext(ctx).Model(&entity.IngestionTask{}).Where("id = ?", taskID).Update("pipeline_log_id", nil).Error
}

type TaskInfo struct {
	TaskID        string   `json:"task_id"`
	FilesToDelete []string `json:"files_to_delete"`
}

func (dao *IngestionTaskDAO) Delete(ctx context.Context, db *gorm.DB, taskID string, userID *string) (*TaskInfo, error) {
	tx := db.WithContext(ctx).Begin()
	if tx.Error != nil {
		return nil, tx.Error
	}
	var committed bool

	defer func() {
		if committed {
			tx.Commit()
		} else {
			tx.Rollback()
			if r := recover(); r != nil {
				panic(r)
			}
		}
	}()

	var tasks []*entity.IngestionTask
	err := tx.Where("id = ?", taskID).Find(&tasks).Error
	if err != nil {
		return nil, err
	}

	if len(tasks) == 0 {
		return nil, fmt.Errorf("task %s not found", taskID)
	}

	if len(tasks) != 1 {
		return nil, fmt.Errorf("task %s has multiple records", taskID)
	}

	if userID != nil {
		if tasks[0].UserID != *userID {
			return nil, errors.New("task does not belong to the user")
		}
	}

	taskStatus := tasks[0].Status
	switch taskStatus {
	case common.CREATED, common.SCHEDULED, common.STOPPED, common.COMPLETED, common.FAILED:
		// ingestion_task_log no longer carries file references (the old
		// checkpoint JSON column was dropped in favor of typed columns), so
		// there are no task-level files to delete here.
		var filesToDelete []string

		result := tx.Model(&entity.IngestionTask{}).
			Where("id = ? AND status IN ?", taskID, []string{common.CREATED, common.SCHEDULED, common.STOPPED, common.COMPLETED, common.FAILED}).
			Delete(&entity.IngestionTask{})
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected != 1 {
			return nil, fmt.Errorf("task %s status changed, cannot be removed", taskID)
		}

		taskInfo := &TaskInfo{
			TaskID:        taskID,
			FilesToDelete: filesToDelete,
		}
		committed = true
		return taskInfo, nil
	default:
		return nil, fmt.Errorf("task %s is executing, cannot be removed", taskID)
	}
}

func (dao *IngestionTaskDAO) GetAllTasks(ctx context.Context, db *gorm.DB, page, pageSize int) ([]*entity.IngestionTask, error) {
	var tasks []*entity.IngestionTask
	query := db.WithContext(ctx)
	var err error
	if pageSize == 0 {
		err = query.Find(&tasks).Error
	} else {
		err = query.Order("create_time DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&tasks).Error
	}
	return tasks, err
}

func (dao *IngestionTaskDAO) ListByUserID(ctx context.Context, db *gorm.DB, userID string, page, pageSize int) ([]*entity.IngestionTask, error) {
	var tasks []*entity.IngestionTask
	query := db.WithContext(ctx).Where("user_id = ?", userID)
	var err error
	if pageSize == 0 {
		err = query.Order("create_time DESC").Find(&tasks).Error
	} else {
		err = query.Order("create_time DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&tasks).Error
	}

	return tasks, err
}

func (dao *IngestionTaskDAO) ListByUserIDAndDatasetID(ctx context.Context, db *gorm.DB, userID, datasetID string, page, pageSize int) ([]*entity.IngestionTask, error) {
	var tasks []*entity.IngestionTask
	query := db.WithContext(ctx).Where("user_id = ? AND dataset_id = ?", userID, datasetID)
	var err error
	if pageSize == 0 {
		err = query.Order("create_time DESC").Find(&tasks).Error
	} else {
		err = query.Order("create_time DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&tasks).Error
	}

	return tasks, err
}

func (dao *IngestionTaskDAO) ListByStatus(ctx context.Context, db *gorm.DB, status string) ([]*entity.IngestionTask, error) {
	var tasks []*entity.IngestionTask
	err := db.WithContext(ctx).Where("status = ?", status).Order("create_time ASC").Find(&tasks).Error
	return tasks, err
}

// ListByStatusUpdatedBefore returns up to limit tasks in status whose last
// write predates beforeMillis. COALESCE covers rows that predate the
// update_time column, whose only timestamp is create_time.
func (dao *IngestionTaskDAO) ListByStatusUpdatedBefore(ctx context.Context, db *gorm.DB, status string, beforeMillis int64, limit int) ([]*entity.IngestionTask, error) {
	var tasks []*entity.IngestionTask
	query := db.WithContext(ctx).
		Where("status = ?", status).
		Where("COALESCE(update_time, create_time) < ?", beforeMillis).
		Order("COALESCE(update_time, create_time) ASC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	err := query.Find(&tasks).Error
	return tasks, err
}

// ClaimStaleStatus pushes a stale task's update_time forward so exactly one
// caller acts on it. RowsAffected == 1 means this caller won the claim.
//
// The write is deliberately a status-preserving update: it doubles as the
// cooldown that keeps the next sweep from retrying the same row, and it is what
// makes the recovery safe across ingestor replicas.
func (dao *IngestionTaskDAO) ClaimStaleStatus(ctx context.Context, db *gorm.DB, taskID, status string, beforeMillis, nowMillis int64) (bool, error) {
	result := db.WithContext(ctx).Model(&entity.IngestionTask{}).
		Where("id = ? AND status = ?", taskID, status).
		Where("COALESCE(update_time, create_time) < ?", beforeMillis).
		Updates(map[string]interface{}{
			"status":      status,
			"update_time": nowMillis,
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
}

func (dao *IngestionTaskDAO) GetByID(ctx context.Context, db *gorm.DB, id string) (*entity.IngestionTask, error) {
	var task *entity.IngestionTask
	err := db.WithContext(ctx).Take(&task, "id = ?", id).Error
	return checkedIngestionRun(ctx, task, err)
}

// GetByIDForUpdate fetches and locks a task for a short ownership-establishment
// transaction. Callers must pass a transaction and keep metadata lookups and
// message publishing outside the lock.
func (dao *IngestionTaskDAO) GetByIDForUpdate(ctx context.Context, db *gorm.DB, id string) (*entity.IngestionTask, error) {
	var task *entity.IngestionTask
	err := db.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", id).
		Take(&task).Error
	return checkedIngestionRun(ctx, task, err)
}

// LockForRunEvent serializes history writes with deletion. The event targets
// the delivery's captured log, which can outlive its ownership of the task.
func (dao *IngestionTaskDAO) LockForRunEvent(ctx context.Context, db *gorm.DB, taskID, runID string) error {
	if expected, bound := ctx.Value(ingestionRunKey{taskID}).(string); bound && expected != runID {
		return ErrStaleIngestionRun
	}
	return db.WithContext(ctx).Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).
		Take(&entity.IngestionTask{}, "id = ?", taskID).Error
}

// GetByDocumentID returns the latest ingestion task for a document. Historical
// retries are ordered by create_time and then ID to match document-list state.
func (dao *IngestionTaskDAO) GetByDocumentID(ctx context.Context, db *gorm.DB, documentId string) (*entity.IngestionTask, error) {
	var tasks []*entity.IngestionTask
	err := db.WithContext(ctx).
		Where("document_id = ?", documentId).
		Order("COALESCE(create_time, 0) DESC").
		Order("id DESC").
		Limit(1).
		Find(&tasks).Error
	if err != nil {
		return nil, err
	}
	if len(tasks) == 0 {
		return nil, nil
	}
	return tasks[0], nil
}

// GetLatestByDocumentIDs returns a map of documentID -> latest IngestionTask.
func (dao *IngestionTaskDAO) GetLatestByDocumentIDs(ctx context.Context, db *gorm.DB, documentIDs []string) (map[string]*entity.IngestionTask, error) {
	if len(documentIDs) == 0 {
		return map[string]*entity.IngestionTask{}, nil
	}
	var tasks []*entity.IngestionTask
	err := db.WithContext(ctx).
		Where("document_id IN ?", documentIDs).
		Order("COALESCE(create_time, 0) DESC").
		Order("id DESC").
		Find(&tasks).Error
	if err != nil {
		return nil, err
	}
	result := make(map[string]*entity.IngestionTask, len(documentIDs))
	for _, task := range tasks {
		if _, exists := result[task.DocumentID]; !exists {
			result[task.DocumentID] = task
		}
	}
	return result, nil
}

// CountActiveByDatasetID returns the number of ingestion tasks for the
// dataset whose latest task is non-terminal (CREATED/SCHEDULED/RUNNING/STOPPING).
// It uses the same create_time/ID ordering as document-list state so historical
// retries cannot keep polling alive after a newer task becomes terminal.
func (dao *IngestionTaskDAO) CountActiveByDatasetID(ctx context.Context, db *gorm.DB, datasetID string) (int64, error) {
	var count int64
	err := db.WithContext(ctx).Model(&entity.IngestionTask{}).
		Where(`ingestion_task.dataset_id = ?
			AND ingestion_task.status IN ?
			AND NOT EXISTS (
				SELECT 1
				FROM ingestion_task AS newer_ingestion_task
				WHERE newer_ingestion_task.document_id = ingestion_task.document_id
				  AND (
					COALESCE(newer_ingestion_task.create_time, 0) > COALESCE(ingestion_task.create_time, 0)
					OR (
						COALESCE(newer_ingestion_task.create_time, 0) = COALESCE(ingestion_task.create_time, 0)
						AND newer_ingestion_task.id > ingestion_task.id
					)
				  )
			)`, datasetID, common.ActiveTaskStatuses).
		Count(&count).Error
	return count, err
}

// DeleteIfTerminal deletes one terminal ingestion task by ID. Cleanup freezes
// CREATED and SCHEDULED tasks before calling this method; if another writer
// moves the task back to a non-terminal state, the conditional delete leaves it
// in place.
func (dao *IngestionTaskDAO) DeleteIfTerminal(ctx context.Context, db *gorm.DB, taskID string) (int64, error) {
	result := db.WithContext(ctx).
		Where("id = ? AND status IN ?", taskID, []string{common.COMPLETED, common.STOPPED, common.FAILED}).
		Delete(&entity.IngestionTask{})
	if result.Error != nil {
		return 0, result.Error
	}
	return result.RowsAffected, nil
}
