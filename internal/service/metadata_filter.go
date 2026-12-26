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
	"fmt"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/rag/prompts"
	"regexp"

	"strconv"
	"strings"
	"time"

	"github.com/kaptinlin/jsonrepair"

	"go.uber.org/zap"

	modelModule "ragflow/internal/entity/models"
)

var extraNewlinesRe = regexp.MustCompile(`\n{3,}`)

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

// metaFilterIfBlock matches one {% if name %}...{% endif %} block of
// meta_filter.md, together with the newline after each tag so a dropped or
// unwrapped block leaves no stray blank line (Jinja's trim_blocks).
func metaFilterIfBlock(name string) *regexp.Regexp {
	return regexp.MustCompile(`(?s)\{%\s*if\s+` + name + `\s*%\}\n?(.*?)\{%\s*endif\s*%\}\n?`)
}

var (
	metaFilterConstraintsBlock  = metaFilterIfBlock("constraints")
	metaFilterDescriptionsBlock = metaFilterIfBlock("metadata_descriptions")
)

// renderMetaFilterTemplate renders a Jinja2-like meta filter template by name.
func renderMetaFilterTemplate(name, currentDate, metadataKeys, question, constraints, descriptions string) (string, error) {
	templateContent, err := (prompts.EmbeddedPromptLoader{}).Load(name)
	if err != nil {
		return "", err
	}

	// Resolve the conditional blocks before substituting any value, so text
	// coming from the question or a dataset owner's description is never
	// parsed as template syntax.
	result := templateContent
	for _, block := range []struct {
		re   *regexp.Regexp
		keep bool
	}{
		{metaFilterConstraintsBlock, constraints != ""},
		{metaFilterDescriptionsBlock, descriptions != ""},
	} {
		if block.keep {
			result = block.re.ReplaceAllString(result, "$1")
		} else {
			result = block.re.ReplaceAllString(result, "")
		}
	}

	// A single pass: a substituted value is not scanned for further placeholders.
	result = strings.NewReplacer(
		"{{ current_date }}", currentDate,
		"{{ metadata_keys }}", metadataKeys,
		"{{ user_question }}", question,
		"{{ constraints }}", constraints,
		"{{ metadata_descriptions }}", descriptions,
	).Replace(result)

	// Clean up any extra newlines from removed blocks
	result = extraNewlinesRe.ReplaceAllString(result, "\n\n")

	return strings.TrimSpace(result), nil
}

// genMetaFilterPrompt builds the prompt for LLM-based metadata filter generation
func genMetaFilterPrompt(metaDataJSON, question, constraintsJSON, descriptionsJSON, currentDate string) string {
	prompt, err := renderMetaFilterTemplate("meta_filter", currentDate, metaDataJSON, question, constraintsJSON, descriptionsJSON)
	if err != nil {
		common.Warn("Failed to render meta filter template, using fallback", zap.Error(err))
		// Fallback to empty prompt
		return ""
	}
	return prompt
}

// metaFilterDescriptionLimit caps the characters of a single metadata key
// description that reach the meta_filter prompt.
const metaFilterDescriptionLimit = 1024

// capMetaFilterDescription truncates a description to metaFilterDescriptionLimit.
//
// A description is a legend for a value space, but the dataset config accepts
// 65535 characters per key. This prompt carries no token budgeting, and a
// description long enough to crowd out the value space, the question or the
// answer costs the filter entirely.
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

// offeredMetaKeyDescriptions renders the key descriptions for the prompt, as a
// JSON object, or "" when none apply.
//
// Only the keys actually offered are kept: a semi_auto call narrows the key
// set deliberately, and a description for a key the model cannot filter on is
// noise it may act upon.
func offeredMetaKeyDescriptions(offeredKeys map[string][]string, descriptions map[string]string) string {
	offered := make(map[string]string, len(descriptions))
	for key, description := range descriptions {
		if _, ok := offeredKeys[key]; !ok || strings.TrimSpace(description) == "" {
			continue
		}
		offered[key] = capMetaFilterDescription(description)
	}
	if len(offered) == 0 {
		return ""
	}
	encoded, err := marshalMetaFilterPromptJSON(offered)
	if err != nil {
		return ""
	}
	return encoded
}

