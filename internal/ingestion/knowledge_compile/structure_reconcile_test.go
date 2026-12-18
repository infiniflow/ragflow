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
	"reflect"
	"sort"
	"testing"

	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

type reconcileFakeWriter struct {
	fakeWriter
	existingRows     []map[string]interface{}
	reconcileCalls   int
	reconcileBuckets []StructureBucket
	reconcileRemove  []string
}

func (f *reconcileFakeWriter) ReconcileStructure(_ context.Context, _, _ string, buckets []StructureBucket, removeIDs []string) error {
	f.reconcileCalls++
	f.reconcileBuckets = buckets
	f.reconcileRemove = removeIDs
	return nil
}

func (f *reconcileFakeWriter) LoadMergedStructureRows(context.Context, string, string) ([]map[string]interface{}, error) {
	return f.existingRows, nil
}

type reconcileFakeReader struct {
	fakeReader
	structureProducts  []kccommon.Product
	requestedTemplates [][]string
}

func (f *reconcileFakeReader) LoadStructureDocProducts(_ context.Context, _, _ string, templateIDs []string) ([]kccommon.Product, error) {
	f.requestedTemplates = append(f.requestedTemplates, append([]string(nil), templateIDs...))
	return f.structureProducts, nil
}

func structureDatasetRow(id, templateID, compileKwd, kind, name string) map[string]interface{} {
	row := map[string]interface{}{
		"id":                       id,
		"compile_kwd":              compileKwd,
		"type_kwd":                 kind,
		"content_with_weight":      `{"name":"` + name + `","description":"` + name + `"}`,
		"name_kwd":                 name,
		"entity_type_kwd":          "component",
		"source_doc_ids":           []string{"d1"},
		"compilation_template_ids": []string{templateID},
	}
	return row
}

func structureDocEntity(docID, templateID, kind, name, description string) kccommon.Product {
	return kccommon.Product{
		DocID:      docID,
		TenantID:   "t1",
		Variant:    kccommon.VariantStructure,
		Kind:       kind,
		TemplateID: templateID,
		Content:    `{"name":"` + name + `","description":"` + description + `"}`,
		Meta: map[string]any{
			"kind":        "entity",
			"name":        name,
			"entity_type": "component",
		},
	}
}

func reconcileBucketNames(buckets []StructureBucket) []string {
	names := make([]string, 0, len(buckets))
	for _, b := range buckets {
		names = append(names, b.Name)
	}
	sort.Strings(names)
	return names
}

// TestMergeStructureDatasetReconcilesFromAllContributors covers the reconcile
// path: dataset rows are rebuilt from every document's current doc-level rows,
// so identities that lost their contributor are retracted and contributions
// from documents outside the batch are preserved.
func TestMergeStructureDatasetReconcilesFromAllContributors(t *testing.T) {
	liveBID := datasetLevelStructureID("t1", "kb1", "tpl1", "B", "component", "graph", "")
	fw := &reconcileFakeWriter{existingRows: []map[string]interface{}{
		structureDatasetRow("old-id", "tpl1", "graph", "entity", "Old"),
		structureDatasetRow("gone-id", "tpl1", "graph", "entity", "Gone"),
		structureDatasetRow(liveBID, "tpl1", "graph", "entity", "B"),
	}}
	reader := &reconcileFakeReader{structureProducts: []kccommon.Product{
		structureDocEntity("d1", "tpl1", "knowledge_graph", "New", "new description"),
		structureDocEntity("d2", "tpl1", "knowledge_graph", "B", "b description"),
	}}
	c := &Consumer{writer: fw, reader: reader}
	// The batch only carries d1's products; B from d2 must survive because the
	// reconcile rebuilds the scope from all contributing documents.
	batch := []kccommon.Product{
		structureDocEntity("d1", "tpl1", "knowledge_graph", "New", "new description"),
	}
	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", batch); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	if fw.reconcileCalls != 1 {
		t.Fatalf("ReconcileStructure calls = %d, want 1", fw.reconcileCalls)
	}
	if len(fw.buckets) != 0 {
		t.Fatalf("legacy WriteMergedStructure called with %v, want reconcile path only", fw.buckets)
	}
	if got, want := reconcileBucketNames(fw.reconcileBuckets), []string{"B", "New"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("reconciled buckets = %v, want %v", got, want)
	}
	if got, want := fw.reconcileRemove, []string{"gone-id", "old-id"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("removeIDs = %v, want %v", got, want)
	}
	if len(reader.requestedTemplates) != 1 || !reflect.DeepEqual(reader.requestedTemplates[0], []string{"tpl1"}) {
		t.Fatalf("reader template filter = %v, want [[tpl1]]", reader.requestedTemplates)
	}
}

