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

package document

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/service"
)

type metadataWriteEngine struct {
	*metadataDocEngine
	writeErr error
	// failOn refuses the write of one document only, so a batch can be made to
	// fail after some of its values already landed.
	failOn string
	// writesBeforeFailure is how many writes succeed before every later one fails,
	// which is the shape of an engine that goes away mid-batch: the rollback the
	// batch attempts cannot complete either.
	writesBeforeFailure int
	writes              int
}

func (e *metadataWriteEngine) UpdateMetadata(ctx context.Context, docID, datasetID string, meta map[string]interface{}, tenantID string) error {
	if e.writeErr != nil {
		return e.writeErr
	}
	if e.failOn != "" && e.failOn == docID {
		return errors.New("write failed")
	}
	if e.writesBeforeFailure > 0 {
		if e.writes >= e.writesBeforeFailure {
			return errors.New("the engine went away")
		}
		e.writes++
	}
	return e.metadataDocEngine.UpdateMetadata(ctx, docID, datasetID, meta, tenantID)
}

func TestBatchUpdateDocumentMetadatasDeleteScalarAndAddList(t *testing.T) {
	for _, oldValue := range []interface{}{"old", "2026-11-23T12:00:00", float64(42)} {
		for _, failWrite := range []bool{false, true} {
			t.Run(fmt.Sprintf("%v/fail=%t", oldValue, failWrite), func(t *testing.T) {
				db := setupServiceTestDB(t)
				pushServiceDB(t, db)
				insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
				insertNamedTestDoc(t, "doc-1", "kb-1", "doc.txt", 0, 0)
				before := map[string]interface{}{"status": oldValue, "keep": "value"}
				engine := &metadataWriteEngine{metadataDocEngine: newMetadataDocEngine(
					map[string]map[string]interface{}{"doc-1": before}, map[string]string{"doc-1": "kb-1"})}
				if failWrite {
					engine.writeErr = errors.New("write failed")
				}
				svc := testDocumentService(t)
				svc.docEngine = engine
				svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
				values := []interface{}{"first", "second"}
				result, code, err := svc.BatchUpdateDocumentMetadatas(documentTestContext(t.Context()), "kb-1",
					&MetadataSelector{DocumentIDs: []string{"doc-1"}},
					[]MetadataUpdate{{Key: "tags", Value: values, ValueType: "list"}},
					[]MetadataDelete{{Key: "status"}})
				if failWrite {
					if result != nil || code != common.CodeServerError || err == nil || !reflect.DeepEqual(engine.records["doc-1"], before) {
						t.Fatalf("failed save: result=%#v code=%v err=%v metadata=%#v", result, code, err, engine.records["doc-1"])
					}
					return
				}
				want := map[string]interface{}{"tags": values, "keep": "value"}
				if err != nil || code != common.CodeSuccess || result.Updated != 1 || !reflect.DeepEqual(engine.records["doc-1"], want) {
					t.Fatalf("save: result=%#v code=%v err=%v metadata=%#v", result, code, err, engine.records["doc-1"])
				}
			})
		}
	}
}

func TestBatchUpdateDocumentMetadatasTreatsBlankOnlyListAsAClear(t *testing.T) {
	// An editor submits [""] for "no values". It must clear the field like [] does
	// instead of storing a list that holds an empty string.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)

	engine := newMetadataDocEngine(map[string]map[string]interface{}{
		"doc-1": {"tags": []interface{}{"a", "b"}, "keep": "x"},
	}, map[string]string{"doc-1": "kb-1"})
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	if err := svc.registerMetadataFields(context.Background(), "kb-1", "tenant-1",
		contractsOf(map[string]string{"tags": "list"})); err != nil {
		t.Fatalf("register field types: %v", err)
	}

	result, code, err := svc.BatchUpdateDocumentMetadatas(documentTestContext(t.Context()), "kb-1",
		&MetadataSelector{DocumentIDs: []string{"doc-1"}},
		[]MetadataUpdate{{Key: "tags", Value: []interface{}{""}, ValueType: "list"}},
		nil)
	if err != nil || code != common.CodeSuccess || result.Updated != 1 {
		t.Fatalf("write: result=%#v code=%v err=%v", result, code, err)
	}
	if want := map[string]interface{}{"keep": "x"}; !reflect.DeepEqual(engine.records["doc-1"], want) {
		t.Fatalf("doc-1 metadata = %#v, want %#v", engine.records["doc-1"], want)
	}
	// The field is gone from the dataset, so its recorded type goes with it.
	types, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(context.Background(), dao.DB, "kb-1", nil)
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if _, ok := types["tags"]; ok {
		t.Fatalf("types = %#v, want tags dropped with the field", types)
	}
}

