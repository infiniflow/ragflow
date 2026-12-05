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
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestChunkEditLockSerializesSameKey verifies that two edits to the same chunk
// cannot overlap, while different keys remain independent. This is the
// building block that prevents an earlier async edit from overwriting a later
// one when both derive fields concurrently.
func TestChunkEditLockSerializesSameKey(t *testing.T) {
	var active, maxActive atomic.Int32
	var wg sync.WaitGroup
	acquire := func(key string) {
		lock := acquireChunkEditLock(key)
		defer releaseChunkEditLock(key)
		lock.mu.Lock()
		defer lock.mu.Unlock()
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
