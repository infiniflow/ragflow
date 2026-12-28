package storage

import (
	"context"
	"testing"
)

func TestRoutingStorageSendsProfileBucketsToLocalDisk(t *testing.T) {
	ctx := context.Background()
	primary := NewMemoryStorage()
	local, err := NewFSStorage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	router := NewRoutingStorage(primary, map[string]Storage{"local": local}, func(_ context.Context, bucket string) (string, error) {
		if bucket == "ictihat" {
			return "local", nil
		}
		return "", nil
	})

	if err := router.Put(ctx, "ictihat", "karar.txt", []byte("disk")); err != nil {
		t.Fatal(err)
	}
	if err := router.Put(ctx, "office", "file.txt", []byte("cloud")); err != nil {
		t.Fatal(err)
	}

	if _, err := local.Get(ctx, "ictihat", "karar.txt"); err != nil {
		t.Fatalf("ictihat object missing from local disk: %v", err)
	}
	if _, err := primary.Get(ctx, "office", "file.txt"); err != nil {
		t.Fatalf("office object missing from default store: %v", err)
	}
	if _, err := primary.Get(ctx, "ictihat", "karar.txt"); err == nil {
		t.Fatal("ictihat object leaked into default store")
	}
}

func TestRoutingStorageRejectsUnknownProfile(t *testing.T) {
	router := NewRoutingStorage(NewMemoryStorage(), map[string]Storage{}, func(context.Context, string) (string, error) {
		return "missing", nil
	})
	if err := router.Put(context.Background(), "kb", "a.txt", []byte("x")); err == nil {
		t.Fatal("expected unknown profile to fail")
	}
}

func TestRoutingStoragePropagatesLookupError(t *testing.T) {
	router := NewRoutingStorage(NewMemoryStorage(), map[string]Storage{}, func(context.Context, string) (string, error) {
		return "", context.Canceled
	})
	if err := router.Put(context.Background(), "kb", "a.txt", []byte("x")); err == nil {
		t.Fatal("expected lookup error to fail the write")
	}
}
