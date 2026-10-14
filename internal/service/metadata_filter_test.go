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
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/tokenizer"
)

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
	result := ApplyMetaFilter(metas, filters, "and")
	if len(result) != 2 {
		t.Errorf("expected 2 docs, got %d: %v", len(result), result)
	}
}

func TestApplyMetaFilter_NotEquals(t *testing.T) {
	metas := common.MetaData{
		"author": {"Zhang San": {"doc1"}, "Li Si": {"doc2"}},
	}
	filters := []MetaFilterCondition{{Key: "author", Value: "Zhang San", Op: "!="}}
	result := ApplyMetaFilter(metas, filters, "and")
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected [doc2], got %v", result)
	}
}

func TestApplyMetaFilter_Contains(t *testing.T) {
	metas := common.MetaData{
		"title": {"hello world": {"doc1"}, "goodbye": {"doc2"}},
	}
	filters := []MetaFilterCondition{{Key: "title", Value: "hello", Op: "contains"}}
	result := ApplyMetaFilter(metas, filters, "and")
	if len(result) != 1 || result[0] != "doc1" {
		t.Errorf("expected [doc1], got %v", result)
	}
}

func TestApplyMetaFilter_NotContains(t *testing.T) {
	metas := common.MetaData{
		"title": {"hello world": {"doc1"}, "goodbye": {"doc2"}},
	}
	filters := []MetaFilterCondition{{Key: "title", Value: "hello", Op: "not contains"}}
	result := ApplyMetaFilter(metas, filters, "and")
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected [doc2], got %v", result)
	}
}

func TestApplyMetaFilter_In(t *testing.T) {
	metas := common.MetaData{
		"category": {"A": {"doc1"}, "B": {"doc2"}, "C": {"doc3"}},
	}
	filters := []MetaFilterCondition{{Key: "category", Value: "A,B", Op: "in"}}
	result := ApplyMetaFilter(metas, filters, "and")
	if len(result) != 2 {
		t.Errorf("expected 2 docs, got %d: %v", len(result), result)
	}
}

func TestApplyMetaFilter_NotIn(t *testing.T) {
	metas := common.MetaData{
		"category": {"A": {"doc1"}, "B": {"doc2"}, "C": {"doc3"}},
	}
	filters := []MetaFilterCondition{{Key: "category", Value: "A", Op: "not in"}}
	result := ApplyMetaFilter(metas, filters, "and")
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
			if got := asSortedIDs(ApplyMetaFilter(metas, filters, "and")); !slices.Equal(got, tt.want) {
				t.Errorf("ApplyMetaFilter() = %v, want %v", got, tt.want)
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
	got := ApplyMetaDataFilter(t.Context(), filter, metas, "", nil, []string{"doc1", "doc3"}, nil)
	if !slices.Equal(got, []string{"doc3"}) {
		t.Errorf("ApplyMetaDataFilter() = %v, want [doc3]", got)
	}
}

func TestApplyMetaFilter_StartWith(t *testing.T) {
	metas := common.MetaData{
		"code": {"ABC-123": {"doc1"}, "XYZ-456": {"doc2"}},
	}
	filters := []MetaFilterCondition{{Key: "code", Value: "abc", Op: "start with"}}
	result := ApplyMetaFilter(metas, filters, "and")
	if len(result) != 1 || result[0] != "doc1" {
		t.Errorf("expected [doc1], got %v", result)
	}
}

func TestApplyMetaFilter_EndWith(t *testing.T) {
	metas := common.MetaData{
		"code": {"ABC-123": {"doc1"}, "ABC-456": {"doc2"}},
	}
	filters := []MetaFilterCondition{{Key: "code", Value: "123", Op: "end with"}}
	result := ApplyMetaFilter(metas, filters, "and")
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
	result := ApplyMetaFilter(metas, filters, "and")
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
	result := ApplyMetaFilter(metas, filters, "or")
	if len(result) != 2 {
		t.Errorf("expected 2 docs, got %d: %v", len(result), result)
	}
}

func TestApplyMetaFilter_EmptyFilters(t *testing.T) {
	result := ApplyMetaFilter(nil, nil, "and")
	if len(result) != 0 {
		t.Errorf("expected 0, got %d", len(result))
	}
}

func TestApplyMetaFilter_KeyNotFound(t *testing.T) {
	metas := common.MetaData{"author": {"Zhang San": {"doc1"}}}
	filters := []MetaFilterCondition{{Key: "nonexistent", Value: "x", Op: "="}}
	result := ApplyMetaFilter(metas, filters, "and")
	if len(result) != 0 {
		t.Errorf("expected 0, got %v", result)
	}
}

func TestApplyMetaFilter_EqualsAlias(t *testing.T) {
	metas := common.MetaData{"author": {"Zhang San": {"doc1"}}}
	filters := []MetaFilterCondition{{Key: "author", Value: "Zhang San", Op: "=="}}
	result := ApplyMetaFilter(metas, filters, "and")
	if len(result) != 1 {
		t.Errorf("expected 1 doc for ==, got %d: %v", len(result), result)
	}
}

func TestApplyMetaFilter_NotEqualsAlias(t *testing.T) {
	metas := common.MetaData{"author": {"Zhang San": {"doc1"}, "Li Si": {"doc2"}}}
	filters := []MetaFilterCondition{{Key: "author", Value: "Zhang San", Op: "≠"}}
	result := ApplyMetaFilter(metas, filters, "and")
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected [doc2] for ≠, got %v", result)
	}
}

