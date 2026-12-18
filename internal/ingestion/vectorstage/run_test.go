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

package vectorstage

import (
	"context"
	"math"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/alicebob/miniredis/v2/server"
	"github.com/redis/go-redis/v9"
)

func testClient(t *testing.T) (*redis.Client, *miniredis.Miniredis) {
	t.Helper()
	kv := miniredis.RunT(t)
	client := NewClient(&redis.Options{Addr: kv.Addr(), MaxRetries: -1})
	t.Cleanup(func() { client.Close() })
	return client, kv
}

func TestRunIsolationAndLifetime(t *testing.T) {
	client, kv := testClient(t)
	ctx := t.Context()
	a, b := New(client), New(client)
	for _, r := range []*Run{a, b} {
		if err := r.Begin(deleteBatchSize + 1); err != nil {
			t.Fatal(err)
		}
		for i := range r.refs {
			if err := r.Put(ctx, i, []float64{math.Pi, float64(i)}); err != nil {
				t.Fatal(err)
			}
			if r.pending.Len() >= writeBatchSize {
				t.Fatal("unbounded SET pipeline")
			}
		}
		if err := r.Flush(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(kv.Keys()); got != len(b.refs) || kv.TTL(b.key(0)) != vectorTTL {
		t.Fatalf("after cleanup: %d keys; second run TTL=%s", got, kv.TTL(b.key(0)))
	}
	got, err := b.Load(ctx, deleteBatchSize-1, 3)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if !reflect.DeepEqual(got[i], []float64{math.Pi, float64(deleteBatchSize - 1 + i)}) {
			t.Fatalf("row %d: loaded=%v", i, got[i])
		}
	}
	if got[2] != nil {
		t.Fatal("vector attached to parent")
	}
	kv.FastForward(vectorTTL)
	if _, err := b.Load(ctx, 0, 3); err == nil {
		t.Fatal("expired vectors accepted")
	}
	if err := b.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestRunRejectsInvalidVectors(t *testing.T) {
	client, kv := testClient(t)
	r := New(client)
	ctx := t.Context()
	if err := r.Begin(1); err != nil {
		t.Fatal(err)
	}
	if err := r.Begin(1); err == nil {
		t.Fatal("second producer accepted")
	}
	for _, i := range []int{-1, 1} {
		if err := r.Put(ctx, i, []float64{1}); err == nil {
			t.Fatalf("accepted out of range row %d", i)
		}
	}
	for _, vector := range [][]float64{nil, {math.NaN()}, {math.Inf(-1)}} {
		if err := r.Put(ctx, 0, vector); err == nil {
			t.Fatalf("accepted %v", vector)
		}
	}
	if err := r.Put(ctx, 0, []float64{1, 2}); err != nil {
		t.Fatal(err)
	}
	if err := r.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.Put(ctx, 0, []float64{3}); err == nil {
		t.Fatal("duplicate row accepted")
	}
	for _, invalid := range []string{"short", "0123456789abcdef"} {
		if err := kv.Set(r.key(0), invalid); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Load(ctx, 0, 1); err == nil {
			t.Fatal("corrupt value accepted")
		}
	}
	kv.SetError("ERR storage unavailable")
	if _, err := r.Load(ctx, 0, 1); err == nil {
		t.Fatal("read failure ignored")
	}
	if err := r.Cleanup(ctx); err == nil {
		t.Fatal("cleanup failure ignored")
	}
}

func TestCleanupBoundsSlowDeleteWithoutChangingSharedClient(t *testing.T) {
	kv := miniredis.RunT(t)
	shared := redis.NewClient(&redis.Options{
		Addr: kv.Addr(),
		// Connection setup consumes part of the same budget as the DEL reply.
		OnConnect: func(context.Context, *redis.Conn) error {
			time.Sleep(180 * time.Millisecond)
			return nil
		},
	})
	defer shared.Close()
	original := shared.Options().ReadTimeout
	client := NewClient(shared.Options())
	defer client.Close()
	r := New(client)
	if err := r.Begin(1); err != nil {
		t.Fatal(err)
	}
	if err := r.Put(t.Context(), 0, []float64{1}); err != nil {
		t.Fatal(err)
	}
	// Leave the SET pending so DEL has to acquire the first connection.
	var received atomic.Bool
	release := make(chan struct{})
	kv.Server().SetPreHook(func(_ *server.Peer, cmd string, _ ...string) bool {
		if cmd == "DEL" {
			received.Store(true)
			select {
			case <-release:
			case <-time.After(time.Second):
			}
		}
		return false
	})
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	err := r.Cleanup(ctx)
	elapsed := time.Since(start)
	close(release)
	if !received.Load() || err == nil || elapsed > 400*time.Millisecond {
		t.Fatalf("DEL received=%t, cleanup took %s with a 300ms budget: %v", received.Load(), elapsed, err)
	}
	if shared.Options().ContextTimeoutEnabled || shared.Options().ReadTimeout != original || shared.Ping(t.Context()).Err() != nil {
		t.Fatal("cleanup changed or closed the shared client")
	}
}
