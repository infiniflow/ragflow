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
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
)

// TestRemoveEntriesMatchesByDocAndEventType locks the A0-1 contract: BacklogEntry
// now carries a Variants slice (not comparable), so removeEntries must key on
// DocID+EventType only and must not be affected by Variants. Two entries with the
// same doc_id+event_type but different variants must collapse to a single removal,
// and an entry whose Variants differ from the inflight copy must still be removed
// exactly once.
func TestRemoveEntriesMatchesByDocAndEventType(t *testing.T) {
	inflight := []BacklogEntry{
		{DocID: "d1", EventType: "doc_completed", Variants: []string{"tree", "wiki"}},
		{DocID: "d2", EventType: "doc_completed", Variants: []string{"structure"}},
		{DocID: "d3", EventType: "doc_deleted"},
	}

	// Batch claims d1 (with a variants subset different from inflight) and d3.
	batch := []BacklogEntry{
		{DocID: "d1", EventType: "doc_completed", Variants: []string{"wiki"}},
		{DocID: "d3", EventType: "doc_deleted"},
	}

	out := removeEntries(inflight, batch)

	if len(out) != 1 || out[0].DocID != "d2" {
		t.Fatalf("removeEntries should keep only d2, got %+v", out)
	}
}

func TestFakeSchedulerReclaimsInterruptedClaim(t *testing.T) {
	f := NewFakeScheduler()
	if err := f.Publish(t.Context(), "t1", "kb1", "d1", string(EventTypeCompleted), []string{"wiki"}, []string{"Wiki"}); err != nil {
		t.Fatalf("publish: %v", err)
	}
	first, ok, err := f.Claim(t.Context(), "kb1")
	if err != nil || !ok {
		t.Fatalf("initial claim: ok=%v err=%v", ok, err)
	}
	f.mu.Lock()
	expired := time.Now().Add(-time.Second)
	f.rows["kb1"].expires = &expired
	f.mu.Unlock()
	second, ok, err := f.TryClaim(t.Context())
	if err != nil || !ok {
		t.Fatalf("reclaimed claim: ok=%v err=%v", ok, err)
	}
	if second.Token == first.Token || len(second.Entries) != 1 || second.Entries[0].DocID != "d1" {
		t.Fatalf("reclaimed claim did not replace the old lease: first=%+v second=%+v", first, second)
	}
}

func TestPublishDeletedPreservesRemovedProductTypes(t *testing.T) {
	scheduler := NewFakeScheduler()
	previousPublisher, previousClaimer := defaultPublisher, defaultClaimer
	defaultPublisher, defaultClaimer = scheduler, scheduler
	t.Cleanup(func() {
		defaultPublisher, defaultClaimer = previousPublisher, previousClaimer
	})

	variants := []string{"mindmap", "structure"}
	taskTypes := []string{"Graph", "MindMap"}
	if err := PublishDeleted(t.Context(), "t1", "kb1", "d1", variants, taskTypes); err != nil {
		t.Fatalf("publish deleted: %v", err)
	}
	claim, ok, err := scheduler.Claim(t.Context(), "kb1")
	if err != nil || !ok {
		t.Fatalf("claim deleted event: ok=%v err=%v", ok, err)
	}
	if len(claim.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(claim.Entries))
	}
	entry := claim.Entries[0]
	if entry.EventType != string(EventTypeDeleted) {
		t.Fatalf("event type = %q, want %q", entry.EventType, EventTypeDeleted)
	}
	if !reflect.DeepEqual(entry.Variants, variants) {
		t.Fatalf("variants = %v, want %v", entry.Variants, variants)
	}
	if !reflect.DeepEqual(entry.TaskTypes, taskTypes) {
		t.Fatalf("task types = %v, want %v", entry.TaskTypes, taskTypes)
	}
}

func TestPublishDeletedSkipsUnscopedEvent(t *testing.T) {
	scheduler := NewFakeScheduler()
	previousPublisher, previousClaimer := defaultPublisher, defaultClaimer
	defaultPublisher, defaultClaimer = scheduler, scheduler
	t.Cleanup(func() {
		defaultPublisher, defaultClaimer = previousPublisher, previousClaimer
	})

	if err := PublishDeleted(t.Context(), "t1", "kb1", "d1", nil, nil); err != nil {
		t.Fatalf("publish deleted: %v", err)
	}
	if _, ok, err := scheduler.Claim(t.Context(), "kb1"); err != nil {
		t.Fatalf("claim deleted event: %v", err)
	} else if ok {
		t.Fatal("unscoped deletion should not enqueue an event")
	}
}

func TestFakeSchedulerProgressIsClaimScoped(t *testing.T) {
	f := NewFakeScheduler()
	if err := f.Publish(t.Context(), "t1", "kb1", "d1", string(EventTypeCompleted), nil, nil); err != nil {
		t.Fatalf("publish: %v", err)
	}
	claim, ok, err := f.Claim(t.Context(), "kb1")
	if err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	if err := f.UpdateProgress(t.Context(), "kb1", claim.Token, 0.5, "routing_pages", "Routing pages"); err != nil {
		t.Fatalf("update progress: %v", err)
	}
	if err := f.UpdateProgress(t.Context(), "kb1", "stale-token", 0.9, "wrong", "Should be ignored"); err != nil {
		t.Fatalf("stale update: %v", err)
	}
	f.mu.Lock()
	row := f.rows["kb1"]
	f.mu.Unlock()
	if row.progress != 0.5 || row.currentPhase != "routing_pages" || row.progressMsg != "Routing pages" {
		t.Fatalf("unexpected progress state: %+v", row)
	}
}

