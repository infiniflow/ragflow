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
	"strconv"
	"strings"
	"time"
)

// The value types a metadata field can carry. A dataset's metadata config
// declares one of these per field (see MetadataFieldDef.Type), and every value
// written under that key - by the extraction pipeline or by a user editing the
// document metadata - is held to it.
const (
	MetadataTypeString = "string"
	MetadataTypeNumber = "number"
	MetadataTypeTime   = "time"
	MetadataTypeList   = "list"
)

// IsMetadataTimeString reports whether s has the timestamp shape of a "time"
// metadata value. The answer is the one NormalizeMetadataTimeValue gives, so a
// value a declared time field accepts is also recognized as a time when it is
// first written: a zone, fractional seconds, a space separator or a bare date
// must not make the first write register the field as text, which no later write
// could undo.
func IsMetadataTimeString(s string) bool {
	_, ok := NormalizeMetadataTimeValue(s)
	return ok
}

// IsMetadataValueType reports whether t names one of the supported metadata
// value types.
func IsMetadataValueType(t string) bool {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case MetadataTypeString, MetadataTypeNumber, MetadataTypeTime, MetadataTypeList:
		return true
	}
	return false
}

// MetadataValueType reports the type of a stored metadata value: "string",
// "number", "time" or "list". It answers "" for values that carry no type
// (nil, an empty list, a map), which callers treat as "unknown" rather than as
// a conflict.
func MetadataValueType(value any) string {
	if value == nil {
		return ""
	}

	switch v := value.(type) {
	case string:
		if IsMetadataTimeString(v) {
			return MetadataTypeTime
		}
		return MetadataTypeString
	case bool:
		// Booleans are stored as the strings "true"/"false" by JSON round-trips
		// on some engines, so they belong to the string family.
		return MetadataTypeString
	case int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64, json.Number:
		return MetadataTypeNumber
	}

	if list, ok := metadataValueList(value); ok && len(list) > 0 {
		return MetadataTypeList
	}
	return ""
}

// InferMetadataValueType reports the type a value gives an UNDECLARED field on
// its first write. It differs from MetadataValueType in one case: a string that
// merely looks like a timestamp is text.
//
// Using the observational answer there would pin the key to a shape the writer
// never declared. A recorded type is a contract no later write can leave: a note
// whose first value happened to be "2024-01-01" would be a time field, and the
// next value a human typed - "not started" - would be refused for good, with no
// API to change a recorded type. A field that really holds dates is declared as
// time (or has its values typed by the declared path), so nothing is lost by
// answering string here - and string accepts every value, which is exactly what
// an unknown key needs.
//
// MetadataValueType keeps the observational answer, which is what the summary
// and the filter UI need for values that are already stored.
func InferMetadataValueType(value any) string {
	if fieldType := MetadataValueType(value); fieldType != MetadataTypeTime {
		return fieldType
	}
	return MetadataTypeString
}

// IsMetadataValueShape reports whether value is a shape a metadata field can
// hold: one scalar, or a list of scalars.
//
// A JSON object is neither. It has no type to be validated against and no
// representation in the store, so a write path that stores it as-is puts a value
// in the field that no type contract covers and no later write can match. A list
// element is one value, so a nested list is not a shape either.
func IsMetadataValueShape(value any) bool {
	if _, ok := metadataScalar(value); ok {
		return true
	}
	list, ok := metadataValueList(value)
	if !ok {
		return false
	}
	for _, item := range list {
		if _, ok := metadataScalar(item); !ok {
			return false
		}
	}
	return true
}

// DeclaredMetadataTypes maps every metadata field the dataset declares to its
// type. Fields declared without a (supported) type are omitted, and a key that
// appears in both the metadata and built_in_metadata lists keeps its first
// declaration, matching DeclaredMetadataFieldsFromParserConfig.
func DeclaredMetadataTypes(parserConfig map[string]any) map[string]string {
	fields := DeclaredMetadataFieldsFromParserConfig(parserConfig)
	if len(fields) == 0 {
		return nil
	}
	out := make(map[string]string, len(fields))
	for _, field := range fields {
		fieldType := strings.ToLower(strings.TrimSpace(field.Type))
		if !IsMetadataValueType(fieldType) {
			continue
		}
		out[field.Key] = fieldType
	}
	return out
}

// metadataTimeLayouts are the shapes a declared time value is accepted in, tried
// in order. dateOnly marks the ones that carry no time of day.
var metadataTimeLayouts = []struct {
	layout   string
	dateOnly bool
}{
	{"2006-01-02", true},
	{"2006/01/02", true},
	{"2006-01-02T15:04:05.999999999", false},
	{"2006-01-02T15:04:05", false},
	{"2006-01-02T15:04", false},
	{"2006-01-02 15:04:05.999999999", false},
	{"2006-01-02 15:04:05", false},
	{"2006-01-02 15:04", false},
	{"2006/01/02 15:04:05", false},
	{"2006/01/02 15:04", false},
}

