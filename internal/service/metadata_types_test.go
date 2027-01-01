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
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

func TestMetadataFieldTypesFromRecords(t *testing.T) {
	records := []map[string]interface{}{
		{"id": "doc-1", "meta_fields": map[string]interface{}{
			"year":   float64(2024),
			"author": "alice",
			"tags":   []interface{}{"a", "b"},
		}},
		{"id": "doc-2", "meta_fields": map[string]interface{}{
			"year":   "2025", // a legacy row storing the same field as text
			"author": "bob",
			"tags":   "c",
			"date":   "2026-01-02T03:04:05",
		}},
		{"id": "doc-3", "meta_fields": map[string]interface{}{
			"year": float64(2026),
		}},
	}

	got := MetadataFieldTypesFromRecords(records)

	if field := got["year"]; field.Type != common.MetadataTypeNumber {
		t.Fatalf("year = %#v, want number scalar (majority value type)", field)
	}
	if field := got["author"]; field.Type != common.MetadataTypeString {
		t.Fatalf("author = %#v, want string scalar", field)
	}
	// Any list value makes the field a collection, even though the scalar value
	// is what the second document stores.
	if field := got["tags"]; field.Type != common.MetadataTypeList {
		t.Fatalf("tags = %#v, want list collection", field)
	}
	// A timestamp-shaped value is text here: this answer is backfilled into the
	// registry, and a recorded time contract would refuse every later value of the
	// key that is not a timestamp. A field that really holds dates is declared as
	// time, and the declaration types it.
	if field := got["date"]; field.Type != common.MetadataTypeString {
		t.Fatalf("date = %#v, want string scalar (a value shape is not a contract)", field)
	}
	if _, ok := got["missing"]; ok {
		t.Fatalf("unknown field reported: %#v", got["missing"])
	}
}

func TestMetadataFieldTypesFromRecordsSkipsEmptyValues(t *testing.T) {
	records := []map[string]interface{}{
		{"meta_fields": map[string]interface{}{
			"blank": nil,
			"empty": []interface{}{},
			"note":  "",
		}},
	}
	got := MetadataFieldTypesFromRecords(records)
	if len(got) != 1 || got["note"].Type != common.MetadataTypeString {
		t.Fatalf("MetadataFieldTypesFromRecords = %#v, want only note/string", got)
	}
}

func TestMergeDeclaredMetadataType(t *testing.T) {
	merged := map[string]string{}
	mergeDeclaredMetadataType(merged, "tags", common.MetadataTypeString)
	mergeDeclaredMetadataType(merged, "tags", common.MetadataTypeList)
	mergeDeclaredMetadataType(merged, "year", common.MetadataTypeNumber)
	mergeDeclaredMetadataType(merged, "year", common.MetadataTypeString)

	if merged["tags"] != common.MetadataTypeList {
		t.Fatalf("tags = %q, want the collection declaration to win", merged["tags"])
	}
	if merged["year"] != common.MetadataTypeNumber {
		t.Fatalf("year = %q, want the first scalar declaration to win", merged["year"])
	}
}

func TestDominantMetadataTypeTieBreakIsStable(t *testing.T) {
	for i := 0; i < 20; i++ {
		got := dominantMetadataType(map[string]int{
			common.MetadataTypeString: 1,
			common.MetadataTypeNumber: 1,
		})
		if got != common.MetadataTypeNumber {
			t.Fatalf("tie = %q, want the alphabetically first type (number)", got)
		}
	}
}

func insertTestKBWithDeclaredMetadata(t *testing.T, id, tenantID string, fields ...map[string]interface{}) {
	t.Helper()
	raw := make([]any, 0, len(fields))
	for _, field := range fields {
		raw = append(raw, field)
	}
	kb := &entity.Knowledgebase{
		ID:           id,
		UserID:       "user-1",
		TenantID:     tenantID,
		Name:         "test-kb",
		EmbdID:       "embd-1",
		CreatedBy:    "user-1",
		Permission:   string(entity.TenantPermissionTeam),
		Status:       sptr(string(entity.StatusValid)),
		ParserConfig: map[string]any{"metadata": map[string]any{"metadata": raw}},
	}
	if err := dao.DB.Create(kb).Error; err != nil {
		t.Fatalf("insert dataset %s: %v", id, err)
	}
}