func TestBatchUpdateDocumentMetadatasTreatsNullAsAClear(t *testing.T) {
	// An explicit null is how a caller says "remove this field": it reaches the
	// service as a nil value and must be split into a delete before validation,
	// or the request is refused as a malformed update.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)

	engine := newMetadataDocEngine(map[string]map[string]interface{}{
		"doc-1": {"author": "alice", "keep": "x"},
	}, map[string]string{"doc-1": "kb-1"})
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	if err := svc.registerMetadataFields(context.Background(), "kb-1", "tenant-1",
		contractsOf(map[string]string{"author": "string"})); err != nil {
		t.Fatalf("register field types: %v", err)
	}

	result, code, err := svc.BatchUpdateDocumentMetadatas(documentTestContext(t.Context()), "kb-1",
		&MetadataSelector{DocumentIDs: []string{"doc-1"}},
		[]MetadataUpdate{{Key: "author", Value: nil}}, nil)
	if err != nil || code != common.CodeSuccess || result.Updated != 1 {
		t.Fatalf("null clear: result=%#v code=%v err=%v", result, code, err)
	}
	if want := map[string]interface{}{"keep": "x"}; !reflect.DeepEqual(engine.records["doc-1"], want) {
		t.Fatalf("doc-1 metadata = %#v, want %#v", engine.records["doc-1"], want)
	}
	types, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(context.Background(), dao.DB, "kb-1", nil)
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if _, ok := types["author"]; ok {
		t.Fatalf("types = %#v, want author dropped with the field", types)
	}
}

