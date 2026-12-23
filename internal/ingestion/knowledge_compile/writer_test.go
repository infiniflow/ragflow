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

package knowledge_compile

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/tokenizer"
)

type wikiLinkUpdateEngine struct {
	engine.DocEngine
	rows    []map[string]any
	updates map[string]map[string]interface{}
}

func (e *wikiLinkUpdateEngine) GetType() string { return "elasticsearch" }
func (e *wikiLinkUpdateEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	field, terms := "", map[string]struct{}{}
	for _, candidate := range []string{"outlinks_kwd", "related_kb_pages_kwd"} {
		if raw, ok := req.Filter[candidate].([]string); ok {
			field = candidate
			for _, term := range raw {
				terms[term] = struct{}{}
			}
			break
		}
	}
	rows := make([]map[string]any, 0)
	for _, source := range e.rows {
		matched := false
		for _, link := range kccommon.MetaStringSlice(source, field) {
			if _, ok := terms[link]; ok {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		row := make(map[string]any, len(req.SelectFields))
		for _, field := range req.SelectFields {
			if value, ok := source[field]; ok {
				row[field] = value
			}
		}
		rows = append(rows, row)
		if len(rows) == req.Limit {
			break
		}
	}
	return &types.SearchResult{Chunks: rows, Total: int64(len(rows))}, nil
}
func (e *wikiLinkUpdateEngine) UpdateChunks(_ context.Context, condition, values map[string]interface{}, _, _ string) error {
	id := condition["id"].(string)
	e.updates[id] = values
	for _, row := range e.rows {
		if row["id"] != id {
			continue
		}
		for key, value := range values {
			row[key] = value
		}
	}
	return nil
}

func TestRemoveMergedWikiLinksToDeletedPages(t *testing.T) {
	if !tokenizer.IsInitialized() {
		if err := tokenizer.Init(&tokenizer.PoolConfig{MinSize: 1, MaxSize: 2}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(tokenizer.Close)
	}
	engine := &wikiLinkUpdateEngine{
		rows: []map[string]any{{
			"id":                   "page-alpha",
			"content_with_weight":  "[Beta](artifact/kb/entity/beta) and [Gamma](artifact/kb/entity/gamma)",
			"outlinks_kwd":         []string{"entity/beta", "entity/gamma"},
			"related_kb_pages_kwd": []string{"entity/beta", "entity/gamma"},
		}},
		updates: make(map[string]map[string]interface{}),
	}
	w := engineWriter{eng: engine}
	deleted := []kccommon.Product{{Meta: map[string]any{"slug": "entity/beta"}}}
	if err := w.removeMergedWikiLinksToPages(context.Background(), "tenant", "kb", deleted); err != nil {
		t.Fatalf("removeMergedWikiLinksToPages: %v", err)
	}
	update := engine.updates["page-alpha"]
	if got := update["content_with_weight"]; got != "Beta and [Gamma](artifact/kb/entity/gamma)" {
		t.Errorf("content_with_weight = %v, want deleted link rendered as plain text", got)
	}
	for _, field := range []string{"outlinks_kwd", "related_kb_pages_kwd"} {
		if got, want := update[field], []string{"entity/gamma"}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %#v, want %#v", field, got, want)
		}
	}
}

func TestWriteMergedWikiPageRejectsTokenizerFailure(t *testing.T) {
	if tokenizer.IsInitialized() {
		t.Fatal("test requires an uninitialized tokenizer pool")
	}
	eng := &fakeEngine{engineType: "elasticsearch"}
	writer := engineWriter{eng: eng}
	page := kccommon.Product{Variant: kccommon.VariantWiki, Content: "Deep sea observation", Meta: map[string]any{"title": "Ocean Centre"}}
	if err := writer.WriteMerged(t.Context(), "tenant", "kb", []kccommon.Product{page}); err == nil || len(eng.insertedChunks) != 0 {
		t.Fatalf("failed tokenization must prevent the page insert: err=%v, inserted=%d", err, len(eng.insertedChunks))
	}
}

// A later shard can fail after an earlier shard contained only valid empty
// text. Tokenization must finish for every row before any insert is submitted.
func TestWriteMergedRejectsLaterShardTokenizerFailureBeforeAnyInsert(t *testing.T) {
	if tokenizer.IsInitialized() {
		t.Fatal("test requires an uninitialized tokenizer pool")
	}
	eng := &fakeEngine{engineType: "elasticsearch"}
	writer := engineWriter{eng: eng}
	products := make([]kccommon.Product, 0, writeMergedBatchSize+1)
	for i := 0; i < writeMergedBatchSize; i++ {
		products = append(products, kccommon.Product{Variant: kccommon.VariantWiki, Meta: map[string]any{
			"kind": "page", "slug": fmt.Sprintf("empty-%d", i),
		}})
	}
	products = append(products, kccommon.Product{Variant: kccommon.VariantWiki,
		Content: "Deep sea observation", Meta: map[string]any{"kind": "page", "slug": "failure"}})
	if err := writer.WriteMerged(t.Context(), "tenant", "kb", products); err == nil || len(eng.insertedChunks) != 0 {
		t.Fatalf("failed tokenization must precede every insert: err=%v, inserted=%d", err, len(eng.insertedChunks))
	}
}

func TestWriteMergedWikiSectionDoesNotResolvePageLanguage(t *testing.T) {
	eng := &fakeEngine{engineType: "elasticsearch"}
	writer := engineWriter{eng: eng, resolveLanguage: func(context.Context, string) (string, error) {
		return "", errors.New("unexpected page language lookup")
	}}
	section := kccommon.Product{Variant: kccommon.VariantWiki, Content: "Section body", Meta: map[string]any{"kind": "section"}}
	if err := writer.WriteMerged(t.Context(), "tenant", "kb", []kccommon.Product{section}); err != nil || len(eng.insertedChunks) != 1 {
		t.Fatalf("section-only writes should be unaffected: err=%v, inserted=%d", err, len(eng.insertedChunks))
	}
}

// TestMergedChunkMapKeepsWikiFields locks the fix for the merged-row metadata
// gap: the dataset-level merged row written by mergedChunkMap must carry the
// wiki page fields (entity_type_kwd/topic_kwd/title_kwd/slug_kwd/...) that the
// artifact API (ListArtifacts/ListWikiTopics) and page renderers read. Without
// them the compilation page surfaces no wiki pages from the merged products.
func TestMergedChunkMapKeepsWikiFields(t *testing.T) {
	p := kccommon.Product{
		ID: "merged-1", DocID: "kb1", TenantID: "t1", Variant: kccommon.VariantWiki,
		Content: "# Alpha\n\n**Body** links to [Beta](entity/beta).",
		Vector:  []float32{0.1, 0.2, 0.3},
		Meta: map[string]any{
			"kind":             "page",
			"slug":             "entity/alpha",
			"title":            "Alpha",
			"page_type":        "entity",
			"topic":            " Knowledge / Core / Alpha ",
			"summary":          "A page about Alpha",
			"entity_names":     []string{"Alpha"},
			"related_kb_pages": []string{"entity/beta"},
			"source_doc_ids":   []string{"d1"},
			"source_chunk_ids": []string{"c1"},
		},
	}
	now := time.Now()
	m := mergedChunkMap("t1", "kb1", "run-abc", "hash-123", now, p)

	cases := map[string]string{
		"slug_kwd":            "entity/alpha",
		"title_kwd":           "Alpha",
		"entity_type_kwd":     "entity",
		"topic_kwd":           "Knowledge/Core/Alpha",
		"summary_with_weight": "A page about Alpha",
		"content_with_weight": p.Content,
		"plan_kwd":            "run-abc",
		"input_hash_kwd":      "hash-123",
	}
	// The wall-clock audit fields must be stamped from `now`, not omitted.
	if m["create_time"] != now.Format("2006-01-02 15:04:05") {
		t.Errorf("create_time = %v, want %v", m["create_time"], now.Format("2006-01-02 15:04:05"))
	}
	if m["create_timestamp_flt"] != float64(now.Unix()) {
		t.Errorf("create_timestamp_flt = %v, want %v", m["create_timestamp_flt"], float64(now.Unix()))
	}
	for k, want := range cases {
		if got, _ := m[k].(string); got != want {
			t.Errorf("merged row[%q] = %q, want %q", k, got, want)
		}
	}
	if _, ok := m["md_with_weight"]; ok {
		t.Fatal("merged Wiki rows must not duplicate the body in md_with_weight")
	}
	if v, _ := m["entity_names_kwd"].([]string); len(v) != 1 || v[0] != "Alpha" {
		t.Errorf("entity_names_kwd = %#v, want [Alpha]", m["entity_names_kwd"])
	}
	if m["doc_id"] != "kb1" || m["available_int"] != 1 {
		t.Errorf("merged flags wrong: doc_id=%v available_int=%v", m["doc_id"], m["available_int"])
	}
	// No kc_* key may be persisted: they exist in no engine mapping, and
	// Infinity rejects an insert that carries an unknown column.
	for k := range m {
		if strings.HasPrefix(k, "kc_") {
			t.Errorf("merged row must not persist the non-schema field %q", k)
		}
	}
	if m["q_3_vec"] == nil {
		t.Errorf("vector column missing")
	}
}

// TestProductFromChunkMapRestoresWikiFields locks the reader side: the wiki page
// columns must be reconstructed into the product Meta so the merge step can carry
// them onto the merged row.
func TestProductFromChunkMapRestoresWikiFields(t *testing.T) {
	c := map[string]interface{}{
		"id":                   "wiki/1",
		"doc_id":               "d1",
		"compile_kwd":          "wiki_page",
		"content_with_weight":  "# Alpha\n\nBody",
		"slug_kwd":             "entity/alpha",
		"page_type_kwd":        "entity",
		"topic_kwd":            "Alpha",
		"title_kwd":            "Alpha",
		"summary_with_weight":  "A page about Alpha",
		"entity_names_kwd":     []interface{}{"Alpha"},
		"related_kb_pages_kwd": []interface{}{"entity/beta"},
		"depth_int":            float64(2),
	}
	p, ok := productFromChunkMap(c, "t1", kccommon.VariantWiki)
	if !ok {
		t.Fatalf("productFromChunkMap returned not-ok")
	}
	want := map[string]string{
		"slug": "entity/alpha", "page_type": "entity", "topic": "Alpha",
		"title": "Alpha", "summary": "A page about Alpha",
	}
	for k, v := range want {
		if got, _ := p.Meta[k].(string); got != v {
			t.Errorf("meta[%q] = %q, want %q", k, got, v)
		}
	}
	if v, _ := p.Meta["section_level"].(int64); v != 2 {
		t.Errorf("section_level = %v, want 2", p.Meta["section_level"])
	}
	if v, _ := p.Meta["entity_names"].([]string); len(v) != 1 || v[0] != "Alpha" {
		t.Errorf("entity_names = %#v, want [Alpha]", p.Meta["entity_names"])
	}
	if p.Merged {
		t.Errorf("per-doc row must not be marked merged")
	}
}

func TestWriteMergedStructureMigratesTypeScopedEntityID(t *testing.T) {
	oldID := "dataset_structure_old_type_identity"
	eng := &fakeEngine{engineType: "infinity", searchChunks: []map[string]interface{}{
		{
			"id":                            oldID,
			"compile_kwd":                   "hypergraph",
			"compilation_template_ids":      []string{"tpl1"},
			"compilation_template_kind_kwd": "knowledge_graph",
			"knowledge_graph_kwd":           "entity",
			"name_kwd":                      "Engine",
			"entity_type_kwd":               "other",
			"content_with_weight":           `{"name":"Engine","type":"other","description":"existing"}`,
			"source_doc_ids":                []string{"d1"},
			"source_chunk_ids":              []string{"c1"},
		},
	}}
	w := engineWriter{eng: eng}
	err := w.WriteMergedStructure(context.Background(), "t1", "kb1", []StructureBucket{{
		Name: "engine", Type: "component", Description: "incoming", CompileKwd: "hypergraph",
		TemplateID: "tpl1", TemplateKind: "knowledge_graph", SourceDocIDs: []string{"d2"}, SourceChunkIDs: []string{"c2"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(eng.insertedChunks) == 0 {
		t.Fatal("new structure row was not inserted")
	}
	var entity map[string]interface{}
	for _, row := range eng.insertedChunks {
		if row["type_kwd"] == "entity" {
			entity = row
			break
		}
	}
	if entity == nil {
		t.Fatalf("inserted rows contain no entity: %+v", eng.insertedChunks)
	}
	if _, ok := entity["knowledge_graph_kwd"]; ok {
		t.Fatalf("new entity row still writes knowledge_graph_kwd: %+v", entity)
	}
	var foundBuildMeta bool
	for _, row := range eng.insertedChunks {
		if row["type_kwd"] == "kg_build_meta" {
			foundBuildMeta = true
			if _, ok := row["knowledge_graph_kwd"]; ok {
				t.Fatalf("new build marker still writes knowledge_graph_kwd: %+v", row)
			}
		}
	}
	if !foundBuildMeta {
		t.Fatalf("inserted rows contain no type_kwd=kg_build_meta marker: %+v", eng.insertedChunks)
	}
	if entity["id"] == oldID {
		t.Fatalf("old type-scoped id was reused: %v", entity["id"])
	}
	if entity["entity_type_kwd"] != "component" {
		t.Fatalf("specific incoming type should replace existing other: %v", entity["entity_type_kwd"])
	}
	if got := firstStringSlice(entity["source_doc_ids"]); len(got) != 2 {
		t.Fatalf("source documents were not migrated: %v", got)
	}
	ids, ok := eng.lastDeleteCond["id"].([]string)
	if !ok || len(ids) != 1 || ids[0] != oldID {
		t.Fatalf("superseded id was not deleted: %v", eng.lastDeleteCond)
	}
}

// TestWriteMergedStructureKeepsClassesApart covers the class-agnostic fallback's
// limit: when a name carries two classes, a stored classless row cannot be
// resolved onto either of them, so its sources must stay out of both rows rather
// than being filed under a class the extractor never stated.
func TestWriteMergedStructureKeepsClassesApart(t *testing.T) {
	eng := &fakeEngine{searchChunks: []map[string]interface{}{
		{
			"id":                            "dataset_structure_classless",
			"compile_kwd":                   "hypergraph",
			"compilation_template_ids":      []string{"tpl1"},
			"compilation_template_kind_kwd": "knowledge_graph",
			"knowledge_graph_kwd":           "entity",
			"name_kwd":                      "Engine",
			"entity_type_kwd":               "other",
			"content_with_weight":           `{"name":"Engine","type":"other","description":"existing"}`,
			"source_doc_ids":                []string{"d1"},
		},
	}}
	w := engineWriter{eng: eng}
	err := w.WriteMergedStructure(context.Background(), "t1", "kb1", []StructureBucket{
		{Name: "Engine", Type: "component", Description: "as a component", CompileKwd: "hypergraph", TemplateID: "tpl1", TemplateKind: "knowledge_graph", SourceDocIDs: []string{"d2"}},
		{Name: "Engine", Type: "pump", Description: "as a pump", CompileKwd: "hypergraph", TemplateID: "tpl1", TemplateKind: "knowledge_graph", SourceDocIDs: []string{"d3"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var seen int
	for _, row := range eng.insertedChunks {
		if row["type_kwd"] != "entity" {
			continue
		}
		seen++
		docs := firstStringSlice(row["source_doc_ids"])
		if len(docs) != 1 || docs[0] == "d1" {
			t.Fatalf("classless row's sources leaked into %v: %v", row["entity_type_kwd"], docs)
		}
	}
	if seen != 2 {
		t.Fatalf("want one row per class, got %d entity rows", seen)
	}
}

// TestWriteMergedStructureStampsTheModelVersion covers the dataset row's model
// version: a bucket extracted by a published version carries it, and a bucket
// with no published version (0) writes no column at all, so "unversioned" stays
// one state rather than "absent" plus "zero".
func TestWriteMergedStructureStampsTheModelVersion(t *testing.T) {
	eng := &fakeEngine{}
	w := engineWriter{eng: eng}
	if err := w.WriteMergedStructure(context.Background(), "t1", "kb1", []StructureBucket{
		{Name: "Acme Corp", Type: "organization", Description: "company", CompileKwd: "knowledge_graph", TemplateKind: "knowledge_graph", TemplateID: "tpl1", TemplateVersion: 3},
		{Name: "Beta Ltd", Type: "organization", Description: "company", CompileKwd: "knowledge_graph", TemplateKind: "knowledge_graph", TemplateID: "tpl1"},
	}); err != nil {
		t.Fatalf("WriteMergedStructure: %v", err)
	}
	seen := map[string]bool{}
	for _, row := range eng.insertedChunks {
		if row["type_kwd"] != "entity" {
			continue
		}
		name, _ := row["name_kwd"].(string)
		seen[name] = true
		switch name {
		case "acme corp":
			if row["compilation_template_version_int"] != 3 {
				t.Errorf("versioned row = %v, want 3", row["compilation_template_version_int"])
			}
		case "beta ltd":
			if v, ok := row["compilation_template_version_int"]; ok {
				t.Errorf("unversioned row = %v, want no column", v)
			}
		}
	}
	if !seen["acme corp"] || !seen["beta ltd"] {
		t.Fatalf("inserted rows = %+v, want both entities", eng.insertedChunks)
	}
}

// TestWriteMergedStructureKeepsStoredAttributes covers the attribute fold against
// the stored row: a batch that recompiles one document still has to carry the
// values the documents compiled earlier contributed to the same instance, so the
// stored `attr` is folded into the written row instead of being replaced by this
// batch's own. A scalar only the stored row states survives, and a list both sides
// state accumulates rather than dropping either side's items.
func TestWriteMergedStructureKeepsStoredAttributes(t *testing.T) {
	eng := &fakeEngine{searchChunks: []map[string]interface{}{
		{
			"id":                            "dataset_structure_stored_attr",
			"compile_kwd":                   "hypergraph",
			"compilation_template_ids":      []string{"tpl1"},
			"compilation_template_kind_kwd": "knowledge_graph",
			"knowledge_graph_kwd":           "entity",
			"name_kwd":                      "virginia woolf",
			"entity_type_kwd":               "person",
			"content_with_weight":           `{"name":"Virginia Woolf","type":"person"}`,
			"source_doc_ids":                []string{"d1"},
			"attr": map[string]interface{}{
				"birth_date": "1882-01-25",
				"occupation": []interface{}{"writer"},
			},
		},
	}}
	w := engineWriter{eng: eng}
	if err := w.WriteMergedStructure(context.Background(), "t1", "kb1", []StructureBucket{{
		Name: "Virginia Woolf", Type: "person", Description: "English writer",
		CompileKwd: "hypergraph", TemplateID: "tpl1", TemplateKind: "knowledge_graph",
		SourceDocIDs: []string{"d2"},
		Attr:         map[string]any{"occupation": []any{"writer", "publisher"}},
	}}); err != nil {
		t.Fatalf("WriteMergedStructure: %v", err)
	}
	var entity map[string]interface{}
	for _, row := range eng.insertedChunks {
		if row["type_kwd"] == "entity" {
			entity = row
			break
		}
	}
	if entity == nil {
		t.Fatalf("inserted rows contain no entity: %+v", eng.insertedChunks)
	}
	if got := firstStringSlice(entity["source_doc_ids"]); len(got) != 2 {
		t.Fatalf("the stored row was not folded at all: %v", got)
	}
	attrs, _ := entity["attr"].(map[string]any)
	if attrs["birth_date"] != "1882-01-25" {
		t.Errorf("stored-only attribute was dropped: %#v", entity["attr"])
	}
	occupations, ok := bucketAttrList(attrs["occupation"])
	if !ok || len(occupations) != 2 || occupations[0] != "writer" || occupations[1] != "publisher" {
		t.Errorf("occupation = %#v, want [writer publisher]", attrs["occupation"])
	}
}

func TestWriteMergedStructureKeepsEntityKeywordLowercase(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity"}
	w := engineWriter{eng: eng}
	if err := w.WriteMergedStructure(context.Background(), "t1", "kb1", []StructureBucket{{
		Name: "Acme Corp", Type: "organization", Description: "company", CompileKwd: "knowledge_graph", TemplateKind: "knowledge_graph",
	}}); err != nil {
		t.Fatalf("WriteMergedStructure: %v", err)
	}
	for _, row := range eng.insertedChunks {
		if row["type_kwd"] != "entity" {
			continue
		}
		if row["name_kwd"] != "acme corp" {
			t.Errorf("name_kwd = %v, want normalized keyword acme corp", row["name_kwd"])
		}
		payload, _ := row["content_with_weight"].(string)
		if !strings.Contains(payload, `"name":"Acme Corp"`) {
			t.Errorf("entity payload = %s, want extracted spelling Acme Corp", payload)
		}
		for _, field := range []string{"content_ltks", "content_sm_ltks"} {
			text, _ := row[field].(string)
			if !strings.Contains(text, "company") || !strings.Contains(strings.ToLower(text), "acme corp") || strings.Contains(text, `"name":`) {
				t.Errorf("%s = %q, want searchable entity payload text", field, text)
			}
		}
		if _, exists := row["extra"]; exists {
			t.Fatalf("compiler must not write extra: %#v", row["extra"])
		}
		return
	}
	t.Fatal("inserted rows contain no entity")
}

func TestWriteMergedStructurePreservesDistinctRelationTypes(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity"}
	w := engineWriter{eng: eng}
	buckets := []StructureBucket{
		{Name: "Acme Corp -> Beta Ltd", Type: "relation", FromEntity: "Acme Corp", ToEntity: "Beta Ltd", RelationType: "supplies", Description: "supply", CompileKwd: "knowledge_graph", TemplateKind: "knowledge_graph"},
		{Name: "Acme Corp -> Beta Ltd", Type: "relation", FromEntity: "Acme Corp", ToEntity: "Beta Ltd", RelationType: "owns", Description: "ownership", CompileKwd: "knowledge_graph", TemplateKind: "knowledge_graph"},
	}
	if err := w.WriteMergedStructure(context.Background(), "t1", "kb1", buckets); err != nil {
		t.Fatalf("WriteMergedStructure: %v", err)
	}
	relations := map[string]bool{}
	for _, row := range eng.insertedChunks {
		if row["type_kwd"] != "relation" {
			continue
		}
		for _, field := range []string{"content_ltks", "content_sm_ltks"} {
			text, _ := row[field].(string)
			if !strings.Contains(strings.ToLower(text), "acme corp") || !strings.Contains(strings.ToLower(text), "beta ltd") || strings.Contains(text, `"from":`) {
				t.Errorf("%s = %q, want searchable relation payload text", field, text)
			}
		}
		payload, _ := row["content_with_weight"].(string)
		for _, relationType := range []string{"supplies", "owns"} {
			if strings.Contains(payload, `"type":"`+relationType+`"`) {
				relations[relationType] = true
			}
		}
	}
	if len(relations) != 2 || !relations["supplies"] || !relations["owns"] {
		t.Errorf("stored relation types = %v, want separate supplies and owns rows", relations)
	}
}

func TestWriteMergedStructureDoesNotDeleteForInvalidBucket(t *testing.T) {
	oldID := "dataset_structure_old"
	eng := &fakeEngine{engineType: "infinity", searchChunks: []map[string]interface{}{
		{
			"id":                            oldID,
			"compile_kwd":                   "hypergraph",
			"compilation_template_ids":      []string{"tpl1"},
			"compilation_template_kind_kwd": "knowledge_graph",
			"knowledge_graph_kwd":           "entity",
			"name_kwd":                      "Engine",
			"entity_type_kwd":               "component",
			"content_with_weight":           `{"name":"Engine","type":"component","description":"existing"}`,
		},
	}}
	w := engineWriter{eng: eng}
	err := w.WriteMergedStructure(context.Background(), "t1", "kb1", []StructureBucket{{
		Name: "Engine", Type: "component", CompileKwd: "hypergraph", TemplateID: "tpl1", TemplateKind: "knowledge_graph",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if eng.lastDeleteCond != nil {
		t.Fatalf("invalid bucket must not delete the existing row: %v", eng.lastDeleteCond)
	}
}

// A stored row that states its endpoint classes must still be found by a batch
// that could not resolve them (its endpoint entity was compiled in an earlier
// pass). The class copy then fills the bucket from the row, the recomputed id
// supersedes the old one, and the single row that remains carries the classes
// the stored row already had — without them the relation drops off the ontology
// graph on every partial rewrite.
func TestWriteMergedStructureKeepsStoredClassesForClasslessBucket(t *testing.T) {
	oldID := "dataset_structure_old_relation"
	eng := &fakeEngine{engineType: "infinity", searchChunks: []map[string]interface{}{{
		"id":                            oldID,
		"compile_kwd":                   "hypergraph",
		"compilation_template_ids":      []string{"tpl1"},
		"compilation_template_kind_kwd": "knowledge_graph",
		"type_kwd":                      "relation",
		"from_entity_kwd":               "acme corp",
		"to_entity_kwd":                 "beta ltd",
		"from_type_kwd":                 "organization",
		"to_type_kwd":                   "organization",
		"content_with_weight":           `{"type":"supplies","from":"Acme Corp","to":"Beta Ltd","description":"existing"}`,
		"source_doc_ids":                []string{"d1"},
	}}}
	w := engineWriter{eng: eng}
	err := w.WriteMergedStructure(context.Background(), "t1", "kb1", []StructureBucket{{
		Name:         "Acme Corp -> Beta Ltd",
		Type:         "relation",
		FromEntity:   "Acme Corp",
		ToEntity:     "Beta Ltd",
		RelationType: "supplies",
		Description:  "recompiled",
		CompileKwd:   "hypergraph",
		TemplateID:   "tpl1",
		TemplateKind: "knowledge_graph",
	}})
	if err != nil {
		t.Fatalf("WriteMergedStructure: %v", err)
	}
	var relations []map[string]interface{}
	for _, row := range eng.insertedChunks {
		if row["type_kwd"] == "relation" {
			relations = append(relations, row)
		}
	}
	if len(relations) != 1 {
		t.Fatalf("inserted %d relation rows, want exactly 1: %+v", len(relations), eng.insertedChunks)
	}
	row := relations[0]
	if row["from_type_kwd"] != "organization" || row["to_type_kwd"] != "organization" {
		t.Fatalf("endpoint classes = %v/%v, want the stored organization/organization",
			row["from_type_kwd"], row["to_type_kwd"])
	}
	// The superseded row is deleted, not left beside the new one: the two ids
	// describe the same assertion.
	if eng.lastDeleteCond == nil {
		t.Fatal("the superseded relation row was not deleted")
	}
	deleted := firstStringSlice(eng.lastDeleteCond["id"])
	if len(deleted) != 1 || deleted[0] != oldID {
		t.Fatalf("deleted ids = %v, want the stored row only", deleted)
	}
}

// TestDeleteMergedScopesToMergedWikiRows locks the W1 contract: DeleteMerged
// must only target dataset-level (available_int=1) wiki merged rows. The
// structural filter (kb_id + available_int + wiki page/section compile_kwd) is
// the source of truth, so a wrong tenant/kb can never cascade to per-document
// rows or to rows of other variants.
func TestDeleteMergedScopesToMergedWikiRows(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity"}
	w := engineWriter{eng: eng}
	if err := w.DeleteMerged(context.Background(), "t1", "kb1"); err != nil {
		t.Fatalf("DeleteMerged: %v", err)
	}
	cond := eng.lastDeleteCond
	if cond == nil {
		t.Fatal("engine.DeleteChunks was not called")
	}
	if cond["kb_id"] != "kb1" {
		t.Errorf("DeleteMerged kb_id = %v, want kb1", cond["kb_id"])
	}
	if cond["available_int"] != 1 {
		t.Errorf("DeleteMerged must scope to available_int=1, got %v", cond["available_int"])
	}
	variants, ok := cond["type_kwd"].([]string)
	if !ok {
		t.Fatalf("DeleteMerged must pass a compile_kwd string slice, got %T", cond["type_kwd"])
	}
	if len(variants) != 2 || variants[0] != compileKwdWikiPage || variants[1] != compileKwdWikiSection {
		t.Errorf("DeleteMerged compile_kwd = %v, want [%q %q]", variants, compileKwdWikiPage, compileKwdWikiSection)
	}
}

// TestDeleteMergedForVariant_EmptySetClearsAll covers B4/B1b: an empty variants
// slice (full rebuild) clears the full managed set — nav + wiki + structure
// compile_kwds — plus the structure scope_kwd="dataset" sweep.
func TestDeleteMergedForVariant_EmptySetClearsAll(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity"}
	w := engineWriter{eng: eng}
	if err := w.DeleteMergedForVariant(context.Background(), "t1", "kb1", nil); err != nil {
		t.Fatalf("DeleteMergedForVariant: %v", err)
	}
	if len(eng.deleteConds) != 2 {
		t.Fatalf("full clean issued %d deletes, want 2", len(eng.deleteConds))
	}
	for _, test := range []struct {
		row  map[string]interface{}
		want bool
	}{
		{map[string]interface{}{"kb_id": "kb1", "compile_kwd": "wiki", "type_kwd": "wiki_page", "available_int": 1}, true},
		{map[string]interface{}{"kb_id": "kb1", "compile_kwd": "wiki_page", "available_int": 1}, true},
		{map[string]interface{}{"kb_id": "kb1", "compile_kwd": "page_index", "type_kwd": "nav_doc", "available_int": 0}, true},
		{map[string]interface{}{"kb_id": "kb1", "compile_kwd": "graph", "type_kwd": "entity", "scope_kwd": "doc"}, false},
		{map[string]interface{}{"kb_id": "kb1", "compile_kwd": "wiki", "type_kwd": "wiki_page", "available_int": 0}, false},
		{map[string]interface{}{"kb_id": "kb2", "compile_kwd": "tree", "type_kwd": "nav_doc"}, false},
	} {
		if got := rowMatchesFilter(test.row, eng.deleteConds[0]); got != test.want {
			t.Errorf("full clean matched %v = %v, want %v", test.row, got, test.want)
		}
	}
	// The second delete sweeps structure scope_kwd="dataset".
	foundScope := false
	for _, cond := range eng.deleteConds {
		if cond["scope_kwd"] == "dataset" {
			foundScope = true
		}
	}
	if !foundScope {
		t.Error("full clean must also sweep scope_kwd=dataset")
	}
}

// TestDeleteMergedForVariant_WikiScopesToAvailableOne covers the per-variant
// wiki clean: it must issue a delete scoped to available_int=1 and the wiki
// page/section kwds (wiki merged rows carry available_int=1).
func TestDeleteMergedForVariant_WikiScopesToAvailableOne(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity"}
	w := engineWriter{eng: eng}
	if err := w.DeleteMergedForVariant(context.Background(), "t1", "kb1", []kccommon.Variant{kccommon.VariantWiki}); err != nil {
		t.Fatalf("DeleteMergedForVariant: %v", err)
	}
	if len(eng.deleteConds) != 1 {
		t.Fatalf("wiki clean should issue exactly one delete, got %d", len(eng.deleteConds))
	}
	cond := eng.deleteConds[0]
	if cond["available_int"] != 1 {
		t.Errorf("wiki clean must scope to available_int=1, got %v", cond["available_int"])
	}
	kwds, ok := cond["type_kwd"].([]string)
	if !ok || len(kwds) != 2 {
		t.Fatalf("wiki clean compile_kwd = %v, want [wiki_page wiki_section]", cond["type_kwd"])
	}
}

// TestDeleteMergedForVariant_StructureScopesToDataset covers the per-variant
// structure clean: dataset rows are tagged scope_kwd="dataset" (compile_kwd may
// be the inferred sub-kind), so the delete is scoped to scope_kwd="dataset".
func TestDeleteMergedForVariant_StructureScopesToDataset(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity"}
	w := engineWriter{eng: eng}
	if err := w.DeleteMergedForVariant(context.Background(), "t1", "kb1", []kccommon.Variant{kccommon.VariantStructure}); err != nil {
		t.Fatalf("DeleteMergedForVariant: %v", err)
	}
	if len(eng.deleteConds) != 1 {
		t.Fatalf("structure clean should issue exactly one delete, got %d", len(eng.deleteConds))
	}
	if eng.deleteConds[0]["scope_kwd"] != "dataset" {
		t.Errorf("structure clean must scope to scope_kwd=dataset, got %v", eng.deleteConds[0]["scope_kwd"])
	}
}

// TestDeleteMergedForVariant_WikiPlusNavCoversNavRows covers the combined-clean
// bug: each variant issues its OWN delete (one AND-ed filter would exclude the
// other's rows — nav rows carry available_int=0, structure rows scope_kwd=
// "dataset"). A wiki+tree clean must produce one wiki delete (available_int=1)
// and one nav delete (compile_kwd=dataset_nav, no available_int).
func TestDeleteMergedForVariant_WikiPlusNavCoversNavRows(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity"}
	w := engineWriter{eng: eng}
	if err := w.DeleteMergedForVariant(context.Background(), "t1", "kb1",
		[]kccommon.Variant{kccommon.VariantWiki, kccommon.VariantTree}); err != nil {
		t.Fatalf("DeleteMergedForVariant: %v", err)
	}
	if len(eng.deleteConds) != 2 {
		t.Fatalf("wiki+tree clean should issue 2 deletes (wiki + nav), got %d", len(eng.deleteConds))
	}
	var wikiCond, navCond map[string]interface{}
	for _, cond := range eng.deleteConds {
		if roles, ok := cond["type_kwd"].([]string); ok && len(roles) == 2 && roles[0] == "nav_doc" && roles[1] == "nav_cluster" {
			navCond = cond
		}
		if cond["available_int"] == 1 {
			wikiCond = cond
		}
	}
	if wikiCond == nil {
		t.Error("expected a wiki delete scoped to available_int=1")
	}
	if navCond == nil {
		t.Error("expected a nav delete scoped to nav_doc/nav_cluster")
	} else if _, hasAvail := navCond["available_int"]; hasAvail {
		t.Errorf("nav delete must not carry available_int (nav rows are 0), got %v", navCond["available_int"])
	}
}

// TestDeleteStructureForDocs_RemovesGhostOnly covers G3: structure dataset rows
// whose source docs are ALL deleted are ghosts and removed; rows that still have
// a surviving source doc are kept.
func TestDeleteStructureForDocs_RemovesGhostOnly(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity", searchChunks: []map[string]interface{}{
		{"id": "row_ghost", "source_doc_ids": []any{"d1", "d2"}}, // all deleted -> ghost
		{"id": "row_keep", "source_doc_ids": []any{"d1", "d3"}},  // d3 survives -> keep
	}}
	w := engineWriter{eng: eng}
	if err := w.DeleteStructureForDocs(context.Background(), "t1", "kb1", []string{"d1", "d2"}); err != nil {
		t.Fatalf("DeleteStructureForDocs: %v", err)
	}
	if eng.lastDeleteCond == nil {
		t.Fatal("DeleteChunks not called")
	}
	ids, ok := eng.lastDeleteCond["id"].([]string)
	if !ok || len(ids) != 1 || ids[0] != "row_ghost" {
		t.Fatalf("ghost ids = %v, want [row_ghost]", eng.lastDeleteCond["id"])
	}
}

// TestDeleteStructureForDocs_NoGhostsNoDelete covers G3: when every structure row
// still has a surviving source doc, no delete is issued.
func TestDeleteStructureForDocs_NoGhostsNoDelete(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity", searchChunks: []map[string]interface{}{
		{"id": "row_keep", "source_doc_ids": []any{"d1", "d3"}},
	}}
	before := len(eng.deleteConds)
	w := engineWriter{eng: eng}
	if err := w.DeleteStructureForDocs(context.Background(), "t1", "kb1", []string{"d1"}); err != nil {
		t.Fatalf("DeleteStructureForDocs: %v", err)
	}
	if len(eng.deleteConds) != before {
		t.Fatalf("no ghost should mean no delete, got %d deletes", len(eng.deleteConds)-before)
	}
}

// TestProductFromChunkMapRejectsDirtyKwd locks the dirty-row contract from the
// wiki_incremental plan (Claim 4): productFromChunkMap must reverse-map the raw
// compile_kwd via KwdToVariant and reject any row whose kwd does not map to the
// expected variant, including unknown / malformed kinds (e.g. "artifact_page",
// "garbage", empty). It must not silently fall back to a raw-string comparison.
// TestProductFromChunkMapRestoresAttributes covers the reader side of the dataset
// fold: the folded row's `attr` has to come back as Meta["attr"] so the bucket
// fold can carry the values onto the next dataset row. Both shapes an engine may
// hand a json column back in — the decoded object and its JSON text — must decode,
// because the fold cannot depend on which one a deployment produces.
func TestProductFromChunkMapRestoresAttributes(t *testing.T) {
	for _, tc := range []struct {
		name string
		attr interface{}
	}{
		{"decoded object", map[string]interface{}{"occupation": []interface{}{"writer"}}},
		{"json text", `{"occupation":["writer"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, ok := productFromChunkMap(map[string]interface{}{
				"id":                  "dataset_structure_1",
				"doc_id":              "kb1",
				"compile_kwd":         "hypergraph",
				"scope_kwd":           "dataset",
				"knowledge_graph_kwd": "entity",
				"name_kwd":            "virginia woolf",
				"entity_type_kwd":     "person",
				"content_with_weight": `{"name":"Virginia Woolf","type":"person"}`,
				"attr":                tc.attr,
			}, "t1", kccommon.VariantStructure)
			if !ok {
				t.Fatalf("productFromChunkMap returned not-ok")
			}
			attrs, _ := p.Meta["attr"].(map[string]any)
			if len(attrs) != 1 {
				t.Fatalf("meta[attr] = %#v, want the decoded object", p.Meta["attr"])
			}
			if list, ok := bucketAttrList(attrs["occupation"]); !ok || len(list) != 1 || list[0] != "writer" {
				t.Errorf("occupation = %#v, want [writer]", attrs["occupation"])
			}
		})
	}
}

func TestProductFromChunkMapRejectsDirtyKwd(t *testing.T) {
	base := map[string]interface{}{
		"id":                  "wiki/1",
		"doc_id":              "d1",
		"content_with_weight": "# Alpha",
	}
	dirtyKwds := []string{"artifact_page", "garbage", ""}
	for _, kwd := range dirtyKwds {
		c := map[string]interface{}{}
		for k, v := range base {
			c[k] = v
		}
		c["compile_kwd"] = kwd
		if p, ok := productFromChunkMap(c, "t1", kccommon.VariantWiki); ok {
			t.Errorf("dirty compile_kwd %q should be rejected, got product %+v", kwd, p)
		}
	}

	// Note: wiki_section maps to VariantWiki (page and section share the wiki
	// variant); the page/section distinction lives in Meta.kind and is enforced
	// by filterWikiPageCandidates, NOT by the variant dirty-row check. So a
	// wiki_section row legitimately satisfies a VariantWiki query here — the
	// section is dropped later by the kind filter.

	// A clean wiki_page row must pass for VariantWiki.
	good := map[string]interface{}{}
	for k, v := range base {
		good[k] = v
	}
	good["compile_kwd"] = compileKwdWikiPage
	if _, ok := productFromChunkMap(good, "t1", kccommon.VariantWiki); !ok {
		t.Errorf("clean wiki_page row should satisfy VariantWiki query")
	}
}
