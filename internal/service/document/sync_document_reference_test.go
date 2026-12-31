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
	"testing"

	"errors"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/storage"
	syncerconnector "ragflow/internal/syncer/connector"
)

// referenceUpsertInput builds a zero-copy upsert for one source revision.
func referenceUpsertInput(kb *entity.Knowledgebase, locator, fingerprint string) service.DocumentUpsertInput {
	return service.DocumentUpsertInput{
		TaskContext: service.SyncTaskContext{
			Knowledgebase: *kb,
			Connector:     entity.Connector{ID: "connector-1", UserID: "user-1", TenantID: "tenant-1"},
		},
		SourceType: "filesystem/connector-1",
		DocumentID: "doc-fs",
		ImportMode: entity.ImportModeReference,
		AutoParse:  false,
		SourceDocument: syncerconnector.SourceDocument{
			SourceID:           "v1:1:2",
			SemanticIdentifier: "2024 / report.md",
			Extension:          ".md",
			SizeBytes:          11,
			Fingerprint:        fingerprint,
			Locator:            locator,
		},
	}
}

func setupReferenceSyncTest(t *testing.T) (*DocumentService, *fakeUploadStorage, *entity.Knowledgebase) {
	t.Helper()
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-fs", "tenant-1", 0, 0, 0)
	kb, err := dao.NewKnowledgebaseDAO().GetByID(t.Context(), db, "kb-fs")
	if err != nil {
		t.Fatal(err)
	}
	store := newFakeUploadStorage()
	factory := storage.GetStorageFactory()
	original := factory.GetStorage()
	factory.SetStorage(store)
	t.Cleanup(func() { factory.SetStorage(original) })
	return testDocumentService(t), store, kb
}

// A reference import publishes the source address and writes nothing to object
// storage: that is what "no copy" means at the storage layer.
func TestSyncDocumentReferenceWritesNoObject(t *testing.T) {
	svc, store, kb := setupReferenceSyncTest(t)

	if _, err := svc.Upsert(t.Context(), referenceUpsertInput(kb, "2024/report.md", "1000:11")); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), dao.DB, "doc-fs")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Location != nil {
		t.Fatalf("reference document has an object location %q", *doc.Location)
	}
	if doc.SourceLocator == nil || *doc.SourceLocator != "2024/report.md" {
		t.Fatalf("source locator = %v", doc.SourceLocator)
	}
	if doc.SourceRevision == nil || *doc.SourceRevision != "1000:11" {
		t.Fatalf("source revision = %v", doc.SourceRevision)
	}
	if doc.ContentHash == nil || *doc.ContentHash != "1000:11" {
		t.Fatalf("content hash = %v", doc.ContentHash)
	}
	if len(store.objects) != 0 {
		t.Fatalf("reference import wrote %d objects", len(store.objects))
	}

	// The file row lives in the mirrored folder, not flat under the dataset.
	var folder entity.File
	if err := dao.DB.Where("name = ? AND type = ? AND parent_id = ?", "2024", "folder", folderOfDataset(t, "kb-fs")).First(&folder).Error; err != nil {
		t.Fatalf("mirrored folder missing: %v", err)
	}
	mappings, err := dao.NewFile2DocumentDAO().GetByDocumentID(t.Context(), dao.DB, "doc-fs")
	if err != nil || len(mappings) == 0 || mappings[0].FileID == nil {
		t.Fatalf("file mapping missing: %v", err)
	}
	file, err := dao.NewFileDAO().GetByID(t.Context(), dao.DB, *mappings[0].FileID)
	if err != nil {
		t.Fatal(err)
	}
	if file.ParentID != folder.ID {
		t.Fatalf("file parent = %q, want mirrored folder %q", file.ParentID, folder.ID)
	}
	if file.Location != nil && *file.Location != "" {
		t.Fatalf("mirrored file row has an object location %q", *file.Location)
	}
	if file.SourceLocator == nil || *file.SourceLocator != "2024/report.md" {
		t.Fatalf("mirrored file locator = %v", file.SourceLocator)
	}
}

// folderOfDataset returns the dataset's folder in the file manager.
func folderOfDataset(t *testing.T, kbID string) string {
	t.Helper()
	var kb entity.Knowledgebase
	if err := dao.DB.Where("id = ?", kbID).First(&kb).Error; err != nil {
		t.Fatal(err)
	}
	var folder entity.File
	if err := dao.DB.Where("name = ? AND type = ? AND source_type = ?", kb.Name, "folder", string(entity.FileSourceKnowledgebase)).First(&folder).Error; err != nil {
		t.Fatalf("dataset folder missing: %v", err)
	}
	return folder.ID
}

