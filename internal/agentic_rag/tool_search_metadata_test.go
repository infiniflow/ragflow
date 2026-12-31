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

package agentic_rag

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"ragflow/internal/common"
)

// fakeMetadataService is a metadataResolver implementation with no external
// dependencies, driving the search_metadata tool through every branch.
type fakeMetadataService struct {
	fields     []common.MetadataFieldDef
	metas      common.MetaData
	pushdown   []string
	pushdownOK bool
	docMeta    map[string]map[string]any
	typeCalls  int
}

func (f *fakeMetadataService) FilterDocIDsByMetaPushdown(_ context.Context, _ []string, _ []map[string]any, _ string) ([]string, bool) {
	return f.pushdown, f.pushdownOK
}

func (f *fakeMetadataService) GetFlattedMetaByKBs(_ context.Context, _ []string) (common.MetaData, error) {
	return f.metas, nil
}

func (f *fakeMetadataService) MetadataForDocIDs(_ context.Context, _ []string, _ []string) (map[string]map[string]any, error) {
	return f.docMeta, nil
}

func (f *fakeMetadataService) DeclaredMetadataFields(_ context.Context, _ []string) ([]common.MetadataFieldDef, error) {
	return f.fields, nil
}

func (f *fakeMetadataService) GetMetadataFieldTypeNames(_ context.Context, _ []string) (map[string]string, error) {
	f.typeCalls++
	out := make(map[string]string, len(f.fields))
	for _, field := range f.fields {
		if field.Key != "" && field.Type != "" {
			out[field.Key] = field.Type
		}
	}
	return out, nil
}

type msResult struct {
	Kind      string   `json:"kind"`
	DocIDs    []string `json:"doc_ids"`
	Documents []struct {
		DocID    string         `json:"doc_id"`
		Metadata map[string]any `json:"metadata"`
	} `json:"documents"`
	Note string `json:"note"`
}

// runMetadataSearch wires the given resolver and runs the tool, failing the test
// on a transport-level error (the tool converts its own failures to a model
// result, so InvokableRun should only error on malformed input).
func runMetadataSearch(t *testing.T, svc metadataResolver, args string) msResult {
	t.Helper()
	SetMetadataService(svc)
	defer SetMetadataService(nil)
	out, err := NewMetadataSearchTool("t", []string{"kb1"}).InvokableRun(context.Background(), args)
	if err != nil {
		t.Fatalf("InvokableRun returned error: %v", err)
	}
	var r msResult
	if e := json.Unmarshal([]byte(out), &r); e != nil {
		t.Fatalf("output is not JSON: %q: %v", out, e)
	}
	return r
}

func TestMetadataSearchTool_InfoParsesSchema(t *testing.T) {
	if _, err := NewMetadataSearchTool("t", nil).Info(context.Background()); err != nil {
		t.Fatalf("Info schema failed to parse: %v", err)
	}
}

func TestMetadataSearchTool_NoFilters(t *testing.T) {
	r := runMetadataSearch(t, &fakeMetadataService{}, `{"filters":[]}`)
	if r.Note == "" || !strings.Contains(r.Note, "No metadata conditions given") {
		t.Fatalf("want 'No metadata conditions given' note, got %q", r.Note)
	}
	if len(r.DocIDs) != 0 {
		t.Fatalf("expected empty doc_ids, got %v", r.DocIDs)
	}
}

func TestMetadataSearchTool_NoResolver(t *testing.T) {
	r := runMetadataSearch(t, nil, `{"filters":[{"key":"author","op":"contains","value":"X"}]}`)
	if !strings.Contains(r.Note, "unavailable") {
		t.Fatalf("want 'unavailable' note, got %q", r.Note)
	}
}

func TestMetadataSearchTool_BadKey(t *testing.T) {
	r := runMetadataSearch(t, &fakeMetadataService{}, `{"filters":[{"key":"nope","op":"contains","value":"X"}]}`)
	if !strings.Contains(r.Note, "do not exist") {
		t.Fatalf("want 'do not exist' note, got %q", r.Note)
	}
}

func TestMetadataSearchTool_MatchViaPushdown(t *testing.T) {
	svc := &fakeMetadataService{
		fields:     []common.MetadataFieldDef{{Key: "author", Type: "string"}},
		pushdown:   []string{"doc1"},
		pushdownOK: true,
	}
	r := runMetadataSearch(t, svc, `{"filters":[{"key":"author","op":"contains","value":"Zhang"}]}`)
	if len(r.DocIDs) != 1 || r.DocIDs[0] != "doc1" {
		t.Fatalf("want [doc1], got %v", r.DocIDs)
	}
}

