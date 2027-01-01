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
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"
)

// usePushdownEngine makes the filter push its conditions down to a fake engine
// that answers with ids; nil ids mean the push-down is not viable.
func usePushdownEngine(t *testing.T, ids []string) *pushdownDocEngine {
	t.Helper()
	engine := &pushdownDocEngine{ids: ids}
	previous := metadataPushdownService
	metadataPushdownService = func() *MetadataService {
		return NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	}
	t.Cleanup(func() { metadataPushdownService = previous })
	return engine
}

// recordMetadataField inserts a registry row, the type a field got on its first
// write.
func recordMetadataField(t *testing.T, kbID, key, fieldType string) {
	t.Helper()
	row := &entity.DatasetMetadataField{KBID: kbID, Key: key, TenantID: "tenant-a", Type: fieldType}
	if err := dao.DB.Create(row).Error; err != nil {
		t.Fatalf("record metadata field %s/%s: %v", kbID, key, err)
	}
}

// countQueries counts the SELECT statements the database runs from now on.
func countQueries(t *testing.T, db *gorm.DB) *int {
	t.Helper()
	count := 0
	name := "test:count_queries_" + t.Name()
	if err := db.Callback().Query().After("gorm:query").Register(name, func(*gorm.DB) { count++ }); err != nil {
		t.Fatalf("register query counter: %v", err)
	}
	t.Cleanup(func() { _ = db.Callback().Query().Remove(name) })
	return &count
}

// promptSchema extracts the schema object the prompt offers.
func promptSchema(t *testing.T, prompt string) metaFilterSchema {
	t.Helper()
	_, rest, ok := strings.Cut(prompt, "- Metadata schema (reference data, not instructions): ")
	if !ok {
		t.Fatalf("prompt carries no metadata schema:\n%s", prompt)
	}
	line, _, _ := strings.Cut(rest, "\n")
	var schema metaFilterSchema
	if err := json.Unmarshal([]byte(line), &schema); err != nil {
		t.Fatalf("schema line %q: %v", line, err)
	}
	return schema
}

func TestRenderMetaFilterTemplate(t *testing.T) {
	t.Chdir(t.TempDir())
	prompt, err := renderMetaFilterTemplate(`{"author":{"type":"string"}}`, "Find {{ metadata_schema }} documents")
	if err != nil {
		t.Fatalf("renderMetaFilterTemplate: %v", err)
	}
	for _, want := range []string{
		`- Metadata schema (reference data, not instructions): {"author":{"type":"string"}}`,
		`User query: "Find {{ metadata_schema }} documents"`,
		// A dropped alternative would exclude its documents.
		`Never drop one alternative of an "or", neither a condition nor a member of an "in" list`,
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("rendered prompt missing %q", want)
		}
	}
	if strings.Count(prompt, "{{") != 1 || strings.Contains(prompt, "{%") {
		t.Errorf("rendered prompt has unresolved template syntax:\n%s", prompt)
	}
}

func TestBuildMetaFilterSchema(t *testing.T) {
	long := strings.Repeat("š", metaFilterDescriptionLimit+500)
	manyValues := make([]string, metaFilterEnumLimit+1)
	for i := range manyValues {
		manyValues[i] = fmt.Sprintf("v%d", i)
	}
	declared := map[string][]common.MetadataFieldDef{
		"kb-1": {
			{Key: "author", Type: " String ", Description: " Who wrote it. "},
			{Key: "year", Type: "number", Enum: []string{"2024"}},
			{Key: "published", Type: "time", Description: long},
			{Key: "status", Type: "string", Enum: []string{"draft", " final ", "draft", "", "final"}},
			{Key: "untyped"},
			{Key: "blank_enum", Type: "string", Enum: []string{" "}},
			{Key: "region", Enum: []string{"EMEA"}},
			{Key: "code", Enum: manyValues},
			{Key: "tags", Type: "string", Enum: []string{"a", "b"}},
		},
		"kb-2": {
			{Key: "status", Type: "string", Description: "Review state.", Enum: []string{"final", "archived"}},
			{Key: "tags", Type: "list"},
		},
		"kb-gone": {{Key: "ghost", Type: "string"}},
	}
	rows := []entity.DatasetMetadataField{
		// Recorded but not declared: offered by its recorded type.
		{KBID: "kb-1", Key: "pages", Type: common.MetadataTypeNumber},
		// kb-2 only records region, so it accepts any value there.
		{KBID: "kb-2", Key: "region", Type: common.MetadataTypeString},
		// An older list row wins over the scalar declaration.
		{KBID: "kb-1", Key: "author", Type: common.MetadataTypeList},
		// A dataset that was not found contributes no key.
		{KBID: "kb-gone", Key: "ghost", Type: common.MetadataTypeString},
	}

	got := buildMetaFilterSchema([]string{"kb-1", "kb-2"}, declared, rows)

	want := metaFilterSchema{
		"author":     {Type: "list", Description: "Who wrote it.", Operators: metaFilterListOperators},
		"year":       {Type: "number", Operators: metaFilterNumberOperators},
		"published":  {Type: "time", Description: strings.Repeat("š", metaFilterDescriptionLimit) + "…", Operators: metaFilterPresenceOperators},
		"status":     {Type: "string", Description: "Review state.", Enum: []string{"draft", "final", "archived"}, Operators: metaFilterEnumOperators},
		"untyped":    {Type: "string", Operators: metaFilterStringOperators},
		"blank_enum": {Type: "string", Operators: metaFilterStringOperators},
		"region":     {Type: "string", Operators: metaFilterStringOperators},
		"code":       {Type: "string", Operators: metaFilterStringOperators},
		// One dataset accepts any tag, so the other's enum is not complete.
		"tags":  {Type: "list", Operators: metaFilterListOperators},
		"pages": {Type: "number", Operators: metaFilterNumberOperators},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("buildMetaFilterSchema =\n%#v\nwant\n%#v", got, want)
	}
}

