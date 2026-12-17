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

package datasetartifact

import (
	"reflect"
	"testing"
)

// TestProjectEntity_FromPayload verifies projectEntity maps the tree-node
// payload shape to the graph-node shape (mirroring _struct_graph_entity).
func TestProjectEntity_FromPayload(t *testing.T) {
	row := map[string]interface{}{
		"content_with_weight": `{"name":"NVIDIA","type":"tree_node","description":"chip maker","source_chunk_ids":["c1","c2"]}`,
		"source_chunk_ids":    []string{"c1"},
		"mention_count_int":   3,
	}
	n := projectEntity(row)
	if n == nil {
		t.Fatal("projectEntity returned nil")
	}
	if n["name"] != "NVIDIA" || n["type"] != "tree_node" {
		t.Errorf("name/type = %v/%v, want NVIDIA/tree_node", n["name"], n["type"])
	}
	if n["mention_count"] != 3 {
		t.Errorf("mention_count = %v, want 3", n["mention_count"])
	}
	chunks, _ := n["source_chunk_ids"].([]string)
	if !reflect.DeepEqual(chunks, []string{"c1", "c2"}) {
		t.Errorf("source_chunk_ids = %v, want [c1 c2]", chunks)
	}
}

// TestProjectEntity_RejectsInvalidName verifies sentinel/empty names are dropped.
func TestProjectEntity_RejectsInvalidName(t *testing.T) {
	for _, payload := range []string{`{"name":""}`, `{"name":"unknown"}`} {
		if n := projectEntity(map[string]interface{}{"content_with_weight": payload}); n != nil {
			t.Errorf("expected nil for payload %s, got %v", payload, n)
		}
	}
}

// TestProjectRelation_FromPayload verifies the relation projection.
func TestProjectRelation_FromPayload(t *testing.T) {
	row := map[string]interface{}{
		"content_with_weight": `{"from":"NVIDIA","to":"GPU","type":"child"}`,
		"source_chunk_ids":    []string{"c1", "c2"},
	}
	r := projectRelation(row)
	if r == nil {
		t.Fatal("projectRelation returned nil")
	}
	if r["from"] != "NVIDIA" || r["to"] != "GPU" || r["type"] != "child" {
		t.Errorf("relation = %v, want {NVIDIA GPU child}", r)
	}
	chunks, _ := r["source_chunk_ids"].([]string)
	if !reflect.DeepEqual(chunks, []string{"c1", "c2"}) {
		t.Errorf("source_chunk_ids = %v, want [c1 c2]", chunks)
	}
}

// TestProjectRelation_FallsBackToKwdColumns verifies the authoritative *_entity_kwd
// columns are used when the payload has no from/to.
func TestProjectRelation_FallsBackToKwdColumns(t *testing.T) {
	row := map[string]interface{}{
		"content_with_weight": `{"type":"related"}`,
		"from_entity_kwd":     "NVIDIA",
		"to_entity_kwd":       "GPU",
	}
	r := projectRelation(row)
	if r == nil || r["from"] != "NVIDIA" || r["to"] != "GPU" || r["type"] != "related" {
		t.Errorf("relation = %v, want {NVIDIA GPU related}", r)
	}
}

// TestDedupEntities_OrderPreserving verifies dedup by lowercased name.
func TestDedupEntities_OrderPreserving(t *testing.T) {
	in := []StructureGraphNode{
		{"name": "A", "type": "x"},
		{"name": "a", "type": "other"}, // dup despite case and type differences
		{"name": "B", "type": "y"},
		{"name": ""}, // dropped (empty name)
	}
	out := dedupEntities(in)
	if len(out) != 2 || out[0]["name"] != "A" || out[1]["name"] != "B" {
		t.Errorf("dedupEntities = %v, want [A B]", out)
	}
}

// TestNormalizeRelationEndpoints aligns relation endpoints to entity ids/names.
func TestNormalizeRelationEndpoints(t *testing.T) {
	entities := []StructureGraphNode{{"name": "NVIDIA", "type": "x"}}
	relations := []StructureGraphRelation{{"from": "nvidia", "to": "GPU", "type": "child"}}
	out := normalizeRelationEndpoints(entities, relations)
	if out[0]["from"] != "NVIDIA" {
		t.Errorf("normalized from = %v, want NVIDIA (matched to entity name)", out[0]["from"])
	}
}

// TestCompilationTemplateKind_Normalization covers kind normalization.
func TestCompilationTemplateKind_Normalization(t *testing.T) {
	if compilationTemplateKind("Page_Index") != "page_index" {
		t.Errorf("Page_Index => %q, want page_index", compilationTemplateKind("Page_Index"))
	}
	if compilationTemplateKind("tree") != "tree" {
		t.Errorf("tree => %q, want tree", compilationTemplateKind("tree"))
	}
}

// TestRowTemplateID_FromList covers compilation_template_ids extraction.
func TestRowTemplateID_FromList(t *testing.T) {
	row := map[string]interface{}{"compilation_template_ids": []interface{}{"", "tid1", "tid2"}}
	if got := rowTemplateID(row); got != "tid1" {
		t.Errorf("rowTemplateID = %q, want tid1", got)
	}
}