// A rename at the same revision moves the address and must not re-parse: no new
// object appears and the fingerprint stays what the parse acknowledged.
func TestSyncDocumentReferenceMoveKeepsChunks(t *testing.T) {
	svc, store, kb := setupReferenceSyncTest(t)

	if _, err := svc.Upsert(t.Context(), referenceUpsertInput(kb, "2024/report.md", "1000:11")); err != nil {
		t.Fatalf("seed: %v", err)
	}
	result, err := svc.Upsert(t.Context(), referenceUpsertInput(kb, "archive/report.md", "1000:11"))
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	if result.Action != service.DocumentActionUpdated {
		t.Fatalf("action = %q, want updated", result.Action)
	}

	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), dao.DB, "doc-fs")
	if err != nil {
		t.Fatal(err)
	}
	if doc.SourceLocator == nil || *doc.SourceLocator != "archive/report.md" {
		t.Fatalf("locator after move = %v", doc.SourceLocator)
	}
	if len(store.objects) != 0 {
		t.Fatalf("move wrote %d objects", len(store.objects))
	}

	// The same revision at the same address is a no-op.
	again, err := svc.Upsert(t.Context(), referenceUpsertInput(kb, "archive/report.md", "1000:11"))
	if err != nil {
		t.Fatalf("repeat: %v", err)
	}
	if again.Action != service.DocumentActionSkipped {
		t.Fatalf("action = %q, want skipped", again.Action)
	}
}

// Uploaded documents keep the object path: no locator, a location, and a copy in
// storage.
func TestSyncDocumentCopyStillWritesObject(t *testing.T) {
	svc, store, kb := setupReferenceSyncTest(t)

	input := referenceUpsertInput(kb, "", "copy-hash")
	input.ImportMode = ""
	input.SourceType = "github_connector-1"
	input.SourceDocument.Blob = []byte("copied content")
	input.SourceDocument.Locator = ""

	if _, err := svc.Upsert(t.Context(), input); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), dao.DB, "doc-fs")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Location == nil || *doc.Location == "" {
		t.Fatal("copy import has no object location")
	}
	if doc.SourceLocator != nil {
		t.Fatalf("copy import has a source locator %q", *doc.SourceLocator)
	}
	if len(store.objects) != 1 {
		t.Fatalf("copy import wrote %d objects, want 1", len(store.objects))
	}
}

// The dataset page browses the source's folders, so the folder column and the
// listing must agree.
func TestListSourceDirectoriesFollowsLocator(t *testing.T) {
	svc, _, kb := setupReferenceSyncTest(t)

	if _, err := svc.Upsert(t.Context(), referenceUpsertInput(kb, "2024/report.md", "1000:11")); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	input := referenceUpsertInput(kb, "2024/Q4/plan.md", "2000:5")
	input.DocumentID = "doc-fs-2"
	input.SourceDocument.SourceID = "v1:3:4"
	if _, err := svc.Upsert(t.Context(), input); err != nil {
		t.Fatalf("upsert nested: %v", err)
	}

	root, err := svc.ListSourceDirectories(t.Context(), kb.ID, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(root) != 1 || root[0].Name != "2024" || root[0].Total != 2 {
		t.Fatalf("root folders = %+v, want one folder with 2 documents", root)
	}

	nested, err := svc.ListSourceDirectories(t.Context(), kb.ID, "2024", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(nested) != 1 || nested[0].Path != "2024/Q4" || nested[0].Total != 1 {
		t.Fatalf("nested folders = %+v, want 2024/Q4 with 1 document", nested)
	}
	docs, total, err := svc.ListDocumentsByDatasetIDWithOptions(t.Context(), dao.DocumentListOptions{
		KbID:       kb.ID,
		ParentPath: &[]string{"2024"}[0],
	}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(docs) != 1 || docs[0].ID != "doc-fs" {
		t.Fatalf("2024 listing = %d docs (total %d), want only doc-fs", len(docs), total)
	}
}

func TestListSourceDirectoriesRespectsAccessScope(t *testing.T) {
	svc, _, kb := setupReferenceSyncTest(t)
	if _, err := svc.Upsert(t.Context(), referenceUpsertInput(kb, "private/report.md", "1000:11")); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	folders, err := svc.ListSourceDirectories(t.Context(), kb.ID, "", &permission.QueryScope{})
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != 0 {
		t.Fatalf("source folders with a denying access scope = %+v, want none", folders)
	}
}

func fileRowOfDocument(t *testing.T, docID string) *entity.File {
	t.Helper()
	mappings, err := dao.NewFile2DocumentDAO().GetByDocumentID(t.Context(), dao.DB, docID)
	if err != nil {
		t.Fatalf("mappings: %v", err)
	}
	if len(mappings) == 0 || mappings[0].FileID == nil {
		t.Fatalf("document %s has no file row", docID)
	}
	file, err := dao.NewFileDAO().GetByID(t.Context(), dao.DB, *mappings[0].FileID)
	if err != nil {
		t.Fatalf("file row: %v", err)
	}
	return file
}

// An unacknowledged revision (source_revision stored, content_hash still empty
// because file maintenance or parse preparation failed) must be processed
// again, not skipped as unchanged.
func TestReferenceUnackedRevisionIsRetried(t *testing.T) {
	svc, _, kb := setupReferenceSyncTest(t)
	input := referenceUpsertInput(kb, "2024/report.md", "1000:11")
	if _, err := svc.Upsert(t.Context(), input); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", "doc-fs").Update("content_hash", "").Error; err != nil {
		t.Fatal(err)
	}

	again, err := svc.Upsert(t.Context(), input)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if again.Action != service.DocumentActionUpdated {
		t.Fatalf("action = %q, want updated for an unacknowledged revision", again.Action)
	}
	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), dao.DB, "doc-fs")
	if err != nil {
		t.Fatal(err)
	}
	if doc.ContentHash == nil || *doc.ContentHash != "1000:11" || doc.SourceRevision == nil || *doc.SourceRevision != "1000:11" {
		t.Fatalf("acknowledgement not restored: content_hash=%v source_revision=%v", doc.ContentHash, doc.SourceRevision)
	}
}

