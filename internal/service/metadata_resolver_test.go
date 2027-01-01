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

package service

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

type tenantMetadataEngine struct {
	fakeChatDocEngine
	requests []*types.SearchMetadataRequest
	fail     bool
}

func (e *tenantMetadataEngine) SearchMetadata(_ context.Context, req *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	e.requests = append(e.requests, req)
	if e.fail && req.TenantID == "tenant-b" {
		return nil, errors.New("metadata unavailable")
	}
	return &types.SearchMetadataResult{MetadataRecords: []map[string]interface{}{
		{"id": "doc-" + req.TenantID, "meta_fields": map[string]interface{}{"author": "Alice"}},
	}}, nil
}

type emptyMetaRowsEngine struct {
	fakeChatDocEngine
}

func (e *emptyMetaRowsEngine) SearchMetadata(_ context.Context, _ *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	return &types.SearchMetadataResult{MetadataRecords: []map[string]interface{}{
		{"id": "doc-1", "meta_fields": map[string]interface{}{"author": "Alice"}},
		{"id": "doc-2", "meta_fields": map[string]interface{}{}},
	}}, nil
}

func TestGetFlattedMetaByKBsWithDocIDsIncludesEmptyMetaRows(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-empty-meta", "tenant-empty-meta", 0, 0, 0)
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), &emptyMetaRowsEngine{})

	meta, docIDs, err := svc.GetFlattedMetaByKBsWithDocIDs(t.Context(), []string{"kb-empty-meta"})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(docIDs)
	if want := []string{"doc-1", "doc-2"}; !slices.Equal(docIDs, want) {
		t.Fatalf("doc IDs = %v, want %v", docIDs, want)
	}
	// The empty-meta row is not in the flattened buckets, but the returned
	// universe still lets the fallback treat it as `author is empty`.
	got := ApplyMetaFilterWithDocUniverse(meta,
		[]MetaFilterCondition{{Key: "author", Value: "", Op: "empty"}}, "and", docIDs)
	if want := []string{"doc-2"}; !slices.Equal(got, want) {
		t.Fatalf("empty author = %v, want %v", got, want)
	}
}

// characterMetaRowsEngine holds two documents that carry `character`; the third
// document of the dataset has no metadata row at all.
type characterMetaRowsEngine struct {
	fakeChatDocEngine
}

func (e *characterMetaRowsEngine) SearchMetadata(_ context.Context, _ *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	return &types.SearchMetadataResult{MetadataRecords: []map[string]interface{}{
		{"id": "doc1", "meta_fields": map[string]interface{}{"character": "hero"}},
		{"id": "doc2", "meta_fields": map[string]interface{}{"character": "villain"}},
	}}, nil
}

// TestGetFlattedMetaByKBsWithDocIDsIncludesDocumentsWithoutMetadata pins the
// reported bug: doc1 and doc2 carry `character`, doc3 has no metadata at all,
// and `character is empty` must return doc3. The metadata store has no row for
// doc3, so the universe has to reach the datasets' documents as well.
func TestGetFlattedMetaByKBsWithDocIDsIncludesDocumentsWithoutMetadata(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-character", "tenant-character", 3, 0, 0)
	insertTestDoc(t, "doc1", "kb-character", 0, 0)
	insertTestDoc(t, "doc2", "kb-character", 0, 0)
	insertTestDoc(t, "doc3", "kb-character", 0, 0)
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), &characterMetaRowsEngine{})

	meta, universe, err := svc.GetFlattedMetaByKBsWithDocIDs(t.Context(), []string{"kb-character"})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(universe)
	if want := []string{"doc1", "doc2", "doc3"}; !slices.Equal(universe, want) {
		t.Fatalf("universe = %v, want %v", universe, want)
	}

	got := ApplyMetaFilterWithDocUniverse(meta,
		[]MetaFilterCondition{{Key: "character", Op: "empty"}}, "and", universe)
	if want := []string{"doc3"}; !slices.Equal(got, want) {
		t.Fatalf("character is empty = %v, want %v", got, want)
	}

	got = ApplyMetaFilterWithDocUniverse(meta,
		[]MetaFilterCondition{{Key: "character", Op: "not empty"}}, "and", universe)
	slices.Sort(got)
	if want := []string{"doc1", "doc2"}; !slices.Equal(got, want) {
		t.Fatalf("character is not empty = %v, want %v", got, want)
	}
}