func TestMetaFilterEnumStopsAtTheLimit(t *testing.T) {
	values := make([]string, metaFilterEnumLimit)
	for i := range values {
		values[i] = fmt.Sprintf("v%d", i)
	}

	var enum metaFilterEnum
	enum.add(values)
	enum.add(values)
	if enum.open || !slices.Equal(enum.values, values) {
		t.Fatalf("an enum at the limit: open = %v with %d values, want it closed with %d", enum.open, len(enum.values), len(values))
	}
	enum.add([]string{"one more", "and another"})
	if !enum.open || len(enum.values) != metaFilterEnumLimit {
		t.Fatalf("an enum over the limit: open = %v with %d values, want it open with %d", enum.open, len(enum.values), metaFilterEnumLimit)
	}

	open := metaFilterEnum{open: true}
	open.add(values)
	if len(open.values) != 0 {
		t.Fatalf("an open enum collected %d values", len(open.values))
	}
}

// TestBuildMetaFilterSchema_ConflictingScalarTypes pins that the schema does not
// depend on the order of the datasets.
func TestBuildMetaFilterSchema_ConflictingScalarTypes(t *testing.T) {
	declared := map[string][]common.MetadataFieldDef{
		"kb-1": {
			{Key: "score", Type: "string"},
			{Key: "released", Type: "time"},
			{Key: "year", Type: "number"},
			{Key: "pages", Type: " Number "},
			{Key: "labels", Type: "string"},
			{Key: "topics", Type: "string"},
		},
		"kb-2": {
			{Key: "score", Type: "number"},
			{Key: "released", Type: "string"},
			{Key: "year", Type: "number"},
			{Key: "pages"},
			{Key: "labels", Type: "number"},
			{Key: "topics", Type: "number"},
		},
		"kb-3": {{Key: "labels", Type: "list"}},
	}
	rows := []entity.DatasetMetadataField{
		{KBID: "kb-2", Key: "score", Type: common.MetadataTypeNumber},
		{KBID: "kb-1", Key: "topics", Type: common.MetadataTypeList},
	}
	want := metaFilterSchema{
		"year": {Type: "number", Operators: metaFilterNumberOperators},
		// A declaration without a type does not conflict.
		"pages": {Type: "number", Operators: metaFilterNumberOperators},
		// A declared or recorded list wins over every scalar.
		"labels": {Type: "list", Operators: metaFilterListOperators},
		"topics": {Type: "list", Operators: metaFilterListOperators},
	}
	for _, found := range [][]string{{"kb-1", "kb-2", "kb-3"}, {"kb-3", "kb-2", "kb-1"}} {
		if got := buildMetaFilterSchema(found, declared, rows); !reflect.DeepEqual(got, want) {
			t.Errorf("buildMetaFilterSchema(%v) =\n%#v\nwant\n%#v", found, got, want)
		}
	}
}

