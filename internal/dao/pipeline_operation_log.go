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
	"fmt"
	"ragflow/internal/common"
	"strings"
	"time"

	"ragflow/internal/entity"

	"gorm.io/gorm"
)

var legacyPipelineOperationStatuses = map[string]string{
	"0": "UNSTART",
	"1": "RUNNING",
	"2": "CANCEL",
	"3": "DONE",
	"4": "FAIL",
	"5": "SCHEDULE",
}

func expandPipelineOperationStatuses(statuses []string) []string {
	if len(statuses) == 0 {
		return statuses
	}
	values := make([]string, 0, len(statuses)*2)
	seen := make(map[string]struct{}, len(statuses)*2)
	add := func(status string) {
		if _, ok := seen[status]; ok {
			return
		}
		seen[status] = struct{}{}
		values = append(values, status)
	}
	for _, status := range statuses {
		add(status)
		if canonical, ok := legacyPipelineOperationStatuses[status]; ok {
			add(canonical)
			continue
		}
		for legacy, canonical := range legacyPipelineOperationStatuses {
			if canonical == status {
				add(legacy)
				break
			}
		}
	}
	return values
}

// PipelineOperationLogDAO data access object for pipeline_operation_log.
type PipelineOperationLogDAO struct{}

// NewPipelineOperationLogDAO create pipeline operation log DAO.
func NewPipelineOperationLogDAO() *PipelineOperationLogDAO {
	return &PipelineOperationLogDAO{}
}

// GetDatasetLogsByKBID lists dataset-level (graph/raptor/mindmap) ingestion
// logs for a knowledge base. Pagination is only applied when both page and
// pageSize are positive.
// Dataset-level writers leave run_count NULL; positive run counts identify
// run-scoped ingestion rows and must not be returned from this list.
//
// documentID is honoured for the same reason as in GetFileLogsByKBID. Dataset
// logs belong to no single document, so a caller that names one gets an empty
// list rather than the whole dataset history.
func (dao *PipelineOperationLogDAO) GetDatasetLogsByKBID(ctx context.Context, db *gorm.DB, kbID string, page, pageSize int, terms []OrderTerm, operationStatus []string, createDateFrom, createDateTo, keywords, documentID string) ([]*entity.PipelineOperationLog, int64, error) {
	query := db.WithContext(ctx).Model(&entity.PipelineOperationLog{}).
		Where("kb_id = ? AND document_id = ? AND run_count IS NULL", kbID, entity.DatasetLogDocumentID)

	if keywords != "" {
		query = query.Where("LOWER(document_name) LIKE ?", "%"+strings.ToLower(keywords)+"%")
	}
	if documentID != "" {
		query = query.Where("document_id = ?", documentID)
	}
	if len(operationStatus) > 0 {
		query = query.Where("operation_status IN ?", expandPipelineOperationStatuses(operationStatus))
	}
	if createDateFrom != "" {
		query = query.Where("create_date >= ?", createDateFrom)
	}
	if createDateTo != "" {
		query = query.Where("create_date <= ?", createDateTo)
	}

	var count int64
	if err := query.Count(&count).Error; err != nil {
		return nil, 0, err
	}

	// above validates `orderby` against pipelineLogOrderableColumns
	// (a closed allowlist of column names) and defaults to a safe value
	// if no match is found. The only string that flows into Order() is
	// the whitelisted column name + " ASC"/" DESC" suffix.
	// codeql[go/sql-injection] False positive: pipelineLogOrderClause
	query = query.Order(pipelineLogOrderClause(terms))
	if page > 0 && pageSize > 0 {
		query = query.Offset((page - 1) * pageSize).Limit(pageSize)
	}

	var logs []*entity.PipelineOperationLog
	if err := query.Find(&logs).Error; err != nil {
		return nil, 0, err
	}
	return logs, count, nil
}