// boolMetaRowsEngine holds boolean metadata values, the shape flattening used to
// drop entirely.
type boolMetaRowsEngine struct {
	fakeChatDocEngine
}

func (e *boolMetaRowsEngine) SearchMetadata(_ context.Context, _ *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	return &types.SearchMetadataResult{MetadataRecords: []map[string]interface{}{
		{"id": "doc-1", "meta_fields": map[string]interface{}{"flag": false}},
		{"id": "doc-2", "meta_fields": map[string]interface{}{"flag": true}},
		{"id": "doc-3", "meta_fields": map[string]interface{}{}},
	}}, nil
}

// TestGetFlattedMetaByKBsWithDocIDsKeepsBooleans pins the engine-parity fix:
// both engines index a boolean ("false" is neither "" nor absent), so the
// in-memory flatten must bucket it instead of calling the document empty.
func TestGetFlattedMetaByKBsWithDocIDsKeepsBooleans(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-bool", "tenant-bool", 0, 0, 0)
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), &boolMetaRowsEngine{})

	meta, universe, err := svc.GetFlattedMetaByKBsWithDocIDs(t.Context(), []string{"kb-bool"})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(universe)
	if want := []string{"doc-1", "doc-2", "doc-3"}; !slices.Equal(universe, want) {
		t.Fatalf("universe = %v, want %v", universe, want)
	}

	got := ApplyMetaFilterWithDocUniverse(meta,
		[]MetaFilterCondition{{Key: "flag", Op: "not empty"}}, "and", universe)
	slices.Sort(got)
	if want := []string{"doc-1", "doc-2"}; !slices.Equal(got, want) {
		t.Fatalf("flag is not empty = %v, want %v", got, want)
	}

	got = ApplyMetaFilterWithDocUniverse(meta,
		[]MetaFilterCondition{{Key: "flag", Op: "empty"}}, "and", universe)
	if want := []string{"doc-3"}; !slices.Equal(got, want) {
		t.Fatalf("flag is empty = %v, want %v", got, want)
	}
}

// pagedMetaRowsEngine serves rows by Offset/Limit so a test can prove the
// full-universe read pages past one window instead of stopping at it.
type pagedMetaRowsEngine struct {
	fakeChatDocEngine
	rows     int
	requests []*types.SearchMetadataRequest
}

func (e *pagedMetaRowsEngine) SearchMetadata(_ context.Context, req *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	e.requests = append(e.requests, req)
	limit := req.Limit
	out := make([]map[string]interface{}, 0, limit)
	for i := req.Offset; i < e.rows && i < req.Offset+limit; i++ {
		out = append(out, map[string]interface{}{
			"id":          fmt.Sprintf("doc-%05d", i),
			"meta_fields": map[string]interface{}{"author": "Alice"},
		})
	}
	return &types.SearchMetadataResult{MetadataRecords: out}, nil
}

// TestGetFlattedMetaByKBsWithDocIDsPagesTheWholeStore pins that the universe
// is read to the end: one window is not the whole metadata store, and callers
// treat the returned IDs as every document `empty`/`not empty` must consider.
func TestGetFlattedMetaByKBsWithDocIDsPagesTheWholeStore(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-paged", "tenant-paged", 0, 0, 0)
	eng := &pagedMetaRowsEngine{rows: metadataScanPageSize + 5}
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), eng)

	meta, docIDs, err := svc.GetFlattedMetaByKBsWithDocIDs(t.Context(), []string{"kb-paged"})
	if err != nil {
		t.Fatal(err)
	}
	if want := metadataScanPageSize + 5; len(docIDs) != want {
		t.Fatalf("doc IDs = %d, want %d (the whole store)", len(docIDs), want)
	}
	if len(eng.requests) != 2 {
		t.Fatalf("metadata requests = %d, want 2 pages", len(eng.requests))
	}
	if eng.requests[0].Offset != 0 || eng.requests[1].Offset != metadataScanPageSize {
		t.Fatalf("page offsets = %d, %d, want 0, %d", eng.requests[0].Offset, eng.requests[1].Offset, metadataScanPageSize)
	}
	if got := len(meta["author"]["Alice"]); got != metadataScanPageSize+5 {
		t.Fatalf("flattened author bucket = %d doc IDs, want %d", got, metadataScanPageSize+5)
	}
}

