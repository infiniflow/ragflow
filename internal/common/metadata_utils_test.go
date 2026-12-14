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

package common

import (
	"encoding/json"
	"reflect"
	"sort"
	"testing"
)

func TestTurn2JSONSchema(t *testing.T) {
	fields := []MetadataFieldDef{
		{Key: "author", Description: "doc author", Enum: []string{"Alice", "Bob"}},
		{Key: "year", Type: "number"},
		{Key: "", Type: "string"}, // blank key must be dropped
	}
	schema := Turn2JSONSchema(fields)
	if schema["type"] != "object" {
		t.Fatalf("expected object type, got %v", schema["type"])
	}
	if schema["additionalProperties"] != false {
		t.Fatalf("expected additionalProperties false, got %v", schema["additionalProperties"])
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("expected properties map")
	}
	if len(props) != 2 {
		t.Fatalf("expected 2 properties (blank key dropped), got %d", len(props))
	}
	author, ok := props["author"].(map[string]any)
	if !ok {
		t.Fatal("author property missing")
	}
	if author["type"] != "string" {
		t.Fatalf("enum field should be typed string, got %v", author["type"])
	}
	if _, ok := author["enum"]; !ok {
		t.Fatal("author should carry enum")
	}
	if _, ok := author["description"]; !ok {
		t.Fatal("author should carry description")
	}
}

func TestTurn2JSONSchema_Empty(t *testing.T) {
	if len(Turn2JSONSchema(nil)) != 0 {
		t.Fatal("expected empty schema for nil fields")
	}
}

func TestSplitCombinedMetadataValues(t *testing.T) {
	in := map[string]any{
		"people": []string{"关羽、孙权", "张辽", "刘备、关羽"},
		"level":  "high",            // scalar string is NOT split
		"score":  float64(0.9),      // non-string passes through
		"tags":   []any{"a|b", "c"}, // []any of strings is split
	}
	out := SplitCombinedMetadataValues(in)
	people, ok := out["people"].([]string)
	if !ok {
		t.Fatalf("people should be []string, got %T", out["people"])
	}
	// 关羽、孙权 -> 关羽,孙权 ; 张辽 ; 刘备、关羽 -> 刘备,关羽 ; dedupe 关羽
	want := []string{"关羽", "孙权", "张辽", "刘备"}
	if len(people) != len(want) {
		t.Fatalf("people=%v, want %v", people, want)
	}
	for i := range want {
		if people[i] != want[i] {
			t.Fatalf("people[%d]=%q, want %q", i, people[i], want[i])
		}
	}
	if out["level"] != "high" {
		t.Fatalf("scalar string must be preserved unchanged, got %v", out["level"])
	}
	if out["score"] != float64(0.9) {
		t.Fatalf("non-string passes through, got %v", out["score"])
	}
	tags, ok := out["tags"].([]string)
	if !ok || len(tags) != 3 {
		t.Fatalf("tags=%v, want [a b c]", out["tags"])
	}
}

func TestSplitCombinedMetadataValues_Noop(t *testing.T) {
	var nilMap map[string]any
	if SplitCombinedMetadataValues(nilMap) != nil {
		t.Fatal("nil map must be returned as nil")
	}
	empty := map[string]any{}
	if len(SplitCombinedMetadataValues(empty)) != 0 {
		t.Fatal("empty map must stay empty")
	}
}

// TestSplitCombinedMetadataValues_MixedList covers a list whose elements are not
// all strings. Python's _split_combined_values walks the list element by
// element: string elements are split on the delimiter, non-string elements are
// kept as they are. The Go port skipped the whole list unless every element was
// a string, so a combined value next to a number stayed combined ("关羽、孙权"
// instead of 关羽 + 孙权) and a filter on 关羽 could no longer match the
// document.
func TestSplitCombinedMetadataValues_MixedList(t *testing.T) {
	in := map[string]any{
		"people": []any{"关羽、孙权", 3, "张辽", "关羽"},
	}
	out := SplitCombinedMetadataValues(in)

	got, ok := out["people"].([]any)
	if !ok {
		t.Fatalf("people should be []any for a mixed list, got %T", out["people"])
	}
	want := []any{"关羽", "孙权", 3, "张辽"}
	if len(got) != len(want) {
		t.Fatalf("people=%v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("people[%d]=%v, want %v (full: %v)", i, got[i], want[i], got)
		}
	}
}

