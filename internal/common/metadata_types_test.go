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
	"math"
	"reflect"
	"testing"
)

func TestMetadataValueType(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  string
	}{
		{"nil", nil, ""},
		{"string", "alice", MetadataTypeString},
		{"time", "2026-01-02T03:04:05", MetadataTypeTime},
		{"number int", 42, MetadataTypeNumber},
		{"number float", 1.5, MetadataTypeNumber},
		{"number json", json.Number("7"), MetadataTypeNumber},
		{"bool stays string", true, MetadataTypeString},
		{"list", []any{"a", "b"}, MetadataTypeList},
		{"string list", []string{"a"}, MetadataTypeList},
		{"empty list", []any{}, ""},
		{"map", map[string]any{"a": 1}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := MetadataValueType(tc.value); got != tc.want {
				t.Fatalf("MetadataValueType(%v) = %q, want %q", tc.value, got, tc.want)
			}
		})
	}
}

func TestDeclaredMetadataTypes(t *testing.T) {
	parserConfig := map[string]any{
		"metadata": map[string]any{
			"metadata": []any{
				map[string]any{"key": "author", "type": "string"},
				map[string]any{"key": "year", "type": "number"},
				map[string]any{"key": "untitled"},
				map[string]any{"key": "author", "type": "list"}, // first declaration wins
			},
			"built_in_metadata": []any{
				map[string]any{"key": "tags", "type": "list"},
			},
		},
	}
	got := DeclaredMetadataTypes(parserConfig)
	want := map[string]string{
		"author": MetadataTypeString,
		"year":   MetadataTypeNumber,
		"tags":   MetadataTypeList,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DeclaredMetadataTypes = %#v, want %#v", got, want)
	}
}

func TestDeclaredMetadataTypesReadsExtractorScope(t *testing.T) {
	parserConfig := map[string]any{
		"Extractor:0": map[string]any{
			"metadata": map[string]any{
				"metadata": []any{map[string]any{"key": "year", "type": "number"}},
			},
		},
	}
	if got := DeclaredMetadataTypes(parserConfig)["year"]; got != MetadataTypeNumber {
		t.Fatalf("year type = %q, want number", got)
	}
}

func TestDeclaredMetadataTypesUnknownTypeIsOmitted(t *testing.T) {
	parserConfig := map[string]any{
		"metadata": map[string]any{
			"metadata": []any{map[string]any{"key": "mystery", "type": "object"}},
		},
	}
	if got := DeclaredMetadataTypes(parserConfig); len(got) != 0 {
		t.Fatalf("DeclaredMetadataTypes = %#v, want empty", got)
	}
}

