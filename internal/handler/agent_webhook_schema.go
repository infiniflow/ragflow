//go:build !desktop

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

// Webhook schema helpers.
//
// Required fields must be present; optional fields get a type-based default.
// Type coercion runs before validation. Header names are matched without
// regard to case, while query and body fields use their exact names.
//
// Edge cases preserved:
//   - "file" type maps to []any (a list of parsed file descriptors).
//   - "array" accepts a JSON-decoded list, and a repeated form field ([]string);
//     "array<inner>" validates each element against `inner`.
//   - "object" must decode to map[string]any.
//   - Empty data sections yield an empty map (NOT nil) so downstream
//     components can index without a nil check.

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// defaultForType returns the schema-default value for the given type
// token. Mirrors python's `default_for_type` at agent_api.py:1939-1955.
//
// Special cases:
//   - "file"        → []any{} (a list, the python empty list)
//   - "object"      → map[string]any{} (a dict)
//   - "boolean"     → false
//   - "number"      → 0 (float64 to match python's int/float unification)
//   - "string"      → ""
//   - "array"/"array<...>" → []any{}
//   - "null"        → nil
//   - anything else → nil
func defaultForType(t string) any {
	switch t {
	case "file":
		return []any{}
	case "object":
		return map[string]any{}
	case "boolean":
		return false
	case "number":
		return float64(0)
	case "string":
		return ""
	case "null":
		return nil
	}
	if strings.HasPrefix(t, "array") {
		return []any{}
	}
	return nil
}

// autoCastValue mirrors python's auto_cast_value at agent_api.py:1957-2016.
// It accepts already-decoded values unchanged and converts string values
// to the schema-expected type when possible.
//
// Returns an error when conversion is impossible (e.g. "abc" → number).
func autoCastValue(value any, expectedType string) (any, error) {
	if _, isString := value.(string); !isString {
		// Non-string values are passed through unchanged; the Python
		// reference only converts when the source is a string.
		return value, nil
	}
	v := strings.TrimSpace(value.(string))
	switch expectedType {
	case "boolean":
		switch strings.ToLower(v) {
		case "true", "1":
			return true, nil
		case "false", "0":
			return false, nil
		}
		return nil, fmt.Errorf("cannot convert %q to boolean", value)
	case "number":
		// Python tries int first, then float. In Go strconv.Atoi handles
		// int; for float we fall back to ParseFloat. Negative integers
		// must be supported (the python `v[1:].isdigit()` guard does
		// that).
		//
		// The integer branch must not go through float64: a form field is
		// text, so `order_id=1234567890123456789` is converted here, and
		// float64 rounds anything above 2^53 - an ID the caller sent exactly
		// reached the canvas as ...56800. Python's int(v) is exact, so this
		// returns int64, and a literal wider than int64 stays json.Number
		// instead of overflowing into +Inf.
		if v != "" && (v[0] == '-' && len(v) > 1 || v[0] >= '0' && v[0] <= '9') {
			// Try int first (no fractional part, no exponent).
			if !strings.ContainsAny(v, ".eE") {
				integer, err := strconv.ParseInt(v, 10, 64)
				if err == nil {
					return integer, nil
				}
				var numErr *strconv.NumError
				if errors.As(err, &numErr) && errors.Is(numErr.Err, strconv.ErrRange) {
					// Beyond int64. Keep it as a json.Number, but canonicalise
					// first: a zero-padded literal (`0001844...`) is NOT valid
					// JSON — encoding/json refuses the leading zeros — so an
					// Invoke that carries the field died at json.Marshal before
					// any outbound request. Python's int(v) normalises the
					// digits; so does the decimal canonicalisation here.
					if canonical, ok := canonicalizeDecimalLiteral(v); ok {
						return json.Number(canonical), nil
					}
					return json.Number(v), nil
				}
			}
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, fmt.Errorf("cannot convert %q to number", value)
		}
		return f, nil
	case "object":
		// Decode with UseNumber: an object carried as text (`{"a":1}{...}`)
		// has the same digit problem as the body itself, so the numbers inside
		// it are normalised to the Python model instead of float64.
		var parsed map[string]any
		if err := decodeJSONPreservingNumbers([]byte(v), &parsed); err != nil {
			return nil, fmt.Errorf("cannot convert %q to object", value)
		}
		return normalizeJSONNumbers(parsed), nil
	}
	if strings.HasPrefix(expectedType, "array") {
		var parsed []any
		if err := decodeJSONPreservingNumbers([]byte(v), &parsed); err != nil {
			return nil, fmt.Errorf("cannot convert %q to array", value)
		}
		return normalizeJSONNumbers(parsed), nil
	}
	// "string" / "file" / unknown — return as-is (matching the python
	// passthrough branches at the bottom of auto_cast_value).
	return value, nil
}

