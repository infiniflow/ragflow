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

package transaction

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

const (
	connectorTaskTypeSync  = "sync"
	connectorTaskTypePrune = "prune"
)

// LinkDatasetConnectors syncs connector2kb rows for a dataset.
func LinkDatasetConnectors(ctx context.Context, db *gorm.DB, kbID string, connectors []dao.DatasetConnectorLink) ([]string, error) {
	return withDatasetConnector(ctx, db, kbID, func(tx *gorm.DB, tenantID string) ([]string, error) {
		return LinkDatasetConnectorsTx(ctx, tx, kbID, tenantID, connectors)
	})
}

// LinkDatasetConnector adds or updates one connector binding on a dataset and
// leaves every other binding alone. A dataset can hold several remote sources
// next to its local folder; replacing the whole binding set would unbind them.
func LinkDatasetConnector(ctx context.Context, db *gorm.DB, kbID string, link dao.DatasetConnectorLink) ([]string, error) {
	return withDatasetConnector(ctx, db, kbID, func(tx *gorm.DB, tenantID string) ([]string, error) {
		_, findErr := dao.NewConnectorDAO().GetBinding(ctx, tx, kbID, link.ID)
		alreadyLinked := true
		if findErr != nil {
			if !dao.IsNotFoundErr(findErr) {
				return nil, findErr
			}
			alreadyLinked = false
		}
		return linkDatasetConnectorTx(ctx, tx, kbID, tenantID, link, alreadyLinked)
	})
}

func withDatasetConnector(ctx context.Context, db *gorm.DB, kbID string, apply func(*gorm.DB, string) ([]string, error)) ([]string, error) {
	var taskIDs []string
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		kb, err := dao.NewConnectorDAO().GetValidDatasetTenant(ctx, tx, kbID)
		if err != nil {
			return err
		}
		taskIDs, err = apply(tx, kb.TenantID)
		return err
	})
	return taskIDs, err
}

// UnlinkDatasetConnector removes one connector's binding from a dataset and
// cancels its scheduled or running tasks; other bindings of the dataset stay.
func UnlinkDatasetConnector(ctx context.Context, db *gorm.DB, kbID, connectorID string) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return unlinkDatasetConnectorTx(ctx, tx, kbID, connectorID)
	})
}

// RemoveDatasetConnector removes a connector from a dataset and deletes the
// connector row in one transaction. It is the final step of removing a local
// folder source; callers run it only after that source's documents are gone.
func RemoveDatasetConnector(ctx context.Context, db *gorm.DB, kbID, connectorID string) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := unlinkDatasetConnectorTx(ctx, tx, kbID, connectorID); err != nil {
			return err
		}
		return dao.NewConnectorDAO().DeleteByID(ctx, tx, connectorID)
	})
}

func unlinkDatasetConnectorTx(ctx context.Context, tx *gorm.DB, kbID, connectorID string) error {
	// Cancel the binding's active sync_logs rows before deleting the
	// connector2kb row. Failure handling and completion lock the task row
	// before createScheduledTask locks the binding, so deleting the binding
	// first would let unbind and those paths wait on each other and deadlock.
	if err := dao.NewConnectorDAO().CancelConnectorTasks(ctx, tx, connectorID, kbID); err != nil {
		return err
	}
	return dao.NewConnectorDAO().DeleteBinding(ctx, tx, kbID, connectorID)
}

