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
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"ragflow/internal/engine/internal/esoscommon"
	"ragflow/internal/engine/types"
)

const (
	// allRowsBatch is how many rows one scroll request returns. It is a memory
	// bound on a single response, not a limit on the walk.
	allRowsBatch = 1000
	// allRowsScrollKeepAlive is how long OpenSearch keeps the scroll cursor
	// alive between requests. Every request refreshes it, so it only bounds
	// how long a stalled walk may be resumed.
	allRowsScrollKeepAlive = "1m"
	// scrollCloseTimeout bounds best-effort DELETE /_search/scroll cleanup so a
	// stalled response body cannot block Walk/WalkMetadata after cancellation.
	scrollCloseTimeout = 5 * time.Second
)

// scrollResponse is a search response plus the cursor and completeness
// indicators scroll uses to verify whole-result-set integrity.
type scrollResponse struct {
	SearchResponse
	ScrollID string `json:"_scroll_id"`
	TimedOut bool   `json:"timed_out"`
	Shards   struct {
		Failed int `json:"failed"`
	} `json:"_shards"`
}

// Walk hands the whole result set of a filter-only request to visit, one page
// at a time, with OpenSearch scroll.
//
// Offset, Limit and OrderBy on req are ignored: this reads everything without
// hitting index.max_result_window. Returning types.ErrStopWalk from visit ends
// the walk successfully and releases the server-side cursor.
func (e *Engine) Walk(ctx context.Context, req *types.SearchRequest, visit func(page []map[string]interface{}) error) error {
	if visit == nil {
		return fmt.Errorf("opensearch Walk: nil visitor")
	}
	if req == nil {
		return fmt.Errorf("opensearch Walk: nil request")
	}
	if len(req.MatchExprs) > 0 {
		return fmt.Errorf("opensearch Walk: match expressions are not supported, this walks filter-only result sets")
	}
	if len(req.IndexNames) == 0 {
		return fmt.Errorf("opensearch Walk: no index names")
	}

	stopped := false
	wrappedVisit := func(page []map[string]interface{}) error {
		err := visit(page)
		if errors.Is(err, types.ErrStopWalk) {
			stopped = true
		}
		return err
	}

	// Walk each target index independently without ignore_unavailable=true:
	// a missing sibling (404 index_not_found_exception) yields an empty walk
	// without suppressing healthy siblings, while a closed index still surfaces
	// an error instead of looking empty.
	for _, indexName := range req.IndexNames {
		if stopped {
			break
		}
		isSkillIndex, isMemoryIndex := classifyIndexRoles([]string{indexName})
		body := map[string]interface{}{
			"size":  allRowsBatch,
			"query": buildBoolQueryFromCondition(req.Filter, req.KbIDs, isSkillIndex, isMemoryIndex),
		}
		if len(req.SelectFields) > 0 {
			body["_source"] = req.SelectFields
		}
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("opensearch Walk: encode request: %w", err)
		}

		err = esoscommon.ScrollPaginate(
			ctx,
			func(ctx context.Context, scrollID string) (esoscommon.ScrollPage, error) {
				if scrollID == "" {
					return e.scrollOpen(ctx, []string{indexName}, encoded)
				}
				return e.scrollNext(ctx, scrollID)
			},
			e.scrollClose,
			wrappedVisit,
		)
		if err != nil {
			return err
		}
	}
	return nil
}

// WalkMetadata scrolls through every row of one tenant's document-metadata
// index, scoped to kbIDs. A missing index yields an empty walk.
func (e *Engine) WalkMetadata(ctx context.Context, tenantID string, kbIDs []string, visit func(rows []map[string]interface{}) error) error {
	if tenantID == "" {
		return fmt.Errorf("opensearch WalkMetadata: empty tenant id")
	}
	if visit == nil {
		return fmt.Errorf("opensearch WalkMetadata: nil visitor")
	}

	body := map[string]interface{}{"size": allRowsBatch}
	if query := e.buildMetadataQueryFromCondition(map[string]interface{}{"kb_id": kbIDs}); query != nil {
		body["query"] = query
	} else {
		body["query"] = map[string]interface{}{"match_all": map[string]interface{}{}}
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("opensearch WalkMetadata: encode request: %w", err)
	}
	indexName := esoscommon.BuildMetadataIndexName(tenantID)

	return esoscommon.ScrollPaginate(
		ctx,
		func(ctx context.Context, scrollID string) (esoscommon.ScrollPage, error) {
			if scrollID == "" {
				return e.scrollOpen(ctx, []string{indexName}, encoded)
			}
			return e.scrollNext(ctx, scrollID)
		},
		e.scrollClose,
		visit,
	)
}

