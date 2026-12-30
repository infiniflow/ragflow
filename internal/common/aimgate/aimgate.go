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

// Package aimgate implements a context-aware AIMD concurrency admission window
// (additive increase, multiplicative decrease) plus a learned batch-size cap.
// It is a pure in-memory utility: callers opt in per build/runtime and server
// code that does not instantiate it is unaffected.
package aimgate

import (
	"context"
	"sync"
	"time"
)

// Outcome classifies one completed request.
type Outcome int

const (
	// OutcomeOther is a non-rate-limit failure (4xx payload error, 413 size
	// limit, network error): releases the slot without shrinking concurrency
	// or counting as a clean bulk success.
	OutcomeOther Outcome = iota
	// OutcomeSuccess is a clean completed request.
	OutcomeSuccess
	// OutcomeCongestion is an HTTP 429 rate-limit / overload rejection.
	OutcomeCongestion
)

// Config configures a Gate. Zero fields fall back to New defaults.
type Config struct {
	InitialLimit       int
	Ceiling            int
	ShrinkCooldown     time.Duration
	EpisodeMaxCooldown time.Duration
	Now                func() time.Time // test clock; nil uses time.Now
}

// Gate is an AIMD semaphore. Broadcast notifications use channel close so
// waiting callers can also select on context cancellation (unlike sync.Cond).
type Gate struct {
	mu                 sync.Mutex
	limit              int
	ceiling            int
	ssthresh           int
	inFlight           int
	successes          int
	lastShrink         time.Time
	episodeStart       time.Time
	episodeHasSuccess  bool
	shrinkCooldown     time.Duration
	episodeMaxCooldown time.Duration
	now                func() time.Time
	notifyCh           chan struct{}
	maxBatchItems      int // learned max items per request (0 = no learned cap)
}

func New(cfg Config) *Gate {
	ceiling := cfg.Ceiling
	if ceiling <= 0 {
		ceiling = 16
	}
	initial := cfg.InitialLimit
	if initial <= 0 || initial > ceiling {
		initial = min(8, ceiling)
	}
	cooldown := cfg.ShrinkCooldown
	if cooldown <= 0 {
		cooldown = time.Second
	}
	epCooldown := cfg.EpisodeMaxCooldown
	if epCooldown <= 0 {
		epCooldown = 15 * time.Second
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Gate{
		limit:              initial,
		ceiling:            ceiling,
		ssthresh:           ceiling,
		shrinkCooldown:     cooldown,
		episodeMaxCooldown: epCooldown,
		now:                now,
		notifyCh:           make(chan struct{}),
	}
}

// Acquire blocks until an in-flight slot is available or ctx is cancelled.
func (g *Gate) Acquire(ctx context.Context) error {
	for {
		g.mu.Lock()
		if g.inFlight < g.limit {
			g.inFlight++
			g.mu.Unlock()
			return nil
		}
		ch := g.notifyCh
		g.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		case <-time.After(5 * time.Second):
			// Periodic re-check bounds any missed-broadcast wait.
		}
	}
}

// Done releases an in-flight slot and applies AIMD feedback.
func (g *Gate) Done(outcome Outcome) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.inFlight > 0 {
		g.inFlight--
	}
	now := g.now()
	switch outcome {
	case OutcomeCongestion:
		// During a sustained episode with no successful request at all, stop
		// halving after episodeMaxCooldown so one overloaded provider cannot
		// cascade a fleet's window straight down to 1.
		if !g.episodeHasSuccess && !g.episodeStart.IsZero() && now.Sub(g.episodeStart) > g.episodeMaxCooldown {
			break
		}
		if g.lastShrink.IsZero() || now.Sub(g.lastShrink) >= g.shrinkCooldown {
			old := g.limit
			g.ssthresh = max(1, (old*3)/4)
			g.limit = max(1, old/2)
			g.lastShrink = now
			g.successes = 0
			if g.episodeStart.IsZero() || g.episodeHasSuccess {
				g.episodeStart = now
			}
			g.episodeHasSuccess = false
		}
	case OutcomeSuccess:
		g.episodeHasSuccess = true
		g.successes++
		threshold := 8
		if g.limit >= g.ssthresh {
			// Near a previously congested limit be extra conservative.
			threshold = max(8, 8*g.limit)
		}
		if g.successes >= threshold && g.limit < g.ceiling {
			g.limit++
			g.successes = 0
		}
	}
	g.broadcastLocked()
}

func (g *Gate) broadcastLocked() {
	close(g.notifyCh)
	g.notifyCh = make(chan struct{})
}

// Limit returns the current AIMD concurrency window (diagnostics/tests).
func (g *Gate) Limit() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.limit
}

// InFlight returns the number of acquired slots.
func (g *Gate) InFlight() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.inFlight
}

// LearnBatchLimit records a learned maximum number of items per request after
// a payload/batch-size rejection, halving from the rejected size. It never
// raises the learned cap once set.
func (g *Gate) LearnBatchLimit(rejectedItems int) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	next := max(1, rejectedItems/2)
	if g.maxBatchItems == 0 || next < g.maxBatchItems {
		g.maxBatchItems = next
	}
	return g.maxBatchItems
}

// BatchLimit returns the learned maximum items per batch (0 if none learned).
func (g *Gate) BatchLimit() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.maxBatchItems
}
