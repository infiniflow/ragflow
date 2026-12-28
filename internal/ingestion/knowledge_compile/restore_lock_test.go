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

package knowledge_compile

import (
	"context"
	"testing"
	"time"
)

// recordingClaimer records which of the two claimer calls the rewrite lock makes.
// Everything else is a no-op: the tests only ask whether the lock path was taken.
type recordingClaimer struct {
	cancels []string
	locks   []string
}

func (c *recordingClaimer) TryClaim(context.Context) (ClaimResult, bool, error) {
	return ClaimResult{}, false, nil
}

func (c *recordingClaimer) Claim(context.Context, string) (ClaimResult, bool, error) {
	return ClaimResult{}, false, nil
}

func (c *recordingClaimer) TouchClaim(context.Context, string, string, time.Duration) (bool, error) {
	return false, nil
}

func (c *recordingClaimer) Ack(context.Context, string, string, []BacklogEntry) (int, error) {
	return 0, nil
}

func (c *recordingClaimer) SetError(context.Context, string, string, string) error { return nil }

func (c *recordingClaimer) FailClaim(context.Context, string, string, string, int, time.Duration) (int, bool, error) {
	return 0, false, nil
}

func (c *recordingClaimer) UpdateProgress(context.Context, string, string, float64, string, string) error {
	return nil
}

func (c *recordingClaimer) CancelInflight(_ context.Context, datasetID, _ string) error {
	c.cancels = append(c.cancels, datasetID)
	return nil
}

func (c *recordingClaimer) WithDatasetLock(_ context.Context, datasetID string, fn func(string) error) error {
	c.locks = append(c.locks, datasetID)
	return fn("")
}

func (c *recordingClaimer) SubscribeNotify(context.Context) (<-chan string, error) {
	return nil, nil
}

// TestWithDatasetRewriteLockUnderLeaseTouchesNoClaimer pins the reason a restore
// passes underLease: with the dataset's lease already held, the clear must take
// neither the cancel - which would see the restore's own lease as live and clear
// it - nor the row lock, which would put the engine and object-store I/O inside a
// transaction.
func TestWithDatasetRewriteLockUnderLeaseTouchesNoClaimer(t *testing.T) {
	claimer := &recordingClaimer{}
	previous := defaultClaimer
	defaultClaimer = claimer
	t.Cleanup(func() { defaultClaimer = previous })

	ran := false
	if err := WithDatasetRewriteLock(context.Background(), "ds-1", DatasetRewriteUnderLease, func() error {
		ran = true
		return nil
	}); err != nil {
		t.Fatalf("WithDatasetRewriteLock: %v", err)
	}
	if !ran {
		t.Fatal("the body did not run")
	}
	if len(claimer.cancels) != 0 {
		t.Fatalf("CancelInflight calls = %v, want none under a lease", claimer.cancels)
	}
	if len(claimer.locks) != 0 {
		t.Fatalf("WithDatasetLock calls = %v, want none under a lease", claimer.locks)
	}
}

// TestWithDatasetRewriteLockAfterLeaseLostLocksWithoutCancelling pins the case the
// lease-lost fallback has to get right: the batch in flight belongs to whoever took
// the dataset, so cancelling would interrupt a legitimate merge and clear that
// owner's claim. Only the write lock may be taken.
func TestWithDatasetRewriteLockAfterLeaseLostLocksWithoutCancelling(t *testing.T) {
	claimer := &recordingClaimer{}
	previous := defaultClaimer
	defaultClaimer = claimer
	t.Cleanup(func() { defaultClaimer = previous })

	ran := false
	if err := WithDatasetRewriteLock(context.Background(), "ds-1", DatasetRewriteLockOnly, func() error {
		ran = true
		return nil
	}); err != nil {
		t.Fatalf("WithDatasetRewriteLock: %v", err)
	}
	if !ran {
		t.Fatal("the body did not run")
	}
	if len(claimer.cancels) != 0 {
		t.Fatalf("CancelInflight calls = %v, want none once the lease belongs to someone else", claimer.cancels)
	}
	if len(claimer.locks) != 1 || claimer.locks[0] != "ds-1" {
		t.Fatalf("WithDatasetLock calls = %v, want one for ds-1", claimer.locks)
	}
}

// TestWithDatasetRewriteLockTakesBothStepsWithoutALease is the standalone path:
// with no lease of its own the caller depends on the cancel and the lock, so both
// must be taken.
func TestWithDatasetRewriteLockTakesBothStepsWithoutALease(t *testing.T) {
	claimer := &recordingClaimer{}
	previous := defaultClaimer
	defaultClaimer = claimer
	t.Cleanup(func() { defaultClaimer = previous })

	ran := false
	if err := WithDatasetRewriteLock(context.Background(), "ds-1", DatasetRewriteCancelAndLock, func() error {
		ran = true
		return nil
	}); err != nil {
		t.Fatalf("WithDatasetRewriteLock: %v", err)
	}
	if !ran {
		t.Fatal("the body did not run")
	}
	if len(claimer.cancels) != 1 || claimer.cancels[0] != "ds-1" {
		t.Fatalf("CancelInflight calls = %v, want one for ds-1", claimer.cancels)
	}
	if len(claimer.locks) != 1 || claimer.locks[0] != "ds-1" {
		t.Fatalf("WithDatasetLock calls = %v, want one for ds-1", claimer.locks)
	}
}
