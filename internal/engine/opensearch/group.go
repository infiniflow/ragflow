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

package opensearch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"ragflow/internal/engine/internal/esoscommon"
	"ragflow/internal/engine/types"
)

const (
	chunkGroupAggregation = "chunk_groups"
	chunkGroupPageSize    = 500
	chunkGroupHasContent  = "ragflow_group_has_content"
)

type chunkGroupPage struct {
	AfterKey map[string]any `json:"after_key"`
	Buckets  []struct {
		Key   map[string]any `json:"key"`
		Count int64          `json:"doc_count"`
	} `json:"buckets"`
}

// GroupChunks executes server-side composite aggregation on OpenSearch so
// callers do not transfer every chunk over the network. Whole-list fields and
// non-empty content checks use OpenSearch query-time derived fields (available
// since OpenSearch 2.15; RAGFlow requires >= 2.19). If a cluster rejects
// derived fields before any bucket is visited, GroupChunks returns
// types.ErrChunkGroupingUnsupported so VisitChunkGroups falls back cleanly to
// cursor-based WalkRows.
func (e *Engine) GroupChunks(ctx context.Context, req types.ChunkGroupRequest, visit types.ChunkGroupVisitor) error {
	filter := req.Filter
	if len(req.RequireAnyField) > 0 {
		filter = map[string]any{"and": []map[string]any{filter, types.AnyChunkFieldExists(req.RequireAnyField)}}
	}
	body, composite, scriptedFields := chunkGroupQuery(req, filter)
	_, usesDerived := body["derived"]
	visitedAny := false
	for {
		page, err := e.searchChunkGroups(ctx, req.IndexName, body, usesDerived && !visitedAny)
		if err != nil {
			return err
		}
		if page == nil || len(page.Buckets) == 0 {
			return nil
		}
		for _, bucket := range page.Buckets {
			for _, field := range scriptedFields {
				if key, ok := bucket.Key[field]; ok {
					bucket.Key[field] = esoscommon.DecodeChunkGroupValue(key)
				}
			}
			visitedAny = true
			if err := visit(types.ChunkGroup{Fields: bucket.Key, Count: bucket.Count}); err != nil {
				return err
			}
		}
		if len(page.Buckets) < chunkGroupPageSize || len(page.AfterKey) == 0 {
			return nil
		}
		if reflect.DeepEqual(composite["after"], page.AfterKey) {
			return fmt.Errorf("opensearch chunk grouping did not advance the bucket cursor")
		}
		composite["after"] = page.AfterKey
	}
}

func chunkGroupQuery(req types.ChunkGroupRequest, filter map[string]any) (body, composite map[string]any, scriptedFields []string) {
	sources := make([]map[string]any, 0, len(req.Fields))
	derivedFields := make(map[string]any)
	for i, field := range req.Fields {
		groupField := field
		if !req.GroupByMember && !slices.Contains(req.ScalarFields, field) {
			groupField = fmt.Sprintf("ragflow_group_value_%d", i)
			scriptedFields = append(scriptedFields, field)
			derivedFields[groupField] = map[string]any{
				"type": "keyword",
				"script": map[string]any{
					"source": esoscommon.ChunkGroupValueScript,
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
		derivedFields[chunkGroupHasContent] = map[string]any{
			"type":   "boolean",
			"script": esoscommon.ChunkGroupHasContentScript,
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
	if len(derivedFields) > 0 {
		body["derived"] = derivedFields
	}
	return body, composite, scriptedFields
}

func (e *Engine) searchChunkGroups(ctx context.Context, indexName string, body map[string]any, allowDerivedFallback bool) (*chunkGroupPage, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode opensearch chunk grouping: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "/"+indexName+"/_search", bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("build opensearch chunk grouping request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	q := httpReq.URL.Query()
	q.Set("allow_partial_search_results", "false")
	httpReq.URL.RawQuery = q.Encode()

	resp, err := e.client.Perform(httpReq)
	if err != nil {
		return nil, fmt.Errorf("search opensearch chunk groups: %w", err)
	}
	defer resp.Body.Close()

	var response struct {
		TimedOut     bool                       `json:"timed_out"`
		Aggregations map[string]*chunkGroupPage `json:"aggregations"`
		Error        struct {
			Type      string `json:"type"`
			Reason    string `json:"reason"`
			RootCause []struct {
				Type     string `json:"type"`
				Reason   string `json:"reason"`
				CausedBy struct {
					Reason string `json:"reason"`
				} `json:"caused_by"`
			} `json:"root_cause"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("decode opensearch chunk groups (%s): %w", resp.Status, err)
	}
	if resp.StatusCode == http.StatusNotFound && response.Error.Type == "index_not_found_exception" {
		return nil, nil
	}
	if resp.StatusCode >= 400 {
		if allowDerivedFallback && isDerivedFieldUnsupportedError(resp.StatusCode, response.Error.Type, response.Error.Reason, response.Error.RootCause) {
			return nil, types.ErrChunkGroupingUnsupported
		}
		if len(response.Error.RootCause) > 0 {
			cause := response.Error.RootCause[0]
			if cause.CausedBy.Reason != "" {
				cause.Reason = cause.CausedBy.Reason
			}
			return nil, fmt.Errorf("search opensearch chunk groups (%s): %s: %s", resp.Status, response.Error.Reason, cause.Reason)
		}
		return nil, fmt.Errorf("search opensearch chunk groups (%s): %s", resp.Status, response.Error.Reason)
	}
	if response.TimedOut {
		return nil, fmt.Errorf("opensearch chunk grouping timed out")
	}
	page := response.Aggregations[chunkGroupAggregation]
	if page == nil {
		return nil, fmt.Errorf("opensearch response is missing chunk groups")
	}
	return page, nil
}

func isDerivedFieldUnsupportedError(statusCode int, errType, reason string, rootCause []struct {
	Type     string `json:"type"`
	Reason   string `json:"reason"`
	CausedBy struct {
		Reason string `json:"reason"`
	} `json:"caused_by"`
}) bool {
	if statusCode != http.StatusBadRequest {
		return false
	}
	if strings.Contains(strings.ToLower(reason), "derived") &&
		(errType == "parsing_exception" || errType == "x_content_parse_exception" || errType == "illegal_argument_exception") {
		return true
	}
	for _, cause := range rootCause {
		lower := strings.ToLower(cause.Reason + " " + cause.CausedBy.Reason)
		if strings.Contains(lower, "derived") &&
			(cause.Type == "parsing_exception" || cause.Type == "x_content_parse_exception" || cause.Type == "illegal_argument_exception") {
			return true
		}
	}
	return false
}
