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
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/storage"
	syncerconnector "ragflow/internal/syncer/connector"

	"gorm.io/gorm"
)

type syncMetadataFaultEngine struct {
	fakeChatDocEngine
	err      error
	onUpdate func() error
}

func (e *syncMetadataFaultEngine) UpdateMetadata(context.Context, string, string, map[string]interface{}, string) error {
	if e.onUpdate != nil {
		return e.onUpdate()
	}
	return e.err
}

func setupSyncDocumentTest(t *testing.T, existing bool) (*DocumentService, *gorm.DB, *fakeUploadStorage, service.DocumentUpsertInput) {
	t.Helper()
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-sync", "tenant-1", 0, 0, 0)
	kb, err := dao.NewKnowledgebaseDAO().GetByID(t.Context(), db, "kb-sync")
	if err != nil {
		t.Fatal(err)
	}
	store := newFakeUploadStorage()
	factory := storage.GetStorageFactory()
	original := factory.GetStorage()
	factory.SetStorage(store)
	t.Cleanup(func() { factory.SetStorage(original) })
	svc := testDocumentService(t)
	input := service.DocumentUpsertInput{
		TaskContext: service.SyncTaskContext{Knowledgebase: *kb, Connector: entity.Connector{UserID: "user-1", TenantID: "tenant-1"}},
		SourceType:  "github_connector-1",
		DocumentID:  "doc-sync",
		SourceDocument: syncerconnector.SourceDocument{
			SourceID: "source-1", SemanticIdentifier: "source", Extension: ".txt",
			Fingerprint: "new-hash", Blob: []byte("new content"),
		},
	}
	if existing {
		old := input
		old.SourceDocument.Fingerprint = "old-hash"
		old.SourceDocument.Blob = []byte("old content")
		if _, err := svc.Upsert(t.Context(), old); err != nil {
			t.Fatalf("seed existing document: %v", err)
		}
	}
	return svc, db, store, input
}

func assertSyncDocumentState(t *testing.T, db *gorm.DB, store *fakeUploadStorage, input service.DocumentUpsertInput, hash string) *entity.Document {
	t.Helper()
	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, input.DocumentID)
	if err != nil {
		t.Fatal(err)
	}
	if doc.ContentHash == nil || *doc.ContentHash != hash {
		t.Fatalf("fingerprint = %v, want %q", doc.ContentHash, hash)
	}
	if doc.Location == nil {
		t.Fatal("document has no storage location")
	}
	blob, err := store.Get(t.Context(), doc.KbID, *doc.Location)
	if err != nil || string(blob) != string(input.SourceDocument.Blob) {
		t.Fatalf("published blob = %q, err = %v", blob, err)
	}
	return doc
}

func assertSyncUpsertAdded(t *testing.T, svc *DocumentService, db *gorm.DB, store *fakeUploadStorage, input service.DocumentUpsertInput) *entity.Document {
	t.Helper()
	result, err := svc.Upsert(t.Context(), input)
	if err != nil || result.Action != service.DocumentActionAdded {
		t.Fatalf("Upsert = %+v, err = %v, want added document", result, err)
	}
	return assertSyncDocumentState(t, db, store, input, input.SourceDocument.Fingerprint)
}

func TestSyncDocumentUpsertTSV(t *testing.T) {
	svc, db, store, input := setupSyncDocumentTest(t, false)
	input.SourceType = "webdav_connector-1"
	input.SourceDocument.SemanticIdentifier = "places.TSV"
	input.SourceDocument.Extension = ".tsv"
	input.SourceDocument.Blob = []byte("city\tlandmark\nParis, France\tLouvre\n")

	doc := assertSyncUpsertAdded(t, svc, db, store, input)
	if doc.Type != "doc" {
		t.Errorf("persisted document type = %q, want doc", doc.Type)
	}
}

