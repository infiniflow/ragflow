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

package infinity

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"ragflow/internal/common"

	infinity "github.com/infiniflow/infinity-go-sdk"
)

// Key pattern for validation
var keyPattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// Date filter values only compare against date-shaped stored values, matching
// the in-memory filter and ES's coerceScalar. LIKE '_' matches one character,
// so this shape check needs no extra SQL function.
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

// Negative operators are rendered here. Whether a field is multi-valued is a
// MySQL type contract, not something the engine knows: the service layer gates
// negative conditions for list/unknown fields before calling us.

// Range operators mapping
var rangeOps = map[string]string{
	">": ">",
	"<": "<",
	"≥": ">=",
	"≤": "<=",
}

// MetaFilterTranslator translates filter clauses to Infinity SQL
type MetaFilterTranslator struct{}

// NewMetaFilterTranslator creates a new translator
func NewMetaFilterTranslator() *MetaFilterTranslator {
	return &MetaFilterTranslator{}
}

// Translate translates a single filter dict into Infinity SQL filter string
func (t *MetaFilterTranslator) Translate(flt map[string]interface{}) (string, error) {
	op, _ := flt["op"].(string)
	key, _ := flt["key"].(string)
	value := flt["value"]

	if key == "" {
		return "", fmt.Errorf("filter is missing a string key")
	}
	if !keyPattern.MatchString(key) {
		return "", fmt.Errorf("invalid key format (must be identifier-like)")
	}
	if !supportedOperators[op] {
		return "", fmt.Errorf("unknown operator %q", op)
	}
	if err := validateOperand(op, value, flt); err != nil {
		return "", err
	}

	switch op {
	case "empty":
		return t.translateEmpty(key), nil
	case "not empty":
		return t.translateNotEmpty(key), nil
	case "=":
		return t.translateEqual(key, value, flt)
	case "≠":
		return t.translateNotEqual(key, value, flt)
	case ">", "<", "≥", "≤":
		return t.translateRange(key, op, value, flt), nil
	case "in":
		return t.translateIn(key, value, flt)
	case "not in":
		return t.translateNotIn(key, value, flt)
	case "contains":
		return t.translateContains(key, value, flt)
	case "not contains":
		return t.translateNotContains(key, value, flt)
	case "start with":
		return t.translateStartWith(key, value, flt)
	case "end with":
		return t.translateEndWith(key, value, flt)
	}

	return "", fmt.Errorf("no handler for operator %q", op)
}

// validateOperand rejects a value the push-down cannot express. empty and not
// empty take no value.
func validateOperand(op string, value interface{}, flt map[string]interface{}) error {
	if op == "empty" || op == "not empty" {
		return nil
	}
	// Same value guard as ES: every non-empty operator needs a usable value.
	switch v := value.(type) {
	case nil:
		return fmt.Errorf("operator %q requires a value", op)
	case string:
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("operator %q requires a non-empty value", op)
		}
	case []interface{}:
		if len(v) == 0 {
			return fmt.Errorf("operator %q requires at least one value", op)
		}
	}
	if common.IsWholeDayCondition(flt) {
		return fmt.Errorf("operator %q on a date cannot be pushed down: it covers the whole day", op)
	}
	if literal, ok := unpairedParenOperand(op, value, flt); ok {
		return fmt.Errorf("value %q cannot be pushed down: its parentheses do not pair up, and the SDK filter parser would regroup the predicate around them", literal)
	}
	return nil
}

// translateEmpty matches rows whose key is absent or blank ("" or "[]"). The
// clause is a positive disjunction because Infinity v0.7.6 rejects CASE and
// `NOT JSON_EXISTS_PATH`. Row-less documents are added by the service layer
// (MetadataService.rowlessDocumentIDs).
func (t *MetaFilterTranslator) translateEmpty(key string) string {
	raw := jsonRawExpr(key)
	return fmt.Sprintf("(%s IS NULL OR %s = '' OR %s = '[]')", raw, raw, raw)
}

