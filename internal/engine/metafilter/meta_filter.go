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
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"ragflow/internal/common"

	"go.uber.org/zap"
)

// Field prefix in the doc-metadata index
const metaFieldsPrefix = "meta_fields"

// Date pattern for YYYY-MM-DD
var dateRegex = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// Supported operators
var supportedOperators = map[string]bool{
	"=":            true,
	"≠":            true,
	">":            true,
	"<":            true,
	"≥":            true,
	"≤":            true,
	"in":           true,
	"not in":       true,
	"contains":     true,
	"not contains": true,
	"start with":   true,
	"end with":     true,
	"empty":        true,
	"not empty":    true,
}

// Range operators mapping
var rangeOps = map[string]string{
	">": "gt",
	"<": "lt",
	"≥": "gte",
	"≤": "lte",
}

// Negative operators unsafe for multi-valued fields
var multivalueUnsafeNegativeOps = map[string]bool{
	"≠":      true,
	"not in": true,
}

// UnsupportedMetaFilterError is raised when a filter cannot be expressed as ES DSL
type UnsupportedMetaFilterError struct {
	Reason       string
	FilterClause map[string]interface{}
}

func (e *UnsupportedMetaFilterError) Error() string {
	return e.Reason
}

// TranslatedFilter represents a single filter rendered as ES bool clauses
type TranslatedFilter struct {
	Must    []map[string]interface{}
	MustNot []map[string]interface{}

	// name is how the index reports that this branch matched a hit, set when
	// the plan is built. storedDate is the stored value this branch's verdict
	// has to be checked against, set only for a date range pinned to an
	// instant: see stored_date.go.
	name       string
	storedDate *storedDateCheck
}

// ToClauses converts to ES clauses
func (f *TranslatedFilter) ToClauses() []map[string]interface{} {
	if len(f.Must) == 0 && len(f.MustNot) == 0 {
		return []map[string]interface{}{}
	}
	if len(f.MustNot) == 0 {
		if len(f.Must) == 1 {
			return []map[string]interface{}{f.Must[0]}
		}
		return []map[string]interface{}{{"bool": map[string]interface{}{"must": f.Must}}}
	}
	return []map[string]interface{}{{"bool": map[string]interface{}{"must": f.Must, "must_not": f.MustNot}}}
}

// MetaFilterPushdownPlan represents composed ES bool query body
type MetaFilterPushdownPlan struct {
	Logic      string
	translated []*TranslatedFilter
}

// IsEmpty returns true if plan has no filters
func (p *MetaFilterPushdownPlan) IsEmpty() bool {
	return len(p.translated) == 0
}

// ToQuery renders the full ES query body scoped to given KB IDs
func (p *MetaFilterPushdownPlan) ToQuery(kbIDs []string) map[string]interface{} {
	kbClause := map[string]interface{}{"terms": map[string]interface{}{"kb_id": kbIDs}}

	if p.IsEmpty() {
		return map[string]interface{}{
			"query": map[string]interface{}{
				"bool": map[string]interface{}{
					"filter": []map[string]interface{}{kbClause},
				},
			},
		}
	}

	// The branches are named only when a verdict has to be checked against a
	// stored value: naming them always would change every push-down query for
	// the sake of the one case that reads the hits back.
	named := p.needsStoredDates()
	var flatClauses []map[string]interface{}
	for _, t := range p.translated {
		clauses := t.ToClauses()
		if named && len(clauses) > 0 {
			// One bool per branch, whatever the clause inside is: `_name` sits
			// in a different place in every query type, and a branch the index
			// cannot name is a branch whose verdict cannot be corrected.
			clauses = []map[string]interface{}{{"bool": map[string]interface{}{
				"_name":  t.name,
				"filter": clauses,
			}}}
		}
		flatClauses = append(flatClauses, clauses...)
	}

	var inner map[string]interface{}
	if p.Logic == "or" {
		inner = map[string]interface{}{
			"bool": map[string]interface{}{
				"should":               flatClauses,
				"minimum_should_match": 1,
			},
		}
	} else {
		inner = map[string]interface{}{
			"bool": map[string]interface{}{
				"must": flatClauses,
			},
		}
	}

	return map[string]interface{}{
		"query": map[string]interface{}{
			"bool": map[string]interface{}{
				"filter": []map[string]interface{}{kbClause, inner},
			},
		},
	}
}

