package dao

import (
	"context"
	"testing"
	"time"

	"ragflow/internal/entity"

	"gorm.io/gorm"
)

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
