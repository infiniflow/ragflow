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

package elasticsearch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"ragflow/internal/engine/types"
)

// Keyword buckets expand lists into separate values. When the caller needs
// source order, encode a list as one key with escaped line separators.
const chunkGroupValueScript = `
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

const chunkGroupAggregation = "chunk_groups"
const chunkGroupPageSize = 500
const chunkGroupHasContent = "ragflow_group_has_content"

type chunkGroupPage struct {
	AfterKey map[string]any `json:"after_key"`
	Buckets  []struct {
		Key   map[string]any `json:"key"`
		Count int64          `json:"doc_count"`
	} `json:"buckets"`
}

func (e *Engine) GroupChunks(ctx context.Context, req types.ChunkGroupRequest, visit types.ChunkGroupVisitor) error {
	filter := req.Filter
	if len(req.RequireAnyField) > 0 {
		filter = map[string]any{"and": []map[string]any{filter, types.AnyChunkFieldExists(req.RequireAnyField)}}
	}
	body, composite, scriptedFields := chunkGroupQuery(req, filter)
	for {
		page, err := e.searchChunkGroups(ctx, req.IndexName, body)
		if err != nil {
			return err
		}
		if page == nil || len(page.Buckets) == 0 {
			return nil
		}
		for _, bucket := range page.Buckets {
			for _, field := range scriptedFields {
				if key, ok := bucket.Key[field]; ok {
					bucket.Key[field] = decodeChunkGroupValue(key)
				}
			}
			if err := visit(types.ChunkGroup{Fields: bucket.Key, Count: bucket.Count}); err != nil {
				return err
			}
		}
		if len(page.Buckets) < chunkGroupPageSize || len(page.AfterKey) == 0 {
			return nil
		}
		if reflect.DeepEqual(composite["after"], page.AfterKey) {
			return fmt.Errorf("elasticsearch chunk grouping did not advance the bucket cursor")
		}
		composite["after"] = page.AfterKey
	}
}

func chunkGroupQuery(req types.ChunkGroupRequest, filter map[string]any) (body, composite map[string]any, scriptedFields []string) {
	sources := make([]map[string]any, 0, len(req.Fields))
	runtimeFields := make(map[string]any)
	for i, field := range req.Fields {
		groupField := field
		if !req.GroupByMember && !slices.Contains(req.ScalarFields, field) {
			groupField = fmt.Sprintf("ragflow_group_value_%d", i)
			scriptedFields = append(scriptedFields, field)
			runtimeFields[groupField] = map[string]any{
				"type": "keyword",
				"script": map[string]any{
					"source": chunkGroupValueScript,
					"params": map[string]string{"field": field, "separator": "\n"},
				},
			}
		}
		sources = append(sources, map[string]any{field: map[string]any{
			"terms": map[string]any{"field": groupField, "missing_bucket": true},
		}})
	}
	composite = map[string]any{"size": chunkGroupPageSize, "sources": sources}
	query := buildBoolQueryFromCondition(filter, []string{req.DatasetID}, false, false)
	if req.RequireNonEmptyContent {
		// An indexed-field exists check also matches empty strings.
		runtimeFields[chunkGroupHasContent] = map[string]any{
			"type":   "boolean",
			"script": "def value = params['_source']['content_with_weight']; emit(value instanceof String && !value.isEmpty());",
		}
		query = map[string]any{"bool": map[string]any{"filter": []any{
			query,
			map[string]any{"term": map[string]bool{chunkGroupHasContent: true}},
		}}}
	}
	body = map[string]any{
		"size":             0,
		"track_total_hits": false,
		"query":            query,
		"aggs":             map[string]any{chunkGroupAggregation: map[string]any{"composite": composite}},
	}
	if len(runtimeFields) > 0 {
		body["runtime_mappings"] = runtimeFields
	}
	return body, composite, scriptedFields
}

func (e *Engine) searchChunkGroups(ctx context.Context, indexName string, body map[string]any) (*chunkGroupPage, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode elasticsearch chunk grouping: %w", err)
	}
	res, err := e.client.Search(
		e.client.Search.WithContext(ctx),
		e.client.Search.WithIndex(indexName),
		e.client.Search.WithBody(bytes.NewReader(payload)),
		e.client.Search.WithAllowPartialSearchResults(false),
	)
	if err != nil {
		return nil, fmt.Errorf("search elasticsearch chunk groups: %w", err)
	}
	defer res.Body.Close()

	var response struct {
		TimedOut     bool                       `json:"timed_out"`
		Aggregations map[string]*chunkGroupPage `json:"aggregations"`
		Error        struct {
			Type      string `json:"type"`
			Reason    string `json:"reason"`
			RootCause []struct {
				Reason   string `json:"reason"`
				CausedBy struct {
					Reason string `json:"reason"`
				} `json:"caused_by"`
			} `json:"root_cause"`
		} `json:"error"`
	}
	if err := json.NewDecoder(res.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("decode elasticsearch chunk groups (%s): %w", res.Status(), err)
	}
	if res.StatusCode == http.StatusNotFound && response.Error.Type == "index_not_found_exception" {
		return nil, nil
	}
	if res.IsError() {
		if len(response.Error.RootCause) > 0 {
			cause := response.Error.RootCause[0]
			if cause.CausedBy.Reason != "" {
				cause.Reason = cause.CausedBy.Reason
			}
			return nil, fmt.Errorf("search elasticsearch chunk groups (%s): %s: %s", res.Status(), response.Error.Reason, cause.Reason)
		}
		return nil, fmt.Errorf("search elasticsearch chunk groups (%s): %s", res.Status(), response.Error.Reason)
	}
	if response.TimedOut {
		return nil, fmt.Errorf("elasticsearch chunk grouping timed out")
	}
	page := response.Aggregations[chunkGroupAggregation]
	if page == nil {
		return nil, fmt.Errorf("elasticsearch response is missing chunk groups")
	}
	return page, nil
}

var chunkGroupUnescape = strings.NewReplacer("%0A", "\n", "%25", "%")

func decodeChunkGroupValue(key any) any {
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