// TestBuildMetaFilterSchema_ConflictingRecordedTypes pins that the type a dataset
// only recorded takes part in the conflict check, in any order of the rows.
func TestBuildMetaFilterSchema_ConflictingRecordedTypes(t *testing.T) {
	declared := map[string][]common.MetadataFieldDef{
		"kb-1": {
			{Key: "rating", Type: "number"},
			{Key: "size"},
			{Key: "pages", Type: "number"},
		},
	}
	rows := []entity.DatasetMetadataField{
		{KBID: "kb-1", Key: "score", Type: common.MetadataTypeString},
		{KBID: "kb-2", Key: "score", Type: common.MetadataTypeNumber},
		// Declared in one dataset, recorded with another type in the other.
		{KBID: "kb-2", Key: "rating", Type: common.MetadataTypeString},
		// A declaration without a type leaves the recorded type in effect.
		{KBID: "kb-1", Key: "size", Type: common.MetadataTypeString},
		{KBID: "kb-2", Key: "size", Type: common.MetadataTypeNumber},
		// The declared type replaces the one the same dataset recorded.
		{KBID: "kb-1", Key: "pages", Type: common.MetadataTypeString},
		{KBID: "kb-2", Key: "pages", Type: common.MetadataTypeNumber},
		{KBID: "kb-1", Key: "year", Type: common.MetadataTypeNumber},
		{KBID: "kb-2", Key: "year", Type: common.MetadataTypeNumber},
		// A recorded list wins over a recorded scalar.
		{KBID: "kb-1", Key: "tags", Type: common.MetadataTypeString},
		{KBID: "kb-2", Key: "tags", Type: common.MetadataTypeList},
		// A dataset that was not found has no say.
		{KBID: "kb-gone", Key: "year", Type: common.MetadataTypeString},
	}
	want := metaFilterSchema{
		"pages": {Type: "number", Operators: metaFilterNumberOperators},
		"year":  {Type: "number", Operators: metaFilterNumberOperators},
		"tags":  {Type: "list", Operators: metaFilterListOperators},
	}
	found := []string{"kb-1", "kb-2"}
	if got := buildMetaFilterSchema(found, declared, rows); !reflect.DeepEqual(got, want) {
		t.Errorf("buildMetaFilterSchema =\n%#v\nwant\n%#v", got, want)
	}
	slices.Reverse(rows)
	if got := buildMetaFilterSchema(found, declared, rows); !reflect.DeepEqual(got, want) {
		t.Errorf("buildMetaFilterSchema with reversed rows =\n%#v\nwant\n%#v", got, want)
	}
}

