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
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service"
)

func TestValidateMetadataUpdatesNormalizesTheValue(t *testing.T) {
	updates := []MetadataUpdate{
		{Key: "tags", Value: "solo", ValueType: "list"},
		{Key: "year", Value: "2024", ValueType: "number"},
		{Key: "published", Value: " 2026-01-02T03:04:05 ", ValueType: "time"},
		{Key: "untyped", Value: "kept", ValueType: "string"},
	}
	types := map[string]string{
		"tags":      common.MetadataTypeList,
		"year":      common.MetadataTypeNumber,
		"published": common.MetadataTypeTime,
	}

	got, err := validateMetadataUpdates(updates, types)
	if err != nil {
		t.Fatalf("validateMetadataUpdates: %v", err)
	}
	// The type is the one the caller asked for, which had to match the field's;
	// only the representation is normalized.
	if want := []any{"solo"}; !reflect.DeepEqual(got[0].Value, want) || got[0].ValueType != common.MetadataTypeList {
		t.Fatalf("tags = %#v (valueType %q), want %#v/list", got[0].Value, got[0].ValueType, want)
	}
	if got[1].Value != int64(2024) || got[1].ValueType != common.MetadataTypeNumber {
		t.Fatalf("year = %#v (valueType %q), want int64(2024)/number", got[1].Value, got[1].ValueType)
	}
	if got[2].Value != "2026-01-02T03:04:05" || got[2].ValueType != common.MetadataTypeTime {
		t.Fatalf("published = %#v (valueType %q), want the trimmed timestamp/time", got[2].Value, got[2].ValueType)
	}
	if got[3].Value != "kept" || got[3].ValueType != "string" {
		t.Fatalf("untyped = %#v (valueType %q), want untouched", got[3].Value, got[3].ValueType)
	}
	// The request slice is copied, not rewritten in place.
	if updates[1].Value != "2024" || updates[1].ValueType != "number" {
		t.Fatalf("input update mutated: %#v", updates[1])
	}
}

func TestValidateMetadataUpdatesRejectsADifferentType(t *testing.T) {
	// Both directions: the type is not converted in any direction, because the
	// user picks the type and a dataset keeps one type per field.
	cases := []struct {
		name      string
		update    MetadataUpdate
		fieldType string
		mentions  []string
	}{
		{
			name:      "list written to a string field",
			update:    MetadataUpdate{Key: "character", Value: []any{"a", "b"}, ValueType: "list"},
			fieldType: common.MetadataTypeString,
			mentions:  []string{`"character"`, "string in this dataset", "a list value cannot be written"},
		},
		{
			name:      "string written to a list field",
			update:    MetadataUpdate{Key: "character", Value: "a", ValueType: "string"},
			fieldType: common.MetadataTypeList,
			mentions:  []string{`"character"`, "list in this dataset", "a string value cannot be written"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := validateMetadataUpdates(
				[]MetadataUpdate{tc.update},
				map[string]string{"character": tc.fieldType},
			)
			if err == nil {
				t.Fatal("expected the write to be rejected")
			}
			for _, want := range tc.mentions {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %v, want it to contain %q", err, want)
				}
			}
		})
	}
}

func TestValidateMetadataUpdatesRejectsAnUnrepresentableValue(t *testing.T) {
	_, err := validateMetadataUpdates(
		[]MetadataUpdate{{Key: "year", Value: "many", ValueType: "number"}},
		map[string]string{"year": common.MetadataTypeNumber},
	)
	if err == nil {
		t.Fatal("expected an error for a text value in a number field")
	}
	if !strings.Contains(err.Error(), `"year"`) || !strings.Contains(err.Error(), "number") {
		t.Fatalf("error = %v, want it to name the field and its type", err)
	}
}

func TestValidateMetadataUpdatesInfersTheTypeFromTheValue(t *testing.T) {
	// A client that sends no value_type still asks for the shape of the value it
	// sent, so a scalar sent to a list field is refused instead of wrapped.
	_, err := validateMetadataUpdates(
		[]MetadataUpdate{{Key: "character", Value: "C"}},
		map[string]string{"character": common.MetadataTypeList},
	)
	if err == nil {
		t.Fatal("expected a scalar sent to a list field to be refused")
	}

	got, err := validateMetadataUpdates(
		[]MetadataUpdate{{Key: "character", Value: []any{"C"}}},
		map[string]string{"character": common.MetadataTypeList},
	)
	if err != nil {
		t.Fatalf("validateMetadataUpdates: %v", err)
	}
	if got[0].ValueType != common.MetadataTypeList {
		t.Fatalf("valueType = %q, want the field's list type", got[0].ValueType)
	}
}

func TestValidateMetadataUpdatesWithoutTypesIsANoOp(t *testing.T) {
	updates := []MetadataUpdate{{Key: "tags", Value: "a", ValueType: "string"}}
	got, err := validateMetadataUpdates(updates, nil)
	if err != nil {
		t.Fatalf("validateMetadataUpdates: %v", err)
	}
	if !reflect.DeepEqual(got, updates) {
		t.Fatalf("got %#v, want %#v", got, updates)
	}
}

func TestValidateMetadataListKeepsScalarItems(t *testing.T) {
	got, err := validateMetadataUpdates(
		[]MetadataUpdate{{Key: "scores", Value: []any{1.0, "2", ""}, ValueType: "list"}},
		map[string]string{"scores": common.MetadataTypeList},
	)
	if err != nil {
		t.Fatalf("validateMetadataUpdates: %v", err)
	}
	if want := []any{1.0, "2"}; !reflect.DeepEqual(got[0].Value, want) {
		t.Fatalf("scores = %#v, want %#v", got[0].Value, want)
	}
}