// TestSplitCombinedMetadataValues_MixedListKeepsNonStrings pins that a
// non-string element survives untouched and in position, and that a value with
// no delimiter is kept as-is inside a mixed list (Python appends the original
// item when the split yields nothing).
func TestSplitCombinedMetadataValues_MixedListKeepsNonStrings(t *testing.T) {
	in := map[string]any{
		"fields": []any{7, "a|b", map[string]any{"k": "v"}, ""},
	}
	out := SplitCombinedMetadataValues(in)

	got, ok := out["fields"].([]any)
	if !ok {
		t.Fatalf("fields should be []any, got %T", out["fields"])
	}
	if len(got) != 4 {
		t.Fatalf("fields=%v, want 4 elements", got)
	}
	if got[0] != 7 {
		t.Errorf("fields[0]=%v, want 7", got[0])
	}
	if got[1] != "a" || got[2] != "b" {
		t.Errorf("string element must split in place, got %v", got[:3])
	}
	if _, ok := got[3].(map[string]any); !ok {
		t.Errorf("map element must be preserved, got %#v", got[3])
	}
}

func TestParseAndConvert_OperatorMapping(t *testing.T) {
	input := map[string]interface{}{
		"conditions": []interface{}{
			map[string]interface{}{"name": "author", "comparison_operator": "is", "value": "Zhang San"},
			map[string]interface{}{"name": "date", "comparison_operator": ">=", "value": "2024-01-01"},
		},
	}
	result := ParseAndConvert(input)
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if result.Logic != "and" {
		t.Errorf("expected logic 'and', got '%s'", result.Logic)
	}
	if len(result.Conditions) != 2 {
		t.Fatalf("expected 2 conditions, got %d", len(result.Conditions))
	}
	if result.Conditions[0].Operator != "=" {
		t.Errorf("expected '=', got '%s'", result.Conditions[0].Operator)
	}
	if result.Conditions[1].Operator != "≥" {
		t.Errorf("expected '≥', got '%s'", result.Conditions[1].Operator)
	}
}

func TestParseAndConvert_WithLogic(t *testing.T) {
	input := map[string]interface{}{
		"conditions": []interface{}{
			map[string]interface{}{"name": "author", "comparison_operator": "is", "value": "Zhang San"},
		},
		"logic": "or",
	}
	result := ParseAndConvert(input)
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if result.Logic != "or" {
		t.Errorf("expected logic 'or', got '%s'", result.Logic)
	}
}

func TestParseAndConvert_NilInput(t *testing.T) {
	result := ParseAndConvert(nil)
	if result != nil {
		t.Errorf("expected nil, got %v", result)
	}
}

func TestParseAndConvert_EmptyConditions(t *testing.T) {
	result := ParseAndConvert(map[string]interface{}{})
	if result != nil {
		t.Errorf("expected nil, got %v", result)
	}
}

func TestParseAndConvert_NoName(t *testing.T) {
	input := map[string]interface{}{
		"conditions": []interface{}{
			map[string]interface{}{"comparison_operator": "is", "value": "x"},
		},
	}
	result := ParseAndConvert(input)
	if result != nil {
		t.Errorf("expected nil for empty name, got %v", result)
	}
}

// The API documents a metadata condition value as a string, so "in" / "not in"
// arrive as a comma-separated string. ParseAndConvert feeds the metadata/update
// selector and the OpenAI-compatible metadata_condition, and must split that
// string the same way the retrieval filter does instead of matching nothing.
func TestParseAndConvert_InStringValueFiltersDocuments(t *testing.T) {
	metas := MetaData{"year": {"2023": {"d1"}, "2024": {"d2"}, "2025": {"d3"}}}
	cases := []struct {
		name  string
		op    string
		value interface{}
		want  []string
	}{
		{"in comma list", "in", "2023,2024", []string{"d1", "d2"}},
		{"in single value", "in", "2023", []string{"d1"}},
		{"in trims spaces", "in", " 2023 , 2024 ", []string{"d1", "d2"}},
		{"not in comma list", "not in", "2023,2024", []string{"d3"}},
		{"not in single value", "not in", "2023", []string{"d2", "d3"}},
		{"in JSON list unchanged", "in", []interface{}{"2023", "2024"}, []string{"d1", "d2"}},
		{"not in JSON list unchanged", "not in", []interface{}{"2023", "2024"}, []string{"d3"}},
		{"in non-string scalar still matches nothing", "in", float64(2023), []string{}},
		// A blank value has no items. It must match nothing, as before,
		// and must not turn "not in" into "every document".
		{"in empty string matches nothing", "in", "", []string{}},
		{"not in empty string matches nothing", "not in", "", []string{}},
		{"not in whitespace matches nothing", "not in", "   ", []string{}},
		{"not in comma only matches nothing", "not in", ",", []string{}},
		{"not in spaced comma matches nothing", "not in", " , ", []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := ParseAndConvert(map[string]interface{}{
				"conditions": []interface{}{
					map[string]interface{}{"name": "year", "comparison_operator": tc.op, "value": tc.value},
				},
			})
			got := MetaFilter(metas, input)
			sort.Strings(got)
			if got == nil {
				got = []string{}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s %v: got %v, want %v", tc.op, tc.value, got, tc.want)
			}
		})
	}
}