// GetFileLogsByKBID lists per-file ingestion logs for a knowledge base.
//
// documentID narrows the list to one document exactly. The frontend needs it to
// resolve a queued document's early row: matching by document_name is a fuzzy
// LIKE search that can push the row out of the first page when several
// documents share a name.
func (dao *PipelineOperationLogDAO) GetFileLogsByKBID(ctx context.Context, db *gorm.DB, kbID string, page, pageSize int, terms []OrderTerm, keywords, documentID string, operationStatus []string, createDateFrom, createDateTo string, readableDocuments *gorm.DB) ([]*entity.PipelineOperationLog, int64, error) {
	query := db.WithContext(ctx).Model(&entity.PipelineOperationLog{}).
		Where("kb_id = ? AND (run_count > 0 OR run_count IS NULL)", kbID)

	if keywords != "" {
		query = query.Where("LOWER(document_name) LIKE ?", "%"+strings.ToLower(keywords)+"%")
	}
	if documentID != "" {
		query = query.Where("document_id = ?", documentID)
	}
	query = query.Where("document_id <> ?", entity.DatasetLogDocumentID)
	if readableDocuments != nil {
		query = query.Where("document_id IN (?)", readableDocuments)
	}

	if len(operationStatus) > 0 {
		query = query.Where("operation_status IN ?", expandPipelineOperationStatuses(operationStatus))
	}
	if createDateFrom != "" {
		query = query.Where("create_date >= ?", createDateFrom)
	}
	if createDateTo != "" {
		query = query.Where("create_date <= ?", createDateTo)
	}

	var count int64
	if err := query.Count(&count).Error; err != nil {
		return nil, 0, err
	}

	// above validates `orderby` against pipelineLogOrderableColumns
	// (a closed allowlist of column names) and defaults to a safe value
	// if no match is found. The only string that flows into Order() is
	// the whitelisted column name + " ASC"/" DESC" suffix.
	// codeql[go/sql-injection] False positive: pipelineLogOrderClause
	query = query.Order(pipelineLogOrderClause(terms))
	if page > 0 && pageSize > 0 {
		query = query.Offset((page - 1) * pageSize).Limit(pageSize)
	}

	var logs []*entity.PipelineOperationLog
	if err := query.Find(&logs).Error; err != nil {
		return nil, 0, err
	}
	return logs, count, nil
}

// OpenPipelineOperationStatuses returns the operation_status values of a
// pipeline operation log row that a run is still moving through. A run owns
// exactly one such row from CREATED to its terminal write (DONE/FAIL/CANCEL),
// so later stages advance the same row instead of inserting a new one. It is a
// function, not a shared slice, so no caller can mutate the set.
func OpenPipelineOperationStatuses() []string {
	return []string{
		string(entity.TaskStatusUnstart),
		string(entity.TaskStatusSchedule),
		string(entity.TaskStatusRunning),
	}
}

// OpenLogInput carries the bookkeeping needed to open or advance the
// pre-terminal row for a queued run. It mirrors the PipelineOperationLog
// columns that are known before the pipeline finishes; the DSL and the final
// progress/counters stay empty until the terminal writer fills them in.
type OpenLogInput struct {
	DocumentID        string
	KbID              string
	TenantID          string
	PipelineID        string
	PipelineTitle     string
	PipelineVersionID string
	ParserID          string
	DocumentName      string
	DocumentSuffix    string
	DocumentType      string
	SourceFrom        string
	Avatar            *string
	OperationStatus   string
	RunCount          int
}

// CreateOpenLog opens the pre-terminal row for a queued, numbered run. Its
// caller holds the owning document row lock and binds the result to the task
// before the task may be published.
func (dao *PipelineOperationLogDAO) CreateOpenLog(ctx context.Context, db *gorm.DB, input OpenLogInput) (*entity.PipelineOperationLog, error) {
	if input.RunCount <= 0 {
		return nil, fmt.Errorf("pipeline operation log run count must be positive")
	}
	now := time.Now().Local()
	runCount := input.RunCount
	log := &entity.PipelineOperationLog{
		ID:              common.GenerateUUID(),
		DocumentID:      input.DocumentID,
		RunCount:        &runCount,
		TenantID:        input.TenantID,
		KbID:            input.KbID,
		ParserID:        input.ParserID,
		DocumentName:    input.DocumentName,
		DocumentSuffix:  input.DocumentSuffix,
		DocumentType:    input.DocumentType,
		SourceFrom:      input.SourceFrom,
		Progress:        0,
		ProcessBeginAt:  &now,
		ProcessDuration: 0,
		DSL:             entity.JSONMap{},
		TaskType:        string(entity.PipelineTaskTypeParse),
		OperationStatus: input.OperationStatus,
		Avatar:          input.Avatar,
	}
	statusValue := "1"
	log.Status = &statusValue
	if input.PipelineID != "" {
		pipelineID := input.PipelineID
		log.PipelineID = &pipelineID
	}
	if input.PipelineTitle != "" {
		title := input.PipelineTitle
		log.PipelineTitle = &title
	}
	if input.PipelineVersionID != "" {
		versionID := input.PipelineVersionID
		log.PipelineVersionID = &versionID
	}
	if err := db.WithContext(ctx).Create(log).Error; err != nil {
		return nil, err
	}
	return log, nil
}

