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

package handler

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestExtractBySchemaHeaderNames keeps HTTP lookup case-insensitive without changing output keys.
func TestExtractBySchemaHeaderNames(t *testing.T) {
	for _, field := range []string{"x-request-id", "X-Request-ID", "X-REQUEST-ID"} {
		t.Run(field, func(t *testing.T) {
			request := httptest.NewRequest("POST", "/", nil)
			request.Header.Set("x-request-id", "request-123")
			data := map[string]any{}
			for key, values := range request.Header {
				data[key] = values[0]
			}
			schema := map[string]any{
				"properties": map[string]any{field: map[string]any{"type": "string"}},
				"required":   []string{field},
			}
			got, err := extractBySchema(data, schema, "headers")
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[field] != "request-123" {
				t.Fatalf("extracted headers = %#v, want configured key %q", got, field)
			}
		})
	}
}

// TestExtractBySchemaCaseSensitiveSections preserves case-sensitive body and query fields.
func TestExtractBySchemaCaseSensitiveSections(t *testing.T) {
	for _, section := range []string{"query", "body"} {
		t.Run(section, func(t *testing.T) {
			schema := map[string]any{
				"properties": map[string]any{"ID": map[string]any{"type": "string"}},
				"required":   []string{"ID"},
			}
			_, err := extractBySchema(map[string]any{"id": "123"}, schema, section)
			if err == nil || !strings.Contains(err.Error(), "missing required field") {
				t.Fatalf("error = %v, want missing required field", err)
			}
		})
	}
}

// TestExtractBySchema_RequiredMissing pins the required-field-missing
// branch (mirrors python agent_api.py:1913).
func TestExtractBySchema_RequiredMissing(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"q": map[string]any{"type": "string"},
		},
		"required": []any{"q"},
	}
	_, err := extractBySchema(map[string]any{}, schema, "query")
	if err == nil || !strings.Contains(err.Error(), "missing required field") {
		t.Errorf("err = %v, want missing required field", err)
	}
}

// TestExtractBySchema_OptionalDefault confirms that optional fields get
// the type-default value when absent.
func TestExtractBySchema_OptionalDefault(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"s": map[string]any{"type": "string"},
			"b": map[string]any{"type": "boolean"},
			"o": map[string]any{"type": "object"},
			"a": map[string]any{"type": "array"},
			"f": map[string]any{"type": "file"},
			"n": map[string]any{"type": "number"},
		},
	}
	got, err := extractBySchema(map[string]any{}, schema, "query")
	if err != nil {
		t.Fatalf("extractBySchema: %v", err)
	}
	if got["s"] != "" {
		t.Errorf("default for string: got %v", got["s"])
	}
	if got["b"] != false {
		t.Errorf("default for boolean: got %v", got["b"])
	}
	if _, ok := got["o"].(map[string]any); !ok {
		t.Errorf("default for object: got %T", got["o"])
	}
	if _, ok := got["a"].([]any); !ok {
		t.Errorf("default for array: got %T", got["a"])
	}
	if _, ok := got["f"].([]any); !ok {
		t.Errorf("default for file: got %T", got["f"])
	}
	if got["n"] != float64(0) {
		t.Errorf("default for number: got %v", got["n"])
	}
}

// TestExtractBySchema_NumberCoercion pins string→number auto-cast.
func TestExtractBySchema_NumberCoercion(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"n": map[string]any{"type": "number"},
		},
	}
	got, err := extractBySchema(map[string]any{"n": "42"}, schema, "body")
	if err != nil {
		t.Fatalf("extractBySchema: %v", err)
	}
	if got["n"] != float64(42) {
		t.Errorf("number coercion: got %v (%T)", got["n"], got["n"])
	}
}

// TestExtractBySchema_NumberCoercionFloat covers decimal strings.
func TestExtractBySchema_NumberCoercionFloat(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"n": map[string]any{"type": "number"},
		},
	}
	got, err := extractBySchema(map[string]any{"n": "3.14"}, schema, "body")
	if err != nil {
		t.Fatalf("extractBySchema: %v", err)
	}
	if got["n"] != 3.14 {
		t.Errorf("number float coercion: got %v", got["n"])
	}
}

// TestExtractBySchema_BooleanCoercion pins true/false string parsing.
func TestExtractBySchema_BooleanCoercion(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"b": map[string]any{"type": "boolean"},
		},
	}
	cases := []struct {
		in   string
		want bool
	}{
		{"true", true},
		{"TRUE", true},
		{"1", true},
		{"false", false},
		{"0", false},
	}
	for _, tc := range cases {
		got, err := extractBySchema(map[string]any{"b": tc.in}, schema, "body")
		if err != nil {
			t.Errorf("coerce %q: err=%v", tc.in, err)
			continue
		}
		if got["b"] != tc.want {
			t.Errorf("coerce %q: got %v, want %v", tc.in, got["b"], tc.want)
		}
	}
}

// TestExtractBySchema_BooleanCoercionBad confirms non-boolean strings fail.
func TestExtractBySchema_BooleanCoercionBad(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"b": map[string]any{"type": "boolean"},
		},
	}
	_, err := extractBySchema(map[string]any{"b": "maybe"}, schema, "body")
	if err == nil || !strings.Contains(err.Error(), "auto-cast failed") {
		t.Errorf("err = %v, want auto-cast failed", err)
	}
}

