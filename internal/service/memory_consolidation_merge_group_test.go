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

// memory_consolidation_merge_group_test.go — the merge partition: which group a
// stored row belongs to, and the guarantee that one pass merges one group.

package service

import (
	"strings"
	"testing"
)

func TestFirstMergeGroupBatchNeverMixesGroups(t *testing.T) {
	rows := []consolidationSourceRow{
		{MessageID: 1, MergeGroup: "world:statement"},
		{MessageID: 2, MergeGroup: "assistant:statement"},
		{MessageID: 3, MergeGroup: "world:statement"},
	}

	batch := firstMergeGroupBatch(rows)
	if len(batch) != 2 {
		t.Fatalf("batch size = %d, want 2", len(batch))
	}
	for _, row := range batch {
		if row.MergeGroup != "world:statement" {
			t.Errorf("row %d joined a world batch with group %q", row.MessageID, row.MergeGroup)
		}
	}

	// The skipped experience row leads the next pass, so nothing is stranded.
	next := firstMergeGroupBatch(rows[1:])
	if len(next) != 1 || next[0].MessageID != 2 {
		t.Fatalf("next batch = %#v, want only the experience row", next)
	}
}

func TestFirstMergeGroupBatchHandlesEmptyInput(t *testing.T) {
	if batch := firstMergeGroupBatch(nil); batch != nil {
		t.Fatalf("batch = %#v, want nil", batch)
	}
}

// TestConsolidationPromptStatesTheMerge pins that the prompt tells the model what
// this pass' partition expresses, instead of leaving it to guess from the rows.
func TestConsolidationPromptStatesTheMerge(t *testing.T) {
	for group, want := range map[string]string{
		"world:statement":      "are world facts",
		"experience:statement": "are experiences",
		"world:procedure":      "are procedures",
		"experience:procedure": "are procedures the agent itself follows",
	} {
		system, _ := buildConsolidationPrompt(nil,
			[]consolidationSourceRow{{MessageID: 1, MergeGroup: group, Content: "x"}}, nil)
		if !strings.Contains(system, want) {
			t.Errorf("group %q: system prompt missing %q:\n%s", group, want, system)
		}
	}
}

// TestConsolidationPromptOmitsRetiredFields pins that the prompt no longer asks the
// model for scopes or a type label: the partition is decided by the caller, not by
// the reply.
func TestConsolidationPromptOmitsRetiredFields(t *testing.T) {
	system, user := buildConsolidationPrompt(nil,
		[]consolidationSourceRow{{MessageID: 7, MergeGroup: "world:statement", Content: "acme ships v2"}}, nil)
	if strings.Contains(system, `"scopes"`) || strings.Contains(user, "scopes") {
		t.Fatalf("prompt still asks for scopes:\n%s\n%s", system, user)
	}
	if strings.Contains(user, "| type: ") {
		t.Fatalf("row line still prints a type label:\n%s", user)
	}
}