func TestAggregateMetadataWithTypesUsesTheDeclaredType(t *testing.T) {
	chunks := []map[string]interface{}{
		{"meta_fields": map[string]interface{}{
			"year": "2024", // legacy text, but the dataset declares a number
			"tags": []any{"a"},
			"note": "hello",
		}},
		{"meta_fields": map[string]interface{}{
			"year": "2025",
			"tags": "b",
		}},
	}

	summary := aggregateMetadataWithTypes(chunks, map[string]string{
		"year": common.MetadataTypeNumber,
		"tags": common.MetadataTypeString,
	})

	year := summary["year"].(map[string]interface{})
	if year["type"] != common.MetadataTypeNumber {
		t.Fatalf("year = %#v, want the declared number type", year)
	}
	// The declaration stays authoritative even when a document's historical
	// value is a list: this is the write contract, so the edit dialog must offer
	// String and the historical value is still listed.
	tags := summary["tags"].(map[string]interface{})
	if tags["type"] != common.MetadataTypeString {
		t.Fatalf("tags = %#v, want the declared string type", tags)
	}
	note := summary["note"].(map[string]interface{})
	if note["type"] != common.MetadataTypeString {
		t.Fatalf("note = %#v, want a scalar string", note)
	}
}

func TestValidateMetadataUpdatesNormalizesAnUnnamedScalarType(t *testing.T) {
	// A text input sends "2024" without naming a type; the field is a number, so
	// the value is normalized rather than refused.
	got, err := validateMetadataUpdates(
		[]MetadataUpdate{{Key: "year", Value: "2024"}},
		map[string]string{"year": common.MetadataTypeNumber},
	)
	if err != nil {
		t.Fatalf("validateMetadataUpdates: %v", err)
	}
	if got[0].Value != int64(2024) || got[0].ValueType != common.MetadataTypeNumber {
		t.Fatalf("year = %#v, want int64(2024) typed as number", got[0])
	}
}

func TestValidateMetadataUpdatesRefusesANamedTypeChange(t *testing.T) {
	// Naming the type is a declaration of intent, so writing a string to a number
	// field is a type change and stays refused even when the value would parse.
	_, err := validateMetadataUpdates(
		[]MetadataUpdate{{Key: "year", Value: "2024", ValueType: common.MetadataTypeString}},
		map[string]string{"year": common.MetadataTypeNumber},
	)
	if err == nil {
		t.Fatal("expected an explicitly named string write to a number field to be refused")
	}
}

func TestBlankValue(t *testing.T) {
	// A list counts as blank when every item carries nothing: the editors submit
	// [""] for "no values", and that has to behave like [] rather than pinning a
	// one-element list on the field.
	cases := []struct {
		name  string
		value any
		want  bool
	}{
		{name: "nil", value: nil, want: true},
		{name: "empty string", value: "", want: true},
		{name: "whitespace", value: "  ", want: true},
		{name: "empty list", value: []any{}, want: true},
		{name: "one empty string", value: []any{""}, want: true},
		{name: "blank items", value: []any{" ", nil}, want: true},
		{name: "empty typed list", value: []string{}, want: true},
		{name: "typed blank item", value: []string{""}, want: true},
		{name: "nested blank list", value: []any{[]any{""}}, want: true},
		{name: "no value", value: "x", want: false},
		{name: "zero", value: 0.0, want: false},
		{name: "false", value: false, want: false},
		{name: "list with a value", value: []any{"", "x"}, want: false},
		{name: "list with zero", value: []any{0.0}, want: false},
		{name: "nested list with a value", value: []any{[]any{"x"}}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := blankValue(tc.value); got != tc.want {
				t.Fatalf("blankValue(%#v) = %v, want %v", tc.value, got, tc.want)
			}
		})
	}
}

func TestSplitBlankMetadataUpdatesClearsInsteadOfWriting(t *testing.T) {
	// A blank carries no value, so it is not stored as a value of the field's
	// type: it clears the key. This is what lets a number or time field be
	// emptied without a type error, and what keeps "" from pinning a text
	// mapping on it.
	cases := []struct {
		name string
		upd  MetadataUpdate
	}{
		{name: "empty string in a string field", upd: MetadataUpdate{Key: "author", Value: "", ValueType: common.MetadataTypeString}},
		{name: "blank (whitespace) string", upd: MetadataUpdate{Key: "author", Value: "  ", ValueType: common.MetadataTypeString}},
		{name: "empty list in a list field", upd: MetadataUpdate{Key: "tags", Value: []any{}, ValueType: common.MetadataTypeList}},
		{name: "empty typed list", upd: MetadataUpdate{Key: "tags", Value: []string{}, ValueType: common.MetadataTypeList}},
		{name: "list of one empty string", upd: MetadataUpdate{Key: "tags", Value: []any{""}, ValueType: common.MetadataTypeList}},
		{name: "list of blank and nil items", upd: MetadataUpdate{Key: "tags", Value: []any{"  ", nil}, ValueType: common.MetadataTypeList}},
		{name: "typed list of one empty string", upd: MetadataUpdate{Key: "tags", Value: []string{""}, ValueType: common.MetadataTypeList}},
		{name: "nested blank list", upd: MetadataUpdate{Key: "tags", Value: []any{[]any{""}}, ValueType: common.MetadataTypeList}},
		{name: "null in a string field", upd: MetadataUpdate{Key: "author", Value: nil}},
		{name: "empty string in a number field", upd: MetadataUpdate{Key: "year", Value: "", ValueType: common.MetadataTypeNumber}},
		{name: "empty string in a time field", upd: MetadataUpdate{Key: "published", Value: "", ValueType: common.MetadataTypeTime}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kept, deletes := splitBlankMetadataUpdates([]MetadataUpdate{tc.upd})
			if len(kept) != 0 {
				t.Fatalf("blank kept as an update: %#v", kept)
			}
			if len(deletes) != 1 || deletes[0].Key != tc.upd.Key || deletes[0].Value != nil {
				t.Fatalf("deletes = %#v, want a whole-key delete of %q", deletes, tc.upd.Key)
			}
		})
	}
}