func TestDeclaredMetadataTypesResolvesAcrossDatasets(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKBWithDeclaredMetadata(t, "kb-1", "tenant-a",
		map[string]interface{}{"key": "tags", "type": common.MetadataTypeList},
		map[string]interface{}{"key": "year", "type": common.MetadataTypeNumber})
	insertTestKBWithDeclaredMetadata(t, "kb-2", "tenant-a",
		map[string]interface{}{"key": "tags", "type": common.MetadataTypeString},
		map[string]interface{}{"key": "year", "type": common.MetadataTypeString})
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), nil)

	got, err := svc.GetMetadataFieldTypeNames(t.Context(), []string{"kb-1", "kb-2"})
	if err != nil {
		t.Fatalf("declaredMetadataTypes: %v", err)
	}
	// A list declaration wins over another dataset's scalar declaration.
	if got["tags"] != common.MetadataTypeList {
		t.Fatalf("tags = %q, want list", got["tags"])
	}
	// Two scalar declarations resolve to the first dataset in the requested order.
	if got["year"] != common.MetadataTypeNumber {
		t.Fatalf("year = %q, want the first requested dataset's number", got["year"])
	}

	reversed, err := svc.GetMetadataFieldTypeNames(t.Context(), []string{"kb-2", "kb-1"})
	if err != nil {
		t.Fatalf("declaredMetadataTypes (reversed): %v", err)
	}
	if reversed["year"] != common.MetadataTypeString {
		t.Fatalf("year (reversed) = %q, want the first requested dataset's string", reversed["year"])
	}
	if reversed["tags"] != common.MetadataTypeList {
		t.Fatalf("tags (reversed) = %q, want list", reversed["tags"])
	}

	// An unknown dataset is skipped, not an error.
	missing, err := svc.GetMetadataFieldTypeNames(t.Context(), []string{"kb-missing"})
	if err != nil {
		t.Fatalf("declaredMetadataTypes (unknown dataset): %v", err)
	}
	if len(missing) != 0 {
		t.Fatalf("declaredMetadataTypes (unknown dataset) = %#v, want empty", missing)
	}
}

// storedListEngine answers the metadata scan with a document that stores one
// field as a list under a key a dataset declares scalar, plus an undeclared list
// field, which is what legacy rows look like.
type storedListEngine struct{ fakeChatDocEngine }

func (storedListEngine) SearchMetadata(_ context.Context, _ *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	return &types.SearchMetadataResult{MetadataRecords: []map[string]interface{}{
		{"id": "doc-1", "meta_fields": map[string]interface{}{
			"tags":   []interface{}{"a", "b"},
			"labels": []interface{}{"x"},
		}},
	}}, nil
}

func TestGetMetadataFieldTypesReportsDeclaredTypesWithoutReadingValues(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKBWithDeclaredMetadata(t, "kb-1", "tenant-a",
		map[string]interface{}{"key": "tags", "type": common.MetadataTypeString},
		map[string]interface{}{"key": "year", "type": common.MetadataTypeNumber},
		map[string]interface{}{"key": "authors", "type": common.MetadataTypeList})
	// The engine would answer with a legacy list under tags and an undeclared
	// labels; neither may reach the answer, because the endpoint no longer reads
	// stored values (the registry records what documents actually hold).
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), storedListEngine{})

	got, err := svc.GetMetadataFieldTypes(t.Context(), []string{"kb-1"})
	if err != nil {
		t.Fatalf("GetMetadataFieldTypes: %v", err)
	}
	// A declared scalar keeps its declared type even if a legacy row stores a list.
	if tags := got["tags"]; tags.Type != common.MetadataTypeString {
		t.Fatalf("tags = %#v, want the declared string", tags)
	}
	if year := got["year"]; year.Type != common.MetadataTypeNumber {
		t.Fatalf("year = %#v, want number", year)
	}
	if authors := got["authors"]; authors.Type != common.MetadataTypeList {
		t.Fatalf("authors = %#v, want list", authors)
	}
	// An undeclared key with no registry row is unknown, and the caller offers
	// every operator for it; it is not inferred from the stored value.
	if labels, ok := got["labels"]; ok {
		t.Fatalf("labels = %#v, want the undeclared stored key left out", labels)
	}
}

