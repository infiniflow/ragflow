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
	"slices"
	"strings"
	"testing"

	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/service/nav"
)

type fakeWriter struct {
	writeMergedCalls      int
	projectWikiGraphCalls int
}

func (f *fakeWriter) WriteMerged(context.Context, string, string, []kccommon.Product) error {
	f.writeMergedCalls++
	return nil
}
func (f *fakeWriter) SupportsDatasetStructure() bool { return true }
func (f *fakeWriter) MergeStructure(context.Context, string, string, []kccommon.Product, map[string][]string) error {
	return nil
}
func (f *fakeWriter) DeleteMergedForVariant(context.Context, string, string, []kccommon.Variant) error {
	return nil
}
func (f *fakeWriter) DeleteMerged(context.Context, string, string) error { return nil }
func (f *fakeWriter) DeleteDocLevelForDocs(context.Context, string, string, []string) error {
	return nil
}
func (f *fakeWriter) StripMergedSources(context.Context, string, string, []string) error {
	return nil
}
func (f *fakeWriter) ProjectWikiGraph(context.Context, string, string) error {
	f.projectWikiGraphCalls++
	return nil
}
func (f *fakeWriter) DropWikiGraph(context.Context, string, string) error { return nil }
func (f *fakeWriter) removeMergedWikiLinksToPages(context.Context, string, string, []kccommon.Product) error {
	return nil
}

// TestMergeStructureDataset_GroupsByName covers G1: structure products are
// bucketed by name, descriptions folded, source ids unioned, and only
// scope_kwd="dataset" structure rows written.
func TestMergeStructureDataset_GroupsByName(t *testing.T) {
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1",
			Content: "Engine desc A",
			Meta:    map[string]any{"name": "Engine", "entity_type": "component", "source_chunk_ids": []string{"c1"}}},
		{Variant: kccommon.VariantStructure, DocID: "d2",
			Content: "Engine desc B",
			Meta:    map[string]any{"name": "Engine", "entity_type": "component", "source_chunk_ids": []string{"c2"}}},
		// An unclassified mention joins the only known class for this name.
		{Variant: kccommon.VariantStructure, DocID: "d3",
			Content: "Engine desc C",
			Meta:    map[string]any{"name": "Engine", "entity_type": "other", "source_chunk_ids": []string{"c3"}}},
		// non-structure product ignored
		{Variant: kccommon.VariantWiki, DocID: "d4", Content: "wiki page",
			Meta: map[string]any{"name": "Ignored", "kind": "page"}},
	}
	buckets := structureBuckets(products, nil)
	if len(buckets) != 1 {
		t.Fatalf("want 1 bucket (Engine), got %d", len(buckets))
	}
	var engineBucket *structureBucket
	for i := range buckets {
		switch buckets[i].Name {
		case "Engine":
			engineBucket = &buckets[i]
		}
	}
	if engineBucket == nil {
		t.Fatalf("missing expected buckets: %+v", buckets)
	}
	if engineBucket.Type != "component" {
		t.Errorf("Engine type = %q, want component", engineBucket.Type)
	}
	if engineBucket.Description != "Engine desc A\nEngine desc B\nEngine desc C" {
		t.Errorf("Engine descriptions not folded: %q", engineBucket.Description)
	}
	if len(engineBucket.SourceDocIDs) != 3 {
		t.Errorf("Engine source doc union = %v, want [d1 d2 d3]", engineBucket.SourceDocIDs)
	}
}

func TestStructureBucketsSkipNonGraphProducts(t *testing.T) {
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, Kind: "ontology", DocID: "d1", Content: "first",
			Meta: map[string]any{"kind": "entity", "name": "A", "mention_count": 1}},
		{Variant: kccommon.VariantStructure, Kind: "ontology", DocID: "d1", Content: "second",
			Meta: map[string]any{"kind": "entity", "name": "B", "mention_count": 1}},
		{Variant: kccommon.VariantStructure, Kind: "ontology", DocID: "d1", Content: "rejected assertion",
			Meta: map[string]any{"kind": "held", "held_kind": "relation", "from": "A", "to": "B", "relation_type": "knows"}},
	}
	for _, kind := range []string{"hyperedge", "hypernode", "summary", "graph"} {
		products = append(products, kccommon.Product{Variant: kccommon.VariantStructure, Kind: "ontology", DocID: "d1", Content: kind,
			Meta: map[string]any{"kind": kind, "name": "A", "mention_count": 1}})
	}
	buckets := structureBuckets(products, nil)
	if len(buckets) != 2 || buckets[0].Name != "A" || buckets[0].MentionCount != 1 || buckets[0].Description != "first" || buckets[1].Name != "B" {
		t.Fatalf("non-graph products leaked into graph: %+v", buckets)
	}
}

// TestMergeStructureDataset_SplitsSameNameDifferentClasses covers the fold key
// carrying the class: a name shared by two classes must produce one dataset row
// per class, because a row states a single entity_type_kwd and folding them
// would make a class filter answer with one class's instances while dropping the
// other's (ontology2.md §3.2, 同名不同义).
func TestMergeStructureDataset_SplitsSameNameDifferentClasses(t *testing.T) {
	entity := func(docID, typ, chunk string) kccommon.Product {
		return kccommon.Product{
			Variant: kccommon.VariantStructure, DocID: docID, Content: "Apple desc " + typ,
			Meta: map[string]any{"name": "Apple", "entity_type": typ, "source_chunk_ids": []string{chunk}},
		}
	}
	products := []kccommon.Product{entity("d1", "fruit", "c1"), entity("d2", "company", "c2")}
	buckets := structureBuckets(products, nil)
	if len(buckets) != 2 {
		t.Fatalf("want one bucket per class, got %d: %+v", len(buckets), buckets)
	}
	byType := map[string]structureBucket{}
	for _, b := range buckets {
		byType[b.Type] = b
	}
	for _, want := range []struct{ typ, doc string }{{"fruit", "d1"}, {"company", "d2"}} {
		b, ok := byType[want.typ]
		if !ok {
			t.Fatalf("missing class %q in %+v", want.typ, buckets)
		}
		if len(b.SourceDocIDs) != 1 || b.SourceDocIDs[0] != want.doc {
			t.Errorf("class %q sources = %v, want [%s]", want.typ, b.SourceDocIDs, want.doc)
		}
	}
}

