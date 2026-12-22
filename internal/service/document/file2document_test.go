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

package document

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service"
)

func setupFile2DocumentTestEnv(t *testing.T) (*File2DocumentService, context.Context, string, string, string) {
	t.Helper()

	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	userID := "user-f2d-1"
	tenantID := userID

	if err := db.Create(&entity.Tenant{
		ID:   tenantID,
		Name: sptr("f2d-tenant"),
	}).Error; err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	ensureTestTenantOwner(t, userID, tenantID)

	kb := createFile2DocumentTestKB(t, userID, tenantID, "kb-f2d-1")
	file := createFile2DocumentTestFile(t, userID, tenantID, "file-f2d-1", "report.pdf")

	svc := &File2DocumentService{
		fileDAO:          dao.NewFileDAO(),
		file2DocumentDAO: dao.NewFile2DocumentDAO(),
		kbDAO:            dao.NewKnowledgebaseDAO(),
		userTenantDAO:    dao.NewUserTenantDAO(),
		documentSvc:      testDocumentService(t),
		documentDAO:      dao.NewDocumentDAO(),
	}

	ctx := permission.WithIdentity(t.Context(), userID, tenantID)
	return svc, ctx, userID, file.ID, kb.ID
}

func createFile2DocumentTestKB(t *testing.T, userID, tenantID, id string) *entity.Knowledgebase {
	t.Helper()
	kb := &entity.Knowledgebase{
		ID:         id,
		TenantID:   tenantID,
		Name:       id,
		CreatedBy:  userID,
		EmbdID:     "BAAI/bge-large-zh-v1.5@BAAI",
		Permission: string(entity.TenantPermissionMe),
		ParserID:   "naive",
		Status:     sptr(string(entity.StatusValid)),
	}
	if err := dao.DB.Create(kb).Error; err != nil {
		t.Fatalf("create kb %s: %v", id, err)
	}
	return kb
}

func createFile2DocumentTestFile(t *testing.T, userID, tenantID, id, name string) *entity.File {
	t.Helper()
	loc := "bucket/" + name
	file := &entity.File{
		ID:        id,
		ParentID:  "root-" + tenantID,
		TenantID:  tenantID,
		UserID:    userID,
		CreatedBy: userID,
		Name:      name,
		Location:  &loc,
		Size:      1024,
		Type:      "pdf",
	}
	if err := dao.DB.Create(file).Error; err != nil {
		t.Fatalf("create file %s: %v", id, err)
	}
	return file
}

func TestLinkToDatasets_SliceIsolation(t *testing.T) {
	svc, ctx, _, fileID, kbID := setupFile2DocumentTestEnv(t)

	var wg sync.WaitGroup
	wg.Add(1)
	mutated := make(chan struct{})

	var receivedKBIDs []string
	svc.convertFilesFn = func(ctx context.Context, fileIDs, kbIDs []string, mode string) error {
		defer wg.Done()
		<-mutated
		receivedKBIDs = append([]string(nil), kbIDs...)
		return nil
	}

	req := &LinkToDatasetsRequest{
		FileIDs: []string{fileID},
		KbIDs:   []string{kbID},
	}
	if err := svc.LinkToDatasets(ctx, req, "add"); err != nil {
		t.Fatalf("LinkToDatasets failed: %v", err)
	}

	// Mutate caller's slice before releasing the background worker.
	req.KbIDs[0] = "mutated-kb-id"
	close(mutated)

	wg.Wait()

	if len(receivedKBIDs) != 1 || receivedKBIDs[0] != kbID {
		t.Fatalf("expected worker to receive [%s], got %v", kbID, receivedKBIDs)
	}
}

func TestRunConversion_PanicRecovery(t *testing.T) {
	svc := NewFile2DocumentService()
	svc.convertFilesFn = func(ctx context.Context, fileIDs, kbIDs []string, mode string) error {
		panic("boom")
	}

	// Must not panic.
	svc.runConversion(t.Context(), []string{"f1"}, []string{"kb1"}, "add")
}

