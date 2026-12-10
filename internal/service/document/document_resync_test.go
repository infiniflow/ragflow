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
	"fmt"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

func resyncTestSetup(t *testing.T) {
	t.Helper()
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertUserTenantForAccessCheck(t, "user-1", "tenant-1")
	insertTestKB(t, "kb-1", "tenant-1", 0, 0, 0)
}

// insertResyncDoc seeds an enabled document with a storage location, which the
// ingest path validates before it queues a parse.
func insertResyncDoc(t *testing.T, id string) {
	t.Helper()
	insertTestDoc(t, id, "kb-1", 0, 0)
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", id).Updates(map[string]interface{}{
		"location": id + ".md",
		"type":     "doc",
	}).Error; err != nil {
		t.Fatalf("set document location: %v", err)
	}
}

func resyncTestService(t *testing.T) (*DocumentService, *recordingTaskPublisher) {
	t.Helper()
	svc := testDocumentService(t)
	publisher := &recordingTaskPublisher{}
	svc.ingestionTaskSvc.SetTaskPublisher(publisher)
	return svc, publisher
}

// TestResyncDatasetRefusesActiveTasks pins the safety gate: a rebuild on top of
// a running one would interleave two delete-then-reparse passes.
func TestResyncDatasetRefusesActiveTasks(t *testing.T) {
	resyncTestSetup(t)
	insertResyncDoc(t, "doc-1")
	insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.SCHEDULED)

	svc, publisher := resyncTestService(t)
	_, code, err := svc.ResyncDataset(documentTestContext(t.Context()), "kb-1", &ResyncDatasetRequest{})
	if err == nil {
		t.Fatal("expected a refusal while a task is in flight")
	}
	if code != common.CodeDataError {
		t.Fatalf("code = %v, want CodeDataError", code)
	}
	if len(publisher.messages) != 0 {
		t.Fatalf("published %d messages despite the refusal", len(publisher.messages))
	}
}

// TestResyncDatasetDryRunReportsWithoutEnqueueing covers the inspection mode.
func TestResyncDatasetDryRunReportsWithoutEnqueueing(t *testing.T) {
	resyncTestSetup(t)
	for i := 0; i < 3; i++ {
		insertResyncDoc(t, fmt.Sprintf("doc-%d", i))
	}
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", "doc-2").Update("status", "0").Error; err != nil {
		t.Fatalf("disable doc-2: %v", err)
	}

	svc, publisher := resyncTestService(t)
	dryRun := true
	resp, code, err := svc.ResyncDataset(documentTestContext(t.Context()), "kb-1", &ResyncDatasetRequest{DryRun: &dryRun})
	if err != nil {
		t.Fatalf("ResyncDataset: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want success", code)
	}
	if resp.Total != 2 || resp.Authorized != 2 {
		t.Fatalf("total/authorized = %d/%d, want 2/2 (the disabled document is excluded)", resp.Total, resp.Authorized)
	}
	if resp.Started != 0 || len(resp.Batches) != 0 {
		t.Fatalf("dry run started %d documents in %d batches, want none", resp.Started, len(resp.Batches))
	}
	if len(publisher.messages) != 0 {
		t.Fatalf("dry run published %d messages", len(publisher.messages))
	}
}

// TestResyncDatasetEnqueuesEveryDocumentInBatches covers the rebuild itself and
// the batch boundary: 250 documents at 100 per ingest call is three batches.
func TestResyncDatasetEnqueuesEveryDocumentInBatches(t *testing.T) {
	resyncTestSetup(t)
	const docs = 250
	for i := 0; i < docs; i++ {
		insertResyncDoc(t, fmt.Sprintf("doc-%03d", i))
	}

	svc, publisher := resyncTestService(t)
	resp, code, err := svc.ResyncDataset(documentTestContext(t.Context()), "kb-1", &ResyncDatasetRequest{})
	if err != nil {
		t.Fatalf("ResyncDataset: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want success", code)
	}
	if resp.Started != docs {
		t.Fatalf("started = %d, want %d", resp.Started, docs)
	}
	if len(resp.Batches) != 3 {
		t.Fatalf("batches = %d, want 3", len(resp.Batches))
	}
	if len(publisher.messages) != docs {
		t.Fatalf("published %d messages, want %d", len(publisher.messages), docs)
	}
}

// TestResyncDatasetRespectsLimit keeps a caller-supplied cap from being
// overshot and reports the truncation.
func TestResyncDatasetRespectsLimit(t *testing.T) {
	resyncTestSetup(t)
	for i := 0; i < 10; i++ {
		insertResyncDoc(t, fmt.Sprintf("doc-%d", i))
	}

	svc, publisher := resyncTestService(t)
	limit := 3
	resp, code, err := svc.ResyncDataset(documentTestContext(t.Context()), "kb-1", &ResyncDatasetRequest{Limit: &limit})
	if err != nil {
		t.Fatalf("ResyncDataset: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want success", code)
	}
	if resp.Started != limit {
		t.Fatalf("started = %d, want %d", resp.Started, limit)
	}
	if !resp.Truncated {
		t.Fatal("expected truncated")
	}
	if len(publisher.messages) != limit {
		t.Fatalf("published %d messages, want %d", len(publisher.messages), limit)
	}
}

