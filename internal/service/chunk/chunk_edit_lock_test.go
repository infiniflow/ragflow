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

package chunk

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	redisserver "github.com/alicebob/miniredis/v2/server"

	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/server/config"
)

// TestChunkEditLockSerializesSameKey verifies that two edits to the same chunk
// cannot overlap, while different keys remain independent. This is the
// building block that prevents an earlier async edit from overwriting a later
// one when both derive fields concurrently.
func TestChunkEditLockSerializesSameKey(t *testing.T) {
	var active, maxActive atomic.Int32
	var wg sync.WaitGroup
	acquire := func(key string) {
		lock, err := acquireChunkEditLock(context.Background(), key)
		if err != nil {
			t.Errorf("acquire %s: %v", key, err)
			return
		}
		defer releaseChunkEditLock(key)
		defer lock.unlock()
		n := active.Add(1)
		for {
			m := maxActive.Load()
			if n <= m || maxActive.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		active.Add(-1)
	}

	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); acquire("chunk-A") }()
	}
	wg.Wait()
	if got := maxActive.Load(); got > 1 {
		t.Fatalf("same-key max concurrency = %d, want 1", got)
	}

	// Different keys must not block each other.
	maxActive.Store(0)
	wg.Add(2)
	go func() { defer wg.Done(); acquire("chunk-A") }()
	go func() { defer wg.Done(); acquire("chunk-B") }()
	wg.Wait()
	if got := maxActive.Load(); got < 2 {
		t.Fatalf("different-key max concurrency = %d, want >= 2", got)
	}
}

// TestChunkEditLockGivesUpWhenTheRequestDoes covers why the lock is held through a
// channel: an edit holds it across DSL loading, an engine write and an LLM call, so
// a waiter whose client has gone must stop waiting instead of queueing behind that.
func TestChunkEditLockGivesUpWhenTheRequestDoes(t *testing.T) {
	holder, err := acquireChunkEditLock(context.Background(), "chunk-held")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, waitErr := acquireChunkEditLock(ctx, "chunk-held"); !errors.Is(waitErr, context.DeadlineExceeded) {
		t.Fatalf("waiter error = %v, want the request's deadline", waitErr)
	}

	holder.unlock()
	releaseChunkEditLock("chunk-held")

	// The abandoned wait gave its reference back, so the chunk is free again.
	again, err := acquireChunkEditLock(context.Background(), "chunk-held")
	if err != nil {
		t.Fatalf("acquire after the holder released: %v", err)
	}
	again.unlock()
	releaseChunkEditLock("chunk-held")
}

func chunkLeaseClient(t *testing.T) (*miniredis.Miniredis, *kvrocks.Client) {
	t.Helper()
	cache := miniredis.RunT(t)
	port, _ := strconv.Atoi(cache.Port())
	kv, err := kvrocks.Dial(t.Context(), config.KvrocksConfig{Host: cache.Host(), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = kv.GetClient().Close() })
	return cache, kv
}

func TestChunkEmbeddingLockLostReply(t *testing.T) {
	cache, kv := chunkLeaseClient(t)
	const key = "chunk-edit:lost"
	expires := time.Now().Add(time.Minute)
	// The first SET reached the server. Its retry will report contention.
	if err := cache.Set(key, "owner"); err != nil {
		t.Fatal(err)
	}
	cache.SetTTL(key, time.Second)
	if ok, err := tryChunkEmbeddingLock(t.Context(), kv, key, "owner", expires); err != nil || !ok || cache.TTL(key) < 30*time.Second {
		t.Fatalf("could not confirm own reservation: held=%t err=%v", ok, err)
	}
	if ok, err := tryChunkEmbeddingLock(t.Context(), kv, key, "other", expires); err != nil || ok {
		t.Fatalf("another owner acquired the lease: held=%t err=%v", ok, err)
	}
	cache.Del(key)

	// Apply the write but close the connection before every reply.
	cache.Server().SetPreHook(func(peer *redisserver.Peer, cmd string, args ...string) bool {
		if cmd != "SET" {
			return false
		}
		if err := cache.Set(args[0], args[1]); err != nil {
			t.Error(err)
		}
		peer.Close()
		return true
	})
	if ok, err := tryChunkEmbeddingLock(t.Context(), kv, key, "owner", expires); err == nil || ok || cache.Exists(key) {
		t.Fatalf("uncertain acquisition left a lease: held=%t err=%v", ok, err)
	}
}

func TestChunkEmbeddingLockRecoversAfterCacheFailure(t *testing.T) {
	cache, kv := chunkLeaseClient(t)
	const key = "chunk-edit:recover"
	if err := cache.Set(key, "owner"); err != nil {
		t.Fatal(err)
	}
	cache.SetError("ERR temporary outage")
	releaseChunkEmbeddingLock(kv, key, "owner", time.Now().Add(time.Minute))
	if !cache.Exists(key) {
		t.Fatal("expected failed release to keep lock")
	}
	cache.SetError("")
	deadline := time.Now().Add(4 * time.Second)
	for cache.Exists(key) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if cache.Exists(key) {
		t.Fatal("lock still blocks the next edit after cache recovery")
	}
}