// NextRunCount returns the next display number for a document. The caller
// must already hold that document row FOR UPDATE, which makes MAX+1 safe
// across concurrent enqueue requests without a separate counter table.
func (dao *PipelineOperationLogDAO) NextRunCount(ctx context.Context, db *gorm.DB, documentID string) (int, error) {
	var next int
	err := db.WithContext(ctx).Model(&entity.PipelineOperationLog{}).
		Where("document_id = ?", documentID).
		Select("COALESCE(MAX(run_count), 0) + 1").
		Scan(&next).Error
	if err != nil {
		return 0, err
	}
	return next, nil
}

// AdvanceOpenLog moves a run's own row to a later status. The row is targeted
// by id, so it can never touch another run's row, and the update is guarded by
// the from-states the caller declares:
// the transitions are monotonic (unstart -> schedule -> running), so a late
// queued write cannot regress a row a concurrent writer already advanced.
// A row that already left the declared from-states is left untouched and the
// returned bool is false. The legacy progress_msg column is intentionally not
// updated; run text belongs to ingestion_task_log events.
func (dao *PipelineOperationLogDAO) AdvanceOpenLog(ctx context.Context, db *gorm.DB, logID string, fromStatuses []string, operationStatus string) (bool, error) {
	if logID == "" || len(fromStatuses) == 0 {
		return false, nil
	}
	result := db.WithContext(ctx).Model(&entity.PipelineOperationLog{}).
		Where("id = ? AND operation_status IN ?", logID, fromStatuses).
		Update("operation_status", operationStatus)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
}

// UpdateCompletedProgress refreshes the caller's successful run by ID after the
// final sink flush, regardless of persisted status. It reports whether the run exists.
func (dao *PipelineOperationLogDAO) UpdateCompletedProgress(ctx context.Context, db *gorm.DB, logID string, progress float64) (bool, error) {
	result := db.WithContext(ctx).Model(&entity.PipelineOperationLog{}).
		Where("id = ?", logID).
		Update("progress", progress)
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected > 0 {
		return true, nil
	}
	// MySQL can report zero changed rows when the stored progress is identical.
	var count int64
	err := db.WithContext(ctx).Model(&entity.PipelineOperationLog{}).
		Where("id = ?", logID).Count(&count).Error
	return count > 0, err
}

// SetResolvedPipeline records the pipeline and version a run resolved.
func (dao *PipelineOperationLogDAO) SetResolvedPipeline(ctx context.Context, db *gorm.DB, logID, pipelineID, versionID string) error {
	if logID == "" {
		return nil
	}
	var pipelineValue, versionValue interface{}
	if pipelineID != "" {
		pipelineValue = pipelineID
	}
	if versionID != "" {
		versionValue = versionID
	}
	return db.WithContext(ctx).Model(&entity.PipelineOperationLog{}).
		Where("id = ? AND operation_status IN ?", logID, OpenPipelineOperationStatuses()).
		Updates(map[string]interface{}{
			"pipeline_id":         pipelineValue,
			"pipeline_version_id": versionValue,
		}).Error
}

// GetByIDAndKBID fetches a single ingestion log scoped to its knowledge base.
func (dao *PipelineOperationLogDAO) GetByIDAndKBID(ctx context.Context, db *gorm.DB, logID, kbID string) (*entity.PipelineOperationLog, error) {
	var log entity.PipelineOperationLog
	if err := db.WithContext(ctx).Where("id = ? AND kb_id = ?", logID, kbID).First(&log).Error; err != nil {
		return nil, err
	}
	return &log, nil
}

// GetByID fetches a single pipeline operation log by id, regardless of
// knowledge base. Callers that must scope to a dataset use
// GetByIDAndKBID instead.
func (dao *PipelineOperationLogDAO) GetByID(ctx context.Context, db *gorm.DB, logID string) (*entity.PipelineOperationLog, error) {
	var log entity.PipelineOperationLog
	if err := db.WithContext(ctx).Take(&log, "id = ?", logID).Error; err != nil {
		return nil, err
	}
	return &log, nil
}

// Create inserts a new pipeline operation log.
func (dao *PipelineOperationLogDAO) Create(ctx context.Context, db *gorm.DB, log *entity.PipelineOperationLog) error {
	return db.WithContext(ctx).Create(log).Error
}