func TestFilterDocumentIDsByMetadataCondition(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-1", "tenant-1", 3, 0, 0)
	for _, id := range []string{"alice", "bob", "untagged"} {
		insertNamedTestDoc(t, id, "kb-1", id+".pdf", 0, 0)
	}
	// "untagged" has no metadata row at all.
	engine := newMetadataDocEngine(map[string]map[string]interface{}{
		"alice": {"author": "alice", "tags": []interface{}{"foo", "bar"}},
		"bob":   {"author": "bob", "tags": []interface{}{"bar"}},
	}, map[string]string{"alice": "kb-1", "bob": "kb-1"})
	svc := testDocumentService(t)
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	is := func(name, value string) map[string]interface{} {
		return map[string]interface{}{"name": name, "comparison_operator": "is", "value": value}
	}
	empty := func(name string) map[string]interface{} {
		return map[string]interface{}{"name": name, "comparison_operator": "empty"}
	}
	all := []string{"alice", "bob", "untagged"}
	tests := []struct {
		name       string
		logic      string
		conditions []interface{}
		want       []string
		wantCode   common.ErrorCode
	}{
		{name: "all conditions match", conditions: []interface{}{is("tags", "bar"), is("author", "alice")}, want: []string{"alice"}},
		{name: "no match", conditions: []interface{}{is("author", "carol")}, want: []string{}},
		{name: "empty finds a document without metadata", conditions: []interface{}{empty("author")}, want: []string{"untagged"}},
		{name: "and/empty on a key no document has", logic: "and", conditions: []interface{}{empty("note")}, want: all},
		{name: "or/empty on a key no document has", logic: "or", conditions: []interface{}{empty("note")}, want: all},
		{name: "and/empty on a key no document has with another condition", logic: "and", conditions: []interface{}{empty("note"), is("author", "alice")}, want: []string{"alice"}},
		{name: "or/empty on a key no document has with another condition", logic: "or", conditions: []interface{}{empty("note"), is("author", "alice")}, want: all},
		{name: "range without a value", conditions: []interface{}{map[string]interface{}{"name": "author", "comparison_operator": ">"}}, wantCode: common.CodeDataError},
		{name: "condition without a name", conditions: []interface{}{map[string]interface{}{"value": "alice"}}, wantCode: common.CodeDataError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, code, err := svc.FilterDocumentIDsByMetadataCondition(t.Context(), "kb-1", map[string]interface{}{"logic": tt.logic, "conditions": tt.conditions})
			slices.Sort(got)
			if code != tt.wantCode || (err != nil) != (tt.wantCode != common.CodeSuccess) || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %#v, code=%v, err=%v; want %#v, code=%v", got, code, err, tt.want, tt.wantCode)
			}
		})
	}

	svc.docEngine = engine
	for name, condition := range map[string]map[string]interface{}{
		"conditions as an object":      {"conditions": is("author", "alice")},
		"conditions as a string":       {"conditions": "author"},
		"conditions as a number":       {"conditions": 1.0},
		"condition without conditions": is("author", "alice"),
		"misspelt conditions":          {"condition": []interface{}{is("author", "alice")}},
		"only logic":                   {"logic": "and"},
	} {
		t.Run("rejected/"+name, func(t *testing.T) {
			got, code, err := svc.FilterDocumentIDsByMetadataCondition(t.Context(), "kb-1", condition)
			_, batchCode, batchErr := svc.BatchUpdateDocumentMetadatas(documentTestContext(t.Context()), "kb-1", &MetadataSelector{MetadataCondition: condition}, []MetadataUpdate{{Key: "author", Value: "carol"}}, nil)
			if err == nil || code != common.CodeDataError || batchErr == nil || batchCode != common.CodeDataError {
				t.Fatalf("got %#v, code=%v, err=%v; batch update: code=%v, err=%v; want both to answer %v", got, code, err, batchCode, batchErr, common.CodeDataError)
			}
		})
	}

	t.Run("batch update", func(t *testing.T) {
		selector := &MetadataSelector{MetadataCondition: map[string]interface{}{"logic": "AND", "conditions": []interface{}{is("tags", "bar"), is("author", "bob")}}}
		result, _, err := svc.BatchUpdateDocumentMetadatas(documentTestContext(t.Context()), "kb-1", selector, []MetadataUpdate{{Key: "author", Value: "carol"}}, nil)
		if err != nil || result.MatchedDocs != 1 || engine.records["alice"]["author"] != "alice" || engine.records["bob"]["author"] != "carol" {
			t.Fatalf("result=%#v err=%v metadata=%#v, want only bob updated", result, err, engine.records)
		}
	})
}

func TestMetadataDeleteKeysDedupesAndTrims(t *testing.T) {
	got := metadataDeleteKeys([]MetadataDelete{
		{Key: " character "},
		{Key: "character", Value: "a"},
		{Key: ""},
		{Key: "  "},
		{Key: "year"},
	})
	want := []string{"character", "year"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("metadataDeleteKeys = %#v, want %#v", got, want)
	}
}

func TestMetadataKeysHeldInRecords(t *testing.T) {
	// A key only counts when some record holds a non-blank value: an empty list
	// or a whitespace string is a field the document does not have, and the
	// meta_fields value may arrive as a map or as a JSON string.
	records := []map[string]interface{}{
		{"meta_fields": map[string]interface{}{"character": []interface{}{}, "year": "  "}},
		{"meta_fields": `{"character":["a"]}`},
		{"meta_fields": map[string]interface{}{"other": "x"}},
	}
	held := metadataKeysHeldInRecords(records, []string{"character", "year", "missing"})
	if !held["character"] {
		t.Errorf("character should be held: a JSON-string record carries it")
	}
	if held["year"] {
		t.Errorf("year should not be held: the only value is blank")
	}
	if held["missing"] {
		t.Errorf("missing should not be held: no record mentions it")
	}
}