// translateNotEmpty matches rows whose key exists and is neither "" nor "[]".
// It uses fieldExistsPredicate so array-valued keys are seen on Infinity builds
// where JSON_EXISTS_PATH misses them.
func (t *MetaFilterTranslator) translateNotEmpty(key string) string {
	raw := jsonRawExpr(key)
	return fmt.Sprintf("(%s AND %s != '' AND %s != '[]')", fieldExistsPredicate("$."+key), raw, raw)
}

// jsonRawExpr is the unquoted leaf for one key: the value for a string leaf,
// the JSON dump for an array.
func jsonRawExpr(key string) string {
	return fmt.Sprintf("JSON_EXTRACT_STRING(meta_fields, '$.%s')", key)
}

// jsonDumpExpr is jsonRawExpr lower-cased for case-insensitive text compares.
func jsonDumpExpr(key string) string {
	return "LOWER(" + jsonRawExpr(key) + ")"
}

// jsonDoubleExpr is the numeric view of one metadata key.
func jsonDoubleExpr(key string) string {
	return fmt.Sprintf("JSON_EXTRACT_DOUBLE(meta_fields, '$.%s')", key)
}

// numericEqualsPredicate guards numeric equality with IS NOT NULL: a NULL
// comparison is not false, which breaks OR/NOT composition.
func numericEqualsPredicate(key, numberText string) string {
	double := jsonDoubleExpr(key)
	return fmt.Sprintf("(%s IS NOT NULL AND %s = %s)", double, double, numberText)
}

// likeEscape prepares text for a LIKE pattern literal: wildcard escaping first,
// then the SQL string quoting.
func likeEscape(s string) string {
	return escapeSQLString(escapeLikeWildcards(s))
}

// hasJSONQuoting reports whether a needle cannot be embedded in a LIKE pattern
// over the JSON dump at all: a quote or a backslash appears escaped in the dump
// (\" and \\) in a way LIKE cannot reproduce. Such a filter declines the
// push-down and leaves the answer to the in-memory filter.
func hasJSONQuoting(s string) bool {
	return strings.ContainsAny(s, "\"\\")
}

// hasMemberDelimiter reports whether a needle contains a character that also
// delimits array members in the dump. A substring test over the dump would then
// be able to match across two members (the "","" between them), so only the
// anchored member predicates below can express it.
func hasMemberDelimiter(s string) bool {
	return strings.ContainsAny(s, ",[]")
}

// arrayMemberEqualsPredicate matches exactly one array member equal to needle,
// for a quoted (string) member. The pattern is anchored on the element
// delimiters: a '[' or ',' has to sit immediately before the member's opening
// quote and a ',' or ']' immediately after its closing quote. An unanchored
// LIKE '%"x"%' would also match the "","" between two members, which is how a
// needle of "," used to match documents that never stored it.
func arrayMemberEqualsPredicate(key, needle string) string {
	dump := jsonDumpExpr(key)
	esc := likeEscape(needle)
	patterns := []string{
		fmt.Sprintf(`%s LIKE '["%s",%%'`, dump, esc),
		fmt.Sprintf(`%s LIKE '["%s"]%%'`, dump, esc),
		fmt.Sprintf(`%s LIKE '%%,"%s",%%'`, dump, esc),
		fmt.Sprintf(`%s LIKE '%%,"%s"]%%'`, dump, esc),
	}
	return "(" + strings.Join(patterns, " OR ") + ")"
}

// arrayMemberNumberPredicate is arrayMemberEqualsPredicate for an unquoted
// (numeric) member: the dump of [111,222] has no quotes to anchor on, and the
// comma itself is the anchor. It keeps a numeric list exact, so "11" does not
// match a stored 111.
func arrayMemberNumberPredicate(key, numberText string) string {
	dump := jsonDumpExpr(key)
	esc := likeEscape(numberText)
	patterns := []string{
		fmt.Sprintf(`%s LIKE '[%s,%%'`, dump, esc),
		fmt.Sprintf(`%s LIKE '[%s]%%'`, dump, esc),
		fmt.Sprintf(`%s LIKE '%%,%s,%%'`, dump, esc),
		fmt.Sprintf(`%s LIKE '%%,%s]%%'`, dump, esc),
	}
	return "(" + strings.Join(patterns, " OR ") + ")"
}

