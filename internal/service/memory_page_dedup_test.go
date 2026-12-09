// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
// Licensed under the Apache License, Version 2.0.

package service

import "testing"

func TestMemoryPageDedupKeepsFactsAndBackfills(t *testing.T) {
	fact := &memoryFusionScore{Row: memoryTestRow("fact", "The key was obtained on March 10.", "2024-03-15", nil,
		map[string]interface{}{"meta": encodeMemoryRowMeta(memoryRowMeta{ObservationID: "obs"})})}
	obs := &memoryFusionScore{Row: map[string]interface{}{"id": "obs", "message_id": "obs", "message_type": memoryObservationType, "content": "The key was obtained on March 10.", "valid_at": "2024-03-15"}}
	other := &memoryFusionScore{Row: memoryTestRow("other", "Other evidence", "2024-03-15", nil, nil)}
	trace := &memoryFactTrace{}
	got := dedupMemoryPage([]*memoryFusionScore{obs, fact, other}, trace)
	if len(got) != 2 || memoryRowKey(got[0].Row) != "fact" || memoryRowKey(got[1].Row) != "other" {
		t.Fatalf("dedup page = %+v; want fact and backfill", got)
	}
	if len(trace.DedupDecisions) != 1 || trace.DedupDecisions[0].RemovedID != "obs" || trace.DedupDecisions[0].KeptID != "fact" {
		t.Fatalf("dedup trace = %+v", trace.DedupDecisions)
	}
	trace.pageBackfills([]*memoryFusionScore{obs, fact, other}, got, 0, 2)
	if len(trace.Backfilled) != 1 || trace.Backfilled[0].DocumentID != "other" || trace.Backfilled[0].BeforeRank != 3 || trace.Backfilled[0].AfterRank != 2 {
		t.Fatalf("backfill trace = %+v", trace.Backfilled)
	}
}

func TestMemoryPageDedupDoesNotDiscardDifferentInformation(t *testing.T) {
	fact := &memoryFusionScore{Row: memoryTestRow("fact", "Coverage was 78%", "2024-03-15", nil,
		map[string]interface{}{"meta": encodeMemoryRowMeta(memoryRowMeta{ObservationID: "obs"})})}
	obs := &memoryFusionScore{Row: map[string]interface{}{"id": "obs", "message_id": "obs", "message_type": memoryObservationType, "content": "Coverage improved", "valid_at": "2024-03-15"}}
	if got := dedupMemoryPage([]*memoryFusionScore{fact, obs}, nil); len(got) != 2 {
		t.Fatalf("distinct evidence was discarded: %+v", got)
	}
	obs.Row["content"] = "Coverage was 78%"
	obs.Row["valid_at"] = "2024-03-16"
	if got := dedupMemoryPage([]*memoryFusionScore{fact, obs}, nil); len(got) != 2 {
		t.Fatalf("different dates were discarded: %+v", got)
	}
	obs.Row["valid_at"] = "2024-03-15"
	obs.Row["meta"] = encodeMemoryRowMeta(memoryRowMeta{History: []string{"Coverage was 65%"}})
	if got := dedupMemoryPage([]*memoryFusionScore{fact, obs}, nil); len(got) != 2 {
		t.Fatalf("observation history was discarded: %+v", got)
	}
}

func TestMemoryFusionPoolReservesDuplicateAndBackfills(t *testing.T) {
	fact := &memoryFusionScore{Row: memoryTestRow("fact", "Same text", "2024-03-15", nil,
		map[string]interface{}{"meta": encodeMemoryRowMeta(memoryRowMeta{ObservationID: "obs"})})}
	obs := &memoryFusionScore{Row: map[string]interface{}{"id": "obs", "message_id": "obs", "message_type": memoryObservationType, "content": "Same text", "valid_at": "2024-03-15"}}
	other := &memoryFusionScore{Row: memoryTestRow("other", "Other", "2024-03-15", nil, nil)}
	got := memoryFusionPool([]*memoryFusionScore{obs, fact, other}, 2)
	if len(got) != 3 || memoryRowKey(got[2].Row) != "other" {
		t.Fatalf("pool = %+v, want linked pair and extra candidate", got)
	}
}
