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
	"ragflow/internal/entity"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ConnectorDAO connector data access object
type ConnectorDAO struct{}

var ErrConnectorNotAccessible = errors.New("connector is not accessible for this tenant")

// IsConnectorNotAccessibleErr reports connector ownership mismatches.
func IsConnectorNotAccessibleErr(err error) bool {
	return errors.Is(err, ErrConnectorNotAccessible)
}

// NewConnectorDAO create connector DAO
func NewConnectorDAO() *ConnectorDAO {
	return &ConnectorDAO{}
}

// ConnectorListItem connector list item (subset of fields)
type ConnectorListItem struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Source string `json:"source"`
	Status string `json:"status"`
}

// ConnectorDatasetListItem represents a connector linked to a dataset.
type ConnectorDatasetListItem struct {
	ID        string `json:"id" gorm:"column:id"`
	Source    string `json:"source" gorm:"column:source"`
	Name      string `json:"name" gorm:"column:name"`
	AutoParse string `json:"auto_parse" gorm:"column:auto_parse"`
	Status    string `json:"status" gorm:"column:status"`
}

// ListByTenantIDAndUserID returns connector summaries owned by a user in a tenant.
func (dao *ConnectorDAO) ListByTenantIDAndUserID(ctx context.Context, db *gorm.DB, tenantID, userID string) ([]*ConnectorListItem, error) {
	connectors := make([]*ConnectorListItem, 0)
	err := db.WithContext(ctx).Model(&entity.Connector{}).
		Select("id", "name", "source", "status").
		Where("tenant_id = ? AND user_id = ?", tenantID, userID).
		Find(&connectors).Error

	if err != nil {
		return nil, err
	}

	return connectors, nil
}

// ListByDatasetID lists connectors linked to a dataset.
func (dao *ConnectorDAO) ListByDatasetID(ctx context.Context, db *gorm.DB, datasetID string) ([]*ConnectorDatasetListItem, error) {
	return dao.ListByDatasetIDTx(ctx, db, datasetID)
}

// ListByDatasetIDTx lists connectors linked to a dataset using the caller's DB handle.
func (dao *ConnectorDAO) ListByDatasetIDTx(ctx context.Context, db *gorm.DB, datasetID string) ([]*ConnectorDatasetListItem, error) {
	var connectors []*ConnectorDatasetListItem

	err := db.WithContext(ctx).Model(&entity.Connector2Kb{}).
		Distinct().
		Select("connector.id, connector.source, connector.name, connector2kb.auto_parse, connector.status").
		Joins("JOIN connector ON connector2kb.connector_id = connector.id").
		Where("connector2kb.kb_id = ?", datasetID).
		Scan(&connectors).Error

	if err != nil {
		return nil, err
	}

	return connectors, nil
}

// DatasetConnectorLink is the connector relation payload accepted by dataset update.
type DatasetConnectorLink struct {
	ID        string
	AutoParse string
	// ImportMode is "" (copy), or entity.ImportModeReference for a zero-copy
	// binding. Empty keeps every existing binding on the copy path.
	ImportMode string
}

// CancelConnectorTasks cancels scheduled or running tasks of one connector
// binding without removing the binding or the connector row.
func (dao *ConnectorDAO) CancelConnectorTasks(ctx context.Context, db *gorm.DB, connectorID, kbID string) error {
	return cancelConnectorBindingTasks(ctx, db, kbID, connectorID)
}

func cancelConnectorBindingTasks(ctx context.Context, tx *gorm.DB, kbID, connectorID string) error {
	return tx.WithContext(ctx).Model(&entity.SyncLogs{}).
		Where("connector_id = ? AND kb_id = ? AND status IN ?", connectorID, kbID,
			[]string{string(entity.TaskStatusSchedule), string(entity.TaskStatusRunning)}).
		Update("status", string(entity.TaskStatusCancel)).Error
}

// ListDocumentsBySourceType lists documents across all datasets for a source type.
func (dao *ConnectorDAO) ListDocumentsBySourceType(ctx context.Context, db *gorm.DB, sourceType string) ([]*entity.Document, error) {
	var documents []*entity.Document
	err := db.WithContext(ctx).Where("source_type = ?", sourceType).Find(&documents).Error
	return documents, err
}