// TestMergeStructureDatasetReconcilesToEmptyWhenAllEntitiesRemoved covers a
// document whose entities were all deleted: the batch carries only the graph
// summary product (no entity/relation buckets), yet the scope's dataset rows
// must still be retracted.
func TestMergeStructureDatasetReconcilesToEmptyWhenAllEntitiesRemoved(t *testing.T) {
	fw := &reconcileFakeWriter{existingRows: []map[string]interface{}{
		structureDatasetRow("old-id", "tpl1", "graph", "entity", "Old"),
		structureDatasetRow("gone-id", "tpl1", "graph", "entity", "Gone"),
	}}
	reader := &reconcileFakeReader{}
	c := &Consumer{writer: fw, reader: reader}
	batch := []kccommon.Product{{
		DocID:      "d1",
		TenantID:   "t1",
		Variant:    kccommon.VariantStructure,
		Kind:       "knowledge_graph",
		TemplateID: "tpl1",
		Content:    `{"entities":[]}`,
		Meta:       map[string]any{"kind": "graph"},
	}}
	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", batch); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	if fw.reconcileCalls != 1 {
		t.Fatalf("ReconcileStructure calls = %d, want 1", fw.reconcileCalls)
	}
	if len(fw.reconcileBuckets) != 0 {
		t.Fatalf("reconciled buckets = %v, want empty", fw.reconcileBuckets)
	}
	if got, want := fw.reconcileRemove, []string{"gone-id", "old-id"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("removeIDs = %v, want %v", got, want)
	}
}

// TestMergeStructureDatasetLegacyScopeLoadsAllTemplates covers legacy rows
// without compilation_template_ids: the reader must be queried without a
// template-id filter so those rows are visible to the reconcile.
// TestMergeStructureDatasetWithDocsRetractsDocWithoutProducts covers deleting a
// document's last entity/relation: the merge batch carries no structure product
// for that doc, so the scope must be recovered from the existing dataset rows
// or the rebuild would be skipped and the dataset graph would keep stale rows.
func TestMergeStructureDatasetWithDocsRetractsDocWithoutProducts(t *testing.T) {
	keepID := datasetLevelStructureID("t1", "kb1", "tpl1", "Keep", "component", "graph", "")
	oldRow := structureDatasetRow("old-id", "tpl1", "graph", "entity", "Old")
	keepRow := structureDatasetRow(keepID, "tpl1", "graph", "entity", "Keep")
	keepRow["source_doc_ids"] = []string{"d2"}
	fw := &reconcileFakeWriter{existingRows: []map[string]interface{}{oldRow, keepRow}}
	reader := &reconcileFakeReader{structureProducts: []kccommon.Product{
		structureDocEntity("d2", "tpl1", "knowledge_graph", "Keep", "keep description"),
	}}
	c := &Consumer{writer: fw, reader: reader}
	if err := c.mergeStructureDatasetWithDocs(context.Background(), "t1", "kb1", nil, []string{"d1"}); err != nil {
		t.Fatalf("mergeStructureDatasetWithDocs: %v", err)
	}
	if fw.reconcileCalls != 1 {
		t.Fatalf("ReconcileStructure calls = %d, want 1", fw.reconcileCalls)
	}
	if got, want := reconcileBucketNames(fw.reconcileBuckets), []string{"Keep"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("reconciled buckets = %v, want %v", got, want)
	}
	if got, want := fw.reconcileRemove, []string{"old-id"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("removeIDs = %v, want %v", got, want)
	}
	if len(reader.requestedTemplates) != 1 || !reflect.DeepEqual(reader.requestedTemplates[0], []string{"tpl1"}) {
		t.Fatalf("reader template filter = %v, want [[tpl1]]", reader.requestedTemplates)
	}
}

