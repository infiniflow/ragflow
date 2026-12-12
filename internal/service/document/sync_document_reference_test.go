package document

import (
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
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

	root, err := svc.ListSourceDirectories(t.Context(), kb.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(root) != 1 || root[0].Name != "2024" || root[0].Total != 2 {
		t.Fatalf("root folders = %+v, want one folder with 2 documents", root)
	}

	nested, err := svc.ListSourceDirectories(t.Context(), kb.ID, "2024")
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
