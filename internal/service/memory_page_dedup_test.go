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
	got := memoryFusionPool([]*memoryFusionScore{obs, fact, other}, 2, 10)
	if len(got) != 3 || memoryRowKey(got[2].Row) != "other" {
		t.Fatalf("pool = %+v, want linked pair and extra candidate", got)
	}
}

func TestMemoryPageDedupMatchesCompiledFactFacetsAndPreservesInlinePipes(t *testing.T) {
	statement := `The user updated their headline to "Executive Producer | Digital Storytelling | Caribbean Innovator".`
	fact := &memoryFusionScore{Row: memoryTestRow("fact", statement+" | When: July 5, 2024 | Involving: user", "2024-07-05 00:00:00", nil,
		map[string]interface{}{"meta": encodeMemoryRowMeta(memoryRowMeta{
			ObservationID: "obs",
			Context:       "career",
			FactType:      "world",
			FactKind:      "event",
		})})}
	fact.Row["occurred_start"] = "2024-07-05 00:00:00"
	fact.Row["occurred_end"] = "2024-07-05 00:00:00"
	obs := &memoryFusionScore{Row: map[string]interface{}{
		"id": "obs", "message_id": "obs", "message_type": memoryObservationType,
		"content": statement, "valid_at": "2024-07-05 00:00:00",
	}}
	other := &memoryFusionScore{Row: memoryTestRow("other", "Distinct follow-up event", "2024-07-06 00:00:00", nil, nil)}
	trace := &memoryFactTrace{}
	got := dedupMemoryPage([]*memoryFusionScore{obs, fact, other}, trace)
	if len(got) != 2 || memoryRowKey(got[0].Row) != "fact" || memoryRowKey(got[1].Row) != "other" {
		t.Fatalf("dedup page = %+v; want compiled fact kept and observation removed", got)
	}
	if len(trace.DedupDecisions) != 1 || trace.DedupDecisions[0].RemovedID != "obs" {
		t.Fatalf("dedup decisions = %+v, want obs removed", trace.DedupDecisions)
	}

	// Ensure inline pipes inside the statement still distinguish different statements.
	different := &memoryFusionScore{Row: map[string]interface{}{
		"id": "obs", "message_id": "obs", "message_type": memoryObservationType,
		"content": `The user updated their headline to "Executive Producer | Film".`, "valid_at": "2024-07-05 00:00:00",
	}}
	if got := dedupMemoryPage([]*memoryFusionScore{fact, different}, nil); len(got) != 2 {
		t.Fatalf("different inline-pipe statements were collapsed: %+v", got)
	}
}

func TestMemoryPageDedupPreservesObservationOccurrenceWindow(t *testing.T) {
	fact := &memoryFusionScore{Row: memoryTestRow("fact", "Same text", "2024-03-15", nil,
		map[string]interface{}{"meta": encodeMemoryRowMeta(memoryRowMeta{ObservationID: "obs"})})}
	obs := &memoryFusionScore{Row: map[string]interface{}{"id": "obs", "message_type": memoryObservationType,
		"content": "Same text", "valid_at": "2024-03-15", "occurred_start": "2024-03-10"}}
	if got := dedupMemoryPage([]*memoryFusionScore{fact, obs}, nil); len(got) != 2 {
		t.Fatalf("observation with its own occurrence time was lost: %v", got)
	}
}