// TestGetFlattedMetaByKBsIsABoundedSample pins the split between the two reads:
// key discovery and the metadata listing ask for one bounded request, while the
// filter paths ask for the whole store. A scan per key lookup made every
// search_metadata call walk the entire store twice.
func TestGetFlattedMetaByKBsIsABoundedSample(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-sample", "tenant-sample", 0, 0, 0)
	eng := &pagedMetaRowsEngine{rows: metadataFlatReadLimit + 5}
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), eng)

	meta, err := svc.GetFlattedMetaByKBs(t.Context(), []string{"kb-sample"})
	if err != nil {
		t.Fatal(err)
	}
	if len(eng.requests) != 1 {
		t.Fatalf("metadata requests = %d, want the one bounded request", len(eng.requests))
	}
	if eng.requests[0].Offset != 0 || eng.requests[0].Limit != metadataFlatReadLimit {
		t.Fatalf("request = offset %d limit %d, want offset 0 limit %d",
			eng.requests[0].Offset, eng.requests[0].Limit, metadataFlatReadLimit)
	}
	if got := len(meta["author"]["Alice"]); got != metadataFlatReadLimit {
		t.Fatalf("flattened author bucket = %d doc IDs, want the bounded %d", got, metadataFlatReadLimit)
	}
}

// TestFilterDocIDsByMetaPushdownWithTypesSkipsTheTypeRead pins the typed entry
// point: a caller that already resolved the types hands them over, so the gate
// answers from them even when the type table is unreachable. Without them the
// same negative condition must stay in memory.
func TestFilterDocIDsByMetaPushdownWithTypesSkipsTheTypeRead(t *testing.T) {
	// No DB and no field DAO: reading the type table cannot work here, so a
	// gate that re-read it could never push the condition down.
	eng := &pushdownDocEngine{ids: []string{"d1"}}
	svc := NewMetadataServiceForTest(nil, eng)

	list := []map[string]any{{"key": "tags", "op": "not in", "value": []any{"a"}}}
	if ids, ok := svc.FilterDocIDsByMetaPushdown(t.Context(), []string{"kb-1"}, list, "and"); ok || ids != nil {
		t.Fatalf("untyped not-in = %v, ok=%v, want not-viable without the type table", ids, ok)
	}
	if ids, ok := svc.FilterDocIDsByMetaPushdownWithTypes(t.Context(), []string{"kb-1"}, list, "and",
		map[string]string{"tags": common.MetadataTypeList}); !ok || len(ids) != 1 || ids[0] != "d1" {
		t.Fatalf("typed not-in = %v, ok=%v, want [d1] from the supplied types", ids, ok)
	}

	// The supplied types must still gate: per-value ≠ on a list stays in memory.
	perValue := []map[string]any{{"key": "tags", "op": "≠", "value": "a"}}
	if ids, ok := svc.FilterDocIDsByMetaPushdownWithTypes(t.Context(), []string{"kb-1"}, perValue, "and",
		map[string]string{"tags": common.MetadataTypeList}); ok || ids != nil {
		t.Fatalf("typed ≠ on a list = %v, ok=%v, want not-viable", ids, ok)
	}
	if ids, ok := svc.FilterDocIDsByMetaPushdownWithTypes(t.Context(), []string{"kb-1"}, perValue, "and",
		map[string]string{"tags": common.MetadataTypeString}); !ok || len(ids) != 1 {
		t.Fatalf("typed ≠ on a scalar = %v, ok=%v, want the engine's hit", ids, ok)
	}
}

// shortPageMetaRowsEngine returns fewer rows than the scan asked for, the way an
// engine with its own page cap does, and reports the exact total. A scan that
// stopped at the short page would truncate the universe.
type shortPageMetaRowsEngine struct {
	fakeChatDocEngine
	rows     int
	pageSize int
	requests int
}