func TestMetadataSearchTool_FallbackMetaFilter(t *testing.T) {
	svc := &fakeMetadataService{
		fields: []common.MetadataFieldDef{{Key: "author", Type: "string"}},
		metas:  common.MetaData{"author": {"Zhang San": []string{"doc1"}}},
	}
	r := runMetadataSearch(t, svc, `{"filters":[{"key":"author","op":"contains","value":"Zhang"}]}`)
	if len(r.DocIDs) != 1 || r.DocIDs[0] != "doc1" {
		t.Fatalf("fallback failed, want [doc1], got %v", r.DocIDs)
	}
}

func TestMetadataSearchTool_LogicSpelling(t *testing.T) {
	svc := &fakeMetadataService{
		fields: []common.MetadataFieldDef{{Key: "author", Type: "string"}, {Key: "year", Type: "string"}},
		metas:  common.MetaData{"author": {"Luo": {"doc1", "doc2"}}, "year": {"2024": {"doc2", "doc3"}}},
	}
	for logic, want := range map[string]int{"OR": 3, "AND": 1} {
		args := fmt.Sprintf(`{"filters":[{"key":"author","op":"=","value":"Luo"},{"key":"year","op":"=","value":"2024"}],"logic":%q}`, logic)
		if r := runMetadataSearch(t, svc, args); len(r.DocIDs) != want {
			t.Errorf("logic %q matched %v, want %d documents", logic, r.DocIDs, want)
		}
	}
}

func TestMetadataSearchTool_NoMatch(t *testing.T) {
	svc := &fakeMetadataService{
		fields:     []common.MetadataFieldDef{{Key: "author", Type: "string"}},
		pushdown:   []string{},
		pushdownOK: true,
	}
	r := runMetadataSearch(t, svc, `{"filters":[{"key":"author","op":"contains","value":"Nobody"}]}`)
	if !strings.Contains(r.Note, "No documents match") {
		t.Fatalf("want 'No documents match' note, got %q", r.Note)
	}
}

func TestMetadataSearchTool_ContextDocs(t *testing.T) {
	svc := &fakeMetadataService{
		fields:     []common.MetadataFieldDef{{Key: "author", Type: "string"}},
		pushdown:   []string{"doc1"},
		pushdownOK: true,
		docMeta:    map[string]map[string]any{"doc1": {"author": "Zhang San", "year": "2024"}},
	}
	r := runMetadataSearch(t, svc, `{"filters":[{"key":"author","op":"contains","value":"Zhang"}]}`)
	if len(r.Documents) != 1 || r.Documents[0].DocID != "doc1" {
		t.Fatalf("want one document doc1, got %+v", r.Documents)
	}
	if got, ok := r.Documents[0].Metadata["author"]; !ok || got != "Zhang San" {
		t.Fatalf("want author=Zhang San in metadata, got %+v", r.Documents[0].Metadata)
	}
}

// TestMetadataConditionsCarryFieldType pins that the in-memory fallback sees
// the same field_type the push-down does: dropping it made the two paths
// answer "01" differently for the same condition.
func TestMetadataConditionsCarryFieldType(t *testing.T) {
	got := metadataConditions([]map[string]any{
		{"key": "year", "op": "=", "value": 2024, "field_type": "number"},
		{"key": "code", "op": "in", "value": []any{"01"}},
	})
	if len(got) != 2 {
		t.Fatalf("conditions = %d, want 2", len(got))
	}
	if got[0].FieldType != "number" {
		t.Fatalf("field type = %q, want number", got[0].FieldType)
	}
	if got[1].FieldType != "" {
		t.Fatalf("field type = %q, want empty for a condition without one", got[1].FieldType)
	}
}

// TestMetadataSearchReadsFieldTypesOnce pins one type-table read per run: the
// same map decides the known keys, the normalization and the push-down gate, and
// reading it per gate made every search_metadata pay for the same table three
// times.
func TestMetadataSearchReadsFieldTypesOnce(t *testing.T) {
	svc := &fakeMetadataService{
		fields:     []common.MetadataFieldDef{{Key: "author", Type: "string"}},
		pushdown:   []string{"doc1"},
		pushdownOK: true,
	}
	r := runMetadataSearch(t, svc, `{"filters":[{"key":"author","op":"contains","value":"Zhang"}]}`)
	if len(r.DocIDs) != 1 || r.DocIDs[0] != "doc1" {
		t.Fatalf("want [doc1], got %v", r.DocIDs)
	}
	if svc.typeCalls != 1 {
		t.Fatalf("field type reads = %d, want 1", svc.typeCalls)
	}
}

// typedPushdownMetadataService records the types the tool hands to the push-down.
type typedPushdownMetadataService struct {
	fakeMetadataService
	called   bool
	gotTypes map[string]string
}

func (s *typedPushdownMetadataService) FilterDocIDsByMetaPushdownWithTypes(_ context.Context, _ []string, _ []map[string]any, _ string, fieldTypes map[string]string) ([]string, bool) {
	s.called = true
	s.gotTypes = fieldTypes
	return []string{"doc1"}, true
}