func TestSplitBlankMetadataUpdatesNarrowsToTheMatch(t *testing.T) {
	// Editing one value to "" removes that value: the match narrows the clear,
	// so a list keeps its other values instead of losing the whole field.
	kept, deletes := splitBlankMetadataUpdates([]MetadataUpdate{
		{Key: "character", Match: "关羽", Value: "", ValueType: common.MetadataTypeList},
	})
	if len(kept) != 0 {
		t.Fatalf("blank kept as an update: %#v", kept)
	}
	if len(deletes) != 1 || deletes[0].Key != "character" || deletes[0].Value != "关羽" {
		t.Fatalf("deletes = %#v, want character/关羽", deletes)
	}
}

func TestSplitBlankMetadataUpdatesKeepsValues(t *testing.T) {
	// Zero and false are values, not blanks: only the empty ones clear.
	updates := []MetadataUpdate{
		{Key: "year", Value: 0.0, ValueType: common.MetadataTypeNumber},
		{Key: "author", Value: "alice", ValueType: common.MetadataTypeString},
		{Key: "tags", Value: []any{"a"}, ValueType: common.MetadataTypeList},
		{Key: "mixed", Value: []any{"", "a"}, ValueType: common.MetadataTypeList},
		{Key: "zeros", Value: []any{0.0}, ValueType: common.MetadataTypeList},
	}
	kept, deletes := splitBlankMetadataUpdates(updates)
	if len(deletes) != 0 {
		t.Fatalf("deletes = %#v, want none", deletes)
	}
	if !reflect.DeepEqual(kept, updates) {
		t.Fatalf("kept = %#v, want the updates unchanged", kept)
	}
}

func TestClearedFieldIsNotATypeError(t *testing.T) {
	// The split runs before the type checks, so clearing a declared number field
	// never reaches validateMetadataUpdates and never fails there.
	updates := []MetadataUpdate{
		{Key: "year", Value: "", ValueType: common.MetadataTypeNumber},
		{Key: "published", Value: []any{}, ValueType: common.MetadataTypeTime},
	}
	kept, deletes := splitBlankMetadataUpdates(updates)
	if len(kept) != 0 || len(deletes) != 2 {
		t.Fatalf("kept=%#v deletes=%#v, want both cleared", kept, deletes)
	}
	if _, err := validateMetadataUpdates(kept, map[string]string{
		"year":      common.MetadataTypeNumber,
		"published": common.MetadataTypeTime,
	}); err != nil {
		t.Fatalf("clearing a declared field must not be a type error: %v", err)
	}
}

func TestAggregateMetadataUndeclaredMixedFieldReportsTheWriteType(t *testing.T) {
	// The edit dialog seeds its type from the summary, and the write path
	// resolves a field with any list value as a list. The summary therefore has
	// to say list even when scalar values outnumber the list ones - otherwise
	// the dialog offers string, and every save of that field is refused.
	records := []map[string]interface{}{
		{"meta_fields": map[string]interface{}{"character": []any{"关羽、孙权"}}},
		{"meta_fields": map[string]interface{}{"character": "张辽"}},
		{"meta_fields": map[string]interface{}{"character": "赵云"}},
	}

	summary := aggregateMetadataWithTypes(records, nil)
	character := summary["character"].(map[string]interface{})
	writeType := service.MetadataFieldTypesFromRecords(records)["character"].Type
	if character["type"] != writeType {
		t.Fatalf("summary type = %v, want the write contract's %q", character["type"], writeType)
	}
	if character["type"] != common.MetadataTypeList {
		t.Fatalf("summary type = %v, want list", character["type"])
	}
	// The scalar values stay listed; only the type follows the write rule.
	values := character["values"].([][2]interface{})
	if len(values) != 3 {
		t.Fatalf("values = %v, want the three stored values", values)
	}
}

func TestUpdateDatasetDocumentDropsAClearedField(t *testing.T) {
	// The document API replaces the whole meta_fields map, and a cleared field
	// arrives as "". Clearing means the field has no value, so the key must be
	// gone rather than stored as "": a stored blank would pin a text mapping on
	// a number or time field and could never be told apart from a real value.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc.txt", 0, 0)

	engine := newMetadataDocEngine(
		map[string]map[string]any{"doc-1": {"author": "alice", "year": 2024.0}},
		map[string]string{"doc-1": "kb-1"},
	)
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	// Both fields already have a recorded type: clearing them must take the rows
	// with them, or the next add of the same key would be held to a contract no
	// document holds any more.
	if err := svc.registerMetadataFieldTypes(context.Background(), "kb-1", "tenant-1",
		map[string]string{"author": "string", "year": "number"}); err != nil {
		t.Fatalf("register field types: %v", err)
	}

	_, code, err := svc.UpdateDatasetDocument(documentTestContext(t.Context()), "kb-1", "doc-1",
		&UpdateDatasetDocumentRequest{MetaFields: map[string]any{"author": "", "year": []any{}}},
		map[string]bool{"meta_fields": true})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("clearing a field failed: code=%v err=%v", code, err)
	}
	if got, ok := engine.records["doc-1"]["author"]; ok {
		t.Fatalf("author = %#v, want the key dropped", got)
	}
	if got, ok := engine.records["doc-1"]["year"]; ok {
		t.Fatalf("year = %#v, want the key dropped", got)
	}
	types, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(context.Background(), dao.DB, "kb-1", nil)
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if _, ok := types["author"]; ok {
		t.Fatalf("types = %#v, want author dropped with its last value", types)
	}
	if _, ok := types["year"]; ok {
		t.Fatalf("types = %#v, want year dropped with its last value", types)
	}
}

