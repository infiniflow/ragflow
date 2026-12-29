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
	"ragflow/internal/permission"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ConnectorDAO connector data access object
type ConnectorDAO struct{}

var errConnectorNotAccessible = errors.New("connector is not accessible for this tenant")

// IsConnectorNotAccessibleErr reports connector ownership mismatches.
func IsConnectorNotAccessibleErr(err error) bool {
	return errors.Is(err, errConnectorNotAccessible)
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

// LinkDatasetConnectors syncs connector2kb rows for a dataset.
func (dao *ConnectorDAO) LinkDatasetConnectors(ctx context.Context, db *gorm.DB, kbID string, connectors []DatasetConnectorLink) ([]string, error) {
	var taskIDs []string
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var kb entity.Knowledgebase
		if err := tx.WithContext(ctx).Select("tenant_id").Where("id = ? AND status = ?", kbID, string(entity.StatusValid)).First(&kb).Error; err != nil {
			return err
		}
		var err error
		taskIDs, err = dao.LinkDatasetConnectorsTx(ctx, tx, kbID, kb.TenantID, connectors)
		return err
	})
	return taskIDs, err
}

// LinkDatasetConnector adds or updates one connector binding on a dataset and
// leaves every other binding alone. A dataset can hold several remote sources
// next to its local folder; replacing the whole binding set would unbind them.
func (dao *ConnectorDAO) LinkDatasetConnector(ctx context.Context, db *gorm.DB, kbID string, link DatasetConnectorLink) ([]string, error) {
	var taskIDs []string
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var kb entity.Knowledgebase
		if err := tx.WithContext(ctx).Select("tenant_id").Where("id = ? AND status = ?", kbID, string(entity.StatusValid)).First(&kb).Error; err != nil {
			return err
		}
		var existing entity.Connector2Kb
		alreadyLinked := true
		findErr := tx.WithContext(ctx).Where("kb_id = ? AND connector_id = ?", kbID, link.ID).First(&existing).Error
		if findErr != nil {
			if !IsNotFoundErr(findErr) {
				return findErr
			}
			alreadyLinked = false
		}
		ids, err := dao.linkDatasetConnectorTx(ctx, tx, kbID, kb.TenantID, link, alreadyLinked)
		if err != nil {
			return err
		}
		taskIDs = ids
		return nil
	})
	return taskIDs, err
}

// UnlinkDatasetConnector removes one connector's binding from a dataset and
// cancels its scheduled or running tasks; other bindings of the dataset stay.
func (dao *ConnectorDAO) UnlinkDatasetConnector(ctx context.Context, db *gorm.DB, kbID, connectorID string) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return unlinkDatasetConnectorTx(ctx, tx, kbID, connectorID)
	})
}

// RemoveDatasetConnector removes a connector from a dataset and deletes the
// connector row in one transaction. It is the final step of removing a local
// folder source; callers run it only after that source's documents are gone.
func (dao *ConnectorDAO) RemoveDatasetConnector(ctx context.Context, db *gorm.DB, kbID, connectorID string) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := unlinkDatasetConnectorTx(ctx, tx, kbID, connectorID); err != nil {
			return err
		}
		return tx.WithContext(ctx).Where("id = ?", connectorID).Delete(&entity.Connector{}).Error
	})
}

// CancelConnectorTasks cancels scheduled or running tasks of one connector
// binding without removing the binding or the connector row.
func (dao *ConnectorDAO) CancelConnectorTasks(ctx context.Context, db *gorm.DB, connectorID, kbID string) error {
	return cancelConnectorBindingTasks(ctx, db, kbID, connectorID)
}

func unlinkDatasetConnectorTx(ctx context.Context, tx *gorm.DB, kbID, connectorID string) error {
	if err := tx.WithContext(ctx).Where("kb_id = ? AND connector_id = ?", kbID, connectorID).
		Delete(&entity.Connector2Kb{}).Error; err != nil {
		return err
	}
	return cancelConnectorBindingTasks(ctx, tx, kbID, connectorID)
}

