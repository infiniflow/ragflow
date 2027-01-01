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
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"context"
	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

func setupFileTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}

	if err := db.AutoMigrate(&entity.File{}); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	return db
}

func testFile(t *testing.T, db *gorm.DB, id, parentID, tenantID, name, fileType string) {
	t.Helper()
	f := &entity.File{
		ID:        id,
		ParentID:  parentID,
		TenantID:  tenantID,
		CreatedBy: tenantID,
		Name:      name,
		Type:      fileType,
	}
	if err := db.Create(f).Error; err != nil {
		t.Fatalf("failed to create file %s: %v", id, err)
	}
}

// seedFileTree builds: root -> {dirA -> {subB -> [notes-deep.txt]}, top-report.pdf}, other -> [outside-report.txt]
func seedFileTree(t *testing.T, db *gorm.DB) {
	t.Helper()
	testFile(t, db, "root", "root", "t1", "/", "folder")
	testFile(t, db, "dirA", "root", "t1", "dirA", "folder")
	testFile(t, db, "subB", "dirA", "t1", "subB", "folder")
	testFile(t, db, "f-deep", "subB", "t1", "notes-deep.txt", "doc")
	testFile(t, db, "f-top", "root", "t1", "top-report.pdf", "doc")
	testFile(t, db, "other", "other", "t1", "other", "folder")
	testFile(t, db, "f-out", "other", "t1", "outside-report.txt", "doc")
	testFile(t, db, "f-t2", "root", "t2", "report-t2.txt", "doc")
}

func TestFileDAO_GetByPfID_KeywordsSearchesSubtree(t *testing.T) {
	db := setupFileTestDB(t)
	seedFileTree(t, db)
	d := NewFileDAO()
	ctx := t.Context()

	files, total, err := d.GetByPfID(ctx, db, "t1", "root", 1, 15, []OrderTerm{{Column: "create_time", Desc: true}}, "report", false)
	if err != nil {
		t.Fatalf("GetByPfID failed: %v", err)
	}
	if total != 1 || len(files) != 1 || files[0].ID != "f-top" {
		t.Fatalf("expected only f-top, got total=%d files=%v", total, files)
	}

	// Nested file two levels down must be found from the root folder.
	files, total, err = d.GetByPfID(ctx, db, "t1", "root", 1, 15, []OrderTerm{{Column: "create_time", Desc: true}}, "notes", false)
	if err != nil {
		t.Fatalf("GetByPfID failed: %v", err)
	}
	if total != 1 || len(files) != 1 || files[0].ID != "f-deep" {
		t.Fatalf("expected nested f-deep, got total=%d files=%v", total, files)
	}

	// Folders themselves are searchable by name.
	files, total, err = d.GetByPfID(ctx, db, "t1", "root", 1, 15, []OrderTerm{{Column: "create_time", Desc: true}}, "sub", false)
	if err != nil {
		t.Fatalf("GetByPfID failed: %v", err)
	}
	if total != 1 || len(files) != 1 || files[0].ID != "subB" {
		t.Fatalf("expected folder subB, got total=%d files=%v", total, files)
	}
}

func TestFileDAO_GetByPfID_KeywordsScopedToSubtree(t *testing.T) {
	db := setupFileTestDB(t)
	seedFileTree(t, db)
	d := NewFileDAO()
	ctx := t.Context()

	// Searching inside dirA must not match files outside that subtree.
	files, total, err := d.GetByPfID(ctx, db, "t1", "dirA", 1, 15, []OrderTerm{{Column: "create_time", Desc: true}}, "report", false)
	if err != nil {
		t.Fatalf("GetByPfID failed: %v", err)
	}
	if total != 0 || len(files) != 0 {
		t.Fatalf("expected no results outside subtree, got total=%d files=%v", total, files)
	}

	// Tenant isolation still applies.
	files, total, err = d.GetByPfID(ctx, db, "t2", "root", 1, 15, []OrderTerm{{Column: "create_time", Desc: true}}, "report", false)
	if err != nil {
		t.Fatalf("GetByPfID failed: %v", err)
	}
	if total != 1 || len(files) != 1 || files[0].ID != "f-t2" {
		t.Fatalf("expected only tenant t2 file, got total=%d files=%v", total, files)
	}
}

