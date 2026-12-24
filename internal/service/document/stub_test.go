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

//go:build !ee

package document

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/service"
)

// expectsBlobRetained reports that the community edition removes the blob with
// the row: it keeps no content history, so nothing would read the object again.
func expectsBlobRetained() bool { return false }

// countRemovedDocuments is zero in the community edition: no removal row is written.
func countRemovedDocuments(_ *testing.T, _ *gorm.DB, _ string) int64 { return 0 }

// TestBlobIntentsAreNotOpenedWithoutTheEnterpriseBuild pins that the community
// upload path stays exactly as it was: no intent is written, so the sweep that
// would repair one runs over nothing.
func TestBlobIntentsAreNotOpenedWithoutTheEnterpriseBuild(t *testing.T) {
	ids, err := blobIntentBegin(t.Context(), []blobIntentRow{{
		DatasetID: "kb-1", Bucket: "kb-1", Location: "docs/a.txt",
	}})
	if err != nil || ids != nil {
		t.Fatalf("blobIntentBegin = (%v, %v), want nothing recorded", ids, err)
	}
	if err := blobIntentRecord(t.Context(), nil, nil); err != nil {
		t.Fatalf("blobIntentRecord = %v, want the stub to do nothing", err)
	}
	blobIntentDiscard(t.Context(), nil)
	SweepBlobIntentsOnce(t.Context())
}

// datasetVersionCountForTest is zero in the community edition: no flow records a
// version, and there is no history table to count.
func datasetVersionCountForTest(_ *testing.T, _ *gorm.DB, _ string) int64 { return 0 }

// migrateDatasetVersionTableEE is a no-op: the community edition keeps no
// dataset history, so its test database needs no version table.
func migrateDatasetVersionTableEE(_ *testing.T, _ *gorm.DB) {}

// installMetadataHistoryStoreEE is a no-op: the community edition keeps no
// metadata states, so there is no store to stand in for the document engine.
func installMetadataHistoryStoreEE(_ *testing.T) {}

// deleteFailingEngine fails the chunk deletion a removal opens with, so the removal
// stops between the engine and the document row - the window a note exists to cover.
type deleteFailingEngine struct {
	*metadataDocEngine
}

func (deleteFailingEngine) DeleteChunks(context.Context, map[string]interface{}, string, string) (int64, error) {
	return 0, errors.New("engine unavailable")
}

// removalNotesOf counts the notes this build left for the sweep: none, because it
// keeps no intent table and its removals are done before the engine is touched.
func removalNotesOf(*testing.T, *gorm.DB) int64 { return 0 }

// TestDeleteDocumentLeavesNoRemovalNoteWithoutHistory pins this build's removal
// path. The row goes first, so the removal is done before the engine is touched and
// a refused engine write changes nothing about the outcome. ReserveVersion answers 0
// here, so the removal has no timeline to repair and writes no note: there is
// nothing in flight for a sweep to finish.
func TestDeleteDocumentLeavesNoRemovalNoteWithoutHistory(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 5, 2)
	insertTestDoc(t, "doc-1", "kb-1", 5, 2)

	engine := deleteFailingEngine{newMetadataDocEngine(map[string]map[string]interface{}{}, map[string]string{})}
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	// The engine refuses the cleanup and the removal still reports success: the
	// row is what decides, and the retry could not act on the engine error anyway.
	if err := svc.DeleteDocument(t.Context(), "doc-1"); err != nil {
		t.Fatalf("DeleteDocument error = %v, want the removal reported as done", err)
	}
	if _, err := dao.NewDocumentDAO().GetByID(t.Context(), db, "doc-1"); err == nil {
		t.Fatal("document row must be gone")
	}
	if notes := removalNotesOf(t, db); notes != 0 {
		t.Fatalf("removal notes = %d, want none: this build reserves no version a removal could be finished under", notes)
	}
}

// TestRemoveDocumentKeepFileLeavesNoRemovalNoteWithoutHistory is the same pin for
// the path that keeps the file row.
func TestRemoveDocumentKeepFileLeavesNoRemovalNoteWithoutHistory(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 5, 2)
	insertTestDoc(t, "doc-1", "kb-1", 5, 2)

	engine := deleteFailingEngine{newMetadataDocEngine(map[string]map[string]interface{}{}, map[string]string{})}
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	if err := svc.RemoveDocumentKeepFile(t.Context(), "doc-1"); err != nil {
		t.Fatalf("RemoveDocumentKeepFile error = %v, want the removal reported as done", err)
	}
	if _, err := dao.NewDocumentDAO().GetByID(t.Context(), db, "doc-1"); err == nil {
		t.Fatal("document row must be gone")
	}
	if notes := removalNotesOf(t, db); notes != 0 {
		t.Fatalf("removal notes = %d, want none: this build reserves no version a removal could be finished under", notes)
	}
}

// TestSweepMetadataIntentsIsANoOpWithoutDatasetHistory pins the community
// edition's sweep. This build records no dataset version, so it never writes a
// metadata write intent (beginMetadataIntents uses the same gate), and the sweep
// therefore has nothing to repair: it returns before touching a table - and this
// build keeps no intent table in the first place, which is what leaves the repair
// of another build's rows to the edition that wrote them.
func TestSweepMetadataIntentsIsANoOpWithoutDatasetHistory(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	engine := newMetadataDocEngine(map[string]map[string]interface{}{}, map[string]string{})
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	swept, err := svc.SweepStaleMetadataIntents(t.Context())
	if err != nil {
		t.Fatalf("sweep without dataset history: %v", err)
	}
	if swept != 0 {
		t.Fatalf("swept = %d, want 0: this build records no metadata write to repair", swept)
	}
	stats, err := svc.MetadataIntentStats(t.Context())
	if err != nil {
		t.Fatalf("stats without dataset history: %v", err)
	}
	if stats.Pending != 0 || stats.OldestAge != 0 {
		t.Fatalf("stats = %+v, want none: this build keeps no intents", stats)
	}
	if len(engine.records) != 0 {
		t.Fatalf("the sweep wrote the engine on a build that keeps no history: %+v", engine.records)
	}
}

func TestBatchUpdateDocumentMetadatasAuthorizesTheDatasetBeforeRecordingTypes(t *testing.T) {
	// Community edition checks dataset write access even when no documents
	// are selected. Enterprise edition checks writes on the selected documents.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0) // owned by user-1
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)

	engine := newMetadataDocEngine(
		map[string]map[string]interface{}{},
		map[string]string{"doc-1": "kb-1"},
	)
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	stranger := documentTestActorContext(t.Context(), "user-2", "tenant-1")
	_, code, err := svc.BatchUpdateDocumentMetadatas(stranger, "kb-1", nil,
		[]MetadataUpdate{{Key: "x", Value: "1", ValueType: common.MetadataTypeNumber}}, nil)
	if err == nil || code == common.CodeSuccess {
		t.Fatalf("an unauthorized batch must be refused, got code=%v err=%v", code, err)
	}
	registered, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(t.Context(), dao.DB, "kb-1", []string{"x"})
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if _, ok := registered["x"]; ok {
		t.Fatalf("registered = %#v, want no row written by a refused request", registered)
	}
}
