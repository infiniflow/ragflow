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

package esoscommon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"ragflow/internal/engine/types"
)

const (
	ChunkGroupAggregation = "chunk_groups"
	ChunkGroupPageSize    = 500
	ChunkGroupHasContent  = "ragflow_group_has_content"
)

// ChunkGroupValueScript encodes a single string or list field from _source into
// a composite-bucket keyword key that preserves original source list order and
// distinguishes scalars from lists.
const ChunkGroupValueScript = `
def value = params['_source'][params.field];
if (value instanceof String) {
    emit('s' + value);
} else if (value instanceof List) {
    StringBuilder key = new StringBuilder('l');
    for (def item : value) {
        if (item instanceof String) {
            key.append('s').append(item.replace('%', '%25').replace(params.separator, '%0A'));
        }
        key.append(params.separator);
    }
    emit(key.toString());
}`

// ChunkGroupHasContentScript emits whether _source.content_with_weight holds a
// non-empty string. An indexed-field exists check also matches empty strings.
const ChunkGroupHasContentScript = `def value = params['_source']['content_with_weight']; emit(value instanceof String && !value.isEmpty());`

var chunkGroupUnescape = strings.NewReplacer("%0A", "\n", "%25", "%")

// ChunkGroupPage is one composite-aggregation page returned by Elasticsearch or OpenSearch.
type ChunkGroupPage struct {
	AfterKey map[string]any `json:"after_key"`
	Buckets  []struct {
		Key   map[string]any `json:"key"`
		Count int64          `json:"doc_count"`
	} `json:"buckets"`
}

// ChunkGroupErrorCause is one entry in an ES/OpenSearch error root_cause array.
type ChunkGroupErrorCause struct {
	Type     string `json:"type"`
	Reason   string `json:"reason"`
	CausedBy struct {
		Reason string `json:"reason"`
	} `json:"caused_by"`
}

// ChunkGroupError represents the structured error object in an ES/OpenSearch search response.
type ChunkGroupError struct {
	Type      string                 `json:"type"`
	Reason    string                 `json:"reason"`
	RootCause []ChunkGroupErrorCause `json:"root_cause"`
}

type chunkGroupSearchResponse struct {
	TimedOut     bool                       `json:"timed_out"`
	Aggregations map[string]*ChunkGroupPage `json:"aggregations"`
	Error        ChunkGroupError            `json:"error"`
}

// GroupChunksConfig parameterizes the small transport and dialect differences
// between Elasticsearch ("runtime_mappings") and OpenSearch ("derived").
type GroupChunksConfig struct {
	EngineLabel        string
	ScriptedFieldKey   string
	BuildQuery         func(filter map[string]any, kbIDs []string) map[string]any
	PerformSearch      func(ctx context.Context, indexName string, payload []byte) (statusCode int, statusText string, body io.ReadCloser, err error)
	IsUnsupportedError func(statusCode int, respErr ChunkGroupError) bool
}

// GroupChunks drives composite-aggregation pagination and bucket decoding for
// both Elasticsearch and OpenSearch.
func GroupChunks(ctx context.Context, cfg GroupChunksConfig, req types.ChunkGroupRequest, visit types.ChunkGroupVisitor) error {
	filter := req.Filter
	if len(req.RequireAnyField) > 0 {
		filter = map[string]any{"and": []map[string]any{filter, types.AnyChunkFieldExists(req.RequireAnyField)}}
	}
	baseQuery := cfg.BuildQuery(filter, []string{req.DatasetID})
	body, composite, scriptedFields := BuildChunkGroupQuery(req, baseQuery, cfg.ScriptedFieldKey)
	_, usesScripted := body[cfg.ScriptedFieldKey]
	visitedAny := false

	for {
		page, err := searchChunkGroupsPage(ctx, cfg, req.IndexName, body, usesScripted && !visitedAny)
		if err != nil {
			return err
		}
		if page == nil || len(page.Buckets) == 0 {
			return nil
		}
		if err := emitChunkGroupBuckets(page, scriptedFields, &visitedAny, visit); err != nil {
			return err
		}
		if len(page.Buckets) < ChunkGroupPageSize || len(page.AfterKey) == 0 {
			return nil
		}
		if reflect.DeepEqual(composite["after"], page.AfterKey) {
			return fmt.Errorf("%s chunk grouping did not advance the bucket cursor", cfg.EngineLabel)
		}
		composite["after"] = page.AfterKey
	}
}

func emitChunkGroupBuckets(page *ChunkGroupPage, scriptedFields []string, visitedAny *bool, visit types.ChunkGroupVisitor) error {
	for _, bucket := range page.Buckets {
		for _, field := range scriptedFields {
			if key, ok := bucket.Key[field]; ok {
				bucket.Key[field] = DecodeChunkGroupValue(key)
			}
		}
		*visitedAny = true
		if err := visit(types.ChunkGroup{Fields: bucket.Key, Count: bucket.Count}); err != nil {
			return err
		}
	}
	return nil
}

