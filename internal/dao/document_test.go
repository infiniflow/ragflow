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
	"bytes"
	"encoding/json"
	"log"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

func setupDocumentTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&entity.Document{},
		&entity.Knowledgebase{},
		&entity.Tenant{},
		&entity.UserTenant{},
		&entity.IngestionTask{},
	); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}
	return db
}

func pushDocDB(t *testing.T, testDB *gorm.DB) {
	t.Helper()
	orig := DB
	DB = testDB
	t.Cleanup(func() { DB = orig })
}

func TestDocumentGetByIDs_Success(t *testing.T) {
	db := setupDocumentTestDB(t)

	db.Create(&entity.Document{ID: "doc1", KbID: "kb1", Name: sp("Doc 1"), CreatedBy: "user1", ParserConfig: entity.JSONMap{}})
	db.Create(&entity.Document{ID: "doc2", KbID: "kb1", Name: sp("Doc 2"), CreatedBy: "user1", ParserConfig: entity.JSONMap{}})
	db.Create(&entity.Document{ID: "doc3", KbID: "kb2", Name: sp("Doc 3"), CreatedBy: "user2", ParserConfig: entity.JSONMap{}})

	ctx := t.Context()
	dao := NewDocumentDAO()
	docs, err := dao.GetByIDs(ctx, db, []string{"doc1", "doc3"})
	if err != nil {
		t.Fatalf("GetByIDs failed: %v", err)
	}
	if len(docs) != 2 {
		t.Fatalf("expected 2 docs, got %d", len(docs))
	}

	ids := make(map[string]bool)
	for _, d := range docs {
		ids[d.ID] = true
	}
	if !ids["doc1"] || !ids["doc3"] {
		t.Errorf("expected doc1 and doc3, got %v", ids)
	}
}

func TestDocumentGetByIDs_EmptyIDs(t *testing.T) {
	db := setupDocumentTestDB(t)
	ctx := t.Context()
	dao := NewDocumentDAO()
	docs, err := dao.GetByIDs(ctx, db, []string{})
	if err != nil {
		t.Fatalf("GetByIDs failed: %v", err)
	}
	if docs != nil {
		t.Errorf("expected nil for empty IDs, got %v", docs)
	}
}

func TestDocumentGetByIDs_NilIDs(t *testing.T) {
	db := setupDocumentTestDB(t)
	ctx := t.Context()
	dao := NewDocumentDAO()
	docs, err := dao.GetByIDs(ctx, db, nil)
	if err != nil {
		t.Fatalf("GetByIDs failed: %v", err)
	}
	if docs != nil {
		t.Errorf("expected nil for nil IDs, got %v", docs)
	}
}

func TestDocumentGetByIDs_NoMatch(t *testing.T) {
	db := setupDocumentTestDB(t)

	db.Create(&entity.Document{ID: "doc1", KbID: "kb1", Name: sp("Doc 1"), CreatedBy: "user1", ParserConfig: entity.JSONMap{}})
	ctx := t.Context()
	dao := NewDocumentDAO()
	docs, err := dao.GetByIDs(ctx, db, []string{"nonexistent"})
	if err != nil {
		t.Fatalf("GetByIDs failed: %v", err)
	}
	if len(docs) != 0 {
		t.Errorf("expected 0 docs, got %d", len(docs))
	}
}

func TestDocumentGetByKBIDOrdersByCreateTime(t *testing.T) {
	db := setupDocumentTestDB(t)

	createTime10 := int64(10)
	createTime20 := int64(20)
	createTime30 := int64(30)
	db.Create(&entity.Document{ID: "doc-later", KbID: "kb1", Name: sp("Doc Later"), CreatedBy: "user1", ParserConfig: entity.JSONMap{}, BaseModel: entity.BaseModel{CreateTime: &createTime30}})
	db.Create(&entity.Document{ID: "doc-other", KbID: "kb2", Name: sp("Doc Other"), CreatedBy: "user1", ParserConfig: entity.JSONMap{}, BaseModel: entity.BaseModel{CreateTime: &createTime10}})
	db.Create(&entity.Document{ID: "doc-earlier", KbID: "kb1", Name: sp("Doc Earlier"), CreatedBy: "user1", ParserConfig: entity.JSONMap{}, BaseModel: entity.BaseModel{CreateTime: &createTime20}})
	ctx := t.Context()
	dao := NewDocumentDAO()
	docs, total, err := dao.GetByKBID(ctx, db, "kb1")
	if err != nil {
		t.Fatalf("fail to get document by dataset id: %v", err)
	}
	if total != 2 {
		t.Fatalf("expected total=2, got %d", total)
	}
	if len(docs) != 2 {
		t.Fatalf("expected 2 docs, got %d", len(docs))
	}
	if docs[0].ID != "doc-earlier" || docs[1].ID != "doc-later" {
		t.Fatalf("unexpected order: %s, %s", docs[0].ID, docs[1].ID)
	}
}

