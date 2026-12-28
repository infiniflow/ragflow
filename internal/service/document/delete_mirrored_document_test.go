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

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

// mirrorRows returns the file-manager rows created for one zero-copy source.
func mirrorRows(t *testing.T) []entity.File {
	t.Helper()
	var rows []entity.File
	if err := dao.DB.Where("source_type = ?", "filesystem/connector-1").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

// mirrorPathSet maps each mirror row's locator to its existence.
func mirrorPaths(rows []entity.File) map[string]bool {
	paths := make(map[string]bool, len(rows))
	for _, row := range rows {
		if row.SourceLocator != nil {
			paths[*row.SourceLocator] = true
		}
	}
	return paths
}

// Deleting a zero-copy document (the PRUNE task does this when a file leaves
// the disk) must also remove its File-manager mirror row and the mirror folders
// that no longer hold any document. Before the fix the mapping was dropped but
// the file row stayed (its source_type is not "knowledgebase"), and folders
// were never cleaned, so the file view kept showing the deleted file and folder.
func TestDeleteMirroredDocumentRemovesFileRowAndEmptyFolders(t *testing.T) {
	svc, _, kb := setupReferenceSyncTest(t)

	first := referenceUpsertInput(kb, "2024/Q4/report.md", "1000:11")
	first.SourceDocument.SemanticIdentifier = "report.md"
	if _, err := svc.Upsert(t.Context(), first); err != nil {
		t.Fatalf("upsert nested: %v", err)
	}
	// The dataset folder is created by the first write.
	rootFolder := folderOfDataset(t, kb.ID)
	second := referenceUpsertInput(kb, "2024/other.md", "2000:5")
	second.DocumentID = "doc-fs-2"
	second.SourceDocument.SourceID = "v1:1:3"
	second.SourceDocument.SemanticIdentifier = "other.md"
	if _, err := svc.Upsert(t.Context(), second); err != nil {
		t.Fatalf("upsert sibling: %v", err)
	}

	// Two file rows plus the folders 2024 and 2024/Q4.
	paths := mirrorPaths(mirrorRows(t))
	for _, want := range []string{"2024/Q4/report.md", "2024/other.md", "2024", "2024/Q4"} {
		if !paths[want] {
			t.Fatalf("mirror row %q missing after upsert: %v", want, paths)
		}
	}

	// Deleting the only document in 2024/Q4 removes the folder too, but 2024
	// still holds other.md and must stay.
	if err := svc.DeleteDocument(t.Context(), "doc-fs"); err != nil {
		t.Fatalf("delete nested document: %v", err)
	}
	paths = mirrorPaths(mirrorRows(t))
	if paths["2024/Q4/report.md"] {
		t.Fatal("deleted document's mirror file row survived")
	}
	if paths["2024/Q4"] {
		t.Fatal("empty folder 2024/Q4 survived")
	}
	if !paths["2024"] || !paths["2024/other.md"] {
		t.Fatalf("folder with another document was removed: %v", paths)
	}
	if mappings, err := dao.NewFile2DocumentDAO().GetByDocumentID(t.Context(), dao.DB, "doc-fs"); err != nil || len(mappings) != 0 {
		t.Fatalf("mappings of deleted document = %d (err=%v), want none", len(mappings), err)
	}

	// Deleting the last document removes the remaining folder, never the
	// dataset's own folder.
	if err := svc.DeleteDocument(t.Context(), "doc-fs-2"); err != nil {
		t.Fatalf("delete sibling document: %v", err)
	}
	if rows := mirrorRows(t); len(rows) != 0 {
		t.Fatalf("mirror rows left after deleting every document: %+v", rows)
	}
	var root entity.File
	if err := dao.DB.Where("id = ?", rootFolder).First(&root).Error; err != nil {
		t.Fatalf("dataset folder must remain: %v", err)
	}
}

// Rows left behind by removals made before the fix have no mapping any more.
// The prune-time sweep removes them and the folders they leave empty.
func TestPruneOrphanMirrorRowsRemovesLeftovers(t *testing.T) {
	svc, _, kb := setupReferenceSyncTest(t)
	if _, err := svc.Upsert(t.Context(), referenceUpsertInput(kb, "2024/Q4/report.md", "1000:11")); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	// Simulate the old removal: the mapping is gone, the document is gone, but
	// the mirrored file row and folders remain.
	if err := dao.DB.Where("document_id = ?", "doc-fs").Unscoped().Delete(&entity.File2Document{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Where("id = ?", "doc-fs").Unscoped().Delete(&entity.Document{}).Error; err != nil {
		t.Fatal(err)
	}
	if rows := mirrorRows(t); len(rows) == 0 {
		t.Fatal("setup did not leave the orphan mirror rows")
	}

	removed, err := dao.NewFileDAO().PruneOrphanMirrorRows(t.Context(), dao.DB, "filesystem/connector-1")
	if err != nil {
		t.Fatalf("prune orphan rows: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if rows := mirrorRows(t); len(rows) != 0 {
		t.Fatalf("mirror rows left after sweep: %+v", rows)
	}
}
