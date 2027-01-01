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
	"fmt"
	"io"
	"net/http"
	"strings"

	"ragflow/internal/engine/internal/esoscommon"
	"ragflow/internal/engine/types"
)

// GroupChunks executes server-side composite aggregation on OpenSearch so
// callers do not transfer every chunk over the network. Whole-list fields and
// non-empty content checks use OpenSearch query-time derived fields (available
// since OpenSearch 2.15; RAGFlow requires >= 2.19). If a cluster rejects
// derived fields before any bucket is visited, GroupChunks returns
// types.ErrChunkGroupingUnsupported so VisitChunkGroups falls back cleanly to
// cursor-based WalkRows.
func (e *Engine) GroupChunks(ctx context.Context, req types.ChunkGroupRequest, visit types.ChunkGroupVisitor) error {
	return esoscommon.GroupChunks(ctx, esoscommon.GroupChunksConfig{
		EngineLabel:      "opensearch",
		ScriptedFieldKey: "derived",
		BuildQuery: func(filter map[string]any, kbIDs []string) map[string]any {
			return buildBoolQueryFromCondition(filter, kbIDs, false, false)
		},
		PerformSearch:      e.performChunkGroupSearch,
		IsUnsupportedError: isDerivedFieldUnsupportedError,
	}, req, visit)
}

func (e *Engine) performChunkGroupSearch(ctx context.Context, indexName string, payload []byte) (int, string, io.ReadCloser, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "/"+indexName+"/_search", bytes.NewReader(payload))
	if err != nil {
		return 0, "", nil, fmt.Errorf("build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	q := httpReq.URL.Query()
	q.Set("allow_partial_search_results", "false")
	httpReq.URL.RawQuery = q.Encode()

	resp, err := e.client.Perform(httpReq)
	if err != nil {
		return 0, "", nil, err
	}
	return resp.StatusCode, resp.Status, resp.Body, nil
}

func isDerivedFieldUnsupportedError(statusCode int, respErr esoscommon.ChunkGroupError) bool {
	if statusCode != http.StatusBadRequest && statusCode != http.StatusNotImplemented {
		return false
	}
	if mentionsDerivedFieldError(respErr.Type, respErr.Reason) {
		return true
	}
	for _, cause := range respErr.RootCause {
		if mentionsDerivedFieldError(cause.Type, cause.Reason+" "+cause.CausedBy.Reason) {
			return true
		}
	}
	return false
}

func mentionsDerivedFieldError(errType, text string) bool {
	lower := strings.ToLower(text)
	if !strings.Contains(lower, "derived") {
		return false
	}
	switch errType {
	case "parsing_exception",
		"x_content_parse_exception",
		"illegal_argument_exception",
		"action_request_validation_exception",
		"query_shard_exception",
		"search_phase_execution_exception",
		"unsupported_operation_exception":
		return true
	default:
		return strings.Contains(lower, "not supported") ||
			strings.Contains(lower, "unsupported") ||
			strings.Contains(lower, "disabled") ||
			strings.Contains(lower, "unknown key")
	}
}
