package storage

import (
	"context"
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