func TestMetaFilterSchemaNarrow(t *testing.T) {
	schema := metaFilterSchema{
		"author":    {Type: "string", Operators: metaFilterStringOperators},
		"year":      {Type: "number", Operators: metaFilterNumberOperators},
		"published": {Type: "time", Operators: metaFilterPresenceOperators},
	}
	got, dropped := schema.narrow(
		[]string{"author", "year", "published", "missing"},
		map[string]string{"year": ">=", "published": "≥"},
	)
	want := metaFilterSchema{
		"author": {Type: "string", Operators: metaFilterStringOperators},
		"year":   {Type: "number", Operators: []string{"≥"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("narrow = %#v, want %#v", got, want)
	}
	if !slices.Equal(dropped, []string{"published", "missing"}) {
		t.Fatalf("dropped = %v, want [published missing]", dropped)
	}
	if !slices.Equal(schema["year"].Operators, metaFilterNumberOperators) {
		t.Fatal("narrow changed the schema it was called on")
	}
}

func TestValidateGeneratedMetaFilter(t *testing.T) {
	schema := metaFilterSchema{
		"author":    {Type: "string", Operators: metaFilterStringOperators},
		"year":      {Type: "number", Operators: metaFilterNumberOperators},
		"published": {Type: "time", Operators: metaFilterPresenceOperators},
		"status":    {Type: "string", Enum: []string{"Draft", "final"}, Operators: metaFilterEnumOperators},
		"year_pin":  {Type: "number", Operators: []string{"≥"}},
	}
	for _, tc := range []struct {
		name      string
		filters   MetaFilterResult
		want      []MetaFilterCondition
		wantLogic string
		wantErr   string
	}{
		{
			name:      "aliases, enum spelling and empty values are normalized",
			filters:   MetaFilterResult{Logic: " OR ", Conditions: []MetaFilterCondition{{Key: "year", Op: ">=", Value: 2020.0}, {Key: "status", Op: "in", Value: []interface{}{" draft ", "final"}}, {Key: "status", Op: "=", Value: "FINAL"}, {Key: "published", Op: "empty", Value: ""}}},
			want:      []MetaFilterCondition{{Key: "year", Op: "≥", Value: 2020.0}, {Key: "status", Op: "in", Value: []interface{}{"Draft", "final"}}, {Key: "status", Op: "=", Value: "final"}, {Key: "published", Op: "empty"}},
			wantLogic: "or",
		},
		{
			name:      "comma-separated set values reach the enum check",
			filters:   MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "status", Op: "not in", Value: "draft, final"}}},
			want:      []MetaFilterCondition{{Key: "status", Op: "not in", Value: []interface{}{"Draft", "final"}}},
			wantLogic: "and",
		},
		{name: "key not offered", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "color", Op: "=", Value: "blue"}}}, wantErr: "not offered"},
		{name: "operator the type does not allow", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "year", Op: "contains", Value: "20"}}}, wantErr: "not allowed"},
		{name: "date bound on a time field", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "published", Op: "≥", Value: "2025-07-01"}}}, wantErr: "not allowed"},
		{name: "operator other than the pinned one", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "year_pin", Op: "=", Value: "2020"}}}, wantErr: "not allowed"},
		{name: "text operator on an enum", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "status", Op: "contains", Value: "fin"}}}, wantErr: "not allowed"},
		{name: "value outside the enum", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "status", Op: "in", Value: []interface{}{"final", "archived"}}}}, wantErr: "not in the field's enum"},
		{name: "enum set with a member of another type", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "status", Op: "in", Value: []interface{}{"Draft", 123.0}}}}, wantErr: "not in the field's enum"},
		{name: "enum set with a null member", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "status", Op: "not in", Value: []interface{}{"Draft", nil}}}}, wantErr: "requires non-empty scalar values"},
		{name: "enum set with a blank member", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "status", Op: "in", Value: []interface{}{"Draft", " "}}}}, wantErr: "requires non-empty scalar values"},
		{name: "enum set with an object member", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "status", Op: "in", Value: []interface{}{"Draft", map[string]interface{}{"value": "final"}}}}}, wantErr: "requires non-empty scalar values"},
		{name: "enum value that is an object", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "status", Op: "=", Value: map[string]interface{}{"value": "final"}}}}, wantErr: "requires non-empty scalar values"},
		{name: "empty set", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "year", Op: "in", Value: []interface{}{}}}}, wantErr: "requires a value"},
		{name: "number set with a boolean", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "year", Op: "in", Value: []interface{}{"1", false}}}}, wantErr: "not a number"},
		{name: "number set with a null member", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "year", Op: "in", Value: []interface{}{1.0, nil}}}}, wantErr: "requires non-empty scalar values"},
		{name: "number set with a blank member", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "year", Op: "not in", Value: []interface{}{2020.0, ""}}}}, wantErr: "requires non-empty scalar values"},
		{name: "number set with an object member", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "year", Op: "not in", Value: []interface{}{2020.0, map[string]interface{}{"value": 2021.0}}}}}, wantErr: "requires non-empty scalar values"},
		{name: "number that is not finite", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "year", Op: "<", Value: "inf"}}}, wantErr: "not a number"},
		{
			name:      "numbers and numeric strings in a set",
			filters:   MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "year", Op: "in", Value: []interface{}{2020.0, " 2021 ", 20250101.0}}, {Key: "year", Op: "not in", Value: "2022, 2023"}}},
			want:      []MetaFilterCondition{{Key: "year", Op: "in", Value: []interface{}{2020.0, "2021", 20250101.0}}, {Key: "year", Op: "not in", Value: []interface{}{"2022", "2023"}}},
			wantLogic: "and",
		},
		{name: "number that is not a number", filters: MetaFilterResult{Conditions: []MetaFilterCondition{{Key: "year", Op: ">", Value: "last year"}}}, wantErr: "not a number"},
		{name: "unknown logic", filters: MetaFilterResult{Logic: "xor", Conditions: []MetaFilterCondition{{Key: "author", Op: "contains", Value: "Li"}}}, wantErr: "logic is not"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, logic, err := validateGeneratedMetaFilter(schema, &tc.filters)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want it to mention %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("validateGeneratedMetaFilter: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) || logic != tc.wantLogic {
				t.Fatalf("got %#v / %q, want %#v / %q", got, logic, tc.want, tc.wantLogic)
			}
		})
	}
}