// TestMergeStructureDataset_ResolvesTheUnclassifiedFallback covers the flip side:
// "other" is the model's way of saying it could not classify, so when a name has
// exactly one class in the batch, that instance belongs to it — and when the name
// has two, the unclassified row stays its own row instead of being guessed into
// one class.
func TestMergeStructureDataset_ResolvesTheUnclassifiedFallback(t *testing.T) {
	entity := func(docID, typ string) kccommon.Product {
		return kccommon.Product{
			Variant: kccommon.VariantStructure, DocID: docID, Content: "Engine desc " + typ,
			Meta: map[string]any{"name": "Engine", "entity_type": typ},
		}
	}
	buckets := structureBuckets([]kccommon.Product{entity("d1", "component"), entity("d2", "other")}, nil)
	if len(buckets) != 1 || buckets[0].Type != "component" {
		t.Fatalf("unclassified instance should join the name's only class: %+v", buckets)
	}
	if len(buckets[0].SourceDocIDs) != 2 {
		t.Errorf("sources = %v, want both documents", buckets[0].SourceDocIDs)
	}

	buckets = structureBuckets([]kccommon.Product{
		entity("d1", "component"), entity("d2", "pump"), entity("d3", "other"),
	}, nil)
	if len(buckets) != 3 {
		t.Fatalf("ambiguous names must keep the unclassified row: got %d buckets: %+v", len(buckets), buckets)
	}
	for _, b := range buckets {
		if len(b.SourceDocIDs) != 1 {
			t.Errorf("class %q absorbed another class's sources: %v", b.Type, b.SourceDocIDs)
		}
	}
}

// TestMergeStructureDataset_KeepsTheNewestModelVersion covers the version stamp
// on a folded dataset bucket: a publish does not recompile the corpus, so one
// bucket can fold rows extracted by different model versions. It reports the
// newest, which is the version its latest rows come from.
func TestMergeStructureDataset_KeepsTheNewestModelVersion(t *testing.T) {
	entity := func(docID string, version int) kccommon.Product {
		return kccommon.Product{
			Variant: kccommon.VariantStructure, DocID: docID, Content: "Engine desc",
			Meta: map[string]any{
				"name": "Engine", "entity_type": "component",
				"compilation_template_version": version,
			},
		}
	}
	products := []kccommon.Product{entity("d1", 2), entity("d2", 5), entity("d3", 3)}
	buckets := structureBuckets(products, nil)
	if len(buckets) != 1 {
		t.Fatalf("want 1 bucket, got %d", len(buckets))
	}
	if buckets[0].TemplateVersion != 5 {
		t.Errorf("TemplateVersion = %d, want the newest 5", buckets[0].TemplateVersion)
	}
}

func TestMergeStructureDataset_IsolatesTemplates(t *testing.T) {
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1", TemplateID: "tpl1", Kind: "knowledge_graph", Content: "first", Meta: map[string]any{"name": "Engine", "entity_type": "component", "compile_kwd": "hypergraph"}},
		{Variant: kccommon.VariantStructure, DocID: "d2", TemplateID: "tpl2", Kind: "knowledge_graph", Content: "second", Meta: map[string]any{"name": "engine", "entity_type": "system", "compile_kwd": "hypergraph"}},
	}
	buckets := structureBuckets(products, nil)
	if len(buckets) != 2 {
		t.Fatalf("same-name entities from different templates must remain isolated: %+v", buckets)
	}
	seen := map[string]bool{}
	for _, bucket := range buckets {
		seen[bucket.TemplateID] = true
	}
	if !seen["tpl1"] || !seen["tpl2"] {
		t.Fatalf("template identities were lost: %+v", buckets)
	}
}

func TestStructureBucketsFilterOrphanRelations(t *testing.T) {
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, TemplateID: "graph", Meta: map[string]any{"kind": "entity", "name": "A", "entity_type": "person"}},
		{Variant: kccommon.VariantStructure, TemplateID: "graph", Meta: map[string]any{"kind": "entity", "name": "B"}},
		{Variant: kccommon.VariantStructure, TemplateID: "graph", DocID: "valid", Meta: map[string]any{"kind": "relation", "from": " A ", "to": "B"}},
		{Variant: kccommon.VariantStructure, TemplateID: "graph", DocID: "orphan", Meta: map[string]any{"kind": "relation", "from": "A", "to": "Missing"}},
		{Variant: kccommon.VariantStructure, TemplateID: "other", DocID: "cross-template", Meta: map[string]any{"kind": "relation", "from": "A", "to": "B"}},
		{Variant: kccommon.VariantStructure, TemplateID: "graph", DocID: "wrong-class", Meta: map[string]any{"kind": "relation", "from": "A", "from_type": "company", "to": "B"}},
	}
	got := structureBuckets(products, nil)
	found := slices.ContainsFunc(got, func(edge structureBucket) bool {
		return edge.FromEntity == "A" && edge.FromType == "person" && edge.ToEntity == "B" &&
			edge.TemplateID == "graph" && slices.Equal(edge.SourceDocIDs, []string{"valid"})
	})
	if len(got) != 3 || !found {
		t.Fatalf("want two entities and only the matching edge, got %+v", got)
	}
}

