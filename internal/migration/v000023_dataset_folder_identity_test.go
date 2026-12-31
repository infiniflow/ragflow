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

package migration

import (
	"testing"

	"ragflow/internal/entity"
)

func TestDatasetFolderIdentityRequiresConsistentOwnershipEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, folderName, owner, source, linkedDataset string
		ambiguous, bound                               bool
	}{
		{name: "owner and name bind", folderName: "Dataset", owner: "owner", source: "knowledgebase", bound: true},
		{name: "matching document link binds", folderName: "Dataset", owner: "owner", source: "knowledgebase", linkedDataset: "kb", bound: true},
		{name: "conflicting document link vetoes", folderName: "Dataset", owner: "owner", source: "knowledgebase", linkedDataset: "other"},
		{name: "link alone cannot bind", folderName: "Renamed", owner: "owner", source: "knowledgebase", linkedDataset: "kb"},
		{name: "different owner cannot bind", folderName: "Dataset", owner: "someone-else", source: "knowledgebase", linkedDataset: "kb"},
		{name: "local folder remains unbound", folderName: "Dataset", owner: "owner", linkedDataset: "kb"},
		{name: "ambiguous owner and name remain unbound", folderName: "Dataset", owner: "owner", source: "knowledgebase", ambiguous: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openMigrationTestDB(t)
			if err := db.AutoMigrate(&entity.File{}, &entity.File2Document{}, &entity.Document{}, &entity.Knowledgebase{}); err != nil {
				t.Fatal(err)
			}
			otherName := "Other"
			if tc.ambiguous {
				otherName = "Dataset"
			}
			for _, row := range []any{
				&entity.Knowledgebase{ID: "kb", TenantID: "tenant", UserID: "owner", CreatedBy: "owner", Name: "Dataset"},
				&entity.Knowledgebase{ID: "other", TenantID: "tenant", UserID: "owner", CreatedBy: "owner", Name: otherName},
				&entity.File{ID: "root", ParentID: "root", TenantID: "tenant", CreatedBy: "owner", Name: "/", Type: "folder"},
				&entity.File{ID: "kb-root", ParentID: "root", TenantID: "tenant", CreatedBy: "owner", Name: ".knowledgebase", Type: "folder", SourceType: "knowledgebase"},
				&entity.File{ID: "folder", ParentID: "kb-root", TenantID: "tenant", UserID: tc.owner, CreatedBy: tc.owner, Name: tc.folderName, Type: "folder", SourceType: tc.source},
			} {
				if err := db.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			if tc.linkedDataset != "" {
				fileID, docID, docName := "file", "doc", "file.txt"
				for _, row := range []any{
					&entity.File{ID: fileID, ParentID: "folder", TenantID: "tenant", CreatedBy: "owner", Name: "file.txt", Type: "document"},
					&entity.Document{ID: docID, KbID: tc.linkedDataset, Name: &docName, ParserConfig: entity.JSONMap{}},
					&entity.File2Document{ID: "link", FileID: &fileID, DocumentID: &docID},
				} {
					if err := db.Create(row).Error; err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := migrateDatasetFolderIdentity(t.Context(), db); err != nil {
				t.Fatal(err)
			}
			var folder entity.File
			if err := db.Where("id = ?", "folder").Take(&folder).Error; err != nil {
				t.Fatal(err)
			}
			if tc.bound {
				if folder.DatasetID == nil || *folder.DatasetID != "kb" {
					t.Fatalf("dataset identity = %v; want kb", folder.DatasetID)
				}
			} else if folder.DatasetID != nil {
				t.Fatalf("dataset identity = %q; want unbound", *folder.DatasetID)
			}
		})
	}
}