// stringEqualPredicate matches a string case-insensitively for both scalar and
// array fields, mirroring ES's case_insensitive .keyword term. A scalar leaf is
// compared directly (guarded by "not a dump", i.e. not starting with '['), and
// an array needs one anchored member test at a time.
func stringEqualPredicate(key, lower string) string {
	raw := jsonRawExpr(key)
	dump := jsonDumpExpr(key)
	scalar := fmt.Sprintf("(%s NOT LIKE '[%%' AND %s = '%s')", raw, dump, escapeSQLString(lower))
	array := fmt.Sprintf("(%s LIKE '[%%' AND %s)", raw, arrayMemberEqualsPredicate(key, lower))
	return "(" + scalar + " OR " + array + ")"
}

func (t *MetaFilterTranslator) translateEqual(key string, value interface{}, flt map[string]interface{}) (string, error) {
	coerced := coerceScalar(value, flt)
	if s, ok := coerced.(string); ok {
		lower := strings.ToLower(s)
		if hasJSONQuoting(lower) {
			return "", fmt.Errorf("value %q cannot be pushed down: it needs JSON quoting the dump does not carry", s)
		}
		return stringEqualPredicate(key, lower), nil
	}
	// Numbers compare through the numeric view; JSON_CONTAINS is not a usable
	// filter predicate on Infinity v0.7.6.
	return numericEqualsPredicate(key, fmt.Sprintf("%v", coerced)), nil
}

// Negative comparisons require the key to exist, matching ES and the in-memory
// filter: a missing key is not "not equal", it is simply unknown. String
// equality is lowercased by stringEqualPredicate, matching memory and ES.
func (t *MetaFilterTranslator) translateNotEqual(key string, value interface{}, flt map[string]interface{}) (string, error) {
	equal, err := t.translateEqual(key, value, flt)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("(%s AND NOT %s)", fieldExistsPredicate("$."+key), equal), nil
}

func (t *MetaFilterTranslator) translateRange(key string, op string, value interface{}, flt map[string]interface{}) string {
	coerced := coerceRangeValue(value, flt)
	sqlOp := rangeOps[op]
	if s, ok := coerced.(string); ok {
		path := "$." + key
		escaped := escapeSQLString(s)
		if dateRegex.MatchString(s) {
			return fmt.Sprintf("(JSON_EXTRACT_STRING(meta_fields, '%s') LIKE '____-__-__' AND JSON_EXTRACT_STRING(meta_fields, '%s') %s '%s')", path, path, sqlOp, escaped)
		}
		return fmt.Sprintf("LOWER(JSON_EXTRACT_STRING(meta_fields, '%s')) %s '%s'", path, sqlOp, escapeSQLString(strings.ToLower(s)))
	}
	return fmt.Sprintf("%s %s %v", jsonDoubleExpr(key), sqlOp, coerced)
}

// translateIn is a disjunction of member matches: the string form (which also
// covers a scalar leaf) plus, for a numeric member, the numeric view and the
// exact numeric element of a list. The numeric branches mirror the in-memory
// comparison key, which stringifies both the stored value and the member.
func (t *MetaFilterTranslator) translateIn(key string, value interface{}, flt map[string]interface{}) (string, error) {
	members := csvOrList(value, flt)

	var parts []string
	for _, m := range members {
		text := setMemberString(m)
		if hasJSONQuoting(text) {
			return "", fmt.Errorf("in value %q cannot be pushed down: it needs JSON quoting the dump does not carry", text)
		}
		parts = append(parts, stringEqualPredicate(key, text))
		if num, numeric := setMemberNumber(m, flt); numeric {
			numText := strconv.FormatFloat(num, 'f', -1, 64)
			raw := jsonRawExpr(key)
			parts = append(parts, numericEqualsPredicate(key, numText))
			parts = append(parts, fmt.Sprintf("(%s LIKE '[%%' AND (%s OR %s))",
				raw, arrayMemberEqualsPredicate(key, numText), arrayMemberNumberPredicate(key, numText)))
		}
	}

	return "(" + strings.Join(parts, " OR ") + ")", nil
}

// translateNotIn is the complement of translateIn behind the exists guard.
func (t *MetaFilterTranslator) translateNotIn(key string, value interface{}, flt map[string]interface{}) (string, error) {
	inPredicate, err := t.translateIn(key, value, flt)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("(%s AND NOT %s)", fieldExistsPredicate("$."+key), inPredicate), nil
}