func TestApplyMetaFilter_MultiValueNegativeOperators(t *testing.T) {
	metas := common.MetaData{"tags": {"a": {"doc1"}, "b": {"doc1"}}}
	tests := []MetaFilterCondition{
		{Key: "tags", Value: "a", Op: "≠"},
		{Key: "tags", Value: "a", Op: "not in"},
	}
	for _, condition := range tests {
		result := ApplyMetaFilter(metas, []MetaFilterCondition{condition}, "and")
		if len(result) != 1 || result[0] != "doc1" {
			t.Errorf("operator %q fallback result = %v, want [doc1]", condition.Op, result)
		}
	}
}

func TestApplyMetaFilter_GreaterThan(t *testing.T) {
	metas := common.MetaData{"score": {"85": {"doc1"}, "70": {"doc2"}}}
	filters := []MetaFilterCondition{{Key: "score", Value: "80", Op: ">"}}
	result := ApplyMetaFilter(metas, filters, "and")
	if len(result) != 1 || result[0] != "doc1" {
		t.Errorf("expected [doc1] for >80, got %v", result)
	}
}

func TestApplyMetaFilter_LessThan(t *testing.T) {
	metas := common.MetaData{"score": {"85": {"doc1"}, "70": {"doc2"}}}
	filters := []MetaFilterCondition{{Key: "score", Value: "80", Op: "<"}}
	result := ApplyMetaFilter(metas, filters, "and")
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected [doc2] for <80, got %v", result)
	}
}

func TestApplyMetaFilter_GreaterThanOrEqual(t *testing.T) {
	metas := common.MetaData{"score": {"85": {"doc1"}, "80": {"doc2"}, "70": {"doc3"}}}
	filters := []MetaFilterCondition{{Key: "score", Value: "80", Op: "≥"}}
	result := ApplyMetaFilter(metas, filters, "and")
	if len(result) != 2 {
		t.Errorf("expected 2 docs for ≥80, got %d: %v", len(result), result)
	}
}

func TestApplyMetaFilter_LessThanOrEqual(t *testing.T) {
	metas := common.MetaData{"score": {"85": {"doc1"}, "80": {"doc2"}, "70": {"doc3"}}}
	filters := []MetaFilterCondition{{Key: "score", Value: "80", Op: "≤"}}
	result := ApplyMetaFilter(metas, filters, "and")
	if len(result) != 2 {
		t.Errorf("expected 2 docs for ≤80, got %d: %v", len(result), result)
	}
}