func TestGetMetadataFieldTypesReadsTheRegistry(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-1", "tenant-a", 2, 0, 0)
	rows := []*entity.DatasetMetadataField{{
		TenantID: "tenant-a", KBID: "kb-1",
		Key: "note", Type: common.MetadataTypeString,
	}}
	if _, err := dao.NewDatasetMetadataFieldDAO().InsertIfAbsent(t.Context(), dao.DB, rows); err != nil {
		t.Fatalf("InsertIfAbsent: %v", err)
	}
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), nil)
	svc.metadataFieldDAO = dao.NewDatasetMetadataFieldDAO()

	got, err := svc.GetMetadataFieldTypes(t.Context(), []string{"kb-1"})
	if err != nil {
		t.Fatalf("GetMetadataFieldTypes: %v", err)
	}
	if note := got["note"]; note.Type != common.MetadataTypeString {
		t.Fatalf("note = %#v, want the recorded string", note)
	}
}

func TestCanPushDownMetaFiltersUsesFieldTypes(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-1", "tenant-a", 2, 0, 0)
	rows := []*entity.DatasetMetadataField{
		{TenantID: "tenant-a", KBID: "kb-1", Key: "author", Type: common.MetadataTypeString},
		{TenantID: "tenant-a", KBID: "kb-1", Key: "tags", Type: common.MetadataTypeList},
	}
	if _, err := dao.NewDatasetMetadataFieldDAO().InsertIfAbsent(t.Context(), dao.DB, rows); err != nil {
		t.Fatalf("InsertIfAbsent: %v", err)
	}
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), nil)
	svc.metadataFieldDAO = dao.NewDatasetMetadataFieldDAO()
	fieldTypes, err := svc.GetMetadataFieldTypeNames(t.Context(), []string{"kb-1"})
	if err != nil {
		t.Fatalf("GetMetadataFieldTypeNames: %v", err)
	}

	tests := []struct {
		name   string
		filter map[string]interface{}
		want   bool
	}{
		{"positive on list", map[string]interface{}{"key": "tags", "op": "in", "value": []any{"a"}}, true},
		{"not equal on scalar", map[string]interface{}{"key": "author", "op": "≠", "value": "Alice"}, true},
		{"not equal alias on scalar", map[string]interface{}{"key": "author", "op": "!=", "value": "Alice"}, true},
		{"not in on scalar", map[string]interface{}{"key": "author", "op": "not in", "value": []any{"Alice"}}, true},
		{"not contains on scalar", map[string]interface{}{"key": "author", "op": "not contains", "value": "Li"}, true},
		{"not equal on list", map[string]interface{}{"key": "tags", "op": "≠", "value": "a"}, false},
		{"not in on list", map[string]interface{}{"key": "tags", "op": "not in", "value": []any{"a"}}, true},
		{"not contains on list", map[string]interface{}{"key": "tags", "op": "not contains", "value": "a"}, true},
		{"not in on unknown", map[string]interface{}{"key": "labels", "op": "not in", "value": []any{"a"}}, false},
		{"not contains on unknown", map[string]interface{}{"key": "labels", "op": "not contains", "value": "a"}, false},
		{"empty on scalar", map[string]interface{}{"key": "author", "op": "empty"}, true},
		{"empty on unknown", map[string]interface{}{"key": "labels", "op": "empty"}, true},
		{"not empty on scalar", map[string]interface{}{"key": "author", "op": "not empty"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := canPushDownMetaFiltersWithTypes([]map[string]interface{}{tt.filter}, fieldTypes); got != tt.want {
				t.Fatalf("canPushDownMetaFiltersWithTypes = %v, want %v", got, tt.want)
			}
		})
	}
}