func cancelConnectorBindingTasks(ctx context.Context, tx *gorm.DB, kbID, connectorID string) error {
	return tx.WithContext(ctx).Model(&entity.SyncLogs{}).
		Where("connector_id = ? AND kb_id = ? AND status IN ?", connectorID, kbID,
			[]string{string(entity.TaskStatusSchedule), string(entity.TaskStatusRunning)}).
		Update("status", string(entity.TaskStatusCancel)).Error
}

// linkDatasetConnectorTx adds or updates one binding. It is shared by the full
// reconciliation and the single-binding path so both keep the same validation,
// defaults and task scheduling.
func (dao *ConnectorDAO) linkDatasetConnectorTx(ctx context.Context, tx *gorm.DB, kbID, tenantID string, connector DatasetConnectorLink, alreadyLinked bool) ([]string, error) {
	autoParse := connector.AutoParse
	if autoParse == "" {
		autoParse = "1"
	}

	var fullConnector entity.Connector
	if err := tx.WithContext(ctx).Where("id = ? AND tenant_id = ?", connector.ID, tenantID).First(&fullConnector).Error; err != nil {
		if IsNotFoundErr(err) {
			return nil, fmt.Errorf("%w: %s", errConnectorNotAccessible, connector.ID)
		}
		return nil, err
	}

	if alreadyLinked {
		updates := map[string]any{"auto_parse": autoParse}
		if strings.TrimSpace(connector.ImportMode) != "" {
			updates["import_mode"] = strings.TrimSpace(connector.ImportMode)
		}
		if err := tx.WithContext(ctx).Model(&entity.Connector2Kb{}).
			Where("connector_id = ? AND kb_id = ?", connector.ID, kbID).
			Updates(updates).Error; err != nil {
			return nil, err
		}
		return nil, nil
	}

	importMode := strings.TrimSpace(connector.ImportMode)
	if importMode == "" {
		importMode = entity.ImportModeCopy
	}
	if err := tx.WithContext(ctx).Create(&entity.Connector2Kb{
		ID:          common.GenerateUUID(),
		ConnectorID: connector.ID,
		KbID:        kbID,
		AutoParse:   autoParse,
		ImportMode:  importMode,
	}).Error; err != nil {
		return nil, err
	}

	identities, err := loadSyncLogIdentities(ctx, tx, connector.ID, []string{kbID})
	if err != nil {
		return nil, err
	}
	identity := identities[kbID]
	var taskIDs []string
	taskID, _, _, err := scheduleConnectorTask(ctx, tx, &fullConnector, kbID, connectorTaskTypeSync, true, identity)
	if err != nil {
		return nil, err
	}
	if taskID != "" {
		taskIDs = append(taskIDs, taskID)
	}
	if SyncDeletedFilesEnabled(fullConnector.Source, fullConnector.Config) {
		taskID, _, _, err = scheduleConnectorTask(ctx, tx, &fullConnector, kbID, connectorTaskTypePrune, false, identity)
		if err != nil {
			return nil, err
		}
		if taskID != "" {
			taskIDs = append(taskIDs, taskID)
		}
	}
	return taskIDs, nil
}

// LinkDatasetConnectorsTx syncs connector2kb rows using the caller's transaction.
func (dao *ConnectorDAO) LinkDatasetConnectorsTx(ctx context.Context, tx *gorm.DB, kbID, tenantID string, connectors []DatasetConnectorLink) ([]string, error) {
	var taskIDs []string
	var existing []entity.Connector2Kb
	if err := tx.WithContext(ctx).Where("kb_id = ?", kbID).Find(&existing).Error; err != nil {
		return nil, err
	}

	oldConnectorIDs := make(map[string]entity.Connector2Kb, len(existing))
	for _, row := range existing {
		oldConnectorIDs[row.ConnectorID] = row
	}

	nextConnectorIDs := make(map[string]struct{}, len(connectors))
	for _, connector := range connectors {
		nextConnectorIDs[connector.ID] = struct{}{}
		_, alreadyLinked := oldConnectorIDs[connector.ID]
		ids, err := dao.linkDatasetConnectorTx(ctx, tx, kbID, tenantID, connector, alreadyLinked)
		if err != nil {
			return nil, err
		}
		taskIDs = append(taskIDs, ids...)
	}

	for connectorID := range oldConnectorIDs {
		if _, ok := nextConnectorIDs[connectorID]; ok {
			continue
		}
		if err := unlinkDatasetConnectorTx(ctx, tx, kbID, connectorID); err != nil {
			return nil, err
		}
	}

	return taskIDs, nil
}