func TestConvertOperator(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"is", "="},
		{"not is", "≠"},
		{">=", "≥"},
		{"<=", "≤"},
		{"!=", "≠"},
		{"contains", "contains"},
		{"contain", "contains"},
		{"not contain", "not contains"},
		{"==", "="},
		{"start with", "start with"},
	}
	for _, tt := range tests {
		got := convertOperator(tt.input)
		if got != tt.expected {
			t.Errorf("convertOperator(%q) = %q, want %q", tt.input, got, tt.expected)
		}
	}
}

func TestMetaFilter_Equals(t *testing.T) {
	metas := MetaData{
		"author": {"Zhang San": {"doc1", "doc2"}, "Li Si": {"doc3"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "=", Key: "author", Value: "Zhang San"}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 2 {
		t.Errorf("expected 2 docs, got %d: %v", len(result), result)
	}
}

func TestMetaFilter_NumberEquals(t *testing.T) {
	metas := MetaData{
		"year": {"2024": {"doc1"}, "2025": {"doc2"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "=", Key: "year", Value: float64(2024)}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 1 || result[0] != "doc1" {
		t.Errorf("expected [doc1], got %v", result)
	}
}

func TestMetaFilter_GreaterThan(t *testing.T) {
	metas := MetaData{
		"score": {"85": {"doc1"}, "92": {"doc2"}, "70": {"doc3"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: ">", Key: "score", Value: "80"}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 2 {
		t.Errorf("expected 2 docs, got %d: %v", len(result), result)
	}
}

func TestMetaFilter_GreaterThanOrEqual(t *testing.T) {
	metas := MetaData{
		"score": {"85": {"doc1"}, "80": {"doc2"}, "70": {"doc3"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "≥", Key: "score", Value: "80"}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 2 {
		t.Errorf("expected 2 docs, got %d: %v", len(result), result)
	}
}

func TestMetaFilter_DateComparison(t *testing.T) {
	metas := MetaData{
		"date": {"2024-06-01": {"doc1"}, "2024-07-15": {"doc2"}, "2024-05-01": {"doc3"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: ">", Key: "date", Value: "2024-06-01"}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected [doc2], got %v", result)
	}
}

func TestMetaFilter_DateVsNonDate(t *testing.T) {
	metas := MetaData{
		"date_field": {"xyz": {"doc1"}, "2024-06-01": {"doc2"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: ">", Key: "date_field", Value: "2024-01-01"}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected only date-match [doc2], got %v", result)
	}
}

func TestMetaFilter_Contains(t *testing.T) {
	metas := MetaData{
		"title": {"report 2024": {"doc1"}, "summary": {"doc2"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "contains", Key: "title", Value: "report"}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 1 || result[0] != "doc1" {
		t.Errorf("expected [doc1], got %v", result)
	}
}

func TestMetaFilter_NotContains(t *testing.T) {
	metas := MetaData{
		"title": {"report 2024": {"doc1"}, "summary": {"doc2"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "not contains", Key: "title", Value: "report"}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected [doc2], got %v", result)
	}
}

func TestMetaFilter_StartWith(t *testing.T) {
	metas := MetaData{
		"code": {"ABC-123": {"doc1"}, "XYZ-456": {"doc2"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "start with", Key: "code", Value: "abc"}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 1 || result[0] != "doc1" {
		t.Errorf("expected [doc1], got %v", result)
	}
}

func TestMetaFilter_EndWith(t *testing.T) {
	metas := MetaData{
		"code": {"ABC-123": {"doc1"}, "ABC-456": {"doc2"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "end with", Key: "code", Value: "123"}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 1 || result[0] != "doc1" {
		t.Errorf("expected [doc1], got %v", result)
	}
}

func TestMetaFilter_Empty(t *testing.T) {
	metas := MetaData{
		"field": {"": {"doc1"}, "value": {"doc2"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "empty", Key: "field", Value: nil}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 1 || result[0] != "doc1" {
		t.Errorf("expected [doc1], got %v", result)
	}
}

func TestMetaFilter_NotEmpty(t *testing.T) {
	metas := MetaData{
		"field": {"": {"doc1"}, "value": {"doc2"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "not empty", Key: "field", Value: nil}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected [doc2], got %v", result)
	}
}

func TestMetaFilter_AndLogic(t *testing.T) {
	metas := MetaData{
		"author": {"Zhang San": {"doc1", "doc2"}, "Li Si": {"doc3"}},
		"year":   {"2024": {"doc1"}, "2025": {"doc2", "doc3"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{
			{Operator: "=", Key: "author", Value: "Zhang San"},
			{Operator: "=", Key: "year", Value: "2024"},
		},
		Logic: "and",
	}
	result := MetaFilter(metas, input)
	if len(result) != 1 || result[0] != "doc1" {
		t.Errorf("expected [doc1], got %v", result)
	}
}

func TestMetaFilter_OrLogic(t *testing.T) {
	metas := MetaData{
		"author": {"Zhang San": {"doc1"}, "Li Si": {"doc2"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{
			{Operator: "=", Key: "author", Value: "Zhang San"},
			{Operator: "=", Key: "author", Value: "Li Si"},
		},
		Logic: "or",
	}
	result := MetaFilter(metas, input)
	if len(result) != 2 {
		t.Errorf("expected 2 docs, got %d: %v", len(result), result)
	}
}

func TestMetaFilter_KeyNotFound_And(t *testing.T) {
	metas := MetaData{"author": {"Zhang San": {"doc1"}}}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "=", Key: "nonexistent", Value: "x"}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 0 {
		t.Errorf("expected empty, got %v", result)
	}
}

func TestMetaFilter_KeyNotFound_Or(t *testing.T) {
	metas := MetaData{"author": {"Zhang San": {"doc1"}}}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "=", Key: "nonexistent", Value: "x"}},
		Logic:      "or",
	}
	result := MetaFilter(metas, input)
	if len(result) != 0 {
		t.Errorf("expected empty, got %v", result)
	}
}

func TestMetaFilter_NilInput(t *testing.T) {
	result := MetaFilter(nil, nil)
	if result != nil {
		t.Errorf("expected nil, got %v", result)
	}
}

func TestMetaFilter_EmptyInput(t *testing.T) {
	metas := MetaData{"author": {"Zhang San": {"doc1"}}}
	result := MetaFilter(metas, &MetaFilterInput{})
	if result != nil {
		t.Errorf("expected nil, got %v", result)
	}
}

// --- filterSet unit tests ---

func TestFilterSet_In_Basic(t *testing.T) {
	v2docs := MetaValueDocs{"A": {"doc1"}, "B": {"doc2"}, "C": {"doc3"}}
	value := []interface{}{"A", "B"}
	result := filterSet(v2docs, "in", value, "")
	if len(result) != 2 {
		t.Errorf("expected 2 docs, got %d: %v", len(result), result)
	}
}

func TestFilterSet_In_NoMatch(t *testing.T) {
	v2docs := MetaValueDocs{"A": {"doc1"}, "B": {"doc2"}}
	value := []interface{}{"X"}
	result := filterSet(v2docs, "in", value, "")
	if len(result) != 0 {
		t.Errorf("expected 0 docs, got %d: %v", len(result), result)
	}
}

func TestFilterSet_In_CaseInsensitive(t *testing.T) {
	v2docs := MetaValueDocs{"ABC": {"doc1"}, "abc": {"doc2"}}
	value := []interface{}{"abc"}
	result := filterSet(v2docs, "in", value, "")
	sort.Strings(result)
	if want := []string{"doc1", "doc2"}; !reflect.DeepEqual(result, want) {
		t.Errorf("expected %v (case-insensitive), got %v", want, result)
	}
}

func TestFilterSet_In_NonListValue(t *testing.T) {
	v2docs := MetaValueDocs{"A": {"doc1"}}
	result := filterSet(v2docs, "in", "not a list", "")
	if result != nil {
		t.Errorf("expected nil for non-list value, got %v", result)
	}
}

func TestFilterSet_In_EmptyList(t *testing.T) {
	v2docs := MetaValueDocs{"A": {"doc1"}}
	result := filterSet(v2docs, "in", []interface{}{}, "")
	if len(result) != 0 {
		t.Errorf("expected 0 docs for empty list, got %d", len(result))
	}
}

func TestFilterSet_NotIn_Basic(t *testing.T) {
	v2docs := MetaValueDocs{"A": {"doc1"}, "B": {"doc2"}, "C": {"doc3"}}
	value := []interface{}{"A"}
	result := filterSet(v2docs, "not in", value, "")
	if len(result) != 2 {
		t.Errorf("expected 2 docs, got %d: %v", len(result), result)
	}
}

func TestFilterSet_NotIn_CaseInsensitive(t *testing.T) {
	v2docs := MetaValueDocs{"ABC": {"doc1"}, "xyz": {"doc2"}}
	value := []interface{}{"abc"}
	result := filterSet(v2docs, "not in", value, "")
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected only [doc2] (case-insensitive), got %v", result)
	}
}

func TestFilterSet_NotIn_ExcludeAll(t *testing.T) {
	v2docs := MetaValueDocs{"A": {"doc1"}, "B": {"doc2"}}
	value := []interface{}{"A", "B"}
	result := filterSet(v2docs, "not in", value, "")
	if len(result) != 0 {
		t.Errorf("expected 0 docs when all excluded, got %d", len(result))
	}
}

func TestFilterSet_NotIn_NonListValue(t *testing.T) {
	v2docs := MetaValueDocs{"A": {"doc1"}}
	result := filterSet(v2docs, "not in", "not a list", "")
	if result != nil {
		t.Errorf("expected nil for non-list value, got %v", result)
	}
}

func TestFilterSet_NotIn_MultipleExcludes(t *testing.T) {
	v2docs := MetaValueDocs{"A": {"doc1"}, "B": {"doc2"}, "C": {"doc3"}}
	value := []interface{}{"A", "B"}
	result := filterSet(v2docs, "not in", value, "")
	if len(result) != 1 || result[0] != "doc3" {
		t.Errorf("expected only [doc3], got %v", result)
	}
}

// --- MetaFilter integration tests for "in" / "not in" ---

func TestMetaFilter_In(t *testing.T) {
	metas := MetaData{
		"category": {"A": {"doc1"}, "B": {"doc2"}, "C": {"doc3"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "in", Key: "category", Value: []interface{}{"A", "B"}}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 2 {
		t.Errorf("expected 2 docs, got %d: %v", len(result), result)
	}
}

func TestMetaFilter_NotIn(t *testing.T) {
	metas := MetaData{
		"category": {"A": {"doc1"}, "B": {"doc2"}, "C": {"doc3"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "not in", Key: "category", Value: []interface{}{"A"}}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 2 {
		t.Errorf("expected 2 docs (B,C), got %d: %v", len(result), result)
	}
}

func TestMetaFilter_NotIn_CaseInsensitive(t *testing.T) {
	metas := MetaData{
		"code": {"ABC": {"doc1"}, "xyz": {"doc2"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "not in", Key: "code", Value: []interface{}{"abc"}}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected only [doc2] (case-insensitive), got %v", result)
	}
}

func TestMetaFilter_In_CaseInsensitive(t *testing.T) {
	metas := MetaData{
		"code": {"ABC": {"doc1"}, "abc": {"doc2"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "in", Key: "code", Value: []interface{}{"abc"}}},
	}
	result := MetaFilter(metas, input)
	sort.Strings(result)
	if want := []string{"doc1", "doc2"}; !reflect.DeepEqual(result, want) {
		t.Errorf("expected %v (case-insensitive), got %v", want, result)
	}
}

func TestFilterSet_NotIn_EmptyList(t *testing.T) {
	v2docs := MetaValueDocs{"A": {"doc1"}, "B": {"doc2"}}
	result := filterSet(v2docs, "not in", []interface{}{}, "")
	if len(result) != 2 {
		t.Errorf("expected all 2 docs for not in empty list, got %d: %v", len(result), result)
	}
}

func TestMetaFilter_LessThan(t *testing.T) {
	metas := MetaData{
		"score": {"85": {"doc1"}, "70": {"doc2"}, "80": {"doc3"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "<", Key: "score", Value: "80"}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected [doc2] for <80, got %v", result)
	}
}

func TestMetaFilter_LessThanOrEqual(t *testing.T) {
	metas := MetaData{
		"score": {"85": {"doc1"}, "70": {"doc2"}, "80": {"doc3"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "≤", Key: "score", Value: "80"}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 2 {
		t.Errorf("expected 2 docs for ≤80, got %d: %v", len(result), result)
	}
}

func TestMetaFilter_NotEquals(t *testing.T) {
	metas := MetaData{
		"author": {"Zhang San": {"doc1"}, "Li Si": {"doc2"}},
	}
	input := &MetaFilterInput{
		Conditions: []MetaCondition{{Operator: "≠", Key: "author", Value: "Zhang San"}},
	}
	result := MetaFilter(metas, input)
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected [doc2] for ≠, got %v", result)
	}
}

// --- DeclaredMetadataFieldsFromParserConfig ---

// TestDeclaredMetadataFieldsFromDatasetConfig pins the declarative read: the dataset-level
// config's fields, with their meaning and allowed values, and a field declared in both lists
// resolved once (first definition wins, so the richer entry is the one kept).
func TestDeclaredMetadataFieldsFromDatasetConfig(t *testing.T) {
	pc := map[string]any{
		"metadata": map[string]any{
			"enabled": true,
			"metadata": []any{
				map[string]any{"key": "author", "type": "string", "description": "who wrote it"},
				map[string]any{"key": "doc_type", "type": "string", "enum": []any{"report", "paper"}},
				map[string]any{"key": "", "type": "string"}, // blank key dropped
			},
			"built_in_metadata": []any{
				map[string]any{"key": "author", "type": "string"}, // duplicate: dropped
				map[string]any{"key": "file_name", "type": "string"},
			},
		},
	}
	got := DeclaredMetadataFieldsFromParserConfig(pc)
	want := []MetadataFieldDef{
		{Key: "author", Type: "string", Description: "who wrote it"},
		{Key: "doc_type", Type: "string", Enum: []string{"report", "paper"}},
		{Key: "file_name", Type: "string"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("fields = %#v, want %#v", got, want)
	}
}

// TestDeclaredMetadataFieldsFallsBackToExtractorNode pins the second location: a config that
// lives on the Extractor component node is read when the dataset level declares nothing.
func TestDeclaredMetadataFieldsFallsBackToExtractorNode(t *testing.T) {
	pc := map[string]any{
		"Extractor:AutoExtractDefault": map[string]any{
			"metadata": map[string]any{
				"enabled": true,
				"metadata": []any{
					map[string]any{"key": "topic", "description": "subject area"},
				},
			},
		},
	}
	got := DeclaredMetadataFieldsFromParserConfig(pc)
	if len(got) != 1 || got[0].Key != "topic" || got[0].Description != "subject area" {
		t.Errorf("fields = %#v, want the extractor node's topic field", got)
	}
}

// TestDeclaredMetadataFieldsEmptyWhenNothingDeclared pins the degradation: absent or
// malformed config declares nothing and must not panic.
func TestDeclaredMetadataFieldsEmptyWhenNothingDeclared(t *testing.T) {
	for name, pc := range map[string]map[string]any{
		"nil":             nil,
		"empty":           {},
		"malformed":       {"metadata": "nonsense"},
		"enabled-no-list": {"metadata": map[string]any{"enabled": true}},
	} {
		if got := DeclaredMetadataFieldsFromParserConfig(pc); len(got) != 0 {
			t.Errorf("%s: fields = %#v, want none", name, got)
		}
	}
}

func TestNormalizeMetaConditionsCollectionEqualityBecomesSetMembership(t *testing.T) {
	conditions := []MetaCondition{
		{Key: "tags", Operator: "=", Value: "foo"},
		{Key: "tags", Operator: "≠", Value: []interface{}{"foo", "bar"}},
		{Key: "author", Operator: "=", Value: []interface{}{"alice", "bob"}},
		{Key: "author", Operator: "is", Value: "carol"},
	}
	fieldTypes := map[string]string{
		"tags":   MetadataTypeList,
		"author": MetadataTypeString,
	}

	got, err := NormalizeMetaConditions(conditions, fieldTypes)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []MetaCondition{
		{Key: "tags", Operator: "in", Value: []interface{}{"foo"}, FieldType: MetadataTypeList},
		{Key: "tags", Operator: "not in", Value: []interface{}{"foo", "bar"}, FieldType: MetadataTypeList},
		{Key: "author", Operator: "in", Value: []interface{}{"alice", "bob"}, FieldType: MetadataTypeString},
		{Key: "author", Operator: "=", Value: "carol", FieldType: MetadataTypeString},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("normalized = %#v, want %#v", got, want)
	}
}

func TestNormalizeMetaConditionsRejectsInvalidShapes(t *testing.T) {
	cases := []struct {
		name      string
		condition MetaCondition
		fieldType string
	}{
		{"equality list value on unknown field", MetaCondition{Key: "tags", Operator: "=", Value: []interface{}{"foo"}}, ""},
		{"contains list value", MetaCondition{Key: "tags", Operator: "contains", Value: []interface{}{"foo"}}, MetadataTypeList},
		{"range on list field", MetaCondition{Key: "tags", Operator: ">", Value: 1}, MetadataTypeList},
		{"start with on list field", MetaCondition{Key: "tags", Operator: "start with", Value: "f"}, MetadataTypeList},
		{"contains on number field", MetaCondition{Key: "year", Operator: "contains", Value: "20"}, MetadataTypeNumber},
		{"empty contains value", MetaCondition{Key: "author", Operator: "contains", Value: ""}, MetadataTypeString},
		{"empty set value", MetaCondition{Key: "author", Operator: "in", Value: []interface{}{}}, MetadataTypeString},
		{"nil equality on list field", MetaCondition{Key: "tags", Operator: "=", Value: nil}, MetadataTypeList},
		{"nil equality on scalar field", MetaCondition{Key: "author", Operator: "=", Value: nil}, MetadataTypeString},
		{"nil set member", MetaCondition{Key: "author", Operator: "in", Value: []interface{}{nil}}, MetadataTypeString},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fieldTypes := map[string]string{}
			if tc.fieldType != "" {
				fieldTypes[tc.condition.Key] = tc.fieldType
			}
			if _, err := NormalizeMetaConditions([]MetaCondition{tc.condition}, fieldTypes); err == nil {
				t.Fatal("expected normalization error, got nil")
			}
		})
	}
}

func TestFilterSetNotInIsComplementOfInForMultiValuedMetadata(t *testing.T) {
	v2docs := MetaValueDocs{
		"a": {"d1", "d2"},
		"b": {"d2", "d3"},
		"c": {"d4"},
	}
	got := filterSet(v2docs, "not in", []interface{}{"a"}, "")
	sort.Strings(got)
	want := []string{"d3", "d4"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("not in = %v, want %v", got, want)
	}
}

func TestMetaFilterNotContainsExcludesAnyOverlappingBucket(t *testing.T) {
	metas := MetaData{
		"tags": {
			"foo": {"d1", "d2"},
			"bar": {"d2", "d3"},
		},
	}
	got := MetaFilter(metas, &MetaFilterInput{
		Conditions: []MetaCondition{{Key: "tags", Operator: "not contains", Value: "oo"}},
		Logic:      "and",
	})
	if !reflect.DeepEqual(got, []string{"d3"}) {
		t.Fatalf("not contains = %v, want [d3]", got)
	}
}

func TestMetaFilterListContainsNumericElementIsExact(t *testing.T) {
	metas := MetaData{
		"scores": {
			"111": {"d1"},
			"222": {"d1"},
			"333": {"d2"},
		},
	}
	tests := []struct {
		name  string
		value string
		want  []string
	}{
		{name: "exact element", value: "111", want: []string{"d1"}},
		{name: "numeric substring", value: "11", want: nil},
		{name: "trailing substring", value: "22", want: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := MetaFilter(metas, &MetaFilterInput{
				Conditions: []MetaCondition{{Key: "scores", Operator: "contains", Value: tc.value, FieldType: MetadataTypeList}},
				Logic:      "and",
			})
			sort.Strings(got)
			if len(got) != len(tc.want) {
				t.Fatalf("%q = %v, want %v", tc.value, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("%q = %v, want %v", tc.value, got, tc.want)
				}
			}
		})
	}
}

func TestMetaFilterMissingKeyEmptySemantics(t *testing.T) {
	metas := MetaData{"year": {"2024": {"d1"}}}
	tests := []struct {
		name       string
		conditions []MetaCondition
		logic      string
		want       []string
	}{
		{"and only empty missing key is match-all", []MetaCondition{{Key: "missing", Operator: "empty"}}, "and", nil},
		{"and empty missing key is a no-op", []MetaCondition{{Key: "missing", Operator: "empty"}, {Key: "year", Operator: "=", Value: "2024"}}, "and", []string{"d1"}},
		{"or empty missing key is match-all", []MetaCondition{{Key: "missing", Operator: "empty"}}, "or", nil},
		{"or not empty missing key matches nothing", []MetaCondition{{Key: "missing", Operator: "not empty"}}, "or", []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := MetaFilter(metas, &MetaFilterInput{Conditions: tc.conditions, Logic: tc.logic})
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestMetaFilterEmptyWithDocumentUniverse(t *testing.T) {
	// d2 has a blank value (dropped by flattening), d3 has no bucket at all;
	// both must be reported as empty, matching the engine push-down.
	metas := MetaData{"note": {"alpha": {"d1"}, "": {"d2"}}}
	universe := []string{"d1", "d2", "d3"}
	tests := []struct {
		name string
		op   string
		want []string
	}{
		{"empty", "empty", []string{"d2", "d3"}},
		{"not empty", "not empty", []string{"d1"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := MetaFilter(metas, &MetaFilterInput{
				Conditions: []MetaCondition{{Key: "note", Operator: tc.op}},
				Logic:      "and",
				DocIDs:     universe,
			})
			sort.Strings(got)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMetaFilterFallbackMatchesPushdownSemantics(t *testing.T) {
	// Same fixture shape as the engine parity test: a missing "note" bucket for
	// d3, an int filter value, and the two negative operators both engines
	// decline to push down.
	metas := MetaData{
		"author": {"alice": {"d1"}, "bob": {"d2"}, "carol": {"d3"}},
		"year":   {"2023": {"d1"}, "2024": {"d2"}, "2025": {"d3"}},
		"note":   {"alpha": {"d1"}},
	}
	universe := []string{"d1", "d2", "d3"}
	tests := []struct {
		name  string
		key   string
		op    string
		value interface{}
		want  []string
	}{
		{"int equality", "year", "=", 2024, []string{"d2"}},
		{"not equal", "author", "≠", "alice", []string{"d2", "d3"}},
		{"not in", "author", "not in", []interface{}{"alice"}, []string{"d2", "d3"}},
		{"empty missing key", "note", "empty", nil, []string{"d2", "d3"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := MetaFilter(metas, &MetaFilterInput{
				Conditions: []MetaCondition{{Key: tc.key, Operator: tc.op, Value: tc.value}},
				Logic:      "and",
				DocIDs:     universe,
			})
			sort.Strings(got)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMetaFilterDeclaredStringDoesNotCoerceNumericLookingValues(t *testing.T) {
	metas := MetaData{"code": {"01": {"d1"}, "1": {"d2"}}}
	tests := []struct {
		name string
		op   string
		want []string
	}{
		{"equal", "=", []string{"d1"}},
		{"not equal", "≠", []string{"d2"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := MetaFilter(metas, &MetaFilterInput{
				Conditions: []MetaCondition{{Key: "code", Operator: tc.op, Value: "01", FieldType: MetadataTypeString}},
				Logic:      "and",
			})
			sort.Strings(got)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMetaFilterDeclaredNumberCoercesNumericLookingValues(t *testing.T) {
	metas := MetaData{"code": {"1": {"d1"}, "2": {"d2"}}}
	tests := []struct {
		name  string
		op    string
		value interface{}
		want  []string
	}{
		{"equal", "=", "01", []string{"d1"}},
		{"in", "in", []interface{}{"01"}, []string{"d1"}},
		{"not in", "not in", []interface{}{"01"}, []string{"d2"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := MetaFilter(metas, &MetaFilterInput{
				Conditions: []MetaCondition{{Key: "code", Operator: tc.op, Value: tc.value, FieldType: MetadataTypeNumber}},
				Logic:      "and",
			})
			sort.Strings(got)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// Only `empty` / `not empty` are evaluated against the document universe, so
// only they force the document-table read; every other operator is answered
// from the flattened metadata buckets.
func TestMetaConditionsNeedDocUniverse(t *testing.T) {
	cases := []struct {
		name string
		op   string
		want bool
	}{
		{"empty", "empty", true},
		{"not empty", "not empty", true},
		{"equal", "=", false},
		{"not equal", "≠", false},
		{"in", "in", false},
		{"not in", "not in", false},
		{"contains", "contains", false},
		{"not contains", "not contains", false},
		{"start with", "start with", false},
		{"end with", "end with", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := MetaConditionsNeedDocUniverse([]MetaCondition{{Key: "author", Operator: tc.op, Value: "x"}})
			if got != tc.want {
				t.Fatalf("MetaConditionsNeedDocUniverse(%q) = %v, want %v", tc.op, got, tc.want)
			}
		})
	}

	if MetaConditionsNeedDocUniverse(nil) {
		t.Fatal("empty condition list must not need the document universe")
	}
	if !MetaConditionsNeedDocUniverse([]MetaCondition{
		{Key: "author", Operator: "=", Value: "Alice"},
		{Key: "year", Operator: "empty"},
	}) {
		t.Fatal("any `empty` condition must need the document universe")
	}
}

func TestMetadataConditionNeedsDocUniverse(t *testing.T) {
	withEmpty := map[string]interface{}{
		"logic": "and",
		"conditions": []interface{}{
			map[string]interface{}{"name": "author", "comparison_operator": "is", "value": "Alice"},
			map[string]interface{}{"name": "year", "comparison_operator": "not empty"},
		},
	}
	if !MetadataConditionNeedsDocUniverse(withEmpty) {
		t.Fatal("raw condition holding `not empty` must need the document universe")
	}
	withoutEmpty := map[string]interface{}{
		"logic": "and",
		"conditions": []interface{}{
			map[string]interface{}{"name": "author", "comparison_operator": "is", "value": "Alice"},
		},
	}
	if MetadataConditionNeedsDocUniverse(withoutEmpty) {
		t.Fatal("raw condition without `empty`/`not empty` must not need the document universe")
	}
	if MetadataConditionNeedsDocUniverse(nil) {
		t.Fatal("nil metadata_condition must not need the document universe")
	}
}

// TestMetaFilterJSONNumberValues: conditions holding json.Number (how a
// stored chat filter keeps integers beyond 2^53) validate and compare like
// the float64 and int values they spell.
func TestMetaFilterJSONNumberValues(t *testing.T) {
	metas := MetaData{"created_ns": {"1700000000000000000": {"doc1"}, "2100000000000000000": {"doc2"}}}
	for _, tc := range []struct {
		op    string
		value any
		want  []string
	}{
		{"<", json.Number("2000000000000000000"), []string{"doc1"}},
		{"=", json.Number("1700000000000000000"), []string{"doc1"}},
		{"in", []any{json.Number("2100000000000000000")}, []string{"doc2"}},
		{"contains", json.Number("17"), []string{"doc1"}},
	} {
		conditions, err := NormalizeMetaConditions([]MetaCondition{{Key: "created_ns", Operator: tc.op, Value: tc.value}}, nil)
		if err != nil {
			t.Errorf("%s %v: %v", tc.op, tc.value, err)
			continue
		}
		got := MetaFilter(metas, &MetaFilterInput{Conditions: conditions, Logic: "and"})
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s %v: got %v, want %v", tc.op, tc.value, got, tc.want)
		}
		// The in-memory fallback also receives conditions that were not
		// normalized first.
		got = MetaFilter(metas, &MetaFilterInput{Conditions: []MetaCondition{{Key: "created_ns", Operator: tc.op, Value: tc.value}}, Logic: "and"})
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s %v unnormalized: got %v, want %v", tc.op, tc.value, got, tc.want)
		}
	}
}