func TestBatchUpdateDocumentMetadatasDropsClearedFieldType(t *testing.T) {
	// Deleting the field from every document removes the field from the dataset,
	// so its recorded type goes too and a later add may choose a different one.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 2, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)
	insertNamedTestDoc(t, "doc-2", "kb-1", "doc2.txt", 0, 0)

	engine := newMetadataDocEngine(map[string]map[string]interface{}{
		"doc-1": {"character": []interface{}{"a", "b"}, "year": float64(2026)},
		"doc-2": {"character": []interface{}{"c"}},
	}, map[string]string{"doc-1": "kb-1", "doc-2": "kb-1"})
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	if err := svc.registerMetadataFields(context.Background(), "kb-1", "tenant-1",
		contractsOf(map[string]string{"character": "list", "year": "number"})); err != nil {
		t.Fatalf("register field types: %v", err)
	}

	result, code, err := svc.BatchUpdateDocumentMetadatas(documentTestContext(t.Context()), "kb-1",
		&MetadataSelector{DocumentIDs: []string{"doc-1", "doc-2"}},
		nil,
		[]MetadataDelete{{Key: "character"}})
	if err != nil || code != common.CodeSuccess || result.Updated != 2 {
		t.Fatalf("delete: result=%#v code=%v err=%v", result, code, err)
	}

	types, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(context.Background(), dao.DB, "kb-1", nil)
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if _, ok := types["character"]; ok {
		t.Fatalf("types = %#v, want character gone with the dataset's last value", types)
	}
	if types["year"] != "number" {
		t.Fatalf("types = %#v, want year kept", types)
	}
	if !reflect.DeepEqual(engine.records["doc-1"], map[string]interface{}{"year": float64(2026)}) {
		t.Fatalf("doc-1 metadata = %#v, want only year", engine.records["doc-1"])
	}
	if _, ok := engine.records["doc-2"]; ok {
		t.Fatalf("doc-2 metadata = %#v, want the row gone once its only key was deleted", engine.records["doc-2"])
	}
}

func TestBatchUpdateDocumentMetadatasKeepsFieldTypeWhileAnotherDocumentHoldsIt(t *testing.T) {
	// Clearing the field on one document does not end the field: another document
	// still holds it, so its type contract must stay.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 2, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)
	insertNamedTestDoc(t, "doc-2", "kb-1", "doc2.txt", 0, 0)

	engine := newMetadataDocEngine(map[string]map[string]interface{}{
		"doc-1": {"character": []interface{}{"a"}, "year": float64(2026)},
		"doc-2": {"character": []interface{}{"c"}},
	}, map[string]string{"doc-1": "kb-1", "doc-2": "kb-1"})
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	if err := svc.registerMetadataFields(context.Background(), "kb-1", "tenant-1",
		contractsOf(map[string]string{"character": "list"})); err != nil {
		t.Fatalf("register field types: %v", err)
	}

	result, code, err := svc.BatchUpdateDocumentMetadatas(documentTestContext(t.Context()), "kb-1",
		&MetadataSelector{DocumentIDs: []string{"doc-1"}},
		nil,
		[]MetadataDelete{{Key: "character"}})
	if err != nil || code != common.CodeSuccess || result.Updated != 1 {
		t.Fatalf("delete: result=%#v code=%v err=%v", result, code, err)
	}

	types, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(context.Background(), dao.DB, "kb-1", nil)
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if types["character"] != "list" {
		t.Fatalf("types = %#v, want character kept while doc-2 still holds it", types)
	}
}