func (e *shortPageMetaRowsEngine) SearchMetadata(_ context.Context, req *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	e.requests++
	out := make([]map[string]interface{}, 0, e.pageSize)
	for i := req.Offset; i < e.rows && i < req.Offset+e.pageSize; i++ {
		out = append(out, map[string]interface{}{
			"id":          fmt.Sprintf("doc-%05d", i),
			"meta_fields": map[string]interface{}{"author": "Alice"},
		})
	}
	return &types.SearchMetadataResult{MetadataRecords: out, Total: int64(e.rows)}, nil
}

// TestGetFlattedMetaByKBsWithDocIDsPagesPastAShortPage pins the stop condition:
// an engine that caps its own page size answers with fewer rows than requested
// while more remain, so only the reported total can say the scan is done.
func TestGetFlattedMetaByKBsWithDocIDsPagesPastAShortPage(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-short-page", "tenant-short-page", 0, 0, 0)
	eng := &shortPageMetaRowsEngine{rows: 5, pageSize: 2}
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), eng)

	meta, docIDs, err := svc.GetFlattedMetaByKBsWithDocIDs(t.Context(), []string{"kb-short-page"})
	if err != nil {
		t.Fatal(err)
	}
	if len(docIDs) != 5 {
		t.Fatalf("doc IDs = %d, want the whole store (5)", len(docIDs))
	}
	if eng.requests != 3 {
		t.Fatalf("metadata requests = %d, want 3 pages", eng.requests)
	}
	if got := len(meta["author"]["Alice"]); got != 5 {
		t.Fatalf("flattened author bucket = %d doc IDs, want 5", got)
	}
}

// walkingMetaRowsEngine offers the cursor read instead of offset paging, the way
// Elasticsearch and OpenSearch do: their SearchMetadata is from/size and is
// refused past index.max_result_window.
type walkingMetaRowsEngine struct {
	fakeChatDocEngine
	pages        [][]map[string]interface{}
	walkedKBs    []string
	walkedTenant string
	searchCalls  int
}

func (e *walkingMetaRowsEngine) SearchMetadata(_ context.Context, req *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	e.searchCalls++
	return &types.SearchMetadataResult{MetadataRecords: []map[string]interface{}{}}, nil
}

func (e *walkingMetaRowsEngine) WalkMetadata(_ context.Context, tenantID string, kbIDs []string, visit func(rows []map[string]interface{}) error) error {
	e.walkedTenant = tenantID
	e.walkedKBs = kbIDs
	for _, page := range e.pages {
		if err := visit(page); err != nil {
			return err
		}
	}
	return nil
}

// TestGetFlattedMetaByKBsUsesTheMetadataWalker pins that a backend which can walk
// a cursor is never offset-paged: on the search engines that paging fails
// outright once the tenant passes the result window, and the failure surfaced as
// a 500 (or, in chat, as a silently unfiltered search).
func TestGetFlattedMetaByKBsUsesTheMetadataWalker(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-walk", "tenant-walk", 0, 0, 0)
	eng := &walkingMetaRowsEngine{fakeChatDocEngine: fakeChatDocEngine{}, pages: [][]map[string]interface{}{
		{
			{"id": "doc-1", "meta_fields": map[string]interface{}{"author": "Alice"}},
			{"id": "doc-2", "meta_fields": map[string]interface{}{"character": "hero"}},
		},
		{
			{"id": "doc-3", "meta_fields": map[string]interface{}{"author": "Bob"}},
		},
	}}
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), eng)

	meta, universe, err := svc.GetFlattedMetaByKBsWithDocIDs(t.Context(), []string{"kb-walk"})
	if err != nil {
		t.Fatal(err)
	}
	if eng.searchCalls != 0 {
		t.Fatalf("paged reads = %d, want none when the engine can walk", eng.searchCalls)
	}
	if eng.walkedTenant != "tenant-walk" || !slices.Equal(eng.walkedKBs, []string{"kb-walk"}) {
		t.Fatalf("walk scoped to %q / %v, want tenant-walk / [kb-walk]", eng.walkedTenant, eng.walkedKBs)
	}
	slices.Sort(universe)
	if want := []string{"doc-1", "doc-2", "doc-3"}; !slices.Equal(universe, want) {
		t.Fatalf("universe = %v, want %v", universe, want)
	}
	if got := meta["author"]["Alice"]; !slices.Equal(got, []string{"doc-1"}) {
		t.Fatalf("author/Alice = %v, want [doc-1]", got)
	}
	// The pages joined into one flat view: `empty` still sees the documents that
	// the walk reached without a value for the key.
	got := ApplyMetaFilterWithDocUniverse(meta,
		[]MetaFilterCondition{{Key: "author", Op: "empty"}}, "and", universe)
	if want := []string{"doc-2"}; !slices.Equal(got, want) {
		t.Fatalf("author is empty = %v, want %v", got, want)
	}
}