func TestFileDAO_GetByPfID_NoKeywordsListsDirectChildren(t *testing.T) {
	db := setupFileTestDB(t)
	seedFileTree(t, db)
	d := NewFileDAO()
	ctx := t.Context()

	files, total, err := d.GetByPfID(ctx, db, "t1", "root", 1, 15, []OrderTerm{{Column: "create_time", Desc: true}}, "", false)
	if err != nil {
		t.Fatalf("GetByPfID failed: %v", err)
	}
	if total != 2 || len(files) != 2 {
		t.Fatalf("expected 2 direct children, got total=%d files=%v", total, files)
	}
	for _, f := range files {
		if f.ParentID != "root" || f.ID == "root" {
			t.Fatalf("unexpected entry in direct listing: %+v", f)
		}
	}
}

// fileOrderExpressions are SQL expressions rather than column names. They stand
// in for the `orderby` query parameter of GET /api/v1/files, which reaches
// FileDAO straight from the request (issue #14268).
var fileOrderExpressions = []string{
	"(SELECT inner_file.name FROM file AS inner_file WHERE inner_file.id = file.id)",
}

// seedOrderableFiles creates a root folder and three children whose create_time
// order is the reverse of their name order, so a test can tell which column the
// ORDER BY clause actually used.
func seedOrderableFiles(t *testing.T, db *gorm.DB) {
	t.Helper()
	testFile(t, db, "root", "root", "t1", "/", "folder")
	files := []entity.File{
		{ID: "f-1", ParentID: "root", TenantID: "t1", CreatedBy: "t1", Name: "zulu.txt", Type: "doc", BaseModel: entity.BaseModel{CreateTime: int64Ptr(100)}},
		{ID: "f-2", ParentID: "root", TenantID: "t1", CreatedBy: "t1", Name: "mike.txt", Type: "doc", BaseModel: entity.BaseModel{CreateTime: int64Ptr(200)}},
		{ID: "f-3", ParentID: "root", TenantID: "t1", CreatedBy: "t1", Name: "alpha.txt", Type: "doc", BaseModel: entity.BaseModel{CreateTime: int64Ptr(300)}},
	}
	for i := range files {
		if err := db.Create(&files[i]).Error; err != nil {
			t.Fatalf("failed to create file %s: %v", files[i].ID, err)
		}
	}
}

func assertFileOrder(t *testing.T, rows []*entity.File, want []string, orderBy string) {
	t.Helper()
	if len(rows) != len(want) {
		t.Fatalf("orderby %q returned %d rows, want %d", orderBy, len(rows), len(want))
	}
	for i, row := range rows {
		if row.ID != want[i] {
			got := make([]string, 0, len(rows))
			for _, r := range rows {
				got = append(got, r.ID)
			}
			t.Fatalf("orderby %q produced order %v, want %v: the expression reached the ORDER BY clause", orderBy, got, want)
		}
	}
}

// TestFileDAO_GetByPfID_OrderByExpressionFallsBack checks that an `orderby`
// value that is an expression rather than an allowed column name leaves the
// rows in the default create_time order.
func TestFileDAO_GetByPfID_OrderByExpressionFallsBack(t *testing.T) {
	db := setupFileTestDB(t)
	seedOrderableFiles(t, db)
	ctx := t.Context()
	d := NewFileDAO()

	for _, orderBy := range fileOrderExpressions {
		t.Run(orderBy, func(t *testing.T) {
			rows, _, err := d.GetByPfID(ctx, db, "t1", "root", 1, 15, []OrderTerm{{Column: orderBy}}, "", false)
			if err != nil {
				t.Fatalf("GetByPfID with orderby %q: %v", orderBy, err)
			}
			assertFileOrder(t, rows, []string{"f-1", "f-2", "f-3"}, orderBy)
		})
	}
}

// TestFileDAO_GetByPfID_OrderByAllowedColumn checks that the allowlist still
// honors a real column in both directions. The skill folder listing already
// calls GetByPfID with "name".
func TestFileDAO_GetByPfID_OrderByAllowedColumn(t *testing.T) {
	db := setupFileTestDB(t)
	seedOrderableFiles(t, db)
	ctx := t.Context()
	d := NewFileDAO()

	rows, _, err := d.GetByPfID(ctx, db, "t1", "root", 1, 15, []OrderTerm{{Column: "name"}}, "", false)
	if err != nil {
		t.Fatalf("GetByPfID ascending by name: %v", err)
	}
	assertFileOrder(t, rows, []string{"f-3", "f-2", "f-1"}, "name")

	rows, _, err = d.GetByPfID(ctx, db, "t1", "root", 1, 15, []OrderTerm{{Column: "name", Desc: true}}, "", false)
	if err != nil {
		t.Fatalf("GetByPfID descending by name: %v", err)
	}
	assertFileOrder(t, rows, []string{"f-1", "f-2", "f-3"}, "name")
}

