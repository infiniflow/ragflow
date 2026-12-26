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
	"slices"
	"strings"
	"testing"
	"time"

	"ragflow/internal/common"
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

func initWikiTokenizer(t *testing.T) {
	t.Helper()
	if !tokenizer.IsInitialized() {
		if err := tokenizer.Init(&tokenizer.PoolConfig{MinSize: 1, MaxSize: 2}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(tokenizer.Close)
	}
}

func TestRemoveMergedWikiLinksToDeletedPages(t *testing.T) {
	initWikiTokenizer(t)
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
			"type_kwd":                      "entity",
			"name_kwd":                      "Engine",
			"entity_type_kwd":               "other",
			"content_with_weight":           `{"name":"Engine","type":"other","description":"existing"}`,
			"source_doc_ids":                []string{"d1"},
			"source_chunk_ids":              []string{"c1"},
		},
		{"id": "old", "scope_kwd": "doc", "doc_id": "d1", "compile_kwd": "graph", "compilation_template_ids": []string{"tpl1"},
			"type_kwd": "entity", "name_kwd": "engine", "entity_type_kwd": "other", "content_with_weight": "existing", "source_chunk_ids": []string{"c1"}},
	}}
	w := engineWriter{eng: eng}
	err := w.MergeStructure(context.Background(), "t1", "kb1", []kccommon.Product{{
		DocID: "d2", TemplateID: "tpl1", Kind: "graph", Variant: kccommon.VariantStructure, Content: "incoming",
		Meta: map[string]any{"name": "engine", "entity_type": "component", "source_chunk_ids": []string{"c2"}},
	}}, map[string][]string{"d2": nil})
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