// isFiniteNumberText reports whether a needle is a plain finite number, which
// is what makes a declared list's text match exact ("11" must not match "111").
func isFiniteNumberText(s string) bool {
	n, err := strconv.ParseFloat(s, 64)
	return err == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
}

// fieldExistsPredicate tolerates Infinity builds where JSON_EXISTS_PATH does
// not report an object key whose value is an array. JSON_EXTRACT_STRING is NULL
// only when the path is absent (or JSON null), so it is a reliable second
// existence test for scalar and array values alike.
func fieldExistsPredicate(path string) string {
	return fmt.Sprintf("(JSON_EXISTS_PATH(meta_fields, '%s') OR JSON_EXTRACT_STRING(meta_fields, '%s') IS NOT NULL)", path, path)
}

func containsPredicate(key string, value interface{}, flt map[string]interface{}) (string, error) {
	if isEmptyValue(value) && !isNumericZero(value) {
		return "", fmt.Errorf("contains value is empty: %v", flt)
	}
	needle := strings.ToLower(coerceString(value, flt))
	if hasJSONQuoting(needle) {
		return "", fmt.Errorf("contains value %q cannot be pushed down: it needs JSON quoting the dump does not carry", needle)
	}
	if hasMemberDelimiter(needle) {
		return "", fmt.Errorf("contains value %q cannot be pushed down: it spans array members in the JSON dump", needle)
	}
	raw := jsonRawExpr(key)
	dump := jsonDumpExpr(key)
	escaped := likeEscape(needle)
	scalar := fmt.Sprintf("(%s NOT LIKE '[%%' AND %s LIKE '%%%s%%')", raw, dump, escaped)
	array := fmt.Sprintf("(%s LIKE '[%%' AND %s LIKE '%%%s%%')", raw, dump, escaped)

	branches := []string{scalar}
	// A numeric needle on a list field matches whole elements, not substrings.
	if metaFieldTypeFromFilter(flt) == common.MetadataTypeList && isFiniteNumberText(needle) {
		branches = append(branches, fmt.Sprintf("(%s LIKE '[%%' AND (%s OR %s))",
			raw, arrayMemberEqualsPredicate(key, needle), arrayMemberNumberPredicate(key, needle)))
	} else {
		branches = append(branches, array)
	}
	return "(" + strings.Join(branches, " OR ") + ")", nil
}

func (t *MetaFilterTranslator) translateContains(key string, value interface{}, flt map[string]interface{}) (string, error) {
	return containsPredicate(key, value, flt)
}

func (t *MetaFilterTranslator) translateNotContains(key string, value interface{}, flt map[string]interface{}) (string, error) {
	inner, err := containsPredicate(key, value, flt)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("(%s AND NOT %s)", fieldExistsPredicate("$."+key), inner), nil
}

// Prefix/suffix matching is case-insensitive. The array branch anchors on the
// member quotes so the JSON dump's brackets cannot defeat the match.
func (t *MetaFilterTranslator) translateStartWith(key string, value interface{}, flt map[string]interface{}) (string, error) {
	needle := strings.ToLower(coerceString(value, flt))
	if hasJSONQuoting(needle) {
		return "", fmt.Errorf("start with value %q cannot be pushed down: it needs JSON quoting the dump does not carry", needle)
	}
	raw := jsonRawExpr(key)
	dump := jsonDumpExpr(key)
	escaped := likeEscape(needle)
	scalar := fmt.Sprintf("(%s NOT LIKE '[%%' AND %s LIKE '%s%%')", raw, dump, escaped)
	array := fmt.Sprintf("(%s LIKE '[%%' AND %s LIKE '%%\"%s%%')", raw, dump, escaped)
	return fmt.Sprintf("(%s AND (%s OR %s))", fieldExistsPredicate("$."+key), scalar, array), nil
}