// ListDocumentsBySourceType lists every document one connector source type
// produced, across all datasets. Removing a source uses it so documents linked
// into another dataset go with the source instead of keeping a dead source_type.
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

// UpdateByID update connector by ID
func (dao *ConnectorDAO) UpdateByID(ctx context.Context, db *gorm.DB, id string, updates map[string]interface{}) error {
	if _, changesConfig := updates["config"]; !changesConfig {
		return db.WithContext(ctx).Model(&entity.Connector{}).Where("id = ?", id).Updates(updates).Error
	}
	return WithConnectorRevisionLock(ctx, db, id, -1, func(tx *gorm.DB, connector *entity.Connector) error {
		values := make(map[string]interface{}, len(updates)+1)
		for key, value := range updates {
			values[key] = value
		}
		if nextConfig, ok := connectorConfigMap(values["config"]); ok {
			values["config"] = prepareConnectorConfigUpdate(connector, nextConfig)
		}
		values["config_revision"] = connector.ConfigRevision + 1
		return tx.Model(&entity.Connector{}).Where("id = ?", id).Updates(values).Error
	})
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

// ScheduleConnectorTasks schedules sync and optional prune tasks for a connector.
func (dao *ConnectorDAO) ScheduleConnectorTasks(ctx context.Context, db *gorm.DB, connectorID string) ([]string, error) {
	taskIDs, _, err := dao.scheduleConnectorTasks(ctx, db, connectorID, false)
	return taskIDs, err
}

// ScheduleConnectorTasksWithPromoted schedules sync and optional prune tasks
// for a connector and also returns any queued sync task IDs that were promoted
// from incremental to full scan so the caller can invalidate stale checkpoints.
func (dao *ConnectorDAO) ScheduleConnectorTasksWithPromoted(ctx context.Context, db *gorm.DB, connectorID string) ([]string, []string, error) {
	return dao.scheduleConnectorTasks(ctx, db, connectorID, false)
}

// ScheduleConnectorTasksFromBeginning schedules the connector's sync tasks as
// full scans, ignoring the waterline of earlier successful syncs. It is used
// when an edit changed what the connector scans.
func (dao *ConnectorDAO) ScheduleConnectorTasksFromBeginning(ctx context.Context, db *gorm.DB, connectorID string) ([]string, error) {
	taskIDs, _, err := dao.scheduleConnectorTasks(ctx, db, connectorID, true)
	return taskIDs, err
}

func (dao *ConnectorDAO) scheduleConnectorTasks(ctx context.Context, db *gorm.DB, connectorID string, fromBeginning bool) ([]string, []string, error) {
	var taskIDs []string
	var promotedTaskIDs []string
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var connector entity.Connector
		if err := tx.WithContext(ctx).Where("id = ?", connectorID).First(&connector).Error; err != nil {
			return err
		}
		scheduledRevision := connector.ConfigRevision
		ids, promoted, satisfiedKBIDs, err := dao.scheduleConnectorTasksTx(ctx, tx, &connector, fromBeginning)
		if err != nil {
			return err
		}
		taskIDs = ids
		promotedTaskIDs = promoted
		if err := tx.WithContext(ctx).Model(&entity.Connector{}).
			Where("id = ?", connectorID).
			Update("status", string(entity.TaskStatusSchedule)).Error; err != nil {
			return err
		}
		return updatePendingConfluenceFullBackfill(ctx, tx, connector.ID, scheduledRevision, satisfiedKBIDs)
	})
	return taskIDs, promotedTaskIDs, err
}

