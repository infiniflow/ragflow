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

package dataset

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/service"
	"ragflow/internal/storage"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"
)

func TestDeleteDatasetRemovesTemporaryFiles(t *testing.T) {
	db := setupDatasetDelete(t, "kb-1", "tracked")
	store := storage.NewMemoryStorage()
	if err := store.Put(t.Context(), "kb-1", "tracked", []byte("content")); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(t.Context(), "kb-1", "temporary", []byte("content")); err != nil {
		t.Fatal(err)
	}
	useStorage(t, store)
	core, logs := observer.New(zapcore.InfoLevel)
	previousLogger := common.Logger
	common.Logger = zap.New(core)
	t.Cleanup(func() { common.Logger = previousLogger })

	kb, err := dao.NewKnowledgebaseDAO().GetByID(t.Context(), db, "kb-1")
	if err != nil {
		t.Fatal(err)
	}
	service := testDatasetUpdateService(t)
	plan, err := service.DeleteDatasetTx(t.Context(), db, kb)
	if err != nil {
		t.Fatalf("delete dataset with temporary file: %v", err)
	}
	service.CleanupDatasetExternal(t.Context(), plan)
	if store.ObjExist(t.Context(), "kb-1", "temporary") {
		t.Fatal("dataset deletion retained a temporary object")
	}
	if store.ObjExist(t.Context(), "kb-1", "tracked") {
		t.Fatal("dataset deletion retained a document object")
	}
	if store.BucketExists(t.Context(), "kb-1") {
		t.Fatal("dataset deletion retained the bucket")
	}
	var count int64
	if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("dataset retained after deletion: count=%d, err=%v", count, err)
	}
	if entries := logs.FilterMessage("Removed dataset document object").All(); len(entries) != 1 || entries[0].ContextMap()["location"] != "tracked" || entries[0].ContextMap()["dataset"] != "Dataset (kb-1)" {
		t.Errorf("document deletion logs = %v", entries)
	}
	if entries := logs.FilterMessage("Deleted dataset").All(); len(entries) != 1 || entries[0].ContextMap()["dataset"] != "Dataset (kb-1)" {
		t.Errorf("dataset deletion logs = %v", entries)
	}
}

func TestDeleteDatasetContinuesWhenStorageIsMissing(t *testing.T) {
	db := setupDatasetDelete(t, "kb-1", "missing")
	useStorage(t, storage.NewMemoryStorage())
	kb, err := dao.NewKnowledgebaseDAO().GetByID(t.Context(), db, "kb-1")
	if err != nil {
		t.Fatal(err)
	}
	svc := testDatasetUpdateService(t)
	plan, err := svc.DeleteDatasetTx(t.Context(), db, kb)
	if err != nil {
		t.Fatalf("delete dataset with missing storage: %v", err)
	}
	svc.CleanupDatasetExternal(t.Context(), plan)
	var count int64
	if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("dataset retained after missing storage: count=%d, err=%v", count, err)
	}
}