func TestDocumentListIncludesScheduledIngestionStatus(t *testing.T) {
	db := setupDocumentTestDB(t)
	if err := db.AutoMigrate(
		&entity.User{},
		&entity.UserCanvas{},
		&entity.File{},
		&entity.File2Document{},
		&entity.IngestionTask{},
	); err != nil {
		t.Fatalf("migrate document-list dependencies: %v", err)
	}
	if err := db.Create(&entity.Document{
		ID:           "doc-scheduled",
		KbID:         "kb-1",
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
		SourceType:   "local",
		Type:         "document",
		CreatedBy:    "user-1",
		Name:         sp("scheduled.pdf"),
		Suffix:       "pdf",
	}).Error; err != nil {
		t.Fatalf("create document: %v", err)
	}
	if err := db.Create(&entity.File{
		ID:        "file-scheduled",
		ParentID:  "parent-1",
		TenantID:  "tenant-1",
		CreatedBy: "user-1",
		Name:      "scheduled.pdf",
		Type:      "document",
	}).Error; err != nil {
		t.Fatalf("create file: %v", err)
	}
	if err := db.Create(&entity.File2Document{
		ID:         "link-scheduled",
		FileID:     sp("file-scheduled"),
		DocumentID: sp("doc-scheduled"),
	}).Error; err != nil {
		t.Fatalf("link file to document: %v", err)
	}
	if err := db.Create(&entity.IngestionTask{
		ID:         "task-scheduled",
		UserID:     "user-1",
		DocumentID: "doc-scheduled",
		DatasetID:  "kb-1",
		Status:     "SCHEDULED",
	}).Error; err != nil {
		t.Fatalf("create scheduled ingestion task: %v", err)
	}

	dao := NewDocumentDAO()
	documents, total, err := dao.ListByKBIDWithOptions(t.Context(), db, DocumentListOptions{
		KbID:    "kb-1",
		OrderBy: "create_time",
		Desc:    true,
		Offset:  0,
		Limit:   10,
	})
	if err != nil {
		t.Fatalf("list documents: %v", err)
	}
	if total != 1 || len(documents) != 1 {
		t.Fatalf("listed %d documents (total %d), want 1", len(documents), total)
	}

	raw, err := json.Marshal(documents[0])
	if err != nil {
		t.Fatalf("marshal document list item: %v", err)
	}
	var listed map[string]interface{}
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatalf("unmarshal document list item: %v", err)
	}
	if got := listed["ingestion_status"]; got != "SCHEDULED" {
		t.Fatalf("ingestion_status = %v, want %q", got, "SCHEDULED")
	}

	opts := DocumentListOptions{KbID: "kb-1", RunStatuses: []string{common.SCHEDULED}, OrderBy: "ingestion_status", Limit: 10}
	documents, total, err = dao.ListByKBIDWithOptions(t.Context(), db, opts)
	if err != nil || total != 1 || len(documents) != 1 {
		t.Fatalf("filter scheduled documents: got %d (total %d), err %v", len(documents), total, err)
	}
	ids, err := dao.ListIDsByKBIDWithOptions(t.Context(), db, opts)
	if err != nil || len(ids) != 1 || ids[0] != "doc-scheduled" {
		t.Fatalf("filter scheduled document IDs: got %v, err %v", ids, err)
	}
	filters, total, err := dao.GetFilterByKBID(t.Context(), db, DocumentListOptions{KbID: "kb-1"})
	if err != nil || total != 1 {
		t.Fatalf("get scheduled filter count: total %d, err %v", total, err)
	}
	if got := filters["ingestion_status"].(map[string]int64)[common.SCHEDULED]; got != 1 {
		t.Fatalf("scheduled filter count = %d, want 1", got)
	}
	if db.Migrator().HasColumn(&entity.Document{}, "run") {
		t.Fatal("document list query added the legacy run column")
	}
}

