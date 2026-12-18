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

package pipeline

import (
	"maps"
	"reflect"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	parserchunk "ragflow/internal/parser/chunk"

	"go.uber.org/zap"
)

// llmRuntimeParamKeys contains generic LLM hyper-parameters and UI switches common to LLM-based components.
var llmRuntimeParamKeys = map[string]struct{}{
	"llm_id":                  {},
	"temperature":             {},
	"top_p":                   {},
	"max_tokens":              {},
	"presence_penalty":        {},
	"frequency_penalty":       {},
	"outputs":                 {},
	"parameter":               {},
	"thinking":                {},
	"temperatureEnabled":      {},
	"topPEnabled":             {},
	"presencePenaltyEnabled":  {},
	"frequencyPenaltyEnabled": {},
	"maxTokensEnabled":        {},
}

// extractorValidParamKeys is dynamically derived from schema.ExtractorParam + LLM hyper-parameters.
var extractorValidParamKeys = func() map[string]struct{} {
	keys := extractJSONTags(schema.ExtractorParam{})
	for k := range llmRuntimeParamKeys {
		keys[k] = struct{}{}
	}
	return keys
}()

// Extractor fields owned by the pipeline definition are excluded from per-run and saved overrides.
var extractorDefinitionKeys []string

// extractorParamCloneKeys lists the modular Extractor sub-objects that
// normalizeExtractorOverrides clones one level deep.
var extractorParamCloneKeys = []string{
	"keywords", "questions", "tags", "summary", "metadata",
}

// componentParamSchemaKeys maps a DSL component_name (lower-cased) to the
// param keys its param schema declares. cleanComponentParams unions these with
// the keys a template already bakes, so a param the component can read is
// never dropped just because a template — or a canvas snapshot saved before
// the param existed — does not carry it.
//
// Components whose accepted keys are defined by the DSL itself (Parser file
// families) or whose param struct is not part of the schema package
// (GeneralChunker, QAChunker) stay out of this table; Extractor and Compiler
// keep their dynamic whitelists.
// titleChunkerPersistenceKeys are per-method config keys the frontend
// persists alongside the runtime params (see transformTitleChunkerParams in
// web/src/pages/agent/utils.ts). The runtime components only read
// levels/hierarchy/chunk_token_cap for the active method and never touch
// these; they are whitelisted so the stored config keeps the Hierarchy and
// Group configurations independent of each other.
var titleChunkerPersistenceKeys = map[string]struct{}{
	"hierarchyRules":         {},
	"groupRules":             {},
	"hierarchyHierarchy":     {},
	"hierarchyGroup":         {},
	"hierarchyChunkTokenCap": {},
	"groupChunkTokenCap":     {},
}

// unionParamKeys merges key sets into one for componentParamSchemaKeys entries.
func unionParamKeys(sets ...map[string]struct{}) map[string]struct{} {
	merged := make(map[string]struct{})
	for _, set := range sets {
		for k := range set {
			merged[k] = struct{}{}
		}
	}
	return merged
}

// titleFamilyParamKeys is the accepted-key set shared by TitleChunker and
// ManualChunker: the component schema plus the per-method persistence keys.
var titleFamilyParamKeys = unionParamKeys(
	extractJSONTags(schema.TitleChunkerParam{}),
	titleChunkerPersistenceKeys,
)

var componentParamSchemaKeys = map[string]map[string]struct{}{
	strings.ToLower(schema.ComponentNameTitleChunker): titleFamilyParamKeys,
	// ManualChunker reuses TitleChunkerParam. It pins method=group and is exempt
	// from the token cap, so method, chunk_token_cap and include_heading_content
	// (hierarchy-only) are accepted here but ignored by the component — the
	// operator form omits them for the same reason.
	strings.ToLower(schema.ComponentNameManualChunker): titleFamilyParamKeys,
	strings.ToLower(schema.ComponentNameTokenChunker):  extractJSONTags(schema.TokenChunkerParam{}),
	strings.ToLower(schema.ComponentNameTableChunker):  extractJSONTags(schema.TableChunkerParam{}),
	strings.ToLower(schema.ComponentNameTokenizer):     extractJSONTags(schema.TokenizerParam{}),
}

// extractJSONTags returns all top-level json tag names from a struct.
func extractJSONTags(v any) map[string]struct{} {
	tags := make(map[string]struct{})
	t := reflect.TypeOf(v)
	if t == nil {
		return tags
	}
	if t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return tags
	}
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		name := strings.Split(tag, ",")[0]
		if name != "" {
			tags[name] = struct{}{}
		}
	}
	return tags
}

