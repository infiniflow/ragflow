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

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/rag/prompts"

	"strconv"
	"strings"

	"github.com/kaptinlin/jsonrepair"

	"go.uber.org/zap"

	modelModule "ragflow/internal/entity/models"
)

// MetaFilterCondition represents a single filter condition
type MetaFilterCondition struct {
	Key       string      `json:"key"`
	Value     interface{} `json:"value"`
	Op        string      `json:"op"`
	FieldType string      `json:"-"`
}

// MetaFilterResult represents the result of LLM-generated filter
type MetaFilterResult struct {
	Conditions []MetaFilterCondition `json:"conditions"`
	Logic      string                `json:"logic"`
}

// compareValues compares two metadata values for relational operators
// (>, <, >=, <=). It attempts numeric comparison first so that
// lexicographic ordering like "10" < "2" or "100" < "20" no longer
// produces wrong results for years, prices, counts, etc. If either
// operand is not a valid number, it falls back to lexicographic string
// comparison so non-numeric metadata (names, tags, etc.) still works.
func compareValues(val1, val2, op string) bool {
	if f1, err1 := strconv.ParseFloat(val1, 64); err1 == nil {
		if f2, err2 := strconv.ParseFloat(val2, 64); err2 == nil {
			switch op {
			case ">":
				return f1 > f2
			case "<":
				return f1 < f2
			case ">=":
				return f1 >= f2
			case "<=":
				return f1 <= f2
			}
		}
	}
	switch op {
	case ">":
		return val1 > val2
	case "<":
		return val1 < val2
	case ">=":
		return val1 >= val2
	case "<=":
		return val1 <= val2
	}
	return false
}

// ManualValueResolver is a callback function to transform manual filter values
type ManualValueResolver func(map[string]interface{}) map[string]interface{}

// NoMatchDocIDSentinel forces retrieval to return no documents when filters match nothing.
const NoMatchDocIDSentinel = "-999"

// renderMetaFilterTemplate renders meta_filter.md with the field schema and the
// question. A single pass: a substituted value is not scanned for further
// placeholders, so text from the question or a dataset owner's description is
// never read as template syntax.
func renderMetaFilterTemplate(schemaJSON, question string) (string, error) {
	templateContent, err := (prompts.EmbeddedPromptLoader{}).Load("meta_filter")
	if err != nil {
		return "", err
	}
	result := strings.NewReplacer(
		"{{ metadata_schema }}", schemaJSON,
		"{{ user_question }}", question,
	).Replace(templateContent)
	return strings.TrimSpace(result), nil
}

// metaFilterDescriptionLimit caps the characters of a single metadata key
// description that reach the meta_filter prompt.
const metaFilterDescriptionLimit = 1024

// capMetaFilterDescription truncates a description to metaFilterDescriptionLimit.
//
// A description is a legend for a field, but the dataset config accepts 65535
// characters per key. This prompt carries no token budgeting, and a description
// long enough to crowd out the other fields, the question or the answer costs
// the filter entirely.
func capMetaFilterDescription(description string) string {
	if runes := []rune(description); len(runes) > metaFilterDescriptionLimit {
		return string(runes[:metaFilterDescriptionLimit]) + "…"
	}
	return description
}

// marshalMetaFilterPromptJSON encodes v for a prompt. HTML escaping is off so
// text reaches the model as written, not with "&" turned into "\u0026".
func marshalMetaFilterPromptJSON(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSpace(buf.String()), nil
}

// genMetaFilter asks the model for filter conditions over the field schema. The
// prompt grows with the number of fields, never with the documents, and the
// stored values are not read. The call runs under the shared gp- group
// failover: a member failure flips that member inactive and retries on the
// next member.
func genMetaFilter(ctx context.Context, chatRef *ChatModelRef, schema metaFilterSchema, question string) (*MetaFilterResult, error) {
	schemaJSON, err := marshalMetaFilterPromptJSON(schema)
	if err != nil {
		return nil, fmt.Errorf("failed to encode the metadata schema: %w", err)
	}
	systemPrompt, err := renderMetaFilterTemplate(schemaJSON, question)
	if err != nil {
		return nil, err
	}
	var filters *MetaFilterResult
	err = chatRef.Invoke(ctx, func(ctx context.Context, chatModel *modelModule.ChatModel) error {
		result, gerr := requestMetaFilter(ctx, chatModel, systemPrompt)
		filters = result
		return gerr
	})
	if err != nil {
		return nil, err
	}
	return filters, nil
}