func TestMetadataFallbackSearchesAllTenants(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-a", "tenant-a", 0, 0, 0)
	insertTestKB(t, "kb-b", "tenant-a", 0, 0, 0)
	insertTestKB(t, "kb-c", "tenant-b", 0, 0, 0)
	eng := &tenantMetadataEngine{}
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), eng)
	meta, err := svc.GetFlattedMetaByKBs(t.Context(), []string{"kb-a", "kb-c", "kb-b", "kb-a"})
	if err != nil {
		t.Fatal(err)
	}
	if got := meta["author"]["Alice"]; !reflect.DeepEqual(got, []string{"doc-tenant-a", "doc-tenant-b"}) {
		t.Fatalf("matching documents = %v, want both tenants", got)
	}
	if len(eng.requests) != 2 || eng.requests[0].TenantID != "tenant-a" || eng.requests[1].TenantID != "tenant-b" {
		t.Fatalf("metadata requests = %#v, want one per tenant", eng.requests)
	}
	if !reflect.DeepEqual(eng.requests[0].Filter["kb_id"], []string{"kb-a", "kb-b"}) ||
		!reflect.DeepEqual(eng.requests[1].Filter["kb_id"], []string{"kb-c"}) {
		t.Fatal("metadata queries were not scoped to each tenant's datasets")
	}
	eng.fail = true
	if got, err := svc.GetFlattedMetaByKBs(t.Context(), []string{"kb-a", "kb-c"}); err == nil || got != nil {
		t.Fatalf("partial metadata = %v, err = %v, want error without partial result", got, err)
	}
}

// pushdownDocEngine is the shared fake with a scripted push-down answer: the agentic
// metadata_search adapter is only interesting for what it does with the engine's
// nil / non-nil contract.
type pushdownDocEngine struct {
	fakeChatDocEngine
	ids      []string
	calls    int
	gotKbIDs []string
	gotConds []map[string]interface{}
	gotLogic string
}

func (e *pushdownDocEngine) FilterDocIdsByMetaPushdown(_ context.Context, _ *gorm.DB, kbIDs []string, conditions []map[string]interface{}, logic string) []string {
	e.calls++
	e.gotKbIDs = kbIDs
	e.gotConds = conditions
	e.gotLogic = logic
	return e.ids
}

// TestFilterDocIDsByMetaPushdownSurfacesTheEngineContract pins the nil / non-nil split:
// nil means "push-down not viable" and must reach the caller as ok=false (so it falls
// back to the in-memory filter), while a non-nil slice — empty included — is definitive.
func TestFilterDocIDsByMetaPushdownSurfacesTheEngineContract(t *testing.T) {
	filters := []map[string]any{{"key": "title", "op": "contains", "value": "New York"}}

	eng := &pushdownDocEngine{}
	svc := NewMetadataServiceForTest(nil, eng)
	if ids, ok := svc.FilterDocIDsByMetaPushdown(context.Background(), []string{"kb1"}, filters, "and"); ok || ids != nil {
		t.Errorf("ids=%v ok=%v, want the not-viable signal", ids, ok)
	}
	if eng.calls != 1 {
		t.Errorf("engine calls = %d, want 1", eng.calls)
	}
	if len(eng.gotKbIDs) != 1 || eng.gotKbIDs[0] != "kb1" {
		t.Errorf("engine kbIDs = %v", eng.gotKbIDs)
	}
	if len(eng.gotConds) != 1 || eng.gotConds[0]["key"] != "title" {
		t.Errorf("engine conditions = %v", eng.gotConds)
	}

	// An empty-but-definitive result must stay distinguishable from "not viable".
	emptySvc := NewMetadataServiceForTest(nil, &pushdownDocEngine{ids: []string{}})
	if ids, ok := emptySvc.FilterDocIDsByMetaPushdown(context.Background(), []string{"kb1"}, filters, "and"); !ok || len(ids) != 0 {
		t.Errorf("ids=%v ok=%v, want a definitive empty result", ids, ok)
	}

	// Hits are forwarded verbatim, with logic intact.
	hitEng := &pushdownDocEngine{ids: []string{"d1", "d2"}}
	hitSvc := NewMetadataServiceForTest(nil, hitEng)
	ids, ok := hitSvc.FilterDocIDsByMetaPushdown(context.Background(), []string{"kb1"}, filters, "or")
	if !ok || len(ids) != 2 || ids[0] != "d1" || ids[1] != "d2" {
		t.Errorf("ids=%v ok=%v, want the engine's hits", ids, ok)
	}
	if hitEng.gotLogic != "or" {
		t.Errorf("engine logic = %q, want or", hitEng.gotLogic)
	}
}

