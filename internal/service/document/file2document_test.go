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
	"errors"
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/entity"
)

func TestLinkToDatasetsRemovalContract(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mode    string
		targets []string
		remove  []string
		want    int64
	}{
		{name: "default replace", mode: "replace", targets: []string{"kb-1"}, want: 1},
		{name: "explicit empty preserves links", mode: "replace", targets: []string{"kb-1"}, remove: []string{}, want: 2},
		{name: "explicit removal", mode: "replace", targets: []string{"kb-1"}, remove: []string{"kb-2"}, want: 1},
		{name: "add preserves links", mode: "add", targets: []string{"kb-1"}, want: 2},
		{name: "empty replace unlinks all", mode: "replace", targets: []string{}, want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
			insertTestKB(t, "kb-2", "tenant-1", 1, 0, 0)
			insertTestDoc(t, "doc-1", "kb-1", 0, 0)
			insertTestDoc(t, "doc-2", "kb-2", 0, 0)
			insertTestFile(t, "file-1", "root", "test.pdf", nil)
			insertTestFile2Document(t, "link-1", "file-1", "doc-1")
			insertTestFile2Document(t, "link-2", "file-1", "doc-2")
			svc := NewFile2DocumentService()
			svc.documentSvc = testDocumentService(t)
			request := &LinkToDatasetsRequest{FileIDs: []string{"file-1"}, KbIDs: tc.targets, RemoveKbIDs: tc.remove}
			if err := svc.LinkToDatasets(documentTestContext(t.Context()), request, tc.mode); err != nil {
				t.Fatalf("link files: %v", err)
			}
			for _, model := range []any{&entity.Document{}, &entity.File2Document{}} {
				var count int64
				if err := db.Model(model).Count(&count).Error; err != nil || count != tc.want {
					t.Fatalf("%T count = %d, error = %v, want %d", model, count, err, tc.want)
				}
			}
			var file entity.File
			if err := db.Where("id = ?", "file-1").Take(&file).Error; err != nil {
				t.Fatalf("source file was removed: %v", err)
			}
		})
	}
}

func TestLinkToDatasetsAuthorizesAllRemovalsBeforeMutation(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertTestKB(t, "kb-2", "tenant-2", 1, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)
	insertTestDoc(t, "doc-2", "kb-2", 0, 0)
	if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-2").Updates(map[string]any{"user_id": "other", "created_by": "other"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&entity.Document{}).Where("id = ?", "doc-2").Updates(map[string]any{"user_id": "other", "created_by": "other"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("tenant_id = ?", "tenant-2").Delete(&entity.UserTenant{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.File{ID: "file-1", ParentID: "root", TenantID: "tenant-1", UserID: "user-1", Type: "pdf"}).Error; err != nil {
		t.Fatal(err)
	}
	insertTestFile2Document(t, "link-1", "file-1", "doc-1")
	insertTestFile2Document(t, "link-2", "file-1", "doc-2")
	svc := NewFile2DocumentService()
	svc.documentSvc = testDocumentService(t)
	request := &LinkToDatasetsRequest{FileIDs: []string{"file-1"}, KbIDs: []string{}}
	if err := svc.LinkToDatasets(documentTestContext(t.Context()), request, "replace"); err == nil {
		t.Fatal("cross-tenant removal was allowed")
	}
	for _, model := range []any{&entity.Document{}, &entity.File2Document{}} {
		var count int64
		if err := db.Model(model).Count(&count).Error; err != nil || count != 2 {
			t.Fatalf("%T changed before all removals were authorized: count=%d error=%v", model, count, err)
		}
	}
}

func TestLinkToDatasetsUnlinkRollbackAndRetry(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)
	insertTestFile(t, "file-1", "root", "test.pdf", nil)
	insertTestFile2Document(t, "link-1", "file-1", "doc-1")
	svc := NewFile2DocumentService()
	svc.documentSvc = testDocumentService(t)
	failure := errors.New("mapping deletion failed")
	const callback = "test:fail_link_deletion"
	if err := db.Callback().Delete().Before("gorm:delete").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "file2document" {
			tx.AddError(failure)
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Callback().Delete().Remove(callback) })
	request := &LinkToDatasetsRequest{FileIDs: []string{"file-1"}, KbIDs: []string{}}
	if err := svc.LinkToDatasets(documentTestContext(t.Context()), request, "replace"); !errors.Is(err, failure) {
		t.Fatalf("unlink error = %v, want injected failure", err)
	}
	for _, model := range []any{&entity.Document{}, &entity.File2Document{}} {
		var count int64
		if err := db.Model(model).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("%T deletion did not roll back: count=%d error=%v", model, count, err)
		}
	}
	if err := db.Callback().Delete().Remove(callback); err != nil {
		t.Fatal(err)
	}
	if err := svc.LinkToDatasets(documentTestContext(t.Context()), request, "replace"); err != nil {
		t.Fatalf("retry unlink: %v", err)
	}
	// Reproduce a mapping stranded by an older two-commit unlink.
	insertTestFile2Document(t, "stale", "file-1", "doc-1")
	if err := svc.LinkToDatasets(documentTestContext(t.Context()), request, "replace"); err != nil {
		t.Fatalf("recover historical dangling link: %v", err)
	}
	var count int64
	if err := db.Model(&entity.File2Document{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("dangling links remain: count=%d error=%v", count, err)
	}
}