func TestRunConversion_ContextDetachedWithTimeout(t *testing.T) {
	svc := NewFile2DocumentService()

	callerCtx, cancel := context.WithCancel(permission.WithIdentity(t.Context(), "user-ctx", "tenant-ctx"))
	cancel()

	var (
		gotErr      error
		gotUserID   string
		hasDeadline bool
		remaining   time.Duration
	)
	svc.convertFilesFn = func(ctx context.Context, fileIDs, kbIDs []string, mode string) error {
		gotErr = ctx.Err()
		gotUserID = permission.UserIDFromContext(ctx)
		if dl, ok := ctx.Deadline(); ok {
			hasDeadline = true
			remaining = time.Until(dl)
		}
		return nil
	}

	svc.runConversion(callerCtx, []string{"f1"}, []string{"kb1"}, "add")

	if gotErr != nil {
		t.Fatalf("expected detached context to ignore caller cancel, got err: %v", gotErr)
	}
	if gotUserID != "user-ctx" {
		t.Fatalf("expected userID %q to propagate, got %q", "user-ctx", gotUserID)
	}
	if !hasDeadline {
		t.Fatal("expected detached context to have a deadline")
	}
	if remaining <= 0 || remaining > convertTimeout {
		t.Fatalf("expected deadline within (0, %v], got %v", convertTimeout, remaining)
	}
}

func TestConvertFiles_RollbackOnMappingCreateFailure(t *testing.T) {
	svc, ctx, _, fileID, kbID := setupFile2DocumentTestEnv(t)

	callbackName := "test:fail_f2d_create"
	if err := dao.DB.Callback().Create().Before("gorm:create").Register(callbackName, func(db *gorm.DB) {
		if db.Statement.Table == "file2document" {
			_ = db.AddError(errors.New("simulated mapping insert failure"))
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() { _ = dao.DB.Callback().Create().Remove(callbackName) })

	err := svc.convertFiles(ctx, []string{fileID}, []string{kbID}, "add")
	if err == nil || !strings.Contains(err.Error(), "simulated mapping insert failure") {
		t.Fatalf("expected mapping insert failure, got: %v", err)
	}

	_ = dao.DB.Callback().Create().Remove(callbackName)

	var docCount int64
	if err := dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kbID).Count(&docCount).Error; err != nil {
		t.Fatalf("count docs: %v", err)
	}
	if docCount != 0 {
		t.Fatalf("expected 0 documents after rollback, got %d", docCount)
	}

	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", kbID).First(&kb).Error; err != nil {
		t.Fatalf("get kb: %v", err)
	}
	if kb.DocNum != 0 {
		t.Fatalf("expected kb.doc_num == 0 after rollback, got %d", kb.DocNum)
	}
}