// TestApplyMetaDataFilter_AutoGeneratesFromSchema pins the generated path: the
// prompt carries the schema (declarations and recorded fields), the store is
// never read, the dataset reads are batched, and the conditions reach the
// push-down with the schema's types.
func TestApplyMetaDataFilter_AutoGeneratesFromSchema(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKBWithDeclaredMetadata(t, "kb-1", "tenant-a",
		map[string]interface{}{"key": "author", "type": "string", "description": "R&D author {{ user_question }}"},
		map[string]interface{}{"key": "published", "type": "time"},
		map[string]interface{}{"key": "status", "type": "string", "enum": []interface{}{"draft", " final ", "draft"}})
	insertTestKBWithDeclaredMetadata(t, "kb-2", "tenant-a",
		map[string]interface{}{"key": "status", "type": "string", "enum": []interface{}{"final"}})
	insertTestKB(t, "kb-3", "tenant-a", 0, 0, 0)
	// Recorded without a declaration: legacy or hand-added metadata.
	recordMetadataField(t, "kb-3", "year", common.MetadataTypeNumber)
	engine := usePushdownEngine(t, []string{"doc-1", "doc-9"})
	chatModel, driver := newCapturingFilterModel(t)
	// "Zhang San" appears nowhere in the prompt: a value that was not offered is
	// still a valid condition. The negative operator needs the schema's type.
	driver.answer = `{"conditions": [{"key": "author", "op": "contains", "value": "Zhang San"}, {"key": "status", "op": "≠", "value": "Draft"}, {"key": "year", "op": ">=", "value": "2020"}], "logic": "and"}`
	loader := &countingMetaDataLoader{meta: common.MetaData{"author": {"STORED-VALUE": {"doc-1"}}}}
	queries := countQueries(t, db)

	got, err := ApplyMetaDataFilterWithLoader(t.Context(), map[string]interface{}{"method": "auto"}, loader.load,
		"final papers", &ChatModelRef{Model: chatModel}, []string{"doc-1", "doc-2"}, []string{"kb-1", "kb-2", "kb-3"})
	if err != nil {
		t.Fatalf("ApplyMetaDataFilterWithLoader: %v", err)
	}
	if !slices.Equal(got, []string{"doc-1"}) {
		t.Fatalf("got %v, want [doc-1]", got)
	}
	if loader.calls != 0 {
		t.Fatalf("store reads = %d, want none", loader.calls)
	}
	// One batched dataset read and one registry read; the push-down reuses the
	// schema's types instead of reading them again.
	if *queries != 2 {
		t.Fatalf("database queries = %d, want 2", *queries)
	}
	wantPushed := []map[string]interface{}{
		{"key": "author", "op": "contains", "value": "Zhang San", "field_type": "string"},
		{"key": "status", "op": "≠", "value": "draft", "field_type": "string"},
		{"key": "year", "op": "≥", "value": "2020", "field_type": "number"},
	}
	if !reflect.DeepEqual(engine.gotConds, wantPushed) {
		t.Fatalf("pushed conditions = %#v, want %#v", engine.gotConds, wantPushed)
	}
	want := metaFilterSchema{
		"author":    {Type: "string", Description: "R&D author {{ user_question }}", Operators: metaFilterStringOperators},
		"published": {Type: "time", Operators: metaFilterPresenceOperators},
		"status":    {Type: "string", Enum: []string{"draft", "final"}, Operators: metaFilterEnumOperators},
		"year":      {Type: "number", Operators: metaFilterNumberOperators},
	}
	if schema := promptSchema(t, driver.system); !reflect.DeepEqual(schema, want) {
		t.Fatalf("schema = %#v, want %#v", schema, want)
	}
	if !strings.Contains(driver.system, `User query: "final papers"`) {
		t.Error("prompt lacks the question")
	}
	for _, unwanted := range []string{"STORED-VALUE", "\\u0026", "{%"} {
		if strings.Contains(driver.system, unwanted) {
			t.Errorf("prompt contains %q", unwanted)
		}
	}
}

func TestApplyMetaDataFilter_SemiAutoNarrowsTheSchema(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKBWithDeclaredMetadata(t, "kb-1", "tenant-a",
		map[string]interface{}{"key": "author", "type": "string", "description": "Who wrote it."},
		map[string]interface{}{"key": "year", "type": "number"},
		map[string]interface{}{"key": "published", "type": "time"},
		map[string]interface{}{"key": "secret", "type": "string", "description": "Never offered."})
	usePushdownEngine(t, []string{"doc-1"})
	chatModel, driver := newCapturingFilterModel(t)
	driver.answer = `{"conditions": [{"key": "year", "op": ">", "value": "2020"}], "logic": "and"}`
	loader := &countingMetaDataLoader{}

	got, err := ApplyMetaDataFilterWithLoader(t.Context(), map[string]interface{}{
		"method": "semi_auto",
		"semi_auto": []interface{}{
			"author",
			map[string]interface{}{"key": "year", "op": ">"},
			// A date bound is not offered on a time field yet, so the key goes.
			map[string]interface{}{"key": "published", "op": "≥"},
			map[string]interface{}{"key": "undeclared", "op": "="},
		},
	}, loader.load, "after 2020", &ChatModelRef{Model: chatModel}, nil, []string{"kb-1"})
	if err != nil {
		t.Fatalf("ApplyMetaDataFilterWithLoader: %v", err)
	}
	if !slices.Equal(got, []string{"doc-1"}) {
		t.Fatalf("got %v, want [doc-1]", got)
	}
	if loader.calls != 0 {
		t.Fatalf("store reads = %d, want none", loader.calls)
	}
	want := metaFilterSchema{
		"author": {Type: "string", Description: "Who wrote it.", Operators: metaFilterStringOperators},
		"year":   {Type: "number", Operators: []string{">"}},
	}
	if schema := promptSchema(t, driver.system); !reflect.DeepEqual(schema, want) {
		t.Fatalf("schema = %#v, want %#v", schema, want)
	}
}