// TestResolveGraphBucket_UsesRawStructureMetadata covers the post-#19474
// storage shape: entity/relation rows carry the template stamp, with no
// synthetic knowledge_graph_kwd="graph" row available for discovery.
func TestResolveGraphBucket_UsesRawStructureMetadata(t *testing.T) {
	row := map[string]interface{}{
		"knowledge_graph_kwd":           "entity",
		"compilation_template_ids":      []string{"tree-1"},
		"compilation_template_kind_kwd": "tree",
		"compile_kwd":                   "tree",
	}
	meta, scope := resolveGraphBucket(row, map[string]map[string]interface{}{
		"tree-1": {"template_name": "Tree", "kind": "tree"},
	}, "doc-1")
	if meta["template_id"] != "tree-1" || meta["template_name"] != "Tree" {
		t.Fatalf("meta = %#v, want resolved template metadata", meta)
	}
	if got := scope["compilation_template_ids"].([]string); len(got) != 1 || got[0] != "tree-1" {
		t.Fatalf("scope = %#v, want template-scoped raw-row filter", scope)
	}
}

func TestBuildDocumentGraphTemplateShells_PreservesTemplateMetadata(t *testing.T) {
	templates := buildDocumentGraphTemplateShells([]string{"tree-1"}, map[string]map[string]interface{}{
		"tree-1": {"template_name": "Tree", "kind": "tree"},
	})
	if len(templates) != 1 {
		t.Fatalf("got %d templates, want 1", len(templates))
	}
	if templates[0].TemplateID != "tree-1" || templates[0].TemplateName != "Tree" || templates[0].Kind != "tree" {
		t.Fatalf("template = %#v, want metadata for tree-1", templates[0])
	}
	if templates[0].Entities == nil || templates[0].Relations == nil {
		t.Fatal("empty template collections must be non-nil")
	}
}

// TestTemplateDisplayKind_PrefersTemplateRow locks the shells-path kind rule:
// the template row's kind wins over the canonical stored keyword ("graph"),
// so keyword no-match shells answer in the same dialect as the normal-mode
// bucket ("knowledge_graph") and the frontend keeps recognizing the template.
func TestTemplateDisplayKind_PrefersTemplateRow(t *testing.T) {
	if got := templateDisplayKind("graph", "knowledge_graph"); got != "knowledge_graph" {
		t.Errorf("templateDisplayKind(graph, knowledge_graph) = %q, want knowledge_graph", got)
	}
	if got := templateDisplayKind("graph", ""); got != "graph" {
		t.Errorf("templateDisplayKind(graph, \"\") = %q, want row-kind fallback graph", got)
	}
}

// TestStructureRowSourceOrder_MinChunkOrder verifies a row's source position is
// the smallest chunk_order_int among its source_chunk_ids, and that a row with
// no resolvable chunks reports ok=false (so it sorts to the end).
func TestStructureRowSourceOrder_MinChunkOrder(t *testing.T) {
	order := map[string]int{"c1": 5, "c2": 2, "c3": 9}
	row := map[string]interface{}{"source_chunk_ids": []interface{}{"c1", "c2", "c3"}}
	got, ok := structureRowSourceOrder(row, order)
	if !ok || got != 2 {
		t.Fatalf("structureRowSourceOrder = (%d,%v), want (2,true)", got, ok)
	}
	if _, ok := structureRowSourceOrder(map[string]interface{}{"source_chunk_ids": []string{"zz"}}, order); ok {
		t.Fatal("expected ok=false when no source chunk resolves")
	}
}

// TestNormalizeRelationEndpoints_WhitespaceInsensitive verifies an endpoint that
// differs from the entity name only by the space character (half-width U+0020
// vs ideographic U+3000) is still aligned to the entity, so the exact-name map
// lookup downstream (frontend tree building) matches it.
func TestNormalizeRelationEndpoints_WhitespaceInsensitive(t *testing.T) {
	entities := []StructureGraphNode{{"name": "第一章 文忠公", "type": "title"}}
	relations := []StructureGraphRelation{{"from": "第一章\u3000文忠公", "to": "某句", "type": "include"}}
	out := normalizeRelationEndpoints(entities, relations)
	if out[0]["from"] != "第一章 文忠公" {
		t.Errorf("from = %q, want the entity name 第一章 文忠公", out[0]["from"])
	}
	if out[0]["to"] != "某句" {
		t.Errorf("to = %q, want unchanged when no entity matches", out[0]["to"])
	}
}

// TestGraphSourceDocIDsDocScopeFallback verifies doc-level structure rows use
// their own doc_id as source provenance, while dataset-level rows never fall
// back to the dataset id stored in doc_id.
func TestGraphSourceDocIDsDocScopeFallback(t *testing.T) {
	got := graphSourceDocIDs(nil, map[string]interface{}{"scope_kwd": "doc", "doc_id": "d1"})
	if !reflect.DeepEqual(got, []string{"d1"}) {
		t.Fatalf("doc-scope source_doc_ids = %#v, want [d1]", got)
	}
	got = graphSourceDocIDs(nil, map[string]interface{}{"scope_kwd": "dataset", "doc_id": "kb"})
	if len(got) != 0 {
		t.Fatalf("dataset-scope source_doc_ids = %#v, want empty", got)
	}
	got = graphSourceDocIDs(nil, map[string]interface{}{
		"scope_kwd": "doc", "doc_id": "d1", "source_doc_ids": []string{"d2"},
	})
	if !reflect.DeepEqual(got, []string{"d2"}) {
		t.Fatalf("explicit source_doc_ids = %#v, want [d2]", got)
	}
}

// TestCopyFilterNilMapIsWritable verifies copyFilter feeds call sites that write
// into the returned map immediately, so a nil input must still produce a
// writable (non-nil) map.
func TestCopyFilterNilMapIsWritable(t *testing.T) {
	got := copyFilter(nil)
	if got == nil {
		t.Fatal("copyFilter(nil) returned nil; callers that write to the result would panic")
	}
	got["knowledge_graph_kwd"] = []string{"entity"}
	if len(got) != 1 {
		t.Fatalf("copyFilter(nil) map has %d entries, want 1", len(got))
	}
}