func (t *MetaFilterTranslator) translateEndWith(key string, value interface{}, flt map[string]interface{}) (string, error) {
	needle := strings.ToLower(coerceString(value, flt))
	if hasJSONQuoting(needle) {
		return "", fmt.Errorf("end with value %q cannot be pushed down: it needs JSON quoting the dump does not carry", needle)
	}
	raw := jsonRawExpr(key)
	dump := jsonDumpExpr(key)
	escaped := likeEscape(needle)
	scalar := fmt.Sprintf("(%s NOT LIKE '[%%' AND %s LIKE '%%%s')", raw, dump, escaped)
	array := fmt.Sprintf("(%s LIKE '[%%' AND %s LIKE '%%%s\"%%')", raw, dump, escaped)
	return fmt.Sprintf("(%s AND (%s OR %s))", fieldExistsPredicate("$."+key), scalar, array), nil
}

// unpairedParenOperand returns the first string operand whose parentheses do
// not pair up. The Infinity Go SDK counts every '(' and ')' in the filter,
// including those inside string literals, when it decides how to group the
// expression. An unpaired one in a metadata value regroups the dataset-scoped
// filter: `kb_id IN ('kb1') AND (... = 'draft (v2')` parses as `kb_id IN ()`
// with the metadata predicate dropped, so the push-down returns an empty
// result that callers treat as definitive. Paired parentheses leave the
// grouping intact, so only unpaired ones decline the push-down.
func unpairedParenOperand(op string, value interface{}, flt map[string]interface{}) (string, bool) {
	var operands []interface{}
	switch {
	case op == "in" || op == "not in":
		operands = csvOrList(value, flt)
	default:
		if list, ok := value.([]interface{}); ok {
			operands = list
		} else {
			operands = []interface{}{value}
		}
	}
	for _, operand := range operands {
		text := fmt.Sprintf("%v", operand)
		if !parenthesesPaired(text) {
			return text, true
		}
	}
	return "", false
}

// parenthesesPaired reports whether every ')' in s closes an earlier '(' and
// every '(' is closed.
func parenthesesPaired(s string) bool {
	depth := 0
	for _, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
			if depth < 0 {
				return false
			}
		}
	}
	return depth == 0
}

// PlanPushdown translates every filter
func PlanPushdown(filters []map[string]interface{}, logic string) ([]string, error) {
	if logic != "and" && logic != "or" {
		return nil, fmt.Errorf("unknown logic %q", logic)
	}

	translator := NewMetaFilterTranslator()
	var result []string
	for _, flt := range filters {
		translated, err := translator.Translate(flt)
		if err != nil {
			return nil, err
		}
		result = append(result, translated)
	}
	return result, nil
}