// requestMetaFilter sends a rendered meta filter prompt to the model and parses
// the conditions it answers with.
func requestMetaFilter(ctx context.Context, chatModel *modelModule.ChatModel, systemPrompt string) (*MetaFilterResult, error) {
	if chatModel == nil {
		return nil, fmt.Errorf("chat model is nil")
	}

	// Build user message
	userMessage := "Generate filters:"

	// Build messages: system prompt + user message
	messages := []modelModule.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userMessage},
	}

	// Call LLM using ChatModel
	response, err := chatModel.ChatWithMessages(ctx, messages, nil, nil, modelModule.ModelCallTaskMetadataFilter)
	if err != nil {
		common.Warn("ChatWithMessages failed for the metadata filter",
			zap.String("model", *chatModel.ModelName),
			zap.Error(err))
		return nil, fmt.Errorf("failed to generate meta filter: %w", err)
	}

	if response == nil || response.Answer == nil {
		return nil, fmt.Errorf("empty response from meta filter generation")
	}

	// Clean up response
	responseStr := strings.TrimSpace(*response.Answer)
	responseStr = common.StripThinkTrailing(responseStr)
	responseStr = jsonFenceRE.ReplaceAllString(responseStr, "")
	responseStr = strings.TrimSpace(responseStr)

	// Parse JSON with repair — try standard parsing first, then attempt repairs
	var result MetaFilterResult
	if err := json.Unmarshal([]byte(responseStr), &result); err != nil {
		// Attempt JSON repair for common LLM output issues
		repaired, rerr := jsonrepair.Repair(responseStr)
		if rerr != nil {
			repaired = responseStr
		}
		if err2 := json.Unmarshal([]byte(repaired), &result); err2 != nil {
			common.Warn("Failed to parse meta filter response after repair",
				zap.String("raw", responseStr[:min(len(responseStr), 200)]),
				zap.Error(err))
			return &MetaFilterResult{Conditions: []MetaFilterCondition{}, Logic: "and"}, nil
		}
	}

	common.Debug("Generated metadata filter", zap.Any("conditions", result.Conditions), zap.String("logic", result.Logic))

	return &result, nil
}

// ApplyMetaFilterWithDocUniverse is the in-memory fallback when engine push-down
// is not viable. docUniverse is the scope empty/not empty are evaluated against.
func ApplyMetaFilterWithDocUniverse(metaData common.MetaData, filters []MetaFilterCondition, logic string, docUniverse []string) []string {
	if len(filters) == 0 {
		return []string{}
	}

	conditions := make([]common.MetaCondition, 0, len(filters))
	for _, f := range filters {
		conditions = append(conditions, convertToMetaCondition(f))
	}

	return common.MetaFilter(metaData, &common.MetaFilterInput{
		Conditions: conditions,
		Logic:      logic,
		DocIDs:     docUniverse,
	})
}

// convertToMetaCondition converts a MetaFilterCondition to common.MetaCondition,
// normalizing operator symbols and value types for common.MetaFilter.
//
// Operator normalization:
//   - "==" = "="    "!=" = "≠"
//   - ">=" = "≥"    "<=" = "≤"
//   - "is" = "="    "not is" = "≠"
//     (see common.metadata_utils.operatorMapping for the full list)
//
// Value conversion:
//   - "in" / "not in": comma-separated strings become []interface{};
//     arrays are preserved only when every member is a string. Arrays with
//     non-string members become nil so the condition matches no documents.
//   - all other operators: passed through as-is.
func convertToMetaCondition(f MetaFilterCondition) common.MetaCondition {
	mc := common.MetaCondition{
		Key:       f.Key,
		Operator:  common.NormalizeOperator(f.Op),
		Value:     f.Value,
		FieldType: f.FieldType,
	}
	switch f.Op {
	case "in", "not in":
		if values, ok := f.Value.([]interface{}); ok {
			for _, value := range values {
				if _, ok := value.(string); !ok {
					mc.Value = nil
					return mc
				}
			}
			return mc
		}
		strVal, ok := f.Value.(string)
		if !ok {
			return mc
		}
		parts := strings.Split(strVal, ",")
		arr := make([]interface{}, 0, len(parts))
		for _, p := range parts {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				arr = append(arr, trimmed)
			}
		}
		mc.Value = arr
	}
	return mc
}

