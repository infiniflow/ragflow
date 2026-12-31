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

package aimgate

import (
	"context"
	"testing"
	"time"
)

func TestGateShrinkCooldownPreventsCascade(t *testing.T) {
	now := time.Unix(1000, 0)
	g := New(Config{InitialLimit: 16, Ceiling: 32, Now: func() time.Time { return now }})
	_ = g.Acquire(context.Background())
	g.Done(OutcomeCongestion)
	if got := g.Limit(); got != 8 {
		t.Fatalf("limit after first 429 = %d, want 8", got)
	}
	now = now.Add(200 * time.Millisecond)
	_ = g.Acquire(context.Background())
	g.Done(OutcomeCongestion)
	if got := g.Limit(); got != 8 {
		t.Fatalf("limit after second 429 within cooldown = %d, want 8", got)
	}
	now = now.Add(900 * time.Millisecond)
	_ = g.Acquire(context.Background())
	g.Done(OutcomeCongestion)
	if got := g.Limit(); got != 4 {
		t.Fatalf("limit after cooldown elapsed = %d, want 4", got)
	}
	if g.InFlight() != 0 {
		t.Fatalf("inFlight = %d, want 0", g.InFlight())
	}
}

func TestGateEpisodeCapStopsUnboundedCollapse(t *testing.T) {
	// Compare default episode cap (15s without any clean success) against a gate
	// with an effectively infinite episode window; each step is 1.1s so within
	// 15s at most 14 halvings occur (1<<20 -> 1<<6 = 64), while the uncapped gate
	// keeps halving down to 1.
	now := time.Unix(1000, 0)
	capped := New(Config{InitialLimit: 1 << 20, Ceiling: 1 << 20, Now: func() time.Time { return now }})
	uncapped := New(Config{InitialLimit: 1 << 20, Ceiling: 1 << 20, EpisodeMaxCooldown: time.Hour, Now: func() time.Time { return now }})

	for i := 0; i < 30; i++ {
		now = now.Add(1100 * time.Millisecond)
		for _, g := range []*Gate{capped, uncapped} {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			err := g.Acquire(ctx)
			cancel()
			if err != nil {
				t.Fatalf("Acquire blocked unexpectedly at step %d (limit=%d, inFlight=%d): %v", i, g.Limit(), g.InFlight(), err)
			}
			g.Done(OutcomeCongestion)
		}
	}
	if uncapped.Limit() != 1 {
		t.Fatalf("uncapped gate should collapse to 1, got %d", uncapped.Limit())
	}
	if capped.Limit() <= 1 {
		t.Fatalf("episode cap failed to stop collapse, limit = %d", capped.Limit())
	}
	if capped.InFlight() != 0 || uncapped.InFlight() != 0 {
		t.Fatalf("inFlight leaked: %d / %d", capped.InFlight(), uncapped.InFlight())
	}
}

func TestGateAdditiveRecoveryAndCeiling(t *testing.T) {
	now := time.Unix(1000, 0)
	g := New(Config{InitialLimit: 4, Ceiling: 8, Now: func() time.Time { return now }})
	_ = g.Acquire(context.Background())
	g.Done(OutcomeCongestion) // 4 -> 2
	if g.Limit() != 2 {
		t.Fatalf("expected 2, got %d", g.Limit())
	}
	// 8 clean successes -> +1
	for i := 0; i < 8; i++ {
		if err := g.Acquire(context.Background()); err != nil {
			t.Fatal(err)
		}
		g.Done(OutcomeSuccess)
	}
	if g.Limit() != 3 {
		t.Fatalf("after 8 successes limit = %d, want 3", g.Limit())
	}
	// Sustained successes eventually reach but never exceed ceiling.
	for i := 0; i < 5000; i++ {
		if err := g.Acquire(context.Background()); err != nil {
			t.Fatal(err)
		}
		g.Done(OutcomeSuccess)
	}
	if g.Limit() != 8 {
		t.Fatalf("limit = %d, want ceiling 8", g.Limit())
	}
}

func TestGateAcquireHonorsContextCancel(t *testing.T) {
	g := New(Config{InitialLimit: 1, Ceiling: 2})
	if err := g.Acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := g.Acquire(ctx); err == nil {
		t.Fatal("expected Acquire to fail on ctx timeout when window full")
	}
	g.Done(OutcomeSuccess)
	if g.InFlight() != 0 {
		t.Fatalf("inFlight = %d, want 0 after release", g.InFlight())
	}
}

func TestGateLearnBatchLimitOnlyShrinks(t *testing.T) {
	g := New(Config{InitialLimit: 4, Ceiling: 8})
	if got := g.BatchLimit(); got != 0 {
		t.Fatalf("initial batch limit = %d, want 0", got)
	}
	g.LearnBatchLimit(64)
	if got := g.BatchLimit(); got != 32 {
		t.Fatalf("learned batch limit = %d, want 32", got)
	}
	g.LearnBatchLimit(64)
	if got := g.BatchLimit(); got != 32 {
		t.Fatalf("learned batch limit must not raise to same size, got %d", got)
	}
	g.LearnBatchLimit(10)
	if got := g.BatchLimit(); got != 5 {
		t.Fatalf("learned batch limit = %d, want 5", got)
	}
}