func TestCoerceSyncedDocumentMetadataHoldsDeclaredTypes(t *testing.T) {
	// A connector cannot be asked to match the dataset's field types, so its
	// values are brought to them here: a scalar sent to a list field is wrapped, a
	// numeric string becomes a number, and a value the type cannot hold is dropped
	// instead of failing the sync.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKBWithDeclaredMetadata(t, "kb-1", "tenant-1",
		map[string]any{"key": "tags", "type": "list"},
		map[string]any{"key": "year", "type": "number"},
		map[string]any{"key": "score", "type": "number"},
	)
	svc := testDocumentService(t)

	got := svc.coerceSyncedDocumentMetadata(context.Background(), "kb-1", map[string]any{
		"tags":       "alpha",
		"year":       "2024",
		"score":      "not a number",
		"undeclared": "kept",
		"empty":      "",
	})
	if want := []any{"alpha"}; !reflect.DeepEqual(got["tags"], want) {
		t.Fatalf("tags = %#v, want %#v", got["tags"], want)
	}
	if year, ok := got["year"].(int64); !ok || year != 2024 {
		t.Fatalf("year = %#v, want the number 2024", got["year"])
	}
	if value, ok := got["score"]; ok {
		t.Fatalf("score = %#v, want it dropped: a number field cannot hold it", value)
	}
	if got["undeclared"] != "kept" {
		t.Fatalf("undeclared = %#v, want it kept as sent", got["undeclared"])
	}
	if value, ok := got["empty"]; ok {
		t.Fatalf("empty = %#v, want it dropped as blank", value)
	}
}

func TestClearedMetadataKeys(t *testing.T) {
	before := map[string]any{"author": "alice", "year": 2024.0, "tags": []any{"a"}}
	after := map[string]any{"author": "alice"}
	want := []string{"tags", "year"}
	if got := clearedMetadataKeys(before, after); !reflect.DeepEqual(got, want) {
		t.Fatalf("clearedMetadataKeys = %#v, want %#v", got, want)
	}
	if got := clearedMetadataKeys(nil, after); len(got) != 0 {
		t.Fatalf("clearedMetadataKeys(nil, ...) = %#v, want none", got)
	}
	if got := clearedMetadataKeys(before, before); len(got) != 0 {
		t.Fatalf("clearedMetadataKeys(unchanged) = %#v, want none", got)
	}
}

func TestRegisterMetadataFieldTypesRefusesALostFirstWriteRace(t *testing.T) {
	// The registry keeps the first row, so the writer that lost must be refused
	// instead of writing the shape it guessed.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())

	if err := svc.registerMetadataFieldTypes(ctx, "kb-1", "tenant-1",
		map[string]string{"character": "number"}); err != nil {
		t.Fatalf("first register: %v", err)
	}
	err := svc.registerMetadataFieldTypes(ctx, "kb-1", "tenant-1",
		map[string]string{"character": "string"})
	if !errors.Is(err, ErrMetadataFieldTypeConflict) {
		t.Fatalf("second register err = %v, want ErrMetadataFieldTypeConflict", err)
	}
}

func TestUndeclaredFieldTypeComesFromStoredValues(t *testing.T) {
	// character is not declared in the dataset's metadata config, so its type comes
	// from what is already stored: a string value makes it a string field, and that
	// inferred type is the write contract a later number write is refused by.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 2, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)
	insertNamedTestDoc(t, "doc-2", "kb-1", "doc2.txt", 0, 0)

	engine := newMetadataDocEngine(map[string]map[string]interface{}{
		"doc-1": {"character": "司马懿"},
	}, map[string]string{"doc-1": "kb-1", "doc-2": "kb-1"})

	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	ctx := documentTestContext(t.Context())

	types, tenantID, err := svc.resolveMetadataFieldTypes(ctx, "kb-1", []string{"character"})
	if err != nil {
		t.Fatalf("resolveMetadataFieldTypes: %v", err)
	}
	if tenantID != "tenant-1" {
		t.Fatalf("tenantID = %q, want the dataset's tenant", tenantID)
	}
	if types["character"] != common.MetadataTypeString {
		t.Fatalf("types = %#v, want character=string inferred from the stored value", types)
	}

	// The inferred type is recorded, so the next write reads a row instead of
	// scanning the metadata index again.
	registered, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(ctx, dao.DB, "kb-1", []string{"character"})
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if registered["character"] != common.MetadataTypeString {
		t.Fatalf("registered = %#v, want character=string recorded from the stored value", registered)
	}

	_, code, err := svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{
		DocumentIDs: []string{"doc-2"},
	}, []MetadataUpdate{{
		Key:       "character",
		Value:     42.0,
		ValueType: common.MetadataTypeNumber,
	}}, nil)
	if err == nil || code == common.CodeSuccess {
		t.Fatalf("a number written to a stored string field must be refused, got code=%v doc-2=%#v",
			code, engine.records["doc-2"])
	}
	if !strings.Contains(err.Error(), "string in this dataset") {
		t.Fatalf("error = %v, want it to name the field's stored type", err)
	}
}

