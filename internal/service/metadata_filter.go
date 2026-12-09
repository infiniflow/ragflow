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
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/rag/prompts"
	"ragflow/internal/tokenizer"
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
	Key   string      `json:"key"`
	Value interface{} `json:"value"`
	Op    string      `json:"op"`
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

// renderMetaFilterTemplate renders the Jinja2-like template from meta_filter.md
func renderMetaFilterTemplate(currentDate, metadataKeys, question, constraints, descriptions string) (string, error) {
	templateContent, err := (prompts.EmbeddedPromptLoader{}).Load("meta_filter")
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
	prompt, err := renderMetaFilterTemplate(currentDate, metaDataJSON, question, constraintsJSON, descriptionsJSON)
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

// offeredMetaKeyDescriptions renders the key descriptions for the prompt, as a
// JSON object, or "" when none apply.
//
// Only the keys actually offered are kept: a semi_auto call narrows the key
// set deliberately, and a description for a key the model cannot filter on is
// noise it may act upon. HTML escaping is off so a description reaches the
// model as written, not with "&" turned into "\u0026".
func offeredMetaKeyDescriptions(offeredKeys map[string][]string, descriptions map[string]string) string {
	offered := make(map[string]string, len(descriptions))
	for key, description := range descriptions {
		if _, ok := offeredKeys[key]; !ok || strings.TrimSpace(description) == "" {
			continue
		}
		// A description is a legend for a value space, but the dataset config
		// accepts 65535 characters per key. Cap it: this prompt carries no
		// token budgeting, and a description long enough to crowd out the
		// value space, the question or the answer costs the filter entirely.
		if runes := []rune(description); len(runes) > metaFilterDescriptionLimit {
			description = string(runes[:metaFilterDescriptionLimit]) + "…"
		}
		offered[key] = description
	}
	if len(offered) == 0 {
		return ""
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(offered); err != nil {
		return ""
	}
	return strings.TrimSpace(buf.String())
}

// GenMetaFilter generates filter conditions using LLM based on the metadata
// value space and the question.
//
// descriptions optionally maps a metadata key to what it means, for value
// spaces whose values are codes the model cannot interpret on sight ("SP",
// "DRP"). They come from the datasets' own metadata config; see
// loadMetaKeyDescriptions.
func GenMetaFilter(ctx context.Context, chatModel *modelModule.ChatModel, valueSpace common.MetaValueSpace, question string, constraints map[string]string, descriptions map[string]string) (*MetaFilterResult, error) {
	if chatModel == nil {
		return nil, fmt.Errorf("chat model is nil")
	}

	if len(valueSpace) == 0 {
		return &MetaFilterResult{Conditions: []MetaFilterCondition{}, Logic: "and"}, nil
	}

	metaDataJSON, _ := json.Marshal(valueSpace)
	constraintsJSON := ""
	if constraints != nil {
		constraintsBytes, _ := json.Marshal(constraints)
		constraintsJSON = string(constraintsBytes)
	}

	// Build the prompt
	currentDate := time.Now().Format("2006-01-02")
	descriptionsJSON := offeredMetaKeyDescriptions(valueSpace, descriptions)
	systemPrompt := genMetaFilterPrompt(string(metaDataJSON), question, constraintsJSON, descriptionsJSON, currentDate)

	// Build user message
	userMessage := "Generate filters:"

	// The metadata block is the whole value space of the dataset, so its size is
	// set by the data rather than by anything here: one high-cardinality key can
	// push the system prompt past the model's context on its own. Left unchecked
	// the result is a failed model request rather than a degraded filter.
	//
	// Trimming to fit would be worse than refusing. The conditions returned here
	// are applied as a hard document scope, so a filter chosen from a value list
	// that lost entries excludes matching documents, and the model cannot report
	// that it only saw part of the metadata -- the answer looks exactly as
	// confident either way. So when the prompt does not fit, return no conditions
	// and skip the model call that could only produce an answer we must not use.
	// Empty conditions leave the search unscoped, which ApplyMetaDataFilter reads
	// as "no scope": a filter that fails to narrow is recoverable, one that
	// narrows to the wrong documents is not.
	//
	// A context length of 0 means it could not be resolved; tokenizer.Fit reads
	// that as its 8192 default, never as "no budget".
	contextLength := 0
	if info := chatModel.Info(); info != nil {
		contextLength = info.ContextLength
	}
	fitted, _, _ := tokenizer.Fit([]tokenizer.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userMessage},
	}, contextLength)
	if len(fitted) != 2 || fitted[0].Content != systemPrompt {
		common.Warn("GenMetaFilter: the metadata value space does not fit the model context; returning no conditions so the search stays unscoped rather than filtered on a partial value list",
			zap.Int("context_length", contextLength),
			zap.Int("keys", len(valueSpace)))
		return &MetaFilterResult{Conditions: []MetaFilterCondition{}, Logic: "and"}, nil
	}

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

// ApplyMetaFilter applies filter conditions to metadata and returns matching doc IDs.
// It converts service-layer MetaFilterCondition to common.MetaCondition, then delegates
// all conditions and their logic to common.MetaFilter which handles multi-condition
// AND/OR merging internally. This eliminates the duplicate merge logic that previously
// existed between ApplyMetaFilter and common.MetaFilter.
func ApplyMetaFilter(metaData common.MetaData, filters []MetaFilterCondition, logic string) []string {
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
		Key:      f.Key,
		Operator: common.NormalizeOperator(f.Op),
		Value:    f.Value,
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
func MetadataConditionToDocIDs(metaData common.MetaData, metadataCondition map[string]interface{}) string {
	if metadataCondition == nil {
		return ""
	}
	input := common.ParseAndConvert(metadataCondition)
	if input == nil {
		return ""
	}
	filtered := common.MetaFilter(metaData, input)

	rawConditions, _ := metadataCondition["conditions"].([]interface{})
	if len(rawConditions) > 0 && len(filtered) == 0 {
		return "-999"
	}
	if len(filtered) == 0 {
		return ""
	}
	return strings.Join(filtered, ",")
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
	if len(kbIDs) == 0 || dao.DB == nil {
		return nil
	}
	fields, err := NewMetadataService().DeclaredMetadataFields(ctx, kbIDs)
	if err != nil {
		common.Warn("Metadata key descriptions could not be read", zap.Strings("kb_ids", kbIDs), zap.Error(err))
		return nil
	}
	return metaKeyDescriptions(fields)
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
func genMetaFilterWithFailover(ctx context.Context, chatRef *ChatModelRef, valueSpace common.MetaValueSpace, question string, constraints map[string]string, descriptions map[string]string) (*MetaFilterResult, error) {
	var filters *MetaFilterResult
	err := chatRef.Invoke(ctx, func(ctx context.Context, chatModel *modelModule.ChatModel) error {
		result, gerr := GenMetaFilter(ctx, chatModel, valueSpace, question, constraints, descriptions)
		filters = result
		return gerr
	})
	return filters, err
}

// metaValueSpaceLoader reads the metadata value space the filter generator is
// shown. A package-level var so tests can drive the incomplete-read path
// without a configured doc engine.
var metaValueSpaceLoader = func(ctx context.Context, kbIDs []string) (common.MetaValueSpace, error) {
	return NewMetadataService().GetMetaValueSpaceByKBs(ctx, kbIDs)
}

// ApplyMetaDataFilter applies metadata filtering rules and returns the document
// scope retrieval must be constrained to.
// Supports three modes:
// - auto: generate filter conditions via LLM
// - semi_auto: generate conditions using selected metadata keys only via LLM
// - manual: directly filter based on provided conditions
//
// When kbIDs is supplied, metadata filters are pushed down to the doc metadata
// index (ES/Infinity) via FilterDocIdsByMetaPushdown instead of being evaluated
// in-memory. The in-memory meta_filter path remains the fallback.
//
// The return value carries three distinct outcomes:
//
//   - nil -- no metadata narrowing: the generated filter produced no
//     conditions, or conditions that selected nothing, or the value space
//     could not be read in full. Callers keep their own
//     document scope and search it unfiltered; a filter that fails to narrow is
//     recoverable, one that narrows to the wrong documents is not.
//   - []string{NoMatchDocIDSentinel} -- manual conditions that match no document.
//     Only manual mode produces the sentinel, and it means zero results on
//     purpose: the user asked for those exact conditions.
//   - any other slice -- the documents the filter selected.
//
// nil must never be turned into the sentinel: that would answer "the metadata
// was unusable" with "no documents exist", which is the one outcome the user
// did not ask for.
func ApplyMetaDataFilter(
	ctx context.Context,
	metaDataFilter map[string]interface{},
	metaData common.MetaData,
	question string,
	chatRef *ChatModelRef,
	baseDocIDs []string,
	kbIDs []string,
	manualValueResolver ...ManualValueResolver,
) []string {
	if metaDataFilter == nil {
		return baseDocIDs
	}

	method, _ := metaDataFilter["method"].(string)

	// What the model is shown. Deliberately not metaData: that is built by
	// GetFlattedMetaByKBs, which reads the doc-meta index with a fixed size cap
	// and so stops at the doc store's result window -- past it the model is
	// handed the metadata of an arbitrary prefix and asked to pick a value that
	// may not be in it. An aggregation sees every document regardless of the
	// window, and the generator only ever needs the values -- the document IDs
	// stay in metaData for the in-memory filter.
	//
	// ok=false means the value space could not be read in full, which is not the
	// same as empty: any filter generated from what did arrive could exclude
	// matching documents, so the caller skips filtering rather than substituting
	// the result-window limited scan, which is incomplete in the same way.
	var (
		valueSpace     common.MetaValueSpace
		valueSpaceRead bool
		valueSpaceOK   bool
	)
	getValueSpace := func() (common.MetaValueSpace, bool) {
		if valueSpaceRead {
			return valueSpace, valueSpaceOK
		}
		valueSpaceRead = true
		valueSpaceOK = true
		if len(kbIDs) > 0 {
			space, err := metaValueSpaceLoader(ctx, kbIDs)
			switch {
			case errors.Is(err, types.ErrMetaValueSpaceIncomplete):
				common.Warn("Metadata value space came back incomplete; skipping metadata filtering",
					zap.Strings("kb_ids", kbIDs), zap.Error(err))
				valueSpaceOK = false
				return nil, false
			case err != nil:
				common.Warn("Metadata value-space lookup failed; falling back to the flattened scan", zap.Error(err))
			default:
				valueSpace = space
			}
		}
		if len(valueSpace) == 0 {
			valueSpace = metaData.ValueSpace()
		}
		return valueSpace, true
	}

	// Helper to run metadata filter with push-down fallback
	// runMetadataFilter executes filter conditions via push-down (ES/Infinity)
	// when possible, falling back to in-memory filtering when push-down is not
	// viable or fails.
	//
	// The nil-vs-empty-slice convention (matching Python):
	//   nil        -> push-down was not viable / errored -> fall back to in-memory
	//   []string{} -> push-down succeeded but found 0 matching docs -> definitive,
	//                 do NOT fall back to in-memory (empty result is authoritative)
	runMetadataFilter := func(conditions []MetaFilterCondition, logic string) []string {
		// Try ES/Infinity push-down first
		if len(conditions) > 0 && len(kbIDs) > 0 {
			docEngine := engine.Get()
			if docEngine != nil {
				// Convert []MetaFilterCondition to []map[string]interface{}
				condMaps := make([]map[string]interface{}, len(conditions))
				for i, c := range conditions {
					condMaps[i] = map[string]interface{}{
						"key":   c.Key,
						"op":    c.Op,
						"value": c.Value,
					}
				}
				pushdownIDs := docEngine.FilterDocIdsByMetaPushdown(ctx, dao.DB, kbIDs, condMaps, logic)
				// nil  = push-down not viable / errored -> fall back to in-memory
				// non-nil (including empty slice) = push-down definitive -> use as-is
				if pushdownIDs != nil {
					return pushdownIDs
				}
			}
		}
		// Fall back to in-memory filter
		return ApplyMetaFilter(metaData, conditions, logic)
	}

	switch method {
	case "auto":
		space, ok := getValueSpace()
		if !ok {
			return nil
		}
		filters, err := genMetaFilterWithFailover(ctx, chatRef, space, question, nil, loadMetaKeyDescriptions(ctx, kbIDs))
		if err != nil {
			common.Warn("Failed to generate meta filter", zap.Error(err))
			return baseDocIDs
		}
		filteredIDs := runMetadataFilter(filters.Conditions, filters.Logic)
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

		if len(selectedKeys) > 0 {
			space, ok := getValueSpace()
			if !ok {
				return nil
			}
			// Filter the value space to only selected keys
			filteredSpace := make(common.MetaValueSpace)
			for _, key := range selectedKeys {
				if val, exists := space[key]; exists {
					filteredSpace[key] = val
				}
			}

			if len(filteredSpace) > 0 {
				filters, err := genMetaFilterWithFailover(ctx, chatRef, filteredSpace, question, constraints, loadMetaKeyDescriptions(ctx, kbIDs))
				if err != nil {
					common.Warn("Failed to generate meta filter", zap.Error(err))
					return baseDocIDs
				}
				filteredIDs := runMetadataFilter(filters.Conditions, filters.Logic)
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

		filteredIDs := runMetadataFilter(conditions, logic)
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
func (s *ChatPipelineService) chatMetadataDocIDs(ctx context.Context, chat *entity.Chat, question string, model *modelModule.ChatModel, docIDs, kbIDs []string) []string {
	if chat.MetaDataFilter == nil || len(*chat.MetaDataFilter) == 0 || len(kbIDs) == 0 || question == "" {
		return docIDs
	}
	var meta common.MetaData
	var err error
	if s.MetadataSvc != nil {
		meta, err = s.MetadataSvc.GetFlattedMetaByKBs(ctx, kbIDs)
	}
	if err != nil {
		common.Warn("loadMetaData failed; skipping meta_data_filter", zap.Error(err))
		return docIDs
	}
	chatRef := &ChatModelRef{TenantID: chat.TenantID, Ref: strings.TrimSpace(chat.LLMID), Model: model}
	if filtered := ApplyMetaDataFilter(ctx, *chat.MetaDataFilter, meta, question, chatRef, docIDs, kbIDs); filtered != nil {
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
