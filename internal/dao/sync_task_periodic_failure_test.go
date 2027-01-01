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
	"strings"
	"testing"
	"time"

	"ragflow/internal/entity"

	"gorm.io/gorm"
)

// UnbindConnectorForTest is set by the external test package because
// internal/transaction imports internal/dao.
var UnbindConnectorForTest func(context.Context, *gorm.DB, string, string) error

type periodicFailureOpts struct {
	taskType      string
	refreshFreq   int64
	pruneFreq     int64
	pruneEnabled  bool
	connectorStat string
	fromBeginning string
	pollStart     *time.Time
	dropBinding   bool
}

func seedPeriodicFailureFixture(t *testing.T, db *gorm.DB, o periodicFailureOpts) {
	t.Helper()
	if err := db.AutoMigrate(&entity.Connector2Kb{}); err != nil {
		t.Fatalf("migrate connector links: %v", err)
	}
	config := entity.ConnectorConfig{}
	if o.pruneEnabled {
		config["sync_deleted_files"] = true
	}
	status := o.connectorStat
	if status == "" {
		status = SyncStatusRunning
	}
	connector := entity.Connector{
		ID: "conn-1", TenantID: "tenant-1", Name: "connector", Source: "s3",
		Status: status, Config: config, RefreshFreq: o.refreshFreq, PruneFreq: o.pruneFreq,
	}
	if err := db.Create(&connector).Error; err != nil {
		t.Fatalf("seed connector: %v", err)
	}
	if err := db.Create(&entity.Knowledgebase{ID: "kb-1", TenantID: "tenant-1", Name: "dataset"}).Error; err != nil {
		t.Fatalf("seed knowledgebase: %v", err)
	}
	if !o.dropBinding {
		if err := db.Create(&entity.Connector2Kb{ID: "link-1", ConnectorID: "conn-1", KbID: "kb-1"}).Error; err != nil {
			t.Fatalf("seed binding: %v", err)
		}
	}
	fromBeginning := o.fromBeginning
	if fromBeginning == "" {
		fromBeginning = "0"
	}
	task := entity.SyncLogs{
		ID: "task-1", ConnectorID: "conn-1", KbID: "kb-1", TaskType: o.taskType,
		Status: SyncStatusRunning, FromBeginning: &fromBeginning, TotalDocsIndexed: 7,
		PollRangeStart: entity.NewFlexibleTime(o.pollStart),
	}
	if err := db.Create(&task).Error; err != nil {
		t.Fatalf("seed task: %v", err)
	}
}

func scheduledRounds(t *testing.T, db *gorm.DB, taskType string) []entity.SyncLogs {
	t.Helper()
	var rows []entity.SyncLogs
	if err := db.Where("connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?", "conn-1", "kb-1", taskType, SyncStatusSchedule).
		Find(&rows).Error; err != nil {
		t.Fatalf("load scheduled rounds: %v", err)
	}
	return rows
}

func exhaustRetries(t *testing.T, db *gorm.DB) (bool, string) {
	t.Helper()
	_, failed, nextTaskID, err := NewSyncTaskDAO(db).HandleTransientFailure(context.Background(), "task-1", "conn-1", "source unavailable", "transient", 1)
	if err != nil {
		t.Fatalf("HandleTransientFailure: %v", err)
	}
	return failed, nextTaskID
}

