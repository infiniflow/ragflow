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

// NormalizeParserConfigSetups cleans stored Parser setups before applying overrides.
func NormalizeParserConfigSetups(parserConfig map[string]any) map[string]any {
	result := maps.Clone(parserConfig)
	delete(result, "toc_extraction")
	for id, raw := range parserConfig {
		if params, ok := raw.(map[string]any); ok && common.IsParserComponentID(id) {
			result[id] = schema.NormalizeParserSetups(params)
		}
	}
	return result
}

// cleanComponentParams keeps only component-scoped keys recognized by
// common.IsComponentKey, and only params accepted by the DSL schema, the
// per-component table, or the component's dynamic schema. Flat fields are
// dropped with a warning.
func cleanComponentParams(schemas []ComponentParamsSchema, rawConfig map[string]interface{}) map[string]interface{} {
	return cleanComponentParamsWithLogging(schemas, rawConfig, true)
}

func buildValidComponentKeys(schemas []ComponentParamsSchema) (map[string]map[string]struct{}, map[string]ComponentParamsSchema) {
	validCPNs := make(map[string]map[string]struct{}, len(schemas))
	components := make(map[string]ComponentParamsSchema, len(schemas))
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
		components[s.CpnID] = s
	}
	return validCPNs, components
}

func prepareComponentParamsForCleaning(component ComponentParamsSchema, params map[string]any) (map[string]any, map[string]struct{}, map[string]bool, bool) {
	if component.ComponentName == schema.ComponentNameGeneralChunker {
		params = normalizeGeneralComponentParams(params)
	}
	isParser := common.IsParserComponent(component.CpnID, component.ComponentName)
	var globalOptions map[string]bool
	if isParser {
		params = schema.NormalizeParserSetups(params)
		globalOptions = schema.ParserGlobalOptions(params)
	}
	var dynamicWhitelist map[string]struct{}
	switch {
	case common.IsExtractorComponent(component.CpnID, component.ComponentName):
		dynamicWhitelist = extractorValidParamKeys
		params = normalizeExtractorOverrides(params, component.ParamsDefaults)
	case common.IsCompilerComponentID(component.CpnID):
		dynamicWhitelist = llmRuntimeParamKeys
	}
	return params, dynamicWhitelist, globalOptions, isParser
}

func filterComponentParams(cpnID string, params map[string]any, validKeys, dynamicWhitelist map[string]struct{}, globalOptions map[string]bool, isParser, warn bool) map[string]any {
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
		if warn {
			common.Warn("cleanComponentParams: dropping unknown param",
				zap.String("cpnID", cpnID), zap.String("param", pk))
		}
	}
	return cleaned
}

func cleanComponentParamsWithLogging(schemas []ComponentParamsSchema, rawConfig map[string]interface{}, warn bool) map[string]interface{} {
	validCPNs, components := buildValidComponentKeys(schemas)

	result := make(map[string]interface{}, len(rawConfig))
	for key, val := range rawConfig {
		if key == "toc_extraction" {
			continue
		}
		if !common.IsComponentKey(key) {
			if warn {
				common.Warn("cleanComponentParams: dropping legacy flat field",
					zap.String("key", key))
			}
			continue
		}
		validKeys, ok := validCPNs[key]
		if !ok {
			if warn {
				common.Warn("cleanComponentParams: dropping unknown cpnID",
					zap.String("cpnID", key))
			}
			continue
		}
		params, ok := val.(map[string]any)
		if !ok {
			continue
		}
		prepared, dynamicWhitelist, globalOptions, isParser := prepareComponentParamsForCleaning(components[key], params)
		cleaned := filterComponentParams(key, prepared, validKeys, dynamicWhitelist, globalOptions, isParser, warn)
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
func normalizeExtractorOverrides(raw, defaults map[string]any) map[string]any {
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

	applyEditionExtractorOverrides(out, defaults)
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

// NormalizeBuiltinParserConfig returns a complete component-scoped parser_config
// for a built-in parsing pipeline (pipelineID empty). Stored component params
// and Parser file-family overrides are preserved while missing template
// components and missing file families are backfilled from the embedded
// built-in template. Custom canvas pipelines (non-empty pipelineID) and
// unknown parser IDs are returned unchanged.
func NormalizeBuiltinParserConfig(parserID string, pipelineID *string, stored entity.JSONMap) entity.JSONMap {
	if pipelineID != nil && strings.TrimSpace(*pipelineID) != "" {
		return stored
	}
	registry, err := DefaultRegistry()
	if err != nil || registry == nil {
		return stored
	}
	schemas, ok := registry.DatasetComponentSchemas(parserID)
	if !ok || len(schemas) == 0 {
		return stored
	}
	raw := map[string]interface{}(stored)
	cleaned := cleanComponentParamsWithLogging(schemas, raw, false)
	result := make(entity.JSONMap, len(schemas)+1)
	for _, component := range schemas {
		result[component.CpnID] = mergeBuiltinComponentDefaults(component, cleaned[component.CpnID])
	}
	if meta, ok := raw["metadata"].(map[string]any); ok && isModularMetadataGroup(meta) {
		result["metadata"] = common.DeepCopyValue(meta)
	}
	return result
}

func mergeBuiltinComponentDefaults(component ComponentParamsSchema, cleanedVal any) map[string]any {
	base, _ := common.DeepCopyValue(component.ParamsDefaults).(map[string]any)
	if base == nil {
		base = make(map[string]any)
	}
	over, ok := cleanedVal.(map[string]any)
	if !ok {
		return base
	}
	isParser := common.IsParserComponent(component.CpnID, component.ComponentName)
	for k, v := range over {
		if isParser {
			if baseMap, baseIsMap := base[k].(map[string]any); baseIsMap {
				if overMap, overIsMap := v.(map[string]any); overIsMap {
					base[k] = mergeBuiltinParserSubMap(k, baseMap, overMap)
					continue
				}
			}
		}
		base[k] = common.DeepCopyValue(v)
	}
	return base
}

// mergeBuiltinParserSubMap overlays a stored Parser family (or vlm) map onto
// the template's default map so sparse migrated setups retain template defaults
// such as parse_method or remove_toc.
func mergeBuiltinParserSubMap(key string, baseMap, overMap map[string]any) map[string]any {
	if key == "image" {
		// Preserve legacy image setups that omit ocr_enabled verbatim so the
		// template default does not flip OCR back on over a VLM reference.
		if _, hasSwitch := overMap["ocr_enabled"]; !hasSwitch && len(overMap) > 0 {
			return common.DeepCopyValue(overMap).(map[string]any)
		}
	}
	merged, _ := common.DeepCopyValue(baseMap).(map[string]any)
	if merged == nil {
		merged = make(map[string]any, len(overMap))
	}
	for k, v := range overMap {
		merged[k] = common.DeepCopyValue(v)
	}
	return merged
}

func isModularMetadataGroup(meta map[string]any) bool {
	if _, hasEnabled := meta["enabled"].(bool); !hasEnabled {
		return false
	}
	switch meta["built_in_metadata"].(type) {
	case []any, []map[string]any, []common.MetadataFieldDef:
		return true
	default:
		return false
	}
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