func TestDocumentListFallsBackToReadOnlyLegacyRun(t *testing.T) {
	db := setupDocumentTestDB(t)
	if err := db.AutoMigrate(
		&entity.User{},
		&entity.UserCanvas{},
		&entity.File{},
		&entity.File2Document{},
		&entity.IngestionTask{},
	); err != nil {
		t.Fatalf("migrate document-list dependencies: %v", err)
	}
	if err := db.Exec("ALTER TABLE document ADD COLUMN run TEXT").Error; err != nil {
		t.Fatalf("add legacy run fixture column: %v", err)
	}

	tests := []struct {
		id, run, task, want string
		hasTask             bool
	}{
		{id: "unstart", run: "0", want: "UNSTART"},
		{id: "empty", want: "UNSTART"},
		{id: "running", run: "1", want: common.RUNNING},
		{id: "stopped", run: "2", want: common.STOPPED},
		{id: "completed", run: "3", want: common.COMPLETED},
		{id: "failed", run: "4", want: common.FAILED},
		{id: "scheduled", run: "5", want: common.SCHEDULED},
		{id: "unknown", run: "9", want: "UNSTART"},
		{id: "task-wins", run: "3", task: common.RUNNING, hasTask: true, want: common.RUNNING},
		{id: "empty-task-wins", run: "3", hasTask: true, want: "UNSTART"},
	}

	create := func(value interface{}) {
		t.Helper()
		if err := db.Create(value).Error; err != nil {
			t.Fatalf("create %T: %v", value, err)
		}
	}
	fileID := "file-legacy"
	create(&entity.File{ID: fileID, ParentID: "parent-1", TenantID: "tenant-1", CreatedBy: "user-1", Name: "legacy.pdf", Type: "document"})
	for _, test := range tests {
		documentID := "doc-" + test.id
		create(&entity.Document{ID: documentID, KbID: "kb-legacy", ParserConfig: entity.JSONMap{}})
		if err := db.Table("document").Where("id = ?", documentID).UpdateColumn("run", test.run).Error; err != nil {
			t.Fatalf("set legacy run for %s: %v", documentID, err)
		}
		create(&entity.File2Document{ID: "link-" + test.id, FileID: sp(fileID), DocumentID: sp(documentID)})
		if test.hasTask {
			create(&entity.IngestionTask{ID: "task-" + test.id, DocumentID: documentID, Status: test.task})
		}
	}

	dao := NewDocumentDAO()
	documents, total, err := dao.ListByKBIDWithOptions(t.Context(), db, DocumentListOptions{
		KbID: "kb-legacy", Limit: len(tests),
	})
	if err != nil {
		t.Fatalf("list legacy documents: %v", err)
	}
	if total != int64(len(tests)) || len(documents) != len(tests) {
		t.Fatalf("listed %d documents (total %d), want %d", len(documents), total, len(tests))
	}

	statusByID := make(map[string]string, len(documents))
	for _, document := range documents {
		if document.IngestionStatus != nil {
			statusByID[document.ID] = *document.IngestionStatus
		}
	}
	for _, test := range tests {
		documentID := "doc-" + test.id
		if got := statusByID[documentID]; got != test.want {
			t.Errorf("status for %s = %q, want %q", documentID, got, test.want)
		}
	}

	completedOpts := DocumentListOptions{KbID: "kb-legacy", RunStatuses: []string{common.COMPLETED}, Limit: len(tests)}
	documents, total, err = dao.ListByKBIDWithOptions(t.Context(), db, completedOpts)
	if err != nil || total != 1 || len(documents) != 1 || documents[0].ID != "doc-completed" {
		t.Fatalf("filter completed documents: got %v (total %d), err %v", documents, total, err)
	}
	ids, err := dao.ListIDsByKBIDWithOptions(t.Context(), db, completedOpts)
	if err != nil || len(ids) != 1 || ids[0] != "doc-completed" {
		t.Fatalf("filter completed document IDs: got %v, err %v", ids, err)
	}
	filters, filterTotal, err := dao.GetFilterByKBID(t.Context(), db, completedOpts)
	if err != nil || filterTotal != 1 || filters["ingestion_status"].(map[string]int64)[common.COMPLETED] != 1 {
		t.Fatalf("filter completed count: got %v (total %d), err %v", filters, filterTotal, err)
	}

	mixedOpts := DocumentListOptions{KbID: "kb-legacy", RunStatuses: []string{"UNSTART", common.COMPLETED}, Limit: len(tests)}
	documents, total, err = dao.ListByKBIDWithOptions(t.Context(), db, mixedOpts)
	if err != nil || total != 5 || len(documents) != 5 {
		t.Fatalf("filter mixed statuses: got %d (total %d), err %v", len(documents), total, err)
	}
	wantMixed := map[string]bool{
		"doc-unstart": true, "doc-empty": true, "doc-completed": true, "doc-unknown": true, "doc-empty-task-wins": true,
	}
	for _, document := range documents {
		delete(wantMixed, document.ID)
	}
	if len(wantMixed) != 0 {
		t.Fatalf("mixed status filter missed documents: %v", wantMixed)
	}
	ids, err = dao.ListIDsByKBIDWithOptions(t.Context(), db, mixedOpts)
	if err != nil || len(ids) != 5 {
		t.Fatalf("filter mixed document IDs: got %v, err %v", ids, err)
	}

	filters, filterTotal, err = dao.GetFilterByKBID(t.Context(), db, DocumentListOptions{KbID: "kb-legacy"})
	if err != nil || filterTotal != int64(len(tests)) {
		t.Fatalf("get legacy filter counts: total %d, err %v", filterTotal, err)
	}
	counts := filters["ingestion_status"].(map[string]int64)
	wantCounts := map[string]int64{"UNSTART": 4, common.RUNNING: 2, common.STOPPED: 1, common.COMPLETED: 1, common.FAILED: 1, common.SCHEDULED: 1}
	for status, want := range wantCounts {
		if got := counts[status]; got != want {
			t.Errorf("filter count for %s = %d, want %d", status, got, want)
		}
	}

	wantAscending := []string{common.COMPLETED, common.FAILED, common.RUNNING, common.RUNNING, common.SCHEDULED, common.STOPPED, "UNSTART", "UNSTART", "UNSTART", "UNSTART"}
	for _, desc := range []bool{false, true} {
		documents, total, err = dao.ListByKBIDWithOptions(t.Context(), db, DocumentListOptions{
			KbID: "kb-legacy", OrderBy: "ingestion_status", Desc: desc, Limit: len(tests),
		})
		if err != nil || total != int64(len(tests)) || len(documents) != len(tests) {
			t.Fatalf("sort legacy statuses (desc=%t): got %d (total %d), err %v", desc, len(documents), total, err)
		}
		for i, document := range documents {
			want := wantAscending[i]
			if desc {
				want = wantAscending[len(wantAscending)-1-i]
			}
			if document.IngestionStatus == nil || *document.IngestionStatus != want {
				t.Errorf("sorted status %d (desc=%t) = %v, want %s", i, desc, document.IngestionStatus, want)
			}
		}
	}

	for _, test := range tests {
		var stored string
		if err := db.Table("document").Select("run").Where("id = ?", "doc-"+test.id).Scan(&stored).Error; err != nil {
			t.Fatalf("read legacy run for %s: %v", test.id, err)
		}
		if stored != test.run {
			t.Fatalf("legacy run for %s changed from %q to %q", test.id, test.run, stored)
		}
	}
}

func TestDocumentListDeduplicatesHistoricalIngestionTasks(t *testing.T) {
	db := setupDocumentTestDB(t)
	if err := db.AutoMigrate(
		&entity.User{},
		&entity.UserCanvas{},
		&entity.File{},
		&entity.File2Document{},
		&entity.IngestionTask{},
	); err != nil {
		t.Fatalf("migrate document-list dependencies: %v", err)
	}
	if err := db.Exec("DROP INDEX idx_ingestion_task_document_id").Error; err != nil {
		t.Fatalf("drop ingestion task unique index: %v", err)
	}

	if err := db.Create(&entity.Document{
		ID:           "doc-duplicate-tasks",
		KbID:         "kb-1",
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
		SourceType:   "local",
		Type:         "document",
		CreatedBy:    "user-1",
		Name:         sp("duplicate-tasks.pdf"),
		Suffix:       "pdf",
	}).Error; err != nil {
		t.Fatalf("create document: %v", err)
	}
	if err := db.Create(&entity.File{
		ID:        "file-duplicate-tasks",
		ParentID:  "parent-1",
		TenantID:  "tenant-1",
		CreatedBy: "user-1",
		Name:      "duplicate-tasks.pdf",
		Type:      "document",
	}).Error; err != nil {
		t.Fatalf("create file: %v", err)
	}
	if err := db.Create(&entity.File2Document{
		ID:         "link-duplicate-tasks",
		FileID:     sp("file-duplicate-tasks"),
		DocumentID: sp("doc-duplicate-tasks"),
	}).Error; err != nil {
		t.Fatalf("link file to document: %v", err)
	}

	oldTaskTime := int64(100)
	newTaskTime := int64(200)
	for _, task := range []*entity.IngestionTask{
		{
			ID:         "task-old",
			UserID:     "user-1",
			DocumentID: "doc-duplicate-tasks",
			DatasetID:  "kb-1",
			Status:     "FAILED",
			BaseModel:  entity.BaseModel{CreateTime: &oldTaskTime},
		},
		{
			ID:         "task-new",
			UserID:     "user-1",
			DocumentID: "doc-duplicate-tasks",
			DatasetID:  "kb-1",
			Status:     "SCHEDULED",
			BaseModel:  entity.BaseModel{CreateTime: &newTaskTime},
		},
	} {
		if err := db.Create(task).Error; err != nil {
			t.Fatalf("create ingestion task %s: %v", task.ID, err)
		}
	}

	documents, total, err := NewDocumentDAO().ListByKBIDWithOptions(t.Context(), db, DocumentListOptions{
		KbID:    "kb-1",
		OrderBy: "create_time",
		Desc:    true,
		Offset:  0,
		Limit:   10,
	})
	if err != nil {
		t.Fatalf("list documents: %v", err)
	}
	if total != 1 || len(documents) != 1 {
		t.Fatalf("listed %d documents (total %d), want 1", len(documents), total)
	}
	if documents[0].IngestionStatus == nil || *documents[0].IngestionStatus != "SCHEDULED" {
		t.Fatalf("ingestion status = %v, want %q", documents[0].IngestionStatus, "SCHEDULED")
	}
}

