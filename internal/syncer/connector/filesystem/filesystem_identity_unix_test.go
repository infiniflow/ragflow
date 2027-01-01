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

//go:build desktop && !windows

package filesystem

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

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

	// A real, singly linked inode still wins: it is what keeps a rename from
	// re-parsing.
	real := fakeFileInfo{stat: &syscall.Stat_t{Dev: 1, Ino: 42, Nlink: 1}}
	if got := filesystemIdentity(real, "index.md"); got != "v1:1:42" {
		t.Fatalf("identity = %q, want v1:1:42", got)
	}
}

// Two hard links to one file are two path entries. Keying both by the inode
// would give them one document id and the second path would overwrite the first
// document. The identity must fall back to the path for both.
func TestFilesystemIdentitySeparatesHardLinks(t *testing.T) {
	dir := t.TempDir()
	original := filepath.Join(dir, "index.md")
	if err := os.WriteFile(original, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "linked.md")
	if err := os.Link(original, link); err != nil {
		t.Skipf("hard links unsupported here: %v", err)
	}
	first, err := os.Stat(original)
	if err != nil {
		t.Fatal(err)
	}
	second, err := os.Stat(link)
	if err != nil {
		t.Fatal(err)
	}
	a := filesystemIdentity(first, "index.md")
	b := filesystemIdentity(second, "linked.md")
	if a == b {
		t.Fatalf("hard links share identity %q; the second would overwrite the first", a)
	}
	if a != "path:index.md" || b != "path:linked.md" {
		t.Fatalf("hard-link identities = %q / %q", a, b)
	}
}