func TestConvertFiles_GetByFileIDFailurePreventsDuplicates(t *testing.T) {
	svc, ctx, _, fileID, kbID := setupFile2DocumentTestEnv(t)

	if err := svc.convertFiles(ctx, []string{fileID}, []string{kbID}, "add"); err != nil {
		t.Fatalf("initial convertFiles failed: %v", err)
	}

	callbackName := "test:fail_f2d_query"
	if err := dao.DB.Callback().Query().Before("gorm:query").Register(callbackName, func(db *gorm.DB) {
		if db.Statement.Table == "file2document" {
			_ = db.AddError(errors.New("simulated f2d query error"))
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() { _ = dao.DB.Callback().Query().Remove(callbackName) })

	err := svc.convertFiles(ctx, []string{fileID}, []string{kbID}, "add")
	if err == nil || !strings.Contains(err.Error(), "get mappings") {
		t.Fatalf("expected get mappings error, got: %v", err)
	}

	_ = dao.DB.Callback().Query().Remove(callbackName)

	var count int64
	if err := dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kbID).Count(&count).Error; err != nil {
		t.Fatalf("count documents: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 document (no duplicate), got %d", count)
	}
}

func TestConvertFiles_DocumentGetByIDFailurePreventsDuplicates(t *testing.T) {
	svc, ctx, _, fileID, kbID := setupFile2DocumentTestEnv(t)

	if err := svc.convertFiles(ctx, []string{fileID}, []string{kbID}, "add"); err != nil {
		t.Fatalf("initial convertFiles failed: %v", err)
	}

	callbackName := "test:fail_doc_query"
	if err := dao.DB.Callback().Query().Before("gorm:query").Register(callbackName, func(db *gorm.DB) {
		if db.Statement.Table == "document" {
			_ = db.AddError(errors.New("simulated document query error"))
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() { _ = dao.DB.Callback().Query().Remove(callbackName) })

	err := svc.convertFiles(ctx, []string{fileID}, []string{kbID}, "add")
	if err == nil || !strings.Contains(err.Error(), "get doc") {
		t.Fatalf("expected get doc error, got: %v", err)
	}

	_ = dao.DB.Callback().Query().Remove(callbackName)

	var count int64
	if err := dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kbID).Count(&count).Error; err != nil {
		t.Fatalf("count documents: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 document (no duplicate), got %d", count)
	}
}

func TestConvertFiles_DanglingMappingCleanedUp(t *testing.T) {
	svc, ctx, _, fileID, kbID := setupFile2DocumentTestEnv(t)

	danglingDocID := "dangling-doc-id"
	danglingMapping := &entity.File2Document{
		ID:         common.GenerateUUID(),
		FileID:     &fileID,
		DocumentID: &danglingDocID,
	}
	if err := dao.DB.Create(danglingMapping).Error; err != nil {
		t.Fatalf("create dangling mapping: %v", err)
	}

	if err := svc.convertFiles(ctx, []string{fileID}, []string{kbID}, "add"); err != nil {
		t.Fatalf("convertFiles failed: %v", err)
	}

	var dangling entity.File2Document
	err := dao.DB.Where("id = ?", danglingMapping.ID).First(&dangling).Error
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("expected dangling mapping to be deleted, got err: %v", err)
	}

	var count int64
	if err := dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kbID).Count(&count).Error; err != nil {
		t.Fatalf("count documents: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 document created, got %d", count)
	}
}

func TestConvertFiles_ReplaceModeFailures(t *testing.T) {
	tests := []struct {
		name        string
		failTable   string
		wantErr     string
		wantOldDocs int64
		wantNewDocs int64
	}{
		// New links commit before obsolete links are removed, so a failure
		// removing the old document still leaves the requested new link in place.
		{name: "document removal fails", failTable: "document", wantErr: "remove doc", wantOldDocs: 1, wantNewDocs: 1},
		{name: "mapping delete fails", failTable: "file2document", wantErr: "delete mapping", wantOldDocs: 0, wantNewDocs: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, ctx, userID, fileID, kb1ID := setupFile2DocumentTestEnv(t)
			kb2 := createFile2DocumentTestKB(t, userID, userID, "kb-f2d-2")

			if err := svc.convertFiles(ctx, []string{fileID}, []string{kb1ID}, "add"); err != nil {
				t.Fatalf("convertFiles add failed: %v", err)
			}

			callbackName := "test:fail_delete"
			if err := dao.DB.Callback().Delete().Before("gorm:delete").Register(callbackName, func(db *gorm.DB) {
				if db.Statement.Table == tt.failTable {
					_ = db.AddError(errors.New("simulated delete error"))
				}
			}); err != nil {
				t.Fatalf("register callback: %v", err)
			}
			t.Cleanup(func() { _ = dao.DB.Callback().Delete().Remove(callbackName) })

			err := svc.convertFiles(ctx, []string{fileID}, []string{kb2.ID}, "replace")
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected %q error, got: %v", tt.wantErr, err)
			}

			_ = dao.DB.Callback().Delete().Remove(callbackName)

			var oldDocs, newDocs int64
			dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kb1ID).Count(&oldDocs)
			dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kb2.ID).Count(&newDocs)
			if oldDocs != tt.wantOldDocs || newDocs != tt.wantNewDocs {
				t.Fatalf("expected %d old and %d new docs, got %d and %d", tt.wantOldDocs, tt.wantNewDocs, oldDocs, newDocs)
			}
		})
	}
}