// MetaFilterTranslator translates filter clauses to ES DSL
type MetaFilterTranslator struct {
	prefix string
	kinds  FieldKindResolver
}

// NewMetaFilterTranslator creates a new translator
func NewMetaFilterTranslator(options ...TranslatorOption) *MetaFilterTranslator {
	t := &MetaFilterTranslator{prefix: metaFieldsPrefix}
	for _, option := range options {
		option(t)
	}
	return t
}

func (t *MetaFilterTranslator) fieldName(key string) string {
	return t.prefix + "." + key
}

// kindOf is how the index mapped a field, unknown when nobody told us.
func (t *MetaFilterTranslator) kindOf(fieldPath string) FieldKind {
	if t.kinds == nil {
		return FieldKindUnknown
	}
	return t.kinds(fieldPath)
}

// Translate translates a single filter dict into ES bool clauses
func (t *MetaFilterTranslator) Translate(flt map[string]interface{}) (*TranslatedFilter, error) {
	op, _ := flt["op"].(string)
	key, _ := flt["key"].(string)
	value := flt["value"]

	if key == "" {
		return nil, &UnsupportedMetaFilterError{Reason: "filter is missing a string key", FilterClause: flt}
	}
	if !supportedOperators[op] {
		return nil, &UnsupportedMetaFilterError{Reason: fmt.Sprintf("unknown operator %q", op), FilterClause: flt}
	}
	if op != "empty" && op != "not empty" {
		switch v := value.(type) {
		case nil:
			return nil, &UnsupportedMetaFilterError{Reason: fmt.Sprintf("operator %q requires a value", op), FilterClause: flt}
		case string:
			if strings.TrimSpace(v) == "" {
				return nil, &UnsupportedMetaFilterError{Reason: fmt.Sprintf("operator %q requires a non-empty value", op), FilterClause: flt}
			}
		case []interface{}:
			if len(v) == 0 {
				return nil, &UnsupportedMetaFilterError{Reason: fmt.Sprintf("operator %q requires at least one value", op), FilterClause: flt}
			}
		}
	}

	fieldPath := t.fieldName(key)
	kind := t.kindOf(fieldPath)
	if exactMatchOps[op] && conditionHoldsACalendarDay(flt, op) {
		switch {
		case kind == FieldKindUnknown:
			// Any clause we could build here looks definitive and is a guess:
			// on `.keyword` a date-typed field matches nothing, on the field
			// itself a numeric one fails the whole request, and a field two
			// indices type differently answers for one of them and silently
			// drops the other's documents.
			return nil, decline("field %s holds a calendar day but its type is unknown", fieldPath)
		case kind == FieldKindDate && negatedOps[op]:
			// A date field indexes an instant, so a stored 2026-04-23T00:00:00
			// is the same point as the day and is excluded with it - while the
			// in-memory filter, which compares a day only against a stored
			// day, keeps that document. Excluding too much cannot be repaired
			// after the search: the document never reaches us.
			return nil, decline("%s on a date field %s cannot exclude a day without excluding that day's midnight", op, fieldPath)
		}
	}

	switch op {
	case "empty":
		return t.translateEmpty(fieldPath), nil
	case "not empty":
		return t.translateNotEmpty(fieldPath), nil
	case "=":
		return t.translateEqual(fieldPath, value, flt, kind), nil
	case "≠":
		return t.translateNotEqual(fieldPath, value, flt, kind), nil
	case ">", "<", "≥", "≤":
		return t.translateRange(fieldPath, op, value, flt), nil
	case "in":
		return t.translateIn(fieldPath, value, flt, kind), nil
	case "not in":
		return t.translateNotIn(fieldPath, value, flt, kind), nil
	case "contains":
		return t.translateContains(fieldPath, value, flt), nil
	case "not contains":
		return t.translateNotContains(fieldPath, value, flt), nil
	case "start with":
		return t.translateStartWith(fieldPath, value, flt), nil
	case "end with":
		return t.translateEndWith(fieldPath, value, flt), nil
	}

	return nil, &UnsupportedMetaFilterError{Reason: fmt.Sprintf("no handler for operator %q", op), FilterClause: flt}
}

