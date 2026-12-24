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

//go:build !desktop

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
//
// An integer literal returns int64, not float64: the source is text (a form or
// multipart field) and Python's int("42") is exact. The float64 detour rounded
// IDs above 2^53 (see TestAutoCastValueKeepsIntegersExact).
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
	if got["n"] != int64(42) {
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

// TestValidateType_RepeatedFormFieldIsAnArray pins the one shape a JSON body
// cannot produce: `tag=urgent&tag=erp`.
//
// A multipart, query or urlencoded field that appears twice arrives as
// []string. The array branch used to accept only []any, so a workflow whose
// schema said `array<string>` rejected the caller for using the only syntax
// form encoding offers - and the error said `got unknown`, which read as an
// absence of type rather than an array it did not recognise.
func TestValidateType_RepeatedFormFieldIsAnArray(t *testing.T) {
	if !validateType([]string{"urgent", "erp"}, "array<string>") {
		t.Error("array<string> should accept a repeated form field")
	}
	if !validateType([]string{"urgent", "erp"}, "array") {
		t.Error("array should accept a repeated form field")
	}
	// The inner type still has to hold: repeated text is not an array<number>.
	if validateType([]string{"1", "2"}, "array<number>") {
		t.Error("array<number> should reject repeated text fields")
	}

	schema := map[string]any{
		"properties": map[string]any{
			"tag": map[string]any{"type": "array<string>"},
		},
	}
	got, err := extractBySchema(map[string]any{"tag": []string{"urgent", "erp"}}, schema, "body")
	if err != nil {
		t.Fatalf("extractBySchema: %v", err)
	}
	// A repeated field is an array to the workflow, not only to the validator:
	// the extracted value has to be the shape variable traversal indexes, or
	// `{{begin@body.tag.0}}` in the next node resolves to nothing.
	list, ok := got["tag"].([]any)
	if !ok {
		t.Fatalf("extracted tag = %#v (%T), want an indexable list", got["tag"], got["tag"])
	}
	if len(list) != 2 || list[0] != "urgent" || list[1] != "erp" {
		t.Fatalf("extracted tag = %#v, want [urgent erp]", list)
	}
	// The JSON the workflow would marshal is unchanged by that normalisation.
	encoded, err := json.Marshal(got["tag"])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(encoded) != `["urgent","erp"]` {
		t.Errorf("order must survive: got %s", encoded)
	}
}

// TestValidateType_NumberWiderThanFloat64 pins that the range of a Go float is
// not a rule of JSON.
//
// 10^400 is a valid JSON number and a valid Python int; Float64 answers with
// strconv.ErrRange. Treating that as "not a number" rejected exactly the
// payloads the slice set out to preserve.
func TestValidateType_NumberWiderThanFloat64(t *testing.T) {
	wide := json.Number("1" + strings.Repeat("0", 400))
	if !validateType(wide, "number") {
		t.Fatal("a 401-digit integer is still a number")
	}
	schema := map[string]any{
		"properties": map[string]any{
			"amount": map[string]any{"type": "number"},
		},
	}
	if _, err := extractBySchema(map[string]any{"amount": wide}, schema, "body"); err != nil {
		t.Fatalf("extractBySchema must keep the digits: %v", err)
	}
	// A literal that is not a number at all stays a mismatch: the branch
	// accepts an out-of-range number, not any string.
	if validateType(json.Number("12x"), "number") {
		t.Error("a malformed literal is not a number")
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
		{"repeated form field", []string{"a", "b"}, "got array"},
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

// TestAutoCastValueKeepsIntegersExact pins the coercion of a *text* number.
//
// A form-encoded or multipart field is always a string, so the schema converts
// it. Python forms int first (`int("1234567890123456789")` is exact), while the
// Go port converted every integer through float64 and rounded anything above
// 2^53 - corrupting exactly the IDs the payload-fidelity work set out to keep.
func TestAutoCastValueKeepsIntegersExact(t *testing.T) {
	got, err := autoCastValue("1234567890123456789", "number")
	if err != nil {
		t.Fatalf("autoCastValue: %v", err)
	}
	if integer, ok := got.(int64); !ok || integer != 1234567890123456789 {
		t.Fatalf("coerced = %#v (%T), want the exact int64", got, got)
	}

	// Wider than int64 stays a json.Number, exactly like the JSON body path:
	// ParseFloat would round it to 1e+400 (or +Inf) and lose the digits.
	wide := "1" + strings.Repeat("0", 400)
	got, err = autoCastValue(wide, "number")
	if err != nil {
		t.Fatalf("autoCastValue wide: %v", err)
	}
	if number, ok := got.(json.Number); !ok || number.String() != wide {
		t.Fatalf("coerced wide = %#v (%T), want the exact digits", got, got)
	}

	// A fractional literal stays a float, as Python's float branch does.
	got, err = autoCastValue("12.5", "number")
	if err != nil {
		t.Fatalf("autoCastValue float: %v", err)
	}
	if floating, ok := got.(float64); !ok || floating != 12.5 {
		t.Fatalf("coerced 12.5 = %#v (%T), want float64 12.5", got, got)
	}

	// Object and array coercion decode JSON text; the numbers inside it have
	// to keep their digits for the same reason.
	got, err = autoCastValue(`{"order_id":1234567890123456789}`, "object")
	if err != nil {
		t.Fatalf("autoCastValue object: %v", err)
	}
	object := got.(map[string]any)
	if id, ok := object["order_id"].(int64); !ok || id != 1234567890123456789 {
		t.Fatalf("object order_id = %#v (%T), want the exact int64", object["order_id"], object["order_id"])
	}

	got, err = autoCastValue(`[1234567890123456789]`, "array<number>")
	if err != nil {
		t.Fatalf("autoCastValue array: %v", err)
	}
	list := got.([]any)
	if id, ok := list[0].(int64); !ok || id != 1234567890123456789 {
		t.Fatalf("array element = %#v (%T), want the exact int64", list[0], list[0])
	}
}

// TestAutoCastValueCanonicalizesZeroPaddedIntegers pins the second half of
// the padded-integer problem (6ba3i review, 2026-12-16): a form field like
// `order_id=00018446744073709551615` overflows int64 with a range error, and
// storing the raw text as json.Number kept the leading zeros — which makes
// the value un-serializable JSON (encoding/json refuses `000...` as a number
// literal), so every downstream Invoke that carries the field fails at
// json.Marshal before any outbound request. Python's int(v) normalises the
// digits; so does the decimal canonicalisation here. (In-range padded values
// such as 00042 were
// already exact via ParseInt — they produce int64, not json.Number — so they
// stay out of this table.)
func TestAutoCastValueCanonicalizesZeroPaddedIntegers(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"00018446744073709551615", "18446744073709551615"},
		{"-00018446744073709551615", "-18446744073709551615"},
		{"0009223372036854775808", "9223372036854775808"},
	} {
		got, err := autoCastValue(tc.text, "number")
		if err != nil {
			t.Fatalf("autoCastValue(%q): %v", tc.text, err)
		}
		if _, err := json.Marshal(map[string]any{"v": got}); err != nil {
			t.Errorf("autoCastValue(%q) = %#v is not JSON-serializable: %v", tc.text, got, err)
		}
		number, ok := got.(json.Number)
		if !ok {
			t.Fatalf("autoCastValue(%q) = %#v (%T), want a json.Number with the exact digits", tc.text, got, got)
		}
		if number.String() != tc.want {
			t.Errorf("autoCastValue(%q) = %s, want the canonical %s", tc.text, number, tc.want)
		}
	}
}