// TestResyncDatasetSkipsDisabledDocuments makes sure a disabled document is
// never re-parsed: re-running it would only rewrite available_int=0.
func TestResyncDatasetSkipsDisabledDocuments(t *testing.T) {
	resyncTestSetup(t)
	insertResyncDoc(t, "doc-keep")
	insertResyncDoc(t, "doc-disabled")
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", "doc-disabled").Update("status", "0").Error; err != nil {
		t.Fatalf("disable document: %v", err)
	}

	svc, publisher := resyncTestService(t)
	if _, _, err := svc.ResyncDataset(documentTestContext(t.Context()), "kb-1", &ResyncDatasetRequest{}); err != nil {
		t.Fatalf("ResyncDataset: %v", err)
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("published %d messages, want 1", len(publisher.messages))
	}
	var taskCount int64
	if err := dao.DB.Model(&entity.IngestionTask{}).Where("document_id = ?", "doc-disabled").Count(&taskCount).Error; err != nil {
		t.Fatalf("count tasks: %v", err)
	}
	if taskCount != 0 {
		t.Fatalf("disabled document got %d ingestion task(s), want 0", taskCount)
	}
}

// TestResyncDatasetContinuesAfterAFailedBatch pins the promise that one
// unreadable document does not abandon the rebuild. The failing row has no
// storage location, and it sorts first, so it opens the first batch: a
// stop-on-first-failure rule would never reach the 101 documents behind it.
func TestResyncDatasetContinuesAfterAFailedBatch(t *testing.T) {
	resyncTestSetup(t)
	// insertTestDoc leaves the location empty, which the ingest path rejects
	// before it queues a parse.
	insertTestDoc(t, "doc-000-bad", "kb-1", 0, 0)
	const good = 101
	for i := 1; i <= good; i++ {
		insertResyncDoc(t, fmt.Sprintf("doc-%03d", i))
	}

	svc, publisher := resyncTestService(t)
	resp, code, err := svc.ResyncDataset(documentTestContext(t.Context()), "kb-1", &ResyncDatasetRequest{})
	if err != nil {
		t.Fatalf("ResyncDataset: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want success: one bad document must not fail the rebuild", code)
	}
	if resp.Started != good {
		t.Fatalf("started = %d, want %d: the batches after the failure must still run", resp.Started, good)
	}
	if resp.Failed != 1 {
		t.Fatalf("failed = %d, want 1", resp.Failed)
	}
	if len(publisher.messages) != good {
		t.Fatalf("published %d messages, want %d", len(publisher.messages), good)
	}
}

// TestResyncDatasetRefusesWhenNothingCanStart keeps the other half of that
// promise: a rebuild that enqueued nothing still answers with the error.
func TestResyncDatasetRefusesWhenNothingCanStart(t *testing.T) {
	resyncTestSetup(t)
	insertTestDoc(t, "doc-000-bad", "kb-1", 0, 0)

	svc, publisher := resyncTestService(t)
	resp, _, err := svc.ResyncDataset(documentTestContext(t.Context()), "kb-1", &ResyncDatasetRequest{})
	if err == nil {
		t.Fatal("expected an error when no document could be started")
	}
	if resp == nil || resp.Started != 0 || resp.Failed != 1 {
		t.Fatalf("response = %+v, want started=0 failed=1 so the caller sees the counts", resp)
	}
	if len(publisher.messages) != 0 {
		t.Fatalf("published %d messages, want none", len(publisher.messages))
	}
}

// TestResyncDatasetDryRunReportsTruncationAcrossPages covers the limit budget:
// the second page has to see the documents the first one already planned, or a
// dry run reads the whole dataset and calls it complete.
func TestResyncDatasetDryRunReportsTruncationAcrossPages(t *testing.T) {
	resyncTestSetup(t)
	const docs = 501 // just past resyncPageSize, so the run reaches a second page
	for i := 0; i < docs; i++ {
		insertResyncDoc(t, fmt.Sprintf("doc-%03d", i))
	}

	svc, publisher := resyncTestService(t)
	dryRun := true
	limit := 500
	resp, code, err := svc.ResyncDataset(documentTestContext(t.Context()), "kb-1", &ResyncDatasetRequest{DryRun: &dryRun, Limit: &limit})
	if err != nil {
		t.Fatalf("ResyncDataset: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code = %v, want success", code)
	}
	if !resp.Truncated {
		t.Fatal("a limit of 500 over 501 documents truncates the run")
	}
	if resp.Started != 0 || len(publisher.messages) != 0 {
		t.Fatalf("dry run started %d documents and published %d messages, want none", resp.Started, len(publisher.messages))
	}
}
