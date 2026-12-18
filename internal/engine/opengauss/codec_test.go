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

package opengauss

import "testing"

// TestNormalizeMemoryKeepsConsolidationColumns pins the schema parity fix:
// normalizeMemory dropped every field the schema did not declare, so meta,
// fact_type, the occurrence window, consolidation marks and numeric validity
// companions were lost on every write, and validity filters over the missing
// numeric companions matched nothing.
func TestNormalizeMemoryKeepsConsolidationColumns(t *testing.T) {
	got, err := normalizeMemory(map[string]interface{}{
		"id": "memory-1_1", "message_id": "1", "memory_id": "memory-1",
		"message_type": "memory_facts", "status": true, "content": "x",
		"fact_type": "world", "meta": `{"context":"p"}`, "mentioned_at": "2024-05-01 00:00:00",
		"occurred_start": "2024-05-01 00:00:00", "occurred_end": "2024-05-01 00:00:00",
		"occurred_start_flt": float64(1714521600), "occurred_end_flt": float64(1714521600),
		"valid_at_flt": float64(1714521600), "invalid_at_flt": float64(4102444800),
		"consolidated_at": "2024-06-01 00:00:00", "consolidation_failed_at": "",
	}, "memory-1")
	if err != nil {
		t.Fatal(err)
	}
	if got["fact_type_kwd"] != "world" {
		t.Fatalf("fact_type = %#v, want mapped to fact_type_kwd", got["fact_type_kwd"])
	}
	for _, key := range []string{"meta", "mentioned_at", "occurred_start", "occurred_end",
		"occurred_start_flt", "occurred_end_flt", "valid_at_flt", "invalid_at_flt",
		"consolidated_at", "consolidation_failed_at"} {
		if _, present := got[key]; !present {
			t.Fatalf("normalizeMemory dropped %q: %#v", key, got)
		}
	}
}