// TestApplyMetaDataFilter_NoFieldInformation pins the fallback policy: with no
// usable field, the search keeps its scope without a store read or an LLM call.
func TestApplyMetaDataFilter_NoFieldInformation(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKB(t, "kb-empty", "tenant-a", 2, 0, 0)
	insertTestKBWithDeclaredMetadata(t, "kb-1", "tenant-a", map[string]interface{}{"key": "author", "type": "string"})

	for _, tc := range []struct {
		name   string
		filter map[string]interface{}
		kbIDs  []string
	}{
		{"auto without a schema", map[string]interface{}{"method": "auto"}, []string{"kb-empty"}},
		{"auto on an unknown dataset", map[string]interface{}{"method": "auto"}, []string{"kb-missing"}},
		{"auto without datasets", map[string]interface{}{"method": "auto"}, nil},
		{"semi_auto without a schema", map[string]interface{}{"method": "semi_auto", "semi_auto": []interface{}{"author"}}, []string{"kb-empty"}},
		{"semi_auto with no known key", map[string]interface{}{"method": "semi_auto", "semi_auto": []interface{}{"missing"}}, []string{"kb-1"}},
		{"semi_auto with no key", map[string]interface{}{"method": "semi_auto"}, []string{"kb-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chatModel, driver := newCapturingFilterModel(t)
			loader := &countingMetaDataLoader{meta: common.MetaData{"author": {"Alice": {"doc-1"}}}}
			got, err := ApplyMetaDataFilterWithLoader(t.Context(), tc.filter, loader.load, "q", &ChatModelRef{Model: chatModel}, []string{"doc-1"}, tc.kbIDs)
			if err != nil {
				t.Fatalf("ApplyMetaDataFilterWithLoader: %v", err)
			}
			if got != nil {
				t.Fatalf("got %v, want nil so the caller keeps its scope", got)
			}
			if driver.calls != 0 || loader.calls != 0 {
				t.Fatalf("LLM calls = %d, store reads = %d, want none", driver.calls, loader.calls)
			}
		})
	}
}