// NormalizeParserConfigSetups flattens stored Parser setups before preview
// limits are applied and per-component overrides are merged into the DSL.
func NormalizeParserConfigSetups(parserConfig map[string]any) map[string]any {
	result := maps.Clone(parserConfig)
	for id, raw := range parserConfig {
		if params, ok := raw.(map[string]any); ok && common.IsParserComponentID(id) {
			result[id] = schema.FlattenLegacyParserSetups(params)
		}
	}
	return result
}

// cleanComponentParams keeps only component-scoped keys recognized by
// common.IsComponentKey, and only params accepted by the DSL schema, the
// per-component table, or the component's dynamic schema. Flat fields are
// dropped with a warning.
func cleanComponentParams(schemas []ComponentParamsSchema, rawConfig map[string]interface{}) map[string]interface{} {
	validCPNs := make(map[string]map[string]struct{}, len(schemas))
	componentNames := make(map[string]string, len(schemas))
	for _, s := range schemas {
		keys := make(map[string]struct{}, len(s.ParamsDefaults))
		for k := range s.ParamsDefaults {
			keys[k] = struct{}{}
		}
		if strings.HasSuffix(s.ComponentName, "Chunker") {
			keys[schema.ImageStrategyKey] = struct{}{}
		}
		if s.ComponentName == schema.ComponentNameGeneralChunker {
			keys["delimiters"] = struct{}{}
		}
		if common.IsParserComponent(s.CpnID, s.ComponentName) {
			keys["enable_vision_enhancement"] = struct{}{}
			keys["vlm"] = struct{}{}
		}
		if IsChunkerComponent(s.CpnID) {
			keys["enable_children"] = struct{}{}
			// parent_child is the component-scoped home of the parent/child
			// split setting; it must survive cleaning so the chunker node keeps
			// it (ApplyParentChildChunkerConfig derives children_delimiters
			// from it). No flat top-level parent_child is accepted.
			keys["parent_child"] = struct{}{}
		}
		for k := range componentParamSchemaKeys[strings.ToLower(s.ComponentName)] {
			keys[k] = struct{}{}
		}
		validCPNs[s.CpnID] = keys
		componentNames[s.CpnID] = s.ComponentName
	}

	result := make(map[string]interface{}, len(rawConfig))
	for key, val := range rawConfig {
		if !common.IsComponentKey(key) {
			common.Warn("cleanComponentParams: dropping legacy flat field",
				zap.String("key", key))
			continue
		}
		validKeys, ok := validCPNs[key]
		if !ok {
			common.Warn("cleanComponentParams: dropping unknown cpnID",
				zap.String("cpnID", key))
			continue
		}
		params, ok := val.(map[string]any)
		if !ok {
			continue
		}
		if componentNames[key] == schema.ComponentNameGeneralChunker {
			params = normalizeGeneralComponentParams(params)
		}
		// Legacy parser_config rows (or canvases) saved by the -era
		// frontend nest the Parser's setups under a "setups" key; lift them
		// before filtering, otherwise the families are dropped as unknown
		// params against the flat DSL schema keys.
		isParser := common.IsParserComponent(key, componentNames[key])
		if isParser {
			params = schema.FlattenLegacyParserSetups(params)
		}
		var dynamicWhitelist map[string]struct{}
		switch {
		case common.IsExtractorComponent(key, componentNames[key]):
			dynamicWhitelist = extractorValidParamKeys
			params = normalizeExtractorOverrides(params)
		case common.IsCompilerComponentID(key):
			dynamicWhitelist = llmRuntimeParamKeys
		}
		var globalOptions map[string]bool
		if isParser {
			globalOptions = schema.ParserGlobalOptions(params)
		}
		cleaned := make(map[string]any, len(params))
		for pk, pv := range params {
			if enabled, ok := globalOptions[pk]; ok {
				cleaned[pk] = enabled
				continue
			}
			if isParser {
				pv = stripParserFamilySuffix(pv)
			}
			if _, ok := validKeys[pk]; ok {
				cleaned[pk] = pv
				continue
			}
			// Extractor and dynamic components: check reflection-driven whitelist
			if _, ok := dynamicWhitelist[pk]; ok {
				cleaned[pk] = pv
				continue
			}
			common.Warn("cleanComponentParams: dropping unknown param",
				zap.String("cpnID", key), zap.String("param", pk))
		}
		if len(cleaned) > 0 {
			result[key] = cleaned
		}
	}
	return result
}