// BuildChunkGroupQuery constructs the composite aggregation search body.
// scriptedFieldKey is "runtime_mappings" for Elasticsearch and "derived" for OpenSearch.
func BuildChunkGroupQuery(req types.ChunkGroupRequest, query map[string]any, scriptedFieldKey string) (body, composite map[string]any, scriptedFields []string) {
	sources := make([]map[string]any, 0, len(req.Fields))
	scriptedDefs := make(map[string]any)
	for i, field := range req.Fields {
		groupField := field
		if !req.GroupByMember && !slices.Contains(req.ScalarFields, field) {
			groupField = fmt.Sprintf("ragflow_group_value_%d", i)
			scriptedFields = append(scriptedFields, field)
			scriptedDefs[groupField] = map[string]any{
				"type": "keyword",
				"script": map[string]any{
					"source": ChunkGroupValueScript,
					"params": map[string]string{"field": field, "separator": "\n"},
				},
			}
		}
		sources = append(sources, map[string]any{field: map[string]any{
			"terms": map[string]any{"field": groupField, "missing_bucket": true},
		}})
	}
	composite = map[string]any{"size": ChunkGroupPageSize, "sources": sources}
	if req.RequireNonEmptyContent {
		// An indexed-field exists check also matches empty strings.
		scriptedDefs[ChunkGroupHasContent] = map[string]any{
			"type":   "boolean",
			"script": ChunkGroupHasContentScript,
		}
		query = map[string]any{"bool": map[string]any{"filter": []any{
			query,
			map[string]any{"term": map[string]bool{ChunkGroupHasContent: true}},
		}}}
	}
	body = map[string]any{
		"size":             0,
		"track_total_hits": false,
		"query":            query,
		"aggs":             map[string]any{ChunkGroupAggregation: map[string]any{"composite": composite}},
	}
	if len(scriptedDefs) > 0 {
		body[scriptedFieldKey] = scriptedDefs
	}
	return body, composite, scriptedFields
}

func searchChunkGroupsPage(ctx context.Context, cfg GroupChunksConfig, indexName string, body map[string]any, allowUnsupportedFallback bool) (*ChunkGroupPage, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode %s chunk grouping: %w", cfg.EngineLabel, err)
	}
	statusCode, statusText, respBody, err := cfg.PerformSearch(ctx, indexName, payload)
	if err != nil {
		return nil, fmt.Errorf("search %s chunk groups: %w", cfg.EngineLabel, err)
	}
	defer respBody.Close()

	var response chunkGroupSearchResponse
	if err := json.NewDecoder(respBody).Decode(&response); err != nil {
		return nil, fmt.Errorf("decode %s chunk groups (%s): %w", cfg.EngineLabel, statusText, err)
	}
	if statusCode == http.StatusNotFound && response.Error.Type == "index_not_found_exception" {
		return nil, nil
	}
	if statusCode >= http.StatusBadRequest {
		return nil, formatChunkGroupError(cfg, statusCode, statusText, response.Error, allowUnsupportedFallback)
	}
	if response.TimedOut {
		return nil, fmt.Errorf("%s chunk grouping timed out", cfg.EngineLabel)
	}
	page := response.Aggregations[ChunkGroupAggregation]
	if page == nil {
		return nil, fmt.Errorf("%s response is missing chunk groups", cfg.EngineLabel)
	}
	return page, nil
}

func formatChunkGroupError(cfg GroupChunksConfig, statusCode int, statusText string, respErr ChunkGroupError, allowUnsupportedFallback bool) error {
	if allowUnsupportedFallback && cfg.IsUnsupportedError != nil && cfg.IsUnsupportedError(statusCode, respErr) {
		return types.ErrChunkGroupingUnsupported
	}
	if len(respErr.RootCause) > 0 {
		reason := respErr.RootCause[0].Reason
		if respErr.RootCause[0].CausedBy.Reason != "" {
			reason = respErr.RootCause[0].CausedBy.Reason
		}
		return fmt.Errorf("search %s chunk groups (%s): %s: %s", cfg.EngineLabel, statusText, respErr.Reason, reason)
	}
	return fmt.Errorf("search %s chunk groups (%s): %s", cfg.EngineLabel, statusText, respErr.Reason)
}

// DecodeChunkGroupValue reverses ChunkGroupValueScript into its original scalar
// string or []any slice representation.
func DecodeChunkGroupValue(key any) any {
	value, ok := key.(string)
	if !ok || value == "" {
		return nil
	}
	if value[0] == 's' {
		return value[1:]
	}
	items := make([]any, 0)
	if len(value) == 1 {
		return items
	}
	for item := range strings.SplitSeq(strings.TrimSuffix(value[1:], "\n"), "\n") {
		if text, ok := strings.CutPrefix(item, "s"); ok {
			items = append(items, chunkGroupUnescape.Replace(text))
		} else {
			items = append(items, nil)
		}
	}
	return items
}