func (t *MetaFilterTranslator) translateEmpty(fieldPath string) *TranslatedFilter {
	keywordPath := keywordPath(fieldPath)
	return &TranslatedFilter{
		Must: []map[string]interface{}{
			{
				"bool": map[string]interface{}{
					"should": []map[string]interface{}{
						{"bool": map[string]interface{}{"must_not": []map[string]interface{}{{"exists": map[string]interface{}{"field": fieldPath}}}}},
						{"term": map[string]interface{}{keywordPath: ""}},
					},
					"minimum_should_match": 1,
				},
			},
		},
	}
}

func (t *MetaFilterTranslator) translateNotEmpty(fieldPath string) *TranslatedFilter {
	keywordPath := keywordPath(fieldPath)
	return &TranslatedFilter{
		Must:    []map[string]interface{}{{"exists": map[string]interface{}{"field": fieldPath}}},
		MustNot: []map[string]interface{}{{"term": map[string]interface{}{keywordPath: ""}}},
	}
}

func (t *MetaFilterTranslator) translateEqual(fieldPath string, value interface{}, flt map[string]interface{}, kind FieldKind) *TranslatedFilter {
	coerced := coerceScalar(value, flt)
	translated := &TranslatedFilter{
		Must: []map[string]interface{}{termOrMatch(fieldPath, coerced, kind)},
	}
	if _, pinned := pointRangeDay(coerced, kind); pinned {
		translated.storedDate = &storedDateCheck{fieldPath: fieldPath, values: comparableTexts(coerced)}
	}
	return translated
}

func (t *MetaFilterTranslator) translateNotEqual(fieldPath string, value interface{}, flt map[string]interface{}, kind FieldKind) *TranslatedFilter {
	coerced := coerceScalar(value, flt)
	return &TranslatedFilter{
		Must:    []map[string]interface{}{{"exists": map[string]interface{}{"field": fieldPath}}},
		MustNot: []map[string]interface{}{termOrMatch(fieldPath, coerced, kind)},
	}
}

func (t *MetaFilterTranslator) translateRange(fieldPath string, op string, value interface{}, flt map[string]interface{}) *TranslatedFilter {
	coerced := coerceRangeValue(value, flt)
	sqlOp := rangeOps[op]
	return &TranslatedFilter{
		Must: []map[string]interface{}{
			{"exists": map[string]interface{}{"field": fieldPath}},
			{"range": map[string]interface{}{fieldPath: map[string]interface{}{sqlOp: coerced}}},
		},
	}
}

func (t *MetaFilterTranslator) translateIn(fieldPath string, value interface{}, flt map[string]interface{}, kind FieldKind) *TranslatedFilter {
	members := csvOrList(value, flt)
	translated := &TranslatedFilter{
		Must: []map[string]interface{}{termsStringOrNumeric(fieldPath, members, kind)},
	}
	// A member pinned to an instant is what makes the clause select more than
	// the condition asks for, but every member is a value that satisfies it:
	// a document storing this day's midnight is selected by the day's range
	// and named by the membership, and the in-memory filter keeps it.
	var pinned bool
	var values []string
	for _, member := range namedMembers(value) {
		if _, isDay := pointRangeDay(member, kind); isDay {
			pinned = true
		}
		values = append(values, comparableTexts(member)...)
	}
	if pinned {
		translated.storedDate = &storedDateCheck{fieldPath: fieldPath, values: values}
	}
	return translated
}

func (t *MetaFilterTranslator) translateNotIn(fieldPath string, value interface{}, flt map[string]interface{}, kind FieldKind) *TranslatedFilter {
	members := csvOrList(value, flt)
	return &TranslatedFilter{
		Must:    []map[string]interface{}{{"exists": map[string]interface{}{"field": fieldPath}}},
		MustNot: []map[string]interface{}{termsStringOrNumeric(fieldPath, members, kind)},
	}
}