func TestCoerceMetadataValue(t *testing.T) {
	cases := []struct {
		name     string
		value    any
		declared string
		want     any
		ok       bool
	}{
		{"string keeps text", "alice", MetadataTypeString, "alice", true},
		{"string renders a number", 42.0, MetadataTypeString, "42", true},
		{"string rejects a list", []any{"a", "b"}, MetadataTypeString, nil, false},
		{"string rejects empty", "", MetadataTypeString, nil, false},
		{"string rejects a map", map[string]any{"a": 1}, MetadataTypeString, nil, false},
		{"number accepts a numeric string", "42", MetadataTypeNumber, int64(42), true},
		{"number accepts a float string", "1.5", MetadataTypeNumber, 1.5, true},
		{"number keeps a json number", 7.0, MetadataTypeNumber, 7.0, true},
		{"number rejects text", "many", MetadataTypeNumber, nil, false},
		{"number rejects a list", []any{1.0}, MetadataTypeNumber, nil, false},
		// strconv.ParseFloat accepts these spellings, but a JSON store cannot
		// render them: the write would fail (or empty the metadata) after the
		// type check has already passed them.
		{"number rejects NaN text", "NaN", MetadataTypeNumber, nil, false},
		{"number rejects an infinite text", "Inf", MetadataTypeNumber, nil, false},
		{"number rejects negative infinity", "-Inf", MetadataTypeNumber, nil, false},
		{"number rejects a NaN float", math.NaN(), MetadataTypeNumber, nil, false},
		{"number rejects an infinite float", math.Inf(1), MetadataTypeNumber, nil, false},
		{"number rejects a NaN json number", json.Number("NaN"), MetadataTypeNumber, nil, false},
		{"time trims a timestamp", " 2026-01-02T03:04:05 ", MetadataTypeTime, "2026-01-02T03:04:05", true},
		{"time rejects a number", 7.0, MetadataTypeTime, nil, false},
		{"time normalizes a space-separated timestamp", "2026-01-02 03:04:05", MetadataTypeTime, "2026-01-02T03:04:05", true},
		{"time drops the milliseconds", "2026-01-02T03:04:05.678", MetadataTypeTime, "2026-01-02T03:04:05", true},
		{"time converts a zoned timestamp to UTC", "2026-01-02T11:04:05+08:00", MetadataTypeTime, "2026-01-02T03:04:05", true},
		{"time keeps a date", "2026-01-02", MetadataTypeTime, "2026-01-02", true},
		{"time rejects a value no layout matches", "yesterday", MetadataTypeTime, nil, false},
		{"list wraps a scalar", "a", MetadataTypeList, []any{"a"}, true},
		{"list keeps a list", []any{"a", 1.0}, MetadataTypeList, []any{"a", 1.0}, true},
		{"list converts a string list", []string{"a"}, MetadataTypeList, []any{"a"}, true},
		{"list drops empty items", []any{"a", ""}, MetadataTypeList, []any{"a"}, true},
		{"list rejects an empty list", []any{}, MetadataTypeList, nil, false},
		// A blank scalar is wrapped like a list element, so it is refused the
		// same way [""] is instead of storing a list that holds no value.
		{"list rejects an empty scalar", "", MetadataTypeList, nil, false},
		{"list rejects a blank scalar", "  ", MetadataTypeList, nil, false},
		{"list rejects an empty string list", []any{""}, MetadataTypeList, nil, false},
		{"list drops a NaN item", []any{"a", math.NaN()}, MetadataTypeList, []any{"a"}, true},
		{"list rejects a NaN item alone", []any{math.NaN()}, MetadataTypeList, nil, false},
		{"list rejects an infinite scalar", math.Inf(1), MetadataTypeList, nil, false},
		{"list rejects a NaN json number", []any{json.Number("NaN")}, MetadataTypeList, nil, false},
		{"unknown type passes through", "a", "", "a", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := CoerceMetadataValue(tc.value, tc.declared)
			if ok != tc.ok {
				t.Fatalf("CoerceMetadataValue(%v, %q) ok = %v, want %v", tc.value, tc.declared, ok, tc.ok)
			}
			if ok && !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("CoerceMetadataValue(%v, %q) = %#v, want %#v", tc.value, tc.declared, got, tc.want)
			}
		})
	}
}

func TestNormalizeMetadataTimeValue(t *testing.T) {
	// One field must store one shape, because Elasticsearch types a metadata
	// field by the first value it sees: "2024-01-01T10:00:00" is a date there,
	// "2024-01-01 10:00:00" is text.
	cases := []struct {
		name  string
		value string
		want  string
		ok    bool
	}{
		{"date stays a date", "2026-01-02", "2026-01-02", true},
		{"slashes become hyphens", "2026/01/02", "2026-01-02", true},
		{"iso timestamp is kept", "2026-01-02T03:04:05", "2026-01-02T03:04:05", true},
		{"space becomes T", "2026-01-02 03:04:05", "2026-01-02T03:04:05", true},
		{"minutes are padded to seconds", "2026-01-02 03:04", "2026-01-02T03:04:00", true},
		{"fractional seconds are dropped", "2026-01-02T03:04:05.123456789", "2026-01-02T03:04:05", true},
		{"zulu is kept and made UTC", "2026-01-02T03:04:05Z", "2026-01-02T03:04:05", true},
		{"an offset moves to UTC", "2026-01-02T11:04:05+08:00", "2026-01-02T03:04:05", true},
		{"empty is not a time", "   ", "", false},
		{"prose is not a time", "last Tuesday", "", false},
		{"a clock without a date is not a time", "03:04:05", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := NormalizeMetadataTimeValue(tc.value)
			if ok != tc.ok {
				t.Fatalf("NormalizeMetadataTimeValue(%q) ok = %v, want %v", tc.value, ok, tc.ok)
			}
			if ok && got != tc.want {
				t.Fatalf("NormalizeMetadataTimeValue(%q) = %q, want %q", tc.value, got, tc.want)
			}
		})
	}
}

