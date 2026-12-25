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
	"strings"
	"sync"
	"time"

	appcommon "ragflow/internal/common"
)

// chatRateLimiter bounds concurrent knowledge-compiler chat calls process-wide
// and parks every worker that targets the same model while a provider
// rate-limit cooldown is active. The shared compiler pool bounds CPU-sized
// fan-out; this limiter is the provider-facing concurrency/cooldown layer.
type chatRateLimiter struct {
	sem      chan struct{}
	cooldown time.Duration

	mu    sync.Mutex
	until map[string]time.Time
}

func newChatRateLimiter(limit int, cooldown time.Duration) *chatRateLimiter {
	if limit < 1 {
		limit = 1
	}
	if cooldown <= 0 {
		cooldown = 30 * time.Second
	}
	return &chatRateLimiter{
		sem:      make(chan struct{}, limit),
		cooldown: cooldown,
		until:    make(map[string]time.Time),
	}
}

// kcChatLimiter is process-wide so every knowledge-compiler variant shares the
// same per-model concurrency and cooldown. KC_CHAT_CONCURRENCY defaults lower
// than the vCPU-sized compiler pool to avoid a burst of wiki requests tripping
// provider RPM/TPM limits.
var kcChatLimiter = newChatRateLimiter(
	envPositiveInt("KC_CHAT_CONCURRENCY", 4),
	envDuration("KC_CHAT_RATE_LIMIT_COOLDOWN", 30*time.Second),
)

func chatRateLimitKey(tenantID, llmID, modelID string) string {
	id := strings.TrimSpace(modelID)
	if id == "" {
		id = strings.TrimSpace(llmID)
	}
	return strings.TrimSpace(tenantID) + "\x00" + id
}

func waitForChatCooldown(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// acquire waits out the model's cooldown and takes one concurrency slot. The
// returned release must be called after the provider attempt finishes.
func (l *chatRateLimiter) acquire(ctx context.Context, key string) (func(), error) {
	if l == nil {
		return func() {}, nil
	}
	for {
		l.mu.Lock()
		until := l.until[key]
		l.mu.Unlock()
		if err := waitForChatCooldown(ctx, time.Until(until)); err != nil {
			return nil, err
		}
		select {
		case l.sem <- struct{}{}:
			// Another worker may have recorded a cooldown while this one waited
			// for a slot; recheck before issuing the provider request.
			l.mu.Lock()
			until = l.until[key]
			l.mu.Unlock()
			if err := waitForChatCooldown(ctx, time.Until(until)); err != nil {
				<-l.sem
				return nil, err
			}
			return func() { <-l.sem }, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// penalize extends the model's shared cooldown after a rate-limit error. A
// provider Retry-After wins over the configured default.
func (l *chatRateLimiter) penalize(key string, err error) {
	if l == nil || !appcommon.IsRateLimitError(err) {
		return
	}
	delay := l.cooldown
	if retryAfter, ok := appcommon.RetryAfter(err); ok && retryAfter > delay {
		delay = retryAfter
	}
	if delay > 5*time.Minute {
		delay = 5 * time.Minute
	}
	now := time.Now()
	until := now.Add(delay)
	l.mu.Lock()
	defer l.mu.Unlock()
	for existingKey, expiry := range l.until {
		if !expiry.After(now) {
			delete(l.until, existingKey)
		}
	}
	if until.After(l.until[key]) {
		l.until[key] = until
	}
}