func TestConvertFiles_FileIsolationOnError(t *testing.T) {
	svc, ctx, _, goodFileID, kbID := setupFile2DocumentTestEnv(t)

	err := svc.convertFiles(ctx, []string{"missing-file-id", goodFileID}, []string{kbID}, "add")
	if err == nil || !strings.Contains(err.Error(), "get file missing-file-id") {
		t.Fatalf("expected missing file error, got: %v", err)
	}

	var count int64
	if err := dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kbID).Count(&count).Error; err != nil {
		t.Fatalf("count documents: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected good file to still be linked (1 doc), got %d", count)
	}
}

func TestConvertFiles_CancelledContextStopsEarly(t *testing.T) {
	svc, ctx, _, fileID, kbID := setupFile2DocumentTestEnv(t)

	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()

	err := svc.convertFiles(cancelledCtx, []string{fileID}, []string{kbID}, "add")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got: %v", err)
	}

	var count int64
	if err := dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kbID).Count(&count).Error; err != nil {
		t.Fatalf("count documents: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected 0 documents on cancelled context, got %d", count)
	}
}

func TestConvertFiles_ReplacePreservesOldLinksOnPrepareFailure(t *testing.T) {
	svc, ctx, _, fileID, kb1ID := setupFile2DocumentTestEnv(t)

	if err := svc.convertFiles(ctx, []string{fileID}, []string{kb1ID}, "add"); err != nil {
		t.Fatalf("initial add failed: %v", err)
	}

	err := svc.convertFiles(ctx, []string{fileID}, []string{"non-existent-kb"}, "replace")
	if err == nil || !strings.Contains(err.Error(), "get kb non-existent-kb") {
		t.Fatalf("expected get kb error, got: %v", err)
	}

	var oldDocs int64
	if err := dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kb1ID).Count(&oldDocs).Error; err != nil {
		t.Fatalf("count old docs: %v", err)
	}
	if oldDocs != 1 {
		t.Fatalf("expected existing link in kb1 to remain intact (1 doc), got %d", oldDocs)
	}
}

func TestConvertFiles_ReplacePreservesOldLinksOnInsertTxFailure(t *testing.T) {
	svc, ctx, userID, fileID, kb1ID := setupFile2DocumentTestEnv(t)
	kb2 := createFile2DocumentTestKB(t, userID, userID, "kb-f2d-2")

	if err := svc.convertFiles(ctx, []string{fileID}, []string{kb1ID}, "add"); err != nil {
		t.Fatalf("initial add failed: %v", err)
	}

	callbackName := "test:fail_replace_insert_f2d"
	if err := dao.DB.Callback().Create().Before("gorm:create").Register(callbackName, func(db *gorm.DB) {
		if db.Statement.Table == "file2document" {
			_ = db.AddError(errors.New("simulated insert tx failure"))
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() { _ = dao.DB.Callback().Create().Remove(callbackName) })

	err := svc.convertFiles(ctx, []string{fileID}, []string{kb2.ID}, "replace")
	if err == nil || !strings.Contains(err.Error(), "simulated insert tx failure") {
		t.Fatalf("expected insert tx failure, got: %v", err)
	}

	_ = dao.DB.Callback().Create().Remove(callbackName)

	var oldDocs, newDocs int64
	dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kb1ID).Count(&oldDocs)
	dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kb2.ID).Count(&newDocs)
	if oldDocs != 1 || newDocs != 0 {
		t.Fatalf("expected existing links intact (1 old, 0 new), got %d old and %d new", oldDocs, newDocs)
	}
}

