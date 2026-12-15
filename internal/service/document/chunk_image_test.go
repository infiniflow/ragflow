package document

import (
	"bytes"
	"errors"
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

func TestPDFImageRequiresDocumentChunkAndImageOwnership(t *testing.T) {
	ctx := documentTestContextFor(t.Context(), "user-1")
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ensureTestTenantOwner(t, "user-1", "user-1")
	ensureTestTenantOwner(t, "another-user", "another-user")
	insertTestKB(t, "kb-image", "user-1", 0, 0, 0)
	if err := db.Create(&entity.Document{ID: "doc-1", KbID: "kb-image", UserID: "user-1", CreatedBy: "user-1", ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatal(err)
	}
	const imageID = "kb-image-figure-1"
	row := map[string]any{"doc_id": "doc-1", "id": "parent-1", "kb_id": "kb-image", "available_int": 0}
	entity.SetChunkImageRefs(row, []entity.ChunkImageRef{{ImageID: imageID}})
	eng := &imageOwnershipEngine{result: &types.SearchResult{Total: 1, Chunks: []map[string]any{row}}}
	store := useFakeStorage(t)
	data := []byte("\x89PNG\r\n\x1a\nfigure")
	if err := store.Put(ctx, "kb-image", "figure-1", data); err != nil {
		t.Fatal(err)
	}
	svc := testDocumentService(t)
	svc.docEngine = eng
	got, err := svc.GetDocumentImageForDocument(ctx, "doc-1", imageID, "parent-1")
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("get authorized parent image = %q, %v", got, err)
	}
	if !eng.request.IncludeUnavailable || eng.request.Filter["id"] != "parent-1" || eng.request.Filter["doc_id"] != "doc-1" {
		t.Fatalf("parent ownership lookup = %#v", eng.request)
	}

	for _, tc := range []struct{ chunk, image, rowDoc, rowDataset string }{
		{"foreign-chunk", imageID, "doc-1", "kb-image"},
		{"parent-1", "kb-image-arbitrary", "doc-1", "kb-image"},
		{"parent-1", imageID, "foreign-doc", "kb-image"},
		{"parent-1", imageID, "doc-1", "foreign-kb"},
	} {
		row["doc_id"], row["kb_id"] = tc.rowDoc, tc.rowDataset
		if _, err := svc.GetDocumentImageForDocument(ctx, "doc-1", tc.image, tc.chunk); !errors.Is(err, ErrDocumentImageNotFound) {
			t.Errorf("unexpected access using %+v: %v", tc, err)
		}
	}
	row["doc_id"], row["kb_id"] = "doc-1", "kb-image"
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", "doc-1").
		Updates(map[string]any{"user_id": "another-user", "created_by": "another-user"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-image").
		Updates(map[string]any{"tenant_id": "another-user", "user_id": "another-user"}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetDocumentImageForDocument(ctx, "doc-1", imageID, "parent-1"); !errors.Is(err, ErrDocumentImageNotFound) {
		t.Errorf("user with revoked access could read figure: %v", err)
	}
	if store.getCalls != 1 {
		t.Fatalf("storage received %d reads, want only the authorized one", store.getCalls)
	}
}