// NormalizeMetadataTimeValue rewrites a declared time value to the single shape
// the metadata index stores: a date (2006-01-02) or a second-precision local
// timestamp (2006-01-02T15:04:05).
//
// The shape matters because Elasticsearch maps a metadata field by the first
// value it sees, and its dynamic date detection accepts "2024-01-01T10:00:00"
// but not "2024-01-01 10:00:00" - two spellings in one field would leave it
// mapped as text, where range filters compare lexicographically. A timestamp
// carrying a zone is converted to UTC so two spellings of one instant do not
// become two different values. A value no layout matches is rejected, and the
// caller leaves the field without a value rather than storing a shape the field
// cannot hold.
func NormalizeMetadataTimeValue(text string) (string, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", false
	}
	for _, candidate := range metadataTimeLayouts {
		parsed, err := time.Parse(candidate.layout, trimmed)
		if err != nil {
			continue
		}
		if candidate.dateOnly {
			return parsed.Format("2006-01-02"), true
		}
		return parsed.Format("2006-01-02T15:04:05"), true
	}
	if parsed, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return parsed.UTC().Format("2006-01-02T15:04:05"), true
	}
	return "", false
}

// CoerceMetadataValue converts value to the declared type so the same field
// name always stores the same shape across a dataset's documents.
//
// It reports ok=false when the value cannot be represented as declared without
// losing its meaning (a non-numeric string for a number field, a NaN or infinite
// number, a list for a scalar field, a map for a list field, an empty value,
// ...). Callers decide what a failure means: the extraction pipeline drops or
// collapses the value, a manual edit is rejected.
func CoerceMetadataValue(value any, declared string) (any, bool) {
	declared = strings.ToLower(strings.TrimSpace(declared))
	if declared == "" {
		return value, value != nil
	}

	switch declared {
	case MetadataTypeList:
		if value == nil {
			return nil, false
		}
		if list, ok := metadataValueList(value); ok {
			return coerceMetadataList(list)
		}
		scalar, ok := metadataScalar(value)
		if !ok {
			return nil, false
		}
		// The wrapped scalar goes through the same filter as a list element, so
		// an empty scalar is refused like [""] is instead of becoming a
		// one-element list that holds no value.
		return coerceMetadataList([]any{scalar})

	case MetadataTypeNumber:
		if _, isList := metadataValueList(value); isList {
			return nil, false
		}
		scalar, ok := metadataScalar(value)
		if !ok {
			return nil, false
		}
		switch v := scalar.(type) {
		case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
			return v, true
		case float32:
			if !isFiniteMetadataNumber(float64(v)) {
				return nil, false
			}
			return v, true
		case float64:
			if !isFiniteMetadataNumber(v) {
				return nil, false
			}
			return v, true
		case json.Number:
			if i, err := v.Int64(); err == nil {
				return i, true
			}
			if f, err := v.Float64(); err == nil {
				if !isFiniteMetadataNumber(f) {
					return nil, false
				}
				return f, true
			}
			return nil, false
		case string:
			trimmed := strings.TrimSpace(v)
			if trimmed == "" {
				return nil, false
			}
			if i, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
				return i, true
			}
			if f, err := strconv.ParseFloat(trimmed, 64); err == nil {
				if !isFiniteMetadataNumber(f) {
					return nil, false
				}
				return f, true
			}
			return nil, false
		default:
			return nil, false
		}

	case MetadataTypeTime:
		if _, isList := metadataValueList(value); isList {
			return nil, false
		}
		scalar, ok := metadataScalar(value)
		if !ok {
			return nil, false
		}
		text, ok := scalar.(string)
		if !ok {
			return nil, false
		}
		return NormalizeMetadataTimeValue(text)

	default: // MetadataTypeString
		// A scalar field holds one value per document, so a list is rejected: a
		// field name has one type across a dataset. The extraction pipeline
		// collapses a list first; a manual edit is refused.
		if _, isList := metadataValueList(value); isList {
			return nil, false
		}
		scalar, ok := metadataScalar(value)
		if !ok {
			return nil, false
		}
		text := metadataScalarString(scalar)
		if text == "" {
			return nil, false
		}
		return text, true
	}
}