// TestFilterDocIDsByMetaPushdownNormalizesLogic: the engines only know the lower-case
// spelling and answer "not viable" to any other one.
func TestFilterDocIDsByMetaPushdownNormalizesLogic(t *testing.T) {
	eng := &pushdownDocEngine{ids: []string{"d1"}}
	conditions := []map[string]any{{"key": "author", "op": "is", "value": "Luo"}}
	_, ok := NewMetadataServiceForTest(nil, eng).FilterDocIDsByMetaPushdown(t.Context(), []string{"kb1"}, conditions, "AND")
	if !ok || eng.gotLogic != "and" {
		t.Errorf("engine logic = %q ok=%v, want and", eng.gotLogic, ok)
	}
}

// TestFilterDocIDsByMetaPushdownGuards pins the guards: a missing engine, no datasets or
// no conditions answer "not viable" WITHOUT reaching the engine (the caller then falls
// back, or reports a miss when the fallback has nothing either).
func TestFilterDocIDsByMetaPushdownGuards(t *testing.T) {
	filters := []map[string]any{{"key": "title", "op": "contains", "value": "New York"}}
	ctx := context.Background()

	if ids, ok := NewMetadataServiceForTest(nil, nil).FilterDocIDsByMetaPushdown(ctx, []string{"kb1"}, filters, "and"); ok || ids != nil {
		t.Errorf("ids=%v ok=%v, want not-viable without an engine", ids, ok)
	}

	eng := &pushdownDocEngine{ids: []string{"d1"}}
	svc := NewMetadataServiceForTest(nil, eng)
	if _, ok := svc.FilterDocIDsByMetaPushdown(ctx, nil, filters, "and"); ok {
		t.Error("no datasets must report not-viable")
	}
	if _, ok := svc.FilterDocIDsByMetaPushdown(ctx, []string{"kb1"}, nil, "and"); ok {
		t.Error("no conditions must report not-viable")
	}
	if eng.calls != 0 {
		t.Errorf("engine calls = %d, want 0 for every guard", eng.calls)
	}
}

