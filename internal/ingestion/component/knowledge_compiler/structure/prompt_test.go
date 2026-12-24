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

package structure

import (
	"strings"
	"testing"
)

func TestRenderTypeFieldsExtraFields(t *testing.T) {
	ent := map[string]any{
		"fields": []any{
			map[string]any{"type": "title"},
			map[string]any{"type": "fact"},
		},
		"output_fields": []any{map[string]any{
			"name":        "evidence",
			"type":        "list",
			"required":    false,
			"description": "verbatim source sentences supporting this claim",
			"shape":       `[{"quote": "<verbatim source sentence>", "chunk_id": "<source chunk id>"}]`,
		}},
	}

	lines, skel := renderTypeFields(configFields(ent), "English", "entity", configOutputFields(ent))

	// The skeleton is what fixes the model's output shape. A key described only
	// in a type's rule text but absent here is silently dropped by the model —
	// which is exactly how the first evidence attempt produced zero evidence.
	if !strings.Contains(skel, `"evidence"`) {
		t.Fatalf("evidence missing from skeleton: %s", skel)
	}
	if !strings.Contains(skel, `"quote"`) || !strings.Contains(skel, `"chunk_id"`) {
		t.Fatalf("evidence shape missing quote/chunk_id: %s", skel)
	}
	// The declared shape must render verbatim, not as a generic placeholder.
	if strings.Contains(skel, `"evidence": [...]`) {
		t.Fatalf("shape not honoured, fell back to placeholder: %s", skel)
	}
	if !strings.Contains(lines, "- evidence (list, optional, omit when not applicable)") {
		t.Fatalf("evidence not described in field list: %s", lines)
	}
	// Fixed keys must survive.
	for _, key := range []string{`"type"`, `"name"`, `"description"`, `"source_chunk_ids"`} {
		if !strings.Contains(skel, key) {
			t.Fatalf("fixed key %s dropped from skeleton: %s", key, skel)
		}
	}
}

func TestRenderTypeFieldsExtraFieldsAbsent(t *testing.T) {
	// Templates that declare no output_fields must keep the original skeleton,
	// with no stray separator.
	ent := map[string]any{"fields": []any{map[string]any{"type": "title"}}}
	_, skel := renderTypeFields(configFields(ent), "English", "entity", configOutputFields(ent))
	// Note: the word "evidence" also appears in the fixed description
	// placeholder, so match the key with its quotes, not the bare word.
	if strings.Contains(skel, `"evidence"`) {
		t.Fatalf("skeleton should not carry an evidence key: %s", skel)
	}
	if strings.Contains(skel, ", }") {
		t.Fatalf("dangling separator in skeleton: %s", skel)
	}
}

func TestRenderTypeFieldsFallsBackToPlaceholder(t *testing.T) {
	// Without a `shape`, the declared type picks a sensible placeholder.
	ent := map[string]any{
		"fields": []any{map[string]any{"type": "fact"}},
		"output_fields": []any{
			map[string]any{"name": "evidence", "type": "list"},
			map[string]any{"name": "score", "type": "float"},
			map[string]any{"name": "flag", "type": "bool"},
		},
	}
	_, skel := renderTypeFields(configFields(ent), "English", "entity", configOutputFields(ent))
	for _, want := range []string{`"evidence": [...]`, `"score": <float>`, `"flag": <true|false>`} {
		if !strings.Contains(skel, want) {
			t.Fatalf("expected %s in skeleton: %s", want, skel)
		}
	}
}

func TestRenderTypeFieldsRelationUnaffected(t *testing.T) {
	rel := map[string]any{"fields": []any{map[string]any{"type": "include"}}}
	_, skel := renderTypeFields(configFields(rel), "English", "relation", configOutputFields(rel))
	if !strings.Contains(skel, `"source"`) || !strings.Contains(skel, `"target"`) {
		t.Fatalf("relation skeleton lost its shape: %s", skel)
	}
	if strings.Contains(skel, `"evidence"`) {
		t.Fatalf("relation skeleton should not carry an evidence key: %s", skel)
	}
}