func TestApplyMetaFilter_Empty(t *testing.T) {
	metas := common.MetaData{"status": {"": {"doc1"}, "active": {"doc2"}}}
	filters := []MetaFilterCondition{{Key: "status", Value: "", Op: "empty"}}
	result := ApplyMetaFilter(metas, filters, "and")
	if len(result) != 1 || result[0] != "doc1" {
		t.Errorf("expected [doc1] for empty, got %v", result)
	}
}

func TestApplyMetaFilter_NotEmpty(t *testing.T) {
	metas := common.MetaData{"status": {"": {"doc1"}, "active": {"doc2"}}}
	filters := []MetaFilterCondition{{Key: "status", Value: "", Op: "not empty"}}
	result := ApplyMetaFilter(metas, filters, "and")
	if len(result) != 1 || result[0] != "doc2" {
		t.Errorf("expected [doc2] for not empty, got %v", result)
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

// ApplyMetaDataFilter's outcomes must stay distinguishable: "the metadata could
// not narrow the search" (nil) is not the same answer as "no document matches"
// (["-999"]), because the returned slice is applied as a hard document scope.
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

			got := ApplyMetaDataFilter(t.Context(), filter, metas, "who wrote it?", &ChatModelRef{Model: chatModel}, base, nil)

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

			got := ApplyMetaDataFilter(t.Context(), map[string]interface{}{"method": "auto"}, metas, "who wrote it?", &ChatModelRef{Model: chatModel}, base, nil)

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

		got := ApplyMetaDataFilter(t.Context(), filter, metas, "", nil, base, nil)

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

		got := ApplyMetaDataFilter(t.Context(), filter, metas, "", nil, base, nil)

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
		got := ApplyMetaDataFilter(t.Context(), filter, resumeMetas, "", nil, []string{"doc-1", "doc-2", "doc-3"}, nil)
		if len(got) != 1 || got[0] != "doc-1" {
			t.Fatalf("got %v, want [doc-1] (numeric >= 5 must match 10 and exclude 3.5)", got)
		}
	})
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

// newCapturingFilterModelWithContext is newCapturingFilterModel for a model
// whose resolved metadata declares contextLength; 0 is an unresolved window.
func newCapturingFilterModelWithContext(t *testing.T, contextLength int) (*modelModule.ChatModel, *capturingFilterDriver) {
	t.Helper()
	driver := &capturingFilterDriver{DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{})}
	name := "fake-model"
	return modelModule.NewChatModelWithInfo(driver, &name, &modelModule.APIConfig{}, &modelModule.ModelInfo{ContextLength: contextLength}, ""), driver
}

// bigMetaData returns n distinct values under one key, which is how a real
// high-cardinality metadata key renders into the prompt.
func bigMetaData(n int) common.MetaData {
	values := make(common.MetaValueDocs, n)
	for i := range n {
		values[fmt.Sprintf("value-%06d", i)] = []string{fmt.Sprintf("doc-%06d", i)}
	}
	return common.MetaData{"project": values}
}

// requireTokenCounts skips when the cl100k BPE table is absent: without it
// NumTokensFromString returns 0, every prompt "fits", and a budget assertion
// would be meaningless rather than wrong.
func requireTokenCounts(t *testing.T) {
	t.Helper()
	if tokenizer.NumTokensFromString("hello world") == 0 {
		t.Skip("cl100k BPE table missing; token counts are 0")
	}
}

