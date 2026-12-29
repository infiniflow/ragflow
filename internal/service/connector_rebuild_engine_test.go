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

//go:build !desktop

package service

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
)

// rebuildChunkEngine records what it was asked to delete. Only DeleteChunks is
// reached, so the rest of the interface is left embedded and nil.
type rebuildChunkEngine struct {
	engine.DocEngine
	err     error
	filters []map[string]interface{}
}

func (e *rebuildChunkEngine) DeleteChunks(_ context.Context, condition map[string]interface{}, _ string, _ string) (int64, error) {
	e.filters = append(e.filters, condition)
	if e.err != nil {
		return 0, e.err
	}
	return int64(len(condition)), nil
}

// seedRebuildableConnector prepares one connector bound to one dataset holding two
// documents (and their parse tasks), so a rebuild has something to drop.
func seedRebuildableConnector(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&entity.Connector{}, &entity.Connector2Kb{}, &entity.Knowledgebase{}, &entity.SyncLogs{}); err != nil {
		t.Fatalf("migrate connector tables: %v", err)
	}
	if err := db.Create(&entity.Connector{
		ID: "conn-1", TenantID: "user-1", Name: "conn-1", Source: "gmail",
		InputType: "poll", Config: entity.ConnectorConfig{}, Status: string(entity.TaskStatusFail),
		RefreshFreq: 0, PruneFreq: 0, TimeoutSecs: 60,
	}).Error; err != nil {
		t.Fatalf("insert connector: %v", err)
	}
	if err := db.Create(&entity.Knowledgebase{
		ID: "kb-1", TenantID: "user-1", Name: "kb-1", CreatedBy: "user-1",
		EmbdID: "embd", Permission: string(entity.TenantPermissionMe),
		Status: stringPtr(string(entity.StatusValid)),
	}).Error; err != nil {
		t.Fatalf("insert kb: %v", err)
	}
	if err := db.Create(&entity.UserTenant{
		ID: "ut-owner", UserID: "user-1", TenantID: "user-1",
		Role: "owner", Status: stringPtr(string(entity.StatusValid)),
	}).Error; err != nil {
		t.Fatalf("insert tenant owner: %v", err)
	}
	if err := db.Create(&entity.Connector2Kb{
		ID: "conn-1-kb-1", ConnectorID: "conn-1", KbID: "kb-1", AutoParse: "1",
	}).Error; err != nil {
		t.Fatalf("insert connector mapping: %v", err)
	}
	for _, docID := range []string{"doc-a", "doc-b"} {
		if err := db.Create(&entity.Document{
			ID: docID, KbID: "kb-1", Name: stringPtr(docID + ".txt"),
			SourceType: "gmail/conn-1", CreatedBy: "user-1",
			ParserID: "naive", ParserConfig: entity.JSONMap{},
			Status: stringPtr(string(entity.StatusValid)),
		}).Error; err != nil {
			t.Fatalf("insert document %s: %v", docID, err)
		}
		if err := db.Create(&entity.Task{
			ID: "task-" + docID, DocID: docID, ProgressMsg: stringPtr("done"),
		}).Error; err != nil {
			t.Fatalf("insert task of %s: %v", docID, err)
		}
	}
}

func useRebuildChunkEngine(t *testing.T, impl engine.DocEngine) {
	t.Helper()
	previous := getDocEngine
	getDocEngine = func() engine.DocEngine { return impl }
	t.Cleanup(func() { getDocEngine = previous })
}

// TestRebuildConnectorAbortsWhenTheEngineCleanupFails pins the order the rebuild
// needs: the engine rows go first, and a failure there stops the request before any
// row is deleted. Deleting the rows over a failed cleanup is what leaves chunks that
// nothing points at - and search still returns them, because retrieval never asks
// whether the document survives.
func TestRebuildConnectorAbortsWhenTheEngineCleanupFails(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	seedRebuildableConnector(t, db)

	failing := &rebuildChunkEngine{err: errors.New("engine unavailable")}
	useRebuildChunkEngine(t, failing)
	publisher := &fakeSyncerTaskPublisher{}
	previousPublisher := getSyncerTaskPublisher
	getSyncerTaskPublisher = func() (syncTaskPublisher, bool) { return publisher, true }
	t.Cleanup(func() { getSyncerTaskPublisher = previousPublisher })

	ok, code, err := NewConnectorService().RebuildConnector(serviceTestContext(t, "user-1", "user-1"), "conn-1", "kb-1")
	if err == nil {
		t.Fatal("RebuildConnector over a failing engine cleanup = nil, want the failure reported")
	}
	if ok || code != common.CodeServerError {
		t.Fatalf("ok/code = %v/%v, want false/server error", ok, code)
	}
	if len(failing.filters) != 1 || failing.filters[0]["doc_id"] != "doc-a" {
		t.Fatalf("engine filters = %v, want the first document's chunks", failing.filters)
	}

	var documents int64
	if err := db.Model(&entity.Document{}).Where("id IN ?", []string{"doc-a", "doc-b"}).Count(&documents).Error; err != nil {
		t.Fatalf("count documents: %v", err)
	}
	if documents != 2 {
		t.Fatalf("documents left = %d, want both: nothing may be deleted over a failed cleanup", documents)
	}
	var tasks int64
	if err := db.Model(&entity.Task{}).Count(&tasks).Error; err != nil {
		t.Fatalf("count tasks: %v", err)
	}
	if tasks != 2 {
		t.Fatalf("tasks left = %d, want both", tasks)
	}
	if len(publisher.taskIDs) != 0 {
		t.Fatalf("published tasks = %v, want none: the rebuild never started", publisher.taskIDs)
	}
}

// TestRebuildConnectorDropsEngineRowsBeforeTheDocumentRows is the other half of the
// ordering: when the cleanup lands, the rebuild goes through and every removed
// document is named in the engine filters.
func TestRebuildConnectorDropsEngineRowsBeforeTheDocumentRows(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	seedRebuildableConnector(t, db)

	recording := &rebuildChunkEngine{}
	useRebuildChunkEngine(t, recording)
	publisher := &fakeSyncerTaskPublisher{}
	previousPublisher := getSyncerTaskPublisher
	getSyncerTaskPublisher = func() (syncTaskPublisher, bool) { return publisher, true }
	t.Cleanup(func() { getSyncerTaskPublisher = previousPublisher })

	if _, code, err := NewConnectorService().RebuildConnector(serviceTestContext(t, "user-1", "user-1"), "conn-1", "kb-1"); err != nil || code != common.CodeSuccess {
		t.Fatalf("RebuildConnector = %v/%v, want success", code, err)
	}
	deleted := map[interface{}]bool{}
	for _, filter := range recording.filters {
		deleted[filter["doc_id"]] = true
	}
	if len(recording.filters) != 2 || !deleted["doc-a"] || !deleted["doc-b"] {
		t.Fatalf("engine filters = %v, want both documents", recording.filters)
	}

	var documents int64
	if err := db.Model(&entity.Document{}).Count(&documents).Error; err != nil {
		t.Fatalf("count documents: %v", err)
	}
	if documents != 0 {
		t.Fatalf("documents left = %d, want the rebuild to have dropped them", documents)
	}
}
