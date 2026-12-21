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
	"fmt"
	"testing"
	"time"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service"
	syncerconnector "ragflow/internal/syncer/connector"
	connectormock "ragflow/internal/syncer/connector/mock"
)

// TestUnchangedDocumentWithUserRenamedNameIsSkipped asserts that a document
// whose fingerprint matches the stored value is skipped even when the user
// has renamed it in the dataset UI (stored name differs from the source name).
// The source is not authoritative over user-initiated renames; only a content
// change should trigger re-processing.
func TestUnchangedDocumentWithUserRenamedNameIsSkipped(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	_ = db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Update("status", dao.SyncStatusRunning).Error
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)

	const fingerprint = "fp-unchanged"
	sourceID := "s3:bucket:A/B/test.txt"
	docID := service.Hash128("conn-1:" + sourceID)

	// fakeStore returns the matching fingerprint for the document ID.
	store := fakeStore{fingerprints: map[string]string{docID: fingerprint}}
	sink := &fakeSink{}

	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{{
		Documents: []syncerconnector.SourceDocument{
			{
				SourceID:           sourceID,
				SemanticIdentifier: "test.txt",
				Fingerprint:        fingerprint,
				UpdatedAt:          time.Now(),
			},
		},
	}}}

	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService,
		newCoordinator(taskDAO, taskService,
			newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, store),
		NewConnectorLock())
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})

	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusDone {
		t.Fatalf("task status = %s (%s), want done", task.Status, task.ErrorMsg)
	}
	if task.NewDocsIndexed != 0 {
		t.Fatalf("new_docs_indexed = %d, want 0 — unchanged document must be skipped, not upserted", task.NewDocsIndexed)
	}
	sink.mu.Lock()
	calls := len(sink.calls)
	sink.mu.Unlock()
	if calls != 0 {
		t.Fatalf("sink was called %d time(s); want 0 — unchanged document must be skipped", calls)
	}
}

// A folder is never all markdown. One file whose type the parser cannot read
// must not fail the whole sync: failing stops every retry at that file, so the
// files after it are never added and a change made later is never picked up.
func TestUnsupportedSourceFileIsSkippedAndSyncCompletes(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	_ = db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Update("status", dao.SyncStatusRunning).Error
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)

	now := time.Now()
	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{{
		Documents: []syncerconnector.SourceDocument{
			{SourceID: "md-1", Locator: "frpc.md", Blob: []byte("one"), UpdatedAt: now},
			{SourceID: "yaml-1", Locator: "config.yaml", Blob: []byte("two"), UpdatedAt: now},
			{SourceID: "md-2", Locator: "docs/readme.md", Blob: []byte("three"), UpdatedAt: now},
		},
	}}}
	sink := &fakeSink{errBySourceID: map[string]error{
		"yaml-1": fmt.Errorf("%w: %q", service.ErrUnsupportedDocumentType, "config.yaml"),
	}}

	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService,
		newCoordinator(taskDAO, taskService,
			newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, fakeStore{}),
		NewConnectorLock())
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})

	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusDone {
		t.Fatalf("status = %s (%s), want done: an unsupported file must not fail the sync", task.Status, task.ErrorMsg)
	}
	if task.ErrorCount != 0 {
		t.Fatalf("error_count = %d, want 0", task.ErrorCount)
	}
	if task.NewDocsIndexed != 2 {
		t.Fatalf("new_docs_indexed = %d, want the two supported files", task.NewDocsIndexed)
	}

	// The document after the skipped one was still written: the batch kept
	// going instead of unwinding at the first failure.
	sink.mu.Lock()
	written := make(map[string]bool, len(sink.calls))
	for _, call := range sink.calls {
		written[call.SourceDocument.SourceID] = true
	}
	sink.mu.Unlock()
	for _, sourceID := range []string{"md-1", "yaml-1", "md-2"} {
		if !written[sourceID] {
			t.Fatalf("%s was never attempted; written = %v", sourceID, written)
		}
	}
}
