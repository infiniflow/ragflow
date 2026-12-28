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

//go:build cgo

package native

import (
	"testing"
	"time"
)

// fakePooledSession is a minimal pooledSession for budget tests.
type fakePooledSession struct{ destroyed *bool }

func (f fakePooledSession) Destroy() {
	if f.destroyed != nil {
		*f.destroyed = true
	}
}
func (f fakePooledSession) isPoisoned() bool { return false }
func (f fakePooledSession) markPoisoned()    {}

// saveIdleBudgetForTest snapshots the process-wide idle budget so a test can
// mutate it and restore it on cleanup, avoiding order-dependent bleed.
func saveIdleBudgetForTest() func() {
	idleBudget.mu.Lock()
	saved := idleBudget.cfg
	savedPruners := idleBudget.pruners
	savedIdle := idleBudget.totalIdle
	savedUsed := idleBudget.cachedUsedMB
	idleBudget.mu.Unlock()
	return func() {
		idleBudget.mu.Lock()
		idleBudget.cfg = saved
		idleBudget.pruners = savedPruners
		idleBudget.totalIdle = savedIdle
		idleBudget.cachedUsedMB = savedUsed
		idleBudget.mu.Unlock()
	}
}

func TestIdleBudgetAdmissionAndPrune(t *testing.T) {
	// Reset state.
	idleBudget.mu.Lock()
	idleBudget.cfg = idleBudgetConfig{}
	idleBudget.totalIdle = 0
	idleBudget.cachedUsedMB = 0
	idleBudget.pruners = nil
	idleBudget.mu.Unlock()

	// With budget disabled, everything is always pooled.
	if !shouldPoolIdle() {
		t.Fatal("disabled budget must always pool")
	}

	// Enable with a tiny cap and a high-water mark. shouldPoolIdle() now
	// check-and-reserves atomically: each true reserves one idle slot.
	ConfigureIdleBudget(idleBudgetConfig{
		enabled: true, totalCap: 2, highWaterMB: 100, lowWaterMB: 50,
		idleTTL: 1 * time.Second, minIdleKeep: 0,
	})
	if !shouldPoolIdle() { // reserves slot 1
		t.Fatal("below high water should pool")
	}

	SetDeviceUsedMB(200) // above high water
	if shouldPoolIdle() {
		t.Fatal("above high water must not pool")
	}

	SetDeviceUsedMB(20)    // below high water
	if !shouldPoolIdle() { // reserves slot 2 -> totalIdle == cap
		t.Fatal("below high water should pool")
	}
	if shouldPoolIdle() {
		t.Fatal("at cap must not pool")
	}
	noteIdleRemoved() // free one slot
	if !shouldPoolIdle() {
		t.Fatal("below cap should pool again")
	}
}

func TestIdleBudgetStatusDefaultDisabled(t *testing.T) {
	idleBudget.mu.Lock()
	idleBudget.cfg = idleBudgetConfig{}
	idleBudget.mu.Unlock()
	en, _, _, _ := IdleBudgetStatus()
	if en {
		t.Fatal("default config must be disabled")
	}
}

// TestForcePruneUsesIdleKeep asserts that force pruning drains a pool to its
// per-type idleKeep (not maxFree), so arenas are actually freed at high water.
// With maxFree=8 and idleKeep=6, 10 idle sessions must lose 4 and keep 6.
func TestForcePruneUsesIdleKeep(t *testing.T) {
	restore := saveIdleBudgetForTest()
	t.Cleanup(restore)
	idleBudget.mu.Lock()
	idleBudget.cfg = idleBudgetConfig{enabled: true, minIdleKeep: 1}
	idleBudget.pruners = nil
	idleBudget.mu.Unlock()

	p := newSessionPool[string, *fakeSession](0, 0)
	p.SetMaxFree(8)
	p.SetIdleKeep(6)
	sessions := make([]*fakeSession, 10)
	for i := 0; i < 10; i++ {
		sessions[i] = &fakeSession{}
		kp := p.pools["model"]
		if kp == nil {
			kp = &sessionKeyPool[*fakeSession]{live: true}
			p.pools["model"] = kp
		}
		kp.free = append(kp.free, idleSession[*fakeSession]{sess: sessions[i], at: time.Now()})
	}

	destroyed := p.pruneIdle(0, 0)
	if destroyed != 4 {
		t.Fatalf("force prune destroyed %d, want 4 (keep idleKeep=6 of 10, NOT maxFree=8)", destroyed)
	}
	alive := 0
	for _, s := range sessions {
		if !s.isPoisoned() && !s.destroyed.Load() {
			alive++
		}
	}
	if alive != 6 {
		t.Fatalf("alive sessions = %d, want 6 (per-type idleKeep)", alive)
	}
}

// TestForcePruneIdleKeepFallsBackToGlobal asserts that when idleKeep is unset
// (0), force pruning falls back to the global minIdleKeep — preserving the
// original emergency-drain behavior for pools without a calibrated keep.
func TestForcePruneIdleKeepFallsBackToGlobal(t *testing.T) {
	restore := saveIdleBudgetForTest()
	t.Cleanup(restore)
	idleBudget.mu.Lock()
	idleBudget.cfg = idleBudgetConfig{enabled: true, minIdleKeep: 2}
	idleBudget.pruners = nil
	idleBudget.mu.Unlock()

	p := newSessionPool[string, *fakeSession](0, 0)
	p.SetMaxFree(8)
	// idleKeep left at 0 -> must fall back to global minIdleKeep=2
	sessions := make([]*fakeSession, 8)
	for i := 0; i < 8; i++ {
		sessions[i] = &fakeSession{}
		kp := p.pools["model"]
		if kp == nil {
			kp = &sessionKeyPool[*fakeSession]{live: true}
			p.pools["model"] = kp
		}
		kp.free = append(kp.free, idleSession[*fakeSession]{sess: sessions[i], at: time.Now()})
	}
	destroyed := p.pruneIdle(0, 0)
	if destroyed != 6 {
		t.Fatalf("force prune destroyed %d, want 6 (keep global minIdleKeep=2 of 8)", destroyed)
	}
}