// TestMergeStructureDataset_RelationsNotDropped covers review issue 3: structure
// relation products (kind=relation with from/to, no name) must be folded into a
// dataset-level relation bucket instead of being silently dropped.
func TestMergeStructureDataset_RelationsNotDropped(t *testing.T) {
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "entity A",
			Meta: map[string]any{"kind": "entity", "name": "A"}},
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "entity B",
			Meta: map[string]any{"kind": "entity", "name": "B"}},
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "rel desc",
			Meta: map[string]any{"kind": "relation", "from": "A", "to": "B", "source_chunk_ids": []string{"c1"}}},
		{Variant: kccommon.VariantStructure, DocID: "d2", Content: "rel desc 2",
			Meta: map[string]any{"kind": "relation", "from": "A", "to": "B", "source_chunk_ids": []string{"c2"}}},
	}
	buckets := structureBuckets(products, nil)
	if len(buckets) != 3 {
		t.Fatalf("want 2 entity buckets and 1 relation bucket, got %d", len(buckets))
	}
	var b *structureBucket
	for i := range buckets {
		if buckets[i].Type == "relation" {
			b = &buckets[i]
			break
		}
	}
	if b == nil {
		t.Fatalf("missing relation bucket: %+v", buckets)
	}
	if b.Type != "relation" || b.FromEntity != "A" || b.ToEntity != "B" {
		t.Errorf("relation bucket = %+v, want Type=relation From=A To=B", b)
	}
	if len(b.SourceDocIDs) != 2 {
		t.Errorf("relation source doc union = %v, want [d1 d2]", b.SourceDocIDs)
	}
}

func TestMergeStructureDataset_NormalizesRelationIdentity(t *testing.T) {
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "entity A",
			Meta: map[string]any{"kind": "entity", "name": "A"}},
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "entity B",
			Meta: map[string]any{"kind": "entity", "name": "B"}},
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "first",
			Meta: map[string]any{"kind": "relation", "from": " A  ", "to": " B ", "relation_type": " Related  ", "source_chunk_ids": []string{"c1"}}},
		{Variant: kccommon.VariantStructure, DocID: "d2", Content: "second",
			Meta: map[string]any{"kind": "relation", "from": "a", "to": "b", "relation_type": "related", "source_chunk_ids": []string{"c2"}}},
	}
	buckets := structureBuckets(products, nil)
	if len(buckets) != 3 {
		t.Fatalf("normalized relation identity should produce two entity buckets and one relation bucket, got %d: %v", len(buckets), buckets)
	}
	var relationBucket *structureBucket
	for i := range buckets {
		if buckets[i].Type == "relation" {
			relationBucket = &buckets[i]
			break
		}
	}
	if relationBucket == nil {
		t.Fatalf("missing relation bucket: %+v", buckets)
	}
	if got := len(relationBucket.SourceDocIDs); got != 2 {
		t.Fatalf("relation source docs = %v, want two docs", buckets[0].SourceDocIDs)
	}
}

// TestMergeStructureDataset_DescriptionIsPlainText covers the description bug:
// the product Content is the doc row's content_with_weight JSON, so the dataset
// row's folded description must be the plain-text "description" field, NOT the raw
// JSON object (which would leak the whole entity payload into the rendered graph).
func TestMergeStructureDataset_DescriptionIsPlainText(t *testing.T) {
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1",
			Content: `{"category":"Person","description":"汉桓帝，禁锢善类","name":"桓帝","type":"entity"}`,
			Meta:    map[string]any{"name": "桓帝", "entity_type": "Person", "compile_kwd": "list", "source_chunk_ids": []string{"c1"}}},
	}
	buckets := structureBuckets(products, nil)
	if len(buckets) != 1 {
		t.Fatalf("want 1 bucket, got %d", len(buckets))
	}
	got := buckets[0].Description
	if got != "汉桓帝，禁锢善类" {
		t.Errorf("description = %q, want plain-text \"汉桓帝，禁锢善类\" (not the raw JSON payload)", got)
	}
	if strings.Contains(got, "{") || strings.Contains(got, "category") {
		t.Errorf("description leaked the JSON payload: %q", got)
	}
}

func TestStructureBucketDescriptionOrder(t *testing.T) {
	entity := map[string]any{"name": "Engine"}
	products := []kccommon.Product{
		{DocID: "d2", ID: "a", Variant: kccommon.VariantStructure, Content: "last", Meta: entity},
		{DocID: "d1", ID: "b", Variant: kccommon.VariantStructure, Content: `{"description":"middle"}`, Meta: entity},
		{DocID: "d1", ID: "a", Variant: kccommon.VariantStructure, Content: `{"description":"first"}`, Meta: entity},
	}
	buckets := structureBuckets(products, nil)
	if len(buckets) != 1 || buckets[0].Description != "first\nmiddle\nlast" {
		t.Fatalf("expected descriptions in document and product order, got %+v", buckets)
	}
}

func BenchmarkStructureBucketDescription(b *testing.B) {
	product := kccommon.Product{DocID: "doc", Variant: kccommon.VariantStructure,
		Content: strings.Repeat("x", 1024), Meta: map[string]any{"name": "Engine"}}
	products := make([]kccommon.Product, 512)
	for i := range products {
		products[i] = product
	}
	b.ReportAllocs()
	for b.Loop() {
		structureBuckets(products, nil)
	}
}

