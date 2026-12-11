package service

import (
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	parserchunk "ragflow/internal/parser/chunk"
)

// ApplyComponentScopedParserConfig scopes a dataset-level modular metadata
// config (parserConfig["metadata"] = {enabled, metadata, built_in_metadata})
// onto every Extractor node and strips the legacy flat metadata fields
// (enable_metadata / metadata_config / built_in_metadata / fields) both at the
// top level and on nodes. Legacy flat metadata forms are intentionally not
// supported. When a dataset-level modular metadata config is present it is
// authoritative and replaces each Extractor node's metadata; when absent, the
// node's own modular metadata is preserved. It mutates the provided map in
// place and returns it for convenience.
//
// The flat delimiter keys (delimiter / delimiters) at the top level are
// bridged onto the canonical GeneralChunker:SixApplesFall node so a user
// who enters a delimiter in the parser-config "Delimiter" field actually
// persists it instead of having the request return HTTP 200 and silently
// drop the value (#20497). The chunker reads delimiters from the
// component-scoped node's own params map only; without the bridge the
// flat transport key was never rewritten into a node the chunker would
// ever look at.
func ApplyComponentScopedParserConfig(
	parserConfig entity.JSONMap,
	llmID string,
) entity.JSONMap {
	if parserConfig == nil {
		parserConfig = entity.JSONMap{}
	}

	var datasetMeta map[string]any
	if mm, ok := parserConfig["metadata"].(map[string]any); ok {
		datasetMeta = cloneJSONMap(mm)
	}

	for cpnID, raw := range parserConfig {
		params, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		switch {
		case common.IsExtractorComponentID(cpnID):
			if value, _ := params["llm_id"].(string); strings.TrimSpace(value) == "" && strings.TrimSpace(llmID) != "" {
				params["llm_id"] = llmID
			}
			delete(params, "enable_metadata")
			delete(params, "metadata_config")
			delete(params, "built_in_metadata")
			delete(params, "fields")
			if datasetMeta != nil {
				params["metadata"] = cloneJSONMap(datasetMeta)
				continue
			}
			if _, ok := params["metadata"].(map[string]any); !ok {
				params["metadata"] = map[string]any{
					"enabled":           false,
					"metadata":          []any{},
					"built_in_metadata": []any{},
				}
			}
		case common.IsCompilerComponentID(cpnID):
			if value, _ := params["llm_id"].(string); strings.TrimSpace(value) == "" && strings.TrimSpace(llmID) != "" {
				params["llm_id"] = llmID
			}
		}
	}

	// Bridge flat delimiter / delimiters onto the canonical general chunker
	// node so a user who enters a delimiter in the parser-config panel has it
	// actually persisted (#20497). The chunker reads delimiters from
	// GeneralChunker:SixApplesFall.delimiters (or .delimiter); without this
	// bridge the flat transport key is silently dropped.
	if flatDelim, ok := parserConfig["delimiters"]; ok {
		bridgeFlatDelimiter(parserConfig, flatDelim)
	} else if flatDelim, ok := parserConfig["delimiter"]; ok {
		bridgeFlatDelimiter(parserConfig, flatDelim)
	}

	// Documents and datasets are uniformly component-scoped (every dataset and
	// document DSL defines an Extractor node), so the flat "metadata" transport
	// key is never a first-class config: it is scoped onto an Extractor node
	// above and then dropped here. A flat metadata object with no Extractor node
	// to receive it is invalid input and is silently dropped (no node is
	// auto-created), keeping the function free of compatibility shims.
	delete(parserConfig, "enable_metadata")
	delete(parserConfig, "metadata_config")
	delete(parserConfig, "built_in_metadata")
	delete(parserConfig, "fields")
	delete(parserConfig, "metadata")

	return parserConfig
}

// generalChunkerNodeID is the canonical identifier the GeneralChunker node
// registers under in dataset state. The chunker's Update method only reads
// from its own params map (internal/ingestion/component/chunker/general.go:69-77)
// so any flat-top-level delimiter must be bridged onto this node before it
// will take effect.
const GeneralChunkerNodeID = "GeneralChunker:SixApplesFall"

// generalChunkerNodeID keeps the package-local name used by the existing tests.
const generalChunkerNodeID = GeneralChunkerNodeID