// ScheduleLocalSourceTasks is ScheduleConnectorTasks for background watcher
// work. It checks inside the same transaction that the connector is still a
// filesystem source in an active state, so a debounced change queued before
// the user disabled or removed the source cannot resurrect it. Explicit enable
// operations keep calling ScheduleConnectorTasks.
func (dao *ConnectorDAO) ScheduleLocalSourceTasks(ctx context.Context, db *gorm.DB, connectorID string) ([]string, error) {
	var taskIDs []string
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var connector entity.Connector
		if err := tx.WithContext(ctx).Where("id = ?", connectorID).First(&connector).Error; err != nil {
			if IsNotFoundErr(err) {
				return nil
			}
			return err
		}
		if connector.Source != "filesystem" || !localSourceScheduleStatus(connector.Status) {
			return nil
		}
		if connector.Status == string(entity.TaskStatusRunning) {
			// A scan is already running; it schedules its successor when done.
			return nil
		}
		ids, _, _, err := dao.scheduleConnectorTasksTx(ctx, tx, &connector, false)
		if err != nil {
			return err
		}
		taskIDs = ids
		return tx.WithContext(ctx).Model(&entity.Connector{}).
			Where("id = ?", connectorID).
			Update("status", string(entity.TaskStatusSchedule)).Error
	})
	return taskIDs, err
}

func localSourceScheduleStatus(status string) bool {
	status = strings.TrimSpace(status)
	return status == string(entity.TaskStatusSchedule) ||
		strings.EqualFold(status, "SCHEDULE") ||
		status == string(entity.TaskStatusFail) ||
		status == string(entity.TaskStatusRunning)
}