func TestMetadataFieldTypeOutlivesTheValuesItDescribes(t *testing.T) {
	// A hand-added key's type is a contract, not a property of the current
	// values: clearing one document's value must not make the field untyped
	// while another document still holds it, or the next write could declare it
	// as something else - silently, because a write whose type cannot be
	// resolved skips validation.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 2, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)
	insertNamedTestDoc(t, "doc-2", "kb-1", "doc2.txt", 0, 0)

	engine := newMetadataDocEngine(
		map[string]map[string]interface{}{},
		map[string]string{"doc-1": "kb-1", "doc-2": "kb-1"},
	)
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	ctx := documentTestContext(t.Context())

	// The first write of a key the dataset has no type for declares it.
	_, code, err := svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{
		DocumentIDs: []string{"doc-1"},
	}, []MetadataUpdate{{Key: "character", Value: "司马懿", ValueType: common.MetadataTypeString}}, nil)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("first write failed: code=%v err=%v", code, err)
	}
	registered, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(ctx, dao.DB, "kb-1", []string{"character"})
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if registered["character"] != common.MetadataTypeString {
		t.Fatalf("registered = %#v, want character=string", registered)
	}

	// A second document takes the same field under the same contract.
	_, code, err = svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{
		DocumentIDs: []string{"doc-2"},
	}, []MetadataUpdate{{Key: "character", Value: "司马昭", ValueType: common.MetadataTypeString}}, nil)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("second write failed: code=%v err=%v", code, err)
	}

	// Clearing deletes one document's value, not the type: doc-2 still holds the
	// field, so the contract stays.
	_, code, err = svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{
		DocumentIDs: []string{"doc-1"},
	}, nil, []MetadataDelete{{Key: "character"}})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("clear failed: code=%v err=%v", code, err)
	}
	if meta, ok := engine.records["doc-1"]; ok {
		if _, present := meta["character"]; present {
			t.Fatalf("doc-1 character = %#v, want the key gone", meta["character"])
		}
	}
	registered, err = dao.NewDatasetMetadataFieldDAO().GetTypesByKB(ctx, dao.DB, "kb-1", []string{"character"})
	if err != nil {
		t.Fatalf("GetTypesByKB after clear: %v", err)
	}
	if registered["character"] != common.MetadataTypeString {
		t.Fatalf("registered = %#v, want character=string kept while doc-2 holds it", registered)
	}

	// The recorded type answers where doc-1's values no longer can: a number is
	// refused.
	_, code, err = svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{
		DocumentIDs: []string{"doc-2"},
	}, []MetadataUpdate{{Key: "character", Value: 42.0, ValueType: common.MetadataTypeNumber}}, nil)
	if err == nil || code == common.CodeSuccess {
		t.Fatalf("a number written to a string field must be refused, got code=%v", code)
	}
	if !strings.Contains(err.Error(), "is string in this dataset") {
		t.Fatalf("error = %v, want it to name the recorded type", err)
	}
}

func TestResolveMetadataFieldTypesWithoutDependenciesResolvesNothing(t *testing.T) {
	// A service without a dataset DAO or a metadata store has no types to
	// resolve; it must answer an empty set rather than panic.
	svc := &DocumentService{}
	types, tenantID, err := svc.resolveMetadataFieldTypes(t.Context(), "kb-1", []string{"author"})
	if err != nil {
		t.Fatalf("resolveMetadataFieldTypes: %v", err)
	}
	if len(types) != 0 {
		t.Fatalf("types = %#v, want none without a config or store", types)
	}
	if tenantID != "" {
		t.Fatalf("tenantID = %q, want none without a dataset row", tenantID)
	}
}

func TestRegisterMetadataFieldTypesRefusesLostRace(t *testing.T) {
	// Two writers can declare the same new key at once. The unique index keeps
	// the first row and the second insert is silently ignored, so the loser must
	// read the surviving type back and be refused instead of writing another
	// shape into the dataset.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 2, 0, 0)

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	if err := svc.registerMetadataFieldTypes(ctx, "kb-1", "tenant-1", map[string]string{"author": common.MetadataTypeString}); err != nil {
		t.Fatalf("registerMetadataFieldTypes (first writer): %v", err)
	}

	err := svc.registerMetadataFieldTypes(ctx, "kb-1", "tenant-1", map[string]string{"author": common.MetadataTypeNumber})
	if err == nil {
		t.Fatal("a second writer must be refused when its type did not win")
	}
	if !strings.Contains(err.Error(), "is string in this dataset") {
		t.Fatalf("error = %v, want it to name the surviving type", err)
	}

	// The winner's row is untouched.
	registered, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(ctx, dao.DB, "kb-1", []string{"author"})
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if registered["author"] != common.MetadataTypeString {
		t.Fatalf("registered = %#v, want author=string kept", registered)
	}
}