func (t *MetaFilterTranslator) translateContains(fieldPath string, value interface{}, flt map[string]interface{}) *TranslatedFilter {
	text := coerceString(value, flt)
	return &TranslatedFilter{
		Must: []map[string]interface{}{wildcard(fieldPath, "*"+escapeWildcard(text)+"*")},
	}
}

func (t *MetaFilterTranslator) translateNotContains(fieldPath string, value interface{}, flt map[string]interface{}) *TranslatedFilter {
	text := coerceString(value, flt)
	return &TranslatedFilter{
		Must:    []map[string]interface{}{{"exists": map[string]interface{}{"field": fieldPath}}},
		MustNot: []map[string]interface{}{wildcard(fieldPath, "*"+escapeWildcard(text)+"*")},
	}
}

func (t *MetaFilterTranslator) translateStartWith(fieldPath string, value interface{}, flt map[string]interface{}) *TranslatedFilter {
	text := coerceString(value, flt)
	keywordPath := keywordPath(fieldPath)
	return &TranslatedFilter{
		Must: []map[string]interface{}{
			{"prefix": map[string]interface{}{keywordPath: map[string]interface{}{"value": text, "case_insensitive": true}}},
		},
	}
}

func (t *MetaFilterTranslator) translateEndWith(fieldPath string, value interface{}, flt map[string]interface{}) *TranslatedFilter {
	text := coerceString(value, flt)
	return &TranslatedFilter{
		Must: []map[string]interface{}{wildcard(fieldPath, "*"+escapeWildcard(text))},
	}
}

// PlanPushdown translates every filter and builds a composed plan. The plan
// renders the query, names the fields the search has to return and reads the
// hits back, so a caller cannot render one and read the other.
func PlanPushdown(filters []map[string]interface{}, logic string, options ...TranslatorOption) (*MetaFilterPushdownPlan, error) {
	if logic != "and" && logic != "or" {
		return nil, fmt.Errorf("unsupported logic %q", logic)
	}

	translator := NewMetaFilterTranslator(options...)
	plan := &MetaFilterPushdownPlan{Logic: logic}
	for _, flt := range filters {
		translated, err := translator.Translate(flt)
		if err != nil {
			// A decline is a decision, not a failure: the caller logs it and
			// falls back.
			if !errors.Is(err, ErrPushdownDeclined) {
				common.Warn("plan_pushdown failed", zap.String("error", err.Error()))
			}
			return nil, err
		}
		translated.name = branchName(len(plan.translated))
		plan.translated = append(plan.translated, translated)
	}
	return plan, nil
}

// IsPushdownSupported checks if all filters can be pushed down
func IsPushdownSupported(filters []map[string]interface{}) bool {
	for _, flt := range filters {
		op, _ := flt["op"].(string)
		if !supportedOperators[op] {
			return false
		}
		if multivalueUnsafeNegativeOps[op] {
			return false
		}
		key, _ := flt["key"].(string)
		if key == "" {
			return false
		}
	}
	return true
}

// ExtractDocIDs extracts doc IDs from ES search response
func ExtractDocIDs(esResponse map[string]interface{}) []string {
	var docIDs []string
	for _, hit := range searchHits(esResponse) {
		if docID := docIDOfHit(hit); docID != "" {
			docIDs = append(docIDs, docID)
		}
	}
	return docIDs
}

// searchHits is the hit list of a search response, empty when the response has
// none.
func searchHits(response map[string]interface{}) []map[string]interface{} {
	hitsRoot, ok := response["hits"].(map[string]interface{})
	if !ok {
		return nil
	}
	rawHits, ok := hitsRoot["hits"].([]interface{})
	if !ok {
		return nil
	}
	hits := make([]map[string]interface{}, 0, len(rawHits))
	for _, hit := range rawHits {
		if hitMap, ok := hit.(map[string]interface{}); ok {
			hits = append(hits, hitMap)
		}
	}
	return hits
}

// docIDOfHit is the document id of one hit: the index's own id, or the id the
// document stores, which is what a search that returns only `_source` has.
func docIDOfHit(hit map[string]interface{}) string {
	if id, ok := hit["_id"].(string); ok {
		return id
	}
	source, _ := hit["_source"].(map[string]interface{})
	if source == nil {
		return ""
	}
	if id, ok := source["id"].(string); ok {
		return id
	}
	id, _ := source["doc_id"].(string)
	return id
}

