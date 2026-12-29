package dao

import (
	"context"
	"testing"

	"ragflow/internal/entity"
)

func TestScheduleRestartsCanceledPromotedTaskWithOlderCreateTime(t *testing.T) {
	done := setupScopeChangeDB(t, "confluence")
	earlier := *done.CreateTime - 1000
	fb := "0"
	if err := scopeChangeDB.Create(&entity.SyncLogs{ID: "old-fail", ConnectorID: "conn-1", KbID: "kb-1", TaskType: "sync", Status: string(entity.TaskStatusFail), FromBeginning: &fb}).Error; err != nil {
		t.Fatalf("seed failed task: %v", err)
	}
	if err := scopeChangeDB.Model(&entity.SyncLogs{}).Where("id = ?", "old-fail").UpdateColumn("create_time", earlier).Error; err != nil {
		t.Fatalf("stamp failed task: %v", err)
	}
	if err := NewConnectorDAO().ResumeFailedSyncTask(context.Background(), scopeChangeDB, "conn-1", "kb-1", "old-fail"); err != nil {
		t.Fatalf("resume: %v", err)
	}

	// A scope change leaves a pending backfill, and scheduling promotes the resumed incremental task.
	if err := scopeChangeDB.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("config", entity.ConnectorConfig{"index_mode": "page", "page_id": "B", "pending_full_backfill": true}).Error; err != nil {
		t.Fatalf("set marker: %v", err)
	}
	_, promoted, err := NewConnectorDAO().ScheduleConnectorTasksWithPromoted(context.Background(), scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("schedule promote: %v", err)
	}
	if len(promoted) != 1 || promoted[0] != "old-fail" {
		t.Fatalf("promoted=%v, want [old-fail]", promoted)
	}

	if err := scopeChangeDB.Model(&entity.SyncLogs{}).Where("id = ?", "old-fail").Update("status", string(entity.TaskStatusCancel)).Error; err != nil {
		t.Fatalf("cancel: %v", err)
	}
	ids, err := NewConnectorDAO().ScheduleConnectorTasks(context.Background(), scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("reschedule: %v", err)
	}
	tasks := scheduledSyncTasks(t, ids)
	if len(tasks) != 1 {
		t.Fatalf("scheduled %d tasks, want 1", len(tasks))
	}
	got, hasStart := taskWindow(tasks[0])
	if got != "1" || hasStart {
		t.Fatalf("replacement from_beginning=%q poll_range_start set=%v, want full scan", got, hasStart)
	}
}