func TestRecordMetadataFieldTypesCoversDeclaredAndUndeclaredFields(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKBWithDeclaredMetadata(t, "kb-1", "tenant-1",
		map[string]interface{}{"key": "author", "type": common.MetadataTypeString},
		map[string]interface{}{"key": "year", "type": common.MetadataTypeNumber},
		map[string]interface{}{"key": "tags", "type": common.MetadataTypeList})

	svc := testDocumentService(t)
	ctx := documentTestContext(t.Context())
	if err := svc.RecordMetadataFieldTypes(ctx, "kb-1", "tenant-1", map[string]any{
		"author": "Alice",
		"year":   "2024", // a string value for a declared number field
		"note":   "hand added",
	}); err != nil {
		t.Fatalf("RecordMetadataFieldTypes: %v", err)
	}

	registered, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(ctx, dao.DB, "kb-1",
		[]string{"author", "year", "note", "tags"})
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if registered["author"] != common.MetadataTypeString {
		t.Fatalf("author = %q, want the declared string", registered["author"])
	}
	// The declaration wins over the shape of the value.
	if registered["year"] != common.MetadataTypeNumber {
		t.Fatalf("year = %q, want the declared number", registered["year"])
	}
	if registered["note"] != common.MetadataTypeString {
		t.Fatalf("note = %q, want the value's string", registered["note"])
	}
	// A declared field this write did not produce stays out of the registry.
	if _, ok := registered["tags"]; ok {
		t.Fatalf("tags = %q, want no row for a declared field with no value", registered["tags"])
	}
}

// insertTestKBWithDeclaredMetadata inserts a dataset whose parser config declares
// the given metadata fields, so the registry tests can tell a declared key from a
// hand-added one.
func insertTestKBWithDeclaredMetadata(t *testing.T, id, tenantID string, fields ...map[string]any) {
	t.Helper()
	ensureTestTenantOwner(t, "user-1", tenantID)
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
		ParserConfig: entity.JSONMap{"metadata": map[string]any{"metadata": raw}},
	}
	if err := dao.DB.Create(kb).Error; err != nil {
		t.Fatalf("insert test kb: %v", err)
	}
}

func TestBatchUpdateDocumentMetadatasAuthorizesTheDatasetBeforeRecordingTypes(t *testing.T) {
	// The registry row belongs to the dataset, not to a document. A batch that
	// names no document writes no values but would still record that row, so the
	// per-document check - which has nothing to look up in that case - cannot be
	// what guards it: the dataset itself is authorized first.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0) // owned by user-1
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)

	engine := newMetadataDocEngine(
		map[string]map[string]interface{}{},
		map[string]string{"doc-1": "kb-1"},
	)
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	stranger := documentTestActorContext(t.Context(), "user-2", "tenant-1")
	_, code, err := svc.BatchUpdateDocumentMetadatas(stranger, "kb-1", nil,
		[]MetadataUpdate{{Key: "x", Value: "1", ValueType: common.MetadataTypeNumber}}, nil)
	if err == nil || code == common.CodeSuccess {
		t.Fatalf("an unauthorized batch must be refused, got code=%v err=%v", code, err)
	}
	registered, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(context.Background(), dao.DB, "kb-1", []string{"x"})
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if _, ok := registered["x"]; ok {
		t.Fatalf("registered = %#v, want no row written by a refused request", registered)
	}
}

func TestBatchUpdateDocumentMetadatasRecordsNoFieldTypeWithoutATargetDocument(t *testing.T) {
	// A batch that targets nothing writes nothing, and the type it would have
	// declared is a write too: the row stays for when a document actually holds
	// the field.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)

	engine := newMetadataDocEngine(
		map[string]map[string]interface{}{"doc-1": {"keep": "x"}},
		map[string]string{"doc-1": "kb-1"},
	)
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	ctx := documentTestContext(t.Context())
	result, code, err := svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", nil,
		[]MetadataUpdate{{Key: "brand", Value: "acme", ValueType: common.MetadataTypeString}}, nil)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("batch: result=%#v code=%v err=%v", result, code, err)
	}
	if result.Updated != 0 || result.MatchedDocs != 0 {
		t.Fatalf("result = %#v, want nothing matched", result)
	}
	registered, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(ctx, dao.DB, "kb-1", []string{"brand"})
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if _, ok := registered["brand"]; ok {
		t.Fatalf("registered = %#v, want no type row for a batch that wrote no value", registered)
	}
}

func TestBatchUpdateDocumentMetadatasRefusesAValueItsOwnDeclarationCannotHold(t *testing.T) {
	// The first write of a key fixes its type for the dataset. A value the
	// declared type cannot hold must be refused before the declaration lands:
	// otherwise the field is registered as a number and stores text, which every
	// later reader treats as a number.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)

	engine := newMetadataDocEngine(
		map[string]map[string]interface{}{},
		map[string]string{"doc-1": "kb-1"},
	)
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	ctx := documentTestContext(t.Context())
	_, code, err := svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{
		DocumentIDs: []string{"doc-1"},
	}, []MetadataUpdate{{
		Key:       "year",
		Value:     "many",
		ValueType: common.MetadataTypeNumber,
	}}, nil)
	if err == nil || code != common.CodeDataError {
		t.Fatalf("a text value in a number field must be refused as data, got code=%v err=%v", code, err)
	}
	if !strings.Contains(err.Error(), `"year"`) {
		t.Fatalf("error = %v, want it to name the field", err)
	}
	registered, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(ctx, dao.DB, "kb-1", []string{"year"})
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if _, ok := registered["year"]; ok {
		t.Fatalf("registered = %#v, want the refused write to declare nothing", registered)
	}
	if meta := engine.records["doc-1"]; len(meta) != 0 {
		t.Fatalf("doc-1 metadata = %#v, want the refused write to store nothing", meta)
	}
}

