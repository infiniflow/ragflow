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

import (
	"errors"
	"fmt"
	"time"
)

// FieldKind is how the metadata index mapped one field. The clause for a
// condition follows the field, not the operand: Elasticsearch picks the parser
// from the mapping, so the same operand means different things on different
// fields, and getting it wrong does not fail that one condition. A day sent to
// a numeric field fails the whole request (`all shards failed`, which costs the
// other branch of an OR too); a day sent to a `.keyword` sub-field of a date
// field matches nothing at all; and a day sent as an instant to a field another
// index types as text is compared as text there, so that index contributes no
// hits and nobody is told.
type FieldKind int

const (
	// FieldKindUnknown is a field nobody could type: the mapping was not read,
	// or two indices of the query type it differently and one query serves
	// them all. Clauses stay on the `.keyword` sub-field, which accepts any
	// string, so an ordinary filter still pushes down; a condition whose
	// answer depends on the type declines instead - see FieldsNeedingMapping.
	FieldKindUnknown FieldKind = iota
	// FieldKindAbsent is a field no index in the query maps at all. Dynamic
	// mapping adds a field when the first value is written to it, so no
	// document holds a value for this one: a clause that matches nothing is
	// not a guess but the answer.
	FieldKindAbsent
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

// ErrPushdownDeclined says the push-down cannot answer this filter, not that
// the filter is wrong. The caller falls back to the in-memory filter, which
// reads the stored values and so needs neither the mapping nor a day/instant
// distinction. Declining costs a capped read; answering wrongly costs the
// documents, and the caller takes any non-nil result as definitive.
var ErrPushdownDeclined = errors.New("metafilter: push-down declined")

// decline builds an ErrPushdownDeclined carrying why, for the log.
func decline(format string, args ...interface{}) error {
	return fmt.Errorf("%w: "+format, append([]interface{}{ErrPushdownDeclined}, args...)...)
}

// exactMatchOps are the operators that compare a value for equality. They are
// the operators whose clause has to follow the mapping: a day handed to a
// date-typed field is an instant, while the same day on a `.keyword` sub-field
// is text, and the two select different documents.
var exactMatchOps = map[string]bool{"=": true, "≠": true, "in": true, "not in": true}

// negatedOps exclude what they match, so a clause that is too wide removes
// documents the filter keeps.
var negatedOps = map[string]bool{"≠": true, "not in": true}

// setOps compare against a list of members.
var setOps = map[string]bool{"in": true, "not in": true}

// FieldsNeedingMapping lists the field paths whose mapping decides the answer:
// a condition comparing a calendar day for equality or membership. Every other
// condition is translated the same way whatever the mapping says, so a caller
// that gets an empty list can push down without reading the mapping at all -
// and must, since requiring it would make an ordinary filter fall back to a
// capped read whenever the mapping cannot be read.
func FieldsNeedingMapping(filters []map[string]interface{}) []string {
	var paths []string
	seen := make(map[string]bool)
	for _, flt := range filters {
		op, _ := flt["op"].(string)
		if !exactMatchOps[op] {
			continue
		}
		key, _ := flt["key"].(string)
		if key == "" || !conditionHoldsACalendarDay(flt, op) {
			continue
		}
		path := metaFieldsPrefix + "." + key
		if !seen[path] {
			seen[path] = true
			paths = append(paths, path)
		}
	}
	return paths
}

// conditionHoldsACalendarDay reports whether any operand of the condition is a
// day the calendar holds, read the same way the translator reads it.
func conditionHoldsACalendarDay(flt map[string]interface{}, op string) bool {
	value := flt["value"]
	if op == "in" || op == "not in" {
		for _, member := range csvOrList(value, flt) {
			if s, ok := member.(string); ok && isCalendarDay(s) {
				return true
			}
		}
		return false
	}
	s, ok := coerceScalar(value, flt).(string)
	return ok && isCalendarDay(s)
}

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