func TestWithWriteLockRejectsSupersededClaim(t *testing.T) {
	f := NewFakeScheduler()
	if err := f.Publish(t.Context(), "t1", "kb1", "d1", string(EventTypeCompleted), []string{"wiki"}, []string{"Wiki"}); err != nil {
		t.Fatalf("publish: %v", err)
	}
	claim, ok, err := f.Claim(t.Context(), "kb1")
	if err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	c := &Consumer{scheduler: f}
	if err := f.CancelInflight(t.Context(), "kb1", claim.Token); err != nil {
		t.Fatalf("cancel inflight: %v", err)
	}
	writes := 0
	err = c.withWriteLock(t.Context(), "kb1", claim.Token, func() error {
		writes++
		return nil
	})
	if !errors.Is(err, errClaimSuperseded) {
		t.Fatalf("withWriteLock error = %v, want errClaimSuperseded", err)
	}
	if writes != 0 {
		t.Fatalf("superseded claim executed a write callback")
	}
}

// TestRemoveEntriesEmptyBatch verifies removeEntries with an empty batch is a no-op.
func TestRemoveEntriesEmptyBatch(t *testing.T) {
	inflight := []BacklogEntry{{DocID: "d1", EventType: "doc_completed", Variants: []string{"tree"}}}
	out := removeEntries(inflight, nil)
	if !reflect.DeepEqual(out, inflight) {
		t.Fatalf("empty batch should preserve inflight, got %+v", out)
	}
}

// TestBacklogEntryJSONBackwardCompat locks the A0-1 JSON contract: an old backlog
// row serialized without the "variants" field must unmarshal with Variants == nil
// (empty, not an error), which the consumer treats as "legacy/unknown" and falls
// back to the unified path.
func TestBacklogEntryJSONBackwardCompat(t *testing.T) {
	old := []byte(`{"doc_id":"d1","event_type":"doc_completed"}`)
	var e BacklogEntry
	if err := json.Unmarshal(old, &e); err != nil {
		t.Fatalf("unmarshal legacy backlog: %v", err)
	}
	if e.DocID != "d1" || e.EventType != "doc_completed" {
		t.Fatalf("legacy fields not restored: %+v", e)
	}
	if e.Variants != nil {
		t.Fatalf("legacy backlog should unmarshal Variants as nil, got %v", e.Variants)
	}

	// A completed event with variants and frontend task types round-trips intact.
	withVariants := []byte(`{"doc_id":"d1","event_type":"doc_completed","variants":["tree","wiki"],"task_types":["Tree","Wiki"]}`)
	if err := json.Unmarshal(withVariants, &e); err != nil {
		t.Fatalf("unmarshal variants backlog: %v", err)
	}
	if !reflect.DeepEqual(e.Variants, []string{"tree", "wiki"}) {
		t.Fatalf("variants not restored: %+v", e.Variants)
	}
	if !reflect.DeepEqual(e.TaskTypes, []string{"Tree", "Wiki"}) {
		t.Fatalf("task types not restored: %+v", e.TaskTypes)
	}
	// omitempty: a nil Variants serializes without the key (matches legacy format).
	enc, err := json.Marshal(BacklogEntry{DocID: "d2", EventType: "doc_deleted"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(enc, &decoded); err != nil {
		t.Fatalf("re-marshal decode: %v", err)
	}
	if _, hasVariants := decoded["variants"]; hasVariants {
		t.Fatalf("nil Variants should be omitted, got %s", enc)
	}
	if _, hasTaskTypes := decoded["task_types"]; hasTaskTypes {
		t.Fatalf("nil TaskTypes should be omitted, got %s", enc)
	}
}

// TestFakeSchedulerPublishCarriesVariants locks the A0-2 contract: FakeScheduler
// records the variants on the backlog entry, so the consumer sees them.
func TestFakeSchedulerPublishCarriesVariants(t *testing.T) {
	f := NewFakeScheduler()
	if err := f.Publish(t.Context(), "t1", "kb1", "d1", string(EventTypeCompleted), []string{"tree", "structure"}, []string{"Tree", "Graph"}); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if err := f.Publish(t.Context(), "t1", "kb1", "d2", string(EventTypeDeleted), nil, nil); err != nil {
		t.Fatalf("publish deleted: %v", err)
	}
	res, ok, err := f.Claim(t.Context(), "kb1")
	if err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	if len(res.Entries) != 2 {
		t.Fatalf("want 2 backlog entries, got %d", len(res.Entries))
	}
	if !reflect.DeepEqual(res.Entries[0].Variants, []string{"tree", "structure"}) {
		t.Fatalf("completed variants not carried: %+v", res.Entries[0])
	}
	if !reflect.DeepEqual(res.Entries[0].TaskTypes, []string{"Tree", "Graph"}) {
		t.Fatalf("completed task types not carried: %+v", res.Entries[0])
	}
	if res.Entries[1].Variants != nil {
		t.Fatalf("deleted event should carry nil variants, got %+v", res.Entries[1])
	}
}