func (e *Engine) scrollOpen(ctx context.Context, indices []string, body []byte) (esoscommon.ScrollPage, error) {
	path := "/" + strings.Join(indices, ",") + "/_search"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return esoscommon.ScrollPage{}, fmt.Errorf("opensearch scroll open: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	q := req.URL.Query()
	q.Set("scroll", allRowsScrollKeepAlive)
	q.Set("allow_partial_search_results", "false")
	req.URL.RawQuery = q.Encode()

	resp, err := e.client.Perform(req)
	if err != nil {
		return esoscommon.ScrollPage{}, fmt.Errorf("opensearch scroll open: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode == http.StatusNotFound && isIndexNotFoundBody(raw) {
			return esoscommon.ScrollPage{}, nil
		}
		return esoscommon.ScrollPage{}, fmt.Errorf("opensearch scroll open (status %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return decodeScrollPage(resp.Body)
}

func (e *Engine) scrollNext(ctx context.Context, scrollID string) (esoscommon.ScrollPage, error) {
	payload, err := json.Marshal(map[string]string{
		"scroll":    allRowsScrollKeepAlive,
		"scroll_id": scrollID,
	})
	if err != nil {
		return esoscommon.ScrollPage{}, fmt.Errorf("opensearch scroll next: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/_search/scroll", bytes.NewReader(payload))
	if err != nil {
		return esoscommon.ScrollPage{}, fmt.Errorf("opensearch scroll next: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.client.Perform(req)
	if err != nil {
		return esoscommon.ScrollPage{}, fmt.Errorf("opensearch scroll next: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(resp.Body)
		return esoscommon.ScrollPage{}, fmt.Errorf("opensearch scroll next: %s", strings.TrimSpace(string(raw)))
	}
	return decodeScrollPage(resp.Body)
}

func (e *Engine) scrollClose(ctx context.Context, scrollID string) {
	closeCtx, cancel := context.WithTimeout(ctx, scrollCloseTimeout)
	defer cancel()
	payload, err := json.Marshal(map[string][]string{"scroll_id": {scrollID}})
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(closeCtx, http.MethodDelete, "/_search/scroll", bytes.NewReader(payload))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Perform(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
}

func decodeScrollPage(body io.Reader) (esoscommon.ScrollPage, error) {
	var resp scrollResponse
	if err := json.NewDecoder(body).Decode(&resp); err != nil {
		return esoscommon.ScrollPage{}, fmt.Errorf("opensearch scroll decode: %w", err)
	}
	page := esoscommon.ScrollPage{
		ScrollID: resp.ScrollID,
		Rows:     make([]map[string]interface{}, 0, len(resp.Hits.Hits)),
	}
	if resp.TimedOut {
		return page, fmt.Errorf("opensearch scroll timed out")
	}
	if resp.Shards.Failed > 0 {
		return page, fmt.Errorf("opensearch scroll partial response: %d shard(s) failed", resp.Shards.Failed)
	}
	for _, hit := range resp.Hits.Hits {
		row := hit.Source
		if row == nil {
			row = map[string]interface{}{}
		}
		esoscommon.MergeHitFields(row, hit.Fields)
		row["_score"] = hit.Score
		row["_id"] = hit.ID
		row["id"] = hit.ID // shim id to _id, matching the paged search path
		row["_index"] = hit.Index
		page.Rows = append(page.Rows, row)
	}
	return page, nil
}

func classifyIndexRoles(indices []string) (isSkillIndex, isMemoryIndex bool) {
	for _, index := range indices {
		if strings.HasPrefix(index, "skill_") {
			isSkillIndex = true
		}
		if strings.HasPrefix(index, "memory_") {
			isMemoryIndex = true
		}
	}
	return isSkillIndex, isMemoryIndex
}

var (
	_ types.RowWalker         = (*Engine)(nil)
	_ types.MetadataRowWalker = (*Engine)(nil)
)