func TestPeriodicSyncExhaustionSchedulesNextRound(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	start := time.Date(2026, 12, 1, 8, 0, 0, 0, time.Local)
	seedPeriodicFailureFixture(t, db, periodicFailureOpts{taskType: TaskTypeSync, refreshFreq: 30, pollStart: &start})

	failed, nextTaskID := exhaustRetries(t, db)
	if !failed {
		t.Fatal("failed = false, want true after the retry budget is exhausted")
	}
	var failedTask entity.SyncLogs
	if err := db.Where("id = ?", "task-1").First(&failedTask).Error; err != nil {
		t.Fatalf("load failed task: %v", err)
	}
	if failedTask.Status != SyncStatusFail {
		t.Fatalf("failed round status = %s, want fail (kept in sync history)", failedTask.Status)
	}
	rounds := scheduledRounds(t, db, TaskTypeSync)
	if len(rounds) != 1 {
		t.Fatalf("scheduled rounds = %d, want 1 so periodic sync continues after a temporary outage", len(rounds))
	}
	next := rounds[0]
	if nextTaskID == "" || next.ID != nextTaskID {
		t.Fatalf("returned next task = %q, want scheduled round %q", nextTaskID, next.ID)
	}
	if next.PollRangeStart == nil || !next.PollRangeStart.Time().Equal(start) {
		t.Fatalf("next round poll_range_start = %v, want the failed round's window start %v", next.PollRangeStart, start)
	}
	if next.FromBeginning == nil || *next.FromBeginning != "0" {
		t.Fatalf("next round from_beginning = %v, want 0", next.FromBeginning)
	}
	if next.TotalDocsIndexed != 7 {
		t.Fatalf("next round total_docs_indexed = %d, want 7", next.TotalDocsIndexed)
	}
	var connector entity.Connector
	if err := db.Where("id = ?", "conn-1").First(&connector).Error; err != nil {
		t.Fatalf("load connector: %v", err)
	}
	if connector.Status != SyncStatusSchedule {
		t.Fatalf("connector status = %s, want schedule so the next round is discoverable", connector.Status)
	}
	// The scheduler must be able to find the new round.
	if _, err := NewSyncTaskDAO(db).GetScheduledTask(context.Background(), next.ID); err != nil {
		t.Fatalf("GetScheduledTask(next) = %v, want the next round to be discoverable", err)
	}
}

func TestPeriodicSyncExhaustionKeepsFullReindex(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	seedPeriodicFailureFixture(t, db, periodicFailureOpts{taskType: TaskTypeSync, refreshFreq: 30, fromBeginning: "1"})
	if _, nextTaskID := exhaustRetries(t, db); nextTaskID == "" {
		t.Fatal("next task = \"\", want a scheduled round")
	}
	rounds := scheduledRounds(t, db, TaskTypeSync)
	if len(rounds) != 1 || rounds[0].FromBeginning == nil || *rounds[0].FromBeginning != "1" {
		t.Fatalf("next rounds = %+v, want one round that keeps from_beginning=1", rounds)
	}
}

func TestPeriodicPruneExhaustionSchedulesNextRound(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	seedPeriodicFailureFixture(t, db, periodicFailureOpts{taskType: TaskTypePrune, pruneFreq: 60, pruneEnabled: true})
	if _, nextTaskID := exhaustRetries(t, db); nextTaskID == "" {
		t.Fatal("next task = \"\", want a scheduled prune round")
	}
	if rounds := scheduledRounds(t, db, TaskTypePrune); len(rounds) != 1 {
		t.Fatalf("scheduled prune rounds = %d, want 1", len(rounds))
	}
}

func TestExhaustionDoesNotScheduleNextRoundWhenNotPeriodic(t *testing.T) {
	cases := map[string]periodicFailureOpts{
		"non-periodic sync": {taskType: TaskTypeSync, refreshFreq: 0},
		"prune disabled":    {taskType: TaskTypePrune, pruneFreq: 60, pruneEnabled: false},
		"paused connector":  {taskType: TaskTypeSync, refreshFreq: 30, connectorStat: SyncStatusCancel},
		"binding removed":   {taskType: TaskTypeSync, refreshFreq: 30, dropBinding: true},
	}
	for name, opts := range cases {
		t.Run(name, func(t *testing.T) {
			db := setupSyncTaskTestDB(t)
			seedPeriodicFailureFixture(t, db, opts)
			failed, nextTaskID := exhaustRetries(t, db)
			if !failed {
				t.Fatal("failed = false, want true")
			}
			if nextTaskID != "" {
				t.Fatalf("next task = %q, want none", nextTaskID)
			}
			if rounds := scheduledRounds(t, db, opts.taskType); len(rounds) != 0 {
				t.Fatalf("scheduled rounds = %d, want 0", len(rounds))
			}
			if opts.connectorStat == SyncStatusCancel {
				var connector entity.Connector
				if err := db.Where("id = ?", "conn-1").First(&connector).Error; err != nil {
					t.Fatalf("load connector: %v", err)
				}
				if connector.Status != SyncStatusCancel {
					t.Fatalf("connector status = %s, want cancel to stay latched", connector.Status)
				}
			}
		})
	}
}