func TestDeleteDatasetRemovesIngestionTasks(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ensureDatasetTestMembership(t, "tenant-1", "tenant-1", "owner")
	// DeleteDatasets normalizes ids via uuid.Parse then strips dashes.
	kbID := "11111111111111111111111111111111"
	insertDatasetUpdateKB(t, kbID, "tenant-1", "Dataset")
	insertDatasetUpdateKB(t, "kb-2", "tenant-1", "Other")
	for _, row := range [][2]string{{"doc-1", kbID}, {"doc-2", "kb-2"}, {"doc-3", kbID}} {
		if err := db.Exec("INSERT INTO document (id, kb_id, name, parser_id, parser_config, type, created_by, suffix, location) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)", row[0], row[1], row[0], "general", "{}", "pdf", "tenant-1", "pdf", "").Error; err != nil {
			t.Fatal(err)
		}
	}
	tasks := []entity.IngestionTask{
		{ID: "task-1", UserID: "tenant-1", DocumentID: "doc-1", DatasetID: kbID, Status: common.SCHEDULED},
		{ID: "task-2", UserID: "tenant-1", DocumentID: "doc-2", DatasetID: "kb-2", Status: common.SCHEDULED},
		{ID: "task-3", UserID: "tenant-1", DocumentID: "doc-3", DatasetID: kbID, Status: common.RUNNING},
	}
	if err := db.Create(&tasks).Error; err != nil {
		t.Fatal(err)
	}
	logs := []entity.IngestionTaskLog{
		{TaskID: "task-1", Checkpoint: entity.JSONMap{}},
		{TaskID: "task-2", Checkpoint: entity.JSONMap{}},
		{TaskID: "task-3", Checkpoint: entity.JSONMap{}},
	}
	if err := db.Create(&logs).Error; err != nil {
		t.Fatal(err)
	}
	useStorage(t, storage.NewMemoryStorage())

	svc := testDatasetUpdateService(t)
	svc.taskStopWait = 600 * time.Millisecond
	svc.docEngine = &countingDeleteEngine{}
	start := time.Now()
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.DeleteDatasets(ctx, []string{kbID}, false); err != nil || code != common.CodeSuccess {
		t.Fatalf("delete datasets: code=%v err=%v", code, err)
	}
	if elapsed := time.Since(start); elapsed < svc.taskStopWait {
		t.Fatalf("DeleteDatasets returned after %v, want it to wait %v for the active task", elapsed, svc.taskStopWait)
	}
	var remaining []string
	if err := db.Model(&entity.IngestionTask{}).Order("id").Pluck("id", &remaining).Error; err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 1 || remaining[0] != "task-2" {
		t.Fatalf("ingestion tasks after deleting the dataset = %v, want [task-2] (RUNNING task removed after the bounded wait)", remaining)
	}
	if err := service.NewIngestionTaskService().RecordMessage(ctx, "run-3", "task-3", "late worker event"); err != nil {
		t.Fatalf("record late event: %v", err)
	}

	var logTasks []string
	if err := db.Model(&entity.IngestionTaskLog{}).Pluck("task_id", &logTasks).Error; err != nil {
		t.Fatal(err)
	}
	if len(logTasks) != 1 || logTasks[0] != "task-2" {
		t.Fatalf("ingestion task logs after deleting the dataset = %v, want the log of task-2 only", logTasks)
	}
}

func TestDeleteDatasetAbortsWhenStoppingTasksFails(t *testing.T) {
	queryErr := errors.New("ingestion query failed")
	for _, tc := range []struct {
		name  string
		query int
		want  error
	}{
		{"initial query fails", 1, queryErr},
		{"settlement query fails", 2, queryErr},
		{"canceled during wait", 2, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			ensureDatasetTestMembership(t, "tenant-1", "tenant-1", "owner")
			kbID := "11111111111111111111111111111111"
			insertDatasetUpdateKB(t, kbID, "tenant-1", "Dataset")
			task := entity.IngestionTask{ID: "task-1", UserID: "tenant-1", DatasetID: kbID, Status: common.STOPPING}
			if err := db.Create(&task).Error; err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(withDatasetTestContext(t.Context(), "tenant-1", "tenant-1"))
			defer cancel()
			queries := 0
			if err := db.Callback().Query().After("gorm:query").Register("fail_stop_query", func(tx *gorm.DB) {
				if tx.Statement.Table != "ingestion_task" {
					return
				}
				switch tx.Statement.Dest.(type) {
				case *[]entity.IngestionTask, *int64:
					queries++
					if queries == tc.query {
						if tc.want == context.Canceled {
							cancel()
						} else {
							_ = tx.AddError(tc.want)
						}
					}
				}
			}); err != nil {
				t.Fatal(err)
			}

			svc := testDatasetUpdateService(t)
			svc.docEngine = &countingDeleteEngine{}
			svc.taskStopWait = time.Second
			_, code, err := svc.DeleteDatasets(ctx, []string{kbID}, false)
			if _, lookupErr := dao.NewKnowledgebaseDAO().GetByID(t.Context(), db, kbID); lookupErr != nil {
				t.Errorf("dataset must survive a failed stop phase: %v", lookupErr)
			}
			if code != common.CodeServerError || !errors.Is(err, tc.want) {
				t.Fatalf("delete datasets: code=%v err=%v, want %v", code, err, tc.want)
			}
		})
	}
}

// countingDeleteEngine records how many engine deletes a dataset deletion
// performs, so the rollback test can assert that external cleanup never runs
// before the caller's transaction commits.
type countingDeleteEngine struct {
	fakeChatDocEngine
	engineType   string
	chunkCalls   int
	chunkCond    map[string]interface{}
	dropCalls    int
	metadataCall int
}

