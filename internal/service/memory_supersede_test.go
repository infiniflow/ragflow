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

import (
	"context"
	"testing"

	"ragflow/internal/entity"
)

// TestInvalidateSupersededRowsClosesThePreviousValue pins the merge-step
// supersede: the rows behind a value an update replaced are closed, stamped with
// the numeric companion an as-of read filters on, and pointed at the row that
// replaced them.
func TestInvalidateSupersededRowsClosesThePreviousValue(t *testing.T) {
	engine := &memoryGraphDocEngine{rows: []map[string]interface{}{
		{
			"id":           "mem-1_1",
			"message_id":   float64(1),
			"message_type": "memory_facts",
			"content":      "Alice lived in Chengdu",
			"valid_at":     "2026-11-01 00:00:00",
			"invalid_at":   nil,
			"meta":         "",
		},
	}}
	service := &MemoryMessageService{memories: &MemoryService{docEngine: engine}}
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", TenantID: "tenant-1"}}

	service.invalidateSupersededRows(context.Background(), mem, "memory_tenant-1", []int64{1}, 3, "2026-11-30 09:00:00")

	if len(engine.updates) != 1 {
		t.Fatalf("updates = %d, want the old row closed", len(engine.updates))
	}
	update := engine.updates[0]
	if id, _ := update.condition["id"].(string); id != "mem-1_1" {
		t.Fatalf("closed %v, want only the row that supported the old value", update.condition["id"])
	}
	if update.value["invalid_at"] != "2026-11-30 09:00:00" {
		t.Fatalf("invalid_at = %v", update.value["invalid_at"])
	}
	if _, ok := update.value["invalid_at_flt"]; !ok {
		t.Fatal("the expiry did not stamp the numeric companion")
	}
	meta := decodeMemoryRowMeta(memoryStringParam(update.value["meta"]))
	if meta.SupersededBy != "3" {
		t.Fatalf("superseded_by = %q, want the replacing row", meta.SupersededBy)
	}

	service.invalidateSupersededRows(context.Background(), mem, "memory_tenant-1", nil, 3, "2026-11-30 09:00:00")
	if len(engine.updates) != 1 {
		t.Fatalf("an empty id list still wrote %d update(s)", len(engine.updates)-1)
	}
}

// TestInvalidateSupersededRowsSkipsAlreadyClosedRows keeps a second pass from
// rewriting a window that is already closed.
func TestInvalidateSupersededRowsSkipsAlreadyClosedRows(t *testing.T) {
	engine := &memoryGraphDocEngine{rows: []map[string]interface{}{
		{
			"id":           "mem-1_1",
			"message_id":   float64(1),
			"message_type": "memory_facts",
			"content":      "Alice lived in Chengdu",
			"valid_at":     "2026-11-01 00:00:00",
			"invalid_at":   "2026-11-29 00:00:00",
		},
	}}
	service := &MemoryMessageService{memories: &MemoryService{docEngine: engine}}
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", TenantID: "tenant-1"}}

	service.invalidateSupersededRows(context.Background(), mem, "memory_tenant-1", []int64{1}, 3, "2026-11-30 09:00:00")

	if len(engine.updates) != 0 {
		t.Fatalf("a closed row was rewritten %d time(s)", len(engine.updates))
	}
}

// TestMessageIDsWithoutSeparatesTheArrivalsFromTheHistory pins how an update
// tells the rows behind the old value from the rows that just arrived.
func TestMessageIDsWithoutSeparatesTheArrivalsFromTheHistory(t *testing.T) {
	got := messageIDsWithout([]int64{1, 2, 3}, []int64{3, 4})
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("messageIDsWithout() = %v, want the ids only the history had", got)
	}
	if messageIDsWithout(nil, []int64{1}) != nil {
		t.Fatal("an empty history must stay empty")
	}
	if got := messageIDsWithout([]int64{7}, nil); len(got) != 1 || got[0] != 7 {
		t.Fatalf("removing nothing dropped ids: %v", got)
	}
}
