// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package service

import "testing"

func TestMemoryFusionTracePreservesFactAndObservation(t *testing.T) {
	source := memoryTestRow("fact-1", "API key obtained March 10", "", nil,
		map[string]interface{}{"meta": encodeMemoryRowMeta(memoryRowMeta{ObservationID: "obs-1"})})
	observation := map[string]interface{}{"id": "obs-1", "message_id": "obs-message-1", "message_type": memoryObservationType, "content": "API key obtained March 10"}
	trace := &memoryFactTrace{}
	got := fuseMemoryArms([]memoryArmResult{{Name: "bm25", Weight: 1, Rows: []map[string]interface{}{source, observation}}}, memoryRRFDefaultK, 1, trace)
	trace.finalizeFusionDecisions([]map[string]interface{}{projectMemoryRow(got[0])})
	d := trace.FusionDecisions[0]
	if d.Decision != "retained" || !d.FactReturned || !d.ObservationCandidate || d.ObservationInFusionPool || d.ObservationReturned || d.ObservationRRFOriginalRank != 2 {
		t.Fatalf("decision = %+v", d)
	}
}