// An unclassified mention joins a unique class. When another class arrives,
// that mention must split back out until the name becomes unambiguous again.
func TestWriteMergedStructureKeepsClassesApart(t *testing.T) {
	eng := &structureStore{fakeEngine: &fakeEngine{engineType: "elasticsearch"}}
	w := engineWriter{eng: eng}
	merge := func(doc, class string) {
		t.Helper()
		var products []kccommon.Product
		if class != "" {
			row := map[string]any{
				"id": doc + "-entity", "scope_kwd": "doc", "doc_id": doc, "available_int": 1,
				"compile_kwd": "ontology", "compilation_template_ids": []string{"tpl1"}, "type_kwd": "entity",
				"name_kwd": "engine", "entity_type_kwd": class, "content_with_weight": doc, "mention_count_int": 1,
			}
			eng.searchChunks = append(eng.searchChunks, row)
			p, ok := productFromChunkMap(row, "t1", kccommon.VariantStructure)
			if !ok {
				t.Fatalf("could not decode entity: %v", row)
			}
			products = append(products, p)
		}
		if err := w.MergeStructure(t.Context(), "t1", "kb1", products, map[string][]string{doc: nil}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want map[string][]string) {
		t.Helper()
		for _, row := range eng.searchChunks {
			if row["scope_kwd"] != "dataset" || row["type_kwd"] != "entity" {
				continue
			}
			class := structureEntityTypeKey(asString(row["entity_type_kwd"]))
			docs, ok := want[class]
			if !ok || !slices.Equal(firstStringSlice(row["source_doc_ids"]), docs) ||
				row["mention_count_int"] != len(docs) || structureRowPayload(row)["description"] != strings.Join(docs, "\n") {
				t.Fatalf("unexpected aggregate for class %q: %v, want docs %v", class, row, docs)
			}
			delete(want, class)
		}
		if len(want) > 0 {
			t.Fatalf("missing class rows: %v", want)
		}
	}
	merge("d1", "other")
	merge("d2", "component")
	check(map[string][]string{"component": {"d1", "d2"}})
	merge("d3", "pump")
	check(map[string][]string{"": {"d1"}, "component": {"d2"}, "pump": {"d3"}})
	if err := w.StripMergedSources(t.Context(), "t1", "kb1", []string{"d3"}); err != nil {
		t.Fatal(err)
	}
	merge("d3", "")
	check(map[string][]string{"component": {"d1", "d2"}})
}

func TestMergeStructureKeepsManualContractUntilFreshEvidence(t *testing.T) {
	// The operator corrected d1's authorization after d1 and d2 were folded.
	old := common.NewActionContract()
	old.Set(common.AuthorizationField, "manager", "A manager must approve.")
	edited := old.Clone()
	edited.SetManual(common.AuthorizationField, "director")
	edited.Set("failure_policy", "rollback", "Roll back on failure.")
	id := datasetLevelStructureID("t1", "kb1", "tpl1", structureBucket{Name: "refund", Type: "action", CompileKwd: "ontology"})
	eng := &structureStore{fakeEngine: &fakeEngine{engineType: "elasticsearch", searchChunks: []map[string]any{
		{"id": "d1-entity", "scope_kwd": "doc", "doc_id": "d1", "available_int": 1,
			"compile_kwd": "ontology", "compilation_template_ids": []string{"tpl1"}, "type_kwd": "entity",
			"name_kwd": "refund", "entity_type_kwd": "action", "content_with_weight": "Refund", "contract": old},
		{"id": id, "scope_kwd": "dataset", "source_doc_ids": []string{"d1", "d2"},
			"compile_kwd": "ontology", "compilation_template_ids": []string{"tpl1"}, "type_kwd": "entity",
			"name_kwd": "refund", "entity_type_kwd": "action", "contract": edited,
			"review_status_kwd": "accepted", "review_by_kwd": "editor", "review_at_flt": 42.0, "review_note": "corrected"},
	}}}
	w := engineWriter{eng: eng}
	merge := func(next common.ActionContract, replaced map[string][]string) common.ActionContract {
		t.Helper()
		p := kccommon.Product{DocID: "d3", TemplateID: "tpl1", Kind: "ontology", Variant: kccommon.VariantStructure,
			Meta: map[string]any{"kind": "entity", "name": "refund", "entity_type": "action", "contract": next}}
		if err := w.MergeStructure(t.Context(), "t1", "kb1", []kccommon.Product{p}, replaced); err != nil {
			t.Fatal(err)
		}
		for _, row := range eng.searchChunks {
			if row["id"] != id {
				continue
			}
			if !slices.Equal(firstStringSlice(row["source_doc_ids"]), []string{"d1", "d3"}) {
				t.Fatalf("unexpected contributors: %v", row["source_doc_ids"])
			}
			if row["review_status_kwd"] != "accepted" || row["review_by_kwd"] != "editor" || row["review_at_flt"] != 42.0 || row["review_note"] != "corrected" {
				t.Fatalf("lost review on the same action: %v", row)
			}
			got := common.ParseActionContract(row["contract"])
			if got.Value("failure_policy") != nil || !slices.Contains(firstStringSlice(row["contract_missing_kwd"]), "failure_policy") {
				t.Fatalf("retracted d2 still supplies failure policy: %v", row)
			}
			return got
		}
		t.Fatalf("missing action %s", id)
		return common.ActionContract{}
	}

	next := common.NewActionContract()
	next.Set("preconditions", "paid", "The order must be paid.")
	got := merge(next, map[string][]string{"d2": nil, "d3": nil})
	if got.Value("preconditions") != "paid" || got.Value(common.AuthorizationField) != "director" || got.Provenance(common.AuthorizationField) != common.ContractProvenanceManual {
		t.Fatalf("unrelated change lost the edit or new evidence: %v", got)
	}
	next.Set(common.AuthorizationField, "owner", "The owner must approve.")
	got = merge(next, map[string][]string{"d3": nil})
	if got.Value(common.AuthorizationField) != "owner" || got.Quote(common.AuthorizationField) != "The owner must approve." {
		t.Fatalf("fresh evidence did not replace the edit: %v", got)
	}
}

// TestWriteMergedStructureStampsTheModelVersion covers the dataset row's model
// version: a bucket extracted by a published version carries it, and a bucket
// with no published version (0) writes no column at all, so "unversioned" stays
// one state rather than "absent" plus "zero".
func TestWriteMergedStructureStampsTheModelVersion(t *testing.T) {
	eng := &fakeEngine{}
	w := engineWriter{eng: eng}
	if err := w.writeStructureBuckets(t.Context(), "t1", "kb1", []structureBucket{
		{Name: "Acme Corp", Type: "organization", Description: "company", CompileKwd: "knowledge_graph", TemplateKind: "knowledge_graph", TemplateID: "tpl1", TemplateVersion: 3},
		{Name: "Beta Ltd", Type: "organization", Description: "company", CompileKwd: "knowledge_graph", TemplateKind: "knowledge_graph", TemplateID: "tpl1"},
	}); err != nil {
		t.Fatalf("writeStructureBuckets: %v", err)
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

// The previous document contributes its scalar and list entries even when
// the new batch mentions only the list.
func TestWriteMergedStructureKeepsStoredAttributes(t *testing.T) {
	eng := &fakeEngine{engineType: "elasticsearch", searchChunks: []map[string]any{
		{"id": "stored", "scope_kwd": "dataset", "type_kwd": "entity", "compile_kwd": "graph",
			"compilation_template_ids": []string{"tpl1"}, "name_kwd": "virginia woolf", "entity_type_kwd": "person", "source_doc_ids": []string{"d1"}},
		{"id": "doc-entity", "scope_kwd": "doc", "doc_id": "d1", "type_kwd": "entity", "compile_kwd": "graph", "available_int": 1,
			"compilation_template_ids": []string{"tpl1"}, "name_kwd": "virginia woolf", "entity_type_kwd": "person",
			"content_with_weight": `{"name":"Virginia Woolf","type":"person"}`,
			"attr":                map[string]any{"birth_date": "1882-01-25", "occupation": []any{"writer"}}},
	}}
	w := engineWriter{eng: eng}
	if err := w.MergeStructure(t.Context(), "t1", "kb1", []kccommon.Product{{
		DocID: "d2", TemplateID: "tpl1", Kind: "graph", Variant: kccommon.VariantStructure, Content: "English writer",
		Meta: map[string]any{"name": "Virginia Woolf", "entity_type": "person", "attr": map[string]any{"occupation": []any{"writer", "publisher"}}},
	}}, map[string][]string{"d2": nil}); err != nil {
		t.Fatalf("MergeStructure: %v", err)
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
	if err := w.writeStructureBuckets(context.Background(), "t1", "kb1", []structureBucket{{
		Name: "Acme Corp", Type: "organization", Description: "company", CompileKwd: "knowledge_graph", TemplateKind: "knowledge_graph",
	}}); err != nil {
		t.Fatalf("writeStructureBuckets: %v", err)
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
	buckets := []structureBucket{
		{Name: "Acme Corp -> Beta Ltd", Type: "relation", FromEntity: "Acme Corp", ToEntity: "Beta Ltd", RelationType: "supplies", Description: "supply", CompileKwd: "knowledge_graph", TemplateKind: "knowledge_graph"},
		{Name: "Acme Corp -> Beta Ltd", Type: "relation", FromEntity: "Acme Corp", ToEntity: "Beta Ltd", RelationType: "owns", Description: "ownership", CompileKwd: "knowledge_graph", TemplateKind: "knowledge_graph"},
	}
	if err := w.writeStructureBuckets(context.Background(), "t1", "kb1", buckets); err != nil {
		t.Fatalf("writeStructureBuckets: %v", err)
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
			"type_kwd":                      "entity",
			"name_kwd":                      "Engine",
			"entity_type_kwd":               "component",
			"content_with_weight":           `{"name":"Engine","type":"component","description":"existing"}`,
		},
	}}
	w := engineWriter{eng: eng}
	err := w.MergeStructure(context.Background(), "t1", "kb1", []kccommon.Product{{
		DocID: "d2", TemplateID: "tpl1", Variant: kccommon.VariantStructure, Kind: "graph", Meta: map[string]any{"name": " "},
	}}, map[string][]string{"d2": nil})
	if err != nil {
		t.Fatal(err)
	}
	if eng.lastDeleteCond != nil {
		t.Fatalf("invalid bucket must not delete the existing row: %v", eng.lastDeleteCond)
	}
}

// A later batch may not have resolved the endpoint classes. Rebuild the
// assertion from both documents without losing the earlier classes.
func TestWriteMergedStructureKeepsStoredClassesForClasslessBucket(t *testing.T) {
	oldID := "dataset_structure_old_relation"
	eng := &fakeEngine{engineType: "elasticsearch", searchChunks: []map[string]any{
		{"id": oldID, "scope_kwd": "dataset", "type_kwd": "relation", "compile_kwd": "graph",
			"compilation_template_ids": []string{"tpl1"}, "source_doc_ids": []string{"d1"},
			"from_entity_kwd": "acme corp", "to_entity_kwd": "beta ltd", "from_type_kwd": "organization", "to_type_kwd": "organization",
			"content_with_weight": `{"type":"supplies","from":"Acme Corp","to":"Beta Ltd","description":"existing"}`},
		{"id": "doc-relation", "scope_kwd": "doc", "doc_id": "d1", "available_int": 1, "type_kwd": "relation", "compile_kwd": "graph",
			"compilation_template_ids": []string{"tpl1"}, "from_entity_kwd": "acme corp", "to_entity_kwd": "beta ltd",
			"from_type_kwd": "organization", "to_type_kwd": "organization", "content_with_weight": `{"type":"supplies","description":"existing"}`},
	}}
	for _, name := range []string{"acme corp", "beta ltd"} {
		eng.searchChunks = append(eng.searchChunks, map[string]any{
			"id": name, "scope_kwd": "dataset", "type_kwd": "entity", "compile_kwd": "graph", "name_kwd": name,
			"entity_type_kwd": "organization", "compilation_template_ids": []string{"tpl1"}, "source_doc_ids": []string{"d1"},
		})
	}
	w := engineWriter{eng: eng}
	err := w.MergeStructure(t.Context(), "t1", "kb1", []kccommon.Product{{
		DocID: "d2", TemplateID: "tpl1", Kind: "graph", Variant: kccommon.VariantStructure, Content: "recompiled",
		Meta: map[string]any{"kind": "relation", "from": "Acme Corp", "to": "Beta Ltd", "relation_type": "supplies"},
	}}, map[string][]string{"d2": nil})
	if err != nil {
		t.Fatal(err)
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
	if !slices.Equal(firstStringSlice(row["source_doc_ids"]), []string{"d1", "d2"}) || structureRowPayload(row)["description"] != "existing\nrecompiled" {
		t.Fatalf("lost a relation contribution: %v", row)
	}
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

// TestMergeStructure_RemovesGhostOnly covers G3: structure dataset rows
// whose source docs are ALL deleted are ghosts and removed; rows that still have
// a surviving source doc are kept.
func TestMergeStructure_RemovesGhostOnly(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity", searchChunks: []map[string]interface{}{
		{"id": "row_ghost", "type_kwd": "entity", "compile_kwd": "graph", "name_kwd": "ghost", "source_doc_ids": []any{"d1", "d2"}}, // all deleted -> ghost
		{"id": datasetLevelStructureID("t1", "kb1", "graph", structureBucket{Name: "a", CompileKwd: "graph"}), "compile_kwd": "graph", "type_kwd": "entity", "name_kwd": "a", "source_doc_ids": []any{"d1", "d3"}},
		{"id": "a3", "doc_id": "d3", "scope_kwd": "doc", "type_kwd": "entity", "name_kwd": "a", "compile_kwd": "graph", "content_with_weight": "survives"}, // d3 survives -> keep
	}}
	w := engineWriter{eng: eng}
	if err := w.MergeStructure(context.Background(), "t1", "kb1", nil, map[string][]string{"d1": nil, "d2": nil}); err != nil {
		t.Fatalf("MergeStructure: %v", err)
	}
	if eng.lastDeleteCond == nil {
		t.Fatal("DeleteChunks not called")
	}
	ids, ok := eng.lastDeleteCond["id"].([]string)
	if !ok || len(ids) != 1 || ids[0] != "row_ghost" {
		t.Fatalf("ghost ids = %v, want [row_ghost]", eng.lastDeleteCond["id"])
	}
}

// TestMergeStructure_NoGhostsNoDelete covers G3: when every structure row
// still has a surviving source doc, no delete is issued.
func TestMergeStructure_NoGhostsNoDelete(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity", searchChunks: []map[string]interface{}{
		{"id": datasetLevelStructureID("t1", "kb1", "graph", structureBucket{Name: "a", CompileKwd: "graph"}), "compile_kwd": "graph", "type_kwd": "entity", "name_kwd": "a", "source_doc_ids": []any{"d1", "d3"}},
		{"id": "a3", "doc_id": "d3", "scope_kwd": "doc", "type_kwd": "entity", "name_kwd": "a", "compile_kwd": "graph", "content_with_weight": "survives"},
	}}
	before := len(eng.deleteConds)
	w := engineWriter{eng: eng}
	if err := w.MergeStructure(context.Background(), "t1", "kb1", nil, map[string][]string{"d1": nil}); err != nil {
		t.Fatalf("MergeStructure: %v", err)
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

// A later batch must have the same effect as folding all the contributing
// documents together, including when a document is delivered again.
func TestIncrementalStructureMerge(t *testing.T) {
	ctx := context.Background()
	eng := &fakeEngine{engineType: "infinity"}
	w := engineWriter{eng: eng}
	document := func(doc, desc string, count int, vector []float64) []map[string]any {
		rows := []map[string]any{
			{"id": doc + "-a", "type_kwd": "entity", "name_kwd": "a", "entity_type_kwd": "person", "content_with_weight": desc},
			{"id": doc + "-b", "type_kwd": "entity", "name_kwd": "b", "content_with_weight": "B"},
			{"id": doc + "-r", "type_kwd": "relation", "from_entity_kwd": "a", "to_entity_kwd": "b", "content_with_weight": `{"type":"knows","description":"` + desc + `"}`},
		}
		for _, row := range rows {
			row["doc_id"] = doc
			row["scope_kwd"] = "doc"
			row["compile_kwd"] = "graph"
			row["mention_count_int"] = int32(count)
			row["source_chunk_ids"] = []string{desc}
			row["q_2_vec"] = vector
		}
		return rows
	}
	merge := func(docs ...[]map[string]any) {
		t.Helper()
		eng.insertedChunks = nil
		var inputs []kccommon.Product
		replaced := map[string][]string{}
		for _, doc := range docs {
			for _, row := range doc {
				p, ok := productFromChunkMap(row, "t1", kccommon.VariantStructure)
				if !ok {
					t.Fatal("invalid fixture", row)
				}
				replaced[p.DocID] = []string{string(p.Variant)}
				inputs = append(inputs, p)
			}
		}
		if err := w.MergeStructure(ctx, "t1", "kb1", inputs, replaced); err != nil {
			t.Fatal(err)
		}
	}
	check := func(description string, count int, vector []float64, chunks, sources []string) {
		t.Helper()
		seen := 0
		for _, row := range eng.insertedChunks {
			if row["name_kwd"] != "a" && row["type_kwd"] != "relation" {
				continue
			}
			seen++
			if got := structureRowPayload(row)["description"]; got != description {
				t.Errorf("%s description = %q, want %q", row["type_kwd"], got, description)
			}
			for field, want := range map[string]any{"mention_count_int": count, "q_2_vec": vector, "source_chunk_ids": chunks, "source_doc_ids": sources} {
				if !reflect.DeepEqual(row[field], want) {
					t.Errorf("%s %s = %v, want %v", row["type_kwd"], field, row[field], want)
				}
			}
		}
		if seen != 2 {
			t.Fatalf("got %d rows, want an entity and a relation", seen)
		}
	}
	a := document("d1", "first", 2, []float64{1, 0})
	b := document("d2", "second", 3, []float64{0, 1})
	merge(b, a)
	check("first\nsecond", 5, []float64{0.5, 0.5}, []string{"first", "second"}, []string{"d1", "d2"})
	merge(a)
	eng.searchChunks = append(eng.insertedChunks, a...)
	merge(b)
	check("first\nsecond", 5, []float64{0.5, 0.5}, []string{"first", "second"}, []string{"d1", "d2"})
	eng.searchChunks = append(append(eng.insertedChunks, a...), b...)
	merge(a)
	check("first\nsecond", 5, []float64{0.5, 0.5}, []string{"first", "second"}, []string{"d1", "d2"})
	eng.searchChunks = append(append(eng.insertedChunks, a...), b...)
	updated := document("d1", "changed", 1, []float64{0, 1})
	merge(updated)
	check("changed\nsecond", 4, []float64{0, 1}, []string{"changed", "second"}, []string{"d1", "d2"})
	eng.searchChunks = append(append(eng.insertedChunks, updated...), b...)
	eng.insertedChunks = nil
	if err := w.MergeStructure(ctx, "t1", "kb1", nil, map[string][]string{"d2": nil}); err != nil {
		t.Fatal(err)
	}
	check("changed", 1, []float64{0, 1}, []string{"changed"}, []string{"d1"})

	// Nine independent completions for the same entity and edge.
	eng.searchChunks = nil
	var stored []map[string]any
	var ids []string
	for i := 1; i <= 9; i++ {
		id := fmt.Sprintf("d%d", i)
		doc := document(id, id, 1, []float64{1, 0})
		merge(doc)
		stored = append(stored, doc...)
		ids = append(ids, id)
		eng.searchChunks = append(eng.insertedChunks, stored...)
	}
	check(strings.Join(ids, "\n"), 9, []float64{1, 0}, ids, ids)
}

func TestStructureMergeUsesExistingEndpointsWithinTemplate(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity"}
	for _, name := range []string{"a", "b"} {
		eng.searchChunks = append(eng.searchChunks, map[string]any{
			"id": name, "name_kwd": name, "compile_kwd": "graph", "type_kwd": "entity",
			"compilation_template_ids": []string{"one"}, "source_doc_ids": []string{"d1"},
		})
	}
	edge := kccommon.Product{DocID: "d2", TemplateID: "one", Kind: "graph", Variant: kccommon.VariantStructure, Content: "met",
		Meta: map[string]any{"kind": "relation", "from": "A", "to": "B"}}
	other := edge
	other.TemplateID = "two"
	w := engineWriter{eng: eng}
	if err := w.MergeStructure(t.Context(), "t1", "kb1", []kccommon.Product{edge, other}, map[string][]string{"d2": {"structure"}}); err != nil {
		t.Fatal(err)
	}
	var edges int
	for _, row := range eng.insertedChunks {
		if row["type_kwd"] == "kg_build_meta" {
			continue
		}
		if row["type_kwd"] != "relation" || !reflect.DeepEqual(row["compilation_template_ids"], []string{"one"}) {
			t.Fatalf("unexpected write: %v", row)
		}
		edges++
	}
	if edges != 1 {
		t.Fatalf("got %d edges, want one", edges)
	}
}

func TestStructureProductsSkipDisabledDocuments(t *testing.T) {
	row := map[string]any{"compile_kwd": "graph", "type_kwd": "entity", "name_kwd": "a", "content_with_weight": "first", "available_int": int32(0)}
	if _, ok := productFromChunkMap(row, "t1", kccommon.VariantStructure); ok {
		t.Fatal("disabled document re-entered the graph")
	}
	row["available_int"] = int32(1)
	if _, ok := productFromChunkMap(row, "t1", kccommon.VariantStructure); !ok {
		t.Fatal("enabled document was skipped")
	}
}

func TestMergeStructureRevisitsEdgesWhenEndpointChanges(t *testing.T) {
	ctx := t.Context()
	eng := &fakeEngine{engineType: "elasticsearch"}
	w := engineWriter{eng: eng}
	row := func(doc, name string) map[string]any {
		return map[string]any{"id": doc, "doc_id": doc, "scope_kwd": "doc", "compile_kwd": "graph",
			"type_kwd": "entity", "name_kwd": name, "content_with_weight": name, "compilation_template_ids": []string{"one"}}
	}
	a, b := row("d1", "a"), row("d2", "b")
	edge := func(doc, template string, available int) map[string]any {
		return map[string]any{"id": "edge-" + doc, "doc_id": doc, "scope_kwd": "doc", "compile_kwd": "graph",
			"compilation_template_ids": []string{template}, "type_kwd": "relation", "available_int": available,
			"from_entity_kwd": "A", "to_entity_kwd": "B", "content_with_weight": `{"type":"knows","description":"met"}`}
	}
	ab := edge("d2", "one", 1)
	merge := func(doc string, rows ...map[string]any) {
		t.Helper()
		eng.insertedChunks = nil
		var products []kccommon.Product
		for _, r := range rows {
			p, ok := productFromChunkMap(r, "t1", kccommon.VariantStructure)
			if !ok {
				t.Fatal("invalid fixture", r)
			}
			products = append(products, p)
		}
		if err := w.MergeStructure(ctx, "t1", "kb1", products, map[string][]string{doc: {"structure"}}); err != nil {
			t.Fatal(err)
		}
	}
	merge("d2", b, ab)
	for _, r := range eng.insertedChunks {
		if r["type_kwd"] == "relation" {
			t.Fatal("edge materialized without A")
		}
	}
	eng.searchChunks = append(eng.insertedChunks, b, ab, edge("d3", "two", 1), edge("d4", "one", 0))
	merge("d1", a)
	var edgeID string
	for _, r := range eng.insertedChunks {
		if r["type_kwd"] != "relation" {
			continue
		}
		if edgeID != "" || structureRowPayload(r)["description"] != "met" || !reflect.DeepEqual(r["source_doc_ids"], []string{"d2"}) {
			t.Fatalf("unexpected edge %v", r)
		}
		edgeID = asString(r["id"])
	}
	if edgeID == "" {
		t.Fatal("edge missing when A arrived after B")
	}
	eng.searchChunks = append(eng.searchChunks, eng.insertedChunks...)
	merge("d1")
	if !slices.Contains(firstStringSlice(eng.lastDeleteCond["id"]), edgeID) {
		t.Errorf("edge remained after retracting A: %v", eng.deleteConds)
	}
}

func TestMergeStructureRetriesMissingInfinityAggregate(t *testing.T) {
	// A failed delete-then-insert removed the aggregate. Only the surviving
	// document's row remains when the retraction is retried.
	eng := &fakeEngine{engineType: "infinity", searchChunks: []map[string]any{{
		"id": "row", "doc_id": "survivor", "scope_kwd": "doc", "type_kwd": "entity", "name_kwd": "a", "compile_kwd": "graph",
		"content_with_weight": "survivor", "mention_count_int": int32(2),
	}}}
	w := engineWriter{eng: eng}
	if err := w.MergeStructure(t.Context(), "t1", "kb1", nil, map[string][]string{"removed": nil}); err != nil {
		t.Fatal(err)
	}
	for _, row := range eng.insertedChunks {
		if row["type_kwd"] == "entity" && row["mention_count_int"] == 2 && structureRowPayload(row)["description"] == "survivor" {
			return
		}
	}
	t.Fatalf("missing survivor: %v", eng.insertedChunks)
}

func TestMergeStructureInfinityRecoveryRespectsClaimScope(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity", searchChunks: []map[string]any{
		{"id": "unrequested", "doc_id": "current", "scope_kwd": "doc", "compile_kwd": "mind_map", "type_kwd": "entity", "name_kwd": "x", "content_with_weight": "x"},
		{"id": "other", "doc_id": "later", "scope_kwd": "doc", "compile_kwd": "mind_map", "type_kwd": "entity", "name_kwd": "y", "content_with_weight": "y"},
	}}
	w := engineWriter{eng: eng}
	if err := w.MergeStructure(t.Context(), "t1", "kb1", nil, map[string][]string{"current": {"structure"}}); err != nil {
		t.Fatal(err)
	}
	if len(eng.insertedChunks) > 0 {
		t.Fatalf("graph-only claim restored unrelated mind map rows: %v", eng.insertedChunks)
	}
}

func TestMergeStructureRecoversUnreplacedVariant(t *testing.T) {
	// A delete-then-insert lost a shared mind map. The retry also claims
	// a graph completion from the surviving document.
	eng := &fakeEngine{engineType: "infinity", searchChunks: []map[string]any{
		{"id": "previous", "doc_id": "survivor", "scope_kwd": "doc", "type_kwd": "entity", "name_kwd": "old", "compile_kwd": "graph", "content_with_weight": "old"},
		{"id": "recover", "doc_id": "survivor", "scope_kwd": "doc", "type_kwd": "entity", "name_kwd": "map", "compile_kwd": "mind_map", "content_with_weight": "map"},
	}}
	w := engineWriter{eng: eng}
	graph := kccommon.Product{DocID: "survivor", Variant: kccommon.VariantStructure, Kind: "graph", Content: "new", Meta: map[string]any{"name": "new", "kind": "entity"}}
	if err := w.MergeStructure(t.Context(), "t", "kb", []kccommon.Product{graph}, map[string][]string{"removed": nil, "survivor": {"structure"}}); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, row := range eng.insertedChunks {
		if row["type_kwd"] == "entity" {
			names = append(names, asString(row["name_kwd"]))
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"map", "new"}) {
		t.Fatalf("got %v, want surviving mind map and new graph", names)
	}
}

func TestStripMergedSourcesPreservesStructureProvenance(t *testing.T) {
	eng := &stripEngine{fakeEngine: &fakeEngine{}, rows: []map[string]any{
		{"id": "shared", "scope_kwd": "dataset", "type_kwd": "entity", "compile_kwd": "graph", "source_doc_ids": []string{"removed", "other"}},
		{"id": "last", "scope_kwd": "dataset", "type_kwd": "relation", "compile_kwd": "mind_map", "source_doc_ids": []string{"removed"}},
	}}
	if err := (engineWriter{eng: eng}).StripMergedSources(t.Context(), "t", "kb", []string{"removed"}); err != nil {
		t.Fatal(err)
	}
	if len(eng.updated) > 0 || len(eng.deleteConds) != 1 || !slices.Equal(firstStringSlice(eng.deleteConds[0]["id"]), []string{"last"}) {
		t.Fatalf("only the fully retracted edge should be removed: updates %v deletes %v", eng.updated, eng.deleteConds)
	}
}

func TestProcessBatchUnscopedStructureSupport(t *testing.T) {
	tree := kccommon.Product{DocID: "doc", Variant: kccommon.VariantTree, Content: "summary", Meta: map[string]any{"kind": "root"}}
	graph := kccommon.Product{DocID: "doc", Variant: kccommon.VariantStructure, Meta: map[string]any{"kind": "entity", "name": "A"}}
	mindmap := graph
	mindmap.Variant = kccommon.VariantMindmap
	event := func(kind EventType, variants ...string) BacklogEntry {
		return BacklogEntry{DocID: "doc", EventType: string(kind), Variants: variants}
	}
	all := event(EventTypeCompleted)
	deleted := event(EventTypeDeleted, "tree")
	completed := event(EventTypeCompleted, "tree")
	for _, tc := range []struct {
		name            string
		engine          string
		events          []BacklogEntry
		products        []kccommon.Product
		wantUnsupported bool
	}{
		{"tree only", "oceanbase", []BacklogEntry{all}, []kccommon.Product{tree}, false},
		{"tree after deletion", "oceanbase", []BacklogEntry{deleted, completed}, []kccommon.Product{tree}, false},
		{"tree re-enabled", "oceanbase", []BacklogEntry{event(EventTypeDisabled, "tree"), event(EventTypeEnabled, "tree")}, []kccommon.Product{tree}, false},
		{"tree replacing old graph", "elasticsearch", []BacklogEntry{all}, []kccommon.Product{tree}, false},
		{"tree after deletion with stale graph", "elasticsearch", []BacklogEntry{deleted, completed}, []kccommon.Product{tree}, false},
		{"graph output", "oceanbase", []BacklogEntry{deleted, all}, []kccommon.Product{tree, graph}, true},
		{"mind map output", "oceanbase", []BacklogEntry{all}, []kccommon.Product{mindmap}, true},
		{"explicit graph without output", "oceanbase", []BacklogEntry{event(EventTypeCompleted, "structure")}, nil, true},
		{"explicit graph retraction", "oceanbase", []BacklogEntry{event(EventTypeDeleted, "structure"), completed}, []kccommon.Product{tree}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nav := installRecordingNav(t)
			eng := &fakeEngine{engineType: tc.engine}
			if tc.engine == "elasticsearch" {
				eng.searchChunks = []map[string]any{{
					"id": "old", "type_kwd": "entity", "scope_kwd": "dataset", "compile_kwd": "graph", "name_kwd": "A", "source_doc_ids": []string{"doc"},
				}}
			}
			consumer := NewConsumer(NewFakeScheduler(), WithReader(&fakeReader{products: tc.products}), WithWriter(engineWriter{eng: eng}),
				WithDeduperFactory(func(context.Context, string) (Deduper, error) { return NewNoopDeduper(), nil }),
				withWikiContributionStore(&memoryWikiContributionStore{items: map[string]wikiDocumentContribution{}}))
			err := consumer.processBatch(t.Context(), "tenant", "kb", "", tc.events, nil)
			if tc.wantUnsupported {
				if err == nil || !strings.Contains(err.Error(), "dataset structure graph unsupported") {
					t.Fatalf("expected unsupported graph error, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(nav.upserted) != 1 || nav.upserted[0].Summary != tree.Content {
				t.Fatalf("missing navigation summary: %v", nav.upserted)
			}
			if tc.engine == "elasticsearch" && !slices.ContainsFunc(eng.deleteConds, func(cond map[string]any) bool {
				return slices.Contains(firstStringSlice(cond["id"]), "old")
			}) {
				t.Fatalf("stale graph survived: %v", eng.deleteConds)
			}
		})
	}
}
