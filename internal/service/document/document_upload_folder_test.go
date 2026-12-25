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

	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

func TestUploadEmptyDocumentUsesDatasetTenantForFolders(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-upload", "team-1", 0, 0, 0)
	kb := &entity.Knowledgebase{ID: "kb-upload", TenantID: "team-1", ParserID: "manual"}
	member := &entity.UserTenant{
		ID: "ut-1", UserID: "member-1", TenantID: kb.TenantID,
		Role: "normal", Status: sptr(entity.TenantMembershipStatusJoined),
	}
	if err := db.Create(member).Error; err != nil {
		t.Fatal(err)
	}
	ctx := permission.WithIdentity(t.Context(), member.UserID, kb.TenantID)
	if _, _, err := testDocumentService(t).UploadEmptyDocument(ctx, kb, "draft.md"); err != nil {
		t.Fatal(err)
	}
	var folder entity.File
	if err := db.Where("name = ? AND type = ?", knowledgebaseFolderName, "folder").Take(&folder).Error; err != nil {
		t.Fatal(err)
	}
	if folder.TenantID != kb.TenantID {
		t.Fatalf("dataset root tenant = %q, want %q", folder.TenantID, kb.TenantID)
	}
}

func TestEnsureKBFolderUsesCurrentName(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "create"
		if existing {
			name = "reuse"
		}
		t.Run(name, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertTestKB(t, "kb-upload", "tenant-1", 0, 0, 0)
			if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-upload").Update("name", "Renamed").Error; err != nil {
				t.Fatal(err)
			}
			svc := testDocumentService(t)
			stale := &entity.Knowledgebase{ID: "kb-upload", TenantID: "tenant-1", Name: "Original"}
			var originalID string
			if existing {
				folder, err := svc.ensureKBFolder(t.Context(), stale, "tenant-1")
				if err != nil {
					t.Fatal(err)
				}
				originalID = folder.ID
			}
			folder, err := svc.ensureKBFolder(t.Context(), stale, "tenant-1")
			if err != nil {
				t.Fatal(err)
			}
			if folder.Name != "Renamed" || (existing && folder.ID != originalID) {
				t.Fatalf("unexpected folder: %+v", folder)
			}
			var count int64
			if err := db.Model(&entity.File{}).Where("name = ?", "Original").Count(&count).Error; err != nil || count != 0 {
				t.Fatalf("old folders=%d err=%v", count, err)
			}
		})
	}
}

func TestEnsureKBFolderRollsBackCreatedParents(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-upload", "tenant-1", 0, 0, 0)
	if err := db.Exec(`CREATE TRIGGER reject_dataset_folder BEFORE INSERT ON file WHEN NEW.name = 'Rejected' BEGIN SELECT RAISE(ABORT, 'reject folder'); END`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-upload").Update("name", "Rejected").Error; err != nil {
		t.Fatal(err)
	}
	kb := &entity.Knowledgebase{ID: "kb-upload", TenantID: "tenant-1", Name: "Rejected"}
	if _, err := testDocumentService(t).ensureKBFolder(t.Context(), kb, "tenant-1"); err == nil {
		t.Fatal("expected folder creation failure")
	}
	var count int64
	if err := db.Model(&entity.File{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("partial folders=%d err=%v", count, err)
	}
}