// CollapseMetadataListToScalar is CoerceMetadataValue for a caller that cannot
// choose the shape: the extraction pipeline gets whatever the model returned. A
// list handed to a scalar field is folded (strings joined, number/time take the
// first), and a value the type cannot represent reports ok=false.
func CollapseMetadataListToScalar(value any, declared string) (any, bool) {
	declared = strings.ToLower(strings.TrimSpace(declared))
	list, isList := metadataValueList(value)
	if declared == MetadataTypeList || !isList {
		return CoerceMetadataValue(value, declared)
	}

	switch declared {
	case MetadataTypeNumber, MetadataTypeTime:
		for _, item := range list {
			if scalar, ok := CoerceMetadataValue(item, declared); ok {
				return scalar, true
			}
		}
		return nil, false
	default: // MetadataTypeString
		parts := make([]string, 0, len(list))
		for _, item := range list {
			scalar, ok := CoerceMetadataValue(item, MetadataTypeString)
			if !ok {
				continue
			}
			if text, ok := scalar.(string); ok {
				if text = strings.TrimSpace(text); text != "" {
					parts = append(parts, text)
				}
			}
		}
		if len(parts) == 0 {
			return nil, false
		}
		return strings.Join(Deduplicate(parts), ", "), true
	}
}

// isFiniteMetadataNumber reports whether f is a number a store can render.
// strconv.ParseFloat accepts "NaN", "Inf" and "Infinity", but the JSON encoders
// behind the metadata stores cannot: on Elasticsearch the write fails, and on
// Infinity the encoder is called with the error discarded, so the document's
// whole meta_fields column is emptied. Refusing the value here keeps it out of
// the store instead of failing or erasing a write that already passed the type
// check.
func isFiniteMetadataNumber(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

// coerceMetadataList normalizes every element of a list field to a scalar and
// drops the ones that cannot be represented.
func coerceMetadataList(list []any) (any, bool) {
	out := make([]any, 0, len(list))
	for _, item := range list {
		scalar, ok := metadataScalar(item)
		if !ok {
			continue
		}
		if text, isString := scalar.(string); isString && strings.TrimSpace(text) == "" {
			continue
		}
		if !isRenderableMetadataScalar(scalar) {
			continue
		}
		out = append(out, scalar)
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// isRenderableMetadataScalar reports whether a scalar can be stored. A
// non-finite number is the one scalar the stores cannot hold: it parses as a
// number but no JSON encoder behind them can render it.
func isRenderableMetadataScalar(scalar any) bool {
	switch v := scalar.(type) {
	case float32:
		return isFiniteMetadataNumber(float64(v))
	case float64:
		return isFiniteMetadataNumber(v)
	case json.Number:
		f, err := v.Float64()
		return err == nil && isFiniteMetadataNumber(f)
	}
	return true
}

// metadataScalar accepts the scalar JSON shapes a metadata value may arrive in.
func metadataScalar(value any) (any, bool) {
	switch v := value.(type) {
	case string, bool,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64, json.Number:
		return v, true
	}
	return nil, false
}

// metadataScalarString renders a scalar the way the metadata store would.
func metadataScalarString(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case bool:
		if v {
			return "true"
		}
		return "false"
	case json.Number:
		return v.String()
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32)
	default:
		return strings.TrimSpace(strconv.FormatInt(toInt64(value), 10))
	}
}

func toInt64(value any) int64 {
	switch v := value.(type) {
	case int:
		return int64(v)
	case int8:
		return int64(v)
	case int16:
		return int64(v)
	case int32:
		return int64(v)
	case int64:
		return v
	case uint:
		return int64(v)
	case uint8:
		return int64(v)
	case uint16:
		return int64(v)
	case uint32:
		return int64(v)
	case uint64:
		return int64(v)
	}
	return 0
}

// metadataValueList recognizes the collection shapes metadata values use:
// JSON-decoded []any, typed []string, and named string slices.
func metadataValueList(value any) ([]any, bool) {
	switch list := value.(type) {
	case nil:
		return nil, false
	case []any:
		return list, true
	case []string:
		out := make([]any, 0, len(list))
		for _, item := range list {
			out = append(out, item)
		}
		return out, true
	}
	return nil, false
}

// IsBlankMetadataValue reports whether value carries no value: null, a blank
// string, or a list whose items are all blank (so [""] clears the field like []
// does). Nested lists are followed: [[]] and [[""]] both carry no value. Numbers
// and booleans are values even when they are zero or false.
func IsBlankMetadataValue(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(typed) == ""
	case []any:
		for _, item := range typed {
			if !IsBlankMetadataValue(item) {
				return false
			}
		}
		return true
	case []string:
		for _, item := range typed {
			if strings.TrimSpace(item) != "" {
				return false
			}
		}
		return true
	default:
		return false
	}
}