func TestBatchUpdateDocumentMetadatasRefusesANonFiniteNumber(t *testing.T) {
	// "NaN" and "Inf" parse as numbers, but no JSON store can render them: on
	// Elasticsearch the write fails and on Infinity the encoder empties the
	// column, so the value is refused as data before it is recorded or stored.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)

	engine := newMetadataDocEngine(
		map[string]map[string]interface{}{},
		map[string]string{"doc-1": "kb-1"},
	)
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	ctx := documentTestContext(t.Context())
	for _, value := range []any{"NaN", "Inf", "-Inf"} {
		_, code, err := svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{
			DocumentIDs: []string{"doc-1"},
		}, []MetadataUpdate{{
			Key:       "score",
			Value:     value,
			ValueType: common.MetadataTypeNumber,
		}}, nil)
		if err == nil || code != common.CodeDataError {
			t.Fatalf("%v in a number field must be refused as data, got code=%v err=%v", value, code, err)
		}
		if !strings.Contains(err.Error(), `"score"`) {
			t.Fatalf("error = %v, want it to name the field", err)
		}
	}
	registered, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(ctx, dao.DB, "kb-1", []string{"score"})
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if _, ok := registered["score"]; ok {
		t.Fatalf("registered = %#v, want the refused writes to declare nothing", registered)
	}
	if meta := engine.records["doc-1"]; len(meta) != 0 {
		t.Fatalf("doc-1 metadata = %#v, want the refused writes to store nothing", meta)
	}
}

func TestBatchUpdateDocumentMetadatasCoercesTheValueItDeclares(t *testing.T) {
	// A first write that names its type and sends a value the type can hold is
	// stored in that type's shape, not as the string the client typed.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)

	engine := newMetadataDocEngine(
		map[string]map[string]interface{}{},
		map[string]string{"doc-1": "kb-1"},
	)
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	ctx := documentTestContext(t.Context())
	_, code, err := svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{
		DocumentIDs: []string{"doc-1"},
	}, []MetadataUpdate{{
		Key:       "year",
		Value:     "2024",
		ValueType: common.MetadataTypeNumber,
	}}, nil)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("batch: code=%v err=%v", code, err)
	}
	if got := engine.records["doc-1"]["year"]; got != int64(2024) {
		t.Fatalf("year = %#v, want int64(2024)", got)
	}
	registered, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(ctx, dao.DB, "kb-1", []string{"year"})
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if registered["year"] != common.MetadataTypeNumber {
		t.Fatalf("registered = %#v, want year=number", registered)
	}
}

func TestResolveMetadataFieldTypesDoesNotBackfillFromATruncatedRead(t *testing.T) {
	// A read that hit the limit is a slice of the dataset: the sample's majority
	// is not the dataset's contract, and a row recorded from it refuses every
	// later write of the other shape. The presence check refuses to drop a row on
	// that evidence; this refuses to create one.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)

	records := make(map[string]map[string]interface{}, metadataFieldPresenceLimit)
	docKBs := make(map[string]string, metadataFieldPresenceLimit)
	for i := 0; i < metadataFieldPresenceLimit; i++ {
		id := fmt.Sprintf("legacy-%05d", i)
		records[id] = map[string]interface{}{"legacy": "2024-01-01"}
		docKBs[id] = "kb-1"
	}
	engine := newMetadataDocEngine(records, docKBs)
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	ctx := documentTestContext(t.Context())
	types, _, err := svc.resolveMetadataFieldTypes(ctx, "kb-1", []string{"legacy"})
	if err != nil {
		t.Fatalf("resolveMetadataFieldTypes: %v", err)
	}
	if _, ok := types["legacy"]; ok {
		t.Fatalf("types = %#v, want no type inferred from a truncated read", types)
	}
	registered, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(ctx, dao.DB, "kb-1", []string{"legacy"})
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if _, ok := registered["legacy"]; ok {
		t.Fatalf("registered = %#v, want no row recorded from a truncated read", registered)
	}
}

func TestBatchUpdateDocumentMetadatasRejectsAnObjectValue(t *testing.T) {
	// An object has no metadata type: it would be stored as-is with nothing to
	// validate it against, and no later write could be held to it.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)

	engine := newMetadataDocEngine(
		map[string]map[string]interface{}{},
		map[string]string{"doc-1": "kb-1"},
	)
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	ctx := documentTestContext(t.Context())
	_, code, err := svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{
		DocumentIDs: []string{"doc-1"},
	}, []MetadataUpdate{{
		Key:   "author",
		Value: map[string]any{"name": "alice"},
	}}, nil)
	if err == nil || code != common.CodeDataError {
		t.Fatalf("an object value must be refused as data, got code=%v err=%v", code, err)
	}
	if meta := engine.records["doc-1"]; len(meta) != 0 {
		t.Fatalf("doc-1 metadata = %#v, want the refused write to store nothing", meta)
	}
	registered, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(ctx, dao.DB, "kb-1", []string{"author"})
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if _, ok := registered["author"]; ok {
		t.Fatalf("registered = %#v, want no type for an object value", registered)
	}
}

func TestUpdateDatasetDocumentRejectsAnObjectMetaValue(t *testing.T) {
	// The whole-document save is guarded by validateMetaFields before the replace,
	// so an object never reaches the store and the values already there stay as
	// they were. Pinned end to end: the refusal has to survive the type coercion
	// that runs later on the same map.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc.txt", 0, 0)

	engine := newMetadataDocEngine(
		map[string]map[string]interface{}{"doc-1": {"author": "alice"}},
		map[string]string{"doc-1": "kb-1"},
	)
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	ctx := documentTestContext(t.Context())
	_, code, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1", &UpdateDatasetDocumentRequest{
		MetaFields: map[string]any{
			"author":  "bob",
			"details": map[string]any{"a": 1},
		},
	}, map[string]bool{"meta_fields": true})
	if err == nil || code != common.CodeDataError {
		t.Fatalf("an object value must be refused as data, got code=%v err=%v", code, err)
	}
	if got := engine.records["doc-1"]["author"]; got != "alice" {
		t.Fatalf("author = %#v, want the stored value untouched by a refused save", got)
	}
	if _, ok := engine.records["doc-1"]["details"]; ok {
		t.Fatal("details should not be stored")
	}
}

