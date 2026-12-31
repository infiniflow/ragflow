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

package models

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCacheDoCachesRawResponseAndCounts(t *testing.T) {
	cache := NewModelCache(NewMemoryBackend(), WithModelCacheTTL(time.Hour), WithModelCacheMaxEntries(100))
	before := SnapshotModelCacheStats()
	key := ModelCacheKey("test", "prompt")
	calls := 0
	load := func(context.Context) (string, bool, error) {
		calls++
		return "raw response", true, nil
	}
	first, err := cache.Do(t.Context(), key, load)
	if err != nil || first != "raw response" || calls != 1 {
		t.Fatalf("first Do = (%q, %v), calls=%d", first, err, calls)
	}
	second, err := cache.Do(t.Context(), key, load)
	if err != nil || second != "raw response" || calls != 1 {
		t.Fatalf("second Do = (%q, %v), calls=%d", second, err, calls)
	}
	delta := SnapshotModelCacheStats().Sub(before)
	if delta.Misses != 1 || delta.Hits != 1 || delta.Writes != 1 {
		t.Fatalf("stats delta = %+v, want misses=1 hits=1 writes=1", delta)
	}
}

func TestCacheDoDoesNotStoreUncacheableValue(t *testing.T) {
	cache := NewModelCache(NewMemoryBackend(), WithModelCacheTTL(time.Hour))
	key := ModelCacheKey("test", "uncacheable")
	calls := 0
	load := func(context.Context) (string, bool, error) {
		calls++
		if calls == 1 {
			return "bad json", false, nil
		}
		return "good", true, nil
	}
	if got, _ := cache.Do(t.Context(), key, load); got != "bad json" {
		t.Fatalf("first value = %q", got)
	}
	if got, _ := cache.Do(t.Context(), key, load); got != "good" {
		t.Fatalf("second value = %q", got)
	}
	if got, _ := cache.Do(t.Context(), key, load); got != "good" || calls != 2 {
		t.Fatalf("third value = %q calls=%d, want cached good with 2 calls", got, calls)
	}
}

func TestCacheDoCoalescesConcurrentLoads(t *testing.T) {
	cache := NewModelCache(NewMemoryBackend(), WithModelCacheTTL(time.Hour))
	key := ModelCacheKey("test", "singleflight")
	var calls atomic.Int64
	started := make(chan struct{})
	release := make(chan struct{})
	load := func(context.Context) (string, bool, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return "shared", true, nil
	}
	var wg sync.WaitGroup
	results := make([]string, 2)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], _ = cache.Do(t.Context(), key, load)
		}(i)
	}
	<-started
	time.Sleep(10 * time.Millisecond)
	close(release)
	wg.Wait()
	if calls.Load() != 1 || results[0] != "shared" || results[1] != "shared" {
		t.Fatalf("calls=%d results=%v", calls.Load(), results)
	}
}

func TestCacheGlobalEntryLimitEvictsOldestEntries(t *testing.T) {
	backend := NewMemoryBackend()
	cache := NewModelCache(backend, WithModelCacheTTL(time.Hour), WithModelCacheMaxEntries(2))
	before := SnapshotModelCacheStats()
	for _, key := range []string{"k1", "k2", "k3"} {
		cacheKey := ModelCacheKey("test", key)
		if _, err := cache.Do(t.Context(), cacheKey, func(context.Context) (string, bool, error) {
			return "xx", true, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if got := backend.ZCount(t.Context(), modelCacheIndexKey, 0, 1e18); got != 2 {
		t.Fatalf("indexed entries = %d, want 2", got)
	}
	if delta := SnapshotModelCacheStats().Sub(before); delta.Evictions != 1 {
		t.Fatalf("evictions = %d, want 1", delta.Evictions)
	}
}

func TestCacheAllowsValuesLargerThanOneMiB(t *testing.T) {
	backend := NewMemoryBackend()
	cache := NewModelCache(backend, WithModelCacheTTL(time.Hour), WithModelCacheMaxEntries(2))
	key := ModelCacheKey("test", "larger-than-one-mib")
	value := strings.Repeat("x", (1<<20)+1)
	if _, err := cache.Do(t.Context(), key, func(context.Context) (string, bool, error) {
		return value, true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if got, ok := cache.Get(t.Context(), key); !ok || got != value {
		t.Fatalf("large value cached = (%d bytes, %t), want %d bytes and hit", len(got), ok, len(value))
	}
}

// Calls that differ only in repetition penalty must not share a cached reply.
func TestCacheKeyIncludesRepetitionPenalty(t *testing.T) {
	key := func(penalty *float64) string {
		request, _ := prepareChatCacheRequest(nil, &ChatConfig{RepetitionPenalty: penalty})
		return modelCacheScope{operation: "chat"}.key(request)
	}
	unset, low, high := key(nil), key(new(1.1)), key(new(1.5))
	if unset == low || low == high {
		t.Fatalf("cache keys are shared: unset=%q low=%q high=%q", unset, low, high)
	}
}