func (dao *ConnectorDAO) scheduleConnectorTasksTx(ctx context.Context, tx *gorm.DB, connector *entity.Connector, fromBeginning bool) ([]string, []string, []string, error) {
	taskIDs := []string{}
	promotedTaskIDs := []string{}
	satisfiedKBIDs := []string{}
	var mappings []entity.Connector2Kb
	if err := tx.WithContext(ctx).Where("connector_id = ?", connector.ID).Find(&mappings).Error; err != nil {
		return nil, nil, nil, err
	}
	kbIDs := make([]string, 0, len(mappings))
	for _, mapping := range mappings {
		kbIDs = append(kbIDs, mapping.KbID)
	}
	identities, err := loadSyncLogIdentities(ctx, tx, connector.ID, kbIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, mapping := range mappings {
		identity := identities[mapping.KbID]
		taskID, promoted, fullScheduled, err := scheduleConnectorTask(ctx, tx, connector, mapping.KbID, connectorTaskTypeSync, fromBeginning, identity)
		if err != nil {
			return nil, nil, nil, err
		}
		if taskID != "" {
			taskIDs = append(taskIDs, taskID)
		}
		if promoted && taskID != "" {
			promotedTaskIDs = append(promotedTaskIDs, taskID)
		}
		if fullScheduled {
			satisfiedKBIDs = append(satisfiedKBIDs, mapping.KbID)
		}
		if SyncDeletedFilesEnabled(connector.Source, connector.Config) {
			taskID, _, _, err = scheduleConnectorTask(ctx, tx, connector, mapping.KbID, connectorTaskTypePrune, false, identity)
			if err != nil {
				return nil, nil, nil, err
			}
			if taskID != "" {
				taskIDs = append(taskIDs, taskID)
			}
		}
	}
	return taskIDs, promotedTaskIDs, satisfiedKBIDs, nil
}

// Connector2KBExists reports whether the connector is bound to the knowledge base.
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

// RebuildConnector replaces old connector documents with scheduled sync tasks.
func (dao *ConnectorDAO) RebuildConnector(ctx context.Context, db *gorm.DB, connector *entity.Connector, kbID string, documents []*entity.Document) ([]string, []string, error) {
	var taskIDs []string
	var oldSyncTaskIDs []string
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.WithContext(ctx).Model(&entity.SyncLogs{}).
			Where("connector_id = ? AND kb_id = ? AND task_type = ?", connector.ID, kbID, connectorTaskTypeSync).
			Pluck("id", &oldSyncTaskIDs).Error; err != nil {
			return err
		}
		if err := tx.WithContext(ctx).Where("connector_id = ? AND kb_id = ?", connector.ID, kbID).Delete(&entity.SyncLogs{}).Error; err != nil {
			return err
		}

		if len(documents) > 0 {
			docIDs := make([]string, 0, len(documents))
			var tokenNum int64
			var chunkNum int64
			for _, document := range documents {
				docIDs = append(docIDs, document.ID)
				tokenNum += document.TokenNum
				chunkNum += document.ChunkNum
			}

			var mappings []entity.File2Document
			if err := tx.WithContext(ctx).Where("document_id IN ?", docIDs).Find(&mappings).Error; err != nil {
				return err
			}
			fileIDs := make([]string, 0, len(mappings))
			seenFileIDs := make(map[string]struct{}, len(mappings))
			for _, mapping := range mappings {
				if mapping.FileID == nil || *mapping.FileID == "" {
					continue
				}
				if _, ok := seenFileIDs[*mapping.FileID]; ok {
					continue
				}
				seenFileIDs[*mapping.FileID] = struct{}{}
				fileIDs = append(fileIDs, *mapping.FileID)
			}

			if err := tx.WithContext(ctx).Where("doc_id IN ?", docIDs).Delete(&entity.Task{}).Error; err != nil {
				return err
			}
			if err := tx.WithContext(ctx).Where("document_id IN ?", docIDs).Delete(&entity.File2Document{}).Error; err != nil {
				return err
			}
			if len(fileIDs) > 0 {
				if err := tx.WithContext(ctx).Unscoped().
					Where("id IN ? AND source_type = ?", fileIDs, string(entity.FileSourceKnowledgebase)).
					Delete(&entity.File{}).Error; err != nil {
					return err
				}
			}
			if err := tx.WithContext(ctx).Where("id IN ?", docIDs).Delete(&entity.Document{}).Error; err != nil {
				return err
			}
			if err := tx.WithContext(ctx).Model(&entity.Knowledgebase{}).
				Where("id = ?", kbID).
				Updates(map[string]interface{}{
					"doc_num":   gorm.Expr("doc_num - ?", len(docIDs)),
					"token_num": gorm.Expr("token_num - ?", tokenNum),
					"chunk_num": gorm.Expr("chunk_num - ?", chunkNum),
				}).Error; err != nil {
				return err
			}
		}

		if err := tx.WithContext(ctx).Model(&entity.Connector{}).
			Where("id = ?", connector.ID).
			Update("status", string(entity.TaskStatusSchedule)).Error; err != nil {
			return err
		}

		identities, err := loadSyncLogIdentities(ctx, tx, connector.ID, []string{kbID})
		if err != nil {
			return err
		}
		identity := identities[kbID]
		taskID, err := createRebuildSyncLog(ctx, tx, connector.ID, kbID, connectorTaskTypeSync, true, identity)
		if err != nil {
			return err
		}
		taskIDs = append(taskIDs, taskID)
		if SyncDeletedFilesEnabled(connector.Source, connector.Config) {
			taskID, err = createRebuildSyncLog(ctx, tx, connector.ID, kbID, connectorTaskTypePrune, false, identity)
			if err != nil {
				return err
			}
			taskIDs = append(taskIDs, taskID)
		}
		return nil
	})
	return taskIDs, oldSyncTaskIDs, err
}

// ErrConnectorDisabled is returned when a task command targets a connector
// the user has disabled (status CANCEL).
var ErrConnectorDisabled = errors.New("connector is disabled")