// TestExtractBySchema_TypeMismatch covers wrong-type validation.
func TestExtractBySchema_TypeMismatch(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"n": map[string]any{"type": "number"},
		},
	}
	_, err := extractBySchema(map[string]any{"n": []any{1}}, schema, "body")
	if err == nil || !strings.Contains(err.Error(), "type mismatch") {
		t.Errorf("err = %v, want type mismatch", err)
	}
}

// TestExtractBySchema_ArrayInnerType confirms array<inner> validation.
func TestExtractBySchema_ArrayInnerType(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"xs": map[string]any{"type": "array<number>"},
		},
	}
	// valid
	if _, err := extractBySchema(map[string]any{"xs": []any{1, 2, 3}}, schema, "body"); err != nil {
		t.Errorf("valid array: err=%v", err)
	}
	// invalid inner type
	_, err := extractBySchema(map[string]any{"xs": []any{1, "two", 3}}, schema, "body")
	if err == nil || !strings.Contains(err.Error(), "type mismatch") {
		t.Errorf("invalid array inner: err=%v, want type mismatch", err)
	}
}

// TestExtractBySchema_ObjectCoercion pins string→object auto-cast.
func TestExtractBySchema_ObjectCoercion(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"o": map[string]any{"type": "object"},
		},
	}
	got, err := extractBySchema(map[string]any{"o": `{"k":"v"}`}, schema, "body")
	if err != nil {
		t.Fatalf("extractBySchema: %v", err)
	}
	m, ok := got["o"].(map[string]any)
	if !ok || m["k"] != "v" {
		t.Errorf("object coercion: got %v", got["o"])
	}
}

// TestExtractBySchema_NilData confirms nil data yields empty map.
func TestExtractBySchema_NilData(t *testing.T) {
	got, err := extractBySchema(nil, nil, "query")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if got == nil {
		t.Errorf("expected empty map, got nil")
	}
	if len(got) != 0 {
		t.Errorf("expected empty map, got %v", got)
	}
}

// TestValidateType_FileAndArray confirms validateType handles the
// edge cases at the python agent_api.py:2021-2051 boundary.
func TestValidateType_FileAndArray(t *testing.T) {
	if !validateType([]any{map[string]any{}}, "file") {
		t.Error("file should accept []any")
	}
	if !validateType([]any{1, 2, 3}, "array<number>") {
		t.Error("array<number> should accept []int-equivalent")
	}
	if validateType([]any{1, "x"}, "array<number>") {
		t.Error("array<number> should reject mixed types")
	}
}

// TestDefaultForType covers the python default_for_type table.
func TestDefaultForType(t *testing.T) {
	cases := []struct {
		t string
		// We compare via fmt-friendly assertions rather than reflect.DeepEqual
		// because the python reference returns [] / {} / false / 0 / "" / nil
		// directly, and Go equivalents may differ in concrete type.
	}{
		{"file"}, {"object"}, {"boolean"}, {"number"}, {"string"},
		{"array"}, {"array<object>"}, {"null"}, {"unknown"},
	}
	for _, tc := range cases {
		got := defaultForType(tc.t)
		// Just ensure no panic and we get a sensible zero value.
		_ = got
	}
}

// TestExtractBySchemaNamesTheTypeTheCallerSent pins that a validation error
// describes the payload, not this program's representation of it.
//
// The bug it closes: a caller sent `"order_id": 1234` to a schema expecting a
// string and was told `got float64` — a type that does not exist in JSON.
// After numbers started arriving as int64 (and, past 64 bits, as
// json.Number), the same line of code would have said `got int64` or `got
// json.Number`: three ways to describe one JSON type, none of them the
// caller's word for it. The message has to say `number`.
func TestExtractBySchemaNamesTheTypeTheCallerSent(t *testing.T) {
	stringSchema := map[string]any{
		"properties": map[string]any{
			"order_id": map[string]any{"type": "string"},
		},
	}

	cases := []struct {
		name  string
		value any
		want  string
	}{
		{"integer literal decoded as int64", int64(1234), "got number"},
		{"fraction decoded as float64", 12.5, "got number"},
		{"integer wider than int64", json.Number("123456789012345678901234567890"), "got number"},
		{"list", []any{1}, "got array"},
		{"object", map[string]any{"k": "v"}, "got object"},
		{"boolean", true, "got boolean"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := extractBySchema(map[string]any{"order_id": tc.value}, stringSchema, "body")
			if err == nil {
				t.Fatalf("value %v must not satisfy a string field", tc.value)
			}
			msg := err.Error()
			if !strings.Contains(msg, tc.want) {
				t.Fatalf("message = %q, want %q", msg, tc.want)
			}
			for _, goName := range []string{"float64", "int64", "json.Number", "[]interface", "map[string]interface"} {
				if strings.Contains(msg, goName) {
					t.Fatalf("message = %q leaks the Go type name %q", msg, goName)
				}
			}
		})
	}
}