func TestTransientFailureBelowBudgetDoesNotScheduleNextRound(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	seedPeriodicFailureFixture(t, db, periodicFailureOpts{taskType: TaskTypeSync, refreshFreq: 30})
	_, failed, nextTaskID, err := NewSyncTaskDAO(db).HandleTransientFailure(context.Background(), "task-1", "conn-1", "boom", "transient", 3)
	if err != nil {
		t.Fatalf("HandleTransientFailure: %v", err)
	}
	if failed || nextTaskID != "" {
		t.Fatalf("failed=%v next=%q, want retry without a new round", failed, nextTaskID)
	}
	var task entity.SyncLogs
	if err := db.Where("id = ?", "task-1").First(&task).Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != SyncStatusSchedule {
		t.Fatalf("task status = %s, want schedule for retry", task.Status)
	}
	if rounds := scheduledRounds(t, db, TaskTypeSync); len(rounds) != 1 {
		t.Fatalf("scheduled rounds = %d, want only the retried round", len(rounds))
	}
}

// TestScheduledSuccessorStaysDiscoverableWhileConnectorRuns covers both the
// handoff lookup and startup discovery races: a sibling task of the same
// connector can claim and mark the connector RUNNING before GetScheduledTask
// or ListScheduledTasks reaches this persisted successor. Both must still find
// the successor while excluding cancelled connectors and removed bindings or
// datasets.
func TestScheduledSuccessorStaysDiscoverableWhileConnectorRuns(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	seedPeriodicFailureFixture(t, db, periodicFailureOpts{taskType: TaskTypeSync, refreshFreq: 30})
	_, nextTaskID := exhaustRetries(t, db)
	if nextTaskID == "" {
		t.Fatal("next task is empty, want a scheduled round")
	}
	dao := NewSyncTaskDAO(db)

	// A sibling dataset's claim marks the shared connector RUNNING.
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("status", SyncStatusRunning).Error; err != nil {
		t.Fatalf("mark connector running: %v", err)
	}
	task, err := dao.GetScheduledTask(context.Background(), nextTaskID)
	if err != nil {
		t.Fatalf("GetScheduledTask(next) with running connector = %v, want the successor to stay schedulable", err)
	}
	if task.ID != nextTaskID || task.ConnectorRefreshFreq != 30 {
		t.Fatalf("scheduled successor = %+v, want %s with refresh_freq 30 so the periodic delay is kept", task, nextTaskID)
	}
	listed, err := dao.ListScheduledTasks(context.Background(), 10, nil)
	if err != nil {
		t.Fatalf("ListScheduledTasks with running connector = %v, want the successor to stay discoverable", err)
	}
	if len(listed) != 1 || listed[0].ID != nextTaskID || listed[0].ConnectorRefreshFreq != 30 {
		t.Fatalf("ListScheduledTasks with running connector = %+v, want single task %s with refresh_freq 30", listed, nextTaskID)
	}

	// Pause and removal checks still apply to both lookup and startup discovery.
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("status", SyncStatusCancel).Error; err != nil {
		t.Fatalf("pause connector: %v", err)
	}
	if _, err := dao.GetScheduledTask(context.Background(), nextTaskID); err == nil {
		t.Fatal("GetScheduledTask(next) on a paused connector = nil error, want not found")
	}
	if listed, err := dao.ListScheduledTasks(context.Background(), 10, nil); err != nil || len(listed) != 0 {
		t.Fatalf("ListScheduledTasks on a paused connector = (%+v, %v), want empty", listed, err)
	}

	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("status", SyncStatusRunning).Error; err != nil {
		t.Fatalf("restore connector: %v", err)
	}
	if err := db.Where("id = ?", "kb-1").Delete(&entity.Knowledgebase{}).Error; err != nil {
		t.Fatalf("remove dataset: %v", err)
	}
	if _, err := dao.GetScheduledTask(context.Background(), nextTaskID); err == nil {
		t.Fatal("GetScheduledTask(next) after dataset removal = nil error, want not found")
	}
	if listed, err := dao.ListScheduledTasks(context.Background(), 10, nil); err != nil || len(listed) != 0 {
		t.Fatalf("ListScheduledTasks after dataset removal = (%+v, %v), want empty", listed, err)
	}

	if err := db.Create(&entity.Knowledgebase{ID: "kb-1", TenantID: "tenant-1", Name: "dataset"}).Error; err != nil {
		t.Fatalf("restore dataset: %v", err)
	}
	if err := db.Where("connector_id = ? AND kb_id = ?", "conn-1", "kb-1").Delete(&entity.Connector2Kb{}).Error; err != nil {
		t.Fatalf("remove binding: %v", err)
	}
	if _, err := dao.GetScheduledTask(context.Background(), nextTaskID); err == nil {
		t.Fatal("GetScheduledTask(next) after unbind = nil error, want not found")
	}
	if listed, err := dao.ListScheduledTasks(context.Background(), 10, nil); err != nil || len(listed) != 0 {
		t.Fatalf("ListScheduledTasks after unbind = (%+v, %v), want empty", listed, err)
	}
}

