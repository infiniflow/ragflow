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

package metafilter

import "time"

// FieldKind is how the metadata index mapped one field. The clause for a
// condition follows the field, not the operand: Elasticsearch picks the parser
// from the mapping, so an operand the mapping cannot parse is not a failed
// condition but a failed request - the whole push-down query is rejected and
// the caller falls back to a filter over a capped read.
type FieldKind int

const (
	// FieldKindUnknown is a field the mapping does not answer for, or one two
	// tenant indices type differently. Clauses stay on the `.keyword`
	// sub-field, which accepts any string: a field that is really a date then
	// matches nothing, and that is the value worth defaulting to, because the
	// alternative loses the whole query.
	FieldKindUnknown FieldKind = iota
	// FieldKindDate is `date` or `date_nanos`.
	FieldKindDate
	// FieldKindNumber is any of the numeric types.
	FieldKindNumber
	// FieldKindText is `keyword`, `text` and their relatives.
	FieldKindText
)

// FieldKindResolver reports how one field, by its full path, is indexed.
// FieldKindUnknown is the answer when the mapping is silent.
type FieldKindResolver func(fieldPath string) FieldKind

// KindForIndexedType translates a mapping's field type. Types with no clause of
// their own - booleans, ip, geo, objects - stay unknown, so they keep the
// `.keyword` clause.
func KindForIndexedType(indexedType string) FieldKind {
	switch indexedType {
	case "date", "date_nanos":
		return FieldKindDate
	case "long", "integer", "short", "byte", "double", "float", "half_float", "scaled_float", "unsigned_long":
		return FieldKindNumber
	case "keyword", "text", "constant_keyword", "wildcard", "match_only_text", "search_as_you_type":
		return FieldKindText
	}
	return FieldKindUnknown
}

// TranslatorOption configures a translator.
type TranslatorOption func(*MetaFilterTranslator)

// WithFieldKinds gives the translator the mapping's view of the fields. Without
// it every field is unknown.
func WithFieldKinds(resolver FieldKindResolver) TranslatorOption {
	return func(t *MetaFilterTranslator) { t.kinds = resolver }
}

// dateQueryFormat parses the operand of a date clause, whatever format the
// field itself declares. Dynamic date detection maps a field by the first value
// written to it, so a field whose first value was 2026/04/23 accepts only
// `yyyy/MM/dd`; a range query's own `format` replaces the field's parser for
// the query value alone, and `term` has no equivalent.
const dateQueryFormat = "strict_date_optional_time"

// isCalendarDay reports whether a value is a day the calendar holds, not merely
// one shaped like one. A date field rejects 2026-02-30, and that rejection
// fails the whole request.
func isCalendarDay(value string) bool {
	if !dateRegex.MatchString(value) {
		return false
	}
	_, err := time.Parse("2006-01-02", value)
	return err == nil
}

// dateBound renders one endpoint of a date comparison at full precision.
//
// Elasticsearch parses a bound by filling in the fields the value leaves out,
// with their minima for a lower bound and their maxima for an upper one, so a
// bare 2026-04-23 is the whole of that day and `= 2026-04-23` would also select
// an afternoon timestamp. The in-memory filter this push-down stands in for
// compares a date filter only against stored values that are bare days
// (common.isDate wants exactly ten characters) and rejects every timestamp, so
// the day is the wrong unit here: midnight is. The milliseconds are not
// decoration - a value that stops at the second leaves the nanoseconds to be
// filled in and spans that second.
func dateBound(day string) string {
	return day + "T00:00:00.000"
}

// dateEquals matches one day exactly on a date-typed field.
func dateEquals(fieldPath string, day string) map[string]interface{} {
	bound := dateBound(day)
	return map[string]interface{}{
		"range": map[string]interface{}{
			fieldPath: map[string]interface{}{
				"gte":    bound,
				"lte":    bound,
				"format": dateQueryFormat,
			},
		},
	}
}

// dateCompare compares against one day on a date-typed field.
func dateCompare(fieldPath string, esOp string, day string) map[string]interface{} {
	return map[string]interface{}{
		"range": map[string]interface{}{
			fieldPath: map[string]interface{}{
				esOp:     dateBound(day),
				"format": dateQueryFormat,
			},
		},
	}
}

// keywordTerm matches a string on the `.keyword` sub-field, case-insensitively.
func keywordTerm(fieldPath string, value string) map[string]interface{} {
	return map[string]interface{}{
		"term": map[string]interface{}{
			keywordPath(fieldPath): map[string]interface{}{
				"value":            value,
				"case_insensitive": true,
			},
		},
	}
}