// coerceScalar mirrors ast.literal_eval then str.lower() flow
func coerceScalar(value interface{}, flt map[string]interface{}) interface{} {
	if value == nil {
		return nil
	}

	s := strings.TrimSpace(fmt.Sprintf("%v", value))
	if dateRegex.MatchString(s) {
		return s
	}

	// Try to parse as int first (like Python's ast.literal_eval preserves int vs float)
	if parsed, err := strconv.ParseInt(s, 10, 64); err == nil {
		return parsed
	}
	if parsed, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
		return parsed
	}

	// It's a string - lower case it
	return strings.ToLower(s)
}

// coerceRangeValue handles range comparison values
func coerceRangeValue(value interface{}, flt map[string]interface{}) interface{} {
	if value == nil {
		return nil
	}

	s := strings.TrimSpace(fmt.Sprintf("%v", value))
	if dateRegex.MatchString(s) {
		return s
	}

	// Preserve integer boundaries before trying floating-point values.
	if parsed, err := strconv.ParseInt(s, 10, 64); err == nil {
		return parsed
	}

	// Try to parse as number
	if parsed, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
		return parsed
	}

	return s
}

// coerceString ensures value is a non-empty string
func coerceString(value interface{}, flt map[string]interface{}) string {
	if value == nil {
		return ""
	}
	s := fmt.Sprintf("%v", value)
	if s == "" {
		return ""
	}
	return s
}

// csvOrList handles in/not in values
func csvOrList(value interface{}, flt map[string]interface{}) []interface{} {
	members := namedMembers(value)
	if len(members) == 0 {
		return nil
	}

	// Normalize strings to lowercase
	result := make([]interface{}, len(members))
	for i, m := range members {
		if s, ok := m.(string); ok {
			result[i] = strings.ToLower(s)
		} else {
			result[i] = m
		}
	}

	return result
}

// namedMembers are a membership's members as the condition spelled them, read
// from a list, a JSON array or a comma-separated string. csvOrList lowercases
// what it returns, for terms that are matched case-insensitively anyway; a
// stored value is compared against the spelling instead, because the
// in-memory filter's membership test is case-sensitive.
func namedMembers(value interface{}) []interface{} {
	if value == nil {
		return nil
	}

	var members []interface{}

	switch v := value.(type) {
	case []interface{}:
		members = v
	case string:
		// Try to parse as JSON array or split by comma
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			// JSON array - parse it
			parsed := parseJSONArray(trimmed)
			if parsed != nil {
				members = parsed
			}
		} else {
			// Comma-separated
			parts := strings.SplitSeq(v, ",")
			for p := range parts {
				trimmed := strings.TrimSpace(p)
				if trimmed != "" {
					members = append(members, trimmed)
				}
			}
		}
	default:
		members = []interface{}{v}
	}

	// A new slice: the list may be the caller's own filter value, which this
	// must not rewrite.
	spelled := make([]interface{}, len(members))
	for i, m := range members {
		if s, ok := m.(string); ok {
			spelled[i] = strings.TrimSpace(s)
			continue
		}
		spelled[i] = m
	}
	return spelled
}

// keywordPath returns .keyword sub-field path
func keywordPath(fieldPath string) string {
	return fieldPath + ".keyword"
}

// termOrMatch matches a value exactly, on the sub-field that can parse it.
//
// A string normally goes to `.keyword`, case-insensitively. A date-typed field
// has no `.keyword` sub-field, so a day is compared on the field itself, where
// it has to be rendered as an instant: see dateEquals. Every other kind keeps
// the `.keyword` clause, which matches nothing on a numeric or date field and
// so leaves the condition unsatisfied instead of leaving the request rejected.
func termOrMatch(fieldPath string, value interface{}, kind FieldKind) map[string]interface{} {
	s, ok := value.(string)
	if !ok {
		return map[string]interface{}{
			"term": map[string]interface{}{fieldPath: value},
		}
	}
	if day, pinned := pointRangeDay(s, kind); pinned {
		return dateEquals(fieldPath, day)
	}
	return keywordTerm(fieldPath, s)
}

