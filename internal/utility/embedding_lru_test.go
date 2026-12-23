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

package utility

import (
	"fmt"
	"sync"
	"testing"
)

func TestEmbeddingLRUConcurrentGet(t *testing.T) {
	const (
		capacity   = 32
		keyCount   = 16
		goroutines = 8
		iterations = 200
	)

	lru := NewEmbeddingLRU(capacity)
	for k := 0; k < keyCount; k++ {
		lru.Put(fmt.Sprintf("question-%d", k), "embedding", []float64{float64(k), float64(k) + 0.5})
	}

	var wg sync.WaitGroup
	errCh := make(chan error, goroutines)
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				k := (g + i) % keyCount
				got, ok := lru.Get(fmt.Sprintf("question-%d", k), "embedding")
				if !ok {
					errCh <- fmt.Errorf("key %d unexpectedly missing", k)
					return
				}
				if len(got) != 2 || got[0] != float64(k) || got[1] != float64(k)+0.5 {
					errCh <- fmt.Errorf("key %d returned %v", k, got)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatal(err)
	}
	if got := lru.Len(); got != keyCount {
		t.Fatalf("Len() = %d, want %d", got, keyCount)
	}
}

func TestEmbeddingLRUGetMissAndCopyOnRead(t *testing.T) {
	lru := NewEmbeddingLRU(2)

	if got, ok := lru.Get("missing", "embedding"); ok || got != nil {
		t.Fatalf("Get(missing) = %v, %v; want nil, false", got, ok)
	}

	input := []float64{1, 2, 3}
	lru.Put("q", "embedding", input)

	// Put copies the input slice; mutating it afterwards must not change the cache.
	input[0] = 99
	got, ok := lru.Get("q", "embedding")
	if !ok || len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 3 {
		t.Fatalf("Get(q) after mutating input = %v, %v; want [1 2 3], true", got, ok)
	}

	// Get returns a copy; mutating it must not change the cache.
	got[0] = 42
	again, ok := lru.Get("q", "embedding")
	if !ok || again[0] != 1 {
		t.Fatalf("Get(q) after mutating result = %v, %v; want first element 1", again, ok)
	}
}

func TestEmbeddingLRUPutRemoveClearAndEviction(t *testing.T) {
	lru := NewEmbeddingLRU(2)
	lru.Put("q1", "embedding", []float64{1})
	lru.Put("q2", "embedding", []float64{2})

	// q1 is now the most recently used, so q2 is evicted when q3 is added.
	if _, ok := lru.Get("q1", "embedding"); !ok {
		t.Fatal("Get(q1) missed before eviction")
	}
	lru.Put("q3", "embedding", []float64{3})
	if got, ok := lru.Get("q2", "embedding"); ok || got != nil {
		t.Fatalf("Get(q2) = %v, %v; want nil, false after eviction", got, ok)
	}
	if got := lru.Len(); got != 2 {
		t.Fatalf("Len() = %d, want 2", got)
	}

	// Updating an existing key replaces its value and refreshes recency.
	lru.Put("q1", "embedding", []float64{10})
	if got, ok := lru.Get("q1", "embedding"); !ok || len(got) != 1 || got[0] != 10 {
		t.Fatalf("Get(q1) after update = %v, %v; want [10], true", got, ok)
	}
	lru.Put("q4", "embedding", []float64{4})
	if _, ok := lru.Get("q3", "embedding"); ok {
		t.Fatal("Get(q3) hit; want evicted as least recently used")
	}

	lru.Remove("q1", "embedding")
	if _, ok := lru.Get("q1", "embedding"); ok {
		t.Fatal("Get(q1) hit after Remove")
	}
	if got := lru.Len(); got != 1 {
		t.Fatalf("Len() = %d, want 1 after Remove", got)
	}

	lru.Clear()
	if got := lru.Len(); got != 0 {
		t.Fatalf("Len() = %d, want 0 after Clear", got)
	}
	if _, ok := lru.Get("q4", "embedding"); ok {
		t.Fatal("Get(q4) hit after Clear")
	}
}