// PeekFlatDelimiter returns the flat top-level delimiter alias ("delimiters" or
// "delimiter") without removing it from parserConfig. The lookup is
// non-destructive, so a caller can read the value and still hand the same map to
// ValidateParserConfig before bridging the value onto the chunker node. The
// alias is an unscoped key, so the validator drops it and it never counts
// toward the parser-config size limit.
func PeekFlatDelimiter(parserConfig entity.JSONMap) (any, bool) {
	if parserConfig == nil {
		return nil, false
	}
	if value, ok := parserConfig["delimiters"]; ok {
		return value, true
	}
	if value, ok := parserConfig["delimiter"]; ok {
		return value, true
	}
	return nil, false
}

// TakeFlatDelimiter removes a flat top-level delimiter alias ("delimiters" or
// "delimiter") from parserConfig and returns it. Callers that run
// ValidateParserConfig must take the value first: the validator drops every
// unscoped key, so the alias is gone before it can be bridged onto the chunker
// node (#20497).
func TakeFlatDelimiter(parserConfig entity.JSONMap) (any, bool) {
	if parserConfig == nil {
		return nil, false
	}
	if value, ok := parserConfig["delimiters"]; ok {
		delete(parserConfig, "delimiters")
		delete(parserConfig, "delimiter")
		return value, true
	}
	if value, ok := parserConfig["delimiter"]; ok {
		delete(parserConfig, "delimiter")
		return value, true
	}
	return nil, false
}

// GeneralChunkerNode returns the General chunker node's params map when the
// config carries one. A config built from a DSL whose chunker is some other
// component (Book and its TitleChunker, for instance) has no General chunker
// node, so a flat delimiter has nowhere to take effect in that pipeline.
func GeneralChunkerNode(parserConfig entity.JSONMap) (map[string]any, bool) {
	if parserConfig == nil {
		return nil, false
	}
	node, ok := parserConfig[GeneralChunkerNodeID].(map[string]any)
	return node, ok
}

// NormalizeDelimiterList converts a flat delimiter value into the canonical
// delimiter list the component-scoped write path stores: a string goes through
// the legacy delimiter grammar (ParseDelimiterField), an array is kept as a
// list of strings.
func NormalizeDelimiterList(value any) ([]string, bool) {
	switch typed := value.(type) {
	case string:
		return parserchunk.ParseDelimiterField(typed), true
	case []string:
		return typed, true
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			text, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, text)
		}
		return out, true
	}
	return nil, false
}

// BridgeFlatDelimiterOntoGeneralChunker writes a flat delimiter value onto the
// canonical General chunker node as the canonical delimiter list. It is a no-op
// when the config has no General chunker node; callers that must not silently
// drop the value check GeneralChunkerNode first.
func BridgeFlatDelimiterOntoGeneralChunker(parserConfig entity.JSONMap, value any) {
	bridgeFlatDelimiter(parserConfig, value)
}

// bridgeFlatDelimiter writes a single delimiter value into the canonical
// GeneralChunker node's params map under the canonical delimiters key as the
// canonical list, creating the node if it does not exist. Called once per
// parser_config by ApplyComponentScopedParserConfig.
func bridgeFlatDelimiter(parserConfig entity.JSONMap, value any) {
	delimiters, ok := NormalizeDelimiterList(value)
	if !ok {
		return
	}
	node, ok := parserConfig[GeneralChunkerNodeID].(map[string]any)
	if !ok {
		node = map[string]any{}
		parserConfig[GeneralChunkerNodeID] = node
	}
	node["delimiters"] = delimiters
	delete(node, "delimiter")
	delete(parserConfig, "delimiter")
	delete(parserConfig, "delimiters")
}

func cloneJSONMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch val := v.(type) {
	case nil:
		return nil
	case map[string]any:
		return cloneJSONMap(val)
	case entity.JSONMap:
		out := make(map[string]any, len(val))
		for k, vv := range val {
			out[k] = cloneValue(vv)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, vv := range val {
			out[i] = cloneValue(vv)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(val))
		for i, vv := range val {
			out[i] = cloneValue(vv).(map[string]any)
		}
		return out
	default:
		return v
	}
}