// applySingleCondition applies a single filter condition and returns matching doc IDs
func applySingleCondition(metaData map[string]interface{}, condition MetaFilterCondition) []string {
	key := condition.Key
	rawValue := condition.Value
	op := condition.Op

	// For most operators, value is a single string; only "in" / "not in" accept lists.
	strValue := fmt.Sprintf("%v", rawValue)

	valueMap, ok := metaData[key].(map[string]interface{})
	if !ok {
		return []string{}
	}

	var result []string

	switch op {
	case "=", "==":
		if docIDs, exists := valueMap[strValue]; exists {
			switch v := docIDs.(type) {
			case []interface{}:
				for _, id := range v {
					if idStr, ok := id.(string); ok {
						result = append(result, idStr)
					}
				}
			case []string:
				result = append(result, v...)
			}
		}
	case "!=", "≠":
		for val, docIDs := range valueMap {
			if strings.EqualFold(val, strValue) {
				continue
			}
			switch v := docIDs.(type) {
			case []interface{}:
				for _, id := range v {
					if idStr, ok := id.(string); ok {
						result = append(result, idStr)
					}
				}
			case []string:
				result = append(result, v...)
			}
		}
	case "contains":
		for val, docIDs := range valueMap {
			if common.ContainsFold(val, strValue) {
				switch v := docIDs.(type) {
				case []interface{}:
					for _, id := range v {
						if idStr, ok := id.(string); ok {
							result = append(result, idStr)
						}
					}
				case []string:
					result = append(result, v...)
				}
			}
		}
	case "not contains":
		for val, docIDs := range valueMap {
			if !common.ContainsFold(val, strValue) {
				switch v := docIDs.(type) {
				case []interface{}:
					for _, id := range v {
						if idStr, ok := id.(string); ok {
							result = append(result, idStr)
						}
					}
				case []string:
					result = append(result, v...)
				}
			}
		}
	case "in":
		inValues := metaFilterValues(rawValue)
		for _, v := range inValues {
			if docIDs, exists := valueMap[v]; exists {
				switch ids := docIDs.(type) {
				case []interface{}:
					for _, id := range ids {
						if idStr, ok := id.(string); ok {
							result = append(result, idStr)
						}
					}
				case []string:
					result = append(result, ids...)
				}
			}
		}
	case "not in":
		excludeValues := make(map[string]bool)
		for _, v := range metaFilterValues(rawValue) {
			excludeValues[strings.ToLower(v)] = true
		}
		for val, docIDs := range valueMap {
			if !excludeValues[strings.ToLower(val)] {
				switch v := docIDs.(type) {
				case []interface{}:
					for _, id := range v {
						if idStr, ok := id.(string); ok {
							result = append(result, idStr)
						}
					}
				case []string:
					result = append(result, v...)
				}
			}
		}
	case "start with":
		for val, docIDs := range valueMap {
			if strings.HasPrefix(strings.ToLower(val), strings.ToLower(strValue)) {
				switch v := docIDs.(type) {
				case []interface{}:
					for _, id := range v {
						if idStr, ok := id.(string); ok {
							result = append(result, idStr)
						}
					}
				case []string:
					result = append(result, v...)
				}
			}
		}
	case "end with":
		for val, docIDs := range valueMap {
			if strings.HasSuffix(strings.ToLower(val), strings.ToLower(strValue)) {
				switch v := docIDs.(type) {
				case []interface{}:
					for _, id := range v {
						if idStr, ok := id.(string); ok {
							result = append(result, idStr)
						}
					}
				case []string:
					result = append(result, v...)
				}
			}
		}
	case "empty":
		if len(valueMap) == 0 {
			return []string{}
		}
	case "not empty":
		if len(valueMap) > 0 {
			for _, docIDs := range valueMap {
				switch v := docIDs.(type) {
				case []interface{}:
					for _, id := range v {
						if idStr, ok := id.(string); ok {
							result = append(result, idStr)
						}
					}
				case []string:
					result = append(result, v...)
				}
			}
		}
	case ">":
		for val, docIDs := range valueMap {
			if compareValues(val, strValue, ">") {
				switch v := docIDs.(type) {
				case []interface{}:
					for _, id := range v {
						if idStr, ok := id.(string); ok {
							result = append(result, idStr)
						}
					}
				case []string:
					result = append(result, v...)
				}
			}
		}
	case "<":
		for val, docIDs := range valueMap {
			if compareValues(val, strValue, "<") {
				switch v := docIDs.(type) {
				case []interface{}:
					for _, id := range v {
						if idStr, ok := id.(string); ok {
							result = append(result, idStr)
						}
					}
				case []string:
					result = append(result, v...)
				}
			}
		}
	case ">=":
		for val, docIDs := range valueMap {
			if compareValues(val, strValue, ">=") {
				switch v := docIDs.(type) {
				case []interface{}:
					for _, id := range v {
						if idStr, ok := id.(string); ok {
							result = append(result, idStr)
						}
					}
				case []string:
					result = append(result, v...)
				}
			}
		}
	case "<=":
		for val, docIDs := range valueMap {
			if compareValues(val, strValue, "<=") {
				switch v := docIDs.(type) {
				case []interface{}:
					for _, id := range v {
						if idStr, ok := id.(string); ok {
							result = append(result, idStr)
						}
					}
				case []string:
					result = append(result, v...)
				}
			}
		}
	default:
		// Default to equality check
		if docIDs, exists := valueMap[strValue]; exists {
			switch v := docIDs.(type) {
			case []interface{}:
				for _, id := range v {
					if idStr, ok := id.(string); ok {
						result = append(result, idStr)
					}
				}
			case []string:
				result = append(result, v...)
			}
		}
	}
	return result
}