func TestSyncDocumentUpsertUTF8Filename(t *testing.T) {
	tests := []struct {
		name      string
		title     string
		extension string
		want      string
	}{
		{
			name:      "cyrillic_page_hierarchy",
			title:     "Wiki / Parent / " + strings.Repeat("П", 150),
			extension: ".txt",
			want:      "Wiki _ Parent _ " + strings.Repeat("П", 117) + ".txt",
		},
		{
			name:      "chinese_inside_rune",
			title:     strings.Repeat("文", 100),
			extension: ".txt",
			want:      strings.Repeat("文", 83) + ".txt",
		},
		{
			name:      "emoji_with_existing_extension",
			title:     strings.Repeat("📄", 80) + ".TXT",
			extension: ".txt",
			want:      strings.Repeat("📄", 62) + ".TXT",
		},
		{
			name:      "cut_at_rune_boundary",
			title:     "AB" + strings.Repeat("文", 84),
			extension: ".txt",
			want:      "AB" + strings.Repeat("文", 83) + ".txt",
		},
		{
			name:      "already_at_byte_limit",
			title:     "AB" + strings.Repeat("文", 83) + ".txt",
			extension: ".txt",
			want:      "AB" + strings.Repeat("文", 83) + ".txt",
		},
		{
			name:      "ascii_over_byte_limit",
			title:     strings.Repeat("a", 260),
			extension: ".md",
			want:      strings.Repeat("a", 252) + ".md",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, db, store, input := setupSyncDocumentTest(t, false)
			input.SourceDocument.SemanticIdentifier = tt.title
			input.SourceDocument.Extension = tt.extension
			doc := assertSyncUpsertAdded(t, svc, db, store, input)
			if doc.Name == nil {
				t.Fatal("persisted document has no name")
			}
			got := *doc.Name
			if !utf8.ValidString(got) {
				t.Fatalf("persisted document name is invalid UTF-8 (last bytes %q)", got[max(0, len(got)-8):])
			}
			if len(got) > 255 {
				t.Fatalf("persisted document name is %d bytes, want at most 255", len(got))
			}
			if got != tt.want {
				t.Fatalf("persisted document name = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSyncDocumentDownstreamFailurePreservesPublishedBlobAndRetries(t *testing.T) {
	for _, existing := range []bool{false, true} {
		for _, fault := range []string{"metadata", "fingerprint", "file-manager"} {
			if !existing && fault == "file-manager" {
				continue // Insert link failures roll the document back; covered separately.
			}
			name := "insert/" + fault
			if existing {
				name = "update/" + fault
			}
			t.Run(name, func(t *testing.T) {
				svc, db, store, input := setupSyncDocumentTest(t, existing)
				faultErr := errors.New("injected " + fault + " failure")
				engine := &syncMetadataFaultEngine{}
				if fault == "metadata" {
					input.SourceDocument.Metadata = map[string]interface{}{"category": "changed"}
					engine.err = faultErr
					svc.docEngine = engine
					svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
				} else {
					if err := db.Callback().Update().Before("gorm:update").Register("sync-fault", func(tx *gorm.DB) {
						updates, _ := tx.Statement.Dest.(map[string]interface{})
						if fault == "file-manager" && tx.Statement.Table == "file" ||
							fault == "fingerprint" && tx.Statement.Table == "document" && updates["content_hash"] == "new-hash" {
							tx.AddError(faultErr)
						}
					}); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := svc.Upsert(t.Context(), input); !errors.Is(err, faultErr) {
					t.Fatalf("Upsert error = %v, want injected failure", err)
				}
				assertSyncDocumentState(t, db, store, input, "")
				// Both runner-level and connector-level skip checks use this persisted hash.
				fingerprints, err := service.NewGormDocumentStore().ListFingerprintsBySourceType(t.Context(), input.TaskContext.Knowledgebase.ID, input.SourceType)
				if err != nil || fingerprints[input.DocumentID] != "" {
					t.Fatalf("pending fingerprint snapshot = %v, err = %v", fingerprints, err)
				}
				engine.err = nil
				if fault != "metadata" {
					if err := db.Callback().Update().Remove("sync-fault"); err != nil {
						t.Fatal(err)
					}
				}
				result, err := svc.Upsert(t.Context(), input)
				if err != nil || result.Action != service.DocumentActionUpdated {
					t.Fatalf("retry = %+v, err = %v", result, err)
				}
				doc := assertSyncDocumentState(t, db, store, input, "new-hash")
				location := *doc.Location
				count := len(store.objects)
				result, err = svc.Upsert(t.Context(), input)
				if err != nil || result.Action != service.DocumentActionSkipped {
					t.Fatalf("unchanged successful sync = %+v, err = %v", result, err)
				}
				if doc = assertSyncDocumentState(t, db, store, input, "new-hash"); *doc.Location != location || len(store.objects) != count {
					t.Fatal("unchanged successful sync rewrote the blob")
				}
			})
		}
	}
}

func TestSyncDocumentRunningParseRetryAndSourceRevert(t *testing.T) {
	for _, revert := range []bool{false, true} {
		name := "same-revision"
		if revert {
			name = "source-reverted"
		}
		t.Run(name, func(t *testing.T) {
			svc, db, store, input := setupSyncDocumentTest(t, true)
			input.AutoParse = true
			insertTestIngestionTaskWithStatus(t, "old-task", "tenant-1", input.DocumentID, "kb-sync", common.RUNNING)
			for attempt := 0; attempt < 2; attempt++ {
				if _, err := svc.Upsert(t.Context(), input); err == nil || !strings.Contains(err.Error(), common.RUNNING) {
					t.Fatalf("running parse Upsert = %v", err)
				}
				assertSyncDocumentState(t, db, store, input, "")
			}
			if err := db.Model(&entity.IngestionTask{}).Where("id = ?", "old-task").Update("status", common.COMPLETED).Error; err != nil {
				t.Fatal(err)
			}
			if revert {
				input.SourceDocument.Fingerprint = "old-hash"
				input.SourceDocument.Blob = []byte("old content")
			}
			svc.purgeTaskState = func(context.Context, string) error { return nil }
			publisher := &recordingTaskPublisher{}
			svc.ingestionTaskSvc.SetTaskPublisher(publisher)
			result, err := svc.Upsert(t.Context(), input)
			if err != nil || result.Action != service.DocumentActionUpdated {
				t.Fatalf("terminal task retry = %+v, err = %v", result, err)
			}
			assertSyncDocumentState(t, db, store, input, input.SourceDocument.Fingerprint)
			if len(publisher.messages) != 1 || publisher.messages[0].TaskID == "old-task" {
				t.Fatalf("replacement parse publications = %#v", publisher.messages)
			}
			if result, err = svc.Upsert(t.Context(), input); err != nil || result.Action != service.DocumentActionSkipped || len(publisher.messages) != 1 {
				t.Fatalf("unchanged parse retry = %+v, err = %v, publications = %d", result, err, len(publisher.messages))
			}
		})
	}
}

// TestSyncDocumentInsertLinkFailureLeavesNothing pins the transactional insert: a
// synced document whose file-manager link cannot be written is rolled back whole,
// so it leaves no row, no blob and no version behind.
//
// The old compensating delete (and the case where it failed, leaving an
// unlinked document behind) no longer exists: the link is written in the same
// transaction as the row, so there is no second write to fail.
func TestSyncDocumentInsertLinkFailureLeavesNothing(t *testing.T) {
	svc, db, store, input := setupSyncDocumentTest(t, false)
	if err := db.Callback().Create().Before("gorm:create").Register("link-fault", func(tx *gorm.DB) {
		if file, ok := tx.Statement.Dest.(*entity.File); ok && file.Type != "folder" {
			tx.AddError(errors.New("file link failed"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Upsert(t.Context(), input); err == nil {
		t.Fatal("expected file link failure")
	}
	if _, err := dao.NewDocumentDAO().GetByID(t.Context(), db, input.DocumentID); !dao.IsNotFoundErr(err) {
		t.Fatalf("document row survives the failed insert: %v", err)
	}
	if len(store.objects) != 0 {
		t.Fatalf("rolled-back document left %d unreferenced blobs", len(store.objects))
	}
	if versions := datasetVersionCountForTest(t, db, input.TaskContext.Knowledgebase.ID); versions != 0 {
		t.Fatalf("failed insert recorded %d versions, want none", versions)
	}
}

func TestSyncDocumentConcurrentPublicationCannotAcknowledgeAnotherRevision(t *testing.T) {
	svc, db, store, input := setupSyncDocumentTest(t, true)
	input.SourceDocument.Metadata = map[string]interface{}{"category": "changed"}
	replacementLocation := "sync/concurrent.txt"
	engine := &syncMetadataFaultEngine{onUpdate: func() error {
		if err := store.Put(t.Context(), "kb-sync", replacementLocation, []byte("another revision")); err != nil {
			return err
		}
		return db.Model(&entity.Document{}).Where("id = ?", input.DocumentID).
			Updates(map[string]interface{}{"location": replacementLocation, "content_hash": ""}).Error
	}}
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	if _, err := svc.Upsert(t.Context(), input); err == nil || !strings.Contains(err.Error(), "changed before") {
		t.Fatalf("concurrent publication Upsert = %v", err)
	}
	input.SourceDocument.Blob = []byte("another revision")
	doc := assertSyncDocumentState(t, db, store, input, "")
	if *doc.Location != replacementLocation {
		t.Fatalf("location = %q, want concurrent revision", *doc.Location)
	}
}

func TestSyncDocumentCleanupPreservesBlobWhenReferenceLookupFails(t *testing.T) {
	svc, db, store, input := setupSyncDocumentTest(t, true)
	store.afterPut = func() {
		if err := db.Callback().Query().Before("gorm:query").Register("lookup-fault", func(tx *gorm.DB) {
			if tx.Statement.Table == "document" {
				tx.AddError(errors.New("reference lookup unavailable"))
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Callback().Update().Before("gorm:update").Register("update-fault", func(tx *gorm.DB) {
		if tx.Statement.Table == "document" {
			tx.AddError(errors.New("update unavailable"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Upsert(t.Context(), input); err == nil {
		t.Fatal("expected update failure")
	}
	if len(store.objects) != 2 {
		t.Fatalf("unknown publication state removed a blob: objects = %d", len(store.objects))
	}
}

func TestSyncDocumentSerializesMetadataAcrossRevisions(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "new-document"
		if existing {
			name = "existing-document"
		}
		t.Run(name, func(t *testing.T) {
			first, db, store, input := setupSyncDocumentTest(t, existing)
			second := testDocumentService(t)
			firstEntered := make(chan struct{})
			releaseFirst := make(chan struct{})
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(releaseFirst) }) }
			defer release()
			var mu sync.Mutex
			metadata := ""
			firstEngine := &syncMetadataFaultEngine{onUpdate: func() error {
				close(firstEntered)
				<-releaseFirst
				mu.Lock()
				metadata = "first"
				mu.Unlock()
				return nil
			}}
			secondEngine := &syncMetadataFaultEngine{onUpdate: func() error {
				mu.Lock()
				metadata = "second"
				mu.Unlock()
				return nil
			}}
			first.docEngine = firstEngine
			first.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), firstEngine)
			second.docEngine = secondEngine
			second.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), secondEngine)
			input.SourceDocument.Metadata = map[string]interface{}{"revision": "first"}
			firstResult := make(chan error, 1)
			go func() { _, err := first.Upsert(t.Context(), input); firstResult <- err }()
			select {
			case <-firstEntered:
			case <-time.After(5 * time.Second):
				t.Fatal("first revision did not reach metadata")
			}
			next := input
			next.SourceDocument.Fingerprint = "second-hash"
			next.SourceDocument.Blob = []byte("second content")
			next.SourceDocument.Metadata = map[string]interface{}{"revision": "second"}
			secondStarted := make(chan struct{})
			secondResult := make(chan error, 1)
			go func() {
				close(secondStarted)
				_, err := second.Upsert(t.Context(), next)
				secondResult <- err
			}()
			<-secondStarted
			select {
			case err := <-secondResult:
				t.Fatalf("second revision escaped the first revision's metadata barrier: %v", err)
			case <-time.After(100 * time.Millisecond):
			}
			release()
			for _, result := range []<-chan error{firstResult, secondResult} {
				select {
				case err := <-result:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("serialized revision did not finish")
				}
			}
			assertSyncDocumentState(t, db, store, next, "second-hash")
			mu.Lock()
			defer mu.Unlock()
			if metadata != "second" {
				t.Fatalf("acknowledged second revision has stale metadata %q", metadata)
			}
		})
	}
}

func TestSyncDocumentAcknowledgesCompletedWorkAfterCancellation(t *testing.T) {
	svc, db, store, input := setupSyncDocumentTest(t, true)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	engine := &syncMetadataFaultEngine{onUpdate: func() error { cancel(); return nil }}
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	input.SourceDocument.Metadata = map[string]interface{}{"revision": "new"}
	result, err := svc.Upsert(ctx, input)
	if err != nil || result.Action != service.DocumentActionUpdated {
		t.Fatalf("completed dependent work was not acknowledged: result = %+v err = %v", result, err)
	}
	assertSyncDocumentState(t, db, store, input, "new-hash")
}

func TestSyncDocumentAcknowledgesParseEnqueueAfterCancellation(t *testing.T) {
	svc, db, store, input := setupSyncDocumentTest(t, true)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	publisher := &recordingTaskPublisher{}
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)
	input.AutoParse = true
	// Cancel at the final fingerprint write, after StartParseDocuments has
	// completed both publication and its scheduled-state bookkeeping.
	if err := db.Callback().Update().Before("gorm:update").Register("cancel-before-ack", func(tx *gorm.DB) {
		updates, _ := tx.Statement.Dest.(map[string]interface{})
		if tx.Statement.Table == "document" && updates["content_hash"] == input.SourceDocument.Fingerprint {
			cancel()
		}
	}); err != nil {
		t.Fatal(err)
	}
	result, err := svc.Upsert(ctx, input)
	if err != nil || result.Action != service.DocumentActionUpdated {
		t.Fatalf("successful enqueue was not acknowledged: result = %+v err = %v", result, err)
	}
	assertSyncDocumentState(t, db, store, input, "new-hash")
	if len(publisher.messages) != 1 {
		t.Fatalf("parse publications = %d, want 1", len(publisher.messages))
	}
	task, err := svc.ingestionTaskDAO.GetByID(t.Context(), db, publisher.messages[0].TaskID)
	if err != nil {
		t.Fatalf("load enqueued ingestion task: %v", err)
	}
	if task.UserID != input.TaskContext.Connector.UserID {
		t.Fatalf("ingestion task user id = %q, want connector owner %q", task.UserID, input.TaskContext.Connector.UserID)
	}
	result, err = svc.Upsert(t.Context(), input)
	if err != nil || result.Action != service.DocumentActionSkipped || len(publisher.messages) != 1 {
		t.Fatalf("completed revision retried enqueue: result = %+v err = %v publications = %d", result, err, len(publisher.messages))
	}
}

func TestSyncDocumentReparseRespectsExecutionContext(t *testing.T) {
	svc, _, _, input := setupSyncDocumentTest(t, true)
	input.AutoParse = true
	publisher := &recordingTaskPublisher{}
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)

	deadline := time.Now().Add(10 * time.Second)
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	defer cancel()
	svc.docEngine = &rerunDeleteDocEngine{
		afterSourceDelete: func(deleteCtx context.Context) error {
			if got, ok := deleteCtx.Deadline(); !ok || !got.Equal(deadline) {
				t.Errorf("source deletion deadline = %v, want %v", got, deadline)
			}
			cancel()
			return deleteCtx.Err()
		},
	}

	if _, err := svc.Upsert(ctx, input); !errors.Is(err, context.Canceled) {
		t.Errorf("Upsert error = %v, want connector context cancellation", err)
	}
	if len(publisher.messages) != 0 {
		t.Fatalf("parse publications = %d, want none", len(publisher.messages))
	}
}

func TestSyncDocumentAutoParseRejectsMissingConnectorOwner(t *testing.T) {
	svc, db, _, input := setupSyncDocumentTest(t, false)
	input.AutoParse = true
	input.TaskContext.Connector.UserID = ""
	publisher := &recordingTaskPublisher{}
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)

	if _, err := svc.Upsert(t.Context(), input); err == nil || !strings.Contains(err.Error(), "no owner user_id") {
		t.Fatalf("Upsert error = %v, want missing connector owner", err)
	}
	if len(publisher.messages) != 0 {
		t.Fatalf("parse publications = %d, want none", len(publisher.messages))
	}
	var taskCount int64
	if err := db.Model(&entity.IngestionTask{}).Where("document_id = ?", input.DocumentID).Count(&taskCount).Error; err != nil {
		t.Fatal(err)
	}
	if taskCount != 0 {
		t.Fatalf("ingestion tasks = %d, want none", taskCount)
	}
}

func TestSyncDocumentReenqueuesParseWithConnectorOwner(t *testing.T) {
	svc, db, _, input := setupSyncDocumentTest(t, true)
	publisher := &recordingTaskPublisher{}
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)

	if _, err := svc.Upsert(t.Context(), input); err != nil {
		t.Fatalf("sync document before parse retry: %v", err)
	}
	input.AutoParse = true
	result, err := svc.Upsert(t.Context(), input)
	if err != nil || result.Action != service.DocumentActionSkipped {
		t.Fatalf("parse retry = %+v, err = %v", result, err)
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("parse publications = %d, want 1", len(publisher.messages))
	}
	task, err := svc.ingestionTaskDAO.GetByID(t.Context(), db, publisher.messages[0].TaskID)
	if err != nil {
		t.Fatalf("load enqueued ingestion task: %v", err)
	}
	if task.UserID != input.TaskContext.Connector.UserID {
		t.Fatalf("ingestion task user id = %q, want connector owner %q", task.UserID, input.TaskContext.Connector.UserID)
	}
}

func TestSyncDocumentParseContextUsesConnectorIdentity(t *testing.T) {
	ctx := permission.WithIdentity(t.Context(), "request-user", "request-tenant")
	parseCtx, err := syncDocumentParseContext(ctx, service.SyncTaskContext{
		Connector: entity.Connector{ID: "connector-1", UserID: "connector-owner", TenantID: "connector-tenant"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := permission.UserIDFromContext(parseCtx); got != "connector-owner" {
		t.Fatalf("parse context user id = %q, want connector-owner", got)
	}
	if got := permission.TenantIDFromContext(parseCtx); got != "connector-tenant" {
		t.Fatalf("parse context tenant id = %q, want connector-tenant", got)
	}
}

type syncPublicationBinding struct {
	DocumentID string `gorm:"primaryKey"`
	SourceID   string
}

type syncPublicationPolicy struct {
	service.SyncIdentityPolicy
	bind func(context.Context, *gorm.DB, string, string) error
}

func (*syncPublicationPolicy) GuardPublication(context.Context, *gorm.DB, string, string) error {
	return nil
}

func (p *syncPublicationPolicy) BindPublication(ctx context.Context, tx *gorm.DB, sourceID, documentID string) error {
	return p.bind(ctx, tx, sourceID, documentID)
}

func TestSyncDocumentIdentityBindingRollback(t *testing.T) {
	for _, mode := range []string{"insert", "update", "unchanged"} {
		t.Run(mode, func(t *testing.T) {
			svc, db, store, input := setupSyncDocumentTest(t, mode != "insert")
			if err := db.AutoMigrate(&syncPublicationBinding{}); err != nil {
				t.Fatal(err)
			}
			if mode == "unchanged" {
				input.SourceDocument.Fingerprint = "old-hash"
				input.SourceDocument.Blob = []byte("old content")
			}
			input.SourceDocument.SemanticIdentifier = "renamed"
			fault := errors.New("binding publication failed")
			input.IdentityPolicy = &syncPublicationPolicy{bind: func(ctx context.Context, tx *gorm.DB, sourceID, documentID string) error {
				if err := tx.WithContext(ctx).Create(&syncPublicationBinding{DocumentID: documentID, SourceID: sourceID}).Error; err != nil {
					return err
				}
				return fault
			}}
			if _, err := svc.Upsert(t.Context(), input); !errors.Is(err, fault) {
				t.Fatalf("Upsert error = %v, want binding failure", err)
			}
			var count int64
			if err := db.Model(&syncPublicationBinding{}).Count(&count).Error; err != nil || count != 0 {
				t.Fatalf("rolled back bindings = %d, err = %v", count, err)
			}
			doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, input.DocumentID)
			if mode == "insert" {
				if !dao.IsNotFoundErr(err) || len(store.objects) != 0 {
					t.Fatalf("failed insert left document/blob: doc=%+v err=%v blobs=%d", doc, err, len(store.objects))
				}
				return
			}
			if err != nil || doc.Name == nil || *doc.Name != "source.txt" || doc.ContentHash == nil || *doc.ContentHash != "old-hash" {
				t.Fatalf("failed publication changed prior metadata: doc=%+v err=%v", doc, err)
			}
		})
	}
}

func TestSyncDocumentIdentityBindingSurvivesPostWriteRetry(t *testing.T) {
	svc, db, store, input := setupSyncDocumentTest(t, false)
	if err := db.AutoMigrate(&syncPublicationBinding{}); err != nil {
		t.Fatal(err)
	}
	input.IdentityPolicy = &syncPublicationPolicy{bind: func(ctx context.Context, tx *gorm.DB, sourceID, documentID string) error {
		return tx.WithContext(ctx).Where("document_id = ?", documentID).FirstOrCreate(&syncPublicationBinding{DocumentID: documentID, SourceID: sourceID}).Error
	}}
	fault := errors.New("metadata unavailable")
	engine := &syncMetadataFaultEngine{err: fault}
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	input.SourceDocument.Metadata = map[string]interface{}{"category": "changed"}
	if _, err := svc.Upsert(t.Context(), input); !errors.Is(err, fault) {
		t.Fatalf("Upsert error = %v, want post-write failure", err)
	}
	var count int64
	if err := db.Model(&syncPublicationBinding{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("committed binding count = %d, err = %v", count, err)
	}
	assertSyncDocumentState(t, db, store, input, "")
	engine.err = nil
	if result, err := svc.Upsert(t.Context(), input); err != nil || result.Action != service.DocumentActionUpdated {
		t.Fatalf("retry = %+v, err = %v", result, err)
	}
	blobCount := len(store.objects)
	if err := db.Delete(&syncPublicationBinding{}, "document_id = ?", input.DocumentID).Error; err != nil {
		t.Fatal(err)
	}
	if result, err := svc.Upsert(t.Context(), input); err != nil || result.Action != service.DocumentActionSkipped {
		t.Fatalf("unchanged adoption = %+v, err = %v", result, err)
	}
	if err := db.Model(&syncPublicationBinding{}).Count(&count).Error; err != nil || count != 1 || len(store.objects) != blobCount {
		t.Fatalf("unchanged adoption binding=%d blobs=%d, err=%v", count, len(store.objects), err)
	}
	assertSyncDocumentState(t, db, store, input, "new-hash")
}

func TestSyncDocumentDisplayPathPreservedWithSafeStorageKey(t *testing.T) {
	for _, displayName := range []string{"", "Folder / Original.txt"} {
		t.Run(fmt.Sprintf("display=%q", displayName), func(t *testing.T) {
			svc, db, store, input := setupSyncDocumentTest(t, false)
			input.SourceDocument.SemanticIdentifier = "Folder / Original.txt"
			input.SourceDocument.DisplayName = displayName
			want := "Folder _ Original.txt"
			if displayName != "" {
				want = displayName
			}
			for attempt := 0; attempt < 2; attempt++ {
				result, err := svc.Upsert(t.Context(), input)
				if err != nil {
					t.Fatal(err)
				}
				if attempt == 1 && result.Action != service.DocumentActionSkipped {
					t.Fatalf("unchanged action=%s", result.Action)
				}
				doc := assertSyncDocumentState(t, db, store, input, "new-hash")
				if doc.Name == nil || *doc.Name != want {
					t.Fatalf("display name=%v, want %q", doc.Name, want)
				}
				if strings.Contains(*doc.Location, "Folder") || strings.Contains(*doc.Location, "Original") || strings.Contains(*doc.Location, "..") {
					t.Fatalf("source display path reached storage key: %s", *doc.Location)
				}
			}
		})
	}
	for _, displayName := range []string{"../Original.txt", "Folder/../Original.txt", "Folder\\Original.txt", "Folder//Original.txt", "Original\x00.txt"} {
		t.Run(fmt.Sprintf("invalid=%q", displayName), func(t *testing.T) {
			svc, db, store, input := setupSyncDocumentTest(t, false)
			input.SourceDocument.DisplayName = displayName
			if _, err := svc.Upsert(t.Context(), input); err == nil {
				t.Fatal("invalid source display path was accepted")
			}
			if len(store.objects) != 0 {
				t.Fatal("invalid display path wrote a blob")
			}
			if _, err := dao.NewDocumentDAO().GetByID(t.Context(), db, input.DocumentID); !dao.IsNotFoundErr(err) {
				t.Fatalf("invalid display path wrote metadata: %v", err)
			}
		})
	}
}

func TestSyncDocumentFailedParseRetryRespectsCooldownThenReenqueues(t *testing.T) {
	svc, db, _, input := setupSyncDocumentTest(t, false)
	svc.purgeTaskState = func(context.Context, string) error { return nil }
	publisher := &recordingTaskPublisher{}
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)

	// Acknowledge the unchanged revision with auto-parse off, then attach a FAILED task.
	if _, err := svc.Upsert(t.Context(), input); err != nil {
		t.Fatalf("seed upsert: %v", err)
	}
	kbID := input.TaskContext.Knowledgebase.ID
	insertTestIngestionTaskWithStatus(t, "failed-task", "user-1", input.DocumentID, kbID, common.FAILED)
	now := time.Now()
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", "failed-task").
		Updates(map[string]any{"update_time": now.UnixMilli(), "update_date": now}).Error; err != nil {
		t.Fatal(err)
	}

	// Still inside the cooldown: unchanged file must not be re-enqueued.
	input.AutoParse = true
	result, err := svc.Upsert(t.Context(), input)
	if err != nil || result.Action != service.DocumentActionSkipped {
		t.Fatalf("cooldown Upsert = %+v, err = %v", result, err)
	}
	if len(publisher.messages) != 0 {
		t.Fatalf("FAILED task inside cooldown re-enqueued %d times, want 0", len(publisher.messages))
	}

	// Cooldown elapsed: FAILED task is cleaned up and a fresh parse is enqueued.
	stale := time.Now().Add(-2 * service.SyncFailedParseRetryCooldown)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", "failed-task").
		Updates(map[string]any{"update_time": stale.UnixMilli(), "update_date": stale}).Error; err != nil {
		t.Fatal(err)
	}
	result, err = svc.Upsert(t.Context(), input)
	if err != nil || result.Action != service.DocumentActionSkipped {
		t.Fatalf("post-cooldown Upsert = %+v, err = %v", result, err)
	}
	if len(publisher.messages) != 1 || publisher.messages[0].TaskID == "failed-task" {
		t.Fatalf("replacement parse publications = %#v, want one new task", publisher.messages)
	}
	if _, err := svc.ingestionTaskDAO.GetByID(t.Context(), db, "failed-task"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("old FAILED task was not replaced, lookup err = %v", err)
	}
	tasks, err := svc.ingestionTaskDAO.GetByDocumentID(t.Context(), db, input.DocumentID)
	if err != nil || tasks.ID != publisher.messages[0].TaskID || tasks.Status == common.FAILED {
		t.Fatalf("latest task = %+v, err = %v", tasks, err)
	}
}

func TestSyncDocumentFailedParseRetrySurvivesCleanupFailure(t *testing.T) {
	svc, db, _, input := setupSyncDocumentTest(t, false)
	publisher := &recordingTaskPublisher{}
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)

	// Acknowledge the unchanged revision with auto-parse off, then attach a FAILED task.
	if _, err := svc.Upsert(t.Context(), input); err != nil {
		t.Fatalf("seed upsert: %v", err)
	}
	kbID := input.TaskContext.Knowledgebase.ID
	insertTestIngestionTaskWithStatus(t, "failed-cleanup-task", "user-1", input.DocumentID, kbID, common.FAILED)
	stale := time.Now().Add(-2 * service.SyncFailedParseRetryCooldown)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", "failed-cleanup-task").
		Updates(map[string]any{"update_time": stale.UnixMilli(), "update_date": stale}).Error; err != nil {
		t.Fatal(err)
	}

	// purgeTaskState runs after the FAILED task row has already been deleted:
	// this reproduces cleanup failing after the task row is gone.
	svc.purgeTaskState = func(context.Context, string) error {
		return errors.New("injected purge failure")
	}
	input.AutoParse = true
	if _, err := svc.Upsert(t.Context(), input); err == nil || !strings.Contains(err.Error(), "injected purge failure") {
		t.Fatalf("cleanup-failure Upsert error = %v, want injected purge failure", err)
	}
	if _, err := svc.ingestionTaskDAO.GetByID(t.Context(), db, "failed-cleanup-task"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("FAILED task should be deleted before purge, lookup err = %v", err)
	}
	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, input.DocumentID)
	if err != nil {
		t.Fatal(err)
	}
	if doc.ContentHash == nil || *doc.ContentHash != "" {
		t.Fatalf("content_hash acknowledgement after failed cleanup = %v, want invalidated empty string", doc.ContentHash)
	}

	// Next scan must not treat the document as unchanged: it re-runs Upsert and
	// enqueues a fresh parse, after which content_hash is acknowledged again.
	svc.purgeTaskState = func(context.Context, string) error { return nil }
	result, err := svc.Upsert(t.Context(), input)
	if err != nil {
		t.Fatalf("recovery Upsert: %v", err)
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("recovery parse publications = %d, want 1 (action %v)", len(publisher.messages), result.Action)
	}
	doc, err = dao.NewDocumentDAO().GetByID(t.Context(), db, input.DocumentID)
	if err != nil || doc.ContentHash == nil || *doc.ContentHash != input.SourceDocument.Fingerprint {
		t.Fatalf("content_hash after recovery = %+v, err = %v, want %q", doc.ContentHash, err, input.SourceDocument.Fingerprint)
	}
}

func TestSyncDocumentPureRenameOfFailedParseReenqueuesAfterCooldown(t *testing.T) {
	svc, _, kb := setupReferenceSyncTest(t)
	svc.purgeTaskState = func(context.Context, string) error { return nil }
	publisher := &recordingTaskPublisher{}
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)

	input := referenceUpsertInput(kb, "2024/report.md", "1000:11")
	if _, err := svc.Upsert(t.Context(), input); err != nil {
		t.Fatalf("seed reference upsert: %v", err)
	}
	insertTestIngestionTaskWithStatus(t, "failed-ref-task", "user-1", input.DocumentID, kb.ID, common.FAILED)
	stale := time.Now().Add(-2 * service.SyncFailedParseRetryCooldown)
	if err := dao.DB.Model(&entity.IngestionTask{}).Where("id = ?", "failed-ref-task").
		Updates(map[string]any{"update_time": stale.UnixMilli(), "update_date": stale}).Error; err != nil {
		t.Fatal(err)
	}

	input.AutoParse = true
	input.SourceDocument.Locator = "archive/report.md"
	result, err := svc.Upsert(t.Context(), input)
	if err != nil || result.Action != service.DocumentActionUpdated {
		t.Fatalf("moved Upsert = %+v, err = %v", result, err)
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("pure rename of FAILED parse publications = %d, want 1", len(publisher.messages))
	}
	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), dao.DB, input.DocumentID)
	if err != nil || doc.SourceLocator == nil || *doc.SourceLocator != "archive/report.md" {
		t.Fatalf("moved source_locator = %+v, err = %v", doc, err)
	}
}