func (e *countingDeleteEngine) GetType() string {
	if e.engineType != "" {
		return e.engineType
	}
	return "fake"
}
func (e *countingDeleteEngine) DeleteChunks(_ context.Context, cond map[string]interface{}, _, _ string) (int64, error) {
	e.chunkCalls++
	e.chunkCond = cond
	return 0, nil
}
func (e *countingDeleteEngine) DropChunkStore(_ context.Context, _, _ string) error {
	e.dropCalls++
	return nil
}
func (e *countingDeleteEngine) DeleteMetadata(_ context.Context, _ map[string]interface{}, _ string) (int64, error) {
	e.metadataCall++
	return 0, nil
}

// TestDeleteDatasetTxUsesCallerDB verifies that a dataset delete writes through
// the db handle supplied by the caller, so that a caller-owned transaction owns
// the deletion. If the implementation ignores the passed handle and reaches for
// the global dao.DB, the outer rollback will not undo the delete and the rows
// will be gone — this test fails in that case. It also pins the post-commit
// cleanup contract: on rollback no storage object or engine data may be removed.
func TestDeleteDatasetTxUsesCallerDB(t *testing.T) {
	db := setupDatasetDelete(t, "kb-1", "tracked")
	fileID := "file-1"
	if err := db.Exec("INSERT INTO file (id, parent_id, tenant_id, created_by, name, type, source_type) VALUES (?, ?, ?, ?, ?, ?, ?)", fileID, "kb-1", "tenant-1", "tenant-1", "Dataset", "file", string(entity.FileSourceKnowledgebase)).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO file2document (id, file_id, document_id) VALUES (?, ?, ?)", "f2d-1", fileID, "doc-1").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO task (id, doc_id, task_type) VALUES (?, ?, ?)", "task-1", "doc-1", "general").Error; err != nil {
		t.Fatal(err)
	}
	store := storage.NewMemoryStorage()
	if err := store.Put(t.Context(), "kb-1", "tracked", []byte("content")); err != nil {
		t.Fatal(err)
	}
	useStorage(t, store)
	kb, err := dao.NewKnowledgebaseDAO().GetByID(t.Context(), db, "kb-1")
	if err != nil {
		t.Fatal(err)
	}

	eng := &countingDeleteEngine{}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	err = db.Transaction(func(tx *gorm.DB) error {
		if _, e := svc.DeleteDatasetTx(t.Context(), tx, kb); e != nil {
			return e
		}
		// Simulate a caller that rolls back: the plan is discarded and no
		// external cleanup is invoked.
		return errForceRollback
	})
	if !errors.Is(err, errForceRollback) {
		t.Fatalf("expected forced rollback error, got %v", err)
	}

	// The outer transaction rolled back: every row the delete touched must
	// still be present. If the delete used dao.DB instead of tx, these are gone.
	var kbCount int64
	if e := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Count(&kbCount).Error; e != nil || kbCount != 1 {
		t.Fatalf("rollback did not restore knowledgebase: count=%d, err=%v", kbCount, e)
	}
	var docCount int64
	if e := db.Model(&entity.Document{}).Where("id = ?", "doc-1").Count(&docCount).Error; e != nil || docCount != 1 {
		t.Fatalf("rollback did not restore document: count=%d, err=%v", docCount, e)
	}
	var fileCount int64
	if e := db.Model(&entity.File{}).Where("id = ?", fileID).Count(&fileCount).Error; e != nil || fileCount != 1 {
		t.Fatalf("rollback did not restore file: count=%d, err=%v", fileCount, e)
	}
	var mappingCount int64
	if e := db.Model(&entity.File2Document{}).Where("id = ?", "f2d-1").Count(&mappingCount).Error; e != nil || mappingCount != 1 {
		t.Fatalf("rollback did not restore file2document mapping: count=%d, err=%v", mappingCount, e)
	}
	var taskCount int64
	if e := db.Model(&entity.Task{}).Where("id = ?", "task-1").Count(&taskCount).Error; e != nil || taskCount != 1 {
		t.Fatalf("rollback did not restore task: count=%d, err=%v", taskCount, e)
	}

	// Post-commit cleanup contract: a rolled-back caller must not lose any
	// external resource. Current implementation deletes storage and engine data
	// before the transaction, so these two assertions fail on the red run.
	if !store.ObjExist(t.Context(), "kb-1", "tracked") {
		t.Fatal("rollback removed a storage object that should survive")
	}
	if eng.chunkCalls != 0 || eng.metadataCall != 0 {
		t.Fatalf("rollback ran engine cleanup: chunkCalls=%d metadataCall=%d", eng.chunkCalls, eng.metadataCall)
	}
}

var errForceRollback = errors.New("force rollback")