// canonicalizeDecimalLiteral strips leading zeros from an integer literal so
// it is valid JSON (`0001844...` → `1844...`), preserving the sign. It returns
// ok=false when the text is not pure digits after the optional sign, in which
// case the caller keeps the raw literal.
func canonicalizeDecimalLiteral(text string) (string, bool) {
	digits := strings.TrimPrefix(text, "-")
	if digits == "" {
		return "", false
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return "", false
		}
	}
	canonical := strings.TrimLeft(digits, "0")
	if canonical == "" {
		canonical = "0"
	}
	if strings.HasPrefix(text, "-") {
		canonical = "-" + canonical
	}
	return canonical, true
}

// validateType mirrors python's validate_type at agent_api.py:2019-2051.
// It returns true when `value` is structurally compatible with type `t`.
// Unknown types pass through (python parity: agent_api.py:2051).
func validateType(value any, t string) bool {
	if t == "" {
		return true
	}
	switch t {
	case "file":
		_, ok := value.([]any)
		return ok
	case "string":
		_, ok := value.(string)
		return ok
	case "number":
		switch value.(type) {
		case int, int32, int64, float32, float64:
			return true
		case json.Number:
			// An integer literal wider than int64 stays json.Number through
			// normalizeJSONNumbers so its digits survive (Python's int is
			// arbitrary precision). It is still a number.
			//
			// Float64 has a range, the literal may not: 10^400 overflows and
			// comes back as strconv.ErrRange. That is a *range* complaint,
			// not a syntax one - the digits are a perfectly good JSON number
			// and Python accepts them - so it must not turn into a type
			// mismatch. Anything else (a literal that is not a number at all)
			// stays a mismatch.
			if _, err := value.(json.Number).Float64(); err != nil {
				var numErr *strconv.NumError
				return errors.As(err, &numErr) && errors.Is(numErr.Err, strconv.ErrRange)
			}
			return true
		}
		return false
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "null":
		return value == nil
	}
	if strings.HasPrefix(t, "array") {
		list, ok := asAnyList(value)
		if !ok {
			return false
		}
		// array<string> / array<number> / array<object>: validate each
		// element against the inner type when <...> is present.
		if open := strings.Index(t, "<"); open >= 0 {
			if close := strings.Index(t[open:], ">"); close > 0 {
				inner := t[open+1 : open+close]
				if inner == "" {
					return true
				}
				for _, item := range list {
					if !validateType(item, inner) {
						return false
					}
				}
			}
		}
		return true
	}
	// Unknown type — pass through (python parity at line 2051).
	return true
}

// asAnyList accepts every representation of a JSON array that reaches
// validateType: the decoded `[]any`, and the `[]string` that *repeated form
// fields* produce. A multipart body, a query string and a urlencoded body all
// allow `tag=urgent&tag=erp`; each of them arrives here as []string, so a
// schema that says `array<string>` has to accept it - otherwise the field is
// rejected for the one thing the caller did that JSON itself cannot do.
func asAnyList(value any) ([]any, bool) {
	switch list := value.(type) {
	case []any:
		return list, true
	case []string:
		out := make([]any, len(list))
		for i, item := range list {
			out[i] = item
		}
		return out, true
	}
	return nil, false
}