func TestMergeStructureDatasetLegacyScopeLoadsAllTemplates(t *testing.T) {
	fw := &reconcileFakeWriter{}
	reader := &reconcileFakeReader{structureProducts: []kccommon.Product{
		structureDocEntity("d1", "", "knowledge_graph", "Legacy", "legacy description"),
	}}
	c := &Consumer{writer: fw, reader: reader}
	batch := []kccommon.Product{
		structureDocEntity("d1", "", "knowledge_graph", "Legacy", "legacy description"),
	}
	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", batch); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	if fw.reconcileCalls != 1 {
		t.Fatalf("ReconcileStructure calls = %d, want 1", fw.reconcileCalls)
	}
	if len(reader.requestedTemplates) != 1 || len(reader.requestedTemplates[0]) != 0 {
		t.Fatalf("reader template filter = %v, want one unfiltered call", reader.requestedTemplates)
	}
	if got := reconcileBucketNames(fw.reconcileBuckets); !reflect.DeepEqual(got, []string{"Legacy"}) {
		t.Fatalf("reconciled buckets = %v, want [Legacy]", got)
	}
}

// TestReconcileStructureWritesBucketsAndDeletesStaleRows covers the writer
// side: rebuilt buckets are inserted and the retracted ids are deleted without
// folding existing row sources.
func TestReconcileStructureWritesBucketsAndDeletesStaleRows(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity"}
	w := engineWriter{eng: eng}
	err := w.ReconcileStructure(context.Background(), "t1", "kb1", []StructureBucket{{
		Name: "Engine", Type: "component", Description: "fresh", CompileKwd: "graph",
		TemplateID: "tpl1", TemplateKind: "knowledge_graph", SourceDocIDs: []string{"d2"},
	}}, []string{"old-id"})
	if err != nil {
		t.Fatalf("ReconcileStructure: %v", err)
	}
	if len(eng.insertedChunks) == 0 {
		t.Fatal("reconciled bucket was not inserted")
	}
	if cond := eng.lastDeleteCond; cond == nil || !reflect.DeepEqual(cond["id"], []string{"old-id"}) {
		t.Fatalf("delete condition = %v, want stale id old-id", cond)
	}
	if len(eng.searchReqs) != 0 {
		t.Fatalf("ReconcileStructure searched existing rows %d times; it must not fold them", len(eng.searchReqs))
	}
}

func TestReconcileStructureEmptyBucketsOnlyDeletes(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity"}
	w := engineWriter{eng: eng}
	if err := w.ReconcileStructure(context.Background(), "t1", "kb1", nil, []string{"old-id"}); err != nil {
		t.Fatalf("ReconcileStructure: %v", err)
	}
	if len(eng.insertedChunks) != 0 {
		t.Fatalf("inserted %d chunks, want none", len(eng.insertedChunks))
	}
	if cond := eng.lastDeleteCond; cond == nil || !reflect.DeepEqual(cond["id"], []string{"old-id"}) {
		t.Fatalf("delete condition = %v, want stale id old-id", cond)
	}
}

func TestLoadMergedStructureRowsExcludesWikiRows(t *testing.T) {
	eng := &fakeEngine{engineType: "infinity", searchChunks: []map[string]interface{}{
		{"id": "ent-1", "scope_kwd": "dataset", "compile_kwd": "graph", "knowledge_graph_kwd": "entity"},
		{"id": "wiki-1", "scope_kwd": "dataset", "compile_kwd": "wiki", "knowledge_graph_kwd": "entity"},
	}}
	w := engineWriter{eng: eng}
	rows, err := w.LoadMergedStructureRows(context.Background(), "t1", "kb1")
	if err != nil {
		t.Fatalf("LoadMergedStructureRows: %v", err)
	}
	if len(rows) != 1 || rows[0]["id"] != "ent-1" {
		t.Fatalf("rows = %v, want only the non-wiki structure row", rows)
	}
}