// TestDeleteDatasetCleanupAfterCommit verifies the standalone entry point:
// DeleteDatasets deletes the DB rows through dao.DB (a real commit) and then
// removes external resources. The KB must be gone and the storage object gone.
func TestDeleteDatasetCleanupAfterCommit(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ensureDatasetTestMembership(t, "tenant-1", "tenant-1", "owner")
	// DeleteDatasets normalizes ids via uuid.Parse then strips dashes, so seed
	// the KB with that exact normalized form.
	kbID := "11111111111111111111111111111111"
	insertDatasetUpdateKB(t, kbID, "tenant-1", "Dataset")
	if err := db.Exec("INSERT INTO document (id, kb_id, name, parser_id, parser_config, type, created_by, suffix, location) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)", "doc-1", kbID, "Document", "general", "{}", "pdf", "tenant-1", "pdf", "tracked").Error; err != nil {
		t.Fatal(err)
	}
	store := storage.NewMemoryStorage()
	if err := store.Put(t.Context(), kbID, "tracked", []byte("content")); err != nil {
		t.Fatal(err)
	}
	useStorage(t, store)

	eng := &countingDeleteEngine{}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	result, code, err := svc.DeleteDatasets(ctx, []string{kbID}, false)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("delete datasets: code=%v err=%v", code, err)
	}
	if result["success_count"] != 1 {
		t.Fatalf("success_count = %v, want 1", result["success_count"])
	}
	var count int64
	if e := db.Model(&entity.Knowledgebase{}).Where("id = ?", kbID).Count(&count).Error; e != nil || count != 0 {
		t.Fatalf("dataset retained after deletion: count=%d, err=%v", count, e)
	}
	if store.ObjExist(t.Context(), kbID, "tracked") {
		t.Fatal("dataset deletion retained a document object")
	}
	if eng.chunkCalls == 0 || eng.metadataCall == 0 {
		t.Fatalf("post-commit cleanup did not run engine deletes: chunkCalls=%d metadataCall=%d", eng.chunkCalls, eng.metadataCall)
	}
}

// TestCleanupDatasetExternalIdempotent pins that replaying cleanup against the
// same plan is safe: already-removed objects and buckets are skipped, no panic.
func TestCleanupDatasetExternalIdempotent(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	store := storage.NewMemoryStorage()
	if err := store.Put(t.Context(), "kb-1", "tracked", []byte("content")); err != nil {
		t.Fatal(err)
	}
	useStorage(t, store)

	svc := testDatasetUpdateService(t)
	svc.docEngine = &countingDeleteEngine{}
	plan := DatasetCleanupPlan{
		KBID:         "kb-1",
		TenantID:     "tenant-1",
		DatasetName:  "Dataset (kb-1)",
		DocLocations: []string{"tracked"},
		DocIDs:       []string{"doc-1"},
	}
	svc.CleanupDatasetExternal(t.Context(), plan)
	if store.ObjExist(t.Context(), "kb-1", "tracked") {
		t.Fatal("first cleanup retained the object")
	}
	// Replay must not fail or panic even though the object and bucket are gone.
	svc.CleanupDatasetExternal(t.Context(), plan)
	if store.BucketExists(t.Context(), "kb-1") {
		t.Fatal("replayed cleanup retained the bucket")
	}
}

// ctxAwareEngine records engine deletes only when the received context is
// still live. It makes the test detect a cleanup that inherited a canceled
// request context: a canceled ctx produces zero counted calls.
type ctxAwareEngine struct {
	countingDeleteEngine
	liveChunkCalls int
	liveMetaCalls  int
}

func (e *ctxAwareEngine) DeleteChunks(ctx context.Context, cond map[string]interface{}, index, kbID string) (int64, error) {
	if ctx.Err() == nil {
		e.liveChunkCalls++
	}
	return e.countingDeleteEngine.DeleteChunks(ctx, cond, index, kbID)
}
func (e *ctxAwareEngine) DeleteMetadata(ctx context.Context, cond map[string]interface{}, tenantID string) (int64, error) {
	if ctx.Err() == nil {
		e.liveMetaCalls++
	}
	return e.countingDeleteEngine.DeleteMetadata(ctx, cond, tenantID)
}

