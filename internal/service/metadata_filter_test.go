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
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
)

func applyMetaDataFilterForTest(t *testing.T, ctx context.Context, filter map[string]interface{}, metaData common.MetaData, question string, chatRef *ChatModelRef, baseDocIDs, kbIDs []string) []string {
	t.Helper()
	load := func(context.Context) (common.MetaData, []string, error) { return metaData, nil, nil }
	got, err := ApplyMetaDataFilterWithLoader(ctx, filter, load, question, chatRef, baseDocIDs, kbIDs)
	if err != nil {
		t.Fatalf("ApplyMetaDataFilterWithLoader: %v", err)
	}
	return got
}

func TestRenderMetaFilterTemplate(t *testing.T) {
	t.Chdir(t.TempDir())
	prompt, err := renderMetaFilterTemplate("2026-10-13", `{"author":["Alice"]}`, "Find Alice's documents", "", "")
	if err != nil {
		t.Fatalf("renderMetaFilterTemplate: %v", err)
	}
	for _, want := range []string{"2026-10-13", `{"author":["Alice"]}`, "Find Alice's documents"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("rendered prompt missing %q", want)
		}
	}
	if strings.Contains(prompt, "{{") || strings.Contains(prompt, "{%") {
		t.Error("rendered prompt contains unresolved template syntax")
	}
	if strings.Contains(prompt, "- Operator constraints:") {
		t.Error("rendered prompt contains operator constraints when none were provided")
	}
}

