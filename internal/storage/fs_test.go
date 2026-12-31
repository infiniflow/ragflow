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

package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestFSStoragePutGetAndRejectTraversal(t *testing.T) {
	store, err := NewFSStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := store.Put(ctx, "kb1", "a/b.txt", []byte("karar")); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, "kb1", "a/b.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "karar" {
		t.Fatalf("got %q", got)
	}
	if err := store.Put(ctx, "kb1", "../escape.txt", []byte("x")); err == nil {
		t.Fatal("expected path traversal to fail")
	}
	if err := store.Put(ctx, "../kb", "a.txt", []byte("x")); err == nil {
		t.Fatal("expected invalid bucket to fail")
	}
	if err := store.Put(ctx, "kb1", "report.txt.tmp", []byte("keep")); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "kb1", "report.txt", []byte("next")); err != nil {
		t.Fatal(err)
	}
	kept, err := store.Get(ctx, "kb1", "report.txt.tmp")
	if err != nil {
		t.Fatal(err)
	}
	if string(kept) != "keep" {
		t.Fatalf("staging overwrite lost report.txt.tmp: %q", kept)
	}
}

func TestFSStorageAllowsInternalSymlinkWithRelativeRoot(t *testing.T) {
	root := t.TempDir()
	store, err := NewFSStorage(root)
	if err != nil {
		t.Fatal(err)
	}
	realDir := filepath.Join(root, "kb", "real")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realDir, "file.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "kb", "alias")
	if err := os.Symlink(realDir, alias); err != nil {
		t.Skip("symlink not permitted")
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relRoot, err := filepath.Rel(wd, root)
	if err != nil {
		t.Fatal(err)
	}
	relStore := &FSStorage{root: relRoot}
	got, err := relStore.Get(context.Background(), "kb", "alias/file.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "ok" {
		t.Fatalf("got %q", got)
	}
	_ = store
	_ = alias
}

func TestFSStorageRejectsMissingParentThroughEscapingSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	store, err := NewFSStorage(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "kb1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "kb1", "sync")); err != nil {
		t.Skip("symlink not permitted")
	}
	if err := store.Put(context.Background(), "kb1", "sync/src/.staged/tok/doc.txt", []byte("secret")); err == nil {
		t.Fatal("expected write through escaping symlink to fail")
	}
	if _, err := os.Stat(filepath.Join(outside, "src", ".staged", "tok", "doc.txt")); err == nil {
		t.Fatal("object was written outside the storage root")
	}
}

func openTestFS(t *testing.T) *FSStorage {
	t.Helper()
	store, err := NewFSStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestFSStorageAcceptsDotDotPrefixedFilename(t *testing.T) {
	store := openTestFS(t)
	if err := store.Put(context.Background(), "kb1", "..notes.txt", []byte("ok")); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(context.Background(), "kb1", "..notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "ok" {
		t.Fatalf("got %q", got)
	}
}

func TestFSStorageObjectExistsTreatsFileChildAsMissing(t *testing.T) {
	store := openTestFS(t)
	if err := store.Put(context.Background(), "kb1", "x", []byte("file")); err != nil {
		t.Fatal(err)
	}
	exists, err := store.ObjectExists(context.Background(), "kb1", "x/y")
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("expected x/y to be missing")
	}
}