func TestMergeStructureDataset_DescriptionFallbacks(t *testing.T) {
	products := []kccommon.Product{
		{Variant: kccommon.VariantMindmap, DocID: "d1",
			Content: `{"name":"Root","type":"mindmap"}`,
			Meta:    map[string]any{"kind": "entity", "name": "Root", "entity_type": "mindmap"}},
		{Variant: kccommon.VariantMindmap, DocID: "d1",
			Content: `{"name":"Child","type":"mindmap"}`,
			Meta:    map[string]any{"kind": "entity", "name": "Child", "entity_type": "mindmap"}},
		{Variant: kccommon.VariantMindmap, DocID: "d1",
			Content: `{"from":"Root","to":"Child","type":"related"}`,
			Meta:    map[string]any{"kind": "relation", "from": "Root", "to": "Child", "relation_type": "related"}},
	}
	buckets := structureBuckets(products, nil)
	if len(buckets) != 3 {
		t.Fatalf("want two entity and one relation bucket, got %d", len(buckets))
	}
	for _, b := range buckets {
		switch b.Type {
		case "mindmap":
			want := b.Name
			if b.Description != want {
				t.Errorf("entity %q fallback description = %q, want %q", b.Name, b.Description, want)
			}
		case "relation":
			if b.Description != "Root related Child" {
				t.Errorf("relation fallback description = %q, want %q", b.Description, "Root related Child")
			}
		default:
			t.Errorf("unexpected bucket: %+v", b)
		}
	}
}

// TestMergeStructureDataset_DescriptionFallbackAppliedOnce covers the repeated
// -name bug: the searchable fallback text is a BUCKET-level value, so a bucket
// whose rows state no description must carry the name once — folding it per row
// repeated the same name as many times as the bucket had rows ("korean war\n
// korean war\nkorean war…"), which is what the instance view then rendered.
func TestMergeStructureDataset_DescriptionFallbackAppliedOnce(t *testing.T) {
	entity := func(docID string, attrs map[string]any) kccommon.Product {
		return kccommon.Product{
			Variant: kccommon.VariantStructure, DocID: docID,
			Content: `{"name":"Korean War","type":"event"}`,
			Meta: map[string]any{"kind": "entity", "name": "Korean War", "entity_type": "event",
				"source_chunk_ids": []string{"c-" + docID}, "attr": attrs},
		}
	}
	products := []kccommon.Product{entity("d1", nil), entity("d2", nil), entity("d3", nil)}
	buckets := structureBuckets(products, nil)
	if len(buckets) != 1 {
		t.Fatalf("want 1 bucket, got %d", len(buckets))
	}
	if got := buckets[0].Description; got != "Korean War" {
		t.Errorf("fallback description = %q, want exactly the name once", got)
	}
}

// TestMergeStructureDataset_DescriptionKeepsRealTextOnly covers the mixed case:
// the name fallback must not be folded in next to a description a document
// actually stated, so the folded description stays the plain text of the rows
// that had one.
func TestMergeStructureDataset_DescriptionKeepsRealTextOnly(t *testing.T) {
	withDesc := kccommon.Product{
		Variant: kccommon.VariantStructure, DocID: "d1",
		Content: `{"description":"Eisenhower ended the fighting in 1953.","name":"Korean War","type":"event"}`,
		Meta:    map[string]any{"kind": "entity", "name": "Korean War", "entity_type": "event"},
	}
	withoutDesc := kccommon.Product{
		Variant: kccommon.VariantStructure, DocID: "d2",
		Content: `{"name":"Korean War","type":"event"}`,
		Meta:    map[string]any{"kind": "entity", "name": "Korean War", "entity_type": "event"},
	}
	buckets := structureBuckets([]kccommon.Product{withoutDesc, withDesc, withoutDesc}, nil)
	if len(buckets) != 1 {
		t.Fatalf("want 1 bucket, got %d", len(buckets))
	}
	if got, want := buckets[0].Description, "Eisenhower ended the fighting in 1953."; got != want {
		t.Errorf("description = %q, want %q", got, want)
	}
}

// TestMergeStructureDataset_FoldsAttributes covers the dataset row carrying the
// declared datatype attributes: without the fold the merged row has no `attr` at
// all, so the instance views (which read dataset scope by default) showed every
// class with no attribute values.
func TestMergeStructureDataset_FoldsAttributes(t *testing.T) {
	entity := func(docID string, attrs map[string]any) kccommon.Product {
		return kccommon.Product{
			Variant: kccommon.VariantStructure, DocID: docID,
			Content: `{"description":"desc","name":"Virginia Woolf","type":"person"}`,
			Meta: map[string]any{"kind": "entity", "name": "Virginia Woolf", "entity_type": "person",
				"source_chunk_ids": []string{"c-" + docID}, "attr": attrs},
		}
	}
	products := []kccommon.Product{
		entity("d1", map[string]any{"occupation": []any{"writer"}, "birth_date": "1882-01-25"}),
		// A list unions its items; a scalar keeps the first value the corpus
		// stated, so a second document cannot overwrite it.
		entity("d2", map[string]any{"occupation": []any{"writer", "publisher"}, "birth_date": "1900-01-01"}),
	}
	buckets := structureBuckets(products, nil)
	if len(buckets) != 1 {
		t.Fatalf("want 1 bucket, got %d", len(buckets))
	}
	attrs := buckets[0].Attr
	occupations, _ := bucketAttrList(attrs["occupation"])
	if len(occupations) != 2 || occupations[0] != "writer" || occupations[1] != "publisher" {
		t.Errorf("occupation = %v, want [writer publisher]", attrs["occupation"])
	}
	if got := attrs["birth_date"]; got != "1882-01-25" {
		t.Errorf("birth_date = %v, want the first stated value", got)
	}
}