// linkDatasetConnectorTx adds or updates one binding. It is shared by the full
// reconciliation and the single-binding path so both keep the same validation,
// defaults and task scheduling.
func linkDatasetConnectorTx(ctx context.Context, tx *gorm.DB, kbID, tenantID string, connector dao.DatasetConnectorLink, alreadyLinked bool) ([]string, error) {
	autoParse := connector.AutoParse
	if autoParse == "" {
		autoParse = "1"
	}

	fullConnector, err := dao.NewConnectorDAO().GetByIDAndTenant(ctx, tx, connector.ID, tenantID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return nil, fmt.Errorf("%w: %s", dao.ErrConnectorNotAccessible, connector.ID)
		}
		return nil, err
	}

	if alreadyLinked {
		updates := map[string]any{"auto_parse": autoParse}
		if strings.TrimSpace(connector.ImportMode) != "" {
			updates["import_mode"] = strings.TrimSpace(connector.ImportMode)
		}
		if err := dao.NewConnectorDAO().UpdateBinding(ctx, tx, connector.ID, kbID, updates); err != nil {
			return nil, err
		}
		return nil, nil
	}

	importMode := strings.TrimSpace(connector.ImportMode)
	if importMode == "" {
		importMode = entity.ImportModeCopy
	}
	if err := dao.NewConnectorDAO().CreateBinding(ctx, tx, &entity.Connector2Kb{
		ID:          common.GenerateUUID(),
		ConnectorID: connector.ID,
		KbID:        kbID,
		AutoParse:   autoParse,
		ImportMode:  importMode,
	}); err != nil {
		return nil, err
	}

	identities, err := dao.LoadSyncLogIdentities(ctx, tx, connector.ID, []string{kbID})
	if err != nil {
		return nil, err
	}
	identity := identities[kbID]
	var taskIDs []string
	taskID, err := scheduleConnectorTask(ctx, tx, connector.ID, kbID, connectorTaskTypeSync, true, identity)
	if err != nil {
		return nil, err
	}
	if taskID != "" {
		taskIDs = append(taskIDs, taskID)
	}
	if dao.SyncDeletedFilesEnabled(fullConnector.Source, fullConnector.Config) {
		taskID, err = scheduleConnectorTask(ctx, tx, connector.ID, kbID, connectorTaskTypePrune, false, identity)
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
func LinkDatasetConnectorsTx(ctx context.Context, tx *gorm.DB, kbID, tenantID string, connectors []dao.DatasetConnectorLink) ([]string, error) {
	var taskIDs []string
	existing, err := dao.NewConnectorDAO().ListDatasetBindings(ctx, tx, kbID)
	if err != nil {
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
		ids, err := linkDatasetConnectorTx(ctx, tx, kbID, tenantID, connector, alreadyLinked)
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

// ScheduleConnectorTasks schedules sync and optional prune tasks for a connector.
func ScheduleConnectorTasks(ctx context.Context, db *gorm.DB, connectorID string) ([]string, error) {
	return scheduleConnector(ctx, db, connectorID, false)
}

// ScheduleLocalSourceTasks schedules only filesystem sources still active when
// the watcher runs. A running scan schedules its own successor.
func ScheduleLocalSourceTasks(ctx context.Context, db *gorm.DB, connectorID string) ([]string, error) {
	return scheduleConnector(ctx, db, connectorID, true)
}

func scheduleConnector(ctx context.Context, db *gorm.DB, connectorID string, fromWatcher bool) ([]string, error) {
	var taskIDs []string
	err := dao.RetryWrite(ctx, func() error {
		return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var err error
			taskIDs, err = scheduleConnectorInTransaction(ctx, tx, connectorID, fromWatcher)
			return err
		})
	})
	return taskIDs, err
}

func scheduleConnectorInTransaction(ctx context.Context, tx *gorm.DB, connectorID string, fromWatcher bool) ([]string, error) {
	if tx.Dialector.Name() == "sqlite" {
		// Acquire the WAL writer before reading to avoid a stale snapshot.
		if err := dao.NewConnectorDAO().LockSQLiteWriter(ctx, tx, connectorID); err != nil {
			return nil, err
		}
	}
	connector, err := dao.NewConnectorDAO().GetByID(ctx, tx, connectorID)
	if err != nil {
		if fromWatcher && dao.IsNotFoundErr(err) {
			return nil, nil
		}
		return nil, err
	}
	if fromWatcher && (connector.Source != "filesystem" || !entity.IsLocalSourceActive(connector.Status) || connector.Status == string(entity.TaskStatusRunning)) {
		return nil, nil
	}
	taskIDs, err := scheduleConnectorTasksTx(ctx, tx, connector)
	if err != nil {
		return nil, err
	}
	return taskIDs, dao.NewConnectorDAO().SetScheduled(ctx, tx, connectorID)
}

func scheduleConnectorTasksTx(ctx context.Context, tx *gorm.DB, connector *entity.Connector) ([]string, error) {
	taskIDs := []string{}
	mappings, err := dao.NewConnectorDAO().ListConnectorBindings(ctx, tx, connector.ID)
	if err != nil {
		return nil, err
	}
	kbIDs := make([]string, 0, len(mappings))
	for _, mapping := range mappings {
		kbIDs = append(kbIDs, mapping.KbID)
	}
	identities, err := dao.LoadSyncLogIdentities(ctx, tx, connector.ID, kbIDs)
	if err != nil {
		return nil, err
	}
	for _, mapping := range mappings {
		identity := identities[mapping.KbID]
		taskID, err := scheduleConnectorTask(ctx, tx, connector.ID, mapping.KbID, connectorTaskTypeSync, false, identity)
		if err != nil {
			return nil, err
		}
		if taskID != "" {
			taskIDs = append(taskIDs, taskID)
		}
		if dao.SyncDeletedFilesEnabled(connector.Source, connector.Config) {
			taskID, err = scheduleConnectorTask(ctx, tx, connector.ID, mapping.KbID, connectorTaskTypePrune, false, identity)
			if err != nil {
				return nil, err
			}
			if taskID != "" {
				taskIDs = append(taskIDs, taskID)
			}
		}
	}
	return taskIDs, nil
}

// RebuildConnector replaces old connector documents with scheduled sync tasks.
func RebuildConnector(ctx context.Context, db *gorm.DB, connector *entity.Connector, kbID string, documents []*entity.Document) ([]string, []string, error) {
	var taskIDs []string
	var oldSyncTaskIDs []string
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		oldSyncTaskIDs, err = dao.NewConnectorDAO().ListSyncTaskIDs(ctx, tx, connector.ID, kbID)
		if err != nil {
			return err
		}
		if err := dao.NewConnectorDAO().DeleteBindingLogs(ctx, tx, connector.ID, kbID); err != nil {
			return err
		}

		if err := deleteRebuildDocuments(ctx, tx, kbID, documents); err != nil {
			return err
		}

		if err := dao.NewConnectorDAO().SetScheduled(ctx, tx, connector.ID); err != nil {
			return err
		}

		taskIDs, err = createRebuildLogs(ctx, tx, connector, kbID)
		return err
	})
	return taskIDs, oldSyncTaskIDs, err
}

