//go:build !desktop

package service

import (
	"errors"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/server"
)

func TestRebuildConnectorRejectedWhenDataSourceSyncDisabled(t *testing.T) {
	t.Setenv(common.EnvEnableDataSourceSync, "0")
	if err := server.Init(""); err != nil {
		t.Fatalf("server.Init: %v", err)
	}
	t.Cleanup(func() {
		t.Setenv(common.EnvEnableDataSourceSync, "")
		_ = server.Init("")
	})

	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.Connector{}, &entity.Connector2Kb{}, &entity.Knowledgebase{}, &entity.Document{}, &entity.SyncLogs{}); err != nil {
		t.Fatalf("migrate tables: %v", err)
	}

	publisher := &fakeSyncerTaskPublisher{}
	previousPublisher := getSyncerTaskPublisher
	getSyncerTaskPublisher = func() (syncTaskPublisher, bool) {
		return publisher, true
	}
	t.Cleanup(func() { getSyncerTaskPublisher = previousPublisher })

	if err := db.Create(&entity.Knowledgebase{
		ID:        "kb-1",
		TenantID:  "user-1",
		Name:      "KB 1",
		CreatedBy: "user-1",
		EmbdID:    "embd",
		Status:    stringPtr(string(entity.StatusValid)),
	}).Error; err != nil {
		t.Fatalf("insert kb: %v", err)
	}
	if err := db.Create(&entity.Connector{
		ID:        "conn-1",
		TenantID:  "user-1",
		Name:      "Conn 1",
		Source:    "s3",
		InputType: "poll",
		Config:    entity.ConnectorConfig{},
		Status:    "1",
	}).Error; err != nil {
		t.Fatalf("insert connector: %v", err)
	}
	if err := db.Create(&entity.Connector2Kb{
		ID:          "conn-1-kb-1",
		ConnectorID: "conn-1",
		KbID:        "kb-1",
		AutoParse:   "1",
	}).Error; err != nil {
		t.Fatalf("insert connector2kb: %v", err)
	}
	if err := db.Create(&entity.Document{
		ID:           "doc-1",
		KbID:         "kb-1",
		Name:         stringPtr("doc-1.txt"),
		SourceType:   "s3/conn-1",
		ParserConfig: entity.JSONMap{},
		Status:       stringPtr(string(entity.StatusValid)),
	}).Error; err != nil {
		t.Fatalf("insert document: %v", err)
	}

	ok, code, err := NewConnectorService().RebuildConnector(serviceTestContext(t, "user-1", "user-1"), "conn-1", "kb-1")
	if ok || code != common.CodeForbidden || !errors.Is(err, ErrDataSourceSyncDisabled) {
		t.Fatalf("RebuildConnector() = (%v, %v, %v), want (false, CodeForbidden, ErrDataSourceSyncDisabled)", ok, code, err)
	}

	var docCount int64
	if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").Count(&docCount).Error; err != nil {
		t.Fatalf("count documents: %v", err)
	}
	if docCount != 1 {
		t.Fatalf("existing document was modified/deleted: count=%d", docCount)
	}

	var logCount int64
	if err := db.Model(&entity.SyncLogs{}).Count(&logCount).Error; err != nil {
		t.Fatalf("count sync logs: %v", err)
	}
	if logCount != 0 {
		t.Fatalf("expected no sync_logs rows created, got %d", logCount)
	}
	if len(publisher.taskIDs) != 0 || len(publisher.wakeupTaskIDs) != 0 {
		t.Fatalf("expected no published sync tasks, got tasks=%v wakeups=%v", publisher.taskIDs, publisher.wakeupTaskIDs)
	}
}

func TestResumeFailedSyncRejectedWhenDataSourceSyncDisabled(t *testing.T) {
	t.Setenv(common.EnvEnableDataSourceSync, "0")
	if err := server.Init(""); err != nil {
		t.Fatalf("server.Init: %v", err)
	}
	t.Cleanup(func() {
		t.Setenv(common.EnvEnableDataSourceSync, "")
		_ = server.Init("")
	})

	ok, code, err := NewConnectorService().ResumeFailedSync(serviceTestContext(t, "user-1", "user-1"), "conn-1", &ResumeFailedSyncRequest{
		KbID:   "kb-1",
		TaskID: "task-1",
	})
	if ok || code != common.CodeForbidden || !errors.Is(err, ErrDataSourceSyncDisabled) {
		t.Fatalf("ResumeFailedSync() = (%v, %v, %v), want (false, CodeForbidden, ErrDataSourceSyncDisabled)", ok, code, err)
	}
}