// TestTransientFailureLocksTaskRowBeforeBinding checks that failure handling
// locks the sync_logs task row before it locks the connector2kb binding in
// createScheduledTask. Unbind cancels the binding's active sync_logs rows
// before it deletes the connector2kb row, so both paths take these locks in
// the same order.
func TestTransientFailureLocksTaskRowBeforeBinding(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	seedPeriodicFailureFixture(t, db, periodicFailureOpts{taskType: TaskTypeSync, refreshFreq: 30})

	var statements []string
	record := func(tx *gorm.DB) {
		if sql := tx.Statement.SQL.String(); sql != "" {
			statements = append(statements, sql)
		}
	}
	if err := db.Callback().Query().After("gorm:query").Register("test:record_query_order", record); err != nil {
		t.Fatalf("register query callback: %v", err)
	}

	exhaustRetries(t, db)

	bindingLock, taskLock := -1, -1
	for i, sql := range statements {
		if bindingLock < 0 && strings.Contains(sql, "FROM `connector2kb`") {
			bindingLock = i
		}
		// The task row lock is the SELECT of the running task by id and status.
		if taskLock < 0 && strings.Contains(sql, "FROM `sync_logs`") && strings.Contains(sql, "status = ?") && strings.HasPrefix(sql, "SELECT *") {
			taskLock = i
		}
	}
	if bindingLock < 0 || taskLock < 0 {
		t.Fatalf("statements = %v, want a connector2kb read and the task row lock", statements)
	}
	if taskLock > bindingLock {
		t.Fatalf("statements = %v, want the sync_logs task row locked before connector2kb", statements)
	}
}