// TestCleanupDatasetExternalDetachesFromRequestContext pins the post-commit
// cleanup contract from review #6069764981: once the DB rows are committed, a
// client disconnect or the API write deadline cancels the request context. The
// cleanup must run to completion on a context detached from that request, or
// the objects, chunks, and metadata are orphaned with no retry path.
func TestCleanupDatasetExternalDetachesFromRequestContext(t *testing.T) {
	store := storage.NewMemoryStorage()
	if err := store.Put(t.Context(), "kb-1", "tracked", []byte("content")); err != nil {
		t.Fatal(err)
	}
	useStorage(t, store)

	eng := &ctxAwareEngine{}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	plan := DatasetCleanupPlan{
		KBID:         "kb-1",
		TenantID:     "tenant-1",
		DatasetName:  "Dataset (kb-1)",
		DocLocations: []string{"tracked"},
		DocIDs:       []string{"doc-1"},
	}

	// Simulate a request whose context was canceled after the commit (client
	// disconnect or 180 s WriteTimeout). A cleanup that derives its context
	// from this one will skip every step and orphan the external data.
	reqCtx, cancel := context.WithCancel(t.Context())
	cancel()
	svc.CleanupDatasetExternal(reqCtx, plan)

	if store.ObjExist(t.Context(), "kb-1", "tracked") {
		t.Fatal("cleanup skipped object removal because it inherited a canceled request context")
	}
	if store.BucketExists(t.Context(), "kb-1") {
		t.Fatal("cleanup skipped bucket removal because it inherited a canceled request context")
	}
	if eng.liveChunkCalls == 0 || eng.liveMetaCalls == 0 {
		t.Fatalf("cleanup skipped engine deletes on a canceled context: liveChunkCalls=%d liveMetaCalls=%d", eng.liveChunkCalls, eng.liveMetaCalls)
	}
}

// TestDeleteDatasetsWithoutDocumentsDropsInfinityTable pins the empty-dataset
// path: deleting a dataset whose last document was already removed must
// still drop its Infinity chunk table and metadata, scoped by kb_id.
func TestDeleteDatasetsWithoutDocumentsDropsInfinityTable(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ensureDatasetTestMembership(t, "tenant-1", "tenant-1", "owner")
	kbID := "11111111111111111111111111111111"
	insertDatasetUpdateKB(t, kbID, "tenant-1", "Dataset")
	useStorage(t, storage.NewMemoryStorage())

	eng := &countingDeleteEngine{engineType: "infinity"}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	ctx := withDatasetTestContext(t.Context(), "tenant-1", "tenant-1")
	if _, code, err := svc.DeleteDatasets(ctx, []string{kbID}, false); err != nil || code != common.CodeSuccess {
		t.Fatalf("delete datasets: code=%v err=%v", code, err)
	}
	if eng.dropCalls != 1 {
		t.Fatalf("chunk table drops = %d, want 1", eng.dropCalls)
	}
	if eng.chunkCalls != 0 {
		t.Fatalf("chunk row deletes = %d, want 0 for Infinity", eng.chunkCalls)
	}
	if eng.metadataCall != 1 {
		t.Fatalf("metadata deletes = %d, want 1", eng.metadataCall)
	}
}