// metaFilterValues extracts string values from a MetaFilterCondition Value which can
// be a single string, a []string, or a []interface{} (used by "in" / "not in" operators).
func metaFilterValues(value interface{}) []string {
	switch v := value.(type) {
	case string:
		parts := strings.Split(v, ",")
		result := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				result = append(result, p)
			}
		}
		return result
	case []interface{}:
		result := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				s = strings.TrimSpace(s)
				if s != "" {
					result = append(result, s)
				}
			}
		}
		return result
	case []string:
		result := make([]string, 0, len(v))
		for _, s := range v {
			s = strings.TrimSpace(s)
			if s != "" {
				result = append(result, s)
			}
		}
		return result
	default:
		return []string{fmt.Sprintf("%v", v)}
	}
}

// MetadataConditionToDocIDs applies metadata_condition against pre-loaded
// metadata and returns a comma-separated doc ID string.
// Returns "-999" when conditions are non-empty but match nothing.
//
// docUniverse is the document universe empty/not empty are evaluated against:
// every document of the queried datasets, including the ones that have no
// metadata row at all. A nil universe falls back to the documents named by the
// metadata buckets, which cannot see a row-less document. The parameter is fixed
// rather than variadic so a caller that forgets it does not silently lose those
// documents from every `empty` answer.
func MetadataConditionToDocIDs(metaData common.MetaData, metadataCondition map[string]interface{}, fieldTypes map[string]string, docUniverse []string) (string, error) {
	if metadataCondition == nil {
		return "", nil
	}
	input := common.ParseAndConvert(metadataCondition)
	if input == nil {
		return "", nil
	}
	normalized, err := common.NormalizeMetaConditions(input.Conditions, fieldTypes)
	if err != nil {
		return "", err
	}
	input.Conditions = normalized
	input.DocIDs = metaData.DocIDs()
	if docUniverse != nil {
		input.DocIDs = docUniverse
	}
	filtered := common.MetaFilter(metaData, input)

	rawConditions, _ := metadataCondition["conditions"].([]interface{})
	if filtered == nil {
		// All conditions were vacuously true (e.g. `empty` on a key absent
		// from every row), so the metadata must not narrow the scope.
		return "", nil
	}
	if len(rawConditions) > 0 && len(filtered) == 0 {
		return "-999", nil
	}
	if len(filtered) == 0 {
		return "", nil
	}
	return strings.Join(filtered, ","), nil
}

// MetaFilterConditionsNeedDocUniverse reports whether any condition is `empty`
// or `not empty` and therefore needs the document universe.
func MetaFilterConditionsNeedDocUniverse(conditions []MetaFilterCondition) bool {
	for _, condition := range conditions {
		switch common.NormalizeOperator(condition.Op) {
		case "empty", "not empty":
			return true
		}
	}
	return false
}

// NormalizeMetaFilterConditions validates condition shapes and rewrites
// collection-valued equality into set membership. When field types cannot be
// read the conditions are returned unvalidated rather than rejected.
func NormalizeMetaFilterConditions(ctx context.Context, kbIDs []string, conditions []MetaFilterCondition) ([]MetaFilterCondition, error) {
	fieldTypes, err := metadataFieldTypeNames(ctx, kbIDs)
	if err != nil {
		common.Warn("metadata field types unavailable; skipping condition validation", zap.Error(err))
		return append([]MetaFilterCondition(nil), conditions...), nil
	}
	return normalizeMetaFilterConditions(conditions, fieldTypes)
}

