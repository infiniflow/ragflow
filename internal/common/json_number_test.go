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
	"strings"
	"testing"
)

func TestDecodeJSONWithNumberKeepsLargeIntegersExact(t *testing.T) {
	var decoded map[string]any
	input := `{"id":2032273011357839367,"ids":[4102415999000],"nested":{"n":946656000000}}`
	if err := DecodeJSONWithNumber(strings.NewReader(input), &decoded); err != nil {
		t.Fatalf("DecodeJSONWithNumber: %v", err)
	}
	if got := decoded["id"]; got != json.Number("2032273011357839367") {
		t.Fatalf("id = %#v (%T), want json.Number exact", got, got)
	}
	ids, ok := decoded["ids"].([]any)
	if !ok || len(ids) != 1 || ids[0] != json.Number("4102415999000") {
		t.Fatalf("ids = %#v, want [json.Number(4102415999000)]", decoded["ids"])
	}
	nested, ok := decoded["nested"].(map[string]any)
	if !ok || nested["n"] != json.Number("946656000000") {
		t.Fatalf("nested = %#v, want json.Number(946656000000)", decoded["nested"])
	}
}

func TestUnmarshalJSONWithNumberKeepsLargeIntegersExact(t *testing.T) {
	var decoded map[string]any
	if err := UnmarshalJSONWithNumber([]byte(`{"knowledgeId":2032273011357839367}`), &decoded); err != nil {
		t.Fatalf("UnmarshalJSONWithNumber: %v", err)
	}
	if got := decoded["knowledgeId"]; got != json.Number("2032273011357839367") {
		t.Fatalf("knowledgeId = %#v (%T), want json.Number exact", got, got)
	}
}

func TestMetadataValueStringAvoidsScientificNotation(t *testing.T) {
	tests := []struct {
		name  string
		input any
		want  string
	}{
		{"json number large integer", json.Number("2032273011357839367"), "2032273011357839367"},
		{"json number decimal", json.Number("4102415999000.5"), "4102415999000.5"},
		{"json number trailing zero", json.Number("1.0"), "1"},
		{"json number exponent", json.Number("1e0"), "1"},
		{"json number large exponent", json.Number("4.102415999e12"), "4102415999000"},
		{"json number fraction spellings", json.Number("1.50"), "1.5"},
		{"int64", int64(2032273011357839367), "2032273011357839367"},
		{"uint64", uint64(9007199254740993), "9007199254740993"},
		{"float64 large", float64(4102415999000), "4102415999000"},
		{"float64 fraction", 1.5, "1.5"},
		{"float64 small", 0.0000001, "0.0000001"},
		{"string", "abc", "abc"},
		{"bool", true, "true"},
		{"nil", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MetadataValueString(tt.input); got != tt.want {
				t.Fatalf("MetadataValueString(%#v) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestMetaFilterNumberFieldKeepsLargeIntegerPrecision(t *testing.T) {
	metas := MetaData{
		"knowledgeId": {
			"9007199254740993": {"doc-1"},
			"9007199254740992": {"doc-2"},
		},
	}
	input := &MetaFilterInput{
		Logic: "and",
		Conditions: []MetaCondition{{
			Key:       "knowledgeId",
			Operator:  "=",
			Value:     json.Number("9007199254740993"),
			FieldType: MetadataTypeNumber,
		}},
	}
	got := MetaFilter(metas, input)
	if len(got) != 1 || got[0] != "doc-1" {
		t.Fatalf("MetaFilter = %v, want [doc-1] (float64 would treat both values as equal)", got)
	}

	in := &MetaFilterInput{
		Logic: "and",
		Conditions: []MetaCondition{{
			Key:       "knowledgeId",
			Operator:  "in",
			Value:     []any{json.Number("9007199254740992")},
			FieldType: MetadataTypeNumber,
		}},
	}
	got = MetaFilter(metas, in)
	if len(got) != 1 || got[0] != "doc-2" {
		t.Fatalf("MetaFilter(in) = %v, want [doc-2]", got)
	}
}