// ResumeFailedSyncTask schedules one failed sync task for checkpoint resume.
// A disabled connector is refused: resuming one task must not silently
// re-enable the connector and reopen the scheduler discovery gate.
func (dao *ConnectorDAO) ResumeFailedSyncTask(ctx context.Context, db *gorm.DB, connectorID, kbID, taskID string) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Fast-path enablement check; the connector is re-read under its row
		// lock below.
		var connector entity.Connector
		if err := tx.WithContext(ctx).Select("id", "status").Where("id = ?", connectorID).First(&connector).Error; err != nil {
			return err
		}
		if connector.Status == string(entity.TaskStatusCancel) {
			return ErrConnectorDisabled
		}

		var task entity.SyncLogs
		query := tx.WithContext(ctx)
		if tx.Dialector.Name() != "sqlite" {
			query = query.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := query.
			Where("id = ? AND connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?", taskID, connectorID, kbID, connectorTaskTypeSync, string(entity.TaskStatusFail)).
			First(&task).Error; err != nil {
			return err
		}

		// Lock the connector after the task row, the same order as
		// cancelConnectorTasks and the worker's settlement. Re-check the
		// enablement flag now that the lock is held, so a disable that
		// committed while this transaction waited cannot be overwritten.
		connQuery := tx.WithContext(ctx)
		if tx.Dialector.Name() != "sqlite" {
			connQuery = connQuery.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := connQuery.Where("id = ?", connectorID).First(&connector).Error; err != nil {
			return err
		}
		if connector.Status == string(entity.TaskStatusCancel) {
			return ErrConnectorDisabled
		}

		now := time.Now().Local()
		if err := tx.WithContext(ctx).Model(&entity.SyncLogs{}).
			Where("id = ? AND status = ?", taskID, string(entity.TaskStatusFail)).
			Updates(map[string]any{
				"status":       string(entity.TaskStatusSchedule),
				"error_msg":    "",
				"error_count":  int64(0),
				"time_started": &now,
			}).Error; err != nil {
			return err
		}
		return tx.WithContext(ctx).Model(&entity.Connector{}).
			Where("id = ?", connectorID).
			Update("status", string(entity.TaskStatusSchedule)).Error
	})
}

const (
	connectorTaskTypeSync  = "sync"
	connectorTaskTypePrune = "prune"
)

func createRebuildSyncLog(ctx context.Context, tx *gorm.DB, connectorID, kbID, taskType string, reindex bool, identity syncLogIdentity) (string, error) {
	fromBeginning := "0"
	if reindex {
		fromBeginning = "1"
	}
	now := time.Now().Local()
	taskID := common.GenerateToken()
	return taskID, createSyncLog(ctx, tx, &entity.SyncLogs{
		ID:               taskID,
		ConnectorID:      connectorID,
		KbID:             kbID,
		TaskType:         taskType,
		Status:           string(entity.TaskStatusSchedule),
		FromBeginning:    &fromBeginning,
		TimeStarted:      &now,
		ErrorMsg:         "",
		TotalDocsIndexed: 0,
	}, identity)
}