func TestConvertFiles_ReplaceCommitsNewLinksBeforeRemovingOld(t *testing.T) {
	svc, ctx, userID, fileID, kb1ID := setupFile2DocumentTestEnv(t)
	kb2 := createFile2DocumentTestKB(t, userID, userID, "kb-f2d-2")

	if err := svc.convertFiles(ctx, []string{fileID}, []string{kb1ID}, "add"); err != nil {
		t.Fatalf("initial add failed: %v", err)
	}

	var (
		mu     sync.Mutex
		events []string
	)
	createCB := "test:observe_create_order"
	deleteCB := "test:observe_delete_order"
	if err := dao.DB.Callback().Create().After("gorm:create").Register(createCB, func(db *gorm.DB) {
		if db.Statement.Table == "document" || db.Statement.Table == "file2document" {
			mu.Lock()
			events = append(events, "create:"+db.Statement.Table)
			mu.Unlock()
		}
	}); err != nil {
		t.Fatalf("register create callback: %v", err)
	}
	t.Cleanup(func() { _ = dao.DB.Callback().Create().Remove(createCB) })

	if err := dao.DB.Callback().Delete().Before("gorm:delete").Register(deleteCB, func(db *gorm.DB) {
		if db.Statement.Table == "document" || db.Statement.Table == "file2document" {
			mu.Lock()
			events = append(events, "delete:"+db.Statement.Table)
			mu.Unlock()
		}
	}); err != nil {
		t.Fatalf("register delete callback: %v", err)
	}
	t.Cleanup(func() { _ = dao.DB.Callback().Delete().Remove(deleteCB) })

	if err := svc.convertFiles(ctx, []string{fileID}, []string{kb2.ID}, "replace"); err != nil {
		t.Fatalf("replace failed: %v", err)
	}

	_ = dao.DB.Callback().Create().Remove(createCB)
	_ = dao.DB.Callback().Delete().Remove(deleteCB)

	wantOrder := []string{"create:document", "create:file2document", "delete:document", "delete:file2document"}
	if len(events) != len(wantOrder) {
		t.Fatalf("events = %v, want %v", events, wantOrder)
	}
	for i := range wantOrder {
		if events[i] != wantOrder[i] {
			t.Fatalf("events = %v, want %v", events, wantOrder)
		}
	}

	var oldDocs, newDocs int64
	dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kb1ID).Count(&oldDocs)
	dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kb2.ID).Count(&newDocs)
	if oldDocs != 0 || newDocs != 1 {
		t.Fatalf("expected 0 old and 1 new docs, got %d old and %d new", oldDocs, newDocs)
	}
}

func TestConvertFiles_ReplaceUnlinkAll(t *testing.T) {
	svc, ctx, _, fileID, kb1ID := setupFile2DocumentTestEnv(t)

	if err := svc.convertFiles(ctx, []string{fileID}, []string{kb1ID}, "add"); err != nil {
		t.Fatalf("initial add failed: %v", err)
	}

	if err := svc.convertFiles(ctx, []string{fileID}, []string{}, "replace"); err != nil {
		t.Fatalf("unlink-all replace failed: %v", err)
	}

	var docCount, mappingCount int64
	dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kb1ID).Count(&docCount)
	dao.DB.Model(&entity.File2Document{}).Where("file_id = ?", fileID).Count(&mappingCount)
	if docCount != 0 || mappingCount != 0 {
		t.Fatalf("expected 0 docs and 0 mappings after unlink-all, got %d docs and %d mappings", docCount, mappingCount)
	}
}

type metadataDeadlineDocEngine struct {
	keepFileCleanupDocEngine
	metaHasDeadline bool
	metaRemaining   time.Duration
}

func (e *metadataDeadlineDocEngine) DeleteMetadata(ctx context.Context, condition map[string]interface{}, tenantID string) (int64, error) {
	if dl, ok := ctx.Deadline(); ok {
		e.metaHasDeadline = true
		e.metaRemaining = time.Until(dl)
	}
	return e.keepFileCleanupDocEngine.DeleteMetadata(ctx, condition, tenantID)
}

func TestDeleteDocEngineData_BoundsMetadataDeleteTimeout(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)

	engine := &metadataDeadlineDocEngine{}
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	removal := preparedRemoval{
		doc: &entity.Document{ID: "doc-1", KbID: "kb-1"},
		kb:  &entity.Knowledgebase{ID: "kb-1", TenantID: "tenant-1"},
	}
	if err := svc.deleteDocEngineData(context.Background(), removal); err != nil {
		t.Fatalf("deleteDocEngineData failed: %v", err)
	}
	if engine.deleteMetadataCalls != 1 {
		t.Fatalf("expected 1 DeleteMetadata call, got %d", engine.deleteMetadataCalls)
	}
	if !engine.metaHasDeadline {
		t.Fatal("expected DeleteMetadata context to carry a deadline")
	}
	if engine.metaRemaining <= 0 || engine.metaRemaining > cleanupBatchTimeout {
		t.Fatalf("expected metadata deadline within (0, %v], got %v", cleanupBatchTimeout, engine.metaRemaining)
	}
}