// TestMergeStructureDataset_CompileKwdIsAutotypeNotTemplateKind covers the
// Dataset rows retain the producing compilation kind, independent of extraction shape.
func TestMergeStructureDataset_CompileKwdIsCanonicalKind(t *testing.T) {
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1", Kind: "knowledge_graph", TemplateID: "tpl-graph",
			Content: "Engine desc",
			Meta:    map[string]any{"name": "Engine", "entity_type": "component", "compile_kwd": "hypergraph", "source_chunk_ids": []string{"c1"}}},
		{Variant: kccommon.VariantMindmap, DocID: "d2", Kind: "mind_map", TemplateID: "tpl-mindmap",
			Content: "Fuel desc",
			Meta:    map[string]any{"name": "Fuel", "entity_type": "substance", "compile_kwd": "mindmap", "source_chunk_ids": []string{"c2"}}},
	}
	buckets := structureBuckets(products, nil)
	if len(buckets) != 2 {
		t.Fatalf("want 2 buckets, got %d", len(buckets))
	}
	for i := range buckets {
		b := buckets[i]
		switch b.Name {
		case "Engine":
			if b.CompileKwd != "graph" {
				t.Errorf("Engine compile_kwd = %q, want \"graph\"", b.CompileKwd)
			}
			if b.TemplateKind != "knowledge_graph" {
				t.Errorf("Engine TemplateKind = %q, want \"knowledge_graph\"", b.TemplateKind)
			}
			if b.TemplateID != "tpl-graph" {
				t.Errorf("Engine TemplateID = %q, want \"tpl-graph\"", b.TemplateID)
			}
		case "Fuel":
			if b.CompileKwd != "mind_map" {
				t.Errorf("Fuel compile_kwd = %q, want \"mind_map\"", b.CompileKwd)
			}
			if b.TemplateKind != "mind_map" {
				t.Errorf("Fuel TemplateKind = %q, want \"mind_map\"", b.TemplateKind)
			}
			if b.TemplateID != "tpl-mindmap" {
				t.Errorf("Fuel TemplateID = %q, want \"tpl-mindmap\"", b.TemplateID)
			}
		}
	}
}

// TestDatasetLevelStructureID_StableAndCaseInsensitive covers G1: the id is
// deterministic and case-insensitive on name so merges hit the same row.
func TestDatasetLevelStructureID_StableAndCaseInsensitive(t *testing.T) {
	entity := func(name, typ, ckwd string) structureBucket {
		return structureBucket{Name: name, Type: typ, CompileKwd: ckwd}
	}
	relation := func(name, relType, fromType, toType string) structureBucket {
		return structureBucket{Name: name, Type: "relation", RelationType: relType, CompileKwd: "graph", FromType: fromType, ToType: toType}
	}
	a := datasetLevelStructureID("t1", "kb1", "tpl1", entity("Engine", "component", "timeline"))
	b := datasetLevelStructureID("t1", "kb1", "tpl1", entity("engine", "component", "timeline"))
	if a != b {
		t.Errorf("structure id should be case-insensitive on name: %q vs %q", a, b)
	}
	if a == datasetLevelStructureID("t1", "kb1", "tpl1", entity("Fuel", "component", "timeline")) {
		t.Errorf("different names must yield different ids")
	}
	if a == datasetLevelStructureID("t1", "kb1", "tpl1", entity("Engine", "component", "mindmap")) {
		t.Errorf("different compile kinds must yield different ids")
	}
	if a == datasetLevelStructureID("t1", "kb1", "tpl1", entity("Engine", "other", "timeline")) {
		t.Errorf("different entity types must yield different ids: one row states one class")
	}
	if a == datasetLevelStructureID("t1", "kb1", "tpl2", entity("Engine", "component", "timeline")) {
		t.Errorf("different templates must yield different ids")
	}
	if datasetLevelStructureID("t1", "kb1", "tpl1", relation("A -> B", "causes", "part", "part")) ==
		datasetLevelStructureID("t1", "kb1", "tpl1", relation("A -> B", "contradicts", "part", "part")) {
		t.Errorf("different relation types between the same endpoints must yield different ids")
	}
	if datasetLevelStructureID("t1", "kb1", "tpl1", relation("A -> B", "causes", "component", "part")) ==
		datasetLevelStructureID("t1", "kb1", "tpl1", relation("A -> B", "causes", "fault", "part")) {
		t.Errorf("different endpoint classes must yield different ids")
	}
}

// TestKwdToVariant_MapsStructureSubKinds covers B1a: structure doc-level products
// stamp their inferred compile kind verbatim (hypergraph/list/set/
// page_index/...), and KwdToVariant must reverse-map each to VariantStructure so
// the reader does NOT drop them before the dataset-level merge / nav dispatch.
func TestKwdToVariant_MapsStructureSubKinds(t *testing.T) {
	for _, kwd := range []string{
		"hypergraph", "list", "set", "page_index",
		"memory_facts", "knowledge_graph", "graph", "structure",
	} {
		v, err := KwdToVariant(kwd)
		if err != nil {
			t.Errorf("KwdToVariant(%q) unexpected error: %v", kwd, err)
			continue
		}
		if v != kccommon.VariantStructure {
			t.Errorf("KwdToVariant(%q) = %q, want structure", kwd, v)
		}
	}
}

// TestKwdToVariant_RejectsUnknown still hard-fails on a non-whitelisted kwd
// (O2a): a malformed or unknown compile_kwd is rejected, not silently folded.
func TestKwdToVariant_RejectsUnknown(t *testing.T) {
	for _, kwd := range []string{"garbage", "artifact_page", ""} {
		if _, err := KwdToVariant(kwd); err == nil {
			t.Errorf("KwdToVariant(%q) should error", kwd)
		}
	}
}

