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
	"testing"

	"ragflow/internal/common"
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

func TestRoutingStorageContextPlacementIsScoped(t *testing.T) {
	ctx := context.Background()
	primary, grouped := NewMemoryStorage(), NewMemoryStorage()
	router := NewRoutingStorage(primary, map[string]Storage{"local": grouped}, func(context.Context, string) (string, error) {
		return "", nil
	})
	cleanup := common.WithDatasetPlacement(ctx, "kb", "local")
	if err := router.Put(cleanup, "kb", "old.txt", []byte("old")); err != nil {
		t.Fatal(err)
	}
	if err := router.Put(ctx, "kb", "new.txt", []byte("new")); err != nil {
		t.Fatal(err)
	}
	if _, err := grouped.Get(ctx, "kb", "old.txt"); err != nil {
		t.Fatalf("cleanup placement was ignored: %v", err)
	}
	if _, err := primary.Get(ctx, "kb", "new.txt"); err != nil {
		t.Fatalf("live request followed the cleanup placement: %v", err)
	}
}