func TestFilterDocIDsByMetaPushdownUsesFieldTypes(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-1", "tenant-a", 2, 0, 0)
	rows := []*entity.DatasetMetadataField{
		{TenantID: "tenant-a", KBID: "kb-1", Key: "author", Type: "string"},
		{TenantID: "tenant-a", KBID: "kb-1", Key: "tags", Type: "list"},
	}
	if _, err := dao.NewDatasetMetadataFieldDAO().InsertIfAbsent(t.Context(), dao.DB, rows); err != nil {
		t.Fatalf("InsertIfAbsent: %v", err)
	}
	eng := &pushdownDocEngine{ids: []string{"d1"}}
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), eng)
	svc.metadataFieldDAO = dao.NewDatasetMetadataFieldDAO()

	scalar := []map[string]any{{"key": "author", "op": "≠", "value": "Alice"}}
	if ids, ok := svc.FilterDocIDsByMetaPushdown(t.Context(), []string{"kb-1"}, scalar, "and"); !ok || len(ids) != 1 || ids[0] != "d1" {
		t.Fatalf("scalar negative pushdown = %v, ok=%v, want [d1]", ids, ok)
	}
	if eng.calls != 1 {
		t.Fatalf("engine calls = %d, want 1", eng.calls)
	}

	list := []map[string]any{{"key": "tags", "op": "not in", "value": []any{"a"}}}
	if ids, ok := svc.FilterDocIDsByMetaPushdown(t.Context(), []string{"kb-1"}, list, "and"); !ok || len(ids) != 1 || ids[0] != "d1" {
		t.Fatalf("list not-in pushdown = %v, ok=%v, want [d1]", ids, ok)
	}
	if eng.calls != 2 {
		t.Fatalf("engine calls = %d, want 2", eng.calls)
	}

	unknown := []map[string]any{{"key": "labels", "op": "not contains", "value": "a"}}
	if ids, ok := svc.FilterDocIDsByMetaPushdown(t.Context(), []string{"kb-1"}, unknown, "and"); ok || ids != nil {
		t.Fatalf("unknown negative pushdown = %v, ok=%v, want not-viable", ids, ok)
	}
	if eng.calls != 2 {
		t.Fatalf("engine calls = %d, want still 2", eng.calls)
	}
}

// rowlessMetaDocEngine answers the two push-downs an `empty` filter issues: the
// filter itself (matched) and the row enumeration its complement needs (rows,
// nil meaning "over the cap / not viable").
type rowlessMetaDocEngine struct {
	fakeChatDocEngine
	matched []string
	rows    []string
	queries [][]map[string]interface{}
}

func (e *rowlessMetaDocEngine) FilterDocIdsByMetaPushdown(_ context.Context, _ *gorm.DB, _ []string, conditions []map[string]interface{}, _ string) []string {
	e.queries = append(e.queries, conditions)
	for _, condition := range conditions {
		if op, _ := condition["op"].(string); op == "not empty" {
			return e.rows
		}
	}
	return e.matched
}

// TestFilterDocIDsByMetaPushdownAddsDocumentsWithoutMetadataRows pins the
// reported bug end to end: doc1/doc2 carry `character`, doc3 has no metadata at
// all, and `character is empty` must return doc3. The index holds no row for
// doc3, so its answer is completed with the documents it does not know.
func TestFilterDocIDsByMetaPushdownAddsDocumentsWithoutMetadataRows(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-character", "tenant-character", 3, 0, 0)
	insertTestDoc(t, "doc1", "kb-character", 0, 0)
	insertTestDoc(t, "doc2", "kb-character", 0, 0)
	insertTestDoc(t, "doc3", "kb-character", 0, 0)
	eng := &rowlessMetaDocEngine{matched: []string{}, rows: []string{"doc1", "doc2"}}
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), eng)

	ids, ok := svc.FilterDocIDsByMetaPushdown(t.Context(), []string{"kb-character"},
		[]map[string]any{{"key": "character", "op": "empty"}}, "and")
	if !ok {
		t.Fatal("push-down reported not viable")
	}
	slices.Sort(ids)
	if want := []string{"doc3"}; !slices.Equal(ids, want) {
		t.Fatalf("character is empty = %v, want %v", ids, want)
	}
	if len(eng.queries) != 2 {
		t.Fatalf("engine queries = %d, want the filter plus the row enumeration", len(eng.queries))
	}
}

// TestFilterDocIDsByMetaPushdownAddsRowlessDocsForOrLogic pins the OR half: a
// row-less document satisfies `character is empty`, so an OR naming another
// condition still has to return it.
func TestFilterDocIDsByMetaPushdownAddsRowlessDocsForOrLogic(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-character", "tenant-character", 3, 0, 0)
	insertTestDoc(t, "doc1", "kb-character", 0, 0)
	insertTestDoc(t, "doc2", "kb-character", 0, 0)
	insertTestDoc(t, "doc3", "kb-character", 0, 0)
	eng := &rowlessMetaDocEngine{matched: []string{"doc1"}, rows: []string{"doc1", "doc2"}}
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), eng)

	ids, ok := svc.FilterDocIDsByMetaPushdown(t.Context(), []string{"kb-character"},
		[]map[string]any{
			{"key": "character", "op": "empty"},
			{"key": "author", "op": "=", "value": "Alice"},
		}, "or")
	if !ok {
		t.Fatal("push-down reported not viable")
	}
	slices.Sort(ids)
	if want := []string{"doc1", "doc3"}; !slices.Equal(ids, want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
}