func scheduleConnectorTask(ctx context.Context, tx *gorm.DB, connector *entity.Connector, kbID, taskType string, reindex bool, identity syncLogIdentity) (string, bool, bool, error) {
	connectorID := connector.ID
	if taskType == connectorTaskTypeSync && confluencePendingBackfillForKB(connector, kbID) {
		// A scope change was saved but this dataset has not had its full scan
		// scheduled yet. Force a full scan until it is scheduled.
		reindex = true
	}
	const maxPromotionAttempts = 2
	for attempt := 0; attempt < maxPromotionAttempts; attempt++ {
		var scheduled entity.SyncLogs
		err := tx.WithContext(ctx).
			Where("connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?", connectorID, kbID, taskType, string(entity.TaskStatusSchedule)).
			Order("update_time DESC").
			First(&scheduled).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return "", false, false, err
		}
		if err != nil {
			break
		}
		if reindex && taskType == connectorTaskTypeSync && (scheduled.FromBeginning == nil || strings.TrimSpace(*scheduled.FromBeginning) != "1") {
			// A full scan is required but the queued task is incremental.
			// Widen it instead of reporting the full scan as scheduled.
			result := tx.WithContext(ctx).Model(&entity.SyncLogs{}).
				Where("id = ? AND status = ?", scheduled.ID, string(entity.TaskStatusSchedule)).
				Updates(map[string]any{"from_beginning": "1", "poll_range_start": nil, "create_time": time.Now().UnixMilli()})
			if result.Error != nil {
				return "", false, false, result.Error
			}
			if result.RowsAffected == 0 {
				// A worker claimed or settled the row after the lookup; retry
				// to observe the current state rather than reporting success.
				if attempt+1 < maxPromotionAttempts {
					continue
				}
				return "", false, false, fmt.Errorf("scheduled sync task %s changed state before full-scan promotion", scheduled.ID)
			}
			return scheduled.ID, true, true, nil
		}
		isFull := taskType == connectorTaskTypeSync && scheduled.FromBeginning != nil && strings.TrimSpace(*scheduled.FromBeginning) == "1"
		return scheduled.ID, false, isFull, nil
	}

	var running int64
	if err := tx.WithContext(ctx).Model(&entity.SyncLogs{}).
		Where("connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?", connectorID, kbID, taskType, string(entity.TaskStatusRunning)).
		Count(&running).Error; err != nil {
		return "", false, false, err
	}
	if running > 0 {
		return "", false, false, nil
	}

	var pollRangeStart *time.Time
	var totalDocsIndexed int64
	var fetchRetrySet, pollScope string
	if taskType == connectorTaskTypeSync {
		var latest entity.SyncLogs
		err := tx.WithContext(ctx).Where("connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?", connectorID, kbID, taskType, string(entity.TaskStatusDone)).
			Order("update_time DESC").
			First(&latest).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return "", false, false, err
		}
		if err == nil {
			totalDocsIndexed = latest.TotalDocsIndexed
			// A reschedule cancels the pending task, so the retry set it carried
			// is only reachable through the completed row it came from. Copying
			// it here keeps a failed fetch from being dropped by the reschedule.
			fetchRetrySet = latest.FetchRetrySet
			if latest.PollRangeEnd != nil {
				pollRangeEnd := latest.PollRangeEnd.Time()
				pollRangeStart = &pollRangeEnd
				pollScope = latest.PollScope
			}
			if connector.Source == confluenceConnectorSource && !reindex {
				// A full scan scheduled after the last successful sync (for
				// example after the Confluence scope changed) may have been
				// canceled or failed before it finished. Its scope is then
				// still unscanned, so the older waterline must not be reused.
				pending, err := unfinishedFullSyncAfter(ctx, tx, connectorID, kbID, &latest)
				if err != nil {
					return "", false, false, err
				}
				if pending {
					reindex = true
				}
			}
		}
	}

	fromBeginning := "0"
	if reindex {
		fromBeginning = "1"
		pollRangeStart = nil
	}
	now := time.Now().Local()
	taskID := common.GenerateToken()
	if err := createSyncLog(ctx, tx, &entity.SyncLogs{
		ID:               taskID,
		ConnectorID:      connectorID,
		KbID:             kbID,
		TaskType:         taskType,
		Status:           string(entity.TaskStatusSchedule),
		FromBeginning:    &fromBeginning,
		PollRangeStart:   entity.NewFlexibleTime(pollRangeStart),
		PollScope:        pollScope,
		TimeStarted:      &now,
		ErrorMsg:         "",
		FetchRetrySet:    fetchRetrySet,
		TotalDocsIndexed: totalDocsIndexed,
	}, identity); err != nil {
		return "", false, false, err
	}
	return taskID, false, taskType == connectorTaskTypeSync && reindex, nil
}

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

// ListLinkedSyncTasksByConnectorIDs loads the linked log IDs for the supplied connectors.
func (dao *ConnectorDAO) ListLinkedSyncTasksByConnectorIDs(ctx context.Context, db *gorm.DB, connectorIDs []string, datasetID string) ([]entity.SyncLogs, error) {
	var tasks []entity.SyncLogs
	for batch := range slices.Chunk(connectorIDs, 500) {
		var rows []entity.SyncLogs
		query := db.WithContext(ctx).Model(&entity.SyncLogs{}).
			Select("sync_logs.id, sync_logs.connector_id").
			Where("sync_logs.connector_id IN ?", batch).
			Where("EXISTS (SELECT 1 FROM connector2kb JOIN knowledgebase ON knowledgebase.id = connector2kb.kb_id WHERE connector2kb.connector_id = sync_logs.connector_id AND connector2kb.kb_id = sync_logs.kb_id)")
		if datasetID != "" {
			query = query.Where("sync_logs.kb_id = ?", datasetID)
		}
		if err := query.Find(&rows).Error; err != nil {
			return nil, err
		}
		tasks = append(tasks, rows...)
	}
	return tasks, nil
}