// A changed revision that also lands in another directory must move the file
// manager's mirror row into the folder matching the new path.
func TestReferenceContentChangeInNewDirectoryMovesMirror(t *testing.T) {
	svc, _, kb := setupReferenceSyncTest(t)
	first := referenceUpsertInput(kb, "2024/Q4/report.md", "1000:11")
	first.SourceDocument.SemanticIdentifier = "report.md"
	if _, err := svc.Upsert(t.Context(), first); err != nil {
		t.Fatalf("seed: %v", err)
	}
	second := referenceUpsertInput(kb, "2025/report.md", "2000:12")
	second.SourceDocument.SemanticIdentifier = "report.md"
	if _, err := svc.Upsert(t.Context(), second); err != nil {
		t.Fatalf("update: %v", err)
	}

	file := fileRowOfDocument(t, "doc-fs")
	if file.ParentID == folderOfDataset(t, kb.ID) {
		t.Fatalf("mirror row stayed at the dataset root; locator=%v", file.SourceLocator)
	}
	var parent entity.File
	if err := dao.DB.Where("id = ?", file.ParentID).First(&parent).Error; err != nil {
		t.Fatalf("parent folder: %v", err)
	}
	if parent.Name != "2025" {
		t.Fatalf("mirror parent = %q, want 2025", parent.Name)
	}
	if file.SourceLocator == nil || *file.SourceLocator != "2025/report.md" {
		t.Fatalf("mirror locator = %v", file.SourceLocator)
	}
}

// A pure move updates the document and its mirror row together.
func TestReferencePureMoveMovesMirrorRow(t *testing.T) {
	svc, _, kb := setupReferenceSyncTest(t)
	first := referenceUpsertInput(kb, "2024/report.md", "1000:11")
	first.SourceDocument.SemanticIdentifier = "report.md"
	if _, err := svc.Upsert(t.Context(), first); err != nil {
		t.Fatalf("seed: %v", err)
	}
	moved := referenceUpsertInput(kb, "archive/report.md", "1000:11")
	moved.SourceDocument.SemanticIdentifier = "report.md"
	if _, err := svc.Upsert(t.Context(), moved); err != nil {
		t.Fatalf("move: %v", err)
	}
	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), dao.DB, "doc-fs")
	if err != nil {
		t.Fatal(err)
	}
	if doc.SourceLocator == nil || *doc.SourceLocator != "archive/report.md" || doc.SourceDir == nil || *doc.SourceDir != "archive" {
		t.Fatalf("document address after move = %v / %v", doc.SourceLocator, doc.SourceDir)
	}
	file := fileRowOfDocument(t, "doc-fs")
	var parent entity.File
	if err := dao.DB.Where("id = ?", file.ParentID).First(&parent).Error; err != nil {
		t.Fatalf("parent folder: %v", err)
	}
	if parent.Name != "archive" {
		t.Fatalf("mirror parent = %q, want archive", parent.Name)
	}
}