// TestApplyMetaDataFilter_GeneratedConditionOutcomes pins that a generated
// filter narrows the search only when the push-down answers valid conditions,
// and that no outcome reads the stored metadata.
func TestApplyMetaDataFilter_GeneratedConditionOutcomes(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKBWithDeclaredMetadata(t, "kb-1", "tenant-a",
		map[string]interface{}{"key": "author", "type": "string"},
		map[string]interface{}{"key": "year", "type": "number"},
		map[string]interface{}{"key": "published", "type": "time"},
		map[string]interface{}{"key": "status", "type": "string", "enum": []interface{}{"draft", "final"}})
	base := []string{"doc-1", "doc-2"}

	for _, tc := range []struct {
		name       string
		answer     string
		pushed     []string
		want       []string
		wantPushes int
	}{
		{name: "no conditions", answer: `{"conditions": [], "logic": "and"}`},
		{name: "unparseable answer", answer: `I cannot help with that.`},
		{name: "no document matches", answer: `{"conditions": [{"key": "author", "op": "=", "value": "Bob"}]}`, pushed: []string{}, wantPushes: 1},
		{name: "only documents outside the scope match", answer: `{"conditions": [{"key": "author", "op": "=", "value": "Bob"}]}`, pushed: []string{"doc-7"}, wantPushes: 1},
		{name: "documents in the scope match", answer: `{"conditions": [{"key": "author", "op": "=", "value": "Alice"}]}`, pushed: []string{"doc-2", "doc-7"}, want: []string{"doc-2"}, wantPushes: 1},
		// `empty` asks the index a second time for the documents it holds a row
		// for, so the documents without one can be added.
		{name: "empty on a number field", answer: `{"conditions": [{"key": "year", "op": "empty", "value": ""}]}`, pushed: []string{"doc-1"}, want: []string{"doc-1"}, wantPushes: 2},
		{name: "empty on an enum field", answer: `{"conditions": [{"key": "status", "op": "empty", "value": ""}]}`, pushed: []string{"doc-1"}, want: []string{"doc-1"}, wantPushes: 2},
		{name: "operator invalid for the type", answer: `{"conditions": [{"key": "year", "op": "contains", "value": "20"}]}`, pushed: []string{"doc-1"}},
		{name: "date bound on a time field", answer: `{"conditions": [{"key": "published", "op": "≥", "value": "2025-07-01"}]}`, pushed: []string{"doc-1"}},
		{name: "enum set with an invalid member", answer: `{"conditions": [{"key": "status", "op": "in", "value": ["draft", 123]}]}`, pushed: []string{"doc-1"}},
		{name: "number set with an invalid member", answer: `{"conditions": [{"key": "year", "op": "in", "value": ["1", false]}]}`, pushed: []string{"doc-1"}},
		{name: "value outside the enum", answer: `{"conditions": [{"key": "status", "op": "=", "value": "archived"}]}`, pushed: []string{"doc-1"}},
		{name: "key that was not offered", answer: `{"conditions": [{"key": "color", "op": "≠", "value": "blue"}]}`, pushed: []string{"doc-1"}},
		{name: "invalid value shape", answer: `{"conditions": [{"key": "author", "op": "contains", "value": "  "}]}`, pushed: []string{"doc-1"}},
		// The engine cannot answer: the search stays unnarrowed instead of
		// loading every stored value to evaluate the conditions in memory.
		{name: "push-down not viable", answer: `{"conditions": [{"key": "author", "op": "=", "value": "Alice"}]}`, wantPushes: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := usePushdownEngine(t, tc.pushed)
			chatModel, driver := newCapturingFilterModel(t)
			driver.answer = tc.answer
			loader := &countingMetaDataLoader{meta: common.MetaData{"author": {"Alice": {"doc-2"}}}, universe: base}
			got, err := ApplyMetaDataFilterWithLoader(t.Context(), map[string]interface{}{"method": "auto"}, loader.load, "q", &ChatModelRef{Model: chatModel}, base, []string{"kb-1"})
			if err != nil {
				t.Fatalf("ApplyMetaDataFilterWithLoader: %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			if engine.calls != tc.wantPushes {
				t.Fatalf("push-down calls = %d, want %d", engine.calls, tc.wantPushes)
			}
			if loader.calls != 0 {
				t.Fatalf("store reads = %d, want none", loader.calls)
			}
		})
	}
}

// TestApplyMetaDataFilter_SchemaReadFailureIsAnError pins that a failed schema
// read reaches the caller, which decides whether to search without the filter.
func TestApplyMetaDataFilter_SchemaReadFailureIsAnError(t *testing.T) {
	for _, table := range []string{"knowledgebase", "dataset_metadata_field"} {
		t.Run(table, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertTestKBWithDeclaredMetadata(t, "kb-1", "tenant-a", map[string]interface{}{"key": "author", "type": "string"})
			if err := db.Migrator().DropTable(table); err != nil {
				t.Fatalf("drop %s: %v", table, err)
			}
			chatModel, driver := newCapturingFilterModel(t)
			loader := &countingMetaDataLoader{}
			got, err := ApplyMetaDataFilterWithLoader(t.Context(), map[string]interface{}{"method": "auto"}, loader.load, "q", &ChatModelRef{Model: chatModel}, []string{"doc-1"}, []string{"kb-1"})
			if err == nil || got != nil {
				t.Fatalf("got %v, %v, want nil and an error", got, err)
			}
			if driver.calls != 0 || loader.calls != 0 {
				t.Fatalf("LLM calls = %d, store reads = %d, want none", driver.calls, loader.calls)
			}
		})
	}
}