// normalizeMetaFilterConditions is the pure half of
// NormalizeMetaFilterConditions, with field types supplied by the caller.
func normalizeMetaFilterConditions(conditions []MetaFilterCondition, fieldTypes map[string]string) ([]MetaFilterCondition, error) {
	commonConditions := make([]common.MetaCondition, 0, len(conditions))
	for _, condition := range conditions {
		commonConditions = append(commonConditions, common.MetaCondition{
			Operator: condition.Op,
			Key:      condition.Key,
			Value:    condition.Value,
		})
	}

	normalized, err := common.NormalizeMetaConditions(commonConditions, fieldTypes)
	if err != nil {
		return nil, err
	}

	out := make([]MetaFilterCondition, 0, len(normalized))
	for _, condition := range normalized {
		out = append(out, MetaFilterCondition{
			Key:       condition.Key,
			Value:     condition.Value,
			Op:        condition.Operator,
			FieldType: condition.FieldType,
		})
	}
	return out, nil
}

// metadataFieldTypeNames resolves the declared metadata types for the given
// datasets; errors are returned so callers can distinguish them from unknown types.
func metadataFieldTypeNames(ctx context.Context, kbIDs []string) (map[string]string, error) {
	if len(kbIDs) == 0 || dao.DB == nil {
		return nil, nil
	}
	fieldTypes, err := NewMetadataService().GetMetadataFieldTypeNames(ctx, kbIDs)
	if err != nil {
		return nil, err
	}
	return fieldTypes, nil
}

// metadataPushdownService returns the service the filter pushes down through.
// It is a variable so tests can install a fake engine.
var metadataPushdownService = func() *MetadataService { return NewMetadataService() }

// MetaDataLoader reads the flattened metadata of a dataset set together with the
// document universe `empty` / `not empty` are complemented against.
type MetaDataLoader func(ctx context.Context) (metaData common.MetaData, universe []string, err error)

// ApplyMetaDataFilterWithLoader applies metadata filtering rules and returns the
// document scope retrieval must be constrained to.
//
// Supports three modes. auto and semi_auto generate conditions via LLM from the
// metadata schema of the datasets (declarations plus the field registry), never
// from the stored values; semi_auto narrows that schema to the selected keys and
// their operator constraints. manual uses the supplied conditions. Conditions
// are pushed down to the metadata index; only manual conditions fall back to the
// in-memory filter.
//
// load is called at most once, and only for a manual filter the push-down cannot
// answer.
//
// The return value carries three outcomes:
//
//   - nil -- no narrowing: the filter produced no conditions, the datasets have
//     no metadata schema, or the generated conditions could not be evaluated;
//     callers keep their own document scope. A failed read of the metadata or
//     of its schema also returns nil together with the error, so a caller can
//     stop instead of searching without the filter.
//   - []string{NoMatchDocIDSentinel} -- manual conditions that match no
//     document.
//   - any other slice -- the documents the filter selected.
func ApplyMetaDataFilterWithLoader(
	ctx context.Context,
	metaDataFilter map[string]interface{},
	load MetaDataLoader,
	question string,
	chatRef *ChatModelRef,
	baseDocIDs []string,
	kbIDs []string,
	manualValueResolver ...ManualValueResolver,
) ([]string, error) {
	meta := &lazyMetaData{ctx: ctx, load: load}
	filtered, err := applyMetaDataFilterWithLoader(ctx, metaDataFilter, question, chatRef, baseDocIDs, kbIDs, meta, manualValueResolver...)
	return filtered, errors.Join(err, meta.err)
}

// lazyMetaData answers the flattened-metadata read at most once per filter call,
// and remembers whether it failed.
type lazyMetaData struct {
	ctx  context.Context
	load MetaDataLoader
	done bool
	meta common.MetaData
	all  []string
	err  error
}

func (l *lazyMetaData) get() (common.MetaData, []string) {
	if l == nil {
		return nil, nil
	}
	if l.done {
		return l.meta, l.all
	}
	l.done = true
	if l.load == nil {
		return nil, nil
	}
	l.meta, l.all, l.err = l.load(l.ctx)
	return l.meta, l.all
}

