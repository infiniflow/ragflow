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
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// MetaCondition represents a single parsed filter condition.
type MetaCondition struct {
	Operator  string      // "=", "≠", ">", "<", "≥", "≤", "contains", "not contains", "in", "not in", "start with", "end with", "empty", "not empty"
	Key       string      // metadata field name
	Value     interface{} // comparison value
	FieldType string      // declared field type from MySQL/parser_config; empty means unknown
}

// MetaValueDocs maps a metadata field value to the document IDs that have that value.
// Example: {"Zhang San": ["doc1", "doc2"], "Li Si": ["doc3"]}
type MetaValueDocs map[string][]string

// MetaData maps a metadata field name to its value→documents mapping.
// Example: {"author": {"Zhang San": ["doc1"]}, "year": {"2024": ["doc1", "doc2"]}}
type MetaData map[string]MetaValueDocs

// DocIDs returns every document present in a value bucket. Callers that already
// have an explicit retrieval scope should pass that scope to MetaFilterInput;
// this is the universe to use when only flattened metadata is available.
func (m MetaData) DocIDs() []string {
	seen := make(map[string]struct{})
	for _, values := range m {
		for _, ids := range values {
			for _, id := range ids {
				seen[id] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	return out
}

// MetaFilterInput groups filter conditions with their logic operator.
type MetaFilterInput struct {
	Conditions []MetaCondition
	Logic      string // "and" | "or"
	// DocIDs is the document universe empty/not-empty are evaluated against.
	// Engine push-down treats a missing key, "" and "[]" as empty, while the
	// flattened metadata drops blank values; without the universe the in-memory
	// fallback cannot see documents that lack the key. nil keeps the legacy
	// bucket-only behaviour for callers that have no document scope.
	DocIDs []string
}

// operatorMapping translates Python-style operators to internal symbols.
var operatorMapping = map[string]string{
	"is":          "=",
	"not is":      "≠",
	">=":          "≥",
	"<=":          "≤",
	"!=":          "≠",
	"==":          "=",
	"contain":     "contains",
	"not contain": "not contains",
}

// ParseAndConvert converts raw API conditions into MetaFilterInput.
// Equivalent to Python: meta_filter(metas, convert_conditions(cond), cond.get("logic"))
func ParseAndConvert(metadataCondition map[string]interface{}) *MetaFilterInput {
	if metadataCondition == nil {
		return nil
	}

	logic, _ := metadataCondition["logic"].(string)
	if logic == "" {
		logic = "and"
	}

	rawConditions, ok := metadataCondition["conditions"].([]interface{})
	if !ok || len(rawConditions) == 0 {
		return nil
	}

	var conditions []MetaCondition
	for _, raw := range rawConditions {
		cond, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		name, _ := cond["name"].(string)
		if name == "" {
			name, _ = cond["key"].(string) // OpenAI API metadata_condition uses "key"
		}
		if name == "" {
			continue
		}
		op, _ := cond["comparison_operator"].(string)
		if op == "" {
			op, _ = cond["operator"].(string) // OpenAI API uses "operator"
		}
		op = convertOperator(op)
		value := cond["value"]
		if op == "in" || op == "not in" {
			value = splitSetValue(value)
		}
		conditions = append(conditions, MetaCondition{
			Operator: op,
			Key:      name,
			Value:    value,
		})
	}

	if len(conditions) == 0 {
		return nil
	}

	return &MetaFilterInput{
		Conditions: conditions,
		Logic:      logic,
	}
}

// splitSetValue turns the documented string form of an "in" / "not in" value
// ("a,b") into the list filterSet expects, trimming spaces and dropping empty
// items. Lists and non-string values are returned unchanged. A string with no
// items ("", " , ") returns nil, which filterSet treats as matching nothing, so
// a blank "not in" value cannot select every document.
func splitSetValue(value interface{}) interface{} {
	s, ok := value.(string)
	if !ok {
		return value
	}
	parts := strings.Split(s, ",")
	list := make([]interface{}, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			list = append(list, t)
		}
	}
	if len(list) == 0 {
		return nil
	}
	return list
}

// convertOperator translates operator aliases to their canonical form.

func convertOperator(op string) string {
	if mapped, exists := operatorMapping[op]; exists {
		return mapped
	}
	return op
}

// NormalizeOperator is the exported equivalent of convertOperator.
func NormalizeOperator(op string) string { return convertOperator(op) }

// MetaConditionError reports the first condition that cannot be normalized.
type MetaConditionError struct {
	Index     int
	Condition MetaCondition
	Reason    string
}

func (e *MetaConditionError) Error() string {
	if e == nil {
		return ""
	}
	if e.Index >= 0 {
		return fmt.Sprintf("metadata condition %d: %s", e.Index+1, e.Reason)
	}
	return e.Reason
}

var canonicalMetaOperators = map[string]bool{
	"=": true, "≠": true, ">": true, "<": true, "≥": true, "≤": true,
	"in": true, "not in": true,
	"contains": true, "not contains": true,
	"start with": true, "end with": true,
	"empty": true, "not empty": true,
}

var metaSetOperators = map[string]bool{"in": true, "not in": true}
var metaEmptyOperators = map[string]bool{"empty": true, "not empty": true}
var metaTextOperators = map[string]bool{
	"contains": true, "not contains": true,
	"start with": true, "end with": true,
}
var metaEqualityOperators = map[string]bool{"=": true, "≠": true}
var metaRangeOperators = map[string]bool{
	">": true, "<": true, "≥": true, "≤": true,
}

// NormalizeMetaConditions validates operator/value shapes and rewrites the
// equality operators that carry a collection into their set-membership form.
// fieldTypes is keyed by metadata key; an absent or unknown type only disables
// type-specific validation, value-shape validation still applies.
func NormalizeMetaConditions(conditions []MetaCondition, fieldTypes map[string]string) ([]MetaCondition, error) {
	normalized := make([]MetaCondition, 0, len(conditions))
	for i, condition := range conditions {
		out, err := normalizeMetaCondition(condition, fieldTypes)
		if err != nil {
			return nil, &MetaConditionError{Index: i, Condition: condition, Reason: err.Error()}
		}
		normalized = append(normalized, out)
	}
	return normalized, nil
}

// MetaConditionsFromMaps converts the {key, op, value} shape used by agent
// tools into the common condition shape.
func MetaConditionsFromMaps(filters []map[string]any) []MetaCondition {
	out := make([]MetaCondition, 0, len(filters))
	for _, filter := range filters {
		key, _ := filter["key"].(string)
		op, _ := filter["op"].(string)
		out = append(out, MetaCondition{Key: key, Operator: NormalizeOperator(op), Value: filter["value"]})
	}
	return out
}

// MetaConditionMaps converts common conditions back to the {key, op, value}
// shape consumed by engine push-down.
func MetaConditionMaps(conditions []MetaCondition) []map[string]any {
	out := make([]map[string]any, 0, len(conditions))
	for _, condition := range conditions {
		out = append(out, map[string]any{
			"key":        condition.Key,
			"op":         condition.Operator,
			"value":      condition.Value,
			"field_type": condition.FieldType,
		})
	}
	return out
}

// MetaConditionsNeedDocUniverse reports whether any condition is `empty` or
// `not empty`, the only operators that read MetaFilterInput.DocIDs.
func MetaConditionsNeedDocUniverse(conditions []MetaCondition) bool {
	for _, condition := range conditions {
		switch NormalizeOperator(condition.Operator) {
		case "empty", "not empty":
			return true
		}
	}
	return false
}

// MetadataConditionNeedsDocUniverse is MetaConditionsNeedDocUniverse for the raw
// API metadata_condition shape.
func MetadataConditionNeedsDocUniverse(metadataCondition map[string]interface{}) bool {
	input := ParseAndConvert(metadataCondition)
	return input != nil && MetaConditionsNeedDocUniverse(input.Conditions)
}

func normalizeMetaCondition(condition MetaCondition, fieldTypes map[string]string) (MetaCondition, error) {
	condition.Operator = NormalizeOperator(condition.Operator)
	if strings.TrimSpace(condition.Key) == "" {
		return condition, fmt.Errorf("key is required")
	}
	if !canonicalMetaOperators[condition.Operator] {
		// Unknown operators keep their existing downstream behavior (no match).
		return condition, nil
	}

	fieldType := strings.ToLower(fieldTypes[condition.Key])
	condition.FieldType = fieldType

	if metaEmptyOperators[condition.Operator] {
		condition.Value = nil
		return condition, nil
	}
	if condition.Value == nil {
		return condition, fmt.Errorf("operator %q requires a value", condition.Operator)
	}
	if metaSetOperators[condition.Operator] {
		members, err := normalizeMetaSetValue(condition.Value)
		if err != nil {
			return condition, err
		}
		condition.Value = members
		return condition, nil
	}

	if metaEqualityOperators[condition.Operator] && fieldType == MetadataTypeList {
		members, ok := metaListValue(condition.Value)
		if !ok {
			if !isMetaScalarValue(condition.Value) {
				return condition, fmt.Errorf("operator %q requires a scalar value", condition.Operator)
			}
			members = []interface{}{condition.Value}
		}
		if len(members) == 0 {
			return condition, fmt.Errorf("operator %q requires at least one value", condition.Operator)
		}
		if condition.Operator == "=" {
			condition.Operator = "in"
		} else {
			condition.Operator = "not in"
		}
		condition.Value = members
		return condition, nil
	}

	if members, ok := metaListValue(condition.Value); ok {
		if metaEqualityOperators[condition.Operator] && fieldType != "" {
			if condition.Operator == "=" {
				condition.Operator = "in"
			} else {
				condition.Operator = "not in"
			}
			condition.Value = members
			return condition, nil
		}
		return condition, fmt.Errorf("operator %q requires a scalar value", condition.Operator)
	}
	if !isMetaScalarValue(condition.Value) {
		return condition, fmt.Errorf("operator %q requires a scalar value", condition.Operator)
	}

	switch fieldType {
	case MetadataTypeList:
		if metaRangeOperators[condition.Operator] || condition.Operator == "start with" || condition.Operator == "end with" {
			return condition, fmt.Errorf("operator %q is not supported for a list field", condition.Operator)
		}
	case MetadataTypeNumber, MetadataTypeTime:
		if metaTextOperators[condition.Operator] {
			return condition, fmt.Errorf("operator %q is not supported for a %s field", condition.Operator, fieldType)
		}
	}

	if metaTextOperators[condition.Operator] {
		text := strings.TrimSpace(MetadataValueString(condition.Value))
		if text == "" {
			return condition, fmt.Errorf("operator %q requires a non-empty value", condition.Operator)
		}
		condition.Value = text
	}
	return condition, nil
}

func normalizeMetaSetValue(value interface{}) ([]interface{}, error) {
	members, ok := metaListValue(value)
	if !ok {
		if text, isString := value.(string); isString {
			members, ok = metaListValue(splitSetValue(text))
		}
	}
	if !ok || len(members) == 0 {
		return nil, fmt.Errorf("set operator requires at least one value")
	}
	for _, member := range members {
		if !isMetaScalarValue(member) {
			return nil, fmt.Errorf("set operator requires scalar members")
		}
	}
	return members, nil
}

func metaListValue(value interface{}) ([]interface{}, bool) {
	switch items := value.(type) {
	case []interface{}:
		return items, true
	case []string:
		out := make([]interface{}, len(items))
		for i, item := range items {
			out[i] = item
		}
		return out, true
	case []float64:
		out := make([]interface{}, len(items))
		for i, item := range items {
			out[i] = item
		}
		return out, true
	case []int:
		out := make([]interface{}, len(items))
		for i, item := range items {
			out[i] = item
		}
		return out, true
	default:
		return nil, false
	}
}

func isMetaScalarValue(value interface{}) bool {
	switch value.(type) {
	case string, bool, int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64, float32, float64, json.Number:
		return true
	default:
		return false
	}
}

// NormalizeMetaLogic returns "or" for any spelling of it and "and" for everything else: the filter also picks the
// documents of batch updates, so an unknown value must not widen it.
func NormalizeMetaLogic(logic string) string {
	if strings.EqualFold(strings.TrimSpace(logic), "or") {
		return "or"
	}
	return "and"
}

// MetaFilter applies filter conditions against metadata and returns matching doc IDs.
func MetaFilter(metas MetaData, input *MetaFilterInput) []string {
	if input == nil || len(input.Conditions) == 0 {
		return nil
	}

	logic := NormalizeMetaLogic(input.Logic)

	var docIDs *map[string]struct{}
	vacuousAll := false

	for _, f := range input.Conditions {
		op := NormalizeOperator(f.Operator)
		v2docs, ok := metas[f.Key]

		var matched []string
		switch {
		case (op == "empty" || op == "not empty") && input.DocIDs != nil:
			matched = filterEmptyWithUniverse(v2docs, op, input.DocIDs)
		case !ok:
			switch {
			case op == "empty":
				// A key absent from every metadata row is empty for every document.
				// Under AND it is a no-op; under OR it makes the whole filter match.
				if logic == "or" {
					return nil
				}
				vacuousAll = true
			case logic == "and":
				return []string{}
			}
			continue
		default:
			matched = filterOut(v2docs, op, f.Value, f.FieldType)
		}

		if docIDs == nil {
			s := make(map[string]struct{}, len(matched))
			for _, id := range matched {
				s[id] = struct{}{}
			}
			docIDs = &s
		} else {
			if logic == "and" {
				s := make(map[string]struct{})
				for _, id := range matched {
					if _, exists := (*docIDs)[id]; exists {
						s[id] = struct{}{}
					}
				}
				docIDs = &s
				if len(*docIDs) == 0 {
					return []string{}
				}
			} else {
				for _, id := range matched {
					(*docIDs)[id] = struct{}{}
				}
			}
		}
	}

	if docIDs == nil {
		if vacuousAll {
			return nil
		}
		return []string{}
	}
	result := make([]string, 0, len(*docIDs))
	for id := range *docIDs {
		result = append(result, id)
	}
	return result
}

// filterEmptyWithUniverse answers empty/not empty over the whole document
// scope. Both engine push-downs treat an absent key, "" and "[]" as empty, and
// flattening drops blank values, so complementing the documents that have a
// non-empty bucket is the only way the fallback can return the same set.
func filterEmptyWithUniverse(v2docs MetaValueDocs, op string, universe []string) []string {
	nonEmpty := make(map[string]struct{})
	for value, ids := range v2docs {
		if value == "" || value == "[]" {
			continue
		}
		for _, id := range ids {
			nonEmpty[id] = struct{}{}
		}
	}
	allowed := make(map[string]struct{}, len(universe))
	for _, id := range universe {
		allowed[id] = struct{}{}
	}

	out := make([]string, 0, len(universe))
	if op == "not empty" {
		for id := range nonEmpty {
			if _, ok := allowed[id]; ok {
				out = append(out, id)
			}
		}
		return out
	}
	for _, id := range universe {
		if _, ok := nonEmpty[id]; !ok {
			out = append(out, id)
		}
	}
	return out
}

// filterOut returns matching doc IDs for a single (value → matchedDocs) map and operator.
// For "in" and "not in", it delegates to filterSet for O(n+m) hash-map-based filtering;
// all other operators use matchValue for per-element predicate evaluation.
func filterOut(v2docs MetaValueDocs, operator string, value interface{}, fieldType string) []string {
	if operator == "in" || operator == "not in" {
		return filterSet(v2docs, operator, value, fieldType)
	}
	if operator == "not contains" {
		needle := strings.ToLower(toString(value))
		excluded := make(map[string]struct{})
		for input, docids := range v2docs {
			if !metaContainsValue(input, needle, fieldType) {
				continue
			}
			for _, id := range docids {
				excluded[id] = struct{}{}
			}
		}
		return allDocsExcept(v2docs, excluded)
	}
	var ids []string
	valStr := toString(value)
	operand := parseMetadataNumberOperand(valStr)
	for input, docids := range v2docs {
		if matchValueString(input, operator, valStr, fieldType, operand) {
			ids = append(ids, docids...)
		}
	}
	return ids
}

func allDocsExcept(v2docs MetaValueDocs, excluded map[string]struct{}) []string {
	ids := make([]string, 0, len(v2docs))
	seen := make(map[string]struct{}, len(v2docs))
	for _, docids := range v2docs {
		for _, id := range docids {
			if _, skip := excluded[id]; skip {
				continue
			}
			if _, exists := seen[id]; exists {
				continue
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	return ids
}

// filterSet handles "in" and "not in" operators using O(1) hash map lookups.
//
// Instead of the O(n×m) linear scan that matchValue performs for these operators
// (n = distinct metadata values, m = filter list size), filterSet builds a lookup
// map from the filter value list once (O(m)) then tests each metadata entry in
// O(1) time (O(n)), yielding O(n+m) overall.
//
// String matching is case-insensitive for both operators (matching ES's
// case_insensitive keyword term behavior). Keep "in" and "not in" exact
// complements.
//
// When value is not a []interface{} (should not happen in normal call paths),
// filterSet returns nil — no metadata values match "in", and for "not in" it
// defensively returns nil as well (rather than returning all entries, which could
// silently bypass a misconfigured filter).
// metadataComparisonKey normalizes a scalar for in/not in membership. Known
// string fields must stay strings ("01" != "1"); known number fields compare
// numerically. Unknown/list fields keep the historical lowercase string key.
func metadataComparisonKey(value interface{}, fieldType string) string {
	s := toString(value)
	if strings.EqualFold(fieldType, MetadataTypeNumber) {
		if canonical, ok := canonicalMetadataNumber(s); ok {
			return canonical
		}
	}
	return strings.ToLower(s)
}

const (
	// maxMetadataNumberDigits bounds the digits a numeric metadata literal may
	// expand to before exact comparison refuses it and falls back to string
	// comparison. The bound covers ordinary external IDs (19-20 digits) while
	// preventing huge exponent literals from allocating large integers.
	maxMetadataNumberDigits   = 128
	maxMetadataNumberExponent = 128
	maxMetadataNumberLiteral  = maxMetadataNumberDigits*2 + 16
	maxMetadataNumberResult   = maxMetadataNumberDigits*3 + 16
)

// canonicalMetadataNumber renders a finite decimal numeric string in a
// canonical positional form: no exponent, no leading zeros, no trailing
// fractional zeros (1, 1.0 and 1e0 all become "1"), while large integers keep
// every digit exactly. Literals over the digit/exponent budget are rejected so
// callers can fall back without expanding huge values.
func canonicalMetadataNumber(s string) (string, bool) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || len(trimmed) > maxMetadataNumberLiteral {
		return "", false
	}
	i := 0
	negative := false
	if trimmed[i] == '+' || trimmed[i] == '-' {
		negative = trimmed[i] == '-'
		i++
	}
	digits := make([]byte, 0, len(trimmed))
	pointPos := -1
	seenDot := false
	for i < len(trimmed) {
		c := trimmed[i]
		switch {
		case c == '.':
			if seenDot {
				return "", false
			}
			seenDot = true
			pointPos = len(digits)
			i++
		case c >= '0' && c <= '9':
			if len(digits) >= maxMetadataNumberDigits {
				return "", false
			}
			digits = append(digits, c)
			i++
		default:
			goto exponent
		}
	}
exponent:
	if len(digits) == 0 {
		return "", false
	}
	if pointPos < 0 {
		pointPos = len(digits)
	}
	exp := 0
	if i < len(trimmed) {
		if trimmed[i] != 'e' && trimmed[i] != 'E' {
			return "", false
		}
		i++
		if i >= len(trimmed) {
			return "", false
		}
		expText := trimmed[i:]
		if expText[0] == '+' || expText[0] == '-' {
			expText = expText[1:]
		}
		if expText == "" {
			return "", false
		}
		for j := 0; j < len(expText); j++ {
			if expText[j] < '0' || expText[j] > '9' {
				return "", false
			}
		}
		parsedExp, err := strconv.Atoi(trimmed[i:])
		if err != nil || parsedExp > maxMetadataNumberExponent || parsedExp < -maxMetadataNumberExponent {
			return "", false
		}
		exp = parsedExp
	}
	// Drop leading zeros; pointPos still counts digits before the decimal point.
	lead := 0
	for lead < len(digits) && digits[lead] == '0' {
		lead++
	}
	if lead == len(digits) {
		return "0", true
	}
	digits = digits[lead:]
	pointPos -= lead
	// Drop trailing zeros; keeping pointPos preserves the value.
	end := len(digits)
	for end > 0 && digits[end-1] == '0' {
		end--
	}
	digits = digits[:end]
	pointPos += exp

	var b strings.Builder
	if negative {
		b.WriteByte('-')
	}
	if pointPos <= 0 {
		b.WriteString("0.")
		b.WriteString(strings.Repeat("0", -pointPos))
		b.Write(digits)
	} else if pointPos >= len(digits) {
		b.Write(digits)
		b.WriteString(strings.Repeat("0", pointPos-len(digits)))
	} else {
		b.Write(digits[:pointPos])
		b.WriteByte('.')
		b.Write(digits[pointPos:])
	}
	result := b.String()
	if len(result) > maxMetadataNumberResult {
		return "", false
	}
	return result, true
}

// metadataNumberOperand is a numeric comparison operand parsed once outside
// the per-bucket loop. Its rational is built only from the bounded canonical
// decimal form, never from a raw exponent literal.
type metadataNumberOperand struct {
	canonical string
	rat       *big.Rat
	ok        bool
}

func parseMetadataNumberOperand(s string) metadataNumberOperand {
	canonical, ok := canonicalMetadataNumber(s)
	if !ok {
		return metadataNumberOperand{}
	}
	rat, ok := new(big.Rat).SetString(canonical)
	if !ok {
		return metadataNumberOperand{}
	}
	return metadataNumberOperand{canonical: canonical, rat: rat, ok: true}
}

// compareMetadataNumberValues compares a stored value string against a
// pre-parsed operand exactly. ok=false means either side is not a bounded
// finite number and callers should keep their existing string/float fallback.
func compareMetadataNumberValues(a string, b metadataNumberOperand, operator string) (matched, ok bool) {
	if !b.ok {
		return false, false
	}
	left := parseMetadataNumberOperand(a)
	if !left.ok {
		return false, false
	}
	cmp := left.rat.Cmp(b.rat)
	switch operator {
	case "=":
		return cmp == 0, true
	case "≠":
		return cmp != 0, true
	case ">":
		return cmp > 0, true
	case "<":
		return cmp < 0, true
	case "≥":
		return cmp >= 0, true
	case "≤":
		return cmp <= 0, true
	}
	return false, true
}

func filterSet(v2docs MetaValueDocs, operator string, value interface{}, fieldType string) []string {
	list, ok := value.([]interface{})
	if !ok {
		return nil
	}
	ft := fieldType

	if operator == "not in" {
		lookup := make(map[string]bool, len(list))
		for _, item := range list {
			lookup[metadataComparisonKey(item, ft)] = true
		}
		excluded := make(map[string]struct{})
		for input, docids := range v2docs {
			if !lookup[metadataComparisonKey(input, ft)] {
				continue
			}
			for _, id := range docids {
				excluded[id] = struct{}{}
			}
		}
		return allDocsExcept(v2docs, excluded)
	}

	// "in": lower-case both sides so "abc" is in ["Abc"], matching Python and ES.
	lookup := make(map[string]bool, len(list))
	for _, item := range list {
		lookup[metadataComparisonKey(item, ft)] = true
	}
	var ids []string
	for input, docids := range v2docs {
		if lookup[metadataComparisonKey(input, ft)] {
			ids = append(ids, docids...)
		}
	}
	return ids
}

// metaContainsValue mirrors the engine predicates for contains:
// string members use case-insensitive substring matching, while a numeric
// member of a declared list field is an exact element match. That is why
// [111,222] contains 111 is true but contains 11 is false.
func metaContainsValue(input, needle, fieldType string) bool {
	if strings.EqualFold(fieldType, MetadataTypeList) {
		if inputNum, errInput := strconv.ParseFloat(input, 64); errInput == nil && !math.IsNaN(inputNum) && !math.IsInf(inputNum, 0) {
			if needleNum, errNeedle := strconv.ParseFloat(needle, 64); errNeedle == nil && !math.IsNaN(needleNum) && !math.IsInf(needleNum, 0) {
				return input == needle
			}
		}
	}
	return strings.Contains(strings.ToLower(input), strings.ToLower(needle))
}

// matchValueString checks if a single metadata value matches the operator and
// pre-rendered value string. The numeric operand is parsed once by the caller.
func matchValueString(input string, operator string, valStr string, fieldType string, operand metadataNumberOperand) bool {
	switch operator {
	case "empty":
		return input == ""
	case "not empty":
		return input != ""
	case "contains":
		return metaContainsValue(input, valStr, fieldType)
	// "not contains" is handled by filterOut as the complement of
	// "contains" across every bucket of a document.
	case "start with":
		return strings.HasPrefix(strings.ToLower(input), strings.ToLower(valStr))
	case "end with":
		return strings.HasSuffix(strings.ToLower(input), strings.ToLower(valStr))

		// "in" and "not in" are intentionally omitted here.
		// filterOut intercepts these operators and delegates them to
		// filterSet for O(n+m) hash-map-based filtering.
	}

	// Comparison operators: =, ≠, >, <, ≥, ≤
	return compareValues(input, valStr, operator, fieldType, operand)
}

// compareValues handles numeric/date/string comparison. A declared string
// field never falls back to numeric parsing: "01" and "1" are different
// strings. Unknown/list fields keep the historical numeric-first behavior.
func compareValues(a, b, operator, fieldType string, operand metadataNumberOperand) bool {
	switch strings.ToLower(fieldType) {
	case MetadataTypeString:
		return compareString(strings.ToLower(a), strings.ToLower(b), operator)
	case MetadataTypeNumber:
		if matched, ok := compareMetadataNumberValues(a, operand, operator); ok {
			return matched
		}
		af, errA := strconv.ParseFloat(a, 64)
		bf, errB := strconv.ParseFloat(b, 64)
		if errA == nil && errB == nil && !math.IsNaN(af) && !math.IsNaN(bf) && !math.IsInf(af, 0) && !math.IsInf(bf, 0) {
			return compareFloat(af, bf, operator)
		}
		return compareString(strings.ToLower(a), strings.ToLower(b), operator)
	}

	// If filter value (b) is a date, only compare if data (a) is also a date.
	// Non-date values should not be compared against date filters (matching Python behavior).
	if isDate(b) {
		if !isDate(a) {
			return operator == "≠"
		}
		return compareString(a, b, operator)
	}

	// Try exact numeric comparison before falling back to float64.
	if matched, ok := compareMetadataNumberValues(a, operand, operator); ok {
		return matched
	}
	af, errA := strconv.ParseFloat(a, 64)
	bf, errB := strconv.ParseFloat(b, 64)
	if errA == nil && errB == nil {
		return compareFloat(af, bf, operator)
	}

	// Fall back to case-insensitive string comparison
	return compareString(strings.ToLower(a), strings.ToLower(b), operator)
}

func compareFloat(a, b float64, operator string) bool {
	switch operator {
	case "=":
		return a == b
	case "≠":
		return a != b
	case ">":
		return a > b
	case "<":
		return a < b
	case "≥":
		return a >= b
	case "≤":
		return a <= b
	}
	return false
}

func compareString(a, b string, operator string) bool {
	switch operator {
	case "=":
		return a == b
	case "≠":
		return a != b
	case ">":
		return a > b
	case "<":
		return a < b
	case "≥":
		return a >= b
	case "≤":
		return a <= b
	}
	return false
}

// isDate checks if a string is in YYYY-MM-DD format.
func isDate(s string) bool {
	if len(s) != 10 {
		return false
	}
	if s[4] != '-' || s[7] != '-' {
		return false
	}
	for i := 0; i < 10; i++ {
		if i == 4 || i == 7 {
			continue
		}
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// toString converts a value to string for comparison.
func toString(v interface{}) string {
	if v == nil {
		return ""
	}
	switch v.(type) {
	case string, json.Number, bool, float32, float64,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64:
		// Callers hand over JSON numbers (json.Number / float64) as well as
		// typed ints from Go-built conditions; all must compare against the
		// flattened string form.
		return MetadataValueString(v)
	default:
		return ""
	}
}

// MetadataFieldDef describes one auto-metadata field, matching the
// {key, type, description, enum} shape stored in parser_config.metadata /
// built_in_metadata.
type MetadataFieldDef struct {
	Key         string   `json:"key"`
	Type        string   `json:"type,omitempty"`
	Description string   `json:"description,omitempty"`
	Enum        []string `json:"enum,omitempty"`
}

// Turn2JSONSchema converts a metadata field list into a JSON-Schema object.
// The result is rendered into the auto-metadata extraction prompt so the LLM
// knows the exact keys, descriptions and allowed enum values to extract.
func Turn2JSONSchema(fields []MetadataFieldDef) map[string]any {
	properties := make(map[string]any, len(fields))
	for _, f := range fields {
		if strings.TrimSpace(f.Key) == "" {
			continue
		}
		prop := map[string]any{}
		if f.Description != "" {
			prop["description"] = f.Description
		}
		if len(f.Enum) > 0 {
			prop["enum"] = f.Enum
			prop["type"] = "string"
		} else if f.Type != "" {
			prop["type"] = f.Type
		}
		properties[f.Key] = prop
	}
	if len(properties) == 0 {
		return map[string]any{}
	}
	return map[string]any{
		"type":                 "object",
		"properties":           properties,
		"additionalProperties": false,
	}
}

// ParserConfigBool coerces a parser_config boolean-like value (bool / number) to bool,
// mirroring the frontend's metadata enable flag.
func ParserConfigBool(v any) bool {
	switch typed := v.(type) {
	case bool:
		return typed
	case float64:
		return typed > 0
	case int:
		return typed > 0
	}
	return false
}

// ExtractorMetadataConfig returns the modular metadata config
// ({"enabled", "metadata", "built_in_metadata"}) of the FIRST Extractor component node, in
// sorted key order so two extractor nodes resolve deterministically.
//
// This is the component-scoped config the ingestion pipeline reads; flat legacy fields
// (enable_metadata / metadata_config / built_in_metadata at the top level or on the node)
// are deliberately not supported.
func ExtractorMetadataConfig(parserConfig map[string]any) (map[string]any, bool) {
	if parserConfig == nil {
		return nil, false
	}
	for _, k := range SortedExtractorKeys(parserConfig) {
		node, ok := parserConfig[k].(map[string]any)
		if !ok {
			continue
		}
		if metaObj, ok := node["metadata"].(map[string]any); ok {
			return metaObj, true
		}
	}
	return nil, false
}

// DatasetMetadataConfig returns the top-level modular metadata config of a dataset
// (parser_config["metadata"]), which is where the dataset metadata API writes the fields a
// user declared for extraction.
func DatasetMetadataConfig(parserConfig map[string]any) (map[string]any, bool) {
	if parserConfig == nil {
		return nil, false
	}
	metaObj, ok := parserConfig["metadata"].(map[string]any)
	return metaObj, ok
}

// MetadataRawFieldList normalizes a metadata field list that may arrive as []any (the DB
// round-trip) or []map[string]any (in-memory construction) into a []any.
func MetadataRawFieldList(value any) []any {
	switch list := value.(type) {
	case []any:
		return list
	case []map[string]any:
		out := make([]any, 0, len(list))
		for _, item := range list {
			out = append(out, item)
		}
		return out
	}
	return nil
}

// MetadataFieldDefsFromRaw parses a raw {key, type, description, enum} field list into
// typed defs. Entries without a key are dropped, so a malformed entry cannot become a
// field nobody can filter on.
func MetadataFieldDefsFromRaw(value any) []MetadataFieldDef {
	if value == nil {
		return nil
	}
	if defs, ok := value.([]MetadataFieldDef); ok {
		return defs
	}
	arr := MetadataRawFieldList(value)
	if arr == nil {
		return nil
	}
	fields := make([]MetadataFieldDef, 0, len(arr))
	for _, f := range arr {
		m, ok := f.(map[string]any)
		if !ok {
			continue
		}
		key, _ := m["key"].(string)
		if key = strings.TrimSpace(key); key == "" {
			continue
		}
		def := MetadataFieldDef{Key: key}
		if t, ok := m["type"].(string); ok {
			def.Type = t
		}
		if d, ok := m["description"].(string); ok {
			def.Description = d
		}
		if e, ok := m["enum"].([]any); ok {
			for _, ev := range e {
				if s, ok := ev.(string); ok {
					def.Enum = append(def.Enum, s)
				}
			}
		}
		fields = append(fields, def)
	}
	return fields
}

// DeclaredMetadataFieldsFromParserConfig returns the metadata fields a dataset DECLARES for
// extraction, reading both the dataset-level config (parser_config["metadata"]) and, when
// that is absent, the first Extractor component node's.
//
// This is the DECLARATIVE source of a dataset's metadata: unlike the doc-metadata index it
// exists BEFORE anything is indexed, and it carries each field's meaning (description) and
// allowed values (enum) — what a model needs to fill a filter correctly rather than guess.
// Fields declared in both lists are de-duplicated, first occurrence winning.
func DeclaredMetadataFieldsFromParserConfig(parserConfig map[string]any) []MetadataFieldDef {
	metaObj, ok := DatasetMetadataConfig(parserConfig)
	if !ok {
		metaObj, ok = ExtractorMetadataConfig(parserConfig)
	}
	if !ok {
		return nil
	}
	var out []MetadataFieldDef
	seen := map[string]bool{}
	for _, raw := range []any{metaObj["metadata"], metaObj["built_in_metadata"]} {
		for _, def := range MetadataFieldDefsFromRaw(raw) {
			if seen[def.Key] {
				continue
			}
			seen[def.Key] = true
			out = append(out, def)
		}
	}
	return out
}

// combinedValueDelim splits a single combined metadata value into its parts.
// The delimiter set is r"[、,，;；|]+" (Chinese comma 、, ASCII comma ,
// full-width comma ，, semicolon ;, full-width semicolon ；, pipe |).
var combinedValueDelim = regexp.MustCompile(`[、,，;；|]+`)

// SplitCombinedMetadataValues post-processes a metadata map by splitting
// combined values written to the doc-metadata index on both insert and update.
//
// List values are walked element by element: a string element is split on the
// delimiters, trimmed, and its empty parts dropped; a non-string element is
// kept untouched. A list of strings stays a []string, a list that also holds
// other types comes back as []any. Scalar values pass through unchanged.
func SplitCombinedMetadataValues(meta map[string]any) map[string]any {
	if len(meta) == 0 {
		return meta
	}
	out := make(map[string]any, len(meta))
	for k, v := range meta {
		switch val := v.(type) {
		case []string:
			out[k] = splitCombinedStringList(val)
		case []any:
			out[k] = splitCombinedAnyList(val)
		default:
			out[k] = v
		}
	}
	return out
}

// splitCombinedAnyList applies the per-element rule to a []any. All-string
// lists keep their []string shape so callers that relied on it are unaffected;
// anything else is rebuilt as []any with the string elements split.
func splitCombinedAnyList(items []any) any {
	if strs, allStr := toStringSlice(items); allStr {
		return splitCombinedStringList(strs)
	}
	out := make([]any, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	add := func(v any) {
		key := MetadataValueString(v)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, v)
	}
	for _, item := range items {
		s, isString := item.(string)
		if !isString {
			add(item)
			continue
		}
		if s == "" {
			continue
		}
		parts, got := splitCombinedParts(s)
		if !got {
			add(item)
			continue
		}
		for _, p := range parts {
			add(p)
		}
	}
	return out
}

// splitCombinedStringList splits each element on the combined-value delimiter,
// trims, drops empties, keeps single elements intact, and de-duplicates.
func splitCombinedStringList(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if item == "" {
			continue
		}
		parts, got := splitCombinedParts(item)
		if !got {
			out = append(out, item)
			continue
		}
		out = append(out, parts...)
	}
	return Deduplicate(out)
}

// splitCombinedParts splits one value on the combined-value delimiters,
// trimming each part and dropping the empties. got reports whether anything
// survived; when nothing did the caller keeps the original value.
func splitCombinedParts(item string) ([]string, bool) {
	raw := combinedValueDelim.Split(strings.TrimSpace(item), -1)
	parts := make([]string, 0, len(raw))
	for _, p := range raw {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	return parts, len(parts) > 0
}

// toStringSlice converts a []any to []string when every element is a string,
// reporting allStr=false otherwise.
func toStringSlice(val []any) ([]string, bool) {
	strs := make([]string, 0, len(val))
	for _, e := range val {
		s, ok := e.(string)
		if !ok {
			return nil, false
		}
		strs = append(strs, s)
	}
	return strs, true
}