// GenMetaFilter generates filter conditions using LLM based on metadata and question.
//
// descriptions optionally maps a metadata key to what it means, for value
// spaces whose values are codes the model cannot interpret on sight ("SP",
// "DRP"). They come from the datasets' own metadata config; see
// loadMetaKeyDescriptions.
func GenMetaFilter(ctx context.Context, chatModel *modelModule.ChatModel, metaData common.MetaData, question string, constraints map[string]string, descriptions map[string]string) (*MetaFilterResult, error) {
	if chatModel == nil {
		return nil, fmt.Errorf("chat model is nil")
	}

	if len(metaData) == 0 {
		return &MetaFilterResult{Conditions: []MetaFilterCondition{}, Logic: "and"}, nil
	}

	// Build metadata structure for prompt
	metaDataStructure := make(map[string][]string)
	for key, values := range metaData {
		keys := make([]string, 0, len(values))
		for k := range values {
			keys = append(keys, k)
		}
		metaDataStructure[key] = keys
	}

	metaDataJSON, _ := json.Marshal(metaDataStructure)
	constraintsJSON := ""
	if constraints != nil {
		constraintsBytes, _ := json.Marshal(constraints)
		constraintsJSON = string(constraintsBytes)
	}

	// Build the prompt
	currentDate := time.Now().Format("2006-01-02")
	descriptionsJSON := offeredMetaKeyDescriptions(metaDataStructure, descriptions)
	systemPrompt := genMetaFilterPrompt(string(metaDataJSON), question, constraintsJSON, descriptionsJSON, currentDate)

	return requestMetaFilter(ctx, chatModel, systemPrompt)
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
	response, err := chatModel.ChatWithMessages(ctx, messages, nil, nil)
	if err != nil {
		common.Warn("ChatWithMessages failed for GenMetaFilter",
			zap.String("model",

				*chatModel.ModelName),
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

	common.Info("GenMetaFilter result", zap.Any("conditions", result.Conditions), zap.String("logic", result.Logic))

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

// loadMetaKeyDescriptions returns what each metadata key means, as declared in
// the datasets' own metadata config (parser_config.metadata, edited at
// /datasets/<id>/metadata/config). The parse-time extractor already reads it;
// the filter generator needs it too, or a value space made of codes leaves it
// nothing to map the wording of a question onto.
//
// Best effort, and only called for the LLM-driven methods, so manual filters
// never pay for the dataset reads. A dataset without a config contributes
// nothing, and the first non-empty description for a key wins when several
// datasets are searched together. A variable so tests can stub the database.
var loadMetaKeyDescriptions = func(ctx context.Context, kbIDs []string) map[string]string {
	return metaKeyDescriptions(loadDeclaredMetaFields(ctx, kbIDs))
}

// loadDeclaredMetaFields reads the metadata fields the datasets declare, or nil
// when they cannot be read. It never touches the stored metadata values.
func loadDeclaredMetaFields(ctx context.Context, kbIDs []string) []common.MetadataFieldDef {
	if len(kbIDs) == 0 || dao.DB == nil {
		return nil
	}
	fields, err := NewMetadataService().DeclaredMetadataFields(ctx, kbIDs)
	if err != nil {
		common.Warn("Declared metadata fields could not be read", zap.Strings("kb_ids", kbIDs), zap.Error(err))
		return nil
	}
	return fields
}

// metaKeyDescriptions folds declared metadata fields into {key: description},
// the first non-empty description for a key winning.
func metaKeyDescriptions(fields []common.MetadataFieldDef) map[string]string {
	out := make(map[string]string, len(fields))
	for _, field := range fields {
		description := strings.TrimSpace(field.Description)
		if description == "" {
			continue
		}
		if _, seen := out[field.Key]; !seen {
			out[field.Key] = description
		}
	}
	return out
}

// genMetaFilterWithFailover runs the GenMetaFilter LLM call under the shared
// gp- group failover: a member failure flips that member inactive and retries
// on the next member. A nil chatRef (or one that resolves to no model)
// surfaces the same error a nil GenMetaFilter model does, so the caller's
// degrade path — keep the caller's own document scope — is unchanged.
func genMetaFilterWithFailover(ctx context.Context, chatRef *ChatModelRef, metaData common.MetaData, question string, constraints map[string]string, descriptions map[string]string) (*MetaFilterResult, error) {
	var filters *MetaFilterResult
	err := chatRef.Invoke(ctx, func(ctx context.Context, chatModel *modelModule.ChatModel) error {
		result, gerr := GenMetaFilter(ctx, chatModel, metaData, question, constraints, descriptions)
		filters = result
		return gerr
	})
	return filters, err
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
// Supports three modes: auto and semi_auto generate conditions via LLM, manual
// uses the supplied conditions. When kbIDs is supplied, conditions are pushed
// down to the metadata index first; the in-memory filter is the fallback.
//
// With "schema_only": true, auto and semi_auto generate the conditions from the
// metadata fields the datasets declare instead of from the stored values. A field
// no dataset declares is then not filterable, and when nothing is declared the
// search stays unnarrowed without an LLM call.
//
// load is called at most once and only when the filter needs the stored values:
// always for auto/semi_auto, and only when push-down is not viable for manual
// and schema-only filters.
//
// The return value carries three outcomes:
//
//   - nil -- no narrowing: the filter produced no conditions or selected
//     nothing; callers keep their own document scope. A loader error also
//     returns nil together with the error.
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
	filtered := applyMetaDataFilterWithLoader(ctx, metaDataFilter, question, chatRef, baseDocIDs, kbIDs, meta, manualValueResolver...)
	return filtered, meta.err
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

// applyMetaDataFilterWithLoader is the filter itself; meta answers the store read
// when the filter needs the values and carries its failure back out.
func applyMetaDataFilterWithLoader(
	ctx context.Context,
	metaDataFilter map[string]interface{},
	question string,
	chatRef *ChatModelRef,
	baseDocIDs []string,
	kbIDs []string,
	meta *lazyMetaData,
	manualValueResolver ...ManualValueResolver,
) []string {
	if metaDataFilter == nil {
		return baseDocIDs
	}

	method, _ := metaDataFilter["method"].(string)
	schemaOnly, _ := metaDataFilter["schema_only"].(bool)

	// runMetadataFilter evaluates conditions via push-down first and falls back
	// to in-memory filtering. nil means "not answered" (fall back); an empty
	// non-nil slice is a definitive zero result. Invalid generated conditions
	// leave the search unnarrowed; invalid manual conditions are a hard no-match.
	runMetadataFilter := func(conditions []MetaFilterCondition, logic string, generated bool) []string {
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
			if generated {
				common.Warn("invalid generated metadata conditions; leaving the search unnarrowed", zap.Error(err))
				return nil
			}
			common.Warn("invalid metadata conditions", zap.Error(err))
			return []string{NoMatchDocIDSentinel}
		}
		conditions = normalized
		common.Debug("metadata filter normalized conditions",
			zap.Any("conditions", conditions),
			zap.String("logic", logic),
			zap.Bool("generated", generated),
			zap.Any("fieldTypes", fieldTypes),
			zap.Strings("kbIDs", kbIDs),
		)

		// Push-down gate: negative operators on unknown fields stay in memory;
		// empty is pushable because the service adds row-less documents.
		if len(conditions) > 0 && len(kbIDs) > 0 {
			condMaps := make([]map[string]interface{}, len(conditions))
			for i, c := range conditions {
				condMaps[i] = map[string]interface{}{
					"key":        c.Key,
					"op":         c.Op,
					"value":      c.Value,
					"field_type": c.FieldType,
				}
			}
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

	// runSchemaOnlyFilter generates the conditions from the declared schema and
	// evaluates them like any other generated conditions.
	runSchemaOnlyFilter := func(schema map[string]metaFilterFieldSchema, constraints map[string]string) []string {
		if len(schema) == 0 {
			// Nothing is declared to filter on, so there is nothing to ask.
			return baseDocIDs
		}
		filters, err := genMetaFilterFromSchema(ctx, chatRef, schema, question, constraints)
		if err != nil {
			common.Warn("Failed to generate meta filter from the metadata schema", zap.Error(err))
			return baseDocIDs
		}
		docIDs := constrainDocIDs(baseDocIDs, runMetadataFilter(filters.Conditions, filters.Logic, true))
		if len(docIDs) == 0 {
			return nil
		}
		return docIDs
	}

	switch method {
	case "auto":
		if schemaOnly {
			return runSchemaOnlyFilter(declaredMetaFilterSchema(loadDeclaredMetaFields(ctx, kbIDs)), nil)
		}
		// The generator reads the stored values, so this method always loads.
		storedMeta, _ := meta.get()
		if meta.err != nil {
			return nil
		}
		filters, err := genMetaFilterWithFailover(ctx, chatRef, storedMeta, question, nil, loadMetaKeyDescriptions(ctx, kbIDs))
		if err != nil {
			common.Warn("Failed to generate meta filter", zap.Error(err))
			return baseDocIDs
		}
		filteredIDs := runMetadataFilter(filters.Conditions, filters.Logic, true)
		docIDs := constrainDocIDs(baseDocIDs, filteredIDs)
		if len(docIDs) == 0 {
			// No conditions, or conditions that selected nothing: the model was
			// not able to narrow the search, so it stays unnarrowed.
			return nil
		}
		return docIDs

	case "semi_auto":
		selectedKeys := []string{}
		constraints := make(map[string]string)

		if semiAuto, ok := metaDataFilter["semi_auto"].([]interface{}); ok {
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
		}

		if schemaOnly {
			declared := declaredMetaFilterSchema(loadDeclaredMetaFields(ctx, kbIDs))
			selected := make(map[string]metaFilterFieldSchema, len(selectedKeys))
			for _, key := range selectedKeys {
				if field, ok := declared[key]; ok {
					selected[key] = field
				} else {
					delete(constraints, key)
				}
			}
			return runSchemaOnlyFilter(selected, constraints)
		}

		if len(selectedKeys) > 0 {
			// Filter metadata to only selected keys. The generator reads them,
			// so this method always loads.
			storedMeta, _ := meta.get()
			if meta.err != nil {
				return nil
			}
			filteredMeta := make(common.MetaData)
			for _, key := range selectedKeys {
				if val, exists := storedMeta[key]; exists {
					filteredMeta[key] = val
				}
			}

			if len(filteredMeta) > 0 {
				filters, err := genMetaFilterWithFailover(ctx, chatRef, filteredMeta, question, constraints, loadMetaKeyDescriptions(ctx, kbIDs))
				if err != nil {
					common.Warn("Failed to generate meta filter", zap.Error(err))
					return baseDocIDs
				}
				filteredIDs := runMetadataFilter(filters.Conditions, filters.Logic, true)
				docIDs := constrainDocIDs(baseDocIDs, filteredIDs)
				if len(docIDs) == 0 {
					return nil
				}
				return docIDs
			}
		}

	case "manual":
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

		filteredIDs := runMetadataFilter(conditions, logic, false)
		if filteredIDs == nil {
			// Vacuously true conditions (e.g. `empty` on a missing key) must not
			// be reported as a manual no-match.
			return nil
		}
		docIDs := constrainDocIDs(baseDocIDs, filteredIDs)
		if len(manualFilters) > 0 && len(docIDs) == 0 {
			// The user named these conditions, so no match is the answer.
			return []string{NoMatchDocIDSentinel}
		}
		return docIDs
	}

	return baseDocIDs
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