// ListLogsByTaskIDs returns logs only for authorized sync task IDs.
func (dao *ConnectorDAO) ListLogsByTaskIDs(ctx context.Context, db *gorm.DB, taskIDs []string, datasetID string, offset, limit int) ([]*entity.ConnectorSyncLog, int64, error) {
	if len(taskIDs) == 0 {
		return []*entity.ConnectorSyncLog{}, 0, nil
	}
	return dao.listLogs(ctx, db, func(query *gorm.DB) *gorm.DB {
		return query.Where("sync_logs.id IN ?", taskIDs)
	}, datasetID, offset, limit)
}

// ListLogsByQueryScope filters linked logs before counting and paginating.
func (dao *ConnectorDAO) ListLogsByQueryScope(ctx context.Context, db *gorm.DB, scope permission.QueryScope, datasetID string, offset, limit int) ([]*entity.ConnectorSyncLog, int64, error) {
	return dao.listLogs(ctx, db, scope.Apply, datasetID, offset, limit)
}

func (dao *ConnectorDAO) listLogs(ctx context.Context, db *gorm.DB, applyScope func(*gorm.DB) *gorm.DB, datasetID string, offset, limit int) ([]*entity.ConnectorSyncLog, int64, error) {
	baseQuery := db.WithContext(ctx).Model(&entity.SyncLogs{}).
		Joins("JOIN connector ON sync_logs.connector_id = connector.id").
		Joins("JOIN connector2kb ON sync_logs.connector_id = connector2kb.connector_id AND sync_logs.kb_id = connector2kb.kb_id").
		Joins("JOIN knowledgebase ON sync_logs.kb_id = knowledgebase.id")
	baseQuery = applyScope(baseQuery)

	if datasetID != "" {
		baseQuery = baseQuery.Where("sync_logs.kb_id = ?", datasetID)
	}

	var total int64
	if err := baseQuery.Distinct("sync_logs.id").Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var logs []*entity.ConnectorSyncLog
	query := baseQuery.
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
	err := query.Scan(&logs).Error
	if err != nil {
		return nil, 0, err
	}

	return logs, total, nil
}

const confluenceConnectorSource = "confluence"

// unfinishedFullSyncAfter reports whether a from-beginning sync task was created
// after latestDone and ended without completing (canceled or failed).
func unfinishedFullSyncAfter(ctx context.Context, tx *gorm.DB, connectorID, kbID string, latestDone *entity.SyncLogs) (bool, error) {
	if latestDone.CreateTime == nil {
		return false, nil
	}
	var count int64
	err := tx.WithContext(ctx).Model(&entity.SyncLogs{}).
		Where("connector_id = ? AND kb_id = ? AND task_type = ? AND from_beginning = ? AND status IN ? AND create_time > ?",
			connectorID, kbID, connectorTaskTypeSync, "1",
			[]string{string(entity.TaskStatusCancel), string(entity.TaskStatusFail)},
			*latestDone.CreateTime).
		Count(&count).Error
	return count > 0, err
}

// ConnectorConfigFlag reports a boolean connector config value.
func ConnectorConfigFlag(config map[string]interface{}, key string) bool {
	return connectorConfigBool(config, key)
}

// GetByIDForUpdate serializes config changes with identity publication and pruning.
func (dao *ConnectorDAO) GetByIDForUpdate(ctx context.Context, tx *gorm.DB, id string) (*entity.Connector, error) {
	query := tx.WithContext(ctx)
	if tx.Dialector.Name() == "sqlite" {
		// Acquire the WAL writer before reading the revision. All guarded
		// publication and cleanup writes now use this same transaction.
		if err := query.Exec("UPDATE connector SET id = id WHERE id = ?", id).Error; err != nil {
			return nil, err
		}
	} else {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	return dao.GetByID(ctx, query, id)
}

// WithConnectorRevisionLock holds only metadata work, never remote inventory or export.
// A negative revision is reserved for a config writer that reads the latest revision.
func WithConnectorRevisionLock(ctx context.Context, db *gorm.DB, id string, revision int64, apply func(*gorm.DB, *entity.Connector) error) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		connector, err := NewConnectorDAO().GetByIDForUpdate(ctx, tx, id)
		if err != nil {
			return err
		}
		if revision >= 0 && connector.ConfigRevision != revision {
			return fmt.Errorf("connector configuration changed: expected revision %d, got %d", revision, connector.ConfigRevision)
		}
		return apply(tx, connector)
	})
}