// metaFilterConditionMaps converts conditions to the {key, op, value,
// field_type} shape the push-down takes.
func metaFilterConditionMaps(conditions []MetaFilterCondition) []map[string]interface{} {
	condMaps := make([]map[string]interface{}, len(conditions))
	for i, c := range conditions {
		condMaps[i] = map[string]interface{}{
			"key":        c.Key,
			"op":         c.Op,
			"value":      c.Value,
			"field_type": c.FieldType,
		}
	}
	return condMaps
}

// metaFilterConditionShapes lists conditions as "key op" for the logs. The
// values are left out, because a generated value is text from the question.
func metaFilterConditionShapes(conditions []MetaFilterCondition) []string {
	shapes := make([]string, len(conditions))
	for i, c := range conditions {
		shapes[i] = c.Key + " " + c.Op
	}
	return shapes
}

// semiAutoSelection reads the keys a semi_auto filter selects and the operator
// each one is pinned to, if any.
func semiAutoSelection(metaDataFilter map[string]interface{}) ([]string, map[string]string) {
	selectedKeys := []string{}
	constraints := make(map[string]string)
	semiAuto, _ := metaDataFilter["semi_auto"].([]interface{})
	for _, item := range semiAuto {
		switch v := item.(type) {
		case string:
			selectedKeys = append(selectedKeys, v)
		case map[string]interface{}:
			if key, ok := v["key"].(string); ok {
				selectedKeys = append(selectedKeys, key)
				if op, ok := v["op"].(string); ok {
					constraints[key] = op
				}
			}
		}
	}
	return selectedKeys, constraints
}

// applyGeneratedMetaFilter is the one path of auto and semi_auto: resolve the
// schema, narrow it for semi_auto, generate conditions from it, validate them
// against it and push them down with its types. A schema that cannot be read is
// an error, because nothing is known about the filter then. Every other outcome
// that cannot narrow the search returns nil, so the caller keeps its own scope,
// and is logged with its reason. The stored metadata is never loaded.
func applyGeneratedMetaFilter(ctx context.Context, method string, metaDataFilter map[string]interface{}, question string, chatRef *ChatModelRef, baseDocIDs, kbIDs []string) ([]string, error) {
	schema, err := NewMetadataService().metaFilterSchema(ctx, kbIDs)
	if err != nil {
		common.Warn("metadata filter: the metadata schema could not be read",
			zap.String("method", method), zap.Strings("kb_ids", kbIDs), zap.Error(err))
		return nil, err
	}
	if method == "semi_auto" {
		selectedKeys, constraints := semiAutoSelection(metaDataFilter)
		var dropped []string
		schema, dropped = schema.narrow(selectedKeys, constraints)
		if len(dropped) > 0 {
			common.Warn("metadata filter: selected keys are unknown to the datasets or their operator does not fit the field type; they are not offered",
				zap.Strings("keys", dropped), zap.Strings("kb_ids", kbIDs))
		}
	}
	if len(schema) == 0 {
		common.Info("metadata filter: no usable metadata field is declared, recorded or selected for the datasets; the search is not narrowed and no model is called",
			zap.String("method", method), zap.Strings("kb_ids", kbIDs))
		return nil, nil
	}

	filters, err := genMetaFilter(ctx, chatRef, schema, question)
	if err != nil {
		common.Warn("metadata filter: generation failed; the search is not narrowed", zap.Error(err))
		return nil, nil
	}
	if len(filters.Conditions) == 0 {
		return nil, nil
	}
	conditions, logic, err := validateGeneratedMetaFilter(schema, filters)
	if err != nil {
		common.Warn("metadata filter: the generated conditions do not fit the metadata schema; the search is not narrowed", zap.Error(err))
		return nil, nil
	}
	fieldTypes := schema.fieldTypes()
	conditions, err = normalizeMetaFilterConditions(conditions, fieldTypes)
	if err != nil {
		common.Warn("metadata filter: invalid generated conditions; the search is not narrowed", zap.Error(err))
		return nil, nil
	}

	// Every offered key has a type, so the push-down gate never refuses a
	// generated condition for an unknown field. When the engine still cannot
	// answer (an index that does not exist yet, a result over the push-down
	// cap), the search is left unnarrowed instead of loading every stored value.
	docIDs, ok := metadataPushdownService().FilterDocIDsByMetaPushdownWithTypes(ctx, kbIDs, metaFilterConditionMaps(conditions), logic, fieldTypes)
	if !ok {
		common.Warn("metadata filter: the metadata index could not answer the generated conditions; the search is not narrowed",
			zap.Strings("conditions", metaFilterConditionShapes(conditions)), zap.String("logic", logic), zap.Strings("kb_ids", kbIDs))
		return nil, nil
	}
	docIDs = constrainDocIDs(baseDocIDs, docIDs)
	if len(docIDs) == 0 {
		// A generated filter is applied as a hard scope, and an empty result
		// cannot tell "outside this scope" from a wrong or invented value, so it
		// leaves the caller's scope unnarrowed rather than matching nothing.
		common.Info("metadata filter: the generated conditions match no document in the search scope; the search is not narrowed",
			zap.Strings("conditions", metaFilterConditionShapes(conditions)), zap.String("logic", logic), zap.Strings("kb_ids", kbIDs))
		return nil, nil
	}
	return docIDs, nil
}