// TestUnbindCancelsTasksBeforeDeletingBinding checks the unbind statement
// order: active sync_logs rows are canceled before the connector2kb row is
// deleted, matching the task-then-binding lock order of failure handling.
func TestUnbindCancelsTasksBeforeDeletingBinding(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	seedPeriodicFailureFixture(t, db, periodicFailureOpts{taskType: TaskTypeSync, refreshFreq: 30})

	var statements []string
	record := func(tx *gorm.DB) {
		if sql := tx.Statement.SQL.String(); sql != "" {
			statements = append(statements, sql)
		}
	}
	if err := db.Callback().Update().After("gorm:update").Register("test:record_update_order", record); err != nil {
		t.Fatalf("register update callback: %v", err)
	}
	if err := db.Callback().Delete().After("gorm:delete").Register("test:record_delete_order", record); err != nil {
		t.Fatalf("register delete callback: %v", err)
	}

	if err := UnbindConnectorForTest(context.Background(), db, "kb-1", "conn-1"); err != nil {
		t.Fatalf("UnlinkDatasetConnector: %v", err)
	}

	cancelAt, deleteAt := -1, -1
	for i, sql := range statements {
		if cancelAt < 0 && strings.HasPrefix(sql, "UPDATE `sync_logs`") {
			cancelAt = i
		}
		if deleteAt < 0 && strings.HasPrefix(sql, "DELETE FROM `connector2kb`") {
			deleteAt = i
		}
	}
	if cancelAt < 0 || deleteAt < 0 {
		t.Fatalf("statements = %v, want a sync_logs cancel and a connector2kb delete", statements)
	}
	if cancelAt > deleteAt {
		t.Fatalf("statements = %v, want sync_logs canceled before connector2kb is deleted", statements)
	}
	var task entity.SyncLogs
	if err := db.Where("id = ?", "task-1").First(&task).Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != SyncStatusCancel {
		t.Fatalf("task status = %s, want cancel after unbind", task.Status)
	}
	var bindings int64
	if err := db.Model(&entity.Connector2Kb{}).Where("connector_id = ? AND kb_id = ?", "conn-1", "kb-1").Count(&bindings).Error; err != nil {
		t.Fatalf("count bindings: %v", err)
	}
	if bindings != 0 {
		t.Fatalf("bindings = %d, want 0 after unbind", bindings)
	}
}

func TestPeriodicFailureExhaustionMergesReusedSuccessorRetries(t *testing.T) {
	type retryEntry struct {
		SourceID string `json:"SourceID"`
		Failures int    `json:"Failures"`
	}
	decodeRetries := func(t *testing.T, raw string) map[string]int {
		t.Helper()
		var entries []retryEntry
		if err := json.Unmarshal([]byte(raw), &entries); err != nil {
			t.Fatalf("decode retry set %q: %v", raw, err)
		}
		got := make(map[string]int, len(entries))
		for _, entry := range entries {
			got[entry.SourceID] = entry.Failures
		}
		return got
	}

	cases := []struct {
		name           string
		failedRetries  string
		pendingRetries string
		wantRetries    map[string]int
	}{
		{
			name:           "empty failed retry set preserves successor retries",
			failedRetries:  "",
			pendingRetries: `[{"SourceID":"doc-scheduled","Failures":2}]`,
			wantRetries:    map[string]int{"doc-scheduled": 2},
		},
		{
			name:           "distinct retry obligations on both rows are merged",
			failedRetries:  `[{"SourceID":"doc-failed","Failures":1}]`,
			pendingRetries: `[{"SourceID":"doc-scheduled","Failures":2}]`,
			wantRetries:    map[string]int{"doc-failed": 1, "doc-scheduled": 2},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := setupSyncTaskTestDB(t)
			olderStart := time.Date(2026, 12, 1, 8, 0, 0, 0, time.Local)
			newerStart := time.Date(2026, 12, 10, 12, 0, 0, 0, time.Local)
			seedPeriodicFailureFixture(t, db, periodicFailureOpts{
				taskType:    TaskTypeSync,
				refreshFreq: 30,
				pollStart:   &olderStart,
			})
			if tc.failedRetries != "" {
				if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").
					Update("fetch_retry_set", tc.failedRetries).Error; err != nil {
					t.Fatalf("seed failed task retries: %v", err)
				}
			}
			fromBeginning := "0"
			successor := entity.SyncLogs{
				ID:             "task-scheduled",
				ConnectorID:    "conn-1",
				KbID:           "kb-1",
				TaskType:       TaskTypeSync,
				Status:         SyncStatusSchedule,
				FromBeginning:  &fromBeginning,
				PollRangeStart: entity.NewFlexibleTime(&newerStart),
				FetchRetrySet:  tc.pendingRetries,
			}
			if err := db.Create(&successor).Error; err != nil {
				t.Fatalf("seed scheduled successor: %v", err)
			}

			failed, nextTaskID := exhaustRetries(t, db)
			if !failed {
				t.Fatal("failed = false, want true")
			}
			if nextTaskID != "task-scheduled" {
				t.Fatalf("nextTaskID = %q, want task-scheduled", nextTaskID)
			}

			var reused entity.SyncLogs
			if err := db.Where("id = ?", "task-scheduled").First(&reused).Error; err != nil {
				t.Fatalf("load reused successor: %v", err)
			}
			if reused.PollRangeStart == nil || !reused.PollRangeStart.Time().Equal(newerStart) {
				t.Fatalf("reused poll_range_start = %v, want %v", reused.PollRangeStart, newerStart)
			}
			got := decodeRetries(t, reused.FetchRetrySet)
			if len(got) != len(tc.wantRetries) {
				t.Fatalf("reused retry set = %v, want %v", got, tc.wantRetries)
			}
			for id, wantFailures := range tc.wantRetries {
				if got[id] != wantFailures {
					t.Fatalf("reused retry set[%q] = %d, want %d (full: %v)", id, got[id], wantFailures, got)
				}
			}
		})
	}
}

