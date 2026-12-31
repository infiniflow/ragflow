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

package filesystem

import (
	"context"
	"io"
	"os"
	"path/filepath"
	syncerconnector "ragflow/internal/syncer/connector"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"

	"ragflow/internal/testutil"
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

func snapshotDocuments(t *testing.T, root string, importMode string) map[string]syncerconnector.SourceDocument {
	t.Helper()
	connector, err := NewFilesystemConnector(map[string]any{"root": root, "root_identity": RootIdentity(root)})
	if err != nil {
		t.Fatal(err)
	}
	session, err := connector.OpenSync(context.Background(), syncerconnector.SyncRequest{ImportMode: importMode})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	documents := map[string]syncerconnector.SourceDocument{}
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

	connector, err := NewFilesystemConnector(map[string]any{"root": root, "root_identity": RootIdentity(root)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := connector.OpenPrune(context.Background(), syncerconnector.PruneRequest{}); err == nil {
		t.Fatal("prune should fail when a directory cannot be read")
	}
}

// A locator from the database must never escape the root.
func TestFilesystemConnectorRejectsEscapingLocator(t *testing.T) {
	root := newFilesystemTestRoot(t)
	connector, err := NewFilesystemConnector(map[string]any{"root": root, "root_identity": RootIdentity(root)})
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
	connector, err := NewFilesystemConnector(map[string]any{"root": root, "root_identity": RootIdentity(root)})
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

// A symlinked root must be canonicalized: WalkDir does not descend into a
// symlinked root, so storing the link as-is silently indexed nothing.
func TestFilesystemConnectorCanonicalizesSymlinkRoot(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "real")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "note.md"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unsupported here: %v", err)
	}
	connector, err := NewFilesystemConnector(map[string]any{
		"root":          link,
		"root_identity": RootIdentity(target),
	})
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	if connector.root != canonical {
		t.Fatalf("connector root = %q, want canonical %q", connector.root, canonical)
	}
	session, err := connector.OpenSync(context.Background(), syncerconnector.SyncRequest{ImportMode: "reference"})
	if err != nil {
		t.Fatalf("open sync: %v", err)
	}
	defer func() { _ = session.Close() }()
	batch, err := session.NextBatch(context.Background())
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
	if len(batch.Documents) != 1 || batch.Documents[0].Locator != "note.md" {
		t.Fatalf("documents from symlink root = %+v", batch.Documents)
	}
}

// A symlink component inside the root that points outside must not be followed
// when reading by locator.
func TestFilesystemConnectorRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ok.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	escape := filepath.Join(root, "escape.txt")
	if err := os.Symlink(secret, escape); err != nil {
		t.Skipf("symlink unsupported here: %v", err)
	}
	connector, err := NewFilesystemConnector(map[string]any{
		"root":          root,
		"root_identity": RootIdentity(root),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := connector.openWithinRoot("escape.txt"); err == nil {
		t.Fatal("openWithinRoot followed a symlink out of the root")
	}
	if _, err := connector.Fetch(context.Background(), syncerconnector.FetchReference{Key: mustJSON(filesystemFetchReference{Path: "escape.txt"})}); err == nil {
		t.Fatal("Fetch followed a symlink out of the root")
	}
	if data, err := connector.Fetch(context.Background(), syncerconnector.FetchReference{Key: mustJSON(filesystemFetchReference{Path: "ok.txt"})}); err != nil || string(data) != "ok" {
		t.Fatalf("ordinary file fetch = %q, %v", data, err)
	}
}

// Leading and trailing spaces are part of a file name on Unix; the locator
// must be stored and opened verbatim, not trimmed into another path.
func TestFilesystemConnectorPreservesWhitespaceLocator(t *testing.T) {
	root := newFilesystemTestRoot(t)
	spaced := filepath.Join(root, " report.md")
	if err := os.WriteFile(spaced, []byte("spaced"), 0o644); err != nil {
		t.Fatal(err)
	}
	connector, err := NewFilesystemConnector(map[string]any{
		"root":          root,
		"root_identity": RootIdentity(root),
	})
	if err != nil {
		t.Fatal(err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	absolute, err := connector.absolutePath(" report.md")
	if err != nil {
		t.Fatalf("absolutePath: %v", err)
	}
	if absolute != filepath.Join(resolvedRoot, " report.md") {
		t.Fatalf("absolutePath = %q, want %q", absolute, spaced)
	}
	data, err := connector.Fetch(context.Background(), syncerconnector.FetchReference{Key: mustJSON(filesystemFetchReference{Path: " report.md"})})
	if err != nil {
		t.Fatalf("fetch spaced file: %v", err)
	}
	if string(data) != "spaced" {
		t.Fatalf("fetched %q, want spaced", data)
	}
	if _, err := connector.absolutePath("   "); err != nil {
		// Whitespace-only path is still a name, not an empty locator.
		t.Logf("whitespace-only absolutePath: %v", err)
	}
	if _, err := connector.absolutePath(""); err == nil {
		t.Fatal("empty locator must be rejected")
	}
}

// Runtime scans must fail closed when the source has no recorded volume
// identity, while validating an unsaved form only needs an identifiable volume.
func TestFilesystemConnectorRequiresRecordedVolumeIdentity(t *testing.T) {
	root := t.TempDir()
	unsaved, err := NewFilesystemConnector(map[string]any{"root": root})
	if err != nil {
		t.Fatal(err)
	}
	if err := unsaved.Validate(context.Background()); err != nil {
		t.Fatalf("validate unsaved config: %v", err)
	}
	if _, err := unsaved.OpenSync(context.Background(), syncerconnector.SyncRequest{ImportMode: "reference"}); err == nil || !strings.Contains(err.Error(), "volume identity") {
		t.Fatalf("OpenSync without recorded identity = %v, want volume identity error", err)
	}
}

// The watcher uses the same option parsing and ignore matcher as the scanner.
func TestFilesystemWatchOptionsAndIgnoreMatcher(t *testing.T) {
	recursive, ignore, _, _ := SourceRules(map[string]any{
		"recursive": false,
		"ignore":    ".git, *.tmp",
	})
	if recursive {
		t.Fatal("recursive=false parsed as true")
	}
	if len(ignore) != 2 || ignore[0] != ".git" || ignore[1] != "*.tmp" {
		t.Fatalf("ignore = %v", ignore)
	}
	if defaultRecursive, _, _, _ := SourceRules(map[string]any{}); !defaultRecursive {
		t.Fatal("missing recursive must default to true")
	}
	m := CompileFilesystemIgnore(ignore, false, false, "")
	if ig, _ := m.Ignored("node_modules/.git", ".git", true); !ig {
		t.Fatal("ignored directory name was not matched")
	}
	if ig, _ := m.Ignored("scratch.tmp", "scratch.tmp", false); !ig {
		t.Fatal("ignored glob was not matched")
	}
	if ig, _ := m.Ignored("2024/report.md", "report.md", false); ig {
		t.Fatal("ordinary path matched an ignore pattern")
	}
}

// The connector row is the single source of the volume identity: loading a
// source from the database fills the identity into the parsed config even when
// the user-editable config has no copy.
func TestLoadFilesystemConnectorUsesColumnRootIdentity(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{
		Logger: testutil.NewDBLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&entity.Connector{}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	identity := RootIdentity(root)
	if identity == "" {
		t.Skip("temp directory has no identifiable volume")
	}
	if err := db.Create(&entity.Connector{
		ID: "conn-db", TenantID: "tenant-1", UserID: "user-1", Name: "notes",
		Source: "filesystem", InputType: "local", RootIdentity: identity,
		Config: entity.ConnectorConfig{"root": root},
	}).Error; err != nil {
		t.Fatal(err)
	}
	original := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = original })

	connector, err := loadFilesystemConnector(context.Background(), "filesystem/conn-db")
	if err != nil {
		t.Fatalf("load connector: %v", err)
	}
	if connector.rootIdentity != identity {
		t.Fatalf("connector identity = %q, want column value %q", connector.rootIdentity, identity)
	}
	if err := connector.checkVolume(); err != nil {
		t.Fatalf("check volume after column load: %v", err)
	}
}

func TestFilesystemConnectorOpenSyncIgnoresStaleResumeCursor(t *testing.T) {
	root := newFilesystemTestRoot(t)
	connector, err := NewFilesystemConnector(map[string]any{"root": root, "root_identity": RootIdentity(root)})
	if err != nil {
		t.Fatal(err)
	}
	// Resume cursor points past every file on disk ("todo.md" sorts last). A retry
	// must still enumerate from the start so files added behind the cursor during
	// a failed attempt are not skipped until the next periodic cycle.
	session, err := connector.OpenSync(context.Background(), syncerconnector.SyncRequest{
		ImportMode: "reference",
		Resume:     &syncerconnector.SyncCheckpoint{Cursor: "todo.md"},
		WindowEnd:  time.Now().Add(-time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()

	got := map[string]bool{}
	for {
		batch, err := session.NextBatch(context.Background())
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, doc := range batch.Documents {
			got[doc.Locator] = true
		}
	}
	if len(got) != 2 || !got["todo.md"] || !got["2024/Q4/report.md"] {
		t.Fatalf("resumed OpenSync emitted %v, want all 2 files from the start", got)
	}
}
