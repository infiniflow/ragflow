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

package types

import (
	"encoding/json"
	"testing"
)

func TestWikiPageContent(t *testing.T) {
	const body = "  # Alpha\n\n[Beta](artifact/kb1/entity/beta)\n"
	for _, test := range []struct {
		name string
		row  map[string]any
		want string
	}{
		{"canonical", map[string]any{"content_with_weight": body}, body},
		{"canonical wins", map[string]any{"content_with_weight": body, "md_with_weight": "stale body"}, body},
		{"Markdown only", map[string]any{"md_with_weight": body}, body},
		{"empty canonical", map[string]any{"content_with_weight": "", "md_with_weight": body}, body},
		{"blank canonical", map[string]any{"content_with_weight": " \n", "md_with_weight": body}, " \n"},
		{"list values", map[string]any{"content_with_weight": []string{""}, "md_with_weight": []any{body}}, body},
		{"canonical list", map[string]any{"content_with_weight": []string{body}, "md_with_weight": "stale body"}, body},
		{"missing", nil, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := WikiPageContent(test.row); got != test.want {
				t.Fatalf("WikiPageContent() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestCompilationKindPrefersCanonicalValue(t *testing.T) {
	for _, test := range []struct {
		row  map[string]any
		want string
	}{
		{map[string]any{"compile_kwd": "graph"}, "graph"},
		{map[string]any{"compile_kwd": "timeline", "compilation_template_kind_kwd": "knowledge_graph"}, "graph"},
		{map[string]any{"compile_kwd": "list", "compilation_template_kind_kwd": "page_index"}, "page_index"},
		{map[string]any{"compile_kwd": "hypergraph"}, "graph"},
		{map[string]any{"compile_kwd": []string{"mindmap"}}, "mind_map"},
		{map[string]any{"compile_kwd": "wiki_section"}, "wiki"},
	} {
		if got := CompilationKind(test.row); got != test.want {
			t.Errorf("CompilationKind(%v) = %q, want %q", test.row, got, test.want)
		}
	}
}

func TestCompilationFilterReadsMixedGenerations(t *testing.T) {
	for _, test := range []struct {
		name        string
		filter, row map[string]any
		want        bool
	}{
		{"new graph", map[string]any{"compile_kwd": "graph", "kb_id": "kb1"}, map[string]any{"compile_kwd": "graph", "kb_id": "kb1"}, true},
		{"old graph", map[string]any{"compile_kwd": "graph"}, map[string]any{"compile_kwd": "hypergraph", "compilation_template_kind_kwd": "knowledge_graph"}, true},
		{"old inferred graph", map[string]any{"compile_kwd": "graph"}, map[string]any{"compile_kwd": "hypergraph"}, true},
		{"old page index inferred list", map[string]any{"compile_kwd": "page_index"}, map[string]any{"compile_kwd": "list", "compilation_template_kind_kwd": "page_index"}, true},
		{"no category mixing", map[string]any{"compile_kwd": "graph"}, map[string]any{"compile_kwd": "list", "compilation_template_kind_kwd": "page_index"}, false},
		{"canonical row has no old stamp", map[string]any{"compilation_template_kind_kwd": "timeline"}, map[string]any{"compile_kwd": "graph"}, false},
		{"old stamp preserves original kind", map[string]any{"compile_kwd": "graph"}, map[string]any{"compile_kwd": "timeline", "compilation_template_kind_kwd": "knowledge_graph"}, true},
		{"old subtype is not original kind", map[string]any{"compile_kwd": "timeline"}, map[string]any{"compile_kwd": "timeline", "compilation_template_kind_kwd": "knowledge_graph"}, false},
		{"dataset stays scoped", map[string]any{"compile_kwd": "graph", "kb_id": "kb1"}, map[string]any{"compile_kwd": "graph", "kb_id": "kb2"}, false},
		{"new wiki page", map[string]any{"compile_kwd": "wiki_page"}, map[string]any{"compile_kwd": "wiki", "type_kwd": "wiki_page"}, true},
		{"old wiki page", map[string]any{"type_kwd": "wiki_page"}, map[string]any{"compile_kwd": "wiki_page"}, true},
		{"section excluded", map[string]any{"compile_kwd": "wiki_page"}, map[string]any{"compile_kwd": "wiki", "type_kwd": "wiki_section"}, false},
		{"state excluded", map[string]any{"compile_kwd": "wiki_page"}, map[string]any{"compile_kwd": "wiki", "type_kwd": "wiki_map_active"}, false},
		{"new navigation", map[string]any{"compile_kwd": "dataset_nav"}, map[string]any{"compile_kwd": "page_index", "type_kwd": "nav_doc"}, true},
		{"structure excluded", map[string]any{"compile_kwd": "dataset_nav"}, map[string]any{"compile_kwd": "page_index", "type_kwd": "entity"}, false},
		{"new category", map[string]any{"page_type_kwd": "concept"}, map[string]any{"compile_kwd": "wiki", "entity_type_kwd": "concept"}, true},
		{"old category", map[string]any{"page_type_kwd": "concept"}, map[string]any{"compile_kwd": "wiki_page", "page_type_kwd": "concept"}, true},
		{"category wins", map[string]any{"page_type_kwd": "entity"}, map[string]any{"compile_kwd": "wiki", "entity_type_kwd": "concept", "page_type_kwd": "entity"}, false},
		{"mind map type reads old value", map[string]any{"entity_type_kwd": "mind_map"}, map[string]any{"entity_type_kwd": "mindmap"}, true},
		{"old mind map type reads new value", map[string]any{"entity_type_kwd": []string{"mindmap"}}, map[string]any{"entity_type_kwd": "mind_map"}, true},
		{"mind map type excludes other types", map[string]any{"entity_type_kwd": []any{"mind_map"}}, map[string]any{"entity_type_kwd": "person"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := matchesCompilationFilter(test.row, CompilationFilter(test.filter)); got != test.want {
				t.Fatalf("matched = %v, want %v", got, test.want)
			}
		})
	}
}

func matchesCompilationFilter(row, filter map[string]any) bool {
	for field, value := range filter {
		switch field {
		case "and":
			for _, child := range FilterClauses(value) {
				if !matchesCompilationFilter(row, child) {
					return false
				}
			}
		case "or":
			matched := false
			for _, child := range FilterClauses(value) {
				matched = matched || matchesCompilationFilter(row, child)
			}
			if !matched {
				return false
			}
		case "must_not":
			if matchesCompilationFilter(row, value.(map[string]any)) {
				return false
			}
		case "exists":
			if compilationString(row[value.(string)]) == "" {
				return false
			}
		default:
			matched := false
			for _, actual := range compilationValues(row[field]) {
				for _, expected := range compilationValues(value) {
					matched = matched || actual == expected
				}
			}
			if !matched {
				return false
			}
		}
	}
	return true
}

// TestFilterExclusionsKeepsListElementsIndependent pins the two must_not
// shapes: a single map is one exclusion (negated as a whole), a list is one
// exclusion per element. Merging the list into one map would turn
// "not forgotten and not scaffolding" into "not (scaffolding and forgotten)"
// and let every ordinary forgotten row through.
func TestFilterExclusionsKeepsListElementsIndependent(t *testing.T) {
	forget := map[string]any{"exists": "forget_at"}
	graph := map[string]any{"message_type": []string{"entity", "link"}}

	if got := FilterExclusions(forget); len(got) != 1 || got[0]["exists"] != "forget_at" {
		t.Fatalf("map form = %#v, want the map as one exclusion", got)
	}
	list := []any{forget, graph}
	if got := FilterExclusions(list); len(got) != 2 || got[0]["exists"] != "forget_at" {
		t.Fatalf("list form = %#v, want one exclusion per element", got)
	}
	if got := FilterExclusions([]map[string]any{forget, graph}); len(got) != 2 {
		t.Fatalf("typed list form = %#v, want one exclusion per element", got)
	}
	for _, value := range []any{nil, "forget_at", 1, []any{"forget_at"}} {
		if got := FilterExclusions(value); len(got) != 0 {
			t.Fatalf("FilterExclusions(%#v) = %#v, want none", value, got)
		}
	}
}

func TestLoneExistsField(t *testing.T) {
	if field, ok := LoneExistsField(map[string]any{"exists": "forget_at"}); !ok || field != "forget_at" {
		t.Fatalf("LoneExistsField = (%q, %v), want (forget_at, true)", field, ok)
	}
	for _, condition := range []map[string]any{
		nil,
		{},
		{"exists": ""},
		{"exists": "forget_at", "message_type": []string{"entity"}},
		{"message_type": "entity"},
	} {
		if field, ok := LoneExistsField(condition); ok {
			t.Fatalf("LoneExistsField(%#v) = (%q, true), want false", condition, field)
		}
	}
}

func TestMergeChunkEmbeddingInputPreservesStringExtra(t *testing.T) {
	original := `{"pdf_drawing":{"order":0}}`
	encoded, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	merged, err := MergeChunkEmbeddingInput(json.RawMessage(encoded), json.RawMessage(`{"title":"drawing","fields":["text"],"title_weight":0.1}`))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := merged.(string)
	if !ok {
		t.Fatalf("merged extra type = %T, want string", merged)
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal([]byte(got), &envelope); err != nil {
		t.Fatalf("merged extra is not valid JSON: %v", err)
	}
	if _, ok := envelope["pdf_drawing"]; !ok {
		t.Fatal("merged extra lost pdf_drawing payload")
	}
	if _, ok := envelope[chunkEmbeddingInputKey]; !ok {
		t.Fatal("merged extra lost embedding input")
	}
}
