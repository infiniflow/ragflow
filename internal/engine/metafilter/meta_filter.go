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

var dateTimeRegex = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}([T ]\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})?)?$`)

// isDateShaped reports whether s is a date or ISO timestamp Elasticsearch's
// dynamic mapping would index as a date rather than text+keyword.
func isDateShaped(s string) bool {
	return dateRegex.MatchString(s) || dateTimeRegex.MatchString(s)
}

// Same key contract as Infinity: an unidentifiable key cannot be pushed down
// safely on either engine, so both fall back to the in-memory filter.
var keyPattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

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

// Negative operators are rendered here. Whether a field is multi-valued is a
// MySQL type contract, not something the engine knows: the service layer gates
// negative conditions for list/unknown fields before calling us.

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

	var flatClauses []map[string]interface{}
	for _, t := range p.translated {
		clauses := t.ToClauses()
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
}

// NewMetaFilterTranslator creates a new translator
func NewMetaFilterTranslator() *MetaFilterTranslator {
	return &MetaFilterTranslator{prefix: metaFieldsPrefix}
}

func (t *MetaFilterTranslator) fieldName(key string) string {
	return t.prefix + "." + key
}

// Translate translates a single filter dict into ES bool clauses
func (t *MetaFilterTranslator) Translate(flt map[string]interface{}) (*TranslatedFilter, error) {
	op, _ := flt["op"].(string)
	key, _ := flt["key"].(string)
	value := flt["value"]

	if key == "" {
		return nil, &UnsupportedMetaFilterError{Reason: "filter is missing a string key", FilterClause: flt}
	}
	if !keyPattern.MatchString(key) {
		return nil, &UnsupportedMetaFilterError{Reason: "invalid key format (must be identifier-like)", FilterClause: flt}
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

	switch op {
	case "empty":
		return t.translateEmpty(fieldPath), nil
	case "not empty":
		return t.translateNotEmpty(fieldPath), nil
	case "=":
		return t.translateEqual(fieldPath, value, flt), nil
	case "≠":
		return t.translateNotEqual(fieldPath, value, flt), nil
	case ">", "<", "≥", "≤":
		return t.translateRange(fieldPath, op, value, flt), nil
	case "in":
		return t.translateIn(fieldPath, value, flt), nil
	case "not in":
		return t.translateNotIn(fieldPath, value, flt), nil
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

// translateEmpty matches the rows that lack the field or store it blank. It is
// complete only for the rows the index holds: a document with no metadata row
// at all is empty for every key, yet has no row to match. The service layer adds
// those documents on top of the push-down result (see
// service.MetadataService.rowlessDocumentIDs), so the answer it reports covers
// the whole dataset.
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

func (t *MetaFilterTranslator) translateEqual(fieldPath string, value interface{}, flt map[string]interface{}) *TranslatedFilter {
	return &TranslatedFilter{
		Must: []map[string]interface{}{equalClause(fieldPath, value, flt)},
	}
}

func (t *MetaFilterTranslator) translateNotEqual(fieldPath string, value interface{}, flt map[string]interface{}) *TranslatedFilter {
	return &TranslatedFilter{
		Must:    []map[string]interface{}{{"exists": map[string]interface{}{"field": fieldPath}}},
		MustNot: []map[string]interface{}{equalClause(fieldPath, value, flt)},
	}
}

// equalClause builds the exact-match clause. Booleans and date-shaped values
// (declared time fields, or strings Elasticsearch maps as dates dynamically)
// are matched on the field itself: their mapping has no keyword sub-field.
func equalClause(fieldPath string, value interface{}, flt map[string]interface{}) map[string]interface{} {
	if _, ok := value.(bool); ok {
		return map[string]interface{}{"term": map[string]interface{}{fieldPath: value}}
	}
	coerced := coerceScalar(value, flt)
	if s, ok := coerced.(string); ok && (metaFieldTypeFromFilter(flt) == common.MetadataTypeTime || isDateShaped(s)) {
		return map[string]interface{}{"term": map[string]interface{}{fieldPath: s}}
	}
	return termOrMatch(fieldPath, coerced)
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

func (t *MetaFilterTranslator) translateIn(fieldPath string, value interface{}, flt map[string]interface{}) *TranslatedFilter {
	members := csvOrList(value, flt)
	return &TranslatedFilter{
		Must: []map[string]interface{}{termsStringOrNumeric(fieldPath, members, flt)},
	}
}

func (t *MetaFilterTranslator) translateNotIn(fieldPath string, value interface{}, flt map[string]interface{}) *TranslatedFilter {
	members := csvOrList(value, flt)
	return &TranslatedFilter{
		Must:    []map[string]interface{}{{"exists": map[string]interface{}{"field": fieldPath}}},
		MustNot: []map[string]interface{}{termsStringOrNumeric(fieldPath, members, flt)},
	}
}

func (t *MetaFilterTranslator) translateContains(fieldPath string, value interface{}, flt map[string]interface{}) *TranslatedFilter {
	text := coerceString(value, flt)
	return &TranslatedFilter{
		Must: []map[string]interface{}{containsClause(fieldPath, text, flt)},
	}
}

func (t *MetaFilterTranslator) translateNotContains(fieldPath string, value interface{}, flt map[string]interface{}) *TranslatedFilter {
	text := coerceString(value, flt)
	return &TranslatedFilter{
		Must:    []map[string]interface{}{{"exists": map[string]interface{}{"field": fieldPath}}},
		MustNot: []map[string]interface{}{containsClause(fieldPath, text, flt)},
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

// BuildMetaFilterQuery translates filters and renders ES query body
func BuildMetaFilterQuery(filters []map[string]interface{}, logic string, kbIDs []string) (map[string]interface{}, error) {
	plan, err := planPushdown(filters, logic)
	if err != nil {
		return nil, err
	}
	return plan.ToQuery(kbIDs), nil
}

// PlanPushdown translates every filter and builds a composed plan
func planPushdown(filters []map[string]interface{}, logic string) (*MetaFilterPushdownPlan, error) {
	if logic != "and" && logic != "or" {
		return nil, fmt.Errorf("unsupported logic %q", logic)
	}

	translator := NewMetaFilterTranslator()
	plan := &MetaFilterPushdownPlan{Logic: logic}
	for _, flt := range filters {
		translated, err := translator.Translate(flt)
		if err != nil {
			common.Warn("plan_pushdown failed", zap.String("error", err.Error()))
			return nil, err
		}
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
		key, _ := flt["key"].(string)
		if key == "" || !keyPattern.MatchString(key) {
			return false
		}
	}
	return true
}

// ExtractDocIDs extracts doc IDs from ES search response.
//
// A well-formed response with no hits returns a non-nil empty slice so
// callers can distinguish a definitive zero-match result from nil, which
// means the response shape was unusable.
func ExtractDocIDs(esResponse map[string]interface{}) []string {
	hitsRoot, ok := esResponse["hits"].(map[string]interface{})
	if !ok {
		return nil
	}

	rawHits, ok := hitsRoot["hits"].([]interface{})
	if !ok {
		return nil
	}

	if len(rawHits) == 0 {
		return []string{}
	}
	var docIDs []string
	for _, hit := range rawHits {
		hitMap, ok := hit.(map[string]interface{})
		if !ok {
			continue
		}
		docID := ""
		if id, ok := hitMap["_id"].(string); ok {
			docID = id
		} else {
			source, _ := hitMap["_source"].(map[string]interface{})
			if source != nil {
				if id, ok := source["id"].(string); ok {
					docID = id
				} else if docID, ok = source["doc_id"].(string); ok {
					// already set
				}
			}
		}
		if docID != "" {
			docIDs = append(docIDs, docID)
		}
	}

	return docIDs
}

func metaFieldTypeFromFilter(flt map[string]interface{}) string {
	fieldType, _ := flt["field_type"].(string)
	return strings.ToLower(strings.TrimSpace(fieldType))
}

// coerceScalar mirrors ast.literal_eval then str.lower() flow. A declared
// string field must not be coerced to a number: "01" != "1" for strings.
func coerceScalar(value interface{}, flt map[string]interface{}) interface{} {
	if value == nil {
		return nil
	}

	s := strings.TrimSpace(common.MetadataValueString(value))
	switch metaFieldTypeFromFilter(flt) {
	case common.MetadataTypeString:
		return strings.ToLower(s)
	case common.MetadataTypeTime:
		return s
	}
	if dateRegex.MatchString(s) {
		return s
	}
	if number, ok := value.(json.Number); ok {
		return number
	}

	// Try to parse as int first to preserve int vs float distinction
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

	s := strings.TrimSpace(common.MetadataValueString(value))
	switch metaFieldTypeFromFilter(flt) {
	case common.MetadataTypeString:
		return strings.ToLower(s)
	case common.MetadataTypeTime:
		return s
	}
	if dateRegex.MatchString(s) {
		return s
	}
	if number, ok := value.(json.Number); ok {
		return number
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
	s := common.MetadataValueString(value)
	if s == "" {
		return ""
	}
	return s
}

// csvOrList handles in/not in values
func csvOrList(value interface{}, flt map[string]interface{}) []interface{} {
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
					members = append(members, strings.ToLower(trimmed))
				}
			}
		}
	default:
		members = []interface{}{v}
	}

	if len(members) == 0 {
		return nil
	}

	// Normalize strings to lowercase
	result := make([]interface{}, len(members))
	for i, m := range members {
		if s, ok := m.(string); ok {
			result[i] = strings.ToLower(strings.TrimSpace(s))
		} else {
			result[i] = m
		}
	}

	return result
}

// keywordPath returns .keyword sub-field path
func keywordPath(fieldPath string) string {
	return fieldPath + ".keyword"
}

// termOrMatch creates exact-match clause
func termOrMatch(fieldPath string, value interface{}) map[string]interface{} {
	if s, ok := value.(string); ok {
		return map[string]interface{}{
			"term": map[string]interface{}{
				keywordPath(fieldPath): map[string]interface{}{
					"value":            s,
					"case_insensitive": true,
				},
			},
		}
	}
	return map[string]interface{}{
		"term": map[string]interface{}{fieldPath: value},
	}
}

// jsonNumber keeps a member that already is a JSON number as-is.
func jsonNumber(value interface{}) (interface{}, bool) {
	switch value.(type) {
	case json.Number, int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64, float32, float64:
		return value, true
	}
	return nil, false
}

// setMemberNumber returns the numeric value an in/not in member compares with:
// a declared number field parses strings ("01" == "1"), while a JSON number
// stays numeric for every field type.
func setMemberNumber(value interface{}, flt map[string]interface{}) (interface{}, bool) {
	if num, ok := jsonNumber(value); ok {
		return num, true
	}
	if metaFieldTypeFromFilter(flt) != common.MetadataTypeNumber {
		return nil, false
	}
	s := strings.TrimSpace(common.MetadataValueString(value))
	if parsed, err := strconv.ParseInt(s, 10, 64); err == nil {
		return parsed, true
	}
	if parsed, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
		return parsed, true
	}
	return nil, false
}

// setMemberString is the string half of the membership comparison.
func setMemberString(value interface{}) string {
	return strings.ToLower(strings.TrimSpace(common.MetadataValueString(value)))
}

// termsStringOrNumeric builds the in/not in query: numeric fields compare
// numerically, everything else as a string (plus the numeric term when the
// member already is a JSON number).
func termsStringOrNumeric(fieldPath string, members []interface{}, flt map[string]interface{}) map[string]interface{} {
	numberField := metaFieldTypeFromFilter(flt) == common.MetadataTypeNumber

	if numberField {
		numeric := make([]interface{}, 0, len(members))
		allNumeric := true
		for _, m := range members {
			num, ok := setMemberNumber(m, flt)
			if !ok {
				allNumeric = false
				break
			}
			numeric = append(numeric, num)
		}
		if allNumeric {
			return map[string]interface{}{
				"terms": map[string]interface{}{fieldPath: numeric},
			}
		}
	}

	var shouldClauses []map[string]interface{}
	for _, m := range members {
		if _, ok := m.(bool); ok {
			shouldClauses = append(shouldClauses, map[string]interface{}{
				"term": map[string]interface{}{fieldPath: m},
			})
			continue
		}
		num, numeric := setMemberNumber(m, flt)
		if numeric && numberField {
			// A numeric field stores numbers: its string form would not match
			// different digits ("01" vs 1).
			shouldClauses = append(shouldClauses, map[string]interface{}{
				"term": map[string]interface{}{fieldPath: num},
			})
			continue
		}
		text := setMemberString(m)
		if metaFieldTypeFromFilter(flt) == common.MetadataTypeTime || isDateShaped(text) {
			shouldClauses = append(shouldClauses, map[string]interface{}{
				"term": map[string]interface{}{fieldPath: strings.TrimSpace(common.MetadataValueString(m))},
			})
			continue
		}
		shouldClauses = append(shouldClauses, termOrMatch(fieldPath, text))
		if numeric {
			shouldClauses = append(shouldClauses, map[string]interface{}{
				"term": map[string]interface{}{fieldPath: num},
			})
		}
	}

	return map[string]interface{}{
		"bool": map[string]interface{}{
			"should":               shouldClauses,
			"minimum_should_match": 1,
		},
	}
}

// containsClause mirrors metaContainsValue: substring match, except a numeric
// needle on a declared list field matches a whole element ("11" must not match
// 111). Canonical numbers also match the numeric mapping of the array.
func containsClause(fieldPath, text string, flt map[string]interface{}) map[string]interface{} {
	if metaFieldTypeFromFilter(flt) == common.MetadataTypeList && isNumericNeedle(text) {
		keyword := termOrMatch(fieldPath, strings.ToLower(text))
		numeric, canonical := canonicalNumericTerm(text)
		if !canonical {
			return keyword
		}
		return map[string]interface{}{
			"bool": map[string]interface{}{
				"should": []map[string]interface{}{
					keyword,
					{"term": map[string]interface{}{fieldPath: numeric}},
				},
				"minimum_should_match": 1,
			},
		}
	}
	return wildcard(fieldPath, "*"+escapeWildcard(text)+"*")
}

// isNumericNeedle reports whether text looks like a finite number.
func isNumericNeedle(text string) bool {
	num, err := strconv.ParseFloat(text, 64)
	return err == nil && !math.IsNaN(num) && !math.IsInf(num, 0)
}

// canonicalNumericTerm returns text as a number only when text already prints
// that way, so "01" or "1.0" never match a numeric member through this path.
func canonicalNumericTerm(text string) (interface{}, bool) {
	if text == "" {
		return nil, false
	}
	if intVal, err := strconv.ParseInt(text, 10, 64); err == nil {
		return intVal, strconv.FormatInt(intVal, 10) == text
	}
	floatVal, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(floatVal) || math.IsInf(floatVal, 0) {
		return nil, false
	}
	return floatVal, strconv.FormatFloat(floatVal, 'f', -1, 64) == text
}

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
