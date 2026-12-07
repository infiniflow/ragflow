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

func TestMemoryFusionTraceDistinguishesFoldAndFinalRetention(t *testing.T) {
	source := memoryTestRow("fact-1", "API key obtained March 10", "", nil,
		map[string]interface{}{"meta": encodeMemoryRowMeta(memoryRowMeta{ObservationID: "obs-1"})})
	other := memoryTestRow("fact-2", "Other fact", "", nil, nil)
	observation := map[string]interface{}{
		"id": "obs-1", "message_id": "obs-message-1", "message_type": memoryObservationType,
		"content": "API key obtained March 10",
	}
	arms := []memoryArmResult{{Name: "bm25", Weight: 1, Rows: []map[string]interface{}{source, other, observation}}}

	t.Run("observation outside pool", func(t *testing.T) {
		trace := &memoryFactTrace{}
		got := fuseMemoryArms(arms, memoryRRFDefaultK, 1, trace)
		if len(got) != 1 || memoryRowKey(got[0].Row) != "fact-2" {
			t.Fatalf("fusion changed: %+v", got)
		}
		trace.finalizeFusionDecisions([]map[string]interface{}{projectMemoryRow(got[0])})
		if len(trace.FusionDecisions) != 2 {
			t.Fatalf("decisions = %+v", trace.FusionDecisions)
		}
		d := trace.FusionDecisions[0]
		if d.MessageID != "fact-1" || d.RRFOriginalRank != 1 || d.RRFScore <= 0 ||
			d.Decision != "folded_into_observation" || d.ObservationID != "obs-1" ||
			!d.ObservationCandidate || d.ObservationRRFOriginalRank != 3 ||
			d.ObservationInFusionPool || d.ObservationReturned || d.FactReturned {
			t.Fatalf("fold decision = %+v", d)
		}
	})

	t.Run("observation retained and returned", func(t *testing.T) {
		trace := &memoryFactTrace{}
		got := fuseMemoryArms(arms, memoryRRFDefaultK, 3, trace)
		if len(got) != 2 {
			t.Fatalf("fusion changed: %+v", got)
		}
		trace.finalizeFusionDecisions([]map[string]interface{}{projectMemoryRow(got[1])})
		d := trace.FusionDecisions[0]
		if !d.ObservationInFusionPool || !d.ObservationReturned || d.FactReturned {
			t.Fatalf("returned decision = %+v", d)
		}
		if trace.FusionDecisions[1].FactReturned {
			t.Fatalf("fact omitted from final page was marked returned: %+v", trace.FusionDecisions[1])
		}
	})

	t.Run("limit and missing observation", func(t *testing.T) {
		trace := &memoryFactTrace{}
		got := fuseMemoryArms([]memoryArmResult{{Name: "semantic", Weight: 1,
			Rows: []map[string]interface{}{other, source}}}, memoryRRFDefaultK, 1, trace)
		trace.finalizeFusionDecisions([]map[string]interface{}{projectMemoryRow(got[0])})
		d := trace.FusionDecisions[1]
		if d.Decision != "outside_fusion_limit" || d.ObservationCandidate || d.ObservationReturned {
			t.Fatalf("limited decision = %+v", d)
		}
		if !trace.FusionDecisions[0].FactReturned {
			t.Fatalf("returned fact was not recorded: %+v", trace.FusionDecisions[0])
		}
	})

	t.Run("foldable source beyond limit is not reported as examined", func(t *testing.T) {
		trace := &memoryFactTrace{}
		got := fuseMemoryArms([]memoryArmResult{{Name: "bm25", Weight: 1,
			Rows: []map[string]interface{}{other, source, observation}}}, memoryRRFDefaultK, 1, trace)
		trace.finalizeFusionDecisions([]map[string]interface{}{projectMemoryRow(got[0])})
		d := trace.FusionDecisions[1]
		if d.Decision != "outside_fusion_limit" || !d.ObservationCandidate || d.ObservationInFusionPool {
			t.Fatalf("unexamined decision = %+v", d)
		}
	})
}
