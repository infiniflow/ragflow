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
	"testing"
)

func TestCanonicalMetadataNumberBoundsAndCanonicalizes(t *testing.T) {
	valid := []struct {
		input string
		want  string
	}{
		{"1", "1"},
		{"1.0", "1"},
		{"1.50", "1.5"},
		{"1e0", "1"},
		{"1e2", "100"},
		{"1.5e-2", "0.015"},
		{"0.0010", "0.001"},
		{"-0.0", "0"},
		{"2032273011357839367", "2032273011357839367"},
		{"4.102415999e12", "4102415999000"},
		{"9007199254740993", "9007199254740993"},
	}
	for _, tt := range valid {
		got, ok := canonicalMetadataNumber(tt.input)
		if !ok || got != tt.want {
			t.Errorf("canonicalMetadataNumber(%q) = %q (ok=%v), want %q", tt.input, got, ok, tt.want)
		}
	}
	for _, input := range []string{"1e1000000", "1e129", "1e-129", "NaN", "Inf", "1/2", "abc", ""} {
		if got, ok := canonicalMetadataNumber(input); ok {
			t.Errorf("canonicalMetadataNumber(%q) = %q, want rejection", input, got)
		}
	}
}

func TestUnmarshalJSONWithNumberRejectsTrailingData(t *testing.T) {
	cases := []string{
		`{"n":1}junk`,
		`{"n":1}{"m":2}`,
		`{"n":1} 1`,
	}
	for _, input := range cases {
		var out map[string]any
		if err := UnmarshalJSONWithNumber([]byte(input), &out); err == nil {
			t.Errorf("UnmarshalJSONWithNumber(%q) accepted trailing data", input)
		}
	}
	var out map[string]any
	if err := UnmarshalJSONWithNumber([]byte("  {\"n\":1}  \n"), &out); err != nil {
		t.Fatalf("trailing whitespace rejected: %v", err)
	}
	if out["n"] != json.Number("1") {
		t.Fatalf("n = %#v, want json.Number(1)", out["n"])
	}
}

func TestMetaFilterNumericSpellingEquivalence(t *testing.T) {
	metas := MetaData{
		"n": {"1": {"doc-1"}},
	}
	// Filter numeric literals in any equivalent spelling match the canonical
	// bucket, even when the field has no declared type.
	for _, value := range []any{json.Number("1.0"), json.Number("1e0"), 1, int64(1)} {
		input := &MetaFilterInput{Logic: "and", Conditions: []MetaCondition{{Key: "n", Operator: "=", Value: value}}}
		if got := MetaFilter(metas, input); len(got) != 1 || got[0] != "doc-1" {
			t.Errorf("MetaFilter(value=%#v) = %v, want [doc-1]", value, got)
		}
	}
	// A declared string field keeps string semantics.
	input := &MetaFilterInput{Logic: "and", Conditions: []MetaCondition{{
		Key: "n", Operator: "=", Value: "1.0", FieldType: MetadataTypeString,
	}}}
	if got := MetaFilter(metas, input); len(got) != 0 {
		t.Errorf("string field filter \"1.0\" matched numeric bucket: %v", got)
	}
}

func TestMetaFilterHugeExponentIsBounded(t *testing.T) {
	metas := MetaData{"n": {"1": {"doc-1"}}}
	input := &MetaFilterInput{Logic: "and", Conditions: []MetaCondition{{
		Key: "n", Operator: "<", Value: "1e1000000", FieldType: MetadataTypeNumber,
	}}}
	_ = MetaFilter(metas, input)
}