// TestFileDAO_GetByPfID_OrderBySeveralTerms checks that a term list reaches the
// ORDER BY clause in full, so a second term decides the rows the first one ties,
// and that a term naming a column the file list does not expose costs only itself.
func TestFileDAO_GetByPfID_OrderBySeveralTerms(t *testing.T) {
	db := setupFileTestDB(t)
	testFile(t, db, "root", "root", "t1", "/", "folder")
	files := []entity.File{
		{ID: "g-1", ParentID: "root", TenantID: "t1", CreatedBy: "t1", Name: "bravo.txt", Type: "doc", BaseModel: entity.BaseModel{CreateTime: int64Ptr(100)}},
		{ID: "g-2", ParentID: "root", TenantID: "t1", CreatedBy: "t1", Name: "alpha.txt", Type: "doc", BaseModel: entity.BaseModel{CreateTime: int64Ptr(200)}},
		{ID: "g-3", ParentID: "root", TenantID: "t1", CreatedBy: "t1", Name: "delta.txt", Type: "img", BaseModel: entity.BaseModel{CreateTime: int64Ptr(300)}},
		{ID: "g-4", ParentID: "root", TenantID: "t1", CreatedBy: "t1", Name: "charlie.txt", Type: "img", BaseModel: entity.BaseModel{CreateTime: int64Ptr(400)}},
	}
	for i := range files {
		if err := db.Create(&files[i]).Error; err != nil {
			t.Fatalf("failed to create file %s: %v", files[i].ID, err)
		}
	}
	ctx := t.Context()
	d := NewFileDAO()

	cases := []struct {
		label string
		terms []OrderTerm
		want  []string
	}{
		{
			label: "type:asc,name:asc",
			terms: []OrderTerm{{Column: "type"}, {Column: "name"}},
			want:  []string{"g-2", "g-1", "g-4", "g-3"},
		},
		{
			// Same first term, so only the second one can account for the difference.
			label: "type:asc,name:desc",
			terms: []OrderTerm{{Column: "type"}, {Column: "name", Desc: true}},
			want:  []string{"g-1", "g-2", "g-3", "g-4"},
		},
		{
			label: "password:asc,name:asc",
			terms: []OrderTerm{{Column: "password"}, {Column: "name"}},
			want:  []string{"g-2", "g-1", "g-4", "g-3"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			rows, _, err := d.GetByPfID(ctx, db, "t1", "root", 1, 15, tc.terms, "", false)
			if err != nil {
				t.Fatalf("GetByPfID %s: %v", tc.label, err)
			}
			assertFileOrder(t, rows, tc.want, tc.label)
		})
	}
}

func TestFileDAO_GetByIDAndTenant(t *testing.T) {
	db := setupFileTestDB(t)
	seedFileTree(t, db) // f-t2 belongs to tenant t2
	d := NewFileDAO()
	ctx := t.Context()

	got, err := d.GetByIDAndTenant(ctx, db, "f-t2", "t2")
	if err != nil {
		t.Fatalf("owner tenant lookup failed: %v", err)
	}
	if got.ID != "f-t2" {
		t.Fatalf("id = %q, want f-t2", got.ID)
	}

	// Another tenant, an empty tenant (fail closed) and a case-different tenant
	// must all miss.
	for _, tenantID := range []string{"t1", "", "T2"} {
		if _, err := d.GetByIDAndTenant(ctx, db, "f-t2", tenantID); !IsNotFoundErr(err) {
			t.Fatalf("tenant %q: err = %v, want gorm.ErrRecordNotFound", tenantID, err)
		}
	}

	// The unscoped GetByID still returns the row across tenants: that is exactly
	// the lookup the tag-source loader must not use with a user-supplied ID.
	if _, err := d.GetByID(ctx, db, "f-t2"); err != nil {
		t.Fatalf("unscoped GetByID should still see the row: %v", err)
	}
}

