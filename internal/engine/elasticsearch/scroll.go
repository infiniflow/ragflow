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
	// allRowsScrollKeepAlive is how long Elasticsearch keeps the scroll cursor
	// alive between requests. Every request refreshes it, so it only bounds how
	// long a stalled walk may be resumed.
	allRowsScrollKeepAlive = time.Minute
)

// scrollResponse is a search response plus the cursor scroll continues from.
type scrollResponse struct {
	SearchResponse
	ScrollID string `json:"_scroll_id"`
	TimedOut bool   `json:"timed_out"`
	Shards   struct {
		Total      int `json:"total"`
		Successful int `json:"successful"`
		Skipped    int `json:"skipped"`
		Failed     int `json:"failed"`
	} `json:"_shards"`
}

// scrollPage is one response of a scroll walk, already shimmed to the row shape
// the rest of the engine returns. An empty page ends the walk.
type scrollPage struct {
	rows     []map[string]interface{}
	scrollID string
}

// Walk hands the whole result set of a filter-only request to visit, one page at
// a time, with scroll.
//
// Scroll is what makes this safe where paging is not: the walk carries no offset
// and no sort, so neither index.max_result_window nor the unusable "id" cursor
// gets in the way. The cost is a cursor server side for the duration of the
// walk, cleared when it ends - including when the context is cancelled.
//
// One page is kept alive at a time, so peak memory follows the batch size rather
// than the set. Callers that aggregate - an id set, a name bucket - should fold
// each page as it arrives and never materialize the rows at all.
//
// Offset, Limit and OrderBy on req are ignored: this reads everything.
// Returning types.ErrStopWalk from visit ends the walk successfully; returning
// any other error aborts it and clears the cursor.
func (e *Engine) Walk(ctx context.Context, req *types.SearchRequest, visit func(page []map[string]interface{}) error) error {
	if visit == nil {
		return fmt.Errorf("elasticsearch Walk: nil visitor")
	}
	return e.walk(ctx, req, visit)
}

// walk drives the scroll walk, validating the request once.
func (e *Engine) walk(ctx context.Context, req *types.SearchRequest, visit func([]map[string]interface{}) error) error {
	if req == nil {
		return fmt.Errorf("elasticsearch Walk: nil request")
	}
	if len(req.MatchExprs) > 0 {
		return fmt.Errorf("elasticsearch Walk: match expressions are not supported, this walks filter-only result sets")
	}
	if len(req.IndexNames) == 0 {
		return fmt.Errorf("elasticsearch Walk: no index names")
	}

	isSkillIndex, isMemoryIndex := classifyIndexRoles(req.IndexNames)
	body := map[string]interface{}{
		"size":  allRowsBatch,
		"query": buildBoolQueryFromCondition(req.Filter, req.KbIDs, isSkillIndex, isMemoryIndex),
	}
	if len(req.SelectFields) > 0 {
		body["_source"] = req.SelectFields
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("elasticsearch Walk: encode request: %w", err)
	}

	return scrollPaginate(
		ctx,
		func(ctx context.Context, scrollID string) (scrollPage, error) {
			if scrollID == "" {
				return e.scrollOpen(ctx, req.IndexNames, encoded)
			}
			return e.scrollNext(ctx, scrollID)
		},
		e.scrollClose,
		visit,
	)
}

// scrollPaginate drives a scroll walk to its end, one page at a time. It is
// separate from the HTTP calls so the walk itself can be tested without an
// Elasticsearch.
func scrollPaginate(
	ctx context.Context,
	fetch func(context.Context, string) (scrollPage, error),
	closeScroll func(context.Context, string),
	visit func([]map[string]interface{}) error,
) error {
	var scrollID string
	for {
		page, err := fetch(ctx, scrollID)
		if err != nil {
			// A rejected first page still carries the cursor the response
			// opened. Clear that cursor, not the empty ID from before the call.
			cleanupID := scrollID
			if page.scrollID != "" {
				cleanupID = page.scrollID
			}
			closeOnExit(ctx, closeScroll, cleanupID)
			return err
		}
		if page.scrollID != "" {
			scrollID = page.scrollID
		}
		if len(page.rows) == 0 {
			break
		}
		if err := visit(page.rows); err != nil {
			closeOnExit(ctx, closeScroll, scrollID)
			if errors.Is(err, types.ErrStopWalk) {
				return nil
			}
			return err
		}
	}
	closeOnExit(ctx, closeScroll, scrollID)
	return nil
}

// closeOnExit clears the cursor even when the walk was abandoned, so a cancelled
// or failed request does not leave Elasticsearch holding it until the keep-alive
// expires.
func closeOnExit(ctx context.Context, closeScroll func(context.Context, string), scrollID string) {
	if scrollID == "" || closeScroll == nil {
		return
	}
	closeScroll(context.WithoutCancel(ctx), scrollID)
}