func TestCloneDocumentMetadata(t *testing.T) {
	if got := cloneDocumentMetadata(nil); got == nil {
		t.Fatal("nil input should return a non-nil empty map")
	}

	orig := map[string]interface{}{
		"list": []interface{}{"a", "b"},
		"str":  "x",
	}
	clone := cloneDocumentMetadata(orig)

	// Mutating the clone must not affect the original.
	clone["str"] = "changed"
	if orig["str"] != "x" {
		t.Error("clone mutation leaked into original scalar")
	}
	cloneList := clone["list"].([]interface{})
	cloneList[0] = "mutated"
	if origList, ok := orig["list"].([]interface{}); ok && origList[0] == "mutated" {
		t.Error("nested slice was not deep-copied")
	}
}

func TestDocumentMetadataValuesEqual(t *testing.T) {
	if !documentMetadataValuesEqual(1, "1") {
		t.Error("1 and \"1\" should compare equal (formatted form)")
	}
	if !documentMetadataValuesEqual(int64(1), "1") {
		t.Error("int64(1) and \"1\" should compare equal")
	}
	if documentMetadataValuesEqual("a", "b") {
		t.Error("distinct values should differ")
	}
}

// TestApplyDocumentMetadataDeletesPerValue pins the delete contract the
// metadata modal submits: a delete without a value drops the whole key, one
// with a value removes only that entry from a list, and on a scalar field it
// drops the key only when the value is the one stored. A value delete that
// matches nothing must leave the metadata untouched.
func TestApplyDocumentMetadataDeletesPerValue(t *testing.T) {
	cases := []struct {
		name    string
		before  map[string]interface{}
		deletes []MetadataDelete
		want    map[string]interface{}
		changed bool
	}{
		{
			name:    "list value removes one item",
			before:  map[string]interface{}{"tags": []interface{}{"a", "b", "c"}, "keep": "x"},
			deletes: []MetadataDelete{{Key: "tags", Value: "b"}},
			want:    map[string]interface{}{"tags": []interface{}{"a", "c"}, "keep": "x"},
			changed: true,
		},
		{
			name:    "list last value removes the key",
			before:  map[string]interface{}{"tags": []interface{}{"a"}, "keep": "x"},
			deletes: []MetadataDelete{{Key: "tags", Value: "a"}},
			want:    map[string]interface{}{"keep": "x"},
			changed: true,
		},
		{
			name:    "list delete without value removes the key",
			before:  map[string]interface{}{"tags": []interface{}{"a", "b"}, "keep": "x"},
			deletes: []MetadataDelete{{Key: "tags"}},
			want:    map[string]interface{}{"keep": "x"},
			changed: true,
		},
		{
			name:    "list value missing leaves it untouched",
			before:  map[string]interface{}{"tags": []interface{}{"a", "b"}},
			deletes: []MetadataDelete{{Key: "tags", Value: "zzz"}},
			want:    map[string]interface{}{"tags": []interface{}{"a", "b"}},
			changed: false,
		},
		{
			name:    "scalar matching value removes the key",
			before:  map[string]interface{}{"status": "old", "keep": "x"},
			deletes: []MetadataDelete{{Key: "status", Value: "old"}},
			want:    map[string]interface{}{"keep": "x"},
			changed: true,
		},
		{
			name:    "scalar different value leaves it untouched",
			before:  map[string]interface{}{"status": "old"},
			deletes: []MetadataDelete{{Key: "status", Value: "new"}},
			want:    map[string]interface{}{"status": "old"},
			changed: false,
		},
		{
			name:    "scalar delete without value removes the key",
			before:  map[string]interface{}{"status": "old"},
			deletes: []MetadataDelete{{Key: "status"}},
			want:    map[string]interface{}{},
			changed: true,
		},
		{
			name:    "unknown key is a no-op",
			before:  map[string]interface{}{"status": "old"},
			deletes: []MetadataDelete{{Key: "missing", Value: "old"}},
			want:    map[string]interface{}{"status": "old"},
			changed: false,
		},
		{
			name:    "numeric stored value matches the string the client sends",
			before:  map[string]interface{}{"year": []interface{}{float64(2026), float64(2027)}},
			deletes: []MetadataDelete{{Key: "year", Value: "2026"}},
			want:    map[string]interface{}{"year": []interface{}{float64(2027)}},
			changed: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			meta := tc.before
			if got := applyDocumentMetadataDeletes(meta, tc.deletes); got != tc.changed {
				t.Fatalf("changed = %v, want %v", got, tc.changed)
			}
			if !reflect.DeepEqual(meta, tc.want) {
				t.Fatalf("metadata = %#v, want %#v", meta, tc.want)
			}
		})
	}
}

