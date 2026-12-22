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
	"slices"
	"sort"
	"testing"

	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// artifactHistoryStub stands in for the dataset-level artifact history writer.
type artifactHistoryStub struct {
	version  int64
	rows     map[int64][]map[string]any
	removals map[int64][]string
}

func (s *artifactHistoryStub) recordVersions(_ context.Context, _ string, version int64, rows []map[string]any) error {
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		if id, ok := row["id"].(string); ok {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	s.rows[version] = append(s.rows[version], rows...)
	return nil
}

func (s *artifactHistoryStub) recordRemovals(_ context.Context, _ string, version int64, ids []string) error {
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	s.removals[version] = append(s.removals[version], sorted...)
	return nil
}

// installArtifactHistory swaps the package-level recorders for a stub answering
// with a fixed dataset version, the way the composition root installs the real
// writers.
func installArtifactHistory(t *testing.T, version int64) *artifactHistoryStub {
	t.Helper()
	stub := &artifactHistoryStub{version: version, rows: map[int64][]map[string]any{}, removals: map[int64][]string{}}
	previousVersion, previousRows, previousRemovals := artifactRegenVersionRecorder, artifactVersionRecorder, artifactRemovalRecorder
	artifactRegenVersionRecorder = func(context.Context, string, []entity.DatasetVersionChange) (int64, error) {
		return version, nil
	}
	artifactVersionRecorder = stub.recordVersions
	artifactRemovalRecorder = stub.recordRemovals
	t.Cleanup(func() {
		artifactRegenVersionRecorder, artifactVersionRecorder, artifactRemovalRecorder = previousVersion, previousRows, previousRemovals
	})
	return stub
}

// silentPageHistory stands in for the page commit chain, which the dataset-level
// history test does not exercise.
type silentPageHistory struct{}

func (silentPageHistory) ExistingContent(context.Context, string, string, []kccommon.Product) (map[string]string, error) {
	return nil, nil
}

func (silentPageHistory) RecordGenerated(context.Context, string, []kccommon.Product, map[string]string) {
}

func (silentPageHistory) RecordRemovals(context.Context, string, string, []string, string) {}

func (silentPageHistory) RecordAllRemovals(context.Context, string, string, string, bool) {}

func artifactRow(id, compileKwd string) map[string]any {
	return map[string]any{
		"id":                  id,
		"compile_kwd":         compileKwd,
		"doc_id":              "kb-1",
		"kb_id":               "kb-1",
		"available_int":       1,
		"content_with_weight": id,
	}
}

// TestDatasetArtifactHistoryRowsSkipsWikiPages pins the split between the two
// page histories: a wiki page and a section belong to the page commit chain a
// page edit writes, and recording them here as well would give one row two
// timelines a restore could disagree about. Everything else a merge writes
// outside a document has no other history.
func TestDatasetArtifactHistoryRowsSkipsWikiPages(t *testing.T) {
	rows := []map[string]any{
		artifactRow("page-1", compileKwdWikiPage),
		artifactRow("section-1", compileKwdWikiSection),
		artifactRow("entity-1", compileKwdWikiEntity),
		artifactRow("relation-1", "graph"),
		// The projection of the page graph is a dataset-level row like the others.
		artifactRow("graph-1", compileKwdWikiPageGraph),
		// A structure bucket carries the raw compile kind in compile_kwd and the
		// entity/relation discriminator in type_kwd.
		{"id": "bucket-1", "compile_kwd": "timeline", "type_kwd": "entity"},
	}

	kept := datasetArtifactHistoryRows(rows)
	ids := make([]string, 0, len(kept))
	for _, row := range kept {
		ids = append(ids, row["id"].(string))
	}
	sort.Strings(ids)
	want := []string{"bucket-1", "entity-1", "graph-1", "relation-1"}
	if len(ids) != len(want) {
		t.Fatalf("kept ids = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("kept ids = %v, want %v", ids, want)
		}
	}
}

// TestArtifactVersionBatchClosesRowsUnderTheBatchVersion pins why the rows wait
// for the flush: the version does not exist until the batch closes, and a merge
// that wrote dataset-level rows without touching a page still gets one. The pages
// in the same batch are recorded by their own chain, not here.
func TestArtifactVersionBatchClosesRowsUnderTheBatchVersion(t *testing.T) {
	stub := installArtifactHistory(t, 7)
	writer := engineWriter{}

	ctx, flush := withArtifactVersionBatch(context.Background(), "kb-1", nil)
	writer.recordArtifactVersions(ctx, "kb-1", []map[string]any{
		artifactRow("entity-1", compileKwdWikiEntity),
		artifactRow("page-1", compileKwdWikiPage),
	})
	writer.recordArtifactRemovals(ctx, "kb-1", []string{"entity-2"})
	if len(stub.rows) != 0 || len(stub.removals) != 0 {
		t.Fatalf("rows were recorded before the batch closed: %v %v", stub.rows, stub.removals)
	}
	flush()

	if got := len(stub.rows[7]); got != 1 {
		t.Fatalf("rows at version 7 = %v, want only the entity row", stub.rows[7])
	}
	if id := stub.rows[7][0]["id"]; id != "entity-1" {
		t.Fatalf("recorded row id = %v, want entity-1 (the page has its own history)", id)
	}
	if len(stub.removals[7]) != 1 || stub.removals[7][0] != "entity-2" {
		t.Fatalf("removals at version 7 = %v, want [entity-2]", stub.removals[7])
	}
}

// TestArtifactVersionBatchKeepsOnlyTheLastState pins the reconciliation inside one
// batch: a row the merge wrote and then retracted must read as gone, and one it
// retracted and then wrote must read as present. Recording both would leave the
// version contradicting itself.
func TestArtifactVersionBatchKeepsOnlyTheLastState(t *testing.T) {
	stub := installArtifactHistory(t, 3)
	writer := engineWriter{}

	ctx, flush := withArtifactVersionBatch(context.Background(), "kb-1", nil)
	writer.recordArtifactVersions(ctx, "kb-1", []map[string]any{artifactRow("gone-1", compileKwdWikiEntity)})
	writer.recordArtifactRemovals(ctx, "kb-1", []string{"gone-1"})
	writer.recordArtifactRemovals(ctx, "kb-1", []string{"kept-1"})
	writer.recordArtifactVersions(ctx, "kb-1", []map[string]any{artifactRow("kept-1", compileKwdWikiEntity)})
	flush()

	if len(stub.rows[3]) != 1 || stub.rows[3][0]["id"] != "kept-1" {
		t.Fatalf("rows at version 3 = %v, want only kept-1", stub.rows[3])
	}
	if len(stub.removals[3]) != 1 || stub.removals[3][0] != "gone-1" {
		t.Fatalf("removals at version 3 = %v, want only gone-1", stub.removals[3])
	}
}

// TestArtifactRowsRecordedImmediatelyOutsideABatch covers the writer call that has
// no batch around it (a direct projection, a unit test): it records at the version
// the context names instead of dropping the rows.
func TestArtifactRowsRecordedImmediatelyOutsideABatch(t *testing.T) {
	stub := installArtifactHistory(t, 9)
	writer := engineWriter{artifactVersionRecorder: stub.recordVersions}

	writer.recordArtifactVersions(WithArtifactVersion(context.Background(), 5), "kb-1",
		[]map[string]any{artifactRow("entity-1", compileKwdWikiEntity)})

	if len(stub.rows[5]) != 1 || stub.rows[5][0]["id"] != "entity-1" {
		t.Fatalf("rows at version 5 = %v, want [entity-1]", stub.rows[5])
	}
}

// TestWriteMergedRecordsMergedRowsAndSkipsPages pins the writer path itself: a
// batch's merged rows reach the history under the batch version, and the wiki
// page in the same batch does not (its commit chain records it).
func TestWriteMergedRecordsMergedRowsAndSkipsPages(t *testing.T) {
	stub := installArtifactHistory(t, 4)
	engine := &fakeEngine{}
	writer := engineWriter{eng: engine, pageVersionRecorder: silentPageHistory{}}

	ctx, flush := withArtifactVersionBatch(context.Background(), "kb-1", nil)
	ctx = WithArtifactVersion(ctx, 4)
	products := []kccommon.Product{
		{
			Variant: kccommon.VariantWiki,
			Content: "# Alpha",
			Meta: map[string]any{
				"kind": "page", "slug": "entity/alpha", "page_type": "entity", "title": "Alpha",
			},
		},
	}
	if err := writer.WriteMerged(ctx, "tenant-1", "kb-1", products); err != nil {
		t.Fatalf("WriteMerged: %v", err)
	}
	flush()

	if len(engine.insertedChunks) == 0 {
		t.Fatal("WriteMerged wrote nothing")
	}
	kind := types.CompilationRowType(engine.insertedChunks[0])
	if kind != compileKwdWikiPage {
		t.Fatalf("engine row type = %q, want a wiki page so the filter is what excluded it", kind)
	}
	if len(stub.rows[4]) != 0 {
		t.Fatalf("page rows reached the dataset artifact history: %v", stub.rows[4])
	}
}

// TestWikiStagingAndPointerCloseOnTheBatchVersion pins the split this closes: the
// document-level pages and their retractions were stamped with the version of the
// edit that scheduled the compile, while the compile pointer took whatever the head
// was when the worker finished - a later version. A restore of a version between the
// two found the pages without the pointer, and a compile without a pointer treats
// every page of the document as affected.
func TestWikiStagingAndPointerCloseOnTheBatchVersion(t *testing.T) {
	installArtifactHistory(t, 11)

	var stagingVersion, removalVersion, activeVersion int64
	var stagedRows, retracted int
	SetWikiStagingVersionRecorder(func(_ context.Context, _ string, version int64, _, _ string, rows []map[string]any) error {
		stagingVersion, stagedRows = version, len(rows)
		return nil
	})
	SetWikiStagingRemovalRecorder(func(_ context.Context, _, _ string, version int64, ids []string) error {
		removalVersion, retracted = version, len(ids)
		return nil
	})
	SetWikiActiveVersionRecorder(func(_ context.Context, version int64, _ []kccommon.WikiMapActiveState) error {
		activeVersion = version
		return nil
	})
	t.Cleanup(func() {
		SetWikiStagingVersionRecorder(nil)
		SetWikiStagingRemovalRecorder(nil)
		SetWikiActiveVersionRecorder(nil)
	})

	ctx, flush := withArtifactVersionBatch(context.Background(), "kb-1", nil)
	if !RecordWikiStagingChanges(ctx, "kb-1", "doc-1", "embd-1", "en", []map[string]any{{"id": "page-1"}}) {
		t.Fatal("RecordWikiStagingChanges = false, want the batch to own the rows")
	}
	if !RecordWikiStagingRemovals(ctx, "kb-1", "doc-1", []string{"page-2"}) {
		t.Fatal("RecordWikiStagingRemovals = false, want the batch to own the retraction")
	}
	if !RecordWikiActiveStates(ctx, []kccommon.WikiMapActiveState{{
		Key: "k", DocumentID: "doc-1", DatasetID: "kb-1", Payload: []byte("{}"),
	}}) {
		t.Fatal("RecordWikiActiveStates = false, want the batch to own the pointer")
	}
	if stagingVersion != 0 || activeVersion != 0 {
		t.Fatalf("staged before the batch closed: staging=%d active=%d", stagingVersion, activeVersion)
	}
	// A page change is what makes the batch open a version of its own.
	recordArtifactPageChanges(ctx, "kb-1", []entity.DatasetVersionChange{{Entity: "wiki_page", DocID: "page-1", Action: "update"}})
	flush()

	if stagingVersion != 11 || removalVersion != 11 || activeVersion != 11 {
		t.Fatalf("versions = staging %d / removal %d / active %d, want 11 for all three",
			stagingVersion, removalVersion, activeVersion)
	}
	if stagedRows != 1 || retracted != 1 {
		t.Fatalf("rows = staging %d / retracted %d, want both 1", stagedRows, retracted)
	}
}

// TestWikiStagingOutsideABatchKeepsItsOwnPath pins the other half: a caller with no
// batch around it gets false and writes the rows itself, at a version of its own.
func TestWikiStagingOutsideABatchKeepsItsOwnPath(t *testing.T) {
	if RecordWikiStagingChanges(context.Background(), "kb-1", "doc-1", "embd-1", "en",
		[]map[string]any{{"id": "page-1"}}) {
		t.Fatal("RecordWikiStagingChanges = true outside a batch")
	}
	if RecordWikiStagingRemovals(context.Background(), "kb-1", "doc-1", []string{"page-2"}) {
		t.Fatal("RecordWikiStagingRemovals = true outside a batch")
	}
	if RecordWikiActiveStates(context.Background(), []kccommon.WikiMapActiveState{{Key: "k"}}) {
		t.Fatal("RecordWikiActiveStates = true outside a batch")
	}
}

// stripEngine is a DocEngine for the strip path: it serves one dataset-level row
// and records the partial updates and reads the writer performs.
type stripEngine struct {
	*fakeEngine
	rows    []map[string]interface{}
	updated []map[string]interface{}
}

func (e *stripEngine) Search(context.Context, *types.SearchRequest) (*types.SearchResult, error) {
	return &types.SearchResult{Chunks: e.rows, Total: int64(len(e.rows))}, nil
}

func (e *stripEngine) GetChunk(_ context.Context, _, id string, _ []string) (interface{}, error) {
	for _, row := range e.rows {
		if row["id"] == id {
			return row, nil
		}
	}
	return nil, nil
}

func (e *stripEngine) UpdateChunks(_ context.Context, _, newValue map[string]interface{}, _, _ string) error {
	e.updated = append(e.updated, newValue)
	return nil
}

// TestStripMergedSourcesRecordsTheRowItRewrote pins the rewrite half of the strip:
// a row that keeps a source list minus the deleted document changed without being
// rewritten whole, so the history has to hold the row as it now stands - a
// snapshot left showing the old list would hand a restore a row pointing at a
// document that no longer exists.
func TestStripMergedSourcesRecordsTheRowItRewrote(t *testing.T) {
	stub := installArtifactHistory(t, 9)
	engine := &stripEngine{fakeEngine: &fakeEngine{}, rows: []map[string]interface{}{{
		"id":                  "entity-1",
		"doc_id":              "kb-1",
		"kb_id":               "kb-1",
		"available_int":       1,
		"scope_kwd":           "dataset",
		"compile_kwd":         compileKwdWikiEntity,
		"type_kwd":            "entity",
		"content_with_weight": "# Alpha",
		"source_doc_ids":      []string{"doc-1", "doc-2"},
		"q_3_vec":             []float64{0.5, 0.5, 0.5},
	}}}
	writer := engineWriter{eng: engine, artifactRemovalRecorder: stub.recordRemovals, artifactVersionRecorder: stub.recordVersions}

	if err := writer.StripMergedSources(WithArtifactVersion(context.Background(), 6), "tenant-1", "kb-1", []string{"doc-1"}); err != nil {
		t.Fatalf("StripMergedSources: %v", err)
	}
	if len(engine.updated) != 1 {
		t.Fatalf("partial updates = %v, want one", engine.updated)
	}
	recorded := stub.rows[6]
	if len(recorded) != 1 {
		t.Fatalf("recorded rows = %v, want the rewritten row", recorded)
	}
	if body := recorded[0]["content_with_weight"]; body != "# Alpha" {
		t.Fatalf("snapshot body = %v, want the whole row", body)
	}
	if _, ok := recorded[0]["q_3_vec"]; !ok {
		t.Fatalf("snapshot lost the vector: %v", recorded[0])
	}
	sources, _ := recorded[0]["source_doc_ids"].([]string)
	if len(sources) != 1 || sources[0] != "doc-2" {
		t.Fatalf("snapshot sources = %v, want [doc-2]", recorded[0]["source_doc_ids"])
	}
}

// TestStripMergedSourcesRecordsTheRowItDropped covers the other half: a row that
// lost its last source leaves the dataset, and the history has to say so.
func TestStripMergedSourcesRecordsTheRowItDropped(t *testing.T) {
	stub := installArtifactHistory(t, 9)
	engine := &stripEngine{fakeEngine: &fakeEngine{}, rows: []map[string]interface{}{{
		"id":                  "entity-1",
		"available_int":       1,
		"compile_kwd":         compileKwdWikiEntity,
		"type_kwd":            "entity",
		"source_doc_ids":      []string{"doc-1"},
		"content_with_weight": "# Alpha",
	}}}
	writer := engineWriter{eng: engine, artifactRemovalRecorder: stub.recordRemovals, artifactVersionRecorder: stub.recordVersions}

	if err := writer.StripMergedSources(WithArtifactVersion(context.Background(), 8), "tenant-1", "kb-1", []string{"doc-1"}); err != nil {
		t.Fatalf("StripMergedSources: %v", err)
	}
	if len(engine.updated) != 0 {
		t.Fatalf("partial updates = %v, want none", engine.updated)
	}
	if got := stub.removals[8]; len(got) != 1 || got[0] != "entity-1" {
		t.Fatalf("removals at version 8 = %v, want [entity-1]", got)
	}
}

// TestDeleteMergedForVariantRecordsStructureAndNavRemovals pins the per-variant
// clears: they delete dataset-level rows by filter, so the ids have to be read
// first or a restore of a later version brings the rows back.
func TestDeleteMergedForVariantRecordsStructureAndNavRemovals(t *testing.T) {
	stub := installArtifactHistory(t, 9)
	engine := &fakeEngine{engineType: "infinity", searchChunks: []map[string]interface{}{
		{"id": "entity-1", "type_kwd": "entity", "compile_kwd": "timeline"},
		{"id": "relation-1", "type_kwd": "relation", "compile_kwd": "timeline"},
	}}
	writer := engineWriter{eng: engine, artifactRemovalRecorder: stub.recordRemovals, artifactVersionRecorder: stub.recordVersions}

	ctx := WithArtifactVersion(context.Background(), 2)
	if err := writer.DeleteMergedForVariant(ctx, "tenant-1", "kb-1", []kccommon.Variant{kccommon.VariantStructure}); err != nil {
		t.Fatalf("DeleteMergedForVariant(structure): %v", err)
	}
	if got := stub.removals[2]; len(got) != 2 || got[0] != "entity-1" || got[1] != "relation-1" {
		t.Fatalf("structure removals = %v, want both rows", got)
	}

	stub.removals = map[int64][]string{}
	engine.searchChunks = []map[string]interface{}{
		{"id": "nav-1", "type_kwd": "nav_doc"},
	}
	if err := writer.DeleteMergedForVariant(ctx, "tenant-1", "kb-1", []kccommon.Variant{kccommon.VariantTree}); err != nil {
		t.Fatalf("DeleteMergedForVariant(tree): %v", err)
	}
	if got := stub.removals[2]; len(got) != 1 || got[0] != "nav-1" {
		t.Fatalf("nav removals = %v, want [nav-1]", got)
	}
}

// TestMergeStructureRecordsGhostAndMarkerRemovals pins the document-delete
// cleanup: the ghost row and the now-empty kind's build marker are dataset-level
// rows, so both retractions have to reach the history or a restore brings them
// back.
func TestMergeStructureRecordsGhostAndMarkerRemovals(t *testing.T) {
	stub := installArtifactHistory(t, 9)
	engine := &structureStore{fakeEngine: &fakeEngine{engineType: "infinity", searchChunks: []map[string]any{
		{"id": "entity-1", "scope_kwd": "dataset", "type_kwd": "entity", "compile_kwd": "timeline", "source_doc_ids": []string{"doc-1"}},
		{"id": "marker-1", "scope_kwd": "dataset", "type_kwd": "kg_build_meta", "compile_kwd": "timeline"},
	}}}
	writer := engineWriter{eng: engine, artifactRemovalRecorder: stub.recordRemovals, artifactVersionRecorder: stub.recordVersions}

	if err := writer.MergeStructure(WithArtifactVersion(context.Background(), 5), "tenant-1", "kb-1", nil, map[string][]string{"doc-1": nil}); err != nil {
		t.Fatalf("MergeStructure: %v", err)
	}
	if ids := engine.ids(); len(ids) > 0 {
		t.Fatalf("remaining graph or pending rows: %v", ids)
	}
	got := stub.removals[5]
	sort.Strings(got)
	if len(got) != 2 || got[0] != "entity-1" || got[1] != "marker-1" {
		t.Fatalf("removals at version 5 = %v, want the ghost row and the build marker", got)
	}
}

// TestArtifactVersionBatchWithoutPageChangesOpensNoVersion pins what a batch that
// only retracted dataset-level rows leaves on the timeline. Deleting a document
// retracts the rows compiled from it, and the delete's own version already says
// so; opening a version here would show an empty "Wiki pages regenerated" entry
// with nothing a reader can act on. The rows hang on the dataset's current
// version instead, so a restore of any later version still sees them as gone.
func TestArtifactVersionBatchWithoutPageChangesOpensNoVersion(t *testing.T) {
	stub := installArtifactHistory(t, 7)
	regenCalls := 0
	artifactRegenVersionRecorder = func(context.Context, string, []entity.DatasetVersionChange) (int64, error) {
		regenCalls++
		return 99, nil
	}
	previousHead := artifactHeadVersion
	artifactHeadVersion = func(context.Context, string) (int64, error) { return 14, nil }
	t.Cleanup(func() { artifactHeadVersion = previousHead })

	writer := engineWriter{}
	ctx, flush := withArtifactVersionBatch(context.Background(), "kb-1", nil)
	writer.recordArtifactRemovals(ctx, "kb-1", []string{"entity-2"})
	flush()

	if regenCalls != 0 {
		t.Fatalf("opened %d version(s), want none: no page moved", regenCalls)
	}
	if len(stub.removals[14]) != 1 || stub.removals[14][0] != "entity-2" {
		t.Fatalf("removals at version 14 = %v, want [entity-2]", stub.removals[14])
	}
	if len(stub.removals[99]) != 0 {
		t.Fatalf("removals at version 99 = %v, want nothing", stub.removals[99])
	}
}

// structureStore keeps the engine state across failed attempts and retries.
type structureStore struct {
	*fakeEngine
	failDelete     bool
	failRead       bool
	contributorErr error
}

func (s *structureStore) Search(ctx context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	rowTypes := docIDSet(req.Filter["type_kwd"])
	if s.contributorErr != nil && req.Filter["scope_kwd"] == "doc" && rowTypes["entity"] {
		return nil, s.contributorErr
	}
	if s.failRead && req.Filter["id"] != nil {
		return nil, fmt.Errorf("confirmation unavailable")
	}
	result, err := s.fakeEngine.Search(ctx, req)
	if err != nil {
		return nil, err
	}
	ids := docIDSet(req.Filter["id"])
	var rows []map[string]any
	for _, row := range result.Chunks {
		if len(ids) > 0 && !ids[asString(row["id"])] {
			continue
		}
		if len(rowTypes) > 0 && !rowTypes[asString(row["type_kwd"])] {
			continue
		}
		rows = append(rows, row)
	}
	return &types.SearchResult{Chunks: rows, Total: int64(len(rows))}, nil
}

func (s *structureStore) InsertChunks(_ context.Context, rows []map[string]any, _, _, _ string) ([]string, error) {
	for _, row := range rows {
		s.searchChunks = slices.DeleteFunc(s.searchChunks, func(old map[string]any) bool { return old["id"] == row["id"] })
		s.searchChunks = append(s.searchChunks, row)
	}
	return nil, nil
}

func (s *structureStore) DeleteChunks(_ context.Context, filter map[string]any, _, _ string) (int64, error) {
	s.deleteConds = append(s.deleteConds, filter)
	ids := docIDSet(filter["id"])
	before := len(s.searchChunks)
	s.searchChunks = slices.DeleteFunc(s.searchChunks, func(row map[string]any) bool {
		id := asString(row["id"])
		return ids[id] && (!s.failDelete || id != "kept")
	})
	count := int64(before - len(s.searchChunks))
	if s.failDelete {
		s.failDelete = false
		return count, fmt.Errorf("partial delete")
	}
	return count, nil
}

func (s *structureStore) ids() []string {
	var ids []string
	for _, row := range s.searchChunks {
		ids = append(ids, asString(row["id"]))
	}
	slices.Sort(ids)
	return ids
}

func TestMergeStructureRecordsOnlyConfirmedRemovals(t *testing.T) {
	stub := installArtifactHistory(t, 9)
	eng := &structureStore{failDelete: true, fakeEngine: &fakeEngine{engineType: "opensearch", searchChunks: []map[string]any{
		{"id": "gone", "scope_kwd": "dataset", "type_kwd": "entity", "name_kwd": "a", "compile_kwd": "graph", "source_doc_ids": []string{"old"}},
		{"id": "kept", "scope_kwd": "dataset", "type_kwd": "entity", "name_kwd": "b", "compile_kwd": "graph", "source_doc_ids": []string{"old"}},
	}}}
	w := engineWriter{eng: eng, artifactRemovalRecorder: stub.recordRemovals}
	if err := w.MergeStructure(WithArtifactVersion(t.Context(), 5), "tenant", "kb", nil, map[string][]string{"old": nil}); err == nil {
		t.Fatal("partial delete must retry")
	}
	if got := stub.removals[5]; len(got) != 1 || got[0] != "gone" {
		t.Fatalf("tombstones %v, want [gone]", got)
	}
	if got := eng.ids(); !slices.Equal(got, []string{"kept"}) {
		t.Fatalf("remaining rows %v, want [kept]", got)
	}
}

func TestMergeStructureRetriesMarkerCleanup(t *testing.T) {
	eng := &structureStore{fakeEngine: &fakeEngine{engineType: "elasticsearch", searchChunks: []map[string]any{
		{"id": "orphan", "scope_kwd": "dataset", "type_kwd": "kg_build_meta", "compile_kwd": "graph"},
		{"id": "live", "scope_kwd": "dataset", "type_kwd": "kg_build_meta", "compile_kwd": "mind_map"},
		{"id": "other", "scope_kwd": "dataset", "type_kwd": "entity", "name_kwd": "b", "compile_kwd": "mind_map", "source_doc_ids": []string{"keep"}},
	}}}
	w := engineWriter{eng: eng}
	if err := w.MergeStructure(t.Context(), "tenant", "kb", nil, map[string][]string{"removed": nil}); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, cond := range eng.deleteConds {
		ids = append(ids, firstStringSlice(cond["id"])...)
	}
	if !slices.Equal(ids, []string{"orphan"}) || !slices.Equal(eng.ids(), []string{"live", "other"}) {
		t.Fatalf("marker deletes %v, remaining rows %v", ids, eng.ids())
	}
}

func TestMergeStructureRetriesUnconfirmedRemoval(t *testing.T) {
	stub := installArtifactHistory(t, 9)
	rebuilt := datasetLevelStructureID("tenant", "kb", "graph", structureBucket{Name: "a", CompileKwd: "graph"})
	eng := &structureStore{failDelete: true, failRead: true, fakeEngine: &fakeEngine{engineType: "opensearch", searchChunks: []map[string]any{
		{"id": "gone", "scope_kwd": "dataset", "type_kwd": "relation", "compile_kwd": "graph", "from_entity_kwd": "a", "to_entity_kwd": "missing", "source_doc_ids": []string{"other"}},
		{"id": rebuilt, "scope_kwd": "dataset", "type_kwd": "entity", "name_kwd": "a", "compile_kwd": "graph", "source_doc_ids": []string{"old"}},
	}}}
	run := func(products []kccommon.Product, changed map[string][]string) error {
		ctx, flush := withArtifactVersionBatch(t.Context(), "kb", nil)
		err := (engineWriter{eng: eng}).MergeStructure(ctx, "tenant", "kb", products, changed)
		return errors.Join(err, flush())
	}
	if err := run(nil, map[string][]string{"old": nil}); err == nil || len(stub.removals[9]) != 0 {
		t.Fatalf("unconfirmed deletion: err=%v history=%v", err, stub.removals)
	}
	eng.failRead = false
	// The previous attempt resolved version 9 even though its read-back
	// failed. A later claim may only confirm which IDs are still missing.
	oldHead := artifactHeadVersion
	artifactHeadVersion = func(context.Context, string) (int64, error) { return 12, nil }
	t.Cleanup(func() { artifactHeadVersion = oldHead })
	product := kccommon.Product{DocID: "other", Kind: "graph", Variant: kccommon.VariantStructure, Content: "again", Meta: map[string]any{"kind": "entity", "name": "a"}}
	if err := run([]kccommon.Product{product}, map[string][]string{"old": nil, "other": {"structure"}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(stub.removals[9], []string{"gone"}) || len(stub.removals) != 1 {
		t.Fatalf("tombstones %v, want only the missing edge at version 9", stub.removals)
	}
	if ids := eng.ids(); len(ids) != 2 || !slices.Contains(ids, rebuilt) {
		t.Fatalf("expected regenerated entity and marker, got %v", ids)
	}
	if err := run(nil, map[string][]string{"old": nil}); err != nil {
		t.Fatal(err)
	}
	if got := stub.removals[9]; len(got) != 1 {
		t.Fatalf("duplicate tombstones %v", got)
	}
}

func TestProcessBatchRetractsUnsharedGraphRowsBeforeContributorFailure(t *testing.T) {
	recorder := installRecordingNav(t)
	stub := installArtifactHistory(t, 9)
	failure := errors.New("contributor read failed")
	eng := &structureStore{contributorErr: failure, fakeEngine: &fakeEngine{engineType: "elasticsearch", searchChunks: []map[string]any{
		{"id": "entity", "scope_kwd": "dataset", "type_kwd": "entity", "compile_kwd": "graph", "name_kwd": "a", "source_doc_ids": []string{"disabled"}},
		{"id": "edge", "scope_kwd": "dataset", "type_kwd": "relation", "compile_kwd": "graph", "from_entity_kwd": "a", "to_entity_kwd": "b", "source_doc_ids": []string{"deleted", "disabled"}},
		{"id": "shared", "scope_kwd": "dataset", "type_kwd": "entity", "compile_kwd": "graph", "name_kwd": "b", "source_doc_ids": []string{"deleted", "live"}},
	}}}
	consumer := NewConsumer(NewFakeScheduler(), WithReader(&fakeReader{}), WithWriter(engineWriter{eng: eng}),
		withWikiContributionStore(&memoryWikiContributionStore{items: map[string]wikiDocumentContribution{}}))
	events := []BacklogEntry{
		{DocID: "deleted", EventType: string(EventTypeDeleted)},
		{DocID: "disabled", EventType: string(EventTypeDisabled)},
	}
	if err := consumer.processBatch(t.Context(), "tenant", "kb", "", events, nil); !errors.Is(err, failure) {
		t.Fatalf("want contributor error for retry, got %v", err)
	}
	if !slices.Equal(recorder.removed, []string{"deleted", "disabled"}) {
		t.Fatalf("removed navigation docs %v, want [deleted disabled]", recorder.removed)
	}
	if got := eng.ids(); !slices.Equal(got, []string{"shared"}) {
		t.Fatalf("remaining graph rows %v, want only shared", got)
	}
	if ids := firstStringSlice(eng.searchChunks[0]["source_doc_ids"]); !slices.Equal(ids, []string{"deleted", "live"}) {
		t.Fatalf("shared row lost retry provenance: %v", ids)
	}
	if got := stub.removals[9]; !slices.Equal(got, []string{"edge", "entity"}) {
		t.Fatalf("unexpected tombstones: %v", got)
	}
}

// Retiring a sole source can be followed by another document supplying the
// same identity. The version must keep that row and retire the other IDs once.
func TestStructureRetractionAndReplacementShareOneBatch(t *testing.T) {
	for _, keep := range []bool{false, true} {
		t.Run(fmt.Sprintf("replace_only_row_%t", keep), func(t *testing.T) {
			stub := installArtifactHistory(t, 9)
			id := datasetLevelStructureID("tenant", "kb", "graph", structureBucket{Name: "a", CompileKwd: "graph"})
			rows := []map[string]any{{"id": id, "scope_kwd": "dataset", "type_kwd": "entity", "compile_kwd": "graph", "name_kwd": "a", "source_doc_ids": []string{"old"}}}
			var wantRemoved []string
			if !keep {
				rows = append(rows, map[string]any{"id": "other", "scope_kwd": "dataset", "type_kwd": "entity", "compile_kwd": "graph", "name_kwd": "b", "source_doc_ids": []string{"old"}})
				wantRemoved = []string{"other"}
			}
			eng := &structureStore{fakeEngine: &fakeEngine{engineType: "elasticsearch", searchChunks: rows}}
			w := engineWriter{eng: eng}
			ctx, flush := withArtifactVersionBatch(t.Context(), "kb", nil)
			if err := w.StripMergedSources(ctx, "tenant", "kb", []string{"old"}); err != nil {
				t.Fatal(err)
			}
			// Confirmed deletes staged by this batch need no second read while
			// waiting for the batch to record their final state.
			eng.failRead = true
			newRow := kccommon.Product{DocID: "new", Kind: "graph", Variant: kccommon.VariantStructure, Content: "new source", Meta: map[string]any{"kind": "entity", "name": "a"}}
			if err := w.MergeStructure(ctx, "tenant", "kb", []kccommon.Product{newRow}, map[string][]string{"old": nil, "new": {"structure"}}); err != nil {
				t.Fatal(err)
			}
			flush()
			if !slices.Equal(stub.removals[9], wantRemoved) {
				t.Errorf("recorded removals %v, want %v", stub.removals[9], wantRemoved)
			}
			if got := eng.ids(); len(got) != 2 || !slices.Contains(got, id) {
				t.Errorf("want replacement and build marker, got %v", got)
			}
			if len(eng.deleteConds) != 2 {
				t.Errorf("want one graph delete and one confirmation cleanup, got %v", eng.deleteConds)
			}
		})
	}
}

func TestStructureRetainsPendingRemovalOnHistoryFailure(t *testing.T) {
	for _, stage := range []string{"direct", "batch", "batch head lookup"} {
		t.Run(stage, func(t *testing.T) {
			installRecordingNav(t)
			stub := installArtifactHistory(t, 9)
			eng := &structureStore{fakeEngine: &fakeEngine{engineType: "elasticsearch", searchChunks: []map[string]any{
				{"id": "gone", "scope_kwd": "dataset", "type_kwd": "entity", "name_kwd": "a", "compile_kwd": "graph", "source_doc_ids": []string{"old"}},
			}}}
			writer := engineWriter{eng: eng}
			consumer := NewConsumer(NewFakeScheduler(), WithReader(&fakeReader{}), WithWriter(writer),
				withWikiContributionStore(&memoryWikiContributionStore{items: map[string]wikiDocumentContribution{}}))
			run := func() error {
				if stage != "direct" {
					return consumer.processBatch(t.Context(), "tenant", "kb", "",
						[]BacklogEntry{{DocID: "old", EventType: string(EventTypeDisabled)}}, nil)
				}
				return writer.MergeStructure(WithArtifactVersion(t.Context(), 9), "tenant", "kb", nil, map[string][]string{"old": nil})
			}
			failure := errors.New("dataset lookup failed")
			previousHead := artifactHeadVersion
			t.Cleanup(func() { artifactHeadVersion = previousHead })
			if stage == "batch head lookup" {
				artifactHeadVersion = func(context.Context, string) (int64, error) { return 0, failure }
			} else {
				artifactRemovalRecorder = func(context.Context, string, int64, []string) error { return failure }
			}
			if err := run(); !errors.Is(err, failure) {
				t.Fatalf("want history failure for retry, got %v", err)
			}
			if len(eng.searchChunks) != 1 || eng.searchChunks[0]["type_kwd"] != pendingStructureRemoval {
				t.Fatalf("pending record lost on history failure, remaining rows %v", eng.ids())
			}
			artifactHeadVersion = previousHead
			artifactRemovalRecorder = stub.recordRemovals
			for range 2 {
				if err := run(); err != nil {
					t.Fatal(err)
				}
			}
			if len(eng.searchChunks) != 0 || !slices.Equal(stub.removals[9], []string{"gone"}) {
				t.Fatalf("expected one tombstone after retry, rows %v, history %v", eng.ids(), stub.removals)
			}
		})
	}
}

func (s *structureStore) UpdateChunks(_ context.Context, filter, values map[string]any, _, _ string) error {
	for _, row := range s.searchChunks {
		if row["id"] == filter["id"] {
			for key, value := range values {
				row[key] = value
			}
			return nil
		}
	}
	return fmt.Errorf("missing pending removal %v", filter["id"])
}

func TestStructureReplayKeepsRemovalVersion(t *testing.T) {
	for _, batch := range []bool{false, true} {
		for _, next := range []int64{9, 12} {
			t.Run(fmt.Sprintf("batch_%t_version_%d", batch, next), func(t *testing.T) {
				stub := installArtifactHistory(t, 9)
				id := datasetLevelStructureID("tenant", "kb", "graph", structureBucket{Name: "a", CompileKwd: "graph"})
				eng := &structureStore{fakeEngine: &fakeEngine{engineType: "elasticsearch", searchChunks: []map[string]any{
					{"id": id, "scope_kwd": "dataset", "type_kwd": "entity", "name_kwd": "a", "compile_kwd": "graph", "source_doc_ids": []string{"old"}},
					{"id": "gone", "scope_kwd": "dataset", "type_kwd": "entity", "name_kwd": "b", "compile_kwd": "graph", "source_doc_ids": []string{"old"}},
				}}}
				oldHead := artifactHeadVersion
				t.Cleanup(func() { artifactHeadVersion = oldHead })
				run := func(version int64, products []kccommon.Product) error {
					ctx := WithArtifactVersion(t.Context(), version)
					flush := func() error { return nil }
					if batch {
						artifactHeadVersion = func(context.Context, string) (int64, error) { return version, nil }
						ctx, flush = withArtifactVersionBatch(t.Context(), "kb", nil)
					}
					err := (engineWriter{eng: eng}).MergeStructure(ctx, "tenant", "kb", products, map[string][]string{"old": nil, "new": nil})
					return errors.Join(err, flush())
				}
				failure := errors.New("recorder unavailable")
				artifactRemovalRecorder = func(context.Context, string, int64, []string) error { return failure }
				if err := run(9, nil); !errors.Is(err, failure) {
					t.Fatalf("want history failure, got %v", err)
				}
				artifactRemovalRecorder = stub.recordRemovals
				replacement := kccommon.Product{DocID: "new", Kind: "graph", Variant: kccommon.VariantStructure, Content: "new source", Meta: map[string]any{"kind": "entity", "name": "a"}}
				for range 2 {
					if err := run(next, []kccommon.Product{replacement}); err != nil {
						t.Fatal(err)
					}
				}
				want := []string{"gone"}
				if next > 9 {
					want = append(want, id)
					slices.Sort(want)
				}
				if !slices.Equal(stub.removals[9], want) || len(stub.removals) != 1 {
					t.Fatalf("history %v, want %v at version 9 only", stub.removals, want)
				}
				if ids := eng.ids(); len(ids) != 2 || !slices.Contains(ids, id) {
					t.Fatalf("expected replacement and build marker, got %v", ids)
				}
			})
		}
	}
}

type replaceBeforeFlush struct {
	*FakeScheduler
	eng *structureStore
}

func (s *replaceBeforeFlush) UpdateProgress(ctx context.Context, kb, token string, progress float64, phase, message string) error {
	if phase == "completed" {
		if err := s.CancelInflight(ctx, kb, token); err != nil {
			return err
		}
		s.eng.searchChunks = append(s.eng.searchChunks, map[string]any{
			"id": "reused", "scope_kwd": "dataset", "type_kwd": "entity", "name_kwd": "a", "compile_kwd": "graph", "source_doc_ids": []string{"new"},
		})
	}
	return s.FakeScheduler.UpdateProgress(ctx, kb, token, progress, phase, message)
}

func TestSupersededClaimCannotFlushGraphTombstones(t *testing.T) {
	installRecordingNav(t)
	stub := installArtifactHistory(t, 9)
	eng := &structureStore{fakeEngine: &fakeEngine{engineType: "elasticsearch", searchChunks: []map[string]any{
		{"id": "reused", "scope_kwd": "dataset", "type_kwd": "entity", "name_kwd": "a", "compile_kwd": "graph", "source_doc_ids": []string{"old"}},
	}}}
	scheduler := &replaceBeforeFlush{FakeScheduler: NewFakeScheduler(), eng: eng}
	ctx := t.Context()
	if err := scheduler.Publish(ctx, "tenant", "kb", "old", string(EventTypeDisabled), nil, nil); err != nil {
		t.Fatal(err)
	}
	claim, ok, err := scheduler.Claim(ctx, "kb")
	if err != nil || !ok {
		t.Fatalf("failed to claim: %v", err)
	}
	consumer := NewConsumer(scheduler, WithReader(&fakeReader{}), WithWriter(engineWriter{eng: eng}),
		withWikiContributionStore(&memoryWikiContributionStore{items: map[string]wikiDocumentContribution{}}))
	err = consumer.processBatch(ctx, "tenant", "kb", claim.Token, claim.Entries, nil)
	if !errors.Is(err, errClaimSuperseded) || len(stub.removals) != 0 {
		t.Fatalf("stale flush: err=%v tombstones=%v", err, stub.removals)
	}
	if err := (engineWriter{eng: eng}).MergeStructure(WithArtifactVersion(ctx, 12), "tenant", "kb", nil, map[string][]string{"old": nil}); err != nil {
		t.Fatal(err)
	}
	if len(stub.removals) != 0 || !slices.Equal(eng.ids(), []string{"reused"}) {
		t.Fatalf("replacement affected by stale claim: tombstones=%v rows=%v", stub.removals, eng.ids())
	}
}