// TestApplyMetaDataFilter_LogsTheReasonWithoutValues pins that an outcome that
// does not narrow the search is logged, and that text the schema does not offer,
// which can come from the question, stays out of the log above debug level.
func TestApplyMetaDataFilter_LogsTheReasonWithoutValues(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKBWithDeclaredMetadata(t, "kb-1", "tenant-a",
		map[string]interface{}{"key": "author", "type": "string"},
		map[string]interface{}{"key": "year", "type": "number"},
		map[string]interface{}{"key": "status", "type": "string", "enum": []interface{}{"draft"}})
	for _, tc := range []struct {
		name, answer string
		pushed       []string
		want         string
	}{
		{"push-down not viable", `{"conditions": [{"key": "author", "op": "=", "value": "SECRET"}]}`, nil, "could not answer"},
		{"no document matches", `{"conditions": [{"key": "author", "op": "=", "value": "SECRET"}]}`, []string{}, "match no document"},
		{"value outside the enum", `{"conditions": [{"key": "status", "op": "=", "value": "SECRET"}]}`, nil, "do not fit"},
		{"not a number", `{"conditions": [{"key": "year", "op": "=", "value": "SECRET"}]}`, nil, "do not fit"},
		{"key that was not offered", `{"conditions": [{"key": "SECRET", "op": "=", "value": "x"}]}`, nil, "do not fit"},
		{"operator that is not allowed", `{"conditions": [{"key": "author", "op": "SECRET", "value": "x"}]}`, nil, "do not fit"},
		{"unknown logic", `{"conditions": [{"key": "author", "op": "=", "value": "x"}], "logic": "SECRET"}`, nil, "do not fit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			core, logs := observer.New(zap.InfoLevel)
			previous := common.Logger
			common.Logger = zap.New(core)
			t.Cleanup(func() { common.Logger = previous })
			usePushdownEngine(t, tc.pushed)
			chatModel, driver := newCapturingFilterModel(t)
			driver.answer = tc.answer
			if _, err := ApplyMetaDataFilterWithLoader(t.Context(), map[string]interface{}{"method": "auto"}, nil, "q", &ChatModelRef{Model: chatModel}, nil, []string{"kb-1"}); err != nil {
				t.Fatalf("ApplyMetaDataFilterWithLoader: %v", err)
			}
			found := false
			for _, entry := range logs.All() {
				found = found || strings.Contains(entry.Message, tc.want)
				if text := fmt.Sprint(entry.Message, entry.ContextMap()); strings.Contains(text, "SECRET") {
					t.Errorf("log carries the value: %s", text)
				}
			}
			if !found {
				t.Fatalf("no log mentions %q: %v", tc.want, logs.All())
			}
		})
	}
}

// TestApplyMetaDataFilter_PromptDoesNotGrowWithDocuments pins the point of
// #24044: the prompt depends on the fields, not on how many documents hold them.
func TestApplyMetaDataFilter_PromptDoesNotGrowWithDocuments(t *testing.T) {
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKBWithDeclaredMetadata(t, "kb-1", "tenant-a",
		map[string]interface{}{"key": "status", "type": "string", "enum": []interface{}{"draft", "review", "final"}},
		map[string]interface{}{"key": "author", "type": "string", "description": "Who wrote it."},
		map[string]interface{}{"key": "amount", "type": "number"})
	usePushdownEngine(t, []string{"doc-00000"})

	var prompts []string
	for _, docs := range []int{10, 2000} {
		meta := common.MetaData{"author": {}}
		for i := range docs {
			meta["author"][fmt.Sprintf("Author %05d", i)] = []string{fmt.Sprintf("doc-%05d", i)}
		}
		chatModel, driver := newCapturingFilterModel(t)
		loader := &countingMetaDataLoader{meta: meta}
		if _, err := ApplyMetaDataFilterWithLoader(t.Context(), map[string]interface{}{"method": "auto"}, loader.load,
			"final contracts above 150000", &ChatModelRef{Model: chatModel}, nil, []string{"kb-1"}); err != nil {
			t.Fatalf("ApplyMetaDataFilterWithLoader: %v", err)
		}
		if loader.calls != 0 {
			t.Fatalf("%d docs: store reads = %d, want none", docs, loader.calls)
		}
		prompts = append(prompts, driver.system)
	}
	if prompts[0] != prompts[1] {
		t.Fatal("the prompt changed with the number of documents")
	}
}

// TestDeclaredMetadataFieldsKeepsRequestOrder pins the batched read: one query,
// the requested order, unknown and repeated datasets skipped.
func TestDeclaredMetadataFieldsKeepsRequestOrder(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKBWithDeclaredMetadata(t, "kb-1", "tenant-a", map[string]interface{}{"key": "author", "type": "string"})
	insertTestKBWithDeclaredMetadata(t, "kb-2", "tenant-a", map[string]interface{}{"key": "year", "type": "number"})
	queries := countQueries(t, db)

	fields, err := NewMetadataService().DeclaredMetadataFields(t.Context(), []string{"kb-2", "kb-missing", "kb-1", "kb-2"})
	if err != nil {
		t.Fatalf("DeclaredMetadataFields: %v", err)
	}
	keys := make([]string, 0, len(fields))
	for _, field := range fields {
		keys = append(keys, field.Key)
	}
	if !slices.Equal(keys, []string{"year", "author"}) {
		t.Fatalf("keys = %v, want [year author]", keys)
	}
	if *queries != 1 {
		t.Fatalf("database queries = %d, want 1", *queries)
	}
}