// GetByID get connector by ID
func (dao *ConnectorDAO) GetByID(ctx context.Context, db *gorm.DB, id string) (*entity.Connector, error) {
	var connector entity.Connector
	err := db.WithContext(ctx).Take(&connector, "id = ?", id).Error
	if err != nil {
		return nil, err
	}
	return &connector, nil
}

// Create a new connector
func (dao *ConnectorDAO) Create(ctx context.Context, db *gorm.DB, connector *entity.Connector) error {
	return db.WithContext(ctx).Create(connector).Error
}

// UpdateByID updates connector fields; config writers use transaction.UpdateConnectorByID.
func (dao *ConnectorDAO) UpdateByID(ctx context.Context, db *gorm.DB, id string, updates map[string]interface{}) error {
	return db.WithContext(ctx).Model(&entity.Connector{}).Where("id = ?", id).Updates(updates).Error
}

// DeleteByID delete connector by ID
func (dao *ConnectorDAO) DeleteByID(ctx context.Context, db *gorm.DB, id string) error {
	return db.WithContext(ctx).Where("id = ?", id).Delete(&entity.Connector{}).Error
}

// LockFailedSyncLogs holds the connector's failed sync logs without changing
// them. CancelRunningOrScheduledLogs only touches SCHEDULE and RUNNING rows, so
// without this lock a resume could move a FAIL row to SCHEDULE after that scan
// passed it and leave the task scheduled on a disabled connector. SQLite has no
// row locks, so the clause is skipped there.
func (dao *ConnectorDAO) LockFailedSyncLogs(ctx context.Context, db *gorm.DB, connectorID string) error {
	if db.Dialector.Name() == "sqlite" {
		return nil
	}
	query := db.WithContext(ctx).Select("id")
	if db.Dialector.Name() != "sqlite" {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var logs []entity.SyncLogs
	return query.
		Where("connector_id = ? AND status = ?", connectorID, string(entity.TaskStatusFail)).
		Find(&logs).Error
}

// CancelRunningOrScheduledLogs marks active sync logs as canceled for a connector.
func (dao *ConnectorDAO) CancelRunningOrScheduledLogs(ctx context.Context, db *gorm.DB, connectorID string) error {
	return db.WithContext(ctx).Model(&entity.SyncLogs{}).
		Where("connector_id = ? AND status IN ?", connectorID, []string{string(entity.TaskStatusSchedule), string(entity.TaskStatusRunning)}).
		Update("status", string(entity.TaskStatusCancel)).Error
}

func (dao *ConnectorDAO) Connector2KBExists(ctx context.Context, db *gorm.DB, connectorID, kbID string) (bool, error) {
	var count int64
	err := db.WithContext(ctx).Model(&entity.Connector2Kb{}).
		Where("connector_id = ? AND kb_id = ?", connectorID, kbID).
		Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// ListDocumentsByKBAndSourceType lists connector documents in a dataset.
func (dao *ConnectorDAO) ListDocumentsByKBAndSourceType(ctx context.Context, db *gorm.DB, kbID, sourceType string) ([]*entity.Document, error) {
	var documents []*entity.Document
	err := db.WithContext(ctx).Where("kb_id = ? AND source_type = ?", kbID, sourceType).Find(&documents).Error
	return documents, err
}

// ErrConnectorDisabled is returned when a task command targets a connector
// the user has disabled (status CANCEL).
var ErrConnectorDisabled = errors.New("connector is disabled")

// SyncDeletedFilesEnabled reports whether a source deletes documents that left
// it. The filesystem source (desktop zero-copy) is always on: its documents
// are keyed by inode, so an editor's atomic save, a rename on a platform
// without file IDs, or a remount can produce a new document ID, and the old
// row only leaves the dataset when the PRUNE task runs. Other connectors keep
// their explicit setting (off unless configured).
func SyncDeletedFilesEnabled(source string, config map[string]interface{}) bool {
	if source == "filesystem" {
		return true
	}
	return connectorConfigBool(config, "sync_deleted_files")
}

func connectorConfigBool(config map[string]interface{}, key string) bool {
	value, ok := config[key]
	if !ok {
		return false
	}

	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return typed == "1" || typed == "true" || typed == "TRUE"
	default:
		return false
	}
}

// syncLogsStatusPriorityOrder orders sync log rows by status priority:
// SCHEDULE first, RUNNING second, then the rest, newest update first within
// each group. Returned as a single raw ORDER BY fragment because gorm.Expr is
// silently dropped by gorm's Order and repeated Order calls merge in reverse.
func syncLogsStatusPriorityOrder() string {
	return fmt.Sprintf(
		"CASE WHEN sync_logs.status = '%s' THEN 0 WHEN sync_logs.status = '%s' THEN 1 ELSE 2 END, sync_logs.update_time DESC",
		string(entity.TaskStatusSchedule),
		string(entity.TaskStatusRunning),
	)
}

// ListLinkedSyncTasksByConnectorIDs loads linked sync tasks for one batch of connectors.
func (dao *ConnectorDAO) ListLinkedSyncTasksByConnectorIDs(ctx context.Context, db *gorm.DB, connectorIDs []string, datasetID string) ([]entity.SyncLogs, error) {
	var rows []entity.SyncLogs
	query := db.WithContext(ctx).Model(&entity.SyncLogs{}).
		Select("sync_logs.id, sync_logs.connector_id").
		Where("sync_logs.connector_id IN ?", connectorIDs).
		Where("EXISTS (SELECT 1 FROM connector2kb JOIN knowledgebase ON knowledgebase.id = connector2kb.kb_id WHERE connector2kb.connector_id = sync_logs.connector_id AND connector2kb.kb_id = sync_logs.kb_id)")
	if datasetID != "" {
		query = query.Where("sync_logs.kb_id = ?", datasetID)
	}
	if err := query.Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// SyncLogTaskIDs restricts a sync log query to the authorized task IDs.
func SyncLogTaskIDs(taskIDs []string) func(*gorm.DB) *gorm.DB {
	return func(query *gorm.DB) *gorm.DB {
		return query.Where("sync_logs.id IN ?", taskIDs)
	}
}

func connectorLogsQuery(ctx context.Context, db *gorm.DB, applyScope func(*gorm.DB) *gorm.DB, datasetID string) *gorm.DB {
	query := db.WithContext(ctx).Model(&entity.SyncLogs{}).
		Joins("JOIN connector ON sync_logs.connector_id = connector.id").
		Joins("JOIN connector2kb ON sync_logs.connector_id = connector2kb.connector_id AND sync_logs.kb_id = connector2kb.kb_id").
		Joins("JOIN knowledgebase ON sync_logs.kb_id = knowledgebase.id")
	query = applyScope(query)
	if datasetID != "" {
		query = query.Where("sync_logs.kb_id = ?", datasetID)
	}
	return query
}

// CountLogs counts distinct linked sync logs visible in the supplied scope.
func (dao *ConnectorDAO) CountLogs(ctx context.Context, db *gorm.DB, applyScope func(*gorm.DB) *gorm.DB, datasetID string) (int64, error) {
	var total int64
	err := connectorLogsQuery(ctx, db, applyScope, datasetID).Distinct("sync_logs.id").Count(&total).Error
	return total, err
}

// ListLogs loads a page of linked sync logs visible in the supplied scope.
func (dao *ConnectorDAO) ListLogs(ctx context.Context, db *gorm.DB, applyScope func(*gorm.DB) *gorm.DB, datasetID string, offset, limit int) ([]*entity.ConnectorSyncLog, error) {
	var logs []*entity.ConnectorSyncLog
	query := connectorLogsQuery(ctx, db, applyScope, datasetID).
		Select(
			"sync_logs.id",
			"sync_logs.connector_id",
			"sync_logs.task_type",
			"sync_logs.kb_id",
			"sync_logs.update_date",
			"sync_logs.new_docs_indexed",
			"sync_logs.total_docs_indexed",
			"sync_logs.docs_removed_from_index",
			"sync_logs.error_msg",
			"sync_logs.error_count",
			"sync_logs.time_started",
			"connector.refresh_freq AS refresh_freq",
			"connector.prune_freq AS prune_freq",
			"knowledgebase.name AS kb_name",
			"sync_logs.status",
			"sync_logs.update_time",
		).
		Distinct().
		Order(syncLogsStatusPriorityOrder())
	if limit > 0 {
		query = query.Offset(offset).Limit(limit)
	}
	if err := query.Scan(&logs).Error; err != nil {
		return nil, err
	}
	return logs, nil
}

// GetByIDForUpdate gets a connector with a row lock on databases that support it.
func (dao *ConnectorDAO) GetByIDForUpdate(ctx context.Context, db *gorm.DB, id string) (*entity.Connector, error) {
	return dao.GetByID(ctx, db.Clauses(clause.Locking{Strength: "UPDATE"}), id)
}

// LockSQLiteWriter acquires the SQLite writer on the caller's transaction.
func (dao *ConnectorDAO) LockSQLiteWriter(ctx context.Context, db *gorm.DB, id string) error {
	return db.WithContext(ctx).Exec("UPDATE connector SET id = id WHERE id = ?", id).Error
}

func (dao *ConnectorDAO) GetValidDatasetTenant(ctx context.Context, tx *gorm.DB, kbID string) (entity.Knowledgebase, error) {
	var kb entity.Knowledgebase
	err := tx.WithContext(ctx).Select("tenant_id").Where("id = ? AND status = ?", kbID, string(entity.StatusValid)).First(&kb).Error
	return kb, err
}

func (dao *ConnectorDAO) GetBinding(ctx context.Context, tx *gorm.DB, kbID, connectorID string) (entity.Connector2Kb, error) {
	var existing entity.Connector2Kb
	err := tx.WithContext(ctx).Where("kb_id = ? AND connector_id = ?", kbID, connectorID).First(&existing).Error
	return existing, err
}

func (dao *ConnectorDAO) DeleteBinding(ctx context.Context, tx *gorm.DB, kbID, connectorID string) error {
	return tx.WithContext(ctx).Where("kb_id = ? AND connector_id = ?", kbID, connectorID).
		Delete(&entity.Connector2Kb{}).Error
}

func (dao *ConnectorDAO) GetByIDAndTenant(ctx context.Context, tx *gorm.DB, id, tenantID string) (entity.Connector, error) {
	var fullConnector entity.Connector
	err := tx.WithContext(ctx).Where("id = ? AND tenant_id = ?", id, tenantID).First(&fullConnector).Error
	return fullConnector, err
}

func (dao *ConnectorDAO) UpdateBinding(ctx context.Context, tx *gorm.DB, connectorID, kbID string, updates map[string]any) error {
	return tx.WithContext(ctx).Model(&entity.Connector2Kb{}).
		Where("connector_id = ? AND kb_id = ?", connectorID, kbID).
		Updates(updates).Error
}

func (dao *ConnectorDAO) CreateBinding(ctx context.Context, tx *gorm.DB, binding *entity.Connector2Kb) error {
	return tx.WithContext(ctx).Create(binding).Error
}

func (dao *ConnectorDAO) ListDatasetBindings(ctx context.Context, tx *gorm.DB, kbID string) ([]entity.Connector2Kb, error) {
	var existing []entity.Connector2Kb
	err := tx.WithContext(ctx).Where("kb_id = ?", kbID).Find(&existing).Error
	return existing, err
}

func (dao *ConnectorDAO) SetScheduled(ctx context.Context, tx *gorm.DB, connectorID string) error {
	return tx.WithContext(ctx).Model(&entity.Connector{}).Where("id = ?", connectorID).Update("status", string(entity.TaskStatusSchedule)).Error
}

func (dao *ConnectorDAO) ListConnectorBindings(ctx context.Context, tx *gorm.DB, connectorID string) ([]entity.Connector2Kb, error) {
	var mappings []entity.Connector2Kb
	err := tx.WithContext(ctx).Where("connector_id = ?", connectorID).Find(&mappings).Error
	return mappings, err
}

func (dao *ConnectorDAO) ListSyncTaskIDs(ctx context.Context, tx *gorm.DB, connectorID, kbID string) ([]string, error) {
	var ids []string
	err := tx.WithContext(ctx).Model(&entity.SyncLogs{}).Where("connector_id = ? AND kb_id = ? AND task_type = ?", connectorID, kbID, "sync").Pluck("id", &ids).Error
	return ids, err
}

func (dao *ConnectorDAO) DeleteBindingLogs(ctx context.Context, tx *gorm.DB, connectorID, kbID string) error {
	return tx.WithContext(ctx).Where("connector_id = ? AND kb_id = ?", connectorID, kbID).Delete(&entity.SyncLogs{}).Error
}

func (dao *ConnectorDAO) ListRebuildFileMappings(ctx context.Context, tx *gorm.DB, docIDs []string) ([]entity.File2Document, error) {
	var mappings []entity.File2Document
	err := tx.WithContext(ctx).Where("document_id IN ?", docIDs).Find(&mappings).Error
	return mappings, err
}

func (dao *ConnectorDAO) DeleteRebuildTasks(ctx context.Context, tx *gorm.DB, docIDs []string) error {
	return tx.WithContext(ctx).Where("doc_id IN ?", docIDs).Delete(&entity.Task{}).Error
}

func (dao *ConnectorDAO) DeleteRebuildFileMappings(ctx context.Context, tx *gorm.DB, docIDs []string) error {
	return tx.WithContext(ctx).Where("document_id IN ?", docIDs).Delete(&entity.File2Document{}).Error
}

func (dao *ConnectorDAO) DeleteRebuildFiles(ctx context.Context, tx *gorm.DB, fileIDs []string) error {
	return tx.WithContext(ctx).Unscoped().
		Where("id IN ? AND source_type = ?", fileIDs, string(entity.FileSourceKnowledgebase)).
		Delete(&entity.File{}).Error
}

func (dao *ConnectorDAO) DeleteRebuildDocuments(ctx context.Context, tx *gorm.DB, docIDs []string) error {
	return tx.WithContext(ctx).Where("id IN ?", docIDs).Delete(&entity.Document{}).Error
}

func (dao *ConnectorDAO) SubtractRebuildCounts(ctx context.Context, tx *gorm.DB, kbID string, docNum int, tokenNum, chunkNum int64) error {
	return tx.WithContext(ctx).Model(&entity.Knowledgebase{}).
		Where("id = ?", kbID).
		Updates(map[string]interface{}{
			"doc_num":   gorm.Expr("doc_num - ?", docNum),
			"token_num": gorm.Expr("token_num - ?", tokenNum),
			"chunk_num": gorm.Expr("chunk_num - ?", chunkNum),
		}).Error
}

func (dao *ConnectorDAO) ReadConnectorStatus(ctx context.Context, tx *gorm.DB, connectorID string, lock bool) (string, error) {
	var connector entity.Connector
	query := tx.WithContext(ctx)
	if lock && tx.Dialector.Name() != "sqlite" {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if !lock {
		query = query.Select("id", "status")
	}
	err := query.Where("id = ?", connectorID).First(&connector).Error
	return connector.Status, err
}
func (dao *ConnectorDAO) LockFailedSyncTask(ctx context.Context, tx *gorm.DB, connectorID, kbID, taskID string) error {
	var task entity.SyncLogs
	query := tx.WithContext(ctx)
	if tx.Dialector.Name() != "sqlite" {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	return query.Where("id = ? AND connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?", taskID, connectorID, kbID, "sync", string(entity.TaskStatusFail)).First(&task).Error
}

func (dao *ConnectorDAO) RescheduleFailedSyncTask(ctx context.Context, tx *gorm.DB, taskID string, now time.Time) error {
	return tx.WithContext(ctx).Model(&entity.SyncLogs{}).
		Where("id = ? AND status = ?", taskID, string(entity.TaskStatusFail)).
		Updates(map[string]any{
			"status":       string(entity.TaskStatusSchedule),
			"error_msg":    "",
			"error_count":  int64(0),
			"time_started": &now,
		}).Error
}

func (dao *ConnectorDAO) GetLatestBindingLog(ctx context.Context, tx *gorm.DB, connectorID, kbID, taskType string, status entity.TaskStatus) (entity.SyncLogs, error) {
	var log entity.SyncLogs
	err := tx.WithContext(ctx).Where("connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?", connectorID, kbID, taskType, string(status)).Order("update_time DESC").First(&log).Error
	return log, err
}

func (dao *ConnectorDAO) CountRunningBindingLogs(ctx context.Context, tx *gorm.DB, connectorID, kbID, taskType string) (int64, error) {
	var n int64
	err := tx.WithContext(ctx).Model(&entity.SyncLogs{}).Where("connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?", connectorID, kbID, taskType, string(entity.TaskStatusRunning)).Count(&n).Error
	return n, err
}