// TestProductFromChunkMap_RestoresStructureTreeKind covers the second-round fix:
// the reader must restore Meta["kind"] for structure (from knowledge_graph_kwd)
// and tree (from raptor_kwd) products so the dataset-nav dispatch (B2) can pick
// the graph/root summary instead of skipping them.
func TestProductFromChunkMap_RestoresStructureTreeKind(t *testing.T) {
	// structure graph product: compile_kwd is the inferred sub-kind "list",
	// kind is stored in knowledge_graph_kwd.
	structRow := map[string]interface{}{
		"id":                            "s1",
		"doc_id":                        "d1",
		"compile_kwd":                   "list",
		"content_with_weight":           `{"entities":[]}`,
		"knowledge_graph_kwd":           "graph",
		"name_kwd":                      "engine",
		"source_chunk_ids":              []interface{}{"c1"},
		"source_doc_ids":                []interface{}{"d1"},
		"compilation_template_kind_kwd": "list",
	}
	sp, ok := productFromChunkMap(structRow, "t1", kccommon.VariantStructure)
	if !ok {
		t.Fatal("structure row should reconstruct")
	}
	if kind, _ := sp.Meta["kind"].(string); kind != "graph" {
		t.Errorf("structure Meta.kind = %q, want graph (so nav dispatch can pick it)", kind)
	}
	// Round-trip: the raw compile_kwd (autotype) must be preserved in Meta so the
	// dataset merge stamps the SAME value on the dataset row as the doc row.
	if ckwd, _ := sp.Meta["compile_kwd"].(string); ckwd != "list" {
		t.Errorf("structure Meta.compile_kwd = %q, want autotype \"list\" (not \"structure\")", ckwd)
	}

	// tree root product: kind stored in raptor_kwd.
	treeRow := map[string]interface{}{
		"id":                            "t1",
		"doc_id":                        "d1",
		"compile_kwd":                   "tree",
		"content_with_weight":           "overall summary",
		"raptor_kwd":                    "root",
		"source_chunk_ids":              []interface{}{"c1"},
		"source_doc_ids":                []interface{}{"d1"},
		"compilation_template_kind_kwd": "tree",
	}
	tp, ok := productFromChunkMap(treeRow, "t1", kccommon.VariantTree)
	if !ok {
		t.Fatal("tree row should reconstruct")
	}
	if kind, _ := tp.Meta["kind"].(string); kind != "root" {
		t.Errorf("tree Meta.kind = %q, want root (so nav dispatch can pick it)", kind)
	}
}

// TestProductFromChunkMap_RestoresAttributes covers the doc→dataset round-trip
// of the `attr` json column: the dataset-level fold reads attributes off the
// reconstructed product, so a reader that drops the column leaves every merged
// row without attribute values.
func TestProductFromChunkMap_RestoresAttributes(t *testing.T) {
	row := map[string]interface{}{
		"id": "entity-acme", "doc_id": "d1", "compile_kwd": "ontology",
		"content_with_weight": `{"name":"Acme","type":"organization"}`,
		"type_kwd":            "entity",
		"name_kwd":            "acme",
		"attr":                map[string]interface{}{"industry": []interface{}{"aerospace"}},
	}
	p, ok := productFromChunkMap(row, "t1", kccommon.VariantStructure)
	if !ok {
		t.Fatal("row should reconstruct")
	}
	attrs := chunkJSONObject(p.Meta["attr"])
	if got, _ := bucketAttrList(attrs["industry"]); len(got) != 1 || got[0] != "aerospace" {
		t.Errorf("Meta.attr = %v, want industry [aerospace]", p.Meta["attr"])
	}

	// Infinity hands a json column back as its JSON text on some paths; both
	// shapes must round-trip.
	row["attr"] = `{"industry":["aerospace"]}`
	p, ok = productFromChunkMap(row, "t1", kccommon.VariantStructure)
	if !ok {
		t.Fatal("row with a string attr should reconstruct")
	}
	if attrs := chunkJSONObject(p.Meta["attr"]); attrs["industry"] == nil {
		t.Errorf("Meta.attr = %v, want the decoded industry list", p.Meta["attr"])
	}
}

// TestProductFromChunkMap_RestoresModelVersion covers the doc→dataset
// round-trip: without it the dataset row cannot say which published model
// version extracted it, and a stale assertion looks exactly like a current one.
func TestProductFromChunkMap_RestoresModelVersion(t *testing.T) {
	row := map[string]interface{}{
		"id": "entity-acme", "doc_id": "d1", "compile_kwd": "knowledge_graph",
		"content_with_weight":              `{"name":"Acme Corp","type":"organization"}`,
		"type_kwd":                         "entity",
		"name_kwd":                         "acme corp",
		"compilation_template_version_int": int64(4),
	}
	p, ok := productFromChunkMap(row, "t1", kccommon.VariantStructure)
	if !ok {
		t.Fatal("row should reconstruct")
	}
	if v, _ := kccommon.MetaInt(p.Meta, "compilation_template_version"); v != 4 {
		t.Errorf("Meta.compilation_template_version = %v, want 4", p.Meta["compilation_template_version"])
	}
	// An unversioned row (never published, or written before the column existed)
	// must not look like version 0 was published.
	bare, _ := productFromChunkMap(map[string]interface{}{
		"id": "entity-beta", "doc_id": "d1", "compile_kwd": "knowledge_graph",
		"content_with_weight": `{"name":"Beta Ltd","type":"organization"}`,
		"type_kwd":            "entity",
		"name_kwd":            "beta ltd",
	}, "t1", kccommon.VariantStructure)
	if _, present := bare.Meta["compilation_template_version"]; present {
		t.Errorf("unversioned row carries a version: %v", bare.Meta)
	}
}

