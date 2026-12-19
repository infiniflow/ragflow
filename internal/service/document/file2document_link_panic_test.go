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
	"testing"
	"time"

	"gorm.io/gorm"

	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

func seedLinkFixture(t *testing.T, db *gorm.DB) {
	t.Helper()
	ensureTestTenantOwner(t, "user-1", "user-1")
	if err := db.Create(&entity.File{ID: "file-1", ParentID: "root", UserID: "user-1", TenantID: "user-1", CreatedBy: "user-1", Name: "a.txt", Type: "txt"}).Error; err != nil {
		t.Fatalf("create file: %v", err)
	}
	if err := db.Create(&entity.Knowledgebase{ID: "kb-1", TenantID: "user-1", CreatedBy: "user-1", Permission: string(entity.TenantPermissionTeam)}).Error; err != nil {
		t.Fatalf("create kb: %v", err)
	}
}

func countKBDocuments(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&entity.Document{}).Where("kb_id = ?", "kb-1").Count(&n).Error; err != nil {
		t.Fatalf("count documents: %v", err)
	}
	return n
}

// TestLinkToDatasets_BackgroundPanicDoesNotCrash checks that a panic in the
// background file-to-dataset conversion is contained in that goroutine. The
// goroutine runs outside gin's Recovery, so an unrecovered panic there ends the
// whole server process.
func TestLinkToDatasets_BackgroundPanicDoesNotCrash(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	seedLinkFixture(t, db)

	svc := NewFile2DocumentService()
	// A missing document service makes the background conversion dereference nil.
	svc.documentSvc = nil

	ctx := permission.WithIdentity(t.Context(), "user-1", "user-1")
	if err := svc.LinkToDatasets(ctx, &LinkToDatasetsRequest{FileIDs: []string{"file-1"}, KbIDs: []string{"kb-1"}}, "add"); err != nil {
		t.Fatalf("LinkToDatasets: %v", err)
	}
	// Give the background goroutine time to run and panic.
	time.Sleep(500 * time.Millisecond)
}

// TestLinkToDatasets_BackgroundConversionLinksFile is the control for the panic
// test: with every dependency present the background conversion links the file.
func TestLinkToDatasets_BackgroundConversionLinksFile(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	seedLinkFixture(t, db)

	svc := NewFile2DocumentService()
	ctx := permission.WithIdentity(t.Context(), "user-1", "user-1")
	if err := svc.LinkToDatasets(ctx, &LinkToDatasetsRequest{FileIDs: []string{"file-1"}, KbIDs: []string{"kb-1"}}, "add"); err != nil {
		t.Fatalf("LinkToDatasets: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for countKBDocuments(t, db) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if n := countKBDocuments(t, db); n != 1 {
		t.Fatalf("documents in kb-1 = %d, want 1", n)
	}
}

// TestConvertFiles_SkipsFileWhenMappingLookupFails checks that a file whose
// existing links cannot be read is left alone instead of being treated as
// unlinked and added to the dataset again.
func TestConvertFiles_SkipsFileWhenMappingLookupFails(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	seedLinkFixture(t, db)
	// The file is already linked to kb-1.
	docName := "a.txt"
	if err := db.Create(&entity.Document{ID: "doc-1", KbID: "kb-1", Name: &docName, ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatalf("create doc: %v", err)
	}
	fileID, docID := "file-1", "doc-1"
	if err := db.Create(&entity.File2Document{ID: "map-1", FileID: &fileID, DocumentID: &docID}).Error; err != nil {
		t.Fatalf("create mapping: %v", err)
	}

	failLookup := true
	const cb = "test:fail_file2document_lookup"
	if err := db.Callback().Query().Before("gorm:query").Register(cb, func(tx *gorm.DB) {
		if failLookup && tx.Statement.Table == "file2document" {
			tx.AddError(errors.New("simulated lookup failure"))
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() { _ = db.Callback().Query().Remove(cb) })

	svc := NewFile2DocumentService()
	ctx := permission.WithIdentity(context.Background(), "user-1", "user-1")
	if err := svc.convertFiles(ctx, []string{"file-1"}, []string{"kb-1"}, "add"); err != nil {
		t.Fatalf("convertFiles with failing lookup: %v", err)
	}
	if n := countKBDocuments(t, db); n != 1 {
		t.Fatalf("documents in kb-1 after failed lookup = %d, want 1 (no duplicate)", n)
	}

	// Once lookups work again, a repeated link stays idempotent.
	failLookup = false
	if err := svc.convertFiles(ctx, []string{"file-1"}, []string{"kb-1"}, "add"); err != nil {
		t.Fatalf("convertFiles: %v", err)
	}
	if n := countKBDocuments(t, db); n != 1 {
		t.Fatalf("documents in kb-1 after repeat link = %d, want 1", n)
	}
}