// stripParserFamilySuffix returns a copy of a Parser family setup without the
// retired suffix key. Family maps sit below the top-level param whitelist, so
// an API caller could otherwise keep the dead key alive.
func stripParserFamilySuffix(value any) any {
	setup, ok := value.(map[string]any)
	if !ok {
		return value
	}
	if _, found := setup["suffix"]; !found {
		return value
	}
	next := make(map[string]any, len(setup)-1)
	for key, item := range setup {
		if key != "suffix" {
			next[key] = item
		}
	}
	return next
}

func normalizeGeneralComponentParams(params map[string]any) map[string]any {
	var normalized map[string]any
	clone := func() map[string]any {
		if normalized == nil {
			normalized = make(map[string]any, len(params)+1)
			for key, value := range params {
				normalized[key] = value
			}
		}
		return normalized
	}
	if _, hasCanonical := params["delimiters"]; !hasCanonical {
		if value, ok := params["delimiter"].(string); ok {
			normalizedParams := clone()
			normalizedParams["delimiters"] = parserchunk.ParseDelimiterField(value)
			delete(normalizedParams, "delimiter")
		}
	} else if value, ok := params["delimiters"].(string); ok {
		clone()["delimiters"] = parserchunk.ParseDelimiterField(value)
	}
	if value, ok := params["children_delimiters"].(string); ok {
		clone()["children_delimiters"] = parserchunk.ParseDelimiterField(value)
	}
	if normalized == nil {
		return params
	}
	return normalized
}

// normalizeExtractorOverrides normalizes a raw Extractor parameters map into the canonical modular format.
func normalizeExtractorOverrides(raw map[string]any) map[string]any {
	if raw == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}

	// The modular extractor sub-objects are cloned one level deep so the
	// caller can mutate them without aliasing the request map. Any other value
	// (scalars, unknown nested maps) is carried over by reference.
	for _, key := range extractorParamCloneKeys {
		if sub, ok := out[key].(map[string]any); ok {
			cp := make(map[string]any, len(sub))
			for k, v := range sub {
				cp[k] = v
			}
			out[key] = cp
		}
	}

	for _, key := range extractorDefinitionKeys {
		delete(out, key)
	}
	return out
}

// BuildParserConfig builds the final parser_config by starting from the DSL
// defaults for every component, then overlaying the cleaned incoming overrides.
// This ensures all components from the current pipeline are present while
// stripping stale params from other pipelines. Invalid DSL returns an error.
func BuildParserConfig(dslJSON []byte, rawConfig map[string]interface{}) (entity.JSONMap, error) {
	schemas, err := extractComponentParams(dslJSON, rawConfig)
	if err != nil {
		return nil, err
	}
	cleaned := cleanComponentParams(schemas, rawConfig)
	result := make(entity.JSONMap, len(schemas))
	for _, component := range schemas {
		cpnID, params := component.CpnID, component.ParamsDefaults
		base := make(map[string]interface{}, len(params))
		for k, v := range params {
			base[k] = v
		}
		if over, ok := cleaned[cpnID]; ok {
			if om, ok := over.(map[string]any); ok {
				for k, v := range om {
					base[k] = v
				}
			}
		}
		result[cpnID] = base
	}
	return result, nil
}

// ApplyParentChildChunkerConfig derives runtime children_delimiters from the
// parent_child setting scoped onto each chunker component. The setting must live
// as a "parent_child" sub-object on the chunker node itself (component-scoped);
// flat top-level parent_child keys are not accepted.
func ApplyParentChildChunkerConfig(componentConfig entity.JSONMap, rawConfig map[string]interface{}) {
	for componentID, value := range componentConfig {
		if !IsChunkerComponent(componentID) {
			continue
		}
		params, ok := value.(map[string]interface{})
		if !ok {
			continue
		}
		parentChild, ok := params["parent_child"].(map[string]interface{})
		if !ok {
			continue
		}
		useParentChild, _ := parentChild["use_parent_child"].(bool)
		childrenDelimiters := []string{}
		if useParentChild {
			if delimiter, ok := parentChild["children_delimiter"].(string); ok {
				childrenDelimiters = parserchunk.ParseDelimiterField(delimiter)
			}
		}
		if requested, ok := rawConfig[componentID].(map[string]interface{}); ok {
			if _, provided := requested["children_delimiters"]; provided {
				continue
			}
		}
		params["children_delimiters"] = childrenDelimiters
	}
}

// IsChunkerComponent reports whether a pipeline component can split parent
// chunks into children.
func IsChunkerComponent(componentID string) bool {
	lowerID := strings.ToLower(componentID)
	return strings.HasPrefix(lowerID, strings.ToLower(schema.ComponentNameGeneralChunker)+":") ||
		strings.HasPrefix(lowerID, strings.ToLower(schema.ComponentNameTokenChunker)+":")
}