func TestDocumentGetByDocumentIDAndDatasetIDUsesKBID(t *testing.T) {
	db := setupDocumentTestDB(t)

	db.Create(&entity.Document{ID: "doc1", KbID: "kb1", Name: sp("Doc 1"), CreatedBy: "user1", ParserConfig: entity.JSONMap{}})
	db.Create(&entity.Document{ID: "doc1-other", KbID: "kb2", Name: sp("Doc 2"), CreatedBy: "user1", ParserConfig: entity.JSONMap{}})
	ctx := t.Context()
	dao := NewDocumentDAO()
	doc, err := dao.GetByDocumentIDAndDatasetID(ctx, db, "doc1", "kb1")
	if err != nil {
		t.Fatalf("GetByDocumentIDAndDatasetID failed: %v", err)
	}
	if doc.ID != "doc1" || doc.KbID != "kb1" {
		t.Fatalf("unexpected document: id=%s kb_id=%s", doc.ID, doc.KbID)
	}

	if _, err = dao.GetByDocumentIDAndDatasetID(ctx, db, "doc1", "kb2"); err == nil {
		t.Fatal("expected no match when document does not belong to dataset")
	}
}

func TestDocumentGetChunkingConfigScansParserConfig(t *testing.T) {
	db := setupDocumentTestDB(t)

	if err := db.Create(&entity.Tenant{ID: "tenant1", ParserIDs: "naive"}).Error; err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	joined := entity.TenantMembershipStatusJoined
	if err := db.Create(&entity.UserTenant{
		ID: "ut-tenant1", UserID: "tenant1", TenantID: "tenant1", Role: "owner", Status: &joined,
		LLMID: "llm1", EmbdID: "embd1", ASRID: "asr1", Img2TxtID: "img2txt1", RerankID: "rerank1",
	}).Error; err != nil {
		t.Fatalf("create owner membership: %v", err)
	}
	if err := db.Create(&entity.Knowledgebase{
		ID:           "kb1",
		TenantID:     "tenant1",
		Name:         "Dataset 1",
		Language:     sp("English"),
		EmbdID:       "kb-embd1",
		Permission:   "me",
		CreatedBy:    "user1",
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("create knowledgebase: %v", err)
	}
	if err := db.Create(&entity.Document{
		ID:           "doc1",
		KbID:         "kb1",
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{"chunk_token_num": float64(128), "delimiter": "\\n"},
		SourceType:   "local",
		Type:         "doc",
		CreatedBy:    "user1",
		Size:         42,
		Suffix:       ".txt",
	}).Error; err != nil {
		t.Fatalf("create document: %v", err)
	}
	ctx := t.Context()
	dao := NewDocumentDAO()
	config, err := dao.GetChunkingConfig(ctx, db, "doc1")
	if err != nil {
		t.Fatalf("GetChunkingConfig failed: %v", err)
	}
	parserConfig, ok := config["parser_config"].(entity.JSONMap)
	if !ok {
		t.Fatalf("parser_config type = %T, want entity.JSONMap", config["parser_config"])
	}
	if parserConfig["chunk_token_num"] != float64(128) || parserConfig["delimiter"] != "\\n" {
		t.Fatalf("unexpected parser_config: %#v", parserConfig)
	}
	if config["tenant_id"] != "tenant1" || config["embd_id"] != "kb-embd1" {
		t.Fatalf("unexpected joined config: %#v", config)
	}
}

func TestDocumentDAOGetParsingStatusByKBID(t *testing.T) {
	db := setupDocumentTestDB(t)
	if err := db.AutoMigrate(&entity.IngestionTask{}); err != nil {
		t.Fatalf("migrate IngestionTask: %v", err)
	}

	// doc-unstart: no task
	if err := db.Create(&entity.Document{ID: "doc-1", KbID: "kb-status", ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatalf("create doc-1: %v", err)
	}
	// doc-running: task RUNNING
	if err := db.Create(&entity.Document{ID: "doc-2", KbID: "kb-status", ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatalf("create doc-2: %v", err)
	}
	if err := db.Create(&entity.IngestionTask{ID: "task-2", DocumentID: "doc-2", Status: common.RUNNING}).Error; err != nil {
		t.Fatalf("create task-2: %v", err)
	}
	// doc-completed: task COMPLETED
	if err := db.Create(&entity.Document{ID: "doc-3", KbID: "kb-status", ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatalf("create doc-3: %v", err)
	}
	if err := db.Create(&entity.IngestionTask{ID: "task-3", DocumentID: "doc-3", Status: common.COMPLETED}).Error; err != nil {
		t.Fatalf("create task-3: %v", err)
	}
	// doc-failed: task FAILED
	if err := db.Create(&entity.Document{ID: "doc-4", KbID: "kb-status", ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatalf("create doc-4: %v", err)
	}
	if err := db.Create(&entity.IngestionTask{ID: "task-4", DocumentID: "doc-4", Status: common.FAILED}).Error; err != nil {
		t.Fatalf("create task-4: %v", err)
	}
	// doc-stopped: task STOPPED
	if err := db.Create(&entity.Document{ID: "doc-5", KbID: "kb-status", ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatalf("create doc-5: %v", err)
	}
	if err := db.Create(&entity.IngestionTask{ID: "task-5", DocumentID: "doc-5", Status: common.STOPPED}).Error; err != nil {
		t.Fatalf("create task-5: %v", err)
	}

	dao := NewDocumentDAO()
	counts, err := dao.GetParsingStatusByKBID(t.Context(), db, "kb-status")
	if err != nil {
		t.Fatalf("GetParsingStatusByKBID failed: %v", err)
	}
	if counts["unstart_count"] != 1 {
		t.Errorf("unstart_count = %d, want 1", counts["unstart_count"])
	}
	if counts["running_count"] != 1 {
		t.Errorf("running_count = %d, want 1", counts["running_count"])
	}
	if counts["done_count"] != 1 {
		t.Errorf("done_count = %d, want 1", counts["done_count"])
	}
	if counts["fail_count"] != 1 {
		t.Errorf("fail_count = %d, want 1", counts["fail_count"])
	}
	if counts["cancel_count"] != 1 {
		t.Errorf("cancel_count = %d, want 1", counts["cancel_count"])
	}
}

func sp(s string) *string { return &s }

func TestDocumentListParserConfigsByKBIDs(t *testing.T) {
	db := setupDocumentTestDB(t)
	dao := NewDocumentDAO()
	ctx := t.Context()

	// Empty kbIDs returns nil, nil
	res, err := dao.ListParserConfigsByKBIDs(ctx, db, nil, nil)
	if err != nil || res != nil {
		t.Fatalf("expected nil, nil for empty kbIDs, got res=%v, err=%v", res, err)
	}

	res, err = dao.ListParserConfigsByKBIDs(ctx, db, []string{"kb-1"}, nil)
	if err != nil || len(res) != 0 {
		t.Fatalf("expected no parser configs for empty document IDs, got res=%v, err=%v", res, err)
	}

	// Doc 1: no tag_file_id (should be filtered out by SQL query)
	db.Create(&entity.Document{
		ID:           "doc-no-tag",
		KbID:         "kb-1",
		ParserConfig: entity.JSONMap{"pages": []any{1, 5}},
	})
	// Doc 2: empty parser_config
	db.Create(&entity.Document{
		ID:           "doc-empty-config",
		KbID:         "kb-1",
		ParserConfig: entity.JSONMap{},
	})
	// Doc 3: has tag_file_id
	db.Create(&entity.Document{
		ID:   "doc-with-tag-1",
		KbID: "kb-1",
		ParserConfig: entity.JSONMap{
			"tags": map[string]any{"tag_file_id": "file-1"},
		},
	})
	// Doc 4: identical parser_config in kb-1 (should collapse via DISTINCT)
	db.Create(&entity.Document{
		ID:   "doc-with-tag-1-dup",
		KbID: "kb-1",
		ParserConfig: entity.JSONMap{
			"tags": map[string]any{"tag_file_id": "file-1"},
		},
	})
	// Doc 5: distinct tag in kb-1
	db.Create(&entity.Document{
		ID:   "doc-with-tag-2",
		KbID: "kb-1",
		ParserConfig: entity.JSONMap{
			"tags": map[string]any{"tag_file_id": "file-2"},
		},
	})
	// Doc 6: tag in kb-2
	db.Create(&entity.Document{
		ID:   "doc-with-tag-kb2",
		KbID: "kb-2",
		ParserConfig: entity.JSONMap{
			"Extractor:Auto": map[string]any{
				"tags": map[string]any{"tag_file_id": "file-3"},
			},
		},
	})

	res, err = dao.ListParserConfigsByKBIDs(ctx, db, []string{"kb-1", "kb-2"}, []string{
		"doc-no-tag", "doc-empty-config", "doc-with-tag-1", "doc-with-tag-1-dup", "doc-with-tag-2", "doc-with-tag-kb2",
	})
	if err != nil {
		t.Fatalf("ListParserConfigsByKBIDs failed: %v", err)
	}

	if len(res["kb-1"]) != 2 {
		t.Fatalf("expected 2 distinct configs for kb-1, got %d: %v", len(res["kb-1"]), res["kb-1"])
	}
	if len(res["kb-2"]) != 1 {
		t.Fatalf("expected 1 config for kb-2, got %d: %v", len(res["kb-2"]), res["kb-2"])
	}
}

// The suffix and status counters are group totals, so they must come out the
// same whether the database groups them or every row is tallied: a status
// shared across suffixes is added up, an empty suffix is left out of the
// suffix counter but still counted, and the list filters still apply.
func TestGetFilterByKBIDGroupsSuffixAndStatus(t *testing.T) {
	db := setupDocumentTestDB(t)
	if err := db.AutoMigrate(
		&entity.File{},
		&entity.File2Document{},
		&entity.IngestionTask{},
	); err != nil {
		t.Fatalf("migrate document-list dependencies: %v", err)
	}
	create := func(value interface{}) {
		t.Helper()
		if err := db.Create(value).Error; err != nil {
			t.Fatalf("create %T: %v", value, err)
		}
	}
	docs := []struct {
		id, kb, suffix, status string
	}{
		{"pdf-done-1", "kb-1", "pdf", common.COMPLETED},
		{"pdf-done-2", "kb-1", "pdf", common.COMPLETED},
		{"pdf-failed", "kb-1", "pdf", common.FAILED},
		{"txt-done", "kb-1", "txt", common.COMPLETED},
		{"no-suffix", "kb-1", "", ""},
		{"other-kb", "kb-2", "pdf", common.COMPLETED},
	}
	for _, doc := range docs {
		create(&entity.Document{ID: doc.id, KbID: doc.kb, Suffix: doc.suffix, ParserConfig: entity.JSONMap{}, Name: sp(doc.id)})
		create(&entity.File{ID: "file-" + doc.id, ParentID: "parent-1", TenantID: "tenant-1", CreatedBy: "user-1", Name: doc.id, Type: "document"})
		create(&entity.File2Document{ID: "link-" + doc.id, FileID: sp("file-" + doc.id), DocumentID: sp(doc.id)})
		if doc.status != "" {
			create(&entity.IngestionTask{ID: "task-" + doc.id, DocumentID: doc.id, DatasetID: doc.kb, Status: doc.status})
		}
	}

	dao := NewDocumentDAO()
	filters, total, err := dao.GetFilterByKBID(t.Context(), db, DocumentListOptions{KbID: "kb-1"})
	if err != nil {
		t.Fatalf("GetFilterByKBID: %v", err)
	}
	if total != 5 {
		t.Errorf("total = %d, want 5", total)
	}
	if got, want := filters["suffix"].(map[string]int64), map[string]int64{"pdf": 3, "txt": 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("suffix = %v, want %v", got, want)
	}
	if got, want := filters["ingestion_status"].(map[string]int64), map[string]int64{common.COMPLETED: 3, common.FAILED: 1, "UNSTART": 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("ingestion_status = %v, want %v", got, want)
	}

	filters, total, err = dao.GetFilterByKBID(t.Context(), db, DocumentListOptions{KbID: "kb-1", Suffixes: []string{"pdf"}})
	if err != nil || total != 3 {
		t.Fatalf("GetFilterByKBID(pdf): total %d, err %v", total, err)
	}
	if got, want := filters["ingestion_status"].(map[string]int64), map[string]int64{common.COMPLETED: 2, common.FAILED: 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("ingestion_status(pdf) = %v, want %v", got, want)
	}
}

// TestGetFilterByKBIDGroupsOnDerivedColumns pins the SQL shape the counter
// aggregation depends on under MySQL's ONLY_FULL_GROUP_BY mode: the status
// CASE reads ingestion_task.status, so it is computed per row inside a derived
// table and the outer query aggregates over the derived columns only. Grouping
// the expression itself - or its SELECT alias - makes MySQL reject the query
// with error 1055.
func TestGetFilterByKBIDGroupsOnDerivedColumns(t *testing.T) {
	db := setupDocumentTestDB(t)
	if err := db.AutoMigrate(
		&entity.File{},
		&entity.File2Document{},
		&entity.IngestionTask{},
	); err != nil {
		t.Fatalf("migrate document-list dependencies: %v", err)
	}

	var logged bytes.Buffer
	loggingDB := db.Session(&gorm.Session{
		Logger: logger.New(log.New(&logged, "", 0), logger.Config{LogLevel: logger.Info, SlowThreshold: time.Minute}),
	})

	dao := NewDocumentDAO()
	if _, _, err := dao.GetFilterByKBID(t.Context(), loggingDB, DocumentListOptions{KbID: "kb-1"}); err != nil {
		t.Fatalf("GetFilterByKBID: %v", err)
	}

	sql := strings.ToLower(logged.String())
	groupStart := strings.Index(sql, "group by")
	if groupStart < 0 {
		t.Fatalf("no GROUP BY in logged SQL: %s", logged.String())
	}
	groupBy := sql[groupStart:]
	if !strings.HasPrefix(groupBy, "group by doc_rows.suffix") || !strings.Contains(groupBy, "doc_rows.ingestion_status") {
		t.Fatalf("GROUP BY must aggregate the derived columns, got: %s", logged.String())
	}
	// The status expression references ingestion_task.status; grouping on it
	// is exactly what ONLY_FULL_GROUP_BY rejects.
	if strings.Contains(groupBy, "ingestion_task") || strings.Contains(groupBy, "case") {
		t.Fatalf("GROUP BY references the status expression instead of the derived columns: %s", logged.String())
	}
	if !strings.Contains(sql, "from (select") {
		t.Fatalf("status must be computed in a derived table, got: %s", logged.String())
	}
}

// TestDocumentListStatusLetsARestoreDecideOnlyForRestoredContent pins where a
// restore is allowed to change what a document row shows. A document no restore
// touched keeps the status of its latest run - including a failure - so an
// ingestion outcome is never re-read from the content counters. A restored
// document is the one case the run cannot answer for, because a restore is not a
// run: the marker says the content came from a version, and the chunk count says
// whether any chunk came back with it.
func TestDocumentListStatusLetsARestoreDecideOnlyForRestoredContent(t *testing.T) {
	db := setupDocumentTestDB(t)
	if err := db.AutoMigrate(
		&entity.User{},
		&entity.UserCanvas{},
		&entity.File{},
		&entity.File2Document{},
		&entity.IngestionTask{},
	); err != nil {
		t.Fatalf("migrate document-list dependencies: %v", err)
	}

	restored := int64(1)
	tests := []struct {
		id              string
		task            string
		chunkNum        int64
		restoredVersion *int64
		want            string
	}{
		{id: "parsed", task: common.COMPLETED, chunkNum: 3, want: common.COMPLETED},
		{id: "failed", task: common.FAILED, want: common.FAILED},
		// The run after the restored version failed, but the content is the
		// version's: the file reads as parsed.
		{id: "restored-chunks", task: common.FAILED, chunkNum: 2, restoredVersion: &restored, want: common.COMPLETED},
		// The version held no chunk for the document, so it reads as never parsed
		// even though the last run completed.
		{id: "restored-empty", task: common.COMPLETED, restoredVersion: &restored, want: common.UNSTART},
		// A run in flight still wins: the restore only decides the terminal state.
		{id: "restored-running", task: common.RUNNING, restoredVersion: &restored, want: common.RUNNING},
	}
	for _, test := range tests {
		documentID := "doc-" + test.id
		if err := db.Create(&entity.Document{
			ID: documentID, KbID: "kb-1", ParserID: "naive", ParserConfig: entity.JSONMap{},
			SourceType: "local", Type: "document", CreatedBy: "user-1",
			Name: sp(test.id), Suffix: "pdf",
			ChunkNum: test.chunkNum, RestoredVersion: test.restoredVersion,
		}).Error; err != nil {
			t.Fatalf("create document %s: %v", documentID, err)
		}
		if err := db.Create(&entity.File{
			ID: "file-" + test.id, ParentID: "parent-1", TenantID: "tenant-1",
			CreatedBy: "user-1", Name: test.id, Type: "document",
		}).Error; err != nil {
			t.Fatalf("create file for %s: %v", documentID, err)
		}
		if err := db.Create(&entity.File2Document{
			ID: "link-" + test.id, FileID: sp("file-" + test.id), DocumentID: sp(documentID),
		}).Error; err != nil {
			t.Fatalf("link file to %s: %v", documentID, err)
		}
		if err := db.Create(&entity.IngestionTask{
			ID: "task-" + test.id, UserID: "user-1", DocumentID: documentID,
			DatasetID: "kb-1", Status: test.task,
		}).Error; err != nil {
			t.Fatalf("create ingestion task for %s: %v", documentID, err)
		}
	}

	dao := NewDocumentDAO()
	documents, total, err := dao.ListByKBIDWithOptions(t.Context(), db, DocumentListOptions{
		KbID: "kb-1", OrderBy: "create_time", Desc: true, Limit: len(tests),
	})
	if err != nil {
		t.Fatalf("list documents: %v", err)
	}
	if total != int64(len(tests)) || len(documents) != len(tests) {
		t.Fatalf("listed %d documents (total %d), want %d", len(documents), total, len(tests))
	}
	statusByID := make(map[string]string, len(documents))
	for _, document := range documents {
		if document.IngestionStatus != nil {
			statusByID[document.ID] = *document.IngestionStatus
		}
	}
	for _, test := range tests {
		if got := statusByID["doc-"+test.id]; got != test.want {
			t.Errorf("status for doc-%s = %q, want %q", test.id, got, test.want)
		}
	}

	// The filters and the facet counts read the same expression, so a restored
	// document is filterable by the status the list shows it as.
	completedOpts := DocumentListOptions{KbID: "kb-1", RunStatuses: []string{common.COMPLETED}, Limit: len(tests)}
	ids, err := dao.ListIDsByKBIDWithOptions(t.Context(), db, completedOpts)
	if err != nil {
		t.Fatalf("filter completed documents: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("completed documents = %v, want the parsed one and the restored one", ids)
	}
	completed := map[string]struct{}{}
	for _, id := range ids {
		completed[id] = struct{}{}
	}
	for _, want := range []string{"doc-parsed", "doc-restored-chunks"} {
		if _, ok := completed[want]; !ok {
			t.Fatalf("completed documents = %v, want %s among them", ids, want)
		}
	}
}

// The terminal reset must not land on a document a retry has already rebound to
// a replacement run: the claim stamp written when that run started is the fence,
// so a reset that still carries the failed run's stamp changes nothing.
func TestDocumentDAOResetRunProgressKeepsAReclaimedDocument(t *testing.T) {
	db := setupDocumentTestDB(t)
	failedClaim := time.Now().Add(-time.Minute).Truncate(time.Second)
	replacementClaim := time.Now().Truncate(time.Second)
	if err := db.Create(&entity.Document{
		ID: "doc-reset", KbID: "kb-reset", ParserConfig: entity.JSONMap{},
		Progress: 0, ProcessBeginAt: &replacementClaim,
	}).Error; err != nil {
		t.Fatalf("create doc: %v", err)
	}

	documentDAO := NewDocumentDAO()
	changed, err := documentDAO.ResetRunProgress(t.Context(), db, "doc-reset", RunProgressFence{ClaimAt: &failedClaim}, float64Ptr(42))
	if err != nil {
		t.Fatalf("reset progress with a stale claim: %v", err)
	}
	if changed != 0 {
		t.Fatalf("a stale claim changed %d rows, want 0", changed)
	}
	doc, err := documentDAO.GetByID(t.Context(), db, "doc-reset")
	if err != nil {
		t.Fatalf("load doc: %v", err)
	}
	if doc.Progress != 0 || doc.ProcessDuration != 0 {
		t.Fatalf("document progress/duration = %v/%v, want the replacement run's 0/0", doc.Progress, doc.ProcessDuration)
	}

	// The run that owns the current claim does reset the gauge.
	changed, err = documentDAO.ResetRunProgress(t.Context(), db, "doc-reset", RunProgressFence{ClaimAt: &replacementClaim}, float64Ptr(42))
	if err != nil {
		t.Fatalf("reset progress with the current claim: %v", err)
	}
	if changed != 1 {
		t.Fatalf("the owning claim changed %d rows, want 1", changed)
	}
	doc, err = documentDAO.GetByID(t.Context(), db, "doc-reset")
	if err != nil {
		t.Fatalf("reload doc: %v", err)
	}
	if doc.Progress != -1 || doc.ProcessDuration != 42 {
		t.Fatalf("document progress/duration = %v/%v, want -1/42", doc.Progress, doc.ProcessDuration)
	}
}

// A document that never carried a claim is only reset while it still carries
// none: the first claim makes it another run's row.
func TestDocumentDAOResetRunProgressFencesAnUnclaimedDocument(t *testing.T) {
	db := setupDocumentTestDB(t)
	if err := db.Create(&entity.Document{
		ID: "doc-unclaimed", KbID: "kb-reset", ParserConfig: entity.JSONMap{}, Progress: 0,
	}).Error; err != nil {
		t.Fatalf("create doc: %v", err)
	}

	documentDAO := NewDocumentDAO()
	changed, err := documentDAO.ResetRunProgress(t.Context(), db, "doc-unclaimed", RunProgressFence{}, float64Ptr(0))
	if err != nil {
		t.Fatalf("reset an unclaimed document: %v", err)
	}
	if changed != 1 {
		t.Fatalf("an unclaimed document changed %d rows, want 1", changed)
	}

	claimedAt := time.Now().Truncate(time.Second)
	if err := db.Model(&entity.Document{}).Where("id = ?", "doc-unclaimed").
		Updates(map[string]any{"progress": float64(0), "process_begin_at": claimedAt}).Error; err != nil {
		t.Fatalf("claim the document: %v", err)
	}
	changed, err = documentDAO.ResetRunProgress(t.Context(), db, "doc-unclaimed", RunProgressFence{}, float64Ptr(0))
	if err != nil {
		t.Fatalf("reset after the claim: %v", err)
	}
	if changed != 0 {
		t.Fatalf("a claimed document changed %d rows, want 0", changed)
	}
	doc, err := documentDAO.GetByID(t.Context(), db, "doc-unclaimed")
	if err != nil {
		t.Fatalf("load doc: %v", err)
	}
	if doc.Progress != 0 {
		t.Fatalf("document progress = %v, want the new run's 0", doc.Progress)
	}
}

// Two runs can be stamped with the same process_begin_at: the column may keep
// only second precision, and a re-parse within the same second is possible. The
// run binding on the task row is what separates them, so a stale run's reset
// must not land on the replacement run even when the stamps are equal.
func TestDocumentDAOResetRunProgressFencesOnTheRunNotOnlyTheStamp(t *testing.T) {
	db := setupDocumentTestDB(t)
	sharedClaim := time.Now().Truncate(time.Second)
	if err := db.Create(&entity.Document{
		ID: "doc-run-fence", KbID: "kb-reset", ParserConfig: entity.JSONMap{},
		Progress: 0, ProcessBeginAt: &sharedClaim,
	}).Error; err != nil {
		t.Fatalf("create doc: %v", err)
	}
	if err := db.Create(&entity.IngestionTask{
		ID: "task-run-fence", DocumentID: "doc-run-fence",
	}).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}

	documentDAO := NewDocumentDAO()
	// The task now names the replacement run, while the stale run still holds
	// the same stamp the document carries.
	replacementRun := "run-replacement"
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", "task-run-fence").
		Update("pipeline_log_id", replacementRun).Error; err != nil {
		t.Fatalf("rebind task: %v", err)
	}
	changed, err := documentDAO.ResetRunProgress(t.Context(), db, "doc-run-fence",
		RunProgressFence{TaskID: "task-run-fence", RunID: "run-stale", ClaimAt: &sharedClaim}, float64Ptr(42))
	if err != nil {
		t.Fatalf("reset with a stale run and an equal stamp: %v", err)
	}
	if changed != 0 {
		t.Fatalf("a stale run with an equal stamp changed %d rows, want 0", changed)
	}

	// The same reset from the run the task actually names does clear the gauge,
	// including when the stamp could not be read: a failed claim read must not
	// leave a terminal run's gauge active.
	changed, err = documentDAO.ResetRunProgress(t.Context(), db, "doc-run-fence",
		RunProgressFence{TaskID: "task-run-fence", RunID: replacementRun}, float64Ptr(42))
	if err != nil {
		t.Fatalf("reset without a readable stamp: %v", err)
	}
	if changed != 1 {
		t.Fatalf("the owning run changed %d rows, want 1", changed)
	}
	doc, err := documentDAO.GetByID(t.Context(), db, "doc-run-fence")
	if err != nil {
		t.Fatalf("load doc: %v", err)
	}
	if doc.Progress != -1 || doc.ProcessDuration != 42 {
		t.Fatalf("document progress/duration = %v/%v, want -1/42", doc.Progress, doc.ProcessDuration)
	}
}

// A reset whose claim stamp could not be read has no measurement to store, so
// it must clear the gauge without erasing the duration an earlier progress
// flush wrote.
func TestDocumentDAOResetRunProgressKeepsTheStoredDurationWithoutAStamp(t *testing.T) {
	db := setupDocumentTestDB(t)
	claim := time.Now().Add(-time.Minute).Truncate(time.Second)
	if err := db.Create(&entity.Document{
		ID: "doc-keep-duration", KbID: "kb-reset", ParserConfig: entity.JSONMap{},
		Progress: 0, ProcessBeginAt: &claim, ProcessDuration: 12.5,
	}).Error; err != nil {
		t.Fatalf("create doc: %v", err)
	}
	if err := db.Create(&entity.IngestionTask{
		ID: "task-keep-duration", DocumentID: "doc-keep-duration", PipelineLogID: ptrString("run-keep-duration"),
	}).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}

	documentDAO := NewDocumentDAO()
	changed, err := documentDAO.ResetRunProgress(t.Context(), db, "doc-keep-duration",
		RunProgressFence{TaskID: "task-keep-duration", RunID: "run-keep-duration"}, nil)
	if err != nil {
		t.Fatalf("reset without a stamp: %v", err)
	}
	if changed != 1 {
		t.Fatalf("reset without a stamp changed %d rows, want 1", changed)
	}
	doc, err := documentDAO.GetByID(t.Context(), db, "doc-keep-duration")
	if err != nil {
		t.Fatalf("load doc: %v", err)
	}
	if doc.Progress != -1 {
		t.Fatalf("document progress = %v, want -1", doc.Progress)
	}
	if doc.ProcessDuration != 12.5 {
		t.Fatalf("document duration = %v, want the stored 12.5", doc.ProcessDuration)
	}
}

func float64Ptr(v float64) *float64 { return &v }
