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

package syncer

import (
	"errors"
	"testing"
	"time"

	"ragflow/internal/common"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service"
	syncerconnector "ragflow/internal/syncer/connector"
	connectormock "ragflow/internal/syncer/connector/mock"

	"gorm.io/gorm"
)

func settleTaskRunning(t *testing.T, db *gorm.DB, taskID, connectorID string) {
	t.Helper()
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", taskID).Updates(map[string]any{
		"status":           dao.SyncStatusRunning,
		"claim_token":      "settle-test-" + taskID,
		"claim_expires_at": time.Now().Add(time.Hour),
	}).Error; err != nil {
		t.Fatalf("mark task running: %v", err)
	}
	if err := db.Model(&entity.Connector{}).Where("id = ?", connectorID).Update("status", dao.SyncStatusRunning).Error; err != nil {
		t.Fatalf("mark connector running: %v", err)
	}
}

func assertScheduledTaskListed(t *testing.T, taskDAO *dao.SyncTaskDAO, taskID string) {
	t.Helper()
	tasks, err := taskDAO.ListScheduledTasks(t.Context(), 10, nil)
	if err != nil {
		t.Fatalf("list scheduled tasks: %v", err)
	}
	for _, task := range tasks {
		if task.ID == taskID {
			return
		}
	}
	t.Fatalf("scheduled task %s is not discoverable: %+v", taskID, tasks)
}

func assertConnectorStatus(t *testing.T, db *gorm.DB, connectorID, want string) {
	t.Helper()
	var connector entity.Connector
	if err := db.First(&connector, "id = ?", connectorID).Error; err != nil {
		t.Fatalf("load connector: %v", err)
	}
	if connector.Status != want {
		t.Fatalf("connector status = %s, want %s", connector.Status, want)
	}
}

// TestCompleteSyncTaskReuseKeepsConnectorDiscoverable covers the scheduler
// counterexample: completing task A while a reused SCHEDULE task already exists
// must not leave the connector DONE and hide that task from the startup scan.
func TestCompleteSyncTaskReuseKeepsConnectorDiscoverable(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	insertSyncLog(t, db, "conn-1", "kb-1", "task-reuse", dao.TaskTypeSync)
	settleTaskRunning(t, db, "task-1", "conn-1")
	now := time.Now()
	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{{
		Documents: []syncerconnector.SourceDocument{{SourceID: "source-1", Blob: []byte("x"), UpdatedAt: now}},
	}}}

	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	worker := NewTaskWorker(
		make(chan TaskEnvelope, 1),
		taskDAO,
		taskService,
		newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), &fakeSink{}, nil, fakeStore{}),
		NewConnectorLock(),
	)
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})

	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load completed task: %v", err)
	}
	if task.Status != dao.SyncStatusDone {
		t.Fatalf("task status = %s, want done", task.Status)
	}
	assertConnectorStatus(t, db, "conn-1", dao.SyncStatusSchedule)
	assertScheduledTaskListed(t, taskDAO, "task-reuse")
}

// TestHandleTransientFailureExhaustionKeepsSiblingDiscoverable covers a failed
// KB exhausting its retry budget while another KB of the same connector still
// has SCHEDULE work.
func TestHandleTransientFailureExhaustionKeepsSiblingDiscoverable(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	insertKnowledgebaseMapping(t, db, "conn-1", "kb-2")
	insertSyncLog(t, db, "conn-1", "kb-2", "task-sibling", dao.TaskTypeSync)
	settleTaskRunning(t, db, "task-1", "conn-1")

	taskDAO := dao.NewSyncTaskDAO(db)
	_, failed, err := taskDAO.HandleTransientFailure(t.Context(), "task-1", "conn-1", "settle-test-task-1", "boom", "transient", 1)
	if err != nil {
		t.Fatalf("handle transient failure: %v", err)
	}
	if !failed {
		t.Fatal("failed = false, want true after the retry budget is exhausted")
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load failed task: %v", err)
	}
	if task.Status != dao.SyncStatusFail {
		t.Fatalf("task status = %s, want fail", task.Status)
	}
	assertConnectorStatus(t, db, "conn-1", dao.SyncStatusSchedule)
	assertScheduledTaskListed(t, taskDAO, "task-sibling")
}

// TestCompletePruneTaskWithoutChainingKeepsSiblingDiscoverable covers a prune
// task completing without a chained prune while a sibling SCHEDULE task remains.
func TestCompletePruneTaskWithoutChainingKeepsSiblingDiscoverable(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypePrune)
	insertKnowledgebaseMapping(t, db, "conn-1", "kb-2")
	insertSyncLog(t, db, "conn-1", "kb-2", "task-sibling", dao.TaskTypeSync)
	settleTaskRunning(t, db, "task-1", "conn-1")
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").
		Update("config", entity.ConnectorConfig{"sync_deleted_files": false}).Error; err != nil {
		t.Fatalf("disable prune chaining: %v", err)
	}

	taskDAO := dao.NewSyncTaskDAO(db)
	taskContext, err := taskDAO.GetTaskContext(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("get task context: %v", err)
	}
	nextTaskID, err := taskDAO.CompletePruneTask(t.Context(), taskContext, 2)
	if err != nil {
		t.Fatalf("complete prune task: %v", err)
	}
	if nextTaskID != "" {
		t.Fatalf("next task = %q, want none when chaining is disabled", nextTaskID)
	}
	assertConnectorStatus(t, db, "conn-1", dao.SyncStatusSchedule)
	assertScheduledTaskListed(t, taskDAO, "task-sibling")
}

// TestContextLoadFailureSettlesConnectorFromTaskRow covers the worker path that
// fails a claimed task after its context can no longer be loaded. The connector
// must be resolved from the task row instead of being left RUNNING.
func TestContextLoadFailureSettlesConnectorFromTaskRow(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, nil, nil)

	// Let the claim load the mapping, then fail only the worker's own reload.
	// The claim commits and the worker settles the task with that token.
	const cbName = "test:fail_worker_context_load_settle"
	mappingQueries := 0
	if err := db.Callback().Query().Before("gorm:query").Register(cbName, func(tx *gorm.DB) {
		if tx.Statement.Table != "connector2kb" {
			return
		}
		mappingQueries++
		if mappingQueries == 3 {
			tx.AddError(errors.New("simulated connector2kb load failure"))
		}
	}); err != nil {
		t.Fatalf("register query callback: %v", err)
	}
	t.Cleanup(func() { _ = db.Callback().Query().Remove(cbName) })

	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1", Handle: &fakeTaskHandle{msg: common.TaskMessage{TaskID: "task-1", TaskType: common.TaskTypeSyncer}}})

	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load failed task: %v", err)
	}
	if task.Status != dao.SyncStatusFail {
		t.Fatalf("task status = %s, want fail", task.Status)
	}
	assertConnectorStatus(t, db, "conn-1", dao.SyncStatusFail)
}