func setupDatasetFiles(t *testing.T, docs ...entity.Document) *gorm.DB {
	t.Helper()
	db := setupFileTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.Document{}, &entity.File2Document{}); err != nil {
		t.Fatal(err)
	}
	kb := &entity.Knowledgebase{ID: "kb", TenantID: "tenant", Name: "Reports", CreatedBy: "creator", UserID: "owner"}
	if err := db.Create(kb).Error; err != nil {
		t.Fatal(err)
	}
	for i := range docs {
		docs[i].KbID = kb.ID
		docs[i].CreatedBy = "author"
		docs[i].ParserConfig = entity.JSONMap{}
	}
	if err := db.Create(&docs).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func TestFileDAO_InitDatasetDocsCreatesMissingLinks(t *testing.T) {
	locator := "2024/report.md"
	db := setupDatasetFiles(t,
		entity.Document{ID: "copy", Name: stringPtr("notes.pdf"), Type: "pdf", Size: 42, Location: stringPtr("blob")},
		entity.Document{ID: "mirror", Name: stringPtr("report.md"), Type: "md", SourceType: "filesystem/conn", SourceLocator: &locator},
	)
	files := NewFileDAO()
	links := NewFile2DocumentDAO()
	ctx := t.Context()
	if err := files.InitDatasetDocs(ctx, db, "root", "tenant", links); err != nil {
		t.Fatal(err)
	}
	var folder entity.File
	if err := db.Where("dataset_id = ? AND name = ?", "kb", "Reports").Take(&folder).Error; err != nil {
		t.Fatal(err)
	}
	linkedFile := func(docID string) *entity.File {
		t.Helper()
		rows, err := links.GetByDocumentID(ctx, db, docID)
		if err != nil || len(rows) != 1 || rows[0].FileID == nil {
			t.Fatalf("expected one file link for %s, got %v: %v", docID, rows, err)
		}
		file, err := files.GetByID(ctx, db, *rows[0].FileID)
		if err != nil {
			t.Fatal(err)
		}
		if file.UserID != "owner" || file.CreatedBy != "author" || file.TenantID != "tenant" {
			t.Fatalf("wrong attribution for %s: %+v", docID, file)
		}
		return file
	}
	copyFile := linkedFile("copy")
	if copyFile.ParentID != folder.ID || copyFile.SourceType != "knowledgebase" || copyFile.Location == nil || *copyFile.Location != "blob" ||
		copyFile.Name != "notes.pdf" || copyFile.Type != "pdf" || copyFile.Size != 42 {
		t.Fatalf("unexpected copied file: %+v", copyFile)
	}
	mirror := linkedFile("mirror")
	if mirror.SourceType != "filesystem/conn" || mirror.SourceLocator == nil || *mirror.SourceLocator != locator ||
		mirror.SourceIdentity == nil || *mirror.SourceIdentity != "path:"+locator || mirror.Location != nil {
		t.Fatalf("unexpected mirrored file: %+v", mirror)
	}
	parent, err := files.GetByID(ctx, db, mirror.ParentID)
	if err != nil || parent.Name != "2024" || parent.ParentID != folder.ID {
		t.Fatalf("unexpected mirror parent: %+v, %v", parent, err)
	}
}

func TestFileDAO_InitDatasetDocsRepairsLinkedFiles(t *testing.T) {
	locator := "2024/report.md"
	db := setupDatasetFiles(t,
		entity.Document{ID: "copy", SourceLocator: stringPtr("")},
		entity.Document{ID: "mirror", SourceType: "filesystem/conn", SourceLocator: &locator},
		entity.Document{ID: "unresolved"},
	)
	folders := []entity.File{
		{ID: "shared", ParentID: "root", TenantID: "tenant", UserID: "old", Name: DatasetFolderName, Type: "folder", SourceType: "knowledgebase", DatasetID: stringPtr("old")},
		{ID: "dataset", ParentID: "shared", TenantID: "tenant", UserID: "old", Name: "Reports", Type: "folder", SourceType: "knowledgebase", DatasetID: stringPtr("kb")},
	}
	if err := db.Create(&folders).Error; err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		id, docID, tenant, source, owner string
		locator                          *string
		wantParent, wantOwner            string
	}{
		{"managed", "copy", "tenant", "knowledgebase", "old", nil, "dataset", "owner"},
		{"uploaded", "copy", "tenant", "local", "old", nil, "original", "old"},
		{"foreign", "copy", "other", "knowledgebase", "old", nil, "original", "old"},
		{"owned", "mirror", "tenant", "filesystem/conn", "other", &locator, "original", "other"},
		{"unowned", "mirror", "tenant", "filesystem/conn", "", &locator, "original", "owner"},
		{"other-source", "mirror", "tenant", "filesystem/other", "", &locator, "original", ""},
		{"no-locator", "mirror", "tenant", "filesystem/conn", "", nil, "original", ""},
	}
	for _, tc := range cases {
		file := &entity.File{ID: tc.id, ParentID: "original", TenantID: tc.tenant, UserID: tc.owner, SourceType: tc.source, SourceLocator: tc.locator}
		if err := db.Create(file).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&entity.File2Document{ID: tc.id, DocumentID: &tc.docID, FileID: &tc.id}).Error; err != nil {
			t.Fatal(err)
		}
	}
	// An existing mapping suppresses creation even when it has no usable file.
	if err := db.Create(&entity.File2Document{ID: "incomplete", DocumentID: stringPtr("unresolved")}).Error; err != nil {
		t.Fatal(err)
	}
	files := NewFileDAO()
	if err := files.InitDatasetDocs(t.Context(), db, "root", "tenant", NewFile2DocumentDAO()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		got, err := files.GetByID(t.Context(), db, tc.id)
		if err != nil || got.ParentID != tc.wantParent || got.UserID != tc.wantOwner {
			t.Errorf("%s: got %+v, %v, want parent %q owner %q", tc.id, got, err, tc.wantParent, tc.wantOwner)
		}
	}
	root, err := files.GetByID(t.Context(), db, "shared")
	if err != nil || root.UserID != "" || root.DatasetID == nil || *root.DatasetID != "" {
		t.Errorf("shared root not cleared: %+v, %v", root, err)
	}
	folder, err := files.GetByID(t.Context(), db, "dataset")
	if err != nil || folder.UserID != "owner" {
		t.Errorf("dataset owner not updated: %+v, %v", folder, err)
	}
	var count int64
	if err := db.Model(&entity.File2Document{}).Count(&count).Error; err != nil || count != int64(len(cases)+1) {
		t.Fatalf("unexpected link count: %d, %v", count, err)
	}
}

