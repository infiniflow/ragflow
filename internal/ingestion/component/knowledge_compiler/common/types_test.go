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

package common

import "testing"

func TestParseParamThinkingSettings(t *testing.T) {
	for _, thinking := range []string{"", "default", "disabled", "enabled"} {
		t.Run(thinking, func(t *testing.T) {
			p, err := ParseParam(map[string]any{
				"compilation_template_id": "template-1",
				"thinking":                thinking,
			})
			if err != nil {
				t.Fatal(err)
			}
			if !p.ChatSettings.ThinkingSet || p.ChatSettings.Thinking == nil {
				t.Fatal("thinking choice must set an explicit override")
			}
			if got, want := *p.ChatSettings.Thinking, thinking == "enabled"; got != want {
				t.Errorf("thinking = %v, want %v", got, want)
			}
		})
	}
}

// TestKindToVariant_WhitelistCoversAllValidKinds covers O2a: every whitelisted
// template kind maps to a non-empty variant without error.
func TestKindToVariant_WhitelistCoversAllValidKinds(t *testing.T) {
	validKinds := []string{
		"tree", "mind_map", "mindmap", "wiki", "page_index",
		"memory_facts",
		"knowledge_graph", "structure", "knowledgegraph", "graph",
	}
	for _, kind := range validKinds {
		v, err := KindToVariant(kind)
		if err != nil {
			t.Errorf("KindToVariant(%q) unexpected error: %v", kind, err)
		}
		if v == "" {
			t.Errorf("KindToVariant(%q) returned empty variant", kind)
		}
	}
}

// TestKindToVariant_UnknownKindHardFails covers O2a: a kind outside the
// whitelist returns an error (no fallback) so the rebuild/component path cannot
// silently mis-route an unknown template.
func TestKindToVariant_UnknownKindHardFails(t *testing.T) {
	for _, kind := range []string{"garbage", "artifact_page", "unknown_xyz", ""} {
		if _, err := KindToVariant(kind); err == nil {
			t.Errorf("KindToVariant(%q) should hard-fail (O2a), got nil error", kind)
		}
	}
}

// TestKindToVariant_CanonicalForms covers O2a aliases: the same template kind
// in different canonical spellings maps to the same variant.
func TestKindToVariant_CanonicalForms(t *testing.T) {
	a, err := KindToVariant("structure")
	if err != nil {
		t.Fatalf("structure: %v", err)
	}
	b, err := KindToVariant("knowledge_graph")
	if err != nil {
		t.Fatalf("knowledge_graph: %v", err)
	}
	c, err := KindToVariant("graph")
	if err != nil {
		t.Fatalf("graph: %v", err)
	}
	if a != b || a != c {
		t.Errorf("structure/knowledge_graph/graph should map to the same variant, got %q %q %q", a, b, c)
	}
}

func TestKindToTaskTypePreservesFrontendCategories(t *testing.T) {
	tests := map[string]string{
		"wiki":            TaskTypeWiki,
		"tree":            TaskTypeTree,
		"knowledge_graph": TaskTypeGraph,
		"mind_map":        TaskTypeMindmap,
		"page_index":      TaskTypePageIndex,
	}
	for kind, want := range tests {
		got, err := KindToTaskType(kind)
		if err != nil {
			t.Errorf("KindToTaskType(%q) unexpected error: %v", kind, err)
			continue
		}
		if got != want {
			t.Errorf("KindToTaskType(%q) = %q, want %q", kind, got, want)
		}
	}
}

// TestParseParamBuiltinCompilerAndFields covers the DSL surface added for
// builtin compilers: builtin_compiler_id alone satisfies the selector
// requirement, and fields / relation_fields distinguish "absent" from "empty".
func TestParseParamBuiltinCompilerAndFields(t *testing.T) {
	t.Run("builtin id alone is a valid selector", func(t *testing.T) {
		p, err := ParseParam(map[string]any{"builtin_compiler_id": " memory_facts "})
		if err != nil {
			t.Fatalf("ParseParam: %v", err)
		}
		if p.BuiltinCompilerID != "memory_facts" {
			t.Fatalf("BuiltinCompilerID = %q, want trimmed memory_facts", p.BuiltinCompilerID)
		}
		if p.Fields != nil || p.RelationFields != nil {
			t.Fatalf("fields = %v / %v, want nil when not configured", p.Fields, p.RelationFields)
		}
	})

	t.Run("no selector is rejected", func(t *testing.T) {
		if _, err := ParseParam(map[string]any{"llm_id": "llm1"}); err == nil {
			t.Fatal("ParseParam must reject a param set with no compiler selector")
		}
	})

	t.Run("lists are parsed and empty lists survive", func(t *testing.T) {
		p, err := ParseParam(map[string]any{
			"builtin_compiler_id": "page_index",
			"fields":              []any{"title", " claim "},
			"relation_fields":     []any{},
		})
		if err != nil {
			t.Fatalf("ParseParam: %v", err)
		}
		if len(p.Fields) != 2 || p.Fields[0] != "title" || p.Fields[1] != "claim" {
			t.Fatalf("Fields = %v, want [title claim]", p.Fields)
		}
		if p.RelationFields == nil || len(p.RelationFields) != 0 {
			t.Fatalf("RelationFields = %v, want a non-nil empty list", p.RelationFields)
		}
	})

	t.Run("a single string is accepted as one entry", func(t *testing.T) {
		p, err := ParseParam(map[string]any{"builtin_compiler_id": "tree", "fields": "title"})
		if err != nil {
			t.Fatalf("ParseParam: %v", err)
		}
		if len(p.Fields) != 1 || p.Fields[0] != "title" {
			t.Fatalf("Fields = %v, want [title]", p.Fields)
		}
	})

	t.Run("a blank string means not configured", func(t *testing.T) {
		p, err := ParseParam(map[string]any{"builtin_compiler_id": "tree", "fields": "  "})
		if err != nil {
			t.Fatalf("ParseParam: %v", err)
		}
		if p.Fields != nil {
			t.Fatalf("Fields = %v, want nil so the template section is untouched", p.Fields)
		}
	})

	t.Run("non-string entries are rejected", func(t *testing.T) {
		if _, err := ParseParam(map[string]any{
			"builtin_compiler_id": "tree",
			"fields":              []any{"title", 3},
		}); err == nil {
			t.Fatal("ParseParam must reject a non-string fields entry")
		}
	})
}
