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

// TestForcePruneKeepsPerPoolQuota asserts that a calibrated maxFree quota is a
// floor for force pruning, not just a ceiling for release. When backpressure
// force-prunes idle sessions, each pool must retain up to its own maxFree
// (the fixed 8/2/2/2 budget), not collapse to the global minIdleKeep=1.
func TestForcePruneKeepsPerPoolQuota(t *testing.T) {
	restore := saveIdleBudgetForTest()
	t.Cleanup(restore)
	idleBudget.mu.Lock()
	idleBudget.cfg = idleBudgetConfig{enabled: true, minIdleKeep: 1}
	idleBudget.pruners = nil
	idleBudget.mu.Unlock()

	p := newSessionPool[string, *fakeSession](0, 0)
	p.SetMaxFree(8) // DLA-like quota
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

	// Force prune (maxAge=0, no count limit): should keep up to maxFree=8,
	// destroying only the 2 oldest beyond the quota.
	destroyed := p.pruneIdle(0, 0)
	if destroyed != 2 {
		t.Fatalf("force prune destroyed %d, want 2 (keep maxFree=8 of 10)", destroyed)
	}
	alive := 0
	for _, s := range sessions {
		if !s.isPoisoned() && !s.destroyed.Load() {
			alive++
		}
	}
	if alive != 8 {
		t.Fatalf("alive sessions = %d, want 8 (per-pool quota)", alive)
	}
}

// TestForcePruneQuotaNeverBelowGlobalKeep asserts the global minIdleKeep still
// wins when a pool's maxFree is smaller than it — no pool loses its floor.
func TestForcePruneQuotaNeverBelowGlobalKeep(t *testing.T) {
	restore := saveIdleBudgetForTest()
	t.Cleanup(restore)
	idleBudget.mu.Lock()
	idleBudget.cfg = idleBudgetConfig{enabled: true, minIdleKeep: 5}
	idleBudget.pruners = nil
	idleBudget.mu.Unlock()

	p := newSessionPool[string, *fakeSession](0, 0)
	p.SetMaxFree(2) // smaller than global keep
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
	if destroyed != 3 {
		t.Fatalf("force prune destroyed %d, want 3 (keep max(minIdleKeep=5, maxFree=2)=5 of 8)", destroyed)
	}
}