// A mirrored file row shared with a second dataset must keep its originating
// owner when the secondary dataset's repair path runs.
func TestMirroredFileRowOwnerIsPreserved(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	if err := db.AutoMigrate(&entity.File{}, &entity.File2Document{}); err != nil {
		t.Fatal(err)
	}
	locator := "2024/report.md"
	file := &entity.File{
		ID:            "file-mirror",
		ParentID:      "dataset-folder-a",
		UserID:        "owner-A",
		TenantID:      "tenant-1",
		CreatedBy:     "owner-A",
		Name:          "report.md",
		Type:          "md",
		SourceType:    "filesystem/conn-1",
		SourceLocator: &locator,
	}
	if err := db.Create(file).Error; err != nil {
		t.Fatal(err)
	}
	docID := "doc-b"
	if err := db.Create(&entity.File2Document{ID: "f2d-b", FileID: &file.ID, DocumentID: &docID}).Error; err != nil {
		t.Fatal(err)
	}
	doc := &entity.Document{ID: docID, KbID: "kb-b", Type: "md", SourceType: "filesystem/conn-1", SourceLocator: &locator}
	fileDAO := NewFileDAO()
	if err := fileDAO.AddMirroredFile(t.Context(), db, doc, "dataset-folder-b", "tenant-1", "owner-B"); err != nil {
		t.Fatalf("repair secondary link: %v", err)
	}
	reloaded, err := fileDAO.GetByID(context.Background(), db, file.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.UserID != "owner-A" || reloaded.ParentID != "dataset-folder-a" {
		t.Fatalf("mirror row changed by secondary link: owner=%q parent=%q", reloaded.UserID, reloaded.ParentID)
	}
}

// Removing a local source must find documents linked into other datasets too:
// they carry the same source_type and would otherwise point at a deleted
// connector.
func TestListDocumentsBySourceTypeCoversEveryDataset(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	if err := db.AutoMigrate(&entity.Document{}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []entity.Document{
		{ID: "doc-a", KbID: "kb-a", UserID: "u", ParserID: "naive", ParserConfig: entity.JSONMap{}, SourceType: "filesystem/conn-1", Type: "md", CreatedBy: "u", Suffix: "md"},
		{ID: "doc-b", KbID: "kb-b", UserID: "u", ParserID: "naive", ParserConfig: entity.JSONMap{}, SourceType: "filesystem/conn-1", Type: "md", CreatedBy: "u", Suffix: "md"},
		{ID: "doc-other", KbID: "kb-a", UserID: "u", ParserID: "naive", ParserConfig: entity.JSONMap{}, SourceType: "filesystem/conn-2", Type: "md", CreatedBy: "u", Suffix: "md"},
	} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("create doc %s: %v", row.ID, err)
		}
	}
	docs, err := NewConnectorDAO().ListDocumentsBySourceType(context.Background(), db, "filesystem/conn-1")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, doc := range docs {
		ids[doc.ID] = true
	}
	if len(ids) != 2 || !ids["doc-a"] || !ids["doc-b"] {
		t.Fatalf("documents for source = %v, want doc-a and doc-b", ids)
	}
}
