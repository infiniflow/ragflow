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

package task

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ragflow/internal/entity/models"
)

func TestChatRateLimiterBoundsConcurrency(t *testing.T) {
	limiter := newChatRateLimiter(2, time.Millisecond)
	var active, maxActive atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, err := limiter.acquire(t.Context(), "tenant\x00model")
			if err != nil {
				return
			}
			defer release()
			current := active.Add(1)
			for {
				seen := maxActive.Load()
				if current <= seen || maxActive.CompareAndSwap(seen, current) {
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
			active.Add(-1)
		}()
	}
	wg.Wait()
	if got := maxActive.Load(); got > 2 {
		t.Fatalf("max concurrent chat calls = %d, want <= 2", got)
	}
}

func TestChatRateLimiterSharedCooldown(t *testing.T) {
	limiter := newChatRateLimiter(2, 60*time.Millisecond)
	limiter.penalize("tenant\x00model", errors.New("API request failed with status 429"))
	start := time.Now()
	release, err := limiter.acquire(t.Context(), "tenant\x00model")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	release()
	if elapsed := time.Since(start); elapsed < 40*time.Millisecond {
		t.Fatalf("acquire returned after %v, want to wait out the shared cooldown", elapsed)
	}
}

func TestChatRateLimiterContextCancelDuringCooldown(t *testing.T) {
	limiter := newChatRateLimiter(1, time.Hour)
	limiter.penalize("tenant\x00model", errors.New("API request failed with status 429"))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := limiter.acquire(ctx, "tenant\x00model"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("acquire error = %v, want context deadline exceeded", err)
	}
}

func TestKCChatFailoverCanRetryKeepsRateLimitedMember(t *testing.T) {
	if kcChatFailoverCanRetry(&models.APIStatusError{Status: 429}) {
		t.Fatal("429 must not retire a group member")
	}
	if kcChatFailoverCanRetry(&models.APIStatusError{Status: 400}) {
		t.Fatal("400 payload rejection must not retire a group member")
	}
	if !kcChatFailoverCanRetry(&models.APIStatusError{Status: 503}) {
		t.Fatal("503 should remain failover-eligible")
	}
}