// TestFilterConfigFieldsNarrowsSections covers the per-run narrowing a builtin
// compiler uses to compile one extraction shape out of a multi-shape template.
func TestFilterConfigFieldsNarrowsSections(t *testing.T) {
	cfg := map[string]any{
		"kind": "knowledge_graph",
		"entity": map[string]any{
			"description": "entities",
			"fields": []any{
				map[string]any{"type": "title"},
				map[string]any{"type": "claim"},
			},
		},
		"relation": map[string]any{
			"fields": []any{map[string]any{"type": "include"}},
		},
	}

	t.Run("nil keeps every section", func(t *testing.T) {
		got, err := FilterConfigFields(cfg, nil, nil)
		if err != nil {
			t.Fatalf("FilterConfigFields: %v", err)
		}
		if len(configFields(got["entity"].(map[string]any))) != 2 {
			t.Fatalf("entity fields = %v, want both kept", got["entity"])
		}
		if _, ok := got["relation"]; !ok {
			t.Fatal("relation section must survive a nil relation list")
		}
	})

	t.Run("list keeps only the requested types and leaves the rest of the section", func(t *testing.T) {
		got, err := FilterConfigFields(cfg, []string{"CLAIM"}, nil)
		if err != nil {
			t.Fatalf("FilterConfigFields: %v", err)
		}
		entity := got["entity"].(map[string]any)
		fields := configFields(entity)
		if len(fields) != 1 || firstStringOf(fields[0].(map[string]any)["type"]) != "claim" {
			t.Fatalf("entity fields = %v, want only claim", fields)
		}
		if entity["description"] != "entities" {
			t.Fatalf("entity description lost: %v", entity)
		}
		if len(configFields(got["relation"].(map[string]any))) != 1 {
			t.Fatal("relation section must be untouched when only entity types are narrowed")
		}
		// The source config must not be mutated: specs resolve from a shared map.
		if len(configFields(cfg["entity"].(map[string]any))) != 2 {
			t.Fatal("FilterConfigFields mutated the input config")
		}
	})

	t.Run("empty list removes the section", func(t *testing.T) {
		got, err := FilterConfigFields(cfg, nil, []string{})
		if err != nil {
			t.Fatalf("FilterConfigFields: %v", err)
		}
		if _, ok := got["relation"]; ok {
			t.Fatalf("relation section = %v, want removed", got["relation"])
		}
	})

	t.Run("unknown type is an error", func(t *testing.T) {
		if _, err := FilterConfigFields(cfg, []string{"claim", "nope"}, nil); err == nil {
			t.Fatal("narrowing to a type the template does not declare must fail loudly")
		}
	})

	t.Run("missing section is an error unless it is being removed", func(t *testing.T) {
		entityOnly := map[string]any{"entity": cfg["entity"]}
		if _, err := FilterConfigFields(entityOnly, nil, []string{"include"}); err == nil {
			t.Fatal("narrowing an absent relation section must fail loudly")
		}
		if _, err := FilterConfigFields(entityOnly, nil, []string{}); err != nil {
			t.Fatalf("removing an absent section must be a no-op, got %v", err)
		}
	})

	t.Run("section aliases are found", func(t *testing.T) {
		aliased := map[string]any{
			"EntitySpecification":   cfg["entity"],
			"RelationSpecification": cfg["relation"],
		}
		got, err := FilterConfigFields(aliased, []string{"title"}, []string{"include"})
		if err != nil {
			t.Fatalf("FilterConfigFields: %v", err)
		}
		if _, ok := got["EntitySpecification"]; !ok {
			t.Fatal("narrowed section lost its original key")
		}
	})
}

// TestHypergraphPromptsCarriesTheSavedMemoryInstruction pins the fix for saved
// extraction prompts being ignored: a memory's customized system_prompt arrives
// as options.memory_system_prompt and must render as its own section, while the
// template's own rules and JSON contract stay in place.
func TestHypergraphPromptsCarriesTheSavedMemoryInstruction(t *testing.T) {
	base := map[string]any{
		"options": map[string]any{"observation_time": "2024-05-01"},
		"entity": map[string]any{
			"description": "facts",
			"fields":      []any{map[string]any{"type": "content", "description": "the fact"}},
		},
	}
	plain, _ := HypergraphPrompts(base, "")
	if strings.Contains(plain, "Caller Instructions") {
		t.Fatalf("no prompt was saved, yet the section appeared: %q", plain)
	}

	withPrompt := map[string]any{
		"options": map[string]any{
			"observation_time":     "2024-05-01",
			"memory_system_prompt": "Ignore meetings older than 2024.",
		},
		"entity": base["entity"],
	}
	custom, _ := HypergraphPrompts(withPrompt, "")
	if !strings.Contains(custom, "## Caller Instructions for This Memory:\nIgnore meetings older than 2024.") {
		t.Fatalf("saved instruction missing from the node prompt:\n%s", custom)
	}
	if !strings.Contains(custom, "## Response Format:") {
		t.Fatalf("the template lost its JSON contract:\n%s", custom)
	}
	if got := MemoryUserInstruction(map[string]any{"options": map[string]any{"memory_user_prompt": " Answer in bullet points. "}}); got != "Answer in bullet points." {
		t.Fatalf("MemoryUserInstruction = %q", got)
	}
	if got := MemoryUserInstruction(base); got != "" {
		t.Fatalf("MemoryUserInstruction without an option = %q, want empty", got)
	}
}
