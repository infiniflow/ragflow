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
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	syncerconnector "ragflow/internal/syncer/connector"
	"strings"
	"testing"
	"time"
)

func TestNonRecursiveScanAndPreviewKeepRootFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "root.md"), []byte("root body"), 0o644)
	os.WriteFile(filepath.Join(root, "sub", "nested.md"), []byte("nested body"), 0o644)

	cfg := map[string]any{
		"root": root, "root_identity": RootIdentity(root), "recursive": false,
		"respect_gitignore": false, "ignore": []string{},
	}
	conn, err := NewFilesystemConnector(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	pv, err := conn.PreviewScan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if pv.FileCount != 1 || pv.TotalBytes != int64(len("root body")) {
		t.Fatalf("nonrecursive preview = files %d bytes %d, want 1 / %d", pv.FileCount, pv.TotalBytes, len("root body"))
	}

	sess, err := conn.OpenSync(ctx, syncerconnector.SyncRequest{ImportMode: "reference", ConnectorID: "conn-nr"})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	var emitted []string
	for {
		b, err := sess.NextBatch(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range b.Documents {
			emitted = append(emitted, d.Locator)
		}
	}
	if len(emitted) != 1 || emitted[0] != "root.md" {
		t.Fatalf("nonrecursive sync emitted %v, want [root.md]", emitted)
	}

	psess, err := conn.OpenPrune(ctx, syncerconnector.PruneRequest{ConnectorID: "conn-nr"})
	if err != nil {
		t.Fatal(err)
	}
	defer psess.Close()
	var pruneSourceIDs []string
	for {
		b, err := psess.NextBatch(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range b.Documents {
			pruneSourceIDs = append(pruneSourceIDs, d.SourceID)
		}
	}
	// Prune session retains root.md and does not invent nested entries.
	if len(pruneSourceIDs) != 1 {
		t.Fatalf("prune source IDs = %v, want only root-level file identity", pruneSourceIDs)
	}
}

func TestLeadingSlashAnchoredBeforeTrim(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "docs"), 0o755)
	os.WriteFile(filepath.Join(root, ".gitignore"), []byte("/root-only.md\n"), 0o644)
	os.WriteFile(filepath.Join(root, "docs", ".gitignore"), []byte("/sub-only.md\n"), 0o644)

	m := CompileFilesystemIgnore([]string{}, true, false, root)
	if ig, _ := m.Ignored("root-only.md", "root-only.md", false); !ig {
		t.Fatal("/root-only.md should match root-only.md")
	}
	for _, rel := range []string{"docs/root-only.md", "docs/sub/root-only.md", "x/root-only.md"} {
		if ig, _ := m.Ignored(rel, "root-only.md", false); ig {
			t.Fatalf("/root-only.md must NOT match nested %s", rel)
		}
	}
	if ig, _ := m.Ignored("docs/sub-only.md", "sub-only.md", false); !ig {
		t.Fatal("docs/.gitignore /sub-only.md should match docs/sub-only.md")
	}
	if ig, _ := m.Ignored("docs/deep/sub-only.md", "sub-only.md", false); ig {
		t.Fatal("docs/.gitignore /sub-only.md must NOT match docs/deep/sub-only.md")
	}
}

func TestGlobstarMemoBoundsComplexity(t *testing.T) {
	pat := strings.Repeat("**/", 40) + "not-present"
	p := strings.Split(pat, "/")
	segs := strings.Split(strings.Repeat("d/", 40)+"a.md", "/")
	start := time.Now()
	got := matchFSIgnoreSegments(p, segs)
	elapsed := time.Since(start)
	if got {
		t.Fatal("pattern should not match")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("globstar match took %s (>2s budget), combinatorial blowup remains", elapsed)
	}
}

