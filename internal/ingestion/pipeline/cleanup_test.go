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

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/cespare/xxhash/v2"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/ingestion/chunkcache"
	"ragflow/internal/ingestion/component/globals"
	"ragflow/internal/ingestion/mediacache"
)

type cleanupFakeStore struct {
	kv       map[string]string
	sets     map[string]map[string]bool
	ttl      map[string]time.Duration
	failRead map[string]bool
	bytes    map[string]int64
}

func newCleanupFakeStore() *cleanupFakeStore {
	return &cleanupFakeStore{
		kv:       map[string]string{},
		sets:     map[string]map[string]bool{},
		ttl:      map[string]time.Duration{},
		failRead: map[string]bool{},
		bytes:    map[string]int64{},
	}
}

func (f *cleanupFakeStore) Get(_ context.Context, key string) (string, error) {
	return f.kv[key], nil
}

func (f *cleanupFakeStore) Set(_ context.Context, key, value string, exp time.Duration) bool {
	f.kv[key] = value
	f.ttl[key] = exp
	return true
}

func (f *cleanupFakeStore) MediaPut(
	_ context.Context,
	mediaKey, digestKey, stateKey, digest, value string,
	manifestKey, manifestMember string,
	maxImages int,
	maxBytes int64,
	ttl time.Duration,
) (bool, bool, error) {
	if f.sets[digestKey][digest] {
		if f.kv[mediaKey] == "" {
			f.kv[mediaKey] = value
			f.ttl[mediaKey] = ttl
			f.ttl[digestKey] = ttl
			f.ttl[stateKey] = ttl
			if manifestKey != "" {
				if f.sets[manifestKey] == nil {
					f.sets[manifestKey] = map[string]bool{}
				}
				f.sets[manifestKey][manifestMember] = true
				f.ttl[manifestKey] = ttl
			}
		}
		return true, false, nil
	}
	if maxImages > 0 && len(f.sets[digestKey]) >= maxImages {
		return false, false, nil
	}
	if maxBytes > 0 && int64(len(value)) > maxBytes-f.bytes[stateKey] {
		return false, false, nil
	}
	f.kv[mediaKey] = value
	f.ttl[mediaKey] = ttl
	if manifestKey != "" {
		if f.sets[manifestKey] == nil {
			f.sets[manifestKey] = map[string]bool{}
		}
		f.sets[manifestKey][manifestMember] = true
		f.ttl[manifestKey] = ttl
	}
	if f.sets[digestKey] == nil {
		f.sets[digestKey] = map[string]bool{}
	}
	f.sets[digestKey][digest] = true
	f.bytes[stateKey] += int64(len(value))
	f.ttl[digestKey] = ttl
	f.ttl[stateKey] = ttl
	return true, true, nil
}

func (f *cleanupFakeStore) SAdd(_ context.Context, key, member string) bool {
	if f.sets[key] == nil {
		f.sets[key] = map[string]bool{}
	}
	f.sets[key][member] = true
	return true
}

func (f *cleanupFakeStore) SMembers(_ context.Context, key string) ([]string, error) {
	if f.failRead[key] {
		return nil, errors.New("kvrocks unavailable")
	}
	out := make([]string, 0, len(f.sets[key]))
	for member := range f.sets[key] {
		out = append(out, member)
	}
	sort.Strings(out)
	return out, nil
}

func (f *cleanupFakeStore) Delete(_ context.Context, key string) bool {
	delete(f.kv, key)
	delete(f.sets, key)
	delete(f.bytes, key)
	return true
}

func (f *cleanupFakeStore) DeleteMany(_ context.Context, keys ...string) bool {
	for _, k := range keys {
		delete(f.kv, k)
		delete(f.sets, k)
		delete(f.bytes, k)
	}
	return true
}

func (f *cleanupFakeStore) Expire(_ context.Context, key string, exp time.Duration) bool {
	f.ttl[key] = exp
	return true
}

func cleanupTaskContext(taskID string) context.Context {
	ctx := runtime.WithState(context.Background(), runtime.NewCanvasState("", ""))
	globals.SetTaskID(ctx, taskID)
	return ctx
}

func mediaManifestKey(taskID string) string {
	return fmt.Sprintf("mc:manifest:%x", xxhash.Sum64String(taskID))
}

func TestPurgeTaskStateWithBackendPurgesOnlyMediaCache(t *testing.T) {
	backend := newCleanupFakeStore()
	ctx := cleanupTaskContext("task-1")
	chunkcache.Set(ctx, backend, "kc:parser:doc-1", "parser payload")
	chunkcache.Set(ctx, backend, "kc:parser-img:doc-1", "image bytes")
	if _, err := mediacache.New(backend, "task-1").Put(ctx, "html", "image/png", []byte("hello")); err != nil {
		t.Fatalf("seed media cache: %v", err)
	}

	if err := purgeTaskStateWithBackend(ctx, backend, "task-1"); err != nil {
		t.Fatalf("purgeTaskStateWithBackend: %v", err)
	}
	if backend.kv["kc:parser:doc-1"] != "parser payload" || backend.kv["kc:parser-img:doc-1"] != "image bytes" {
		t.Fatalf("reusable parser cache entries were purged: %v", backend.kv)
	}
	if _, exists := backend.sets["kc:manifest:task-1"]; exists {
		t.Fatal("reusable cache wrote a task manifest")
	}
	for key := range backend.kv {
		if strings.HasPrefix(key, "mc:") {
			t.Fatalf("media value %s survived purge", key)
		}
	}
	for key := range backend.sets {
		if strings.HasPrefix(key, "mc:") {
			t.Fatalf("media manifest %s survived purge", key)
		}
	}
}

func TestPurgeTaskStateWithBackendReturnsMediaErrors(t *testing.T) {
	backend := newCleanupFakeStore()
	ctx := cleanupTaskContext("task-1")
	chunkcache.Set(ctx, backend, "kc:parser:doc-1", "parser payload")
	if _, err := mediacache.New(backend, "task-1").Put(ctx, "html", "image/png", []byte("hello")); err != nil {
		t.Fatalf("seed media cache: %v", err)
	}
	backend.failRead[mediaManifestKey("task-1")] = true

	err := purgeTaskStateWithBackend(ctx, backend, "task-1")
	if err == nil || !strings.Contains(err.Error(), "mediacache") {
		t.Fatalf("error = %v, want media manifest failure", err)
	}
	if backend.kv["kc:parser:doc-1"] != "parser payload" {
		t.Fatal("media purge failure removed reusable parser cache")
	}
}

func TestPurgeTaskStateWithBackendRejectsEmptyTaskID(t *testing.T) {
	backend := newCleanupFakeStore()
	if err := purgeTaskStateWithBackend(context.Background(), backend, ""); err == nil {
		t.Fatal("purge accepted an empty task id")
	}
	if len(backend.kv) != 0 || len(backend.sets) != 0 {
		t.Fatal("empty task id touched backend state")
	}
}
