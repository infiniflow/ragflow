//go:build desktop

//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package connector

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func newFilesystemTestRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "2024", "Q4"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "2024", "Q4", "report.md"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "todo.md"), []byte("todo"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func snapshotDocuments(t *testing.T, root string, importMode string) map[string]SourceDocument {
	t.Helper()
	connector, err := NewFilesystemConnector(map[string]any{"root": root})
	if err != nil {
		t.Fatal(err)
	}
	session, err := connector.OpenSync(context.Background(), SyncRequest{ImportMode: importMode})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	documents := map[string]SourceDocument{}
	for {
		batch, err := session.NextBatch(context.Background())
		if err == io.EOF {
			return documents
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, document := range batch.Documents {
			documents[document.Locator] = document
		}
	}
}

// A folder rename must not change any document's identity: that is what keeps
// the docID, its chunks and its parse results valid.
func TestFilesystemConnectorRenameKeepsIdentity(t *testing.T) {
	root := newFilesystemTestRoot(t)
	before := snapshotDocuments(t, root, "reference")
	if len(before) != 2 {
		t.Fatalf("documents = %d, want 2", len(before))
	}

	if err := os.Rename(filepath.Join(root, "2024"), filepath.Join(root, "archive")); err != nil {
		t.Fatal(err)
	}
	after := snapshotDocuments(t, root, "reference")
	if len(after) != 2 {
		t.Fatalf("documents = %d, want 2", len(after))
	}

	report := after["archive/Q4/report.md"]
	if report.SourceID == "" {
		t.Fatalf("renamed document has no source identity: %+v", report)
	}
	if before["2024/Q4/report.md"].SourceID != report.SourceID {
		t.Fatalf("identity changed across rename: %q -> %q",
			before["2024/Q4/report.md"].SourceID, report.SourceID)
	}
	if before["2024/Q4/report.md"].Fingerprint != report.Fingerprint {
		t.Fatalf("revision changed across rename: %q -> %q",
			before["2024/Q4/report.md"].Fingerprint, report.Fingerprint)
	}
	if before["2024/Q4/report.md"].Locator == report.Locator {
		t.Fatal("locator should change across rename")
	}
}

// A content change must change the revision, so the runner knows to re-read.
func TestFilesystemConnectorRevisionChangesWithContent(t *testing.T) {
	root := newFilesystemTestRoot(t)
	before := snapshotDocuments(t, root, "reference")["todo.md"]

	if err := os.WriteFile(filepath.Join(root, "todo.md"), []byte("todo, edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	after := snapshotDocuments(t, root, "reference")["todo.md"]

	if before.SourceID != after.SourceID {
		t.Fatalf("identity changed on edit: %q -> %q", before.SourceID, after.SourceID)
	}
	if before.Fingerprint == after.Fingerprint {
		t.Fatal("revision did not change after the content changed")
	}
}

// A reference binding asks the source for an address instead of bytes, so the
// scan never fetches a document; a copy binding still does.
func TestFilesystemConnectorReferenceModeSkipsFetch(t *testing.T) {
	root := newFilesystemTestRoot(t)

	reference := snapshotDocuments(t, root, "reference")["todo.md"]
	if reference.Locator != "todo.md" {
		t.Fatalf("locator = %q, want todo.md", reference.Locator)
	}
	if reference.FetchRef != nil {
		t.Fatal("a reference scan must not request the file contents")
	}

	copied := snapshotDocuments(t, root, "copy")["todo.md"]
	if copied.FetchRef == nil {
		t.Fatal("a copy scan must request the file contents")
	}
	if copied.Locator != "todo.md" {
		t.Fatalf("copied locator = %q, want todo.md", copied.Locator)
	}
}

// Prune must fail rather than report an empty source when a directory cannot be
// read: an empty snapshot would delete every document under it.
func TestFilesystemConnectorPruneFailsOnUnreadableDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not apply to root")
	}
	root := newFilesystemTestRoot(t)
	blocked := filepath.Join(root, "2024")
	if err := os.Chmod(blocked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0o755) })

	connector, err := NewFilesystemConnector(map[string]any{"root": root})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := connector.OpenPrune(context.Background(), PruneRequest{}); err == nil {
		t.Fatal("prune should fail when a directory cannot be read")
	}
}

// A locator from the database must never escape the root.
func TestFilesystemConnectorRejectsEscapingLocator(t *testing.T) {
	root := newFilesystemTestRoot(t)
	connector, err := NewFilesystemConnector(map[string]any{"root": root})
	if err != nil {
		t.Fatal(err)
	}
	for _, locator := range []string{"../outside.txt", "/etc/passwd", "", "..", "2024/../../outside.txt"} {
		if _, err := connector.absolutePath(locator); err == nil {
			t.Fatalf("locator %q should be rejected", locator)
		}
	}
	if _, err := connector.absolutePath("2024/Q4/report.md"); err != nil {
		t.Fatalf("valid locator rejected: %v", err)
	}
}

// Fetch reads the file behind a reference in copy mode.
func TestFilesystemConnectorFetchReadsFile(t *testing.T) {
	root := newFilesystemTestRoot(t)
	connector, err := NewFilesystemConnector(map[string]any{"root": root})
	if err != nil {
		t.Fatal(err)
	}
	document := snapshotDocuments(t, root, "copy")["todo.md"]
	if document.FetchRef == nil {
		t.Fatal("copy scan produced no fetch reference")
	}
	data, err := connector.Fetch(context.Background(), *document.FetchRef)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "todo" {
		t.Fatalf("fetched %q, want todo", data)
	}
}

// fakeFileInfo lets a test present the Stat_t a filesystem reports.
type fakeFileInfo struct{ stat *syscall.Stat_t }

func (f fakeFileInfo) Name() string       { return "index.md" }
func (f fakeFileInfo) Size() int64        { return 1 }
func (f fakeFileInfo) Mode() os.FileMode  { return 0o644 }
func (f fakeFileInfo) ModTime() time.Time { return time.Unix(0, 0) }
func (f fakeFileInfo) IsDir() bool        { return false }
func (f fakeFileInfo) Sys() interface{}   { return f.stat }

// A mount that reports inode 0 for every file must not give every document the
// same identity: the second file would overwrite the first and the dataset would
// show one document instead of two.
func TestFilesystemIdentityFallsBackWhenInodeIsZero(t *testing.T) {
	zero := fakeFileInfo{stat: &syscall.Stat_t{Dev: 1, Ino: 0}}
	a := filesystemIdentity(zero, "index.md")
	b := filesystemIdentity(zero, "folder/index.md")
	if a == b {
		t.Fatalf("identity collides for different paths: %q", a)
	}
	if a != "path:index.md" || b != "path:folder/index.md" {
		t.Fatalf("fallback identity = %q / %q", a, b)
	}

	// A real inode still wins: it is what keeps a rename from re-parsing.
	real := fakeFileInfo{stat: &syscall.Stat_t{Dev: 1, Ino: 42}}
	if got := filesystemIdentity(real, "index.md"); got != "v1:1:42" {
		t.Fatalf("identity = %q, want v1:1:42", got)
	}
}