// jsonTypeName names a decoded JSON value with the type names JSON itself
// uses, so validation errors read like the payload the caller sent.
//
// The mapping matters because the same JSON "number" arrives here as int64,
// float64 or json.Number depending on how it was written and how wide it is;
// reporting any of those Go names tells the caller nothing they can act on.
func jsonTypeName(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return "number"
	case json.Number:
		return "number"
	case []any, []string:
		return "array"
	case map[string]any:
		return "object"
	}
	return "unknown"
}

// extractBySchema mirrors python's extract_by_schema at agent_api.py:1896-1936.
//
// Behaviour:
//   - `data` may be nil; treated as empty map.
//   - For each property in schema.properties:
//   - if required and missing → error
//   - if missing (optional) → use defaultForType(prop.type)
//   - if present → autoCastValue then validateType; mismatch raises
//   - returns the cleaned map; nil `data` returns an empty map (NOT nil).
func extractBySchema(data map[string]any, schema map[string]any, name string) (map[string]any, error) {
	if data == nil {
		data = map[string]any{}
	}
	if schema == nil {
		schema = map[string]any{}
	}
	// HTTP header names are case-insensitive; retain the schema's spelling
	// in the output so downstream references keep their configured keys.
	if name == "headers" {
		headers := make(map[string]any, len(data))
		for key, value := range data {
			headers[strings.ToLower(key)] = value
		}
		data = headers
	}

	props, _ := schema["properties"].(map[string]any)
	required := stringSlice(schema["required"])

	out := map[string]any{}

	for field, rawSchema := range props {
		fieldSchema, _ := rawSchema.(map[string]any)
		fieldType, _ := fieldSchema["type"].(string)
		lookupKey := field
		if name == "headers" {
			lookupKey = strings.ToLower(field)
		}
		raw, present := data[lookupKey]

		// 1. Required field missing → error (python agent_api.py:1913).
		isRequired := slices.Contains(required, field)
		if isRequired && !present {
			return nil, fmt.Errorf("%s missing required field: %s", name, field)
		}

		// 2. Optional → default value.
		if !present {
			out[field] = defaultForType(fieldType)
			continue
		}

		// 3. Auto cast (only matters for string→typed; pass-through otherwise).
		casted, err := autoCastValue(raw, fieldType)
		if err != nil {
			return nil, fmt.Errorf("%s.%s auto-cast failed: %w", name, field, err)
		}

		// 4. Type validation.
		if !validateType(casted, fieldType) {
			// Name the type the *caller* sent, not the Go one. `%T` printed
			// float64/int64/json.Number for what JSON calls a number, so a
			// caller who sent `"order_id": 1234` and a schema expecting a
			// string was told "got float64" — a type that does not exist in
			// JSON, and after the number-fidelity change it could also read
			// "got int64" or "got json.Number". The message has to describe
			// the payload, not this program's representation of it.
			return nil, fmt.Errorf(
				"%s.%s type mismatch: expected %s, got %s",
				name, field, fieldType, jsonTypeName(casted),
			)
		}

		// 5. One representation for an array. A repeated form field arrives as
		// []string while a JSON body's array arrives as []any, and downstream
		// variable traversal indexes []any only: `{{begin@body.tag.0}}` over a
		// []string finds nothing and the node that reads it fails with
		// "Can't find variable", even though validation just accepted the
		// field. The payload is a JSON document whichever media type carried
		// it, so normalise here, at the boundary, instead of teaching every
		// reader a second list type.
		if strings.HasPrefix(fieldType, "array") {
			if list, ok := asAnyList(casted); ok {
				casted = list
			}
		}
		out[field] = casted
	}
	return out, nil
}

// stringSlice accepts either a []string or []any for the schema's
// `required` field. Mirrors the python list-or-tuple-or-set union
// handling at agent_api.py:1788-1798.
func stringSlice(v any) []string {
	switch s := v.(type) {
	case []string:
		return s
	case []any:
		out := make([]string, 0, len(s))
		for _, item := range s {
			if str, ok := item.(string); ok {
				out = append(out, str)
			}
		}
		return out
	}
	return nil
}
