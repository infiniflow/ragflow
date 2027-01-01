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

//go:build desktop

package document

import (
	"context"
	"io"
	"os"
	"path/filepath"
	fsconnector "ragflow/internal/syncer/connector/filesystem"
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"

	"ragflow/internal/service"
	syncerconnector "ragflow/internal/syncer/connector"
)

// writeTree creates the exact layout users hit: a file at the root and a file
// with the same base name one folder down.
func writeTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.md"), []byte("# root"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "folder", "index.md"), []byte("# nested"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// drainReferences scans the tree the same way the runner does and returns the
// reference upsert inputs, keyed by their document id.
func drainReferences(t *testing.T, kb *entity.Knowledgebase, root string) map[string]service.DocumentUpsertInput {
	t.Helper()
	connector, err := fsconnector.NewFilesystemConnector(map[string]any{"root": root, "root_identity": fsconnector.RootIdentity(root)})
	if err != nil {
		t.Fatal(err)
	}
	session, err := connector.OpenSync(context.Background(), syncerconnector.SyncRequest{ImportMode: entity.ImportModeReference})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()

	inputs := map[string]service.DocumentUpsertInput{}
	for {
		batch, err := session.NextBatch(context.Background())
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, document := range batch.Documents {
			docID := service.Hash128(kb.ID + ":" + "conn-1" + ":" + document.SourceID)
			inputs[docID] = service.DocumentUpsertInput{
				TaskContext: service.SyncTaskContext{
					Knowledgebase: *kb,
					Connector:     entity.Connector{ID: "conn-1", UserID: "user-1", TenantID: "tenant-1"},
				},
				SourceType:     "filesystem/conn-1",
				DocumentID:     docID,
				ImportMode:     entity.ImportModeReference,
				AutoParse:      false,
				SourceDocument: document,
			}
		}
	}
	return inputs
}

// Two files with the same base name in different folders are two documents. If
// the sink keys anything by name, or the list joins collapse a row, only one of
// them survives — which is exactly the reported symptom.
func TestReferenceSyncKeepsSameNameInDifferentFolders(t *testing.T) {
	svc, _, kb := setupReferenceSyncTest(t)
	root := writeTree(t)

	inputs := drainReferences(t, kb, root)
	if len(inputs) != 2 {
		t.Fatalf("scan produced %d documents, want 2", len(inputs))
	}
	for _, input := range inputs {
		if _, err := svc.Upsert(t.Context(), input); err != nil {
			t.Fatalf("upsert %s (%s): %v", input.DocumentID, input.SourceDocument.Locator, err)
		}
	}

	docs, total, err := svc.ListDocumentsByDatasetIDWithOptions(t.Context(), dao.DocumentListOptions{KbID: kb.ID}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(docs) != 2 {
		t.Fatalf("dataset lists %d documents (total %d), want 2", len(docs), total)
	}

	byLocator := map[string]*entity.DocumentListItem{}
	for _, doc := range docs {
		if doc.SourceLocator == nil {
			t.Fatalf("document %s has no source locator", doc.ID)
		}
		byLocator[*doc.SourceLocator] = doc
	}
	for _, locator := range []string{"index.md", "folder/index.md"} {
		doc, ok := byLocator[locator]
		if !ok {
			t.Fatalf("no document for %q; got %v", locator, byLocator)
		}
		if doc.Name == nil || *doc.Name != "index.md" {
			t.Fatalf("%s displays as %v, want index.md", locator, doc.Name)
		}
		if doc.SourceDir == nil || (*doc.SourceDir != "" && *doc.SourceDir != "folder") {
			t.Fatalf("%s source dir = %v", locator, doc.SourceDir)
		}
	}

	// The root listing must hold exactly the root file, and the folder listing
	// exactly the nested one: this is what the dataset page browses.
	rootPath := ""
	rootDocs, rootTotal, err := svc.ListDocumentsByDatasetIDWithOptions(t.Context(), dao.DocumentListOptions{
		KbID: kb.ID, ParentPath: &rootPath,
	}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if rootTotal != 1 || len(rootDocs) != 1 || rootDocs[0].SourceLocator == nil || *rootDocs[0].SourceLocator != "index.md" {
		t.Fatalf("root listing = %d docs (total %d), want only index.md", len(rootDocs), rootTotal)
	}

	folderPath := "folder"
	folderDocs, folderTotal, err := svc.ListDocumentsByDatasetIDWithOptions(t.Context(), dao.DocumentListOptions{
		KbID: kb.ID, ParentPath: &folderPath,
	}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if folderTotal != 1 || len(folderDocs) != 1 || folderDocs[0].SourceLocator == nil || *folderDocs[0].SourceLocator != "folder/index.md" {
		t.Fatalf("folder listing = %d docs (total %d), want only folder/index.md", len(folderDocs), folderTotal)
	}

	folders, err := svc.ListSourceDirectories(t.Context(), kb.ID, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != 1 || folders[0].Path != "folder" || folders[0].Total != 1 {
		t.Fatalf("root folders = %+v, want one folder named folder", folders)
	}
}