// applyMetaDataFilterWithLoader is the filter itself; meta answers the store read
// when a manual filter needs the values and carries its failure back out.
func applyMetaDataFilterWithLoader(
	ctx context.Context,
	metaDataFilter map[string]interface{},
	question string,
	chatRef *ChatModelRef,
	baseDocIDs []string,
	kbIDs []string,
	meta *lazyMetaData,
	manualValueResolver ...ManualValueResolver,
) ([]string, error) {
	if metaDataFilter == nil {
		return baseDocIDs, nil
	}

	method, _ := metaDataFilter["method"].(string)
	switch method {
	case "auto", "semi_auto":
		return applyGeneratedMetaFilter(ctx, method, metaDataFilter, question, chatRef, baseDocIDs, kbIDs)
	case "manual":
		return applyManualMetaFilter(ctx, metaDataFilter, baseDocIDs, kbIDs, meta, manualValueResolver...), nil
	}
	return baseDocIDs, nil
}

// applyManualMetaFilter evaluates the conditions the user wrote: push-down
// first, the in-memory filter as the fallback. Invalid conditions and conditions
// that match nothing are a hard no-match, because the user named them.
func applyManualMetaFilter(
	ctx context.Context,
	metaDataFilter map[string]interface{},
	baseDocIDs []string,
	kbIDs []string,
	meta *lazyMetaData,
	manualValueResolver ...ManualValueResolver,
) []string {
	manualFilters, _ := metaDataFilter["manual"].([]interface{})
	logic := "and"
	if logicVal, ok := metaDataFilter["logic"].(string); ok {
		logic = logicVal
	}
	if len(manualFilters) == 0 {
		return baseDocIDs
	}

	// Apply manual_value_resolver callback if provided
	if len(manualValueResolver) > 0 && manualValueResolver[0] != nil {
		resolver := manualValueResolver[0]
		resolvedFilters := make([]interface{}, 0, len(manualFilters))
		for _, item := range manualFilters {
			if cond, ok := item.(map[string]interface{}); ok {
				resolvedFilters = append(resolvedFilters, resolver(cond))
			}
		}
		manualFilters = resolvedFilters
	}

	conditions := make([]MetaFilterCondition, 0, len(manualFilters))
	for _, item := range manualFilters {
		if cond, ok := item.(map[string]interface{}); ok {
			condition := MetaFilterCondition{}
			if key, ok := cond["key"].(string); ok {
				condition.Key = key
			}
			if value, exists := cond["value"]; exists {
				condition.Value = value
			}
			if op, ok := cond["op"].(string); ok {
				condition.Op = common.NormalizeOperator(op)
			}
			conditions = append(conditions, condition)
		}
	}

	filteredIDs := evaluateManualMetaFilter(ctx, conditions, logic, baseDocIDs, kbIDs, meta)
	if filteredIDs == nil {
		// Vacuously true conditions (e.g. `empty` on a missing key) must not
		// be reported as a manual no-match.
		return nil
	}
	docIDs := constrainDocIDs(baseDocIDs, filteredIDs)
	if len(docIDs) == 0 {
		// The user named these conditions, so no match is the answer.
		return []string{NoMatchDocIDSentinel}
	}
	return docIDs
}