// TestFilterDocIDsByMetaPushdownSkipsRowlessDocsWhenTheyCannotMatch pins the
// other half of the rule: a row-less document has no value for any key, so an
// AND that also names a value excludes it and no row enumeration is spent.
func TestFilterDocIDsByMetaPushdownSkipsRowlessDocsWhenTheyCannotMatch(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-character", "tenant-character", 3, 0, 0)
	insertTestDoc(t, "doc1", "kb-character", 0, 0)
	insertTestDoc(t, "doc2", "kb-character", 0, 0)
	insertTestDoc(t, "doc3", "kb-character", 0, 0)
	eng := &rowlessMetaDocEngine{matched: []string{"doc1"}, rows: []string{"doc1", "doc2"}}
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), eng)

	ids, ok := svc.FilterDocIDsByMetaPushdown(t.Context(), []string{"kb-character"},
		[]map[string]any{
			{"key": "character", "op": "empty"},
			{"key": "author", "op": "=", "value": "Alice"},
		}, "and")
	if !ok || !slices.Equal(ids, []string{"doc1"}) {
		t.Fatalf("ids=%v ok=%v, want the index answer alone", ids, ok)
	}
	if len(eng.queries) != 1 {
		t.Fatalf("engine queries = %d, want 1 (no row enumeration)", len(eng.queries))
	}
}

// TestFilterDocIDsByMetaPushdownFallsBackWhenRowsOverflow pins that a refused
// row list (nil = over the push-down cap) is not read as "no rows": that would
// hand every document of the dataset back as empty.
func TestFilterDocIDsByMetaPushdownFallsBackWhenRowsOverflow(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-character", "tenant-character", 1, 0, 0)
	insertTestDoc(t, "doc1", "kb-character", 0, 0)
	eng := &rowlessMetaDocEngine{matched: []string{"doc1"}}
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), eng)

	if ids, ok := svc.FilterDocIDsByMetaPushdown(t.Context(), []string{"kb-character"},
		[]map[string]any{{"key": "character", "op": "empty"}}, "and"); ok || ids != nil {
		t.Fatalf("ids=%v ok=%v, want not-viable so the caller falls back", ids, ok)
	}
}

// TestGetFlattedMetaForFilterSkipsDocUniverseWhenNotNeeded pins the on-demand
// document-table read: only `empty` / `not empty` evaluate against documents
// that have no metadata row, so a filter without them skips documentUniverse
// and the universe stays limited to the documents named by metadata rows.
func TestGetFlattedMetaForFilterSkipsDocUniverseWhenNotNeeded(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-character", "tenant-character", 3, 0, 0)
	insertTestDoc(t, "doc1", "kb-character", 0, 0)
	insertTestDoc(t, "doc2", "kb-character", 0, 0)
	insertTestDoc(t, "doc3", "kb-character", 0, 0)
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), &characterMetaRowsEngine{})

	meta, universeWithout, err := svc.GetFlattedMetaForFilter(t.Context(), []string{"kb-character"}, false)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(universeWithout)
	if want := []string{"doc1", "doc2"}; !slices.Equal(universeWithout, want) {
		t.Fatalf("universe with needDocUniverse=false = %v, want %v", universeWithout, want)
	}
	// The buckets alone still answer membership conditions.
	got := ApplyMetaFilterWithDocUniverse(meta,
		[]MetaFilterCondition{{Key: "character", Op: "=", Value: "hero"}}, "and", universeWithout)
	if want := []string{"doc1"}; !slices.Equal(got, want) {
		t.Fatalf("character = hero = %v, want %v", got, want)
	}

	_, universeWith, err := svc.GetFlattedMetaForFilter(t.Context(), []string{"kb-character"}, true)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(universeWith)
	if want := []string{"doc1", "doc2", "doc3"}; !slices.Equal(universeWith, want) {
		t.Fatalf("universe with needDocUniverse=true = %v, want %v", universeWith, want)
	}
}