// termsStringOrNumeric matches any of the members.
func termsStringOrNumeric(fieldPath string, members []interface{}, kind FieldKind) map[string]interface{} {
	allNumeric := true
	for _, m := range members {
		if _, ok := m.(string); ok {
			allNumeric = false
			break
		}
	}

	if allNumeric {
		return map[string]interface{}{
			"terms": map[string]interface{}{fieldPath: members},
		}
	}

	var shouldClauses []map[string]interface{}
	for _, m := range members {
		shouldClauses = append(shouldClauses, termOrMatch(fieldPath, m, kind))
	}

	return map[string]interface{}{
		"bool": map[string]interface{}{
			"should":               shouldClauses,
			"minimum_should_match": 1,
		},
	}
}

// wildcard creates wildcard query
func wildcard(fieldPath string, pattern string) map[string]interface{} {
	return map[string]interface{}{
		"wildcard": map[string]interface{}{
			keywordPath(fieldPath): map[string]interface{}{
				"value":            pattern,
				"case_insensitive": true,
			},
		},
	}
}

// escapeWildcard escapes wildcard metacharacters
func escapeWildcard(text string) string {
	text = strings.ReplaceAll(text, "\\", "\\\\")
	text = strings.ReplaceAll(text, "*", "\\*")
	text = strings.ReplaceAll(text, "?", "\\?")
	return text
}

// parseJSONArray parses a simple JSON array string
func parseJSONArray(s string) []interface{} {
	// Remove brackets
	s = strings.TrimSpace(s)
	if len(s) < 2 {
		return nil
	}
	s = s[1 : len(s)-1]

	var result []interface{}
	parts := splitJSONParts(s)
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if len(p) >= 2 {
			if p[0] == '"' && p[len(p)-1] == '"' {
				var decoded string
				if err := json.Unmarshal([]byte(p), &decoded); err == nil {
					result = append(result, decoded)
					continue
				}
				// Not a valid JSON string (e.g. an unknown escape such as `\D`): use the text between the quotes.
				p = p[1 : len(p)-1]
			} else if p[0] == '\'' && p[len(p)-1] == '\'' {
				p = p[1 : len(p)-1]
			}
		}
		result = append(result, p)
	}
	return result
}

// splitJSONParts splits JSON array parts. It tracks the actual quote
// character that opened the current quoted region so a double-quoted
// string isn't terminated by a stray single quote inside it (e.g. an
// apostrophe) and a single-quoted string isn't split by a comma inside
// a double-quoted neighbour. Naive `inQuote = !inQuote` was wrong on
// both counts.
//
// Quotes preceded by an odd number of backslashes are treated as
// escaped literals (JSON `\"` / `\'`) so the comma inside a string like
// `"a\"b,c"` doesn't trigger a spurious split.
func splitJSONParts(s string) []string {
	var parts []string
	var current strings.Builder
	var quoteChar rune
	depth := 0

	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		if c == '\'' || c == '"' {
			// Inside a quoted string, count the consecutive backslashes
			// immediately before this rune. An odd count means this
			// quote is escaped (e.g. JSON `\"`); an even count (incl. 0)
			// means it really does toggle the quote state.
			if quoteChar != 0 {
				bs := 0
				for j := i - 1; j >= 0 && runes[j] == '\\'; j-- {
					bs++
				}
				if bs%2 == 1 {
					current.WriteRune(c)
					continue
				}
			}
			if quoteChar == 0 {
				quoteChar = c
			} else if c == quoteChar {
				quoteChar = 0
			}
			current.WriteRune(c)
			continue
		}
		switch c {
		case '[', '{':
			if quoteChar == 0 {
				depth++
			}
			current.WriteRune(c)
		case ']', '}':
			if quoteChar == 0 {
				depth--
			}
			current.WriteRune(c)
		case ',':
			if quoteChar == 0 && depth == 0 {
				parts = append(parts, current.String())
				current.Reset()
			} else {
				current.WriteRune(c)
			}
		default:
			current.WriteRune(c)
		}
	}

	if current.Len() > 0 {
		parts = append(parts, current.String())
	}

	return parts
}