func TestProductFromChunkMap_PreservesStructurePayloadFieldsThroughMerge(t *testing.T) {
	rows := []map[string]interface{}{
		{
			"id": "entity-acme", "doc_id": "d1", "compile_kwd": "knowledge_graph",
			"content_with_weight": `{"name":" Acme Corp ","type":"organization","description":"Supplier"}`,
			"knowledge_graph_kwd": "graph", "type_kwd": "entity", "name_kwd": "acme corp",
		},
		{
			"id": "entity-beta", "doc_id": "d1", "compile_kwd": "knowledge_graph",
			"content_with_weight": `{"text":"Beta Ltd","type":"organization","description":"Vendor"}`,
			"knowledge_graph_kwd": "graph", "type_kwd": "entity", "name_kwd": "beta ltd",
		},
		{
			"id": "relation-supplies", "doc_id": "d1", "compile_kwd": "knowledge_graph",
			"content_with_weight": `{"from":"Acme Corp","to":"Beta Ltd","type":"supplies","description":"supply"}`,
			"knowledge_graph_kwd": "graph", "type_kwd": "relation",
			"from_entity_kwd": " ACME CORP ", "to_entity_kwd": "BETA LTD ",
		},
		{
			"id": "relation-owns", "doc_id": "d1", "compile_kwd": "knowledge_graph",
			"content_with_weight": `{"from":"Acme Corp","to":"Beta Ltd","type":"owns","description":"ownership"}`,
			"knowledge_graph_kwd": "graph", "type_kwd": "relation",
			"from_entity_kwd": " ACME CORP ", "to_entity_kwd": "BETA LTD ",
		},
	}
	products := make([]kccommon.Product, 0, len(rows))
	for _, row := range rows {
		product, ok := productFromChunkMap(row, "t1", kccommon.VariantStructure)
		if !ok {
			t.Fatalf("row %q should reconstruct", row["id"])
		}
		products = append(products, product)
	}

	buckets := structureBuckets(products, nil)
	if len(buckets) != 4 {
		t.Fatalf("want 2 entities and 2 typed relations, got %d: %+v", len(buckets), buckets)
	}
	entities := map[string]bool{}
	relations := map[string]bool{}
	for _, bucket := range buckets {
		if bucket.Type == "relation" {
			relations[bucket.RelationType] = true
			if bucket.FromEntity != "Acme Corp" || bucket.ToEntity != "Beta Ltd" {
				t.Errorf("relation endpoints = %q -> %q, want trimmed entity spellings", bucket.FromEntity, bucket.ToEntity)
			}
			continue
		}
		entities[bucket.Name] = true
	}
	if !entities["Acme Corp"] || !entities["Beta Ltd"] {
		t.Errorf("entity display names = %v, want extracted spelling", entities)
	}
	if !relations["supplies"] || !relations["owns"] {
		t.Errorf("relation types = %v, want supplies and owns", relations)
	}
}

func TestReparseRetiresPreviousGraphWhenNewOutputIsWikiOnly(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity", searchChunks: []map[string]any{{
		"id": "old-entity", "compile_kwd": "graph", "type_kwd": "entity", "name_kwd": "a", "scope_kwd": "dataset", "source_doc_ids": []string{"doc"},
	}}}
	consumer := NewConsumer(NewFakeScheduler(),
		WithReader(&fakeReader{}),
		WithWriter(engineWriter{eng: eng}),
		WithDeduperFactory(func(context.Context, string) (Deduper, error) { return NewNoopDeduper(), nil }),
		withWikiContributionStore(&memoryWikiContributionStore{items: map[string]wikiDocumentContribution{}}))
	wiki := BacklogEntry{DocID: "doc", EventType: string(EventTypeCompleted), Variants: []string{"wiki"}}
	if err := consumer.processBatch(t.Context(), "t1", "kb1", "", []BacklogEntry{wiki}, nil); err != nil {
		t.Fatal(err)
	}
	if len(eng.deleteConds) != 0 {
		t.Fatalf("wiki-only refresh touched the graph: %v", eng.deleteConds)
	}
	events := []BacklogEntry{{DocID: "doc", EventType: string(EventTypeDeleted)}, wiki}
	if err := consumer.processBatch(t.Context(), "t1", "kb1", "", events, nil); err != nil {
		t.Fatal(err)
	}
	if len(eng.deleteConds) != 1 {
		t.Fatalf("expected one retraction, got %v", eng.deleteConds)
	}
	if ids := firstStringSlice(eng.deleteConds[0]["id"]); len(ids) != 1 || ids[0] != "old-entity" {
		t.Fatalf("wrong retraction: %v", eng.deleteConds)
	}
}