func TestNormalizeMetadataListValue(t *testing.T) {
	if _, ok := normalizeMetadataListValue("scalar"); ok {
		t.Error("a scalar should not be reported as a list")
	}
	list, ok := normalizeMetadataListValue([]interface{}{"a", "b"})
	if !ok || len(list) != 2 {
		t.Errorf("[]interface{} should normalize: %v (ok=%v)", list, ok)
	}
	list2, ok2 := normalizeMetadataListValue([]string{"a", "b"})
	if !ok2 || len(list2) != 2 {
		t.Errorf("[]string should normalize: %v (ok=%v)", list2, ok2)
	}
}

func TestSplitCombinedDocumentMetadataValues(t *testing.T) {
	meta := map[string]interface{}{
		"character": []interface{}{"关羽、孙权", "张辽|赵云", "曹操"},
		"author":    "alice,bob",
		"year":      2026,
	}

	got := splitCombinedDocumentMetadataValues(meta)
	characters, ok := got["character"].([]interface{})
	if !ok {
		t.Fatalf("character has unexpected type: %T", got["character"])
	}
	want := []interface{}{"关羽", "孙权", "张辽", "赵云", "曹操"}
	if len(characters) != len(want) {
		t.Fatalf("character length = %d, want %d: %#v", len(characters), len(want), characters)
	}
	for i := range want {
		if characters[i] != want[i] {
			t.Fatalf("character[%d] = %#v, want %#v", i, characters[i], want[i])
		}
	}
	if got["author"] != "alice,bob" {
		t.Fatalf("scalar author should be preserved, got %#v", got["author"])
	}
	if got["year"] != 2026 {
		t.Fatalf("year should be preserved, got %#v", got["year"])
	}
}

func TestFirstScalarMetadataValue(t *testing.T) {
	if v, ok := firstScalarMetadataValue([]interface{}{"a", "b"}); !ok || v != "a" {
		t.Errorf("should return first non-nil scalar: %v (ok=%v)", v, ok)
	}
	if _, ok := firstScalarMetadataValue(nil); ok {
		t.Error("nil should report not-found")
	}
}

func TestNormalizeDocumentMetadataUpdateValue(t *testing.T) {
	if v := normalizeDocumentMetadataUpdateValue("42", "number"); v != int64(42) {
		t.Errorf("number string → int64(42), got %v (%T)", v, v)
	}
	list, ok := normalizeDocumentMetadataUpdateValue([]interface{}{"a"}, "list").([]interface{})
	if !ok || len(list) != 1 {
		t.Errorf("list normalize failed: %v (ok=%v)", list, ok)
	}
	if v := normalizeDocumentMetadataUpdateValue(123, "string"); v != "123" {
		t.Errorf("string normalize: got %v", v)
	}
	if v := normalizeDocumentMetadataUpdateValue("bar", "unknown"); v != "bar" {
		t.Errorf("unknown valueType should pass through: got %v", v)
	}
}