// BuildInfinityFilter builds the full WHERE clause
func BuildInfinityFilter(filters []map[string]interface{}, logic string) (string, error) {
	if len(filters) == 0 {
		return "1=1", nil
	}

	fragments, err := PlanPushdown(filters, logic)
	if err != nil {
		return "", err
	}

	joiner := " AND "
	if logic == "or" {
		joiner = " OR "
	}
	if len(fragments) == 0 {
		return "()", nil
	}

	// Balanced so a long OR chain (many metadata values) cannot exceed Infinity's
	// Thrift expression depth (see joinBalanced).
	return joinBalanced(fragments, joiner), nil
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

// ExtractDocIDs extracts doc IDs from Infinity result
func ExtractDocIDs(result interface{}) []string {
	var docIDs []string

	// Try to handle different result types from Infinity SDK
	switch v := result.(type) {
	case map[string]interface{}:
		if idData, ok := v["id"].([]interface{}); ok {
			for _, id := range idData {
				if idStr, ok := id.(string); ok {
					docIDs = append(docIDs, idStr)
				}
			}
		}
	case *infinity.QueryResult:
		if v == nil {
			break
		}
		if data, ok := v.Data["id"]; ok {
			for _, id := range data {
				if idStr, ok := id.(string); ok {
					docIDs = append(docIDs, idStr)
				}
			}
		}
	}

	return docIDs
}

func metaFieldTypeFromFilter(flt map[string]interface{}) string {
	fieldType, _ := flt["field_type"].(string)
	return strings.ToLower(strings.TrimSpace(fieldType))
}

// coerceScalar handles scalar comparison values. A declared string field
// stays a string: "01" and "1" are different values.
func coerceScalar(value interface{}, flt map[string]interface{}) interface{} {
	if value == nil {
		return nil
	}

	s := strings.TrimSpace(fmt.Sprintf("%v", value))
	switch metaFieldTypeFromFilter(flt) {
	case common.MetadataTypeString:
		return strings.ToLower(s)
	case common.MetadataTypeTime:
		return s
	}

	// Try to parse as int first to preserve int vs float distinction
	if parsed, err := strconv.ParseInt(s, 10, 64); err == nil {
		return parsed
	}
	// Then try float
	if parsed, err := strconv.ParseFloat(s, 64); err == nil {
		return parsed
	}

	return s
}

// coerceRangeValue handles range comparison values by trying int first, then
// float, then falling back to string.
func coerceRangeValue(value interface{}, flt map[string]interface{}) interface{} {
	if value == nil {
		return nil
	}

	s := strings.TrimSpace(fmt.Sprintf("%v", value))
	switch metaFieldTypeFromFilter(flt) {
	case common.MetadataTypeString:
		return strings.ToLower(s)
	case common.MetadataTypeTime:
		return s
	}

	// Try to parse as int first
	if parsed, err := strconv.ParseInt(s, 10, 64); err == nil {
		return parsed
	}
	// Then try float
	if parsed, err := strconv.ParseFloat(s, 64); err == nil {
		return parsed
	}

	return s
}

// setMemberNumber returns the numeric value an in/not in member compares with:
// a declared number field parses strings ("01" == "1"), while a JSON number
// stays numeric for every field type.
func setMemberNumber(value interface{}, flt map[string]interface{}) (float64, bool) {
	switch value.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		num, ok := common.ToFloat(value)
		return num, ok
	}
	if metaFieldTypeFromFilter(flt) != common.MetadataTypeNumber {
		return 0, false
	}
	return coerceToFloat(strings.TrimSpace(fmt.Sprintf("%v", value)))
}

// setMemberString is the string side of setMemberNumber, lower-cased and
// trimmed the same way the in-memory comparison key normalises values.
func setMemberString(value interface{}) string {
	return strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", value)))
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
	if value == nil {
		return nil
	}

	var members []interface{}

	switch v := value.(type) {
	case []interface{}:
		members = v
	case string:
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			parsed := parseJSONArray(trimmed)
			if parsed != nil {
				members = parsed
			}
		} else {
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

// escapeSQLString escapes SQL string
func escapeSQLString(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

// escapeLikeWildcards escapes LIKE wildcards
func escapeLikeWildcards(text string) string {
	text = strings.ReplaceAll(text, "\\", "\\\\")
	text = strings.ReplaceAll(text, "%", "\\%")
	text = strings.ReplaceAll(text, "_", "\\_")
	return text
}

// coerceToFloat tries to convert interface{} to float64
func coerceToFloat(value interface{}) (float64, bool) {
	return common.ToFloat(value)
}

// isNumericZero checks if value is numeric zero (0, 0.0, etc.)
func isNumericZero(value interface{}) bool {
	switch v := value.(type) {
	case int:
		return v == 0
	case int64:
		return v == 0
	case float64:
		return v == 0
	case float32:
		return v == 0
	default:
		return false
	}
}

// isEmptyValue treats nil, empty strings, and zero-length slices/maps as
// empty — calling fmt.Sprintf("%v", ...) on an empty slice or map produces
// "[]" or "map[]", neither of which is the empty string, so a stringly-typed
// guard would miss them.
func isEmptyValue(value interface{}) bool {
	if value == nil {
		return true
	}
	switch v := value.(type) {
	case string:
		return v == ""
	case []string:
		return len(v) == 0
	case []interface{}:
		return len(v) == 0
	case map[string]interface{}:
		return len(v) == 0
	}
	return false
}

// parseJSONArray parses a simple JSON array string
func parseJSONArray(s string) []interface{} {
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
				// Decode JSON escapes like the ES translator does, so
				// "\u7814", \" and \\ reach the filter as the same text on
				// both engines. An unknown escape (e.g. \D) fails the decode
				// and keeps the text between the quotes.
				var decoded string
				if err := json.Unmarshal([]byte(p), &decoded); err == nil {
					result = append(result, decoded)
					continue
				}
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
