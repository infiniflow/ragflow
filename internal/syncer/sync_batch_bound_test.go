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

package syncer

import (
	"context"
	"io"
	"testing"

	"ragflow/internal/service"
	syncerconnector "ragflow/internal/syncer/connector"
)

// boundedTestSession declares a batch bound and yields no batch of its own.
type boundedTestSession struct {
	bound int
}

func (s boundedTestSession) NextBatch(context.Context) (syncerconnector.SyncBatch, error) {
	return syncerconnector.SyncBatch{}, io.EOF
}

func (s boundedTestSession) Close() error { return nil }

func (s boundedTestSession) MaxOutstandingBatches() int { return s.bound }

// unboundedTestSession keeps the pre-existing behaviour: no bound declared.
type unboundedTestSession struct{}

func (unboundedTestSession) NextBatch(context.Context) (syncerconnector.SyncBatch, error) {
	return syncerconnector.SyncBatch{}, io.EOF
}

func (unboundedTestSession) Close() error { return nil }

func bufferedPending(stats service.SyncStats) pendingBatchResult {
	results := make(chan syncJobResult, 1)
	results <- syncJobResult{stats: stats}
	return pendingBatchResult{results: results, fetchSkips: &fetchSkipCollector{}}
}

// TestApplyBatchBoundDrainsTheOldestBatchesBeforeSubmission verifies a session
// that declares a bound never holds more than that many batches in the shared
// queue: the runner collects the oldest one before it submits the next.
func TestApplyBatchBoundDrainsTheOldestBatchesBeforeSubmission(t *testing.T) {
	runner := &SyncRunner{}
	pending := []pendingBatchResult{
		bufferedPending(service.SyncStats{Added: 1}),
		bufferedPending(service.SyncStats{Added: 2}),
		bufferedPending(service.SyncStats{Added: 4}),
	}
	var stats service.SyncStats
	skips := make([]syncerconnector.SourceDocument, 0)
	state := &syncerconnector.SyncCheckpointState{}

	var firstErr error
	kept, err := runner.applyBatchBound(t.Context(), "task-1", boundedTestSession{bound: 2}, pending, state, &stats, &skips, &firstErr)
	if err != nil {
		t.Fatalf("applyBatchBound failed: %v", err)
	}
	if len(kept) != 1 {
		t.Fatalf("pending batches = %d, want 1 (a bound of 2 drains down to one before the next submit)", len(kept))
	}
	if stats.Added != 3 {
		t.Fatalf("collected stats added = %d, want 3 (the two oldest batches)", stats.Added)
	}
	// The newest batch stays pending, so its result is still unread.
	if result := <-kept[0].results; result.stats.Added != 4 {
		t.Fatalf("remaining batch added = %d, want 4", result.stats.Added)
	}
}

// TestApplyBatchBoundLeavesAnUnboundedSessionAlone verifies a connector that
// declares no bound keeps submitting every batch, as before.
func TestApplyBatchBoundLeavesAnUnboundedSessionAlone(t *testing.T) {
	runner := &SyncRunner{}
	pending := []pendingBatchResult{
		bufferedPending(service.SyncStats{Added: 1}),
		bufferedPending(service.SyncStats{Added: 2}),
		bufferedPending(service.SyncStats{Added: 4}),
	}
	var stats service.SyncStats
	skips := make([]syncerconnector.SourceDocument, 0)
	state := &syncerconnector.SyncCheckpointState{}

	var firstErr error
	kept, err := runner.applyBatchBound(t.Context(), "task-1", unboundedTestSession{}, pending, state, &stats, &skips, &firstErr)
	if err != nil {
		t.Fatalf("applyBatchBound failed: %v", err)
	}
	if len(kept) != 3 {
		t.Fatalf("pending batches = %d, want 3 (an unbounded session keeps them all)", len(kept))
	}
	if stats.Added != 0 {
		t.Fatalf("collected stats added = %d, want 0", stats.Added)
	}
}