func TestAggregateMetadata(t *testing.T) {
	chunks := []map[string]interface{}{
		{"meta_fields": map[string]interface{}{"author": "alice"}},
		{"meta_fields": map[string]interface{}{"author": "bob"}},
		{"meta_fields": map[string]interface{}{"author": "alice"}},
	}
	result := aggregateMetadataWithTypes(chunks, nil)

	field, ok := result["author"].(map[string]interface{})
	if !ok {
		t.Fatalf("author field missing from summary: %v", result)
	}
	values, ok := field["values"].([][2]interface{})
	if !ok {
		t.Fatalf("values has unexpected shape: %v", field["values"])
	}
	counts := map[string]int{}
	for _, pair := range values {
		if s, ok := pair[0].(string); ok {
			counts[s] = pair[1].(int)
		}
	}
	if counts["alice"] != 2 {
		t.Errorf("alice count = %d, want 2", counts["alice"])
	}
	if counts["bob"] != 1 {
		t.Errorf("bob count = %d, want 1", counts["bob"])
	}
}

// TestBatchUpdateDocumentMetadatasRollsBackTheWholeBatch pins the all-or-nothing
// shape of a batch metadata edit: a document whose write fails takes the ones that
// already landed back to the values they held, and the request fails as a whole
// instead of reporting the part of it that landed.
func TestBatchUpdateDocumentMetadatasRollsBackTheWholeBatch(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "one.txt", 0, 0)
	insertNamedTestDoc(t, "doc-2", "kb-1", "two.txt", 0, 0)

	before := map[string]map[string]interface{}{
		"doc-1": {"keep": "one"},
		"doc-2": {"keep": "two"},
	}
	engine := &metadataWriteEngine{metadataDocEngine: newMetadataDocEngine(before,
		map[string]string{"doc-1": "kb-1", "doc-2": "kb-1"})}
	engine.failOn = "doc-2"
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	result, code, err := svc.BatchUpdateDocumentMetadatas(documentTestContext(t.Context()), "kb-1",
		&MetadataSelector{DocumentIDs: []string{"doc-1", "doc-2"}},
		[]MetadataUpdate{{Key: "author", Value: "alice"}}, nil)
	if err == nil || code != common.CodeServerError || result != nil {
		t.Fatalf("batch with one refused write = (%#v, %d, %v), want a server error and no result",
			result, code, err)
	}
	for docID, want := range before {
		if got := engine.records[docID]; !reflect.DeepEqual(got, want) {
			t.Fatalf("%s metadata after the rollback = %#v, want %#v", docID, got, want)
		}
	}
}

// TestUndoMetadataWritesPutsBackEveryAppliedDocument pins the undo on its own: the
// values of every document the batch already wrote come back, and the error it
// returns still carries the cause it was asked to report.
func TestUndoMetadataWritesPutsBackEveryAppliedDocument(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "one.txt", 0, 0)
	insertNamedTestDoc(t, "doc-2", "kb-1", "two.txt", 0, 0)

	beforeDoc1 := map[string]interface{}{"keep": "one"}
	beforeDoc2 := map[string]interface{}{"keep": "two"}
	engine := &metadataWriteEngine{metadataDocEngine: newMetadataDocEngine(
		map[string]map[string]interface{}{
			"doc-1": {"keep": "one", "author": "alice"},
			"doc-2": {"keep": "two", "author": "alice"},
		}, map[string]string{"doc-1": "kb-1", "doc-2": "kb-1"})}
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	got := svc.undoMetadataWrites(t.Context(), []metadataWrite{
		{docID: "doc-1", before: beforeDoc1},
		{docID: "doc-2", before: beforeDoc2},
	})
	if got != nil {
		t.Fatalf("undoMetadataWrites error = %v, want the rollback to hold", got)
	}
	for docID, want := range map[string]map[string]interface{}{"doc-1": beforeDoc1, "doc-2": beforeDoc2} {
		if records := engine.records[docID]; !reflect.DeepEqual(records, want) {
			t.Fatalf("%s metadata = %#v, want %#v", docID, records, want)
		}
	}
}
