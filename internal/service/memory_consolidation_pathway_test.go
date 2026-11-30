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

// memory_consolidation_pathway_test.go — the pathway split: which pathway a
// stored row belongs to, and the guarantee that one pass merges one pathway.

package service

import (
	"strings"
	"testing"
)

func TestConsolidationPathwayFromContent(t *testing.T) {
	cases := map[string]struct {
		content string
		want    string
	}{
		"world fact": {`{"name":"deploy","type":"fact","description":"v2 runs"}`, memoryPathwayFact},
		"experience": {`{"name":"deploy","type":"Experience","description":"I shipped it"}`, memoryPathwayExperience},
		"episode":    {`{"name":"incident","type":"episode","description":"gateway down"}`, memoryPathwayEpisode},
		"procedure":  {`{"name":"release","type":"procedure","description":"cut a tag"}`, memoryPathwayProcedure},
		// A row stored as plain text names no pathway; an experience, episode or
		// procedure always names itself, so unnamed rows are world truth.
		"not json":     {"plain conversation text", memoryPathwayFact},
		"no type keys": {`{"name":"x"}`, memoryPathwayFact},
		// An entity type that is not a pathway (a person, a topic) is world truth,
		// not a pathway of its own: splitting by entity type would put every
		// person row in its own batch.
		"person entity": {`{"name":"Alice","type":"person"}`, memoryPathwayFact},
	}
	for name, tc := range cases {
		if got := consolidationPathwayFromContent(tc.content); got != tc.want {
			t.Errorf("%s: pathway = %q, want %q", name, got, tc.want)
		}
	}
}

func TestFirstPathwayBatchNeverMixesPathways(t *testing.T) {
	rows := []consolidationSourceRow{
		{MessageID: 1, Pathway: memoryPathwayFact},
		{MessageID: 2, Pathway: memoryPathwayExperience},
		{MessageID: 3, Pathway: memoryPathwayFact},
	}

	batch := firstPathwayBatch(rows)
	if len(batch) != 2 {
		t.Fatalf("batch size = %d, want 2", len(batch))
	}
	for _, row := range batch {
		if row.Pathway != memoryPathwayFact {
			t.Errorf("row %d joined a fact batch with pathway %q", row.MessageID, row.Pathway)
		}
	}

	// The skipped experience row leads the next pass, so nothing is stranded.
	next := firstPathwayBatch(rows[1:])
	if len(next) != 1 || next[0].MessageID != 2 {
		t.Fatalf("next batch = %#v, want only the experience row", next)
	}
}

func TestFirstPathwayBatchHandlesEmptyInput(t *testing.T) {
	if batch := firstPathwayBatch(nil); batch != nil {
		t.Fatalf("batch = %#v, want nil", batch)
	}
}

// TestConsolidationPromptStatesTheMerge pins that the prompt tells the model what
// this pass' pathway expresses, instead of leaving it to guess from the rows.
func TestConsolidationPromptStatesTheMerge(t *testing.T) {
	for pathway, want := range map[string]string{
		memoryPathwayFact:       "are world facts",
		memoryPathwayExperience: "are experiences",
		memoryPathwayEpisode:    "are episodes",
		memoryPathwayProcedure:  "are procedures",
	} {
		system, _ := buildConsolidationPrompt(nil,
			[]consolidationSourceRow{{MessageID: 1, Pathway: pathway, Content: "x"}}, nil)
		if !strings.Contains(system, want) {
			t.Errorf("pathway %q: system prompt missing %q:\n%s", pathway, want, system)
		}
	}
}