func deleteRebuildDocuments(ctx context.Context, tx *gorm.DB, kbID string, documents []*entity.Document) error {
	if len(documents) == 0 {
		return nil
	}
	docIDs := make([]string, 0, len(documents))
	var tokenNum, chunkNum int64
	for _, document := range documents {
		docIDs = append(docIDs, document.ID)
		tokenNum += document.TokenNum
		chunkNum += document.ChunkNum
	}

	mappings, err := dao.NewConnectorDAO().ListRebuildFileMappings(ctx, tx, docIDs)
	if err != nil {
		return err
	}
	fileIDs := rebuildFileIDs(mappings)

	if err := dao.NewConnectorDAO().DeleteRebuildTasks(ctx, tx, docIDs); err != nil {
		return err
	}
	if err := dao.NewConnectorDAO().DeleteRebuildFileMappings(ctx, tx, docIDs); err != nil {
		return err
	}
	if len(fileIDs) > 0 {
		if err := dao.NewConnectorDAO().DeleteRebuildFiles(ctx, tx, fileIDs); err != nil {
			return err
		}
	}
	if err := dao.NewConnectorDAO().DeleteRebuildDocuments(ctx, tx, docIDs); err != nil {
		return err
	}
	if err := dao.NewConnectorDAO().SubtractRebuildCounts(ctx, tx, kbID, len(docIDs), tokenNum, chunkNum); err != nil {
		return err
	}
	return nil
}

func rebuildFileIDs(mappings []entity.File2Document) []string {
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

	return fileIDs
}

func createRebuildLogs(ctx context.Context, tx *gorm.DB, connector *entity.Connector, kbID string) ([]string, error) {
	var taskIDs []string
	identities, err := dao.LoadSyncLogIdentities(ctx, tx, connector.ID, []string{kbID})
	if err != nil {
		return taskIDs, err
	}
	identity := identities[kbID]
	taskID, err := createRebuildSyncLog(ctx, tx, connector.ID, kbID, connectorTaskTypeSync, true, identity)
	if err != nil {
		return taskIDs, err
	}
	taskIDs = append(taskIDs, taskID)
	if dao.SyncDeletedFilesEnabled(connector.Source, connector.Config) {
		taskID, err = createRebuildSyncLog(ctx, tx, connector.ID, kbID, connectorTaskTypePrune, false, identity)
		if err != nil {
			return taskIDs, err
		}
		taskIDs = append(taskIDs, taskID)
	}
	return taskIDs, nil
}