// evaluateManualMetaFilter evaluates conditions via push-down first and falls
// back to in-memory filtering. nil means "not answered"; an empty non-nil slice
// is a definitive zero result, and invalid conditions are a hard no-match.
func evaluateManualMetaFilter(ctx context.Context, conditions []MetaFilterCondition, logic string, baseDocIDs, kbIDs []string, meta *lazyMetaData) []string {
	if len(conditions) == 0 {
		// Nothing to answer: no narrowing, and no type table to read for it.
		return nil
	}
	fieldTypes, typeErr := metadataFieldTypeNames(ctx, kbIDs)
	if typeErr != nil {
		common.Warn("metadata field types unavailable; validating conditions without them", zap.Error(typeErr))
		// Resolved and empty, not "unresolved": the push-down gate below must
		// see this as "no type is known" and keep negative operators in
		// memory, instead of asking the same unavailable table again.
		fieldTypes = map[string]string{}
	}
	normalized, err := normalizeMetaFilterConditions(conditions, fieldTypes)
	if err != nil {
		common.Warn("invalid metadata conditions", zap.Error(err))
		return []string{NoMatchDocIDSentinel}
	}
	conditions = normalized
	common.Debug("metadata filter normalized conditions",
		zap.Any("conditions", conditions),
		zap.String("logic", logic),
		zap.Any("fieldTypes", fieldTypes),
		zap.Strings("kbIDs", kbIDs),
	)

	// Push-down gate: negative operators on unknown fields stay in memory;
	// empty is pushable because the service adds row-less documents.
	if len(kbIDs) > 0 {
		condMaps := metaFilterConditionMaps(conditions)
		pushdownIDs, ok := metadataPushdownService().FilterDocIDsByMetaPushdownWithTypes(ctx, kbIDs, condMaps, logic, fieldTypes)
		common.Debug("metadata filter push-down result",
			zap.Bool("definitive", ok),
			zap.Int("count", len(pushdownIDs)),
			zap.Any("condMaps", condMaps),
			zap.String("logic", logic),
		)
		if ok {
			return pushdownIDs
		}
	}
	// In-memory fallback needs the stored values.
	storedMeta, storedUniverse := meta.get()
	if meta.err != nil {
		common.Warn("metadata store could not be read; the filter cannot be evaluated", zap.Error(meta.err))
		return nil
	}
	// Prefer the authority universe, then the retrieval scope, then buckets.
	fallbackUniverse := storedUniverse
	if fallbackUniverse == nil {
		fallbackUniverse = baseDocIDs
	}
	if fallbackUniverse == nil {
		fallbackUniverse = storedMeta.DocIDs()
	}
	return ApplyMetaFilterWithDocUniverse(storedMeta, conditions, logic, fallbackUniverse)
}

// chatMetadataDocIDs is shared by standard retrieval and the agent's corpus tools.
//
// The metadata store is read lazily: a manual filter the push-down can answer
// narrows the search without loading it, which matters on the chat hot path
// where the store read is the whole cost of the filter.
func (s *ChatPipelineService) chatMetadataDocIDs(ctx context.Context, chat *entity.Chat, question string, model *modelModule.ChatModel, docIDs, kbIDs []string) []string {
	if chat.MetaDataFilter == nil || len(*chat.MetaDataFilter) == 0 || len(kbIDs) == 0 || question == "" {
		return docIDs
	}
	var load MetaDataLoader
	if s.MetadataSvc != nil {
		load = s.MetadataSvc.Loader(kbIDs)
	}
	chatRef := &ChatModelRef{TenantID: chat.TenantID, Ref: strings.TrimSpace(chat.LLMID), Model: model}
	filtered, err := ApplyMetaDataFilterWithLoader(ctx, *chat.MetaDataFilter, load, question, chatRef, docIDs, kbIDs)
	if err != nil {
		common.Warn("loadMetaData failed; skipping meta_data_filter", zap.Error(err))
		return docIDs
	}
	if filtered != nil {
		common.Debug("meta_data_filter applied", zap.Int("filtered_count", len(filtered)), zap.Int("pre_filter_count", len(docIDs)))
		return filtered
	}
	return docIDs
}

func constrainDocIDs(baseDocIDs, filteredDocIDs []string) []string {
	filteredDocIDs = common.Deduplicate(filteredDocIDs)
	if len(baseDocIDs) == 0 {
		return filteredDocIDs
	}
	if len(filteredDocIDs) == 0 {
		return []string{}
	}

	filteredSet := make(map[string]struct{}, len(filteredDocIDs))
	for _, docID := range filteredDocIDs {
		filteredSet[docID] = struct{}{}
	}
	result := make([]string, 0, min(len(baseDocIDs), len(filteredSet)))
	seen := make(map[string]struct{}, len(baseDocIDs))
	for _, docID := range baseDocIDs {
		if _, allowed := filteredSet[docID]; !allowed {
			continue
		}
		if _, exists := seen[docID]; exists {
			continue
		}
		seen[docID] = struct{}{}
		result = append(result, docID)
	}
	return result
}