func TestProcessBatchKeepsVariantsSinceLastRetraction(t *testing.T) {
	previous := nav.GetNavService()
	nav.SetNavService(&recordingNavService{})
	t.Cleanup(func() { nav.SetNavService(previous) })

	graph := BacklogEntry{DocID: "doc", EventType: string(EventTypeCompleted), Variants: []string{"structure"}}
	wiki := BacklogEntry{DocID: "doc", EventType: string(EventTypeCompleted), Variants: []string{"wiki"}}
	all := BacklogEntry{DocID: "doc", EventType: string(EventTypeCompleted)}
	deleted := BacklogEntry{DocID: "doc", EventType: string(EventTypeDeleted), Variants: []string{"structure"}}
	disabled := BacklogEntry{DocID: "doc", EventType: string(EventTypeDisabled), Variants: []string{"structure"}}
	enabled := BacklogEntry{DocID: "doc", EventType: string(EventTypeEnabled), Variants: []string{"structure"}}
	for _, tc := range []struct {
		name   string
		events []BacklogEntry
		want   []string
	}{
		{"graph then wiki", []BacklogEntry{graph, wiki}, []string{"graph"}},
		{"graph after deletion", []BacklogEntry{deleted, graph, wiki}, []string{"graph"}},
		{"graph before deletion", []BacklogEntry{graph, deleted, wiki}, nil},
		{"all variants first", []BacklogEntry{deleted, all, wiki}, []string{"graph", "mind_map"}},
		{"all variants last", []BacklogEntry{graph, all}, []string{"graph", "mind_map"}},
		{"deleted", []BacklogEntry{graph, deleted}, nil},
		{"disabled", []BacklogEntry{graph, disabled}, nil},
		{"enabled then wiki", []BacklogEntry{disabled, enabled, wiki}, []string{"graph"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := &fakeEngine{engineType: "infinity"}
			reader := &fakeReader{products: []kccommon.Product{
				{DocID: "doc", Variant: kccommon.VariantStructure, Kind: "graph", Content: "new graph", Meta: map[string]any{"kind": "entity", "name": "A"}},
				{DocID: "doc", Variant: kccommon.VariantMindmap, Kind: "mind_map", Content: "map", Meta: map[string]any{"kind": "entity", "name": "B"}},
			}}
			consumer := NewConsumer(NewFakeScheduler(), WithReader(reader), WithWriter(engineWriter{eng: eng}),
				WithDeduperFactory(func(context.Context, string) (Deduper, error) { return NewNoopDeduper(), nil }),
				withWikiContributionStore(&memoryWikiContributionStore{items: map[string]wikiDocumentContribution{}}))
			if err := consumer.processBatch(t.Context(), "t1", "kb1", "", tc.events, nil); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, row := range eng.insertedChunks {
				if row["type_kwd"] == "entity" {
					got = append(got, asString(row["compile_kwd"]))
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("merged entity kinds = %v, want %v", got, tc.want)
			}
			deletedDoc := slices.ContainsFunc(eng.deleteConds, func(filter map[string]any) bool {
				return slices.Contains(firstStringSlice(filter["doc_id"]), "doc")
			})
			if deletedDoc != (tc.events[len(tc.events)-1].EventType == string(EventTypeDeleted)) {
				t.Fatalf("unexpected document deletion filters: %v", eng.deleteConds)
			}
		})
	}
}

// An enable arriving while the disabled document's graph is being rebuilt
// must still win when the contributor read fails and the batch is retried.
func TestGraphRetryPreservesNewerEnable(t *testing.T) {
	installRecordingNav(t)
	for name, scheduler := range map[string]interface {
		Publisher
		Claimer
	}{
		"sql":    newSQLTestScheduler(t),
		"memory": NewFakeScheduler(),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			eng := &structureStore{contributorErr: errors.New("contributor read failed"), fakeEngine: &fakeEngine{engineType: "elasticsearch", searchChunks: []map[string]any{
				{"id": "old", "scope_kwd": "dataset", "type_kwd": "entity", "compile_kwd": "graph", "name_kwd": "a", "source_doc_ids": []string{"d1", "d2"}},
				{"id": "one", "scope_kwd": "doc", "type_kwd": "entity", "compile_kwd": "graph", "name_kwd": "a", "doc_id": "d1", "available_int": 1, "mention_count_int": 2, "content_with_weight": "first"},
				{"id": "two", "scope_kwd": "doc", "type_kwd": "entity", "compile_kwd": "graph", "name_kwd": "a", "doc_id": "d2", "available_int": 1, "mention_count_int": 3, "content_with_weight": "second"},
			}}}
			consumer := NewConsumer(scheduler, WithReader(engineReader{eng: eng}), WithWriter(engineWriter{eng: eng}),
				WithDeduperFactory(func(context.Context, string) (Deduper, error) { return NewNoopDeduper(), nil }),
				withWikiContributionStore(&memoryWikiContributionStore{items: map[string]wikiDocumentContribution{}}))
			consumer.claimRetryBackoff = 0
			publish := func(event EventType) {
				t.Helper()
				if err := scheduler.Publish(ctx, "tenant", "kb", "d1", string(event), []string{"structure"}, nil); err != nil {
					t.Fatal(err)
				}
			}
			claim := func() ClaimResult {
				t.Helper()
				batch, ok, err := scheduler.Claim(ctx, "kb")
				if err != nil || !ok {
					t.Fatalf("claim ok=%v, err=%v", ok, err)
				}
				return batch
			}
			// Both events precede the new enable. The retry must preserve
			// duplicates even when the queued enable is at position one.
			publish(EventTypeDisabled)
			publish(EventTypeDisabled)
			first := claim()
			publish(EventTypeEnabled)
			consumer.processClaim(ctx, first)
			eng.contributorErr = nil
			retry := claim()
			if len(retry.Entries) != 3 {
				t.Fatalf("missing events on retry: %v", retry.Entries)
			}
			consumer.processClaim(ctx, retry)
			if _, ok, err := scheduler.Claim(ctx, "kb"); err != nil || ok {
				t.Fatalf("retry did not drain the batch: acquired=%v err=%v", ok, err)
			}
			if !slices.ContainsFunc(eng.searchChunks, func(row map[string]any) bool {
				return row["scope_kwd"] == "dataset" && row["mention_count_int"] == 5 &&
					structureRowPayload(row)["description"] == "first\nsecond" &&
					slices.Equal(firstStringSlice(row["source_doc_ids"]), []string{"d1", "d2"})
			}) {
				t.Fatalf("retry %v lost graph contributions: %v", retry.Entries, eng.searchChunks)
			}
		})
	}
}