// The value space is the whole dataset's, so it can exceed the model's context
// on its own. A filter picked from a value list that lost entries is applied as
// a hard document scope, and the model cannot report that it only saw part of
// the metadata -- so no conditions at all, and no model call.
func TestGenMetaFilter_RefusesAnOversizedValueSpace(t *testing.T) {
	requireTokenCounts(t)
	chatModel, driver := newCapturingFilterModelWithContext(t, 256)

	result, err := GenMetaFilter(t.Context(), chatModel, bigMetaData(2000).ValueSpace(), "which project?", nil, nil)
	if err != nil {
		t.Fatalf("GenMetaFilter: %v", err)
	}
	if len(result.Conditions) != 0 || result.Logic != "and" {
		t.Errorf("result: got %+v, want no conditions with logic and", result)
	}
	if driver.calls != 0 {
		t.Errorf("the model was called %d times with a prompt that does not fit its context", driver.calls)
	}
}

// A value space that fits is sent untouched.
func TestGenMetaFilter_SendsAValueSpaceThatFits(t *testing.T) {
	requireTokenCounts(t)
	chatModel, driver := newCapturingFilterModelWithContext(t, 128000)

	metas := common.MetaData{"project": {"alpha": {"doc-1"}, "beta": {"doc-2"}}}
	if _, err := GenMetaFilter(t.Context(), chatModel, metas.ValueSpace(), "which project?", nil, nil); err != nil {
		t.Fatalf("GenMetaFilter: %v", err)
	}
	if driver.calls != 1 {
		t.Fatalf("model calls: got %d, want 1", driver.calls)
	}
	if !strings.Contains(driver.system, "alpha") {
		t.Errorf("the value space did not reach the prompt: %q", driver.system)
	}
}

// A context window that could not be resolved is 0, which must mean
// tokenizer.Fit's 8192 default and NOT "no budget at all".
func TestGenMetaFilter_UnresolvedContextLengthUsesTheDefaultBudget(t *testing.T) {
	requireTokenCounts(t)

	t.Run("under the default budget the prompt is sent", func(t *testing.T) {
		chatModel, driver := newCapturingFilterModelWithContext(t, 0)

		if _, err := GenMetaFilter(t.Context(), chatModel, common.MetaValueSpace{"project": {"alpha"}}, "which project?", nil, nil); err != nil {
			t.Fatalf("GenMetaFilter: %v", err)
		}
		if driver.calls != 1 {
			t.Errorf("model calls: got %d, want 1", driver.calls)
		}
	})

	t.Run("over the default budget the prompt is refused", func(t *testing.T) {
		chatModel, driver := newCapturingFilterModelWithContext(t, 0)
		metas := bigMetaData(4000)
		if got := tokenizer.NumTokensFromString(fmt.Sprint(metas)); got <= 8192 {
			t.Fatalf("fixture is only %d tokens; it must exceed the 8192 default to test the budget", got)
		}

		result, err := GenMetaFilter(t.Context(), chatModel, metas.ValueSpace(), "which project?", nil, nil)
		if err != nil {
			t.Fatalf("GenMetaFilter: %v", err)
		}
		if len(result.Conditions) != 0 {
			t.Errorf("conditions: got %+v, want none", result.Conditions)
		}
		if driver.calls != 0 {
			t.Errorf("the model was called %d times past the default budget", driver.calls)
		}
	})
}

// At the caller, an oversized value space leaves the search unscoped instead
// of narrowing it to nothing.
func TestApplyMetaDataFilter_OversizedValueSpaceLeavesTheSearchUnscoped(t *testing.T) {
	requireTokenCounts(t)
	for _, method := range []string{"auto", "semi_auto"} {
		t.Run(method, func(t *testing.T) {
			chatModel, driver := newCapturingFilterModelWithContext(t, 256)
			filter := map[string]interface{}{"method": method}
			if method == "semi_auto" {
				filter["semi_auto"] = []interface{}{"project"}
			}

			docIDs := ApplyMetaDataFilter(t.Context(), filter, bigMetaData(2000), "which project?", &ChatModelRef{Model: chatModel}, []string{"doc-1"}, nil)

			if driver.calls != 0 {
				t.Errorf("the model was asked to pick from a prompt that does not fit (%d calls)", driver.calls)
			}
			if docIDs != nil {
				t.Errorf("got %v, want nil so retrieval keeps its own document scope", docIDs)
			}
		})
	}
}
