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
	"errors"
	"io"
	"os"
	"path/filepath"
	syncerconnector "ragflow/internal/syncer/connector"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/dao/localsource"
	"ragflow/internal/testutil"
)

func TestFilesystemIgnoreGitignoreSemanticsAndHidden(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		".env":                  "SECRET=1",
		"docs/keep.log":         "keep",
		"docs/drop.log":         "drop",
		"docs/sub/root-only.md": "sub",
		"docs/root-only.md":     "docs root-only",
		"root-only.md":          "root",
		"target/debug/app.log":  "build artifact",
		"node_modules/a/b.md":   "vendor",
		"important.log":         "important",
		".gitignore":            "*.log\n",
	}
	for rel, content := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// .ragflowignore overrides .gitignore via negation.
	if err := os.WriteFile(filepath.Join(root, ".ragflowignore"), []byte("!important.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A directory .gitignore rule with ** and anchored pattern.
	if err := os.WriteFile(filepath.Join(root, "docs", ".gitignore"), []byte("**/sub/\n/root-only.md\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	conn, err := NewFilesystemConnector(map[string]any{
		"root":          root,
		"root_identity": RootIdentity(root),
		"ignore":        DefaultFilesystemIgnore(),
	})
	if err != nil {
		t.Fatal(err)
	}
	// Read session documents.
	session, err := conn.OpenSync(context.Background(), syncerconnector.SyncRequest{ImportMode: "reference"})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	got := map[string]syncerconnector.SourceDocument{}
	for {
		b, err := session.NextBatch(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range b.Documents {
			got[d.Locator] = d
		}
	}

	// Only important.log (negated in .ragflowignore) survives logs & hidden rules;
	// root root-only.md survives because /root-only.md is anchored to docs/.
	for _, want := range []string{"important.log", "root-only.md"} {
		if _, ok := got[want]; !ok {
			t.Fatalf("%s should be indexed, got keys %v", want, keysOfDocs(got))
		}
	}
	for _, unwanted := range []string{
		".env", ".gitignore", ".ragflowignore",
		"docs/keep.log", "docs/drop.log", // *.log from root .gitignore (not negated here)
		"docs/sub/root-only.md", "docs/root-only.md",
		"target/debug/app.log", "node_modules/a/b.md",
	} {
		if _, ok := got[unwanted]; ok {
			t.Fatalf("unexpected indexed file %q; got %v", unwanted, keysOfDocs(got))
		}
	}
}

func keysOfDocs(m map[string]syncerconnector.SourceDocument) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestFilesystemSniffSkipLedgerAndCarryCache(t *testing.T) {
	root := t.TempDir()
	// Extensionless text and binary, video, oversized, .yaml config.
	mustWrite := func(rel string, data []byte) {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("README", []byte("plain text readme without extension"))
	mustWrite("blob.bin", []byte{0, 1, 2, 0, 0, 3, 0, 4})
	mustWrite("clip.mp4", []byte("fake video container"))
	mustWrite("config.yaml", []byte("key: value\n"))
	mustWrite("huge.md", []byte("0123456789012345678901234567890")) // 31 bytes

	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{
		Logger: testutil.NewDBLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	origDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = origDB })
	if err := localsource.EnsureSchema(context.Background(), db); err != nil {
		t.Fatal(err)
	}

	conn, err := NewFilesystemConnector(map[string]any{
		"root":               root,
		"root_identity":      RootIdentity(root),
		"max_document_bytes": 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := conn.OpenSync(context.Background(), syncerconnector.SyncRequest{
		ImportMode:  "reference",
		ConnectorID: "conn-sniff",
	})
	if err != nil {
		t.Fatal(err)
	}
	docs := map[string]syncerconnector.SourceDocument{}
	for {
		b, err := session.NextBatch(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range b.Documents {
			docs[d.Locator] = d
		}
	}
	session.Close()

	// README (36B) and huge.md (31B) exceed 20-byte limit -> oversized;
	// blob.dat -> binary; clip.mp4 -> video. Only config.yaml (12B) is admitted
	// and routed via .txt with its original DisplayName preserved.
	if _, ok := docs["config.yaml"]; !ok {
		t.Fatalf("config.yaml should be admitted via text sniff, got %v", keysOfDocs(docs))
	}
	cy := docs["config.yaml"]
	if cy.Extension != ".txt" || cy.DisplayName != "config.yaml" {
		t.Fatalf("yaml routing wrong: ext=%q display=%q", cy.Extension, cy.DisplayName)
	}
	if _, ok := docs["README"]; ok {
		t.Fatal("oversized README must not be emitted to sync runner")
	}

	// OpenPrune still includes every on-disk non-ignored SourceID so existing
	// docs for skipped files are not pruned.
	ps, err := conn.OpenPrune(context.Background(), syncerconnector.PruneRequest{ConnectorID: "conn-sniff"})
	if err != nil {
		t.Fatal(err)
	}
	pruneCount := 0
	for {
		b, err := ps.NextBatch(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		pruneCount += len(b.Documents)
	}
	if pruneCount != 5 {
		t.Fatalf("prune stream should include all 5 non-ignored files on disk, got %d", pruneCount)
	}

	total, byReason, _, err := localsource.SkipSummary(context.Background(), db, "conn-sniff")
	if err != nil {
		t.Fatal(err)
	}
	if total != 4 {
		t.Fatalf("skip ledger total = %d, want 4 byReason=%v", total, byReason)
	}
	if byReason[localsource.ReasonVideo] != 1 || byReason[localsource.ReasonBinary] != 1 || byReason[localsource.ReasonOversized] != 2 {
		t.Fatalf("unexpected skip reasons: %v", byReason)
	}

	// Second unchanged scan must report 0 newly-changed skips.
	entries, err := conn.scan(context.Background(), "conn-sniff")
	if err != nil || len(entries) != 5 {
		t.Fatalf("scan entries=%d err=%v", len(entries), err)
	}
}

func TestCarryDoubleConditionDetectsMtimePreservedWrite(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "note.md")
	if err := os.WriteFile(path, []byte("version-one!"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	d1, ok := carryStore.digestFor(root, "note.md", path, info)
	if !ok {
		t.Fatal("first hash failed")
	}

	// Same-size content write with mtime restored to the original timestamp.
	if err := os.WriteFile(path, []byte("version-two!"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	info2, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Without an event, (size, mtime, ino) matches -> Carry returns old digest.
	cached, ok := carryStore.digestFor(root, "note.md", path, info2)
	if !ok || cached != d1 {
		t.Fatalf("expected Carry cache hit on identical stat fingerprint, got %q ok=%v", cached, ok)
	}
	// Once watcher reports an event for the file (double condition #1 broken),
	// Carry must re-hash and see the new content.
	NotifyFilesystemChanged(root, path, false, false)
	fresh, ok := carryStore.digestFor(root, "note.md", path, info2)
	if !ok || fresh == d1 {
		t.Fatalf("expected dirty event to invalidate Carry digest, got %q (same as %q)", fresh, d1)
	}
}

func TestVerifiedFileReaderRejectsTornReads(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a.md")
	if err := os.WriteFile(p, []byte("original content that is long enough"), 0o644); err != nil {
		t.Fatal(err)
	}
	conn, err := NewFilesystemConnector(map[string]any{"root": root, "root_identity": RootIdentity(root)})
	if err != nil {
		t.Fatal(err)
	}
	file, info, clean, err := conn.openWithinRoot("a.md")
	if err != nil {
		t.Fatal(err)
	}
	abs, _ := conn.absolutePath(clean)
	vr := newVerifiedFileReader(file, abs, info)
	// Modify file in place while reader is open, before it reads to EOF.
	if err := os.WriteFile(p, []byte("modified content with a completely different size than original"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(vr)
	_ = file.Close()
	if !errors.Is(err, ErrSourceFileChangedDuringRead) {
		t.Fatalf("expected ErrSourceFileChangedDuringRead, got %v", err)
	}

	// Atomic replacement case: rename a new file over the path.
	f2, info2, _, err := conn.openWithinRoot("a.md")
	if err != nil {
		t.Fatal(err)
	}
	vr2 := newVerifiedFileReader(f2, abs, info2)
	tmp := filepath.Join(root, "a.md.tmp")
	if err := os.WriteFile(tmp, []byte("replacement via atomic rename"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, p); err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(vr2)
	_ = f2.Close()
	if !errors.Is(err, ErrSourceFileChangedDuringRead) {
		t.Fatalf("atomic replacement should be detected, got %v", err)
	}

	// Untouched file reads cleanly.
	f3, info3, _, err := conn.openWithinRoot("a.md")
	if err != nil {
		t.Fatal(err)
	}
	vr3 := newVerifiedFileReader(f3, abs, info3)
	data, err := io.ReadAll(vr3)
	_ = f3.Close()
	if err != nil || string(data) != "replacement via atomic rename" {
		t.Fatalf("clean read failed: %q %v", string(data), err)
	}
}