func TestDeleteDatasetPreservesSharedMirrorsAndLocalChildren(t *testing.T) {
	for _, source := range []string{"lark/connector", "filesystem/connector"} {
		t.Run(source, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertDatasetUpdateKB(t, "kb-1", "tenant-1", "Dataset")
			insertDatasetUpdateKB(t, "kb-2", "tenant-1", "Other")
			kbID := "kb-1"
			for _, folder := range []entity.File{
				{ID: "root", ParentID: "root", TenantID: "tenant-1", UserID: "owner", CreatedBy: "owner", Name: "Root", Type: "folder"},
				{ID: "dataset", ParentID: "root", TenantID: "tenant-1", UserID: "owner", CreatedBy: "owner", Name: "Dataset", Type: "folder", SourceType: "knowledgebase", DatasetID: &kbID},
				{ID: "local-folder", ParentID: "dataset", TenantID: "tenant-1", UserID: "owner", CreatedBy: "owner", Name: "nested", Type: "folder"},
				{ID: "local-file", ParentID: "local-folder", TenantID: "tenant-1", UserID: "owner", CreatedBy: "owner", Name: "local.txt", Type: "txt"},
			} {
				if err := db.Create(&folder).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Create(&entity.Connector{ID: "connector", TenantID: "tenant-1", UserID: "owner", Source: strings.Split(source, "/")[0], Name: "Source", Config: entity.ConnectorConfig{}}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&entity.Connector2Kb{ID: "binding", ConnectorID: "connector", KbID: kbID, AutoParse: "1", ImportMode: "reference"}).Error; err != nil {
				t.Fatal(err)
			}
			fileDAO := dao.NewFileDAO()
			for _, id := range []string{"shared", "unshared"} {
				locator := "nested/" + id + ".txt"
				doc := &entity.Document{ID: id, KbID: kbID, Name: &id, SourceType: source, SourceLocator: &locator, Type: "txt", ParserID: "naive", ParserConfig: entity.JSONMap{}, CreatedBy: "owner", Suffix: "txt"}
				if err := db.Create(doc).Error; err != nil {
					t.Fatal(err)
				}
				if err := fileDAO.AddMirroredFile(t.Context(), db, doc, "dataset", "tenant-1", "owner"); err != nil {
					t.Fatal(err)
				}
			}
			var shared, unshared, local entity.File
			if err := db.Where("name = ? AND type <> ?", "shared", "folder").Take(&shared).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Where("name = ? AND type <> ?", "unshared", "folder").Take(&unshared).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Where("id = ?", "local-folder").Take(&local).Error; err != nil {
				t.Fatal(err)
			}
			if local.DatasetID != nil || shared.ParentID == local.ID || shared.ParentID != unshared.ParentID {
				t.Fatal("mirroring adopted the independent local folder")
			}
			survivorID := "survivor"
			if err := db.Create(&entity.Document{ID: survivorID, KbID: "kb-2", Type: "txt", ParserID: "naive", ParserConfig: entity.JSONMap{}, CreatedBy: "owner", Suffix: "txt", SourceType: source}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&entity.File2Document{ID: "surviving-link", FileID: &shared.ID, DocumentID: &survivorID}).Error; err != nil {
				t.Fatal(err)
			}
			kb, err := dao.NewKnowledgebaseDAO().GetByID(t.Context(), db, kbID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := testDatasetUpdateService(t).DeleteDatasetTx(t.Context(), db, kb); err != nil {
				t.Fatal(err)
			}
			for _, check := range []struct{ id, parent string }{{shared.ID, shared.ParentID}, {"local-folder", "dataset"}, {"local-file", "local-folder"}} {
				var file entity.File
				if err := db.Where("id = ?", check.id).Take(&file).Error; err != nil || file.ParentID != check.parent {
					t.Fatalf("surviving file %s: parent=%q err=%v", check.id, file.ParentID, err)
				}
			}
			var count int64
			if err := db.Model(&entity.File{}).Where("id IN ?", []string{unshared.ID}).Count(&count).Error; err != nil || count != 0 {
				t.Fatalf("deleted dataset file rows retained: count=%d err=%v", count, err)
			}
			for _, folderID := range []string{"dataset", shared.ParentID} {
				var folder entity.File
				if err := db.Where("id = ?", folderID).Take(&folder).Error; err != nil {
					t.Fatal(err)
				}
				if folder.DatasetID != nil || folder.SourceType != "" || folder.SourceIdentity != nil || folder.SourceLocator != nil {
					t.Fatalf("retained folder %s still has dataset provenance: %+v", folderID, folder)
				}
			}
			if err := db.Model(&entity.File{}).Where("dataset_id = ?", kbID).Count(&count).Error; err != nil || count != 0 {
				t.Fatalf("surviving folders still bound to deleted dataset: count=%d err=%v", count, err)
			}
			if err := db.Model(&entity.Connector{}).Where("id = ?", "connector").Count(&count).Error; err != nil || count != 1 {
				t.Fatalf("shared source connector removed: count=%d err=%v", count, err)
			}
			if err := db.Model(&entity.File2Document{}).Where("id = ?", "surviving-link").Count(&count).Error; err != nil || count != 1 {
				t.Fatalf("surviving mapping: count=%d err=%v", count, err)
			}
		})
	}
}

// useStorage installs store as the process storage backend for the test and
// restores whatever was installed before when the test ends.
func useStorage(t *testing.T, store storage.Storage) {
	t.Helper()
	factory := storage.GetStorageFactory()
	previous := factory.GetStorage()
	factory.SetStorage(store)
	t.Cleanup(func() { factory.SetStorage(previous) })
}

// setupDatasetDelete seeds the database, a dataset kbID, and its document doc-1
// at location: the fixture most dataset-delete tests start from.
func setupDatasetDelete(t *testing.T, kbID, location string) *gorm.DB {
	t.Helper()
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertDatasetUpdateKB(t, kbID, "tenant-1", "Dataset")
	if err := db.Exec("INSERT INTO document (id, kb_id, name, parser_id, parser_config, type, created_by, suffix, location) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)", "doc-1", kbID, "Document", "general", "{}", "pdf", "tenant-1", "pdf", location).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

// deleteOneDataset runs the two halves the service exposes: the transactional
// delete, then the external cleanup the caller runs after its commit.
func deleteOneDataset(t *testing.T, service *DatasetService, db *gorm.DB) {
	t.Helper()
	kb, err := dao.NewKnowledgebaseDAO().GetByID(t.Context(), db, "kb-1")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := service.DeleteDatasetTx(t.Context(), db, kb)
	if err != nil {
		t.Fatalf("delete dataset: %v", err)
	}
	service.CleanupDatasetExternal(t.Context(), plan)
}

// seedDeleteObjects puts the given objects under kb-1 in store and makes store
// the process storage backend for the test.
func seedDeleteObjects(t *testing.T, store storage.Storage, objects ...string) {
	t.Helper()
	for _, object := range objects {
		if err := store.Put(t.Context(), "kb-1", object, []byte("content")); err != nil {
			t.Fatal(err)
		}
	}
	useStorage(t, store)
}

// sharedBucketStorage refuses RemoveBucket the way OSS behaves with OSS_BUCKET
// set: the physical bucket holds other datasets' objects, so removing one
// logical bucket is refused rather than performed.
type sharedBucketStorage struct {
	storage.Storage
}

func (sharedBucketStorage) RemoveBucket(context.Context, string) error {
	return storage.ErrSharedBucketRemoval
}

// chunkImageEngine serves the rows the dataset cleanup walks while the engine
// deletes stay inert through fakeChatDocEngine. It has no Walk, so the cleanup
// takes the offset fallback through Search; walkingChunkImageEngine adds the
// cursor path an engine with RowWalker offers.
type chunkImageEngine struct {
	fakeChatDocEngine
	rows     []map[string]any
	err      error
	requests []*enginetypes.SearchRequest
	searches int
}

func (e *chunkImageEngine) Search(_ context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	e.searches++
	e.requests = append(e.requests, req)
	if e.err != nil {
		return nil, e.err
	}
	start := min(req.Offset, len(e.rows))
	end := min(start+req.Limit, len(e.rows))
	return &enginetypes.SearchResult{Chunks: e.rows[start:end], Total: int64(len(e.rows))}, nil
}

// walkingChunkImageEngine hands the rows over through Walk, the cursor path.
type walkingChunkImageEngine struct {
	chunkImageEngine
	walks int
}

func (e *walkingChunkImageEngine) Walk(_ context.Context, req *enginetypes.SearchRequest, visit func(page []map[string]any) error) error {
	e.walks++
	e.requests = append(e.requests, req)
	if e.err != nil {
		return e.err
	}
	pageSize := req.Limit
	if pageSize <= 0 {
		pageSize = len(e.rows)
	}
	for start := 0; start < len(e.rows) && pageSize > 0; start += pageSize {
		if err := visit(e.rows[start:min(start+pageSize, len(e.rows))]); err != nil {
			return err
		}
	}
	return nil
}

// TestDatasetCleanupRemovesChunkImagesFromASharedBucket covers what a kept
// bucket would otherwise hold forever: the dataset's own objects go, the bucket
// stays for the datasets that share it, and the chunk images go with the
// dataset. An engine offering the cursor walk serves the rows through Walk.
func TestDatasetCleanupRemovesChunkImagesFromASharedBucket(t *testing.T) {
	db := setupDatasetDelete(t, "kb-1", "tracked")
	store := sharedBucketStorage{Storage: storage.NewMemoryStorage()}
	seedDeleteObjects(t, store, "tracked", "chunk-9", "chunk-list", "chunk-product")

	eng := &walkingChunkImageEngine{chunkImageEngine: chunkImageEngine{rows: []map[string]any{
		{"id": "chunk-9", "img_id": "kb-1-chunk-9"},
		// A list-shaped engine field still names the image.
		{"id": "chunk-list", "img_id": []any{"kb-1-chunk-list"}},
		// A compiled product keeps its picture with the product.
		{"id": "chunk-product", "img_id": "kb-1-chunk-product", "compile_kwd": "product"},
	}}}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	deleteOneDataset(t, svc, db)

	if eng.walks != 1 || eng.searches != 0 {
		t.Fatalf("chunk image lookup walks=%d searches=%d, want one cursor walk", eng.walks, eng.searches)
	}
	req := eng.requests[0]
	if !req.IncludeUnavailable {
		t.Fatal("chunk image walk hid disabled chunks, whose images would stay behind")
	}
	if docs, ok := req.Filter["doc_id"].([]string); !ok || len(docs) != 1 || docs[0] != "doc-1" {
		t.Fatalf("chunk image walk filter = %v, want the deleted document", req.Filter["doc_id"])
	}
	for _, gone := range []string{"tracked", "chunk-9", "chunk-list"} {
		if store.ObjExist(t.Context(), "kb-1", gone) {
			t.Fatalf("dataset cleanup retained %s in the shared bucket", gone)
		}
	}
	if !store.ObjExist(t.Context(), "kb-1", "chunk-product") {
		t.Fatal("dataset cleanup removed a compiled product's image")
	}
	if !store.BucketExists(t.Context(), "kb-1") {
		t.Fatal("dataset cleanup removed the bucket every dataset shares")
	}
}

// TestDatasetCleanupWalksChunkImagesPastTheResultWindow pins the walk on an
// engine without a cursor: the offset fallback advances by the rows returned,
// so a document with more chunks than the engine's result window is still read
// to the end and its last image is removed.
func TestDatasetCleanupWalksChunkImagesPastTheResultWindow(t *testing.T) {
	db := setupDatasetDelete(t, "kb-1", "tracked")
	store := sharedBucketStorage{Storage: storage.NewMemoryStorage()}
	seedDeleteObjects(t, store, "tracked", "chunk-last")

	rows := make([]map[string]any, common.MAX_RESULT_WINDOW+50)
	for i := range rows {
		rows[i] = map[string]any{"id": "chunk"}
	}
	rows[len(rows)-1]["img_id"] = "kb-1-chunk-last"

	eng := &chunkImageEngine{rows: rows}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	deleteOneDataset(t, svc, db)

	if store.ObjExist(t.Context(), "kb-1", "chunk-last") {
		t.Fatal("chunk image past the result window stayed in the shared bucket")
	}
	if wantPages := (len(rows) + chunkImageBatchSize - 1) / chunkImageBatchSize; len(eng.requests) != wantPages {
		t.Fatalf("chunk walk read %d pages, want %d for %d rows", len(eng.requests), wantPages, len(rows))
	}
	if !store.BucketExists(t.Context(), "kb-1") {
		t.Fatal("dataset cleanup removed the bucket every dataset shares")
	}
}

// TestDatasetCleanupLeavesImagesItCouldNotName pins the fallback: when the chunk
// index cannot be read, nothing is guessed and the cleanup still finishes.
func TestDatasetCleanupLeavesImagesItCouldNotName(t *testing.T) {
	db := setupDatasetDelete(t, "kb-1", "tracked")
	store := sharedBucketStorage{Storage: storage.NewMemoryStorage()}
	seedDeleteObjects(t, store, "tracked", "chunk-9")

	svc := testDatasetUpdateService(t)
	svc.docEngine = &chunkImageEngine{err: errors.New("chunk index unavailable")}
	deleteOneDataset(t, svc, db)

	if store.ObjExist(t.Context(), "kb-1", "tracked") {
		t.Fatal("document object survived the cleanup")
	}
	if !store.ObjExist(t.Context(), "kb-1", "chunk-9") {
		t.Fatal("cleanup deleted an image it could not name")
	}
}

// TestDatasetCleanupSkipsTheChunkWalkWhenTheBucketGoes pins that only a shared
// bucket pays for a walk: an ordinary bucket takes its images with it, so the
// chunk index is never scanned.
func TestDatasetCleanupSkipsTheChunkWalkWhenTheBucketGoes(t *testing.T) {
	db := setupDatasetDelete(t, "kb-1", "tracked")
	store := storage.NewMemoryStorage()
	seedDeleteObjects(t, store, "tracked", "chunk-9")

	eng := &chunkImageEngine{rows: []map[string]any{{"id": "chunk-9", "img_id": "kb-1-chunk-9"}}}
	svc := testDatasetUpdateService(t)
	svc.docEngine = eng
	deleteOneDataset(t, svc, db)

	if len(eng.requests) != 0 {
		t.Fatalf("cleanup walked the chunk index for an ordinary bucket: %d requests", len(eng.requests))
	}
	if store.BucketExists(t.Context(), "kb-1") {
		t.Fatal("dataset cleanup retained the ordinary bucket")
	}
}