// ResumeFailedSyncTask schedules one failed sync task for checkpoint resume.
// A disabled connector is refused: resuming one task must not silently
// re-enable the connector and reopen the scheduler discovery gate.
func ResumeFailedSyncTask(ctx context.Context, db *gorm.DB, connectorID, kbID, taskID string) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Fast-path enablement check; the connector is re-read under its row
		// lock below.
		status, err := dao.NewConnectorDAO().ReadConnectorStatus(ctx, tx, connectorID, false)
		if err != nil {
			return err
		}
		if status == string(entity.TaskStatusCancel) {
			return dao.ErrConnectorDisabled
		}

		if err := dao.NewConnectorDAO().LockFailedSyncTask(ctx, tx, connectorID, kbID, taskID); err != nil {
			return err
		}

		// Lock the connector after the task row, the same order as
		// cancelConnectorTasks and the worker's settlement. Re-check the
		// enablement flag now that the lock is held, so a disable that
		// committed while this transaction waited cannot be overwritten.
		status, err = dao.NewConnectorDAO().ReadConnectorStatus(ctx, tx, connectorID, true)
		if err != nil {
			return err
		}
		if status == string(entity.TaskStatusCancel) {
			return dao.ErrConnectorDisabled
		}

		now := time.Now().Local()
		if err := dao.NewConnectorDAO().RescheduleFailedSyncTask(ctx, tx, taskID, now); err != nil {
			return err
		}
		return dao.NewConnectorDAO().SetScheduled(ctx, tx, connectorID)
	})
}

func createRebuildSyncLog(ctx context.Context, tx *gorm.DB, connectorID, kbID, taskType string, reindex bool, identity dao.SyncLogIdentity) (string, error) {
	task := newScheduledSyncLog(connectorID, kbID, taskType, reindex)
	return task.ID, dao.CreateSyncLog(ctx, tx, task, identity)
}

func newScheduledSyncLog(connectorID, kbID, taskType string, reindex bool) *entity.SyncLogs {
	fromBeginning := "0"
	if reindex {
		fromBeginning = "1"
	}
	now := time.Now().Local()
	return &entity.SyncLogs{
		ID: common.GenerateToken(), ConnectorID: connectorID, KbID: kbID, TaskType: taskType,
		Status: string(entity.TaskStatusSchedule), FromBeginning: &fromBeginning, TimeStarted: &now,
	}
}

func scheduleConnectorTask(ctx context.Context, tx *gorm.DB, connectorID, kbID, taskType string, reindex bool, identity dao.SyncLogIdentity) (string, error) {
	scheduled, err := dao.NewConnectorDAO().GetLatestBindingLog(ctx, tx, connectorID, kbID, taskType, entity.TaskStatusSchedule)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	if err == nil {
		return scheduled.ID, nil
	}

	running, err := dao.NewConnectorDAO().CountRunningBindingLogs(ctx, tx, connectorID, kbID, taskType)
	if err != nil {
		return "", err
	}
	if running > 0 {
		return "", nil
	}

	var pollRangeStart *time.Time
	var totalDocsIndexed int64
	var fetchRetrySet, pollScope string
	if taskType == connectorTaskTypeSync {
		latest, err := dao.NewConnectorDAO().GetLatestBindingLog(ctx, tx, connectorID, kbID, taskType, entity.TaskStatusDone)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return "", err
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
		}
	}

	task := newScheduledSyncLog(connectorID, kbID, taskType, reindex)
	task.PollRangeStart = entity.NewFlexibleTime(pollRangeStart)
	task.PollScope = pollScope
	task.FetchRetrySet = fetchRetrySet
	task.TotalDocsIndexed = totalDocsIndexed
	return task.ID, dao.CreateSyncLog(ctx, tx, task, identity)
}