func TestApplyMetaFilter_Equals(t *testing.T) {
	metas := common.MetaData{
		"author": {"Zhang San": {"doc1", "doc2"}, "Li Si": {"doc3"}},
	}
	filters := []MetaFilterCondition{{Key: "author", Value: "Zhang San", Op: "="}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 2 {
		t.Errorf("expected 2 docs, got %d: %v", len(result), result)
	}
}

func TestApplyMetaFilter_NotEquals(t *testing.T) {
	metas := common.MetaData{
		"author": {"Zhang San": {"doc1"}, "Li Si": {"doc2"}},
	}
	filters := []MetaFilterCondition{{Key: "author", Value: "Zhang San", Op: "!="}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected [doc2], got %v", result)
	}
}

func TestApplyMetaFilter_Contains(t *testing.T) {
	metas := common.MetaData{
		"title": {"hello world": {"doc1"}, "goodbye": {"doc2"}},
	}
	filters := []MetaFilterCondition{{Key: "title", Value: "hello", Op: "contains"}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 1 || result[0] != "doc1" {
		t.Errorf("expected [doc1], got %v", result)
	}
}

func TestApplyMetaFilter_NotContains(t *testing.T) {
	metas := common.MetaData{
		"title": {"hello world": {"doc1"}, "goodbye": {"doc2"}},
	}
	filters := []MetaFilterCondition{{Key: "title", Value: "hello", Op: "not contains"}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected [doc2], got %v", result)
	}
}

func TestApplyMetaFilter_In(t *testing.T) {
	metas := common.MetaData{
		"category": {"A": {"doc1"}, "B": {"doc2"}, "C": {"doc3"}},
	}
	filters := []MetaFilterCondition{{Key: "category", Value: "A,B", Op: "in"}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 2 {
		t.Errorf("expected 2 docs, got %d: %v", len(result), result)
	}
}

func TestApplyMetaFilter_NotIn(t *testing.T) {
	metas := common.MetaData{
		"category": {"A": {"doc1"}, "B": {"doc2"}, "C": {"doc3"}},
	}
	filters := []MetaFilterCondition{{Key: "category", Value: "A", Op: "not in"}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 2 {
		t.Errorf("expected 2 docs (B,C), got %d: %v", len(result), result)
	}
}

func TestApplyMetaFilterSetValues(t *testing.T) {
	metas := common.MetaData{
		"category": {"A": {"doc1"}, "B": {"doc2"}, "C": {"doc3"}, "A,B": {"doc4"}},
	}
	tests := []struct {
		name  string
		op    string
		value any
		want  []string
	}{
		{"json_in", "in", []any{"A", "B"}, []string{"doc1", "doc2"}},
		{"json_not_in", "not in", []any{"A", "B"}, []string{"doc3", "doc4"}},
		{"literal_comma", "in", []any{"A,B"}, []string{"doc4"}},
		{"invalid_not_in", "not in", float64(123), nil},
		{"null_not_in", "not in", []any{"A", nil}, nil},
		{"object_not_in", "not in", []any{"A", map[string]any{"value": "B"}}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filters := []MetaFilterCondition{{Key: "category", Value: tt.value, Op: tt.op}}
			if got := asSortedIDs(ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())); !slices.Equal(got, tt.want) {
				t.Errorf("ApplyMetaFilterWithDocUniverse() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestApplyMetaDataFilterManualNotInArray(t *testing.T) {
	metas := common.MetaData{
		"category": {"A": {"doc1"}, "B": {"doc2"}, "C": {"doc3"}},
	}
	var filter map[string]any
	if err := json.Unmarshal([]byte(`{"method":"manual","manual":[{"key":"category","op":"not in","value":["A"]}]}`), &filter); err != nil {
		t.Fatal(err)
	}
	// No dataset IDs means the request uses the in-memory filter.
	got := applyMetaDataFilterForTest(t, t.Context(), filter, metas, "", nil, []string{"doc1", "doc3"}, nil)
	if !slices.Equal(got, []string{"doc3"}) {
		t.Errorf("filter result = %v, want [doc3]", got)
	}
}

func TestApplyMetaFilter_StartWith(t *testing.T) {
	metas := common.MetaData{
		"code": {"ABC-123": {"doc1"}, "XYZ-456": {"doc2"}},
	}
	filters := []MetaFilterCondition{{Key: "code", Value: "abc", Op: "start with"}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 1 || result[0] != "doc1" {
		t.Errorf("expected [doc1], got %v", result)
	}
}

func TestApplyMetaFilter_EndWith(t *testing.T) {
	metas := common.MetaData{
		"code": {"ABC-123": {"doc1"}, "ABC-456": {"doc2"}},
	}
	filters := []MetaFilterCondition{{Key: "code", Value: "123", Op: "end with"}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 1 || result[0] != "doc1" {
		t.Errorf("expected [doc1], got %v", result)
	}
}

func TestApplyMetaFilter_AndLogic(t *testing.T) {
	metas := common.MetaData{
		"author": {"Zhang San": {"doc1", "doc2"}, "Li Si": {"doc3"}},
		"year":   {"2024": {"doc1"}, "2025": {"doc2", "doc3"}},
	}
	filters := []MetaFilterCondition{
		{Key: "author", Value: "Zhang San", Op: "="},
		{Key: "year", Value: "2024", Op: "="},
	}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 1 || result[0] != "doc1" {
		t.Errorf("expected [doc1], got %v", result)
	}
}

func TestApplyMetaFilter_OrLogic(t *testing.T) {
	metas := common.MetaData{
		"author": {"Zhang San": {"doc1"}, "Li Si": {"doc2"}},
	}
	filters := []MetaFilterCondition{
		{Key: "author", Value: "Zhang San", Op: "="},
		{Key: "author", Value: "Li Si", Op: "="},
	}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "or", metas.DocIDs())
	if len(result) != 2 {
		t.Errorf("expected 2 docs, got %d: %v", len(result), result)
	}
}

func TestApplyMetaFilter_EmptyFilters(t *testing.T) {
	result := ApplyMetaFilterWithDocUniverse(nil, nil, "and", nil)
	if len(result) != 0 {
		t.Errorf("expected 0, got %d", len(result))
	}
}

func TestApplyMetaFilter_KeyNotFound(t *testing.T) {
	metas := common.MetaData{"author": {"Zhang San": {"doc1"}}}
	filters := []MetaFilterCondition{{Key: "nonexistent", Value: "x", Op: "="}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 0 {
		t.Errorf("expected 0, got %v", result)
	}
}

func TestApplyMetaFilter_EqualsAlias(t *testing.T) {
	metas := common.MetaData{"author": {"Zhang San": {"doc1"}}}
	filters := []MetaFilterCondition{{Key: "author", Value: "Zhang San", Op: "=="}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 1 {
		t.Errorf("expected 1 doc for ==, got %d: %v", len(result), result)
	}
}

func TestApplyMetaFilter_NotEqualsAlias(t *testing.T) {
	metas := common.MetaData{"author": {"Zhang San": {"doc1"}, "Li Si": {"doc2"}}}
	filters := []MetaFilterCondition{{Key: "author", Value: "Zhang San", Op: "≠"}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected [doc2] for ≠, got %v", result)
	}
}

func TestApplyMetaFilter_MultiValueNegativeOperators(t *testing.T) {
	metas := common.MetaData{"tags": {"a": {"doc1"}, "b": {"doc1"}}}
	tests := []struct {
		condition MetaFilterCondition
		want      []string
	}{
		{MetaFilterCondition{Key: "tags", Value: "a", Op: "≠"}, []string{"doc1"}},
		{MetaFilterCondition{Key: "tags", Value: "a", Op: "not in"}, []string{}},
	}
	for _, tc := range tests {
		result := ApplyMetaFilterWithDocUniverse(metas, []MetaFilterCondition{tc.condition}, "and", metas.DocIDs())
		if !reflect.DeepEqual(result, tc.want) {
			t.Errorf("operator %q fallback result = %v, want %v", tc.condition.Op, result, tc.want)
		}
	}
}

func TestApplyMetaFilter_GreaterThan(t *testing.T) {
	metas := common.MetaData{"score": {"85": {"doc1"}, "70": {"doc2"}}}
	filters := []MetaFilterCondition{{Key: "score", Value: "80", Op: ">"}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 1 || result[0] != "doc1" {
		t.Errorf("expected [doc1] for >80, got %v", result)
	}
}

func TestApplyMetaFilter_LessThan(t *testing.T) {
	metas := common.MetaData{"score": {"85": {"doc1"}, "70": {"doc2"}}}
	filters := []MetaFilterCondition{{Key: "score", Value: "80", Op: "<"}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected [doc2] for <80, got %v", result)
	}
}

func TestApplyMetaFilter_GreaterThanOrEqual(t *testing.T) {
	metas := common.MetaData{"score": {"85": {"doc1"}, "80": {"doc2"}, "70": {"doc3"}}}
	filters := []MetaFilterCondition{{Key: "score", Value: "80", Op: "≥"}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 2 {
		t.Errorf("expected 2 docs for ≥80, got %d: %v", len(result), result)
	}
}

func TestApplyMetaFilter_LessThanOrEqual(t *testing.T) {
	metas := common.MetaData{"score": {"85": {"doc1"}, "80": {"doc2"}, "70": {"doc3"}}}
	filters := []MetaFilterCondition{{Key: "score", Value: "80", Op: "≤"}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 2 {
		t.Errorf("expected 2 docs for ≤80, got %d: %v", len(result), result)
	}
}

func TestApplyMetaFilter_Empty(t *testing.T) {
	metas := common.MetaData{"status": {"": {"doc1"}, "active": {"doc2"}}}
	filters := []MetaFilterCondition{{Key: "status", Value: "", Op: "empty"}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 1 || result[0] != "doc1" {
		t.Errorf("expected [doc1] for empty, got %v", result)
	}
}

func TestApplyMetaFilter_NotEmpty(t *testing.T) {
	metas := common.MetaData{"status": {"": {"doc1"}, "active": {"doc2"}}}
	filters := []MetaFilterCondition{{Key: "status", Value: "", Op: "not empty"}}
	result := ApplyMetaFilterWithDocUniverse(metas, filters, "and", metas.DocIDs())
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected [doc2] for not empty, got %v", result)
	}
}

func TestApplyMetaFilterWithDocUniverse_EmptyIncludesMissingKey(t *testing.T) {
	// Flattened metadata has no bucket for a doc that lacks the key, but the
	// engine push-down treats that doc as empty; the fallback must agree.
	metas := common.MetaData{"status": {"active": {"doc2"}}}
	filters := []MetaFilterCondition{{Key: "status", Value: "", Op: "empty"}}
	got := ApplyMetaFilterWithDocUniverse(metas, filters, "and", []string{"doc1", "doc2", "doc3"})
	sort.Strings(got)
	if want := []string{"doc1", "doc3"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// MetadataConditionToDocIDs is the OpenAI-compatible chat entry point's filter.
// It has to answer `empty` over the same universe the other entries do, i.e.
// including documents that have no metadata row at all; without the universe
// those documents are invisible to the flattened metadata.
func TestMetadataConditionToDocIDsEmptyIncludesRowlessDocument(t *testing.T) {
	metas := common.MetaData{"status": {"active": {"doc2"}}}
	cond := map[string]interface{}{
		"logic": "and",
		"conditions": []interface{}{
			map[string]interface{}{"name": "status", "comparison_operator": "empty"},
		},
	}
	got, err := MetadataConditionToDocIDs(metas, cond, nil, []string{"doc1", "doc2", "doc3"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	ids := strings.Split(got, ",")
	sort.Strings(ids)
	if want := []string{"doc1", "doc3"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("got %v, want %v: doc3 has no metadata row and doc1 lacks the key", ids, want)
	}
	// Without an explicit universe only the documents named by the metadata
	// buckets are known, so the row-less document cannot be answered for.
	if got, err := MetadataConditionToDocIDs(metas, cond, nil, nil); err != nil || got != "-999" {
		t.Fatalf("nil universe: got (%q, %v), want (\"-999\", nil)", got, err)
	}
}

// Field types reach the comparison now: a declared string field keeps "01" and
// "1" apart, while an unknown field type keeps the historical numeric-first
// comparison that equates them.
func TestMetadataConditionToDocIDsHonorsDeclaredFieldType(t *testing.T) {
	metas := common.MetaData{"code": {"01": {"doc1"}}}
	cond := map[string]interface{}{
		"logic": "and",
		"conditions": []interface{}{
			map[string]interface{}{"name": "code", "comparison_operator": "=", "value": "1"},
		},
	}
	got, err := MetadataConditionToDocIDs(metas, cond, map[string]string{"code": common.MetadataTypeString}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "-999" {
		t.Fatalf("declared string field: got %q, want \"-999\" (01 != 1)", got)
	}
	if got, err := MetadataConditionToDocIDs(metas, cond, nil, nil); err != nil || got != "doc1" {
		t.Fatalf("unknown field type: got (%q, %v), want (\"doc1\", nil)", got, err)
	}
}

// A condition the declared field type forbids must surface as an error instead
// of being dropped: the caller turns it into a data error for the request.
func TestMetadataConditionToDocIDsInvalidConditionReturnsError(t *testing.T) {
	metas := common.MetaData{"tags": {"a": {"doc1"}}}
	cond := map[string]interface{}{
		"logic": "and",
		"conditions": []interface{}{
			map[string]interface{}{"name": "tags", "comparison_operator": ">", "value": "a"},
		},
	}
	got, err := MetadataConditionToDocIDs(metas, cond, map[string]string{"tags": common.MetadataTypeList}, nil)
	if err == nil {
		t.Fatalf("expected a range operator on a list field to be rejected, got %q", got)
	}
	if got != "" {
		t.Fatalf("expected no doc IDs on error, got %q", got)
	}
	if !strings.Contains(err.Error(), "not supported for a list field") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// --- convertToMetaCondition unit tests ---

func TestConvertToMetaCondition_OperatorNormalization(t *testing.T) {
	tests := []struct {
		op       string
		expected string
	}{
		{"=", "="},
		{"==", "="},
		{"!=", "≠"},
		{"≠", "≠"},
		{">=", "≥"},
		{"≥", "≥"},
		{"<=", "≤"},
		{"≤", "≤"},
		{"contains", "contains"},
		{"not contains", "not contains"},
		{"in", "in"},
		{"not in", "not in"},
		{"start with", "start with"},
		{"end with", "end with"},
		{"empty", "empty"},
		{"not empty", "not empty"},
		{">", ">"},
		{"<", "<"},
	}
	for _, tt := range tests {
		f := MetaFilterCondition{Key: "field", Value: "x", Op: tt.op}
		mc := convertToMetaCondition(f)
		if mc.Operator != tt.expected {
			t.Errorf("Op=%q: expected Operator=%q, got %q", tt.op, tt.expected, mc.Operator)
		}
		if mc.Key != "field" {
			t.Errorf("Op=%q: Key changed to %q", tt.op, mc.Key)
		}
	}
}

func TestConvertToMetaCondition_InValue(t *testing.T) {
	f := MetaFilterCondition{Key: "category", Value: "A,B,C", Op: "in"}
	mc := convertToMetaCondition(f)
	vals, ok := mc.Value.([]interface{})
	if !ok {
		t.Fatalf("expected []interface{}, got %T", mc.Value)
	}
	if len(vals) != 3 {
		t.Fatalf("expected 3 values, got %d: %v", len(vals), vals)
	}
	if vals[0] != "A" || vals[1] != "B" || vals[2] != "C" {
		t.Errorf("unexpected values: %v", vals)
	}
}

func TestConvertToMetaCondition_NotInValueTrim(t *testing.T) {
	f := MetaFilterCondition{Key: "category", Value: " A , B ", Op: "not in"}
	mc := convertToMetaCondition(f)
	vals, ok := mc.Value.([]interface{})
	if !ok {
		t.Fatalf("expected []interface{}, got %T", mc.Value)
	}
	if len(vals) != 2 || vals[0] != "A" || vals[1] != "B" {
		t.Errorf("expected [A B] after trim, got %v", vals)
	}
}

func TestConvertToMetaCondition_StringValuePassthrough(t *testing.T) {
	f := MetaFilterCondition{Key: "author", Value: "Zhang San", Op: "="}
	mc := convertToMetaCondition(f)
	v, ok := mc.Value.(string)
	if !ok {
		t.Fatalf("expected string, got %T", mc.Value)
	}
	if v != "Zhang San" {
		t.Errorf("expected 'Zhang San', got %q", v)
	}
}

func TestConvertToMetaCondition_InEmptyParts(t *testing.T) {
	f := MetaFilterCondition{Key: "cat", Value: "A,,B", Op: "in"}
	mc := convertToMetaCondition(f)
	vals, ok := mc.Value.([]interface{})
	if !ok {
		t.Fatalf("expected []interface{}, got %T", mc.Value)
	}
	if len(vals) != 2 {
		t.Errorf("expected 2 values after filtering empty parts, got %d: %v", len(vals), vals)
	}
	if vals[0] != "A" || vals[1] != "B" {
		t.Errorf("expected [A B], got %v", vals)
	}
}

func TestConvertToMetaCondition_InOnlyWhitespaceParts(t *testing.T) {
	f := MetaFilterCondition{Key: "cat", Value: "A, ,  ,B", Op: "in"}
	mc := convertToMetaCondition(f)
	vals, ok := mc.Value.([]interface{})
	if !ok {
		t.Fatalf("expected []interface{}, got %T", mc.Value)
	}
	if len(vals) != 2 {
		t.Errorf("expected 2 values after filtering whitespace, got %d: %v", len(vals), vals)
	}
	if vals[0] != "A" || vals[1] != "B" {
		t.Errorf("expected [A B], got %v", vals)
	}
}

func TestConvertToMetaCondition_InAllEmptyParts(t *testing.T) {
	f := MetaFilterCondition{Key: "cat", Value: ",,,", Op: "in"}
	mc := convertToMetaCondition(f)
	vals, ok := mc.Value.([]interface{})
	if !ok {
		t.Fatalf("expected []interface{}, got %T", mc.Value)
	}
	if len(vals) != 0 {
		t.Errorf("expected 0 values for all-empty input, got %d: %v", len(vals), vals)
	}
}

func TestConvertToMetaCondition_NotInEmptyParts(t *testing.T) {
	f := MetaFilterCondition{Key: "cat", Value: "A,,B", Op: "not in"}
	mc := convertToMetaCondition(f)
	vals, ok := mc.Value.([]interface{})
	if !ok {
		t.Fatalf("expected []interface{}, got %T", mc.Value)
	}
	if len(vals) != 2 {
		t.Errorf("expected 2 values after filtering empty parts, got %d: %v", len(vals), vals)
	}
}

func TestConvertToMetaCondition_InMixedSpaces(t *testing.T) {
	f := MetaFilterCondition{Key: "cat", Value: " A , B , C ", Op: "in"}
	mc := convertToMetaCondition(f)
	vals, ok := mc.Value.([]interface{})
	if !ok {
		t.Fatalf("expected []interface{}, got %T", mc.Value)
	}
	if len(vals) != 3 {
		t.Errorf("expected 3 values, got %d: %v", len(vals), vals)
	}
	if vals[0] != "A" || vals[1] != "B" || vals[2] != "C" {
		t.Errorf("expected [A B C], got %v", vals)
	}
}

// buildValueMap constructs the valueMap shape that applySingleCondition
// expects: metaData[key] is a map[string]interface{} where each value is
// the list of doc IDs that carry that metadata value.
func buildValueMap(pairs map[string][]string) map[string]interface{} {
	m := make(map[string]interface{}, len(pairs))
	for k, ids := range pairs {
		m[k] = ids
	}
	return m
}

func asSortedIDs(ids []string) []string {
	out := append([]string(nil), ids...)
	sort.Strings(out)
	return out
}

// TestApplySingleConditionRelationalNumericOrdering pins down the fix for
// lexicographic ordering in relational operators. Before the fix, "10" < "2"
// evaluated true, so a filter like `year > 2` against values {2, 10, 20, 100}
// would have produced {10, 100, 20} (lexicographic) instead of {10, 20, 100}
// (numeric). The same bug applied to <, >=, <=.
func TestApplySingleConditionRelationalNumericOrdering(t *testing.T) {
	// valueMap[year] = { value -> [docID,...] }
	metaData := map[string]interface{}{
		"year": buildValueMap(map[string][]string{
			"2":   {"d-2"},
			"10":  {"d-10"},
			"20":  {"d-20"},
			"100": {"d-100"},
		}),
	}

	tests := []struct {
		name string
		op   string
		val  string
		want []string
	}{
		{name: "gt_returns_strictly_greater", op: ">", val: "2", want: []string{"d-10", "d-20", "d-100"}},
		{name: "gt_lexicographic_trap", op: ">", val: "20", want: []string{"d-100"}}, // "100" > "20" numerically, not lex
		{name: "lt_returns_strictly_lesser", op: "<", val: "20", want: []string{"d-2", "d-10"}},
		{name: "lt_lexicographic_trap", op: "<", val: "10", want: []string{"d-2"}}, // "2" < "10" numerically, not lex
		{name: "gte_includes_equal", op: ">=", val: "10", want: []string{"d-10", "d-20", "d-100"}},
		{name: "lte_includes_equal", op: "<=", val: "10", want: []string{"d-2", "d-10"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cond := MetaFilterCondition{Key: "year", Op: tt.op, Value: tt.val}
			got := asSortedIDs(applySingleCondition(metaData, cond))
			want := asSortedIDs(tt.want)
			if len(got) != len(want) {
				t.Fatalf("len = %d (%v), want %d (%v)", len(got), got, len(want), want)
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("[%d] = %q, want %q (full got=%v want=%v)", i, got[i], want[i], got, want)
				}
			}
		})
	}
}

// TestApplySingleConditionRelationalFallsBackToString ensures non-numeric
// metadata (names, tags, etc.) still works via lexicographic comparison when
// at least one side isn't a valid number.
func TestApplySingleConditionRelationalFallsBackToString(t *testing.T) {
	metaData := map[string]interface{}{
		"tag": buildValueMap(map[string][]string{
			"apple":  {"d-a"},
			"banana": {"d-b"},
			"cherry": {"d-c"},
		}),
	}

	tests := []struct {
		op   string
		val  string
		want []string
	}{
		{op: ">", val: "banana", want: []string{"d-c"}},        // "cherry" > "banana"
		{op: "<", val: "cherry", want: []string{"d-a", "d-b"}}, // apple, banana
		{op: ">=", val: "banana", want: []string{"d-b", "d-c"}},
		{op: "<=", val: "banana", want: []string{"d-a", "d-b"}},
	}
	for _, tt := range tests {
		t.Run(tt.op+tt.val, func(t *testing.T) {
			cond := MetaFilterCondition{Key: "tag", Op: tt.op, Value: tt.val}
			got := asSortedIDs(applySingleCondition(metaData, cond))
			want := asSortedIDs(tt.want)
			if len(got) != len(want) {
				t.Fatalf("op=%q val=%q: got %v, want %v", tt.op, tt.val, got, want)
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("op=%q val=%q [%d] = %q, want %q", tt.op, tt.val, i, got[i], want[i])
				}
			}
		})
	}
}

// TestCompareValuesDirectly exercises the helper in isolation for
// completeness — in particular, the numeric-only path and the mixed
// numeric/string fallback path.
func TestCompareValuesDirectly(t *testing.T) {
	cases := []struct {
		v1, v2, op string
		want       bool
	}{
		// Numeric ordering — the bug we are fixing
		{"10", "2", ">", true},
		{"2", "10", ">", false},
		{"100", "20", "<", false},
		{"20", "100", "<", true},
		{"10", "10", ">=", true},
		{"10", "10", "<=", true},
		// String fallback
		{"banana", "apple", ">", true},
		{"apple", "banana", ">", false},
		// Mixed: one side is a number, the other isn't → fallback
		{"10", "banana", ">", false},
		{"banana", "10", ">", true},
		// Unknown op
		{"1", "2", "==", false},
	}
	for _, tt := range cases {
		got := compareValues(tt.v1, tt.v2, tt.op)
		if got != tt.want {
			t.Errorf("compareValues(%q, %q, %q) = %v, want %v", tt.v1, tt.v2, tt.op, got, tt.want)
		}
	}
}

// Filter outcomes must stay distinguishable: "the metadata could not narrow the
// search" (nil) is not the same as "no document matches" (["-999"]), because
// the returned slice is applied as a hard document scope.
func TestApplyMetaDataFilter_SeparatesNoNarrowingFromNoMatch(t *testing.T) {
	base := []string{"doc-1", "doc-2"}
	metas := common.MetaData{"author": {"Zhang San": {"doc-1"}, "Li Si": {"doc-3"}}}

	// The generator answering with no conditions is the common case: the
	// question names no metadata. That does not mean "no such document".
	for _, method := range []string{"auto", "semi_auto"} {
		t.Run(method+" without generated conditions returns no scope", func(t *testing.T) {
			chatModel, driver := newCapturingFilterModel(t)
			filter := map[string]interface{}{"method": method}
			if method == "semi_auto" {
				filter["semi_auto"] = []interface{}{"author"}
			}

			got := applyMetaDataFilterForTest(t, t.Context(), filter, metas, "who wrote it?", &ChatModelRef{Model: chatModel}, base, nil)

			if driver.calls != 1 {
				t.Fatalf("model calls: got %d, want 1", driver.calls)
			}
			if got != nil {
				t.Fatalf("got %v, want nil so the caller keeps its own document scope", got)
			}
		})
	}

	// A generated filter is applied as a hard scope, and an empty result cannot
	// tell "outside this scope" from a wrong or invented value, so it leaves
	// the caller's scope unnarrowed rather than matching nothing.
	for _, tc := range []struct {
		name   string
		answer string
		want   []string
	}{
		{
			name:   "generated conditions selecting only documents outside the scope return no scope",
			answer: `{"conditions": [{"key": "author", "op": "=", "value": "Li Si"}], "logic": "and"}`,
		},
		{
			name:   "generated conditions selecting nothing return no scope",
			answer: `{"conditions": [{"key": "author", "op": "=", "value": "Wang Wu"}], "logic": "and"}`,
		},
		{
			name:   "generated conditions selecting documents in the scope return them",
			answer: `{"conditions": [{"key": "author", "op": "=", "value": "Zhang San"}], "logic": "and"}`,
			want:   []string{"doc-1"},
		},
	} {
		t.Run("auto "+tc.name, func(t *testing.T) {
			chatModel, driver := newCapturingFilterModel(t)
			driver.answer = tc.answer

			got := applyMetaDataFilterForTest(t, t.Context(), map[string]interface{}{"method": "auto"}, metas, "who wrote it?", &ChatModelRef{Model: chatModel}, base, nil)

			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("manual conditions matching nothing return the sentinel", func(t *testing.T) {
		filter := map[string]interface{}{
			"method": "manual",
			"logic":  "and",
			"manual": []interface{}{map[string]interface{}{"key": "author", "op": "=", "value": "nobody"}},
		}

		got := applyMetaDataFilterForTest(t, t.Context(), filter, metas, "", nil, base, nil)

		if len(got) != 1 || got[0] != NoMatchDocIDSentinel {
			t.Fatalf("got %v, want [%s]: the user asked for these exact conditions", got, NoMatchDocIDSentinel)
		}
	})

	t.Run("manual conditions that match return their documents", func(t *testing.T) {
		filter := map[string]interface{}{
			"method": "manual",
			"logic":  "and",
			"manual": []interface{}{map[string]interface{}{"key": "author", "op": "=", "value": "Zhang San"}},
		}

		got := applyMetaDataFilterForTest(t, t.Context(), filter, metas, "", nil, base, nil)

		if len(got) != 1 || got[0] != "doc-1" {
			t.Fatalf("got %v, want [doc-1]", got)
		}
	})

	t.Run("manual numeric range filters work_experience_years >= 5 and highest_degree = 硕士", func(t *testing.T) {
		resumeMetas := common.MetaData{
			"highest_degree": {
				"硕士": []string{"doc-1", "doc-2"},
				"本科": []string{"doc-3"},
			},
			"work_experience_years": {
				"10":  []string{"doc-1"},
				"3.5": []string{"doc-2"},
				"8":   []string{"doc-3"},
			},
		}
		filter := map[string]interface{}{
			"method": "manual",
			"logic":  "and",
			"manual": []interface{}{
				map[string]interface{}{"key": "highest_degree", "op": "=", "value": "硕士"},
				map[string]interface{}{"key": "work_experience_years", "op": ">=", "value": "5"},
			},
		}
		got := applyMetaDataFilterForTest(t, t.Context(), filter, resumeMetas, "", nil, []string{"doc-1", "doc-2", "doc-3"}, nil)
		if len(got) != 1 || got[0] != "doc-1" {
			t.Fatalf("got %v, want [doc-1] (numeric >= 5 must match 10 and exclude 3.5)", got)
		}
	})
}

// Conditions the normaliser rejects mean different things depending on who
// wrote them: the generator failing to name a usable condition is "the model
// could not narrow the search" (nil, caller keeps its scope), while the same
// shapes typed by the user are their explicit request (hard no-match sentinel).
func TestApplyMetaDataFilter_InvalidConditionOutcomeFollowsSource(t *testing.T) {
	base := []string{"doc-1"}
	metas := common.MetaData{"author": {"Zhang San": {"doc-1"}}}

	chatModel, driver := newCapturingFilterModel(t)
	driver.answer = `{"conditions": [{"key": "author", "op": "contains", "value": "  "}], "logic": "and"}`
	if got := applyMetaDataFilterForTest(t, t.Context(), map[string]interface{}{"method": "auto"}, metas, "who wrote it?", &ChatModelRef{Model: chatModel}, base, nil); got != nil {
		t.Fatalf("generated invalid condition = %v, want nil so the caller keeps its scope", got)
	}

	manual := map[string]interface{}{
		"method": "manual",
		"logic":  "and",
		"manual": []interface{}{map[string]interface{}{"key": "author", "op": "contains", "value": "  "}},
	}
	got := applyMetaDataFilterForTest(t, t.Context(), manual, metas, "", nil, base, nil)
	if len(got) != 1 || got[0] != NoMatchDocIDSentinel {
		t.Fatalf("manual invalid condition = %v, want [%s]", got, NoMatchDocIDSentinel)
	}
}

// capturingFilterDriver records the system prompt gen_meta_filter sends and
// answers with answer, or an empty filter when it is unset, so a test can
// assert what the model was shown and choose what it generates.
type capturingFilterDriver struct {
	*modelModule.DummyModel
	calls  int
	system string
	answer string
}

func (d *capturingFilterDriver) ChatWithMessages(
	_ context.Context,
	_ string,
	messages []modelModule.Message,
	_ *modelModule.APIConfig,
	_ *modelModule.ChatConfig,
	_ *common.ModelUsage,
) (*modelModule.ChatResponse, error) {
	d.calls++
	if len(messages) > 0 {
		if s, ok := messages[0].Content.(string); ok {
			d.system = s
		}
	}
	answer := d.answer
	if answer == "" {
		answer = `{"conditions": [], "logic": "and"}`
	}
	return &modelModule.ChatResponse{Answer: &answer}, nil
}

func newCapturingFilterModel(t *testing.T) (*modelModule.ChatModel, *capturingFilterDriver) {
	t.Helper()
	driver := &capturingFilterDriver{DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{})}
	name := "fake-model"
	return &modelModule.ChatModel{ModelDriver: driver, ModelName: &name, APIConfig: &modelModule.APIConfig{}}, driver
}

func TestNormalizeMetaFilterConditionsNormalizesContainAlias(t *testing.T) {
	got, err := normalizeMetaFilterConditions([]MetaFilterCondition{
		{Key: "year", Op: "contain", Value: "111"},
	}, map[string]string{"year": common.MetadataTypeList})
	if err != nil {
		t.Fatalf("normalizeMetaFilterConditions: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("conditions = %d, want 1", len(got))
	}
	if got[0].Op != "contains" {
		t.Fatalf("op = %q, want contains", got[0].Op)
	}
	if got[0].FieldType != common.MetadataTypeList {
		t.Fatalf("field type = %q, want list", got[0].FieldType)
	}
}

// countingMetaDataLoader counts the store reads a filter asks for, and answers
// what the test wants them to be.
type countingMetaDataLoader struct {
	calls    int
	meta     common.MetaData
	universe []string
	err      error
}

func (l *countingMetaDataLoader) load(context.Context) (common.MetaData, []string, error) {
	l.calls++
	return l.meta, l.universe, l.err
}

// TestApplyMetaDataFilter_ManualPushdownSkipsTheStoreRead pins the point of the
// lazy loader: a manual filter the push-down answers narrows the search without
// reading a single metadata row.
func TestApplyMetaDataFilter_ManualPushdownSkipsTheStoreRead(t *testing.T) {
	previous := metadataPushdownService
	metadataPushdownService = func() *MetadataService {
		return NewMetadataServiceForTest(nil, &pushdownDocEngine{ids: []string{"doc-1"}})
	}
	t.Cleanup(func() { metadataPushdownService = previous })

	loader := &countingMetaDataLoader{}
	filter := map[string]interface{}{
		"method": "manual",
		"manual": []interface{}{map[string]interface{}{"key": "author", "op": "=", "value": "Alice"}},
	}
	got, err := ApplyMetaDataFilterWithLoader(t.Context(), filter, loader.load, "", nil, []string{"doc-1"}, []string{"kb-1"})
	if err != nil {
		t.Fatalf("ApplyMetaDataFilterWithLoader: %v", err)
	}
	if len(got) != 1 || got[0] != "doc-1" {
		t.Fatalf("got %v, want the push-down's hit", got)
	}
	if loader.calls != 0 {
		t.Fatalf("store reads = %d, want none when the push-down answers", loader.calls)
	}
}

// TestApplyMetaDataFilter_LoaderErrorLeavesTheScope pins the error contract: a
// failed read narrows nothing and is reported, so the caller can skip the filter
// (chat) or fail the request (a retrieval API) knowing what happened.
func TestApplyMetaDataFilter_LoaderErrorLeavesTheScope(t *testing.T) {
	loader := &countingMetaDataLoader{err: context.DeadlineExceeded}
	filter := map[string]interface{}{
		"method": "manual",
		"manual": []interface{}{map[string]interface{}{"key": "author", "op": "=", "value": "Alice"}},
	}
	got, err := ApplyMetaDataFilterWithLoader(t.Context(), filter, loader.load, "", nil, []string{"doc-1"}, []string{"kb-1"})
	if err == nil {
		t.Fatal("want the loader error to reach the caller")
	}
	if got != nil {
		t.Fatalf("got %v, want nil (nothing narrowed)", got)
	}
	if loader.calls != 1 {
		t.Fatalf("store reads = %d, want 1", loader.calls)
	}
}

// TestApplyMetaDataFilter_NoUsableConditionsNeverLoads keeps the store out of a
// filter that cannot narrow: conditions the normaliser would have to reject, or
// none at all, answer "no narrowing" before the read.
func TestApplyMetaDataFilter_NoUsableConditionsNeverLoads(t *testing.T) {
	for _, tc := range []struct {
		name   string
		filter map[string]interface{}
		want   []string
	}{
		// An empty manual list is "no filter at all": the caller's scope stands.
		{"empty manual list", map[string]interface{}{"method": "manual", "manual": []interface{}{}}, []string{"doc-1"}},
		// Entries with nothing usable narrow nothing.
		{"no usable entries", map[string]interface{}{"method": "manual", "manual": []interface{}{"author = Alice"}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loader := &countingMetaDataLoader{}
			got, err := ApplyMetaDataFilterWithLoader(t.Context(), tc.filter, loader.load, "", nil, []string{"doc-1"}, []string{"kb-1"})
			if err != nil {
				t.Fatalf("ApplyMetaDataFilterWithLoader: %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			if loader.calls != 0 {
				t.Fatalf("store reads = %d, want none", loader.calls)
			}
		})
	}
}

// TestApplyMetaDataFilter_LoaderUniverseFeedsEmpty pins that the lazily loaded
// universe reaches the in-memory filter: `empty` is a complement over it, and a
// loaded metadata without the universe cannot name a document that never held
// the key.
func TestApplyMetaDataFilter_LoaderUniverseFeedsEmpty(t *testing.T) {
	loader := &countingMetaDataLoader{
		meta:     common.MetaData{"author": {"Alice": {"doc-1"}}},
		universe: []string{"doc-1", "doc-2", "doc-3"},
	}
	filter := map[string]interface{}{
		"method": "manual",
		"manual": []interface{}{map[string]interface{}{"key": "author", "op": "empty"}},
	}
	got, err := ApplyMetaDataFilterWithLoader(t.Context(), filter, loader.load, "", nil, nil, []string{"kb-1"})
	if err != nil {
		t.Fatalf("ApplyMetaDataFilterWithLoader: %v", err)
	}
	slices.Sort(got)
	if want := []string{"doc-2", "doc-3"}; !slices.Equal(got, want) {
		t.Fatalf("author is empty = %v, want %v", got, want)
	}
	if loader.calls != 1 {
		t.Fatalf("store reads = %d, want 1", loader.calls)
	}
}

// TestApplyMetaDataFilter_AutoAlwaysLoads pins that the LLM-driven methods keep
// reading the store: the generator decides the conditions from the values, so
// there is nothing to defer.
func TestApplyMetaDataFilter_AutoAlwaysLoads(t *testing.T) {
	chatModel, driver := newCapturingFilterModel(t)
	driver.answer = `{"conditions": [{"key": "author", "op": "=", "value": "Alice"}], "logic": "and"}`
	loader := &countingMetaDataLoader{meta: common.MetaData{"author": {"Alice": {"doc-1"}}}}

	got, err := ApplyMetaDataFilterWithLoader(t.Context(), map[string]interface{}{"method": "auto"}, loader.load,
		"who wrote it?", &ChatModelRef{Model: chatModel}, []string{"doc-1"}, []string{"kb-1"})
	if err != nil {
		t.Fatalf("ApplyMetaDataFilterWithLoader: %v", err)
	}
	if len(got) != 1 || got[0] != "doc-1" {
		t.Fatalf("got %v, want [doc-1]", got)
	}
	if loader.calls != 1 {
		t.Fatalf("store reads = %d, want 1", loader.calls)
	}
}

// TestApplyMetaDataFilter_SavedLargeNumericThreshold: a manual filter saved on
// a chat and reloaded from its JSON column keeps a numeric threshold beyond
// 2^53 usable, in the in-memory filter and in the push-down conditions,
// whatever spelling the client saved.
func TestApplyMetaDataFilter_SavedLargeNumericThreshold(t *testing.T) {
	metas := common.MetaData{
		"created_ns": {"1700000000000000000": {"doc1"}, "2100000000000000000": {"doc2"}},
	}
	for _, token := range []string{"2000000000000000000", "2e18", "2000000000000000000.0", `"2000000000000000000"`} {
		var saved entity.JSONMap
		if err := saved.Scan(`{"method":"manual","manual":[{"key":"created_ns","op":"<","value":` + token + `}]}`); err != nil {
			t.Fatalf("Scan %s: %v", token, err)
		}
		got := applyMetaDataFilterForTest(t, t.Context(), saved, metas, "", nil, []string{"doc1", "doc2"}, nil)
		if !slices.Equal(got, []string{"doc1"}) {
			t.Errorf("%s in memory: got %v, want [doc1]", token, got)
		}

		engine := &pushdownDocEngine{ids: []string{"doc1"}}
		previous := metadataPushdownService
		metadataPushdownService = func() *MetadataService { return NewMetadataServiceForTest(nil, engine) }
		got = applyMetaDataFilterForTest(t, t.Context(), saved, metas, "", nil, []string{"doc1", "doc2"}, []string{"kb-1"})
		metadataPushdownService = previous
		if !slices.Equal(got, []string{"doc1"}) || engine.calls != 1 {
			t.Errorf("%s push-down: got %v after %d engine calls, want [doc1] from the engine", token, got, engine.calls)
			continue
		}
		if value := engine.gotConds[0]["value"]; fmt.Sprint(value) != "2000000000000000000" {
			t.Errorf("%s push-down value = %#v, want 2000000000000000000", token, value)
		}
	}
}