// TestMetadataSearchTool_PassesResolvedTypesToPushdown pins the typed entry point:
// a resolver that offers it is handed the types the run already resolved, so the
// push-down does not read the table again.
func TestMetadataSearchTool_PassesResolvedTypesToPushdown(t *testing.T) {
	svc := &typedPushdownMetadataService{fakeMetadataService: fakeMetadataService{
		fields: []common.MetadataFieldDef{{Key: "tags", Type: "list"}},
	}}
	r := runMetadataSearch(t, svc, `{"filters":[{"key":"tags","op":"not in","value":["a"]}]}`)
	if len(r.DocIDs) != 1 || r.DocIDs[0] != "doc1" {
		t.Fatalf("want [doc1], got %v", r.DocIDs)
	}
	if !svc.called {
		t.Fatal("the typed push-down was not used")
	}
	if svc.gotTypes["tags"] != "list" {
		t.Fatalf("push-down types = %v, want the resolved tags=list", svc.gotTypes)
	}
}

// typedOnlyMetadataService reports a registered field type for a key that no
// document currently has a value for.
type typedOnlyMetadataService struct {
	fakeMetadataService
	types map[string]string
}

func (s *typedOnlyMetadataService) GetMetadataFieldTypeNames(context.Context, []string) (map[string]string, error) {
	return s.types, nil
}

// TestMetadataKnownFieldsIncludesRegisteredTypes keeps a key whose values are
// all empty from being rejected as non-existent: flattening drops blanks, so
// the registered type table is the only place such a key still shows up.
func TestMetadataKnownFieldsIncludesRegisteredTypes(t *testing.T) {
	svc := &typedOnlyMetadataService{
		fakeMetadataService: fakeMetadataService{metas: common.MetaData{}},
		types:               map[string]string{"note": "string"},
	}
	res := runMetadataSearch(t, svc, `{"filters":[{"key":"note","op":"empty"}]}`)
	if strings.Contains(res.Note, "do not exist") {
		t.Fatalf("registered key was rejected as unknown: %q", res.Note)
	}
}

// universeMetadataService implements metadataUniverseResolver so the fallback
// can be observed asking for (or skipping) the document universe.
type universeMetadataService struct {
	fakeMetadataService
	metasForFilter  common.MetaData
	universe        []string
	needDocUniverse *bool
	universeCalls   int
}

func (s *universeMetadataService) GetFlattedMetaForFilter(_ context.Context, _ []string, needDocUniverse bool) (common.MetaData, []string, error) {
	s.universeCalls++
	if s.needDocUniverse != nil {
		*s.needDocUniverse = needDocUniverse
	}
	return s.metasForFilter, s.universe, nil
}

// TestMetadataSearchEmptyConditionRequestsDocumentUniverse pins the universe
// path of the fallback: `empty` is evaluated against the document universe, so
// it must be requested and the document that has no metadata row must be
// returned; a membership filter answers from the buckets and skips the
// document-table read.
func TestMetadataSearchEmptyConditionRequestsDocumentUniverse(t *testing.T) {
	need := false
	svc := &universeMetadataService{
		fakeMetadataService: fakeMetadataService{
			fields: []common.MetadataFieldDef{{Key: "note", Type: "string"}},
			metas:  common.MetaData{"note": {"hello": {"doc1"}}},
		},
		metasForFilter:  common.MetaData{"note": {"hello": {"doc1"}}},
		universe:        []string{"doc1", "doc2"},
		needDocUniverse: &need,
	}
	r := runMetadataSearch(t, svc, `{"filters":[{"key":"note","op":"empty"}]}`)
	if !need {
		t.Fatal("empty condition must request the document universe")
	}
	if svc.universeCalls != 1 {
		t.Fatalf("universe reads = %d, want 1", svc.universeCalls)
	}
	if len(r.DocIDs) != 1 || r.DocIDs[0] != "doc2" {
		t.Fatalf("want [doc2] (the document without a metadata row), got %v", r.DocIDs)
	}

	need = true
	svc2 := &universeMetadataService{
		fakeMetadataService: fakeMetadataService{
			fields: []common.MetadataFieldDef{{Key: "note", Type: "string"}},
			metas:  common.MetaData{"note": {"hello": {"doc1"}}},
		},
		metasForFilter:  common.MetaData{"note": {"hello": {"doc1"}}},
		universe:        []string{"doc1"},
		needDocUniverse: &need,
	}
	r = runMetadataSearch(t, svc2, `{"filters":[{"key":"note","op":"=","value":"hello"}]}`)
	if need {
		t.Fatal("membership condition must not request the document universe")
	}
	if len(r.DocIDs) != 1 || r.DocIDs[0] != "doc1" {
		t.Fatalf("want [doc1], got %v", r.DocIDs)
	}
}