func TestConvertFiles_ConcurrentReplaceSerialized(t *testing.T) {
	svc, ctx, userID, fileID, kb1ID := setupFile2DocumentTestEnv(t)
	kb2 := createFile2DocumentTestKB(t, userID, userID, "kb-f2d-2")

	// Start with file linked to kb1 (A).
	if err := svc.convertFiles(ctx, []string{fileID}, []string{kb1ID}, "add"); err != nil {
		t.Fatalf("initial add failed: %v", err)
	}

	// Pause Worker 1 (A -> B) right after it commits B and just before it deletes A.
	reachedRemove := make(chan struct{})
	releaseWorker1 := make(chan struct{})
	var pauseOnce sync.Once

	cbName := "test:pause_worker1_before_remove"
	if err := dao.DB.Callback().Delete().Before("gorm:delete").Register(cbName, func(db *gorm.DB) {
		if db.Statement.Table == "document" {
			pauseOnce.Do(func() {
				close(reachedRemove)
				<-releaseWorker1
			})
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() { _ = dao.DB.Callback().Delete().Remove(cbName) })

	worker1Err := make(chan error, 1)
	go func() {
		worker1Err <- svc.convertFiles(ctx, []string{fileID}, []string{kb2.ID}, "replace")
	}()

	<-reachedRemove

	// Launch Worker 2 (B -> A) while Worker 1 is paused between commit and remove.
	// Without per-file serialization, Worker 2 would see both A and B, remove B,
	// and then Worker 1 would resume and remove A, leaving 0 links.
	worker2Err := make(chan error, 1)
	go func() {
		worker2Err <- svc.convertFiles(ctx, []string{fileID}, []string{kb1ID}, "replace")
	}()

	select {
	case err := <-worker2Err:
		close(releaseWorker1)
		t.Fatalf("worker 2 completed before worker 1 released file lock (err=%v)", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(releaseWorker1)

	if err := <-worker1Err; err != nil {
		t.Fatalf("worker 1 failed: %v", err)
	}
	if err := <-worker2Err; err != nil {
		t.Fatalf("worker 2 failed: %v", err)
	}

	_ = dao.DB.Callback().Delete().Remove(cbName)

	var kb1Docs, kb2Docs, mappingCount int64
	dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kb1ID).Count(&kb1Docs)
	dao.DB.Model(&entity.Document{}).Where("kb_id = ?", kb2.ID).Count(&kb2Docs)
	dao.DB.Model(&entity.File2Document{}).Where("file_id = ?", fileID).Count(&mappingCount)
	if kb1Docs != 1 || kb2Docs != 0 || mappingCount != 1 {
		t.Fatalf("expected kb1=1, kb2=0, mappings=1 after serialized A->B then B->A, got kb1=%d, kb2=%d, mappings=%d",
			kb1Docs, kb2Docs, mappingCount)
	}
}

func TestLockFiles_ContextCancelCleansUp(t *testing.T) {
	unlock, err := lockFiles(t.Context(), []string{"lock-file-1"})
	if err != nil {
		t.Fatalf("first lockFiles failed: %v", err)
	}

	waitCtx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()

	if _, err := lockFiles(waitCtx, []string{"lock-file-2", "lock-file-1"}); !errors.Is(err, context.DeadlineExceeded) {
		unlock()
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}

	unlock()

	fileConvertLocks.Lock()
	_, exists1 := fileConvertLocks.locks["lock-file-1"]
	_, exists2 := fileConvertLocks.locks["lock-file-2"]
	fileConvertLocks.Unlock()
	if exists1 || exists2 {
		t.Fatalf("expected lock map entries to be cleaned up, got exists1=%v exists2=%v", exists1, exists2)
	}
}