// scrollOpen issues the first request of a walk, which both returns the first
// page and opens the cursor.
func (e *Engine) scrollOpen(ctx context.Context, indices []string, body []byte) (scrollPage, error) {
	res, err := e.client.Search(
		e.client.Search.WithContext(ctx),
		e.client.Search.WithIndex(indices...),
		e.client.Search.WithBody(bytes.NewReader(body)),
		e.client.Search.WithScroll(allRowsScrollKeepAlive),
	)
	if err != nil {
		return scrollPage{}, fmt.Errorf("elasticsearch scroll open: %w", err)
	}
	defer res.Body.Close()
	if res.IsError() {
		raw, _ := io.ReadAll(res.Body)
		// A missing index holds no rows, and callers walk sets that may not have
		// been created yet.
		if res.StatusCode == http.StatusNotFound {
			return scrollPage{}, nil
		}
		return scrollPage{}, fmt.Errorf("elasticsearch scroll open: %s", strings.TrimSpace(string(raw)))
	}
	return decodeScrollPage(res.Body)
}

// scrollNext fetches the page after the cursor.
func (e *Engine) scrollNext(ctx context.Context, scrollID string) (scrollPage, error) {
	res, err := e.client.Scroll(
		e.client.Scroll.WithContext(ctx),
		e.client.Scroll.WithScrollID(scrollID),
		e.client.Scroll.WithScroll(allRowsScrollKeepAlive),
	)
	if err != nil {
		return scrollPage{}, fmt.Errorf("elasticsearch scroll next: %w", err)
	}
	defer res.Body.Close()
	if res.IsError() {
		raw, _ := io.ReadAll(res.Body)
		return scrollPage{}, fmt.Errorf("elasticsearch scroll next: %s", strings.TrimSpace(string(raw)))
	}
	return decodeScrollPage(res.Body)
}

// scrollClose releases the cursor. It is best effort: the walk already has its
// rows, and a failed cleanup only costs Elasticsearch the keep-alive.
func (e *Engine) scrollClose(ctx context.Context, scrollID string) {
	res, err := e.client.ClearScroll(
		e.client.ClearScroll.WithContext(ctx),
		e.client.ClearScroll.WithScrollID(scrollID),
	)
	if err != nil {
		return
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
}

func decodeScrollPage(body io.Reader) (scrollPage, error) {
	var resp scrollResponse
	if err := json.NewDecoder(body).Decode(&resp); err != nil {
		return scrollPage{}, fmt.Errorf("elasticsearch scroll decode: %w", err)
	}
	// Elasticsearch answers a scroll search with HTTP 200 even when a shard
	// failed or the search timed out, and returns only the shards that
	// answered. WalkRows callers fold the pages into a result set, so a missing
	// page would silently turn into lost rows for them. (For a rollback
	// snapshot, a lost row is a pre-existing chunk misclassified as new and
	// deleted.) Reject the page instead of returning a partial walk.
	// Elasticsearch's successful count already includes skipped shards
	// (successfulOps is seeded with the skipped count), so adding them again
	// would accept a response where a shard is unaccounted for.
	if resp.TimedOut || resp.Shards.Failed > 0 || resp.Shards.Successful < resp.Shards.Total {
		return scrollPage{scrollID: resp.ScrollID}, fmt.Errorf(
			"elasticsearch scroll incomplete: timed_out=%t failed_shards=%d successful_shards=%d skipped_shards=%d total_shards=%d",
			resp.TimedOut, resp.Shards.Failed, resp.Shards.Successful, resp.Shards.Skipped, resp.Shards.Total,
		)
	}
	page := scrollPage{scrollID: resp.ScrollID, rows: make([]map[string]interface{}, 0, len(resp.Hits.Hits))}
	for _, hit := range resp.Hits.Hits {
		row := hit.Source
		if row == nil {
			row = map[string]interface{}{}
		}
		mergeHitFields(row, hit.Fields)
		row["_score"] = hit.Score
		row["_id"] = hit.ID
		row["id"] = hit.ID // shim id to _id, matching the paged search path
		row["_index"] = hit.Index
		page.rows = append(page.rows, row)
	}
	return page, nil
}

var _ types.RowWalker = (*Engine)(nil)

// WalkMetadata scrolls through every row of one tenant's document-metadata
// index, scoped to kbIDs. Scroll avoids the from/size result window that
// SearchMetadata hits on large stores; a missing index yields an empty walk.
func (e *Engine) WalkMetadata(ctx context.Context, tenantID string, kbIDs []string, visit func(rows []map[string]interface{}) error) error {
	if tenantID == "" {
		return fmt.Errorf("elasticsearch WalkMetadata: empty tenant id")
	}
	if visit == nil {
		return fmt.Errorf("elasticsearch WalkMetadata: nil visitor")
	}

	body := map[string]interface{}{"size": allRowsBatch}
	if query := e.buildMetadataQueryFromCondition(map[string]interface{}{"kb_id": kbIDs}); query != nil {
		body["query"] = query
	} else {
		body["query"] = map[string]interface{}{"match_all": map[string]interface{}{}}
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("elasticsearch WalkMetadata: encode request: %w", err)
	}
	indexName := esoscommon.BuildMetadataIndexName(tenantID)

	return scrollPaginate(
		ctx,
		func(ctx context.Context, scrollID string) (scrollPage, error) {
			if scrollID == "" {
				return e.scrollOpen(ctx, []string{indexName}, encoded)
			}
			return e.scrollNext(ctx, scrollID)
		},
		e.scrollClose,
		visit,
	)
}

var _ types.MetadataRowWalker = (*Engine)(nil)

// classifyIndexRoles mirrors the prefix check the paged search does, so a
// memory or skill index is queried against the fields it actually stores.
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