// A file linked into a second dataset shares the mirror row; a source move in
// the owning dataset must update the linked document's address as well.
func TestReferenceMovePropagatesToLinkedDocument(t *testing.T) {
	svc, _, kb := setupReferenceSyncTest(t)
	if _, err := svc.Upsert(t.Context(), referenceUpsertInput(kb, "2024/report.md", "1000:11")); err != nil {
		t.Fatalf("seed: %v", err)
	}
	mappings, err := dao.NewFile2DocumentDAO().GetByDocumentID(t.Context(), dao.DB, "doc-fs")
	if err != nil || len(mappings) == 0 || mappings[0].FileID == nil {
		t.Fatalf("seed mapping: %v (%d)", err, len(mappings))
	}
	fileID := *mappings[0].FileID

	insertTestKB(t, "kb-b", "tenant-1", 0, 0, 0)
	locator := "2024/report.md"
	name := "report.md"
	linked := &entity.Document{
		ID:            "doc-linked",
		KbID:          "kb-b",
		UserID:        "user-1",
		ParserID:      "naive",
		ParserConfig:  entity.JSONMap{},
		SourceType:    "filesystem/connector-1",
		SourceLocator: &locator,
		Type:          "md",
		CreatedBy:     "user-1",
		Name:          &name,
		Suffix:        "md",
	}
	if err := dao.DB.Create(linked).Error; err != nil {
		t.Fatalf("create linked doc: %v", err)
	}
	if err := dao.NewFile2DocumentDAO().Create(t.Context(), dao.DB, &entity.File2Document{
		ID:         "f2d-linked",
		FileID:     &fileID,
		DocumentID: &linked.ID,
	}); err != nil {
		t.Fatalf("link doc: %v", err)
	}

	if _, err := svc.Upsert(t.Context(), referenceUpsertInput(kb, "2025/report.md", "1000:11")); err != nil {
		t.Fatalf("move: %v", err)
	}
	got, err := dao.NewDocumentDAO().GetByID(t.Context(), dao.DB, "doc-linked")
	if err != nil {
		t.Fatal(err)
	}
	if got.SourceLocator == nil || *got.SourceLocator != "2025/report.md" {
		t.Fatalf("linked document locator = %v, want 2025/report.md", got.SourceLocator)
	}
	if got.SourceDir == nil || *got.SourceDir != "2025" {
		t.Fatalf("linked document source_dir = %v, want 2025", got.SourceDir)
	}
}

// Reference admission rejects a file the filesystem connector's
// max_document_bytes limit refuses instead of reporting import success and
// letting the read path fail later.
func TestReferenceAdmissionRejectsOversizedSource(t *testing.T) {
	svc, _, kb := setupReferenceSyncTest(t)
	input := referenceUpsertInput(kb, "2024/big.md", "1000:11")
	input.SourceDocument.SizeBytes = (128 << 20) + 1
	if _, err := svc.Upsert(t.Context(), input); !errors.Is(err, service.ErrSourceDocumentTooLarge) {
		t.Fatalf("oversized reference error = %v, want ErrSourceDocumentTooLarge", err)
	}
	if _, err := dao.NewDocumentDAO().GetByID(t.Context(), dao.DB, "doc-fs"); err == nil {
		t.Fatal("oversized reference file must not create a document row")
	}

	smallLimit := referenceUpsertInput(kb, "2024/small-limit.md", "2000:12")
	smallLimit.TaskContext.Connector.Config = entity.ConnectorConfig{"max_document_bytes": 4}
	smallLimit.SourceDocument.SizeBytes = 5
	if _, err := svc.Upsert(t.Context(), smallLimit); !errors.Is(err, service.ErrSourceDocumentTooLarge) {
		t.Fatalf("configured limit error = %v, want ErrSourceDocumentTooLarge", err)
	}
}

// A leading space is part of the file name; the locator must be stored exactly
// as the scanner reported it.
func TestReferenceLocatorKeepsWhitespace(t *testing.T) {
	svc, _, kb := setupReferenceSyncTest(t)
	input := referenceUpsertInput(kb, " report.md", "1000:11")
	input.SourceDocument.SemanticIdentifier = "report.md"
	if _, err := svc.Upsert(t.Context(), input); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), dao.DB, "doc-fs")
	if err != nil {
		t.Fatal(err)
	}
	if doc.SourceLocator == nil || *doc.SourceLocator != " report.md" {
		got := "<nil>"
		if doc.SourceLocator != nil {
			got = *doc.SourceLocator
		}
		t.Fatalf("locator = %q, want %q", got, " report.md")
	}
}