func TestCoerceSyncedDocumentMetadataDropsObjects(t *testing.T) {
	// A connector cannot be asked to change its shape, so an object is dropped
	// like any other value no field type can hold.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	svc := testDocumentService(t)

	got := svc.coerceSyncedDocumentMetadata(context.Background(), "kb-1", map[string]any{
		"object": map[string]any{"a": 1},
		"nested": []any{[]any{"a"}},
		"kept":   "value",
	})
	if value, ok := got["object"]; ok {
		t.Fatalf("object = %#v, want it dropped", value)
	}
	if value, ok := got["nested"]; ok {
		t.Fatalf("nested = %#v, want it dropped", value)
	}
	if got["kept"] != "value" {
		t.Fatalf("kept = %#v, want it kept", got["kept"])
	}
}

func TestValidateMetaFieldsAcceptsTheShapesTheStoreHolds(t *testing.T) {
	// One shape rule for both metadata write paths: a scalar or a list of
	// scalars. The boolean an incremental update already took is accepted here
	// too, and the refusal keeps the wording this check has always answered with.
	accepted := map[string]any{
		"text":   "alice",
		"year":   float64(2024),
		"count":  3,
		"active": true,
		"tags":   []any{"a", 1, true},
	}
	if err := validateMetaFields(accepted); err != nil {
		t.Fatalf("validateMetaFields(%#v) = %v, want nil", accepted, err)
	}

	refused := map[string]map[string]any{
		"object":       {"details": map[string]any{"a": 1}},
		"nested list":  {"tags": []any{[]any{"a"}}},
		"mixed list":   {"tags": []any{"a", map[string]any{}}},
		"null in list": {"tags": []any{nil}},
	}
	for name, meta := range refused {
		err := validateMetaFields(meta)
		if err == nil {
			t.Fatalf("%s: validateMetaFields(%#v) = nil, want a refusal", name, meta)
		}
		if !strings.Contains(err.Error(), "Field: <meta_fields>") {
			t.Fatalf("%s: err = %v, want the field wording kept", name, err)
		}
	}
	if err := validateMetaFields(map[string]any{"tags": []any{[]any{"a"}}}); !strings.Contains(err.Error(), "not supported in list") {
		t.Fatalf("err = %v, want the list wording", err)
	}
}

func TestUpdateDatasetDocumentNormalizesAnInferredType(t *testing.T) {
	// A key no source knows is typed by its value, and the value is brought to
	// that type: a boolean belongs to the string family, so it is stored as the
	// string the incremental path writes rather than as the shape this request
	// happened to send.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc.txt", 0, 0)

	engine := newMetadataDocEngine(
		map[string]map[string]interface{}{},
		map[string]string{"doc-1": "kb-1"},
	)
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	ctx := documentTestContext(t.Context())
	_, code, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1", &UpdateDatasetDocumentRequest{
		MetaFields: map[string]any{"active": true},
	}, map[string]bool{"meta_fields": true})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("update: code=%v err=%v", code, err)
	}
	if got := engine.records["doc-1"]["active"]; got != "true" {
		t.Fatalf("active = %#v, want the string \"true\"", got)
	}
	registered, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(ctx, dao.DB, "kb-1", []string{"active"})
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if registered["active"] != common.MetadataTypeString {
		t.Fatalf("registered = %#v, want active=string", registered)
	}
}

func TestMetadataUpdateFieldTypesKeepsDateLikeTextAsString(t *testing.T) {
	// An undeclared key is typed by the shape its first write sends. A text that
	// merely looks like a timestamp must not record a time contract: the next value
	// of that key is text, and a recorded type is refused for good.
	types := metadataUpdateFieldTypes([]MetadataUpdate{{Key: "note", Value: "2024-01-01"}}, nil)
	if types["note"] != common.MetadataTypeString {
		t.Fatalf("inferred type = %q, want %q", types["note"], common.MetadataTypeString)
	}

	// A declared field keeps its declaration: the dataset types it, not the value.
	declared := metadataUpdateFieldTypes(
		[]MetadataUpdate{{Key: "published", Value: "2024-01-01"}},
		map[string]string{"published": common.MetadataTypeTime},
	)
	if declared["published"] != common.MetadataTypeTime {
		t.Fatalf("declared type = %q, want %q", declared["published"], common.MetadataTypeTime)
	}

	// A caller that names a type declares it even when the value looks like
	// something else.
	named := metadataUpdateFieldTypes(
		[]MetadataUpdate{{Key: "at", Value: "2024-01-01", ValueType: "time"}},
		nil,
	)
	if named["at"] != common.MetadataTypeTime {
		t.Fatalf("explicit type = %q, want %q", named["at"], common.MetadataTypeTime)
	}
}

func TestValidateMetadataUpdatesStatesTheTypeMismatch(t *testing.T) {
	// The answer states the contract and nothing else: the field, the type it has,
	// and what was refused.
	_, err := validateMetadataUpdates(
		[]MetadataUpdate{{Key: "character", Value: "关羽", ValueType: "string"}},
		map[string]string{"character": common.MetadataTypeList},
	)
	if err == nil {
		t.Fatal("a string value for a list field must be refused")
	}
	want := `metadata field "character" is list in this dataset, a string value cannot be written to it.`
	if err.Error() != want {
		t.Fatalf("error = %q, want %q", err, want)
	}
}