func TestCollapseMetadataListToScalar(t *testing.T) {
	cases := []struct {
		name   string
		value  any
		field  string
		want   any
		wantOK bool
	}{
		{
			name:   "string joins the distinct values",
			value:  []any{"关羽", "张辽", "关羽"},
			field:  MetadataTypeString,
			want:   "关羽, 张辽",
			wantOK: true,
		},
		{
			name:   "number keeps the first number",
			value:  []any{"not a number", "42", 7},
			field:  MetadataTypeNumber,
			want:   int64(42),
			wantOK: true,
		},
		{
			name:   "time keeps the first timestamp",
			value:  []any{"", "2026-01-02T03:04:05"},
			field:  MetadataTypeTime,
			want:   "2026-01-02T03:04:05",
			wantOK: true,
		},
		{
			name:   "list keeps the list",
			value:  []any{"a", "b"},
			field:  MetadataTypeList,
			want:   []any{"a", "b"},
			wantOK: true,
		},
		{
			name:   "scalar passes through the declaration",
			value:  "2024",
			field:  MetadataTypeNumber,
			want:   int64(2024),
			wantOK: true,
		},
		{
			name:   "nothing usable is dropped",
			value:  []any{"  ", ""},
			field:  MetadataTypeString,
			wantOK: false,
		},
		{
			name:   "a blank scalar is not a list holding no value",
			value:  "  ",
			field:  MetadataTypeList,
			wantOK: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := CollapseMetadataListToScalar(tc.value, tc.field)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (got %#v)", ok, tc.wantOK, got)
			}
			if ok && !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("value = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestIsMetadataValueShape(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  bool
	}{
		{"string", "alpha", true},
		{"zero number", 0, true},
		{"false", false, true},
		{"json number", json.Number("12"), true},
		{"scalar list", []any{"a", 1}, true},
		{"empty list", []any{}, true},
		{"string list", []string{"a"}, true},
		{"object", map[string]any{"a": 1}, false},
		{"nested list", []any{[]any{"a"}}, false},
		{"mixed list", []any{"a", map[string]any{}}, false},
		{"null", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsMetadataValueShape(tt.value); got != tt.want {
				t.Fatalf("IsMetadataValueShape(%#v) = %v, want %v", tt.value, got, tt.want)
			}
		})
	}
}

func TestInferMetadataValueTypeKeepsDateLikeTextAsString(t *testing.T) {
	// Inference decides the contract of an undeclared key on its first write, so a
	// text that merely looks like a timestamp must not record a time contract the
	// key's next value could never meet. The observational answer keeps calling it
	// time, which is what the summary and the filter UI read.
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"date only", "2024-01-01", MetadataTypeString},
		{"zoned timestamp", "2024-01-01T10:00:00Z", MetadataTypeString},
		{"spaced timestamp", "2024-01-01 10:00:00", MetadataTypeString},
		{"plain text", "not started", MetadataTypeString},
		{"number", 12.5, MetadataTypeNumber},
		{"number text", "12.5", MetadataTypeString},
		{"list", []any{"a", "b"}, MetadataTypeList},
		{"object", map[string]any{"a": 1}, ""},
		{"null", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := InferMetadataValueType(tt.value); got != tt.want {
				t.Fatalf("InferMetadataValueType(%#v) = %q, want %q", tt.value, got, tt.want)
			}
		})
	}

	if got := MetadataValueType("2024-01-01"); got != MetadataTypeTime {
		t.Fatalf("the observational type of a date-shaped string = %q, want %q", got, MetadataTypeTime)
	}
}