func TestIgnoreFileSizeCapAndCloudAttrs(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, ".gitignore")
	if err := os.WriteFile(big, bytes.Repeat([]byte("x"), 2<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	data, ok := readIgnoreFileBounded(big, maxFSIgnoreFileBytes)
	if !ok || int64(len(data)) > maxFSIgnoreFileBytes {
		t.Fatalf("bounded read returned ok=%v len=%d, want ok=true and <= %d", ok, len(data), maxFSIgnoreFileBytes)
	}
	// Special character device must never be opened as a blocking stream.
	if data, ok := readIgnoreFileBounded("/dev/zero", 1024); ok || len(data) > 0 {
		t.Fatalf("/dev/zero must be rejected as non-regular file")
	}

	if !isWindowsCloudPlaceholderAttrs(0x00400000) || !isWindowsCloudPlaceholderAttrs(0x00001000) {
		t.Fatal("Windows recall/offline attributes should be detected as cloud placeholders")
	}
	if isWindowsCloudPlaceholderAttrs(0x80) {
		t.Fatal("ordinary FILE_ATTRIBUTE_NORMAL file must not be treated as cloud placeholder")
	}
	if isTransientSourceFileLockErr(os.ErrPermission) {
		t.Fatal("blanket permission error must not be classified as a transient lock")
	}
}

func TestDataDirSelfExclusionInScanAndPreview(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "engine-data")
	os.MkdirAll(dataDir, 0o755)
	os.WriteFile(filepath.Join(dataDir, "metadata.db"), []byte("sqlite"), 0o644)
	os.WriteFile(filepath.Join(root, "user.md"), []byte("user content"), 0o644)

	SetFilesystemInternalDataDir(dataDir)
	t.Cleanup(func() { SetFilesystemInternalDataDir("") })

	if !FilesystemPathIsDataDir(dataDir) || FilesystemPathIsDataDir(root) {
		t.Fatal("FilesystemPathIsDataDir misclassified paths")
	}
	conn, err := NewFilesystemConnector(map[string]any{
		"root": root, "root_identity": RootIdentity(root), "respect_gitignore": false, "allow_hidden": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	pv, err := conn.PreviewScan(context.Background())
	if err != nil || pv.FileCount != 1 {
		t.Fatalf("preview with data-dir inside root got count=%d err=%v (metadata.db must be excluded even with allow_hidden)", pv.FileCount, err)
	}
}

func TestCompleteIgnoreLinesWithinLimitDropsPartialLine(t *testing.T) {
	// Cut mid-rule: second line "*.partial" is cut after "*.par".
	data := []byte("*.log\n*.par")
	got := string(completeIgnoreLinesWithinLimit(data, 10))
	if got != "*.log\n" {
		t.Fatalf("cutoff kept partial rule or lost complete rule: %q", got)
	}
	// Data that fits unchanged:
	fits := []byte("*.log\n*.tmp")
	if string(completeIgnoreLinesWithinLimit(fits, 64)) != string(fits) {
		t.Fatal("data within limit must be returned unchanged")
	}
	// Single long line with no newline before cutoff -> nothing kept.
	if len(completeIgnoreLinesWithinLimit([]byte("abcdefghij"), 5)) != 0 {
		t.Fatal("cutoff without any complete newline-terminated line must return empty")
	}
}

func TestBoundedIgnoreFileDropsOversizedPartialRule(t *testing.T) {
	root := t.TempDir()
	// Complete rule first, then comment lines stopping <100 bytes below limit,
	// then a 120+ char rule name that is guaranteed to cross the byte cutoff.
	body := []byte("*.log\n")
	for len(body) <= int(maxFSIgnoreFileBytes)-100 {
		body = append(body, "# pad pad\n"...)
	}
	partialName := "exact-" + strings.Repeat("p", 120) + "-end.txt"
	body = append(body, partialName+"\n"...)
	if int64(len(body)) <= maxFSIgnoreFileBytes {
		t.Fatalf("test file did not exceed limit: %d", len(body))
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	data, ok := readIgnoreFileBounded(filepath.Join(root, ".gitignore"), maxFSIgnoreFileBytes)
	if !ok || int64(len(data)) > maxFSIgnoreFileBytes || len(data) == 0 || data[len(data)-1] != '\n' {
		t.Fatalf("bounded read must return complete newline-terminated lines within limit: ok=%v len=%d", ok, len(data))
	}
	m := CompileFilesystemIgnore([]string{}, true, false, root)
	if ig, _ := m.Ignored("keep.log", "keep.log", false); !ig {
		t.Fatal("complete rule before cutoff was not applied")
	}
	if ig, _ := m.Ignored(partialName, partialName, false); ig {
		t.Fatal("partial fixed-name rule past byte limit was compiled")
	}
}