func TestPeriodicFullScanExhaustionPromotesReusedIncrementalSuccessor(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	newerStart := time.Date(2026, 12, 10, 12, 0, 0, 0, time.Local)
	seedPeriodicFailureFixture(t, db, periodicFailureOpts{
		taskType:      TaskTypeSync,
		refreshFreq:   30,
		fromBeginning: "1",
	})
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").
		Update("fetch_retry_set", `[{"SourceID":"doc-failed","Failures":1}]`).Error; err != nil {
		t.Fatalf("seed failed task retries: %v", err)
	}
	incremental := "0"
	successor := entity.SyncLogs{
		ID:             "task-scheduled",
		ConnectorID:    "conn-1",
		KbID:           "kb-1",
		TaskType:       TaskTypeSync,
		Status:         SyncStatusSchedule,
		FromBeginning:  &incremental,
		PollRangeStart: entity.NewFlexibleTime(&newerStart),
		FetchRetrySet:  `[{"SourceID":"doc-scheduled","Failures":2}]`,
	}
	if err := db.Create(&successor).Error; err != nil {
		t.Fatalf("seed scheduled successor: %v", err)
	}

	failed, nextTaskID := exhaustRetries(t, db)
	if !failed {
		t.Fatal("failed = false, want true")
	}
	if nextTaskID != "task-scheduled" {
		t.Fatalf("nextTaskID = %q, want task-scheduled", nextTaskID)
	}

	var reused entity.SyncLogs
	if err := db.Where("id = ?", "task-scheduled").First(&reused).Error; err != nil {
		t.Fatalf("load reused successor: %v", err)
	}
	if reused.FromBeginning == nil || *reused.FromBeginning != "1" {
		t.Fatalf("reused from_beginning = %v, want 1", reused.FromBeginning)
	}
	if reused.PollRangeStart != nil {
		t.Fatalf("reused poll_range_start = %v, want nil", reused.PollRangeStart)
	}
	var entries []struct {
		SourceID string `json:"SourceID"`
		Failures int    `json:"Failures"`
	}
	if err := json.Unmarshal([]byte(reused.FetchRetrySet), &entries); err != nil {
		t.Fatalf("decode retry set %q: %v", reused.FetchRetrySet, err)
	}
	got := make(map[string]int, len(entries))
	for _, entry := range entries {
		got[entry.SourceID] = entry.Failures
	}
	if len(got) != 2 || got["doc-failed"] != 1 || got["doc-scheduled"] != 2 {
		t.Fatalf("reused retry set = %v, want doc-failed:1 and doc-scheduled:2", got)
	}
}
