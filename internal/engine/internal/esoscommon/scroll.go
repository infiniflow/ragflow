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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"ragflow/internal/engine/types"
)

const scrollKeepAlive = "1m"

type scrollPage struct {
	rows     []map[string]any
	scrollID string
}

type performRequest func(*http.Request) (*http.Response, error)

// ChunkWalker uses the engine's transport and filter dialect for cursor scans.
type ChunkWalker struct {
	Perform         performRequest
	BuildQuery      func(map[string]any, []string, bool, bool) map[string]any
	AddVectorFields func(map[string]any, []string)
}

var _ types.RowWalker = ChunkWalker{}

// Walk reads a filter-only snapshot across pages, even when the logical ID
// cannot be sorted on.
func (w ChunkWalker) Walk(ctx context.Context, req *types.SearchRequest, visit func([]map[string]any) error) error {
	if req == nil || visit == nil || len(req.IndexNames) == 0 {
		return fmt.Errorf("walk requires a request, index names and a visitor")
	}
	if len(req.MatchExprs) != 0 {
		return fmt.Errorf("walk requires a filter-only request")
	}
	skill, memory := classifyIndexRoles(req.IndexNames)
	query := w.BuildQuery(req.Filter, req.KbIDs, skill, memory)
	return w.scroll(ctx, req.IndexNames, query, req, visit)
}

// Scroll visits one page at a time and clears the last cursor even on failure.
func (w ChunkWalker) Scroll(ctx context.Context, indices []string, query map[string]any, fields []string, visit func([]map[string]any) error) error {
	return w.scroll(ctx, indices, query, &types.SearchRequest{SelectFields: fields}, visit)
}

func (w ChunkWalker) scroll(ctx context.Context, indices []string, query map[string]any, req *types.SearchRequest, visit func([]map[string]any) error) error {
	if query == nil {
		query = map[string]any{"match_all": map[string]any{}}
	}
	search := map[string]any{"size": 1000, "query": query}
	if len(req.SelectFields) > 0 {
		sourceFields := append([]string(nil), req.SelectFields...)
		if req.IncludeCompilationMarkers {
			for _, field := range []string{"compile_kwd", "type_kwd", "compilation_template_kind_kwd"} {
				if !containsString(sourceFields, field) {
					sourceFields = append(sourceFields, field)
				}
			}
		}
		search["_source"] = sourceFields
		if w.AddVectorFields != nil {
			w.AddVectorFields(search, sourceFields)
		}
	}
	var vectorFields []string
	if req.IncludeVectors {
		vectorFields = append(vectorFields, "q_*_vec")
	}
	for _, field := range req.SelectFields {
		if strings.HasSuffix(field, "_vec") && !containsString(vectorFields, field) {
			vectorFields = append(vectorFields, field)
		}
	}
	if existing, ok := search["fields"].([]string); ok {
		for _, field := range existing {
			if !containsString(vectorFields, field) {
				vectorFields = append(vectorFields, field)
			}
		}
	}
	if len(vectorFields) > 0 {
		search["fields"] = vectorFields
	}
	fetch := func(ctx context.Context, id string) (scrollPage, error) {
		path := "/_search/scroll"
		body := map[string]any{"scroll": scrollKeepAlive, "scroll_id": id}
		if id == "" {
			path = "/" + url.PathEscape(strings.Join(indices, ",")) + "/_search?scroll=" + scrollKeepAlive + "&allow_partial_search_results=false"
			// A tenant with no index must not hide rows from other tenants.
			if len(indices) > 1 {
				path += "&ignore_unavailable=true"
			}
			body = search
		}
		res, err := scrollRequest(ctx, w.Perform, http.MethodPost, path, body)
		if err != nil {
			return scrollPage{}, fmt.Errorf("scroll request: %w", err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			raw, err := io.ReadAll(res.Body)
			if err != nil {
				return scrollPage{}, fmt.Errorf("read scroll error: %w", err)
			}
			// Only a single missing index proves the whole scan is empty.
			if id == "" && len(indices) == 1 && res.StatusCode == http.StatusNotFound && IsIndexNotFoundBody(raw) {
				return scrollPage{}, nil
			}
			return scrollPage{}, fmt.Errorf("scroll failed (HTTP %d): %s", res.StatusCode, strings.TrimSpace(string(raw)))
		}
		return decodeScrollPage(res.Body)
	}
	clear := func(ctx context.Context, id string) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		res, err := scrollRequest(ctx, w.Perform, http.MethodDelete, "/_search/scroll", map[string]any{"scroll_id": []string{id}})
		if err == nil {
			defer res.Body.Close()
			_, _ = io.Copy(io.Discard, res.Body)
		}
	}
	return scrollPaginate(ctx, fetch, clear, visit)
}

func scrollRequest(ctx context.Context, perform performRequest, method, path string, body map[string]any) (*http.Response, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return perform(req)
}

// scrollPaginate drives a scroll walk to its end, one page at a time. It is
// separate from the HTTP calls so the walk itself can be tested without a
// running cluster.
func scrollPaginate(
	ctx context.Context,
	fetch func(context.Context, string) (scrollPage, error),
	closeScroll func(context.Context, string),
	visit func([]map[string]interface{}) error,
) error {
	var scrollID string
	defer func() {
		if scrollID != "" {
			closeScroll(context.WithoutCancel(ctx), scrollID)
		}
	}()
	for {
		page, err := fetch(ctx, scrollID)
		if page.scrollID != "" {
			scrollID = page.scrollID
		}
		if err != nil {
			return err
		}
		if len(page.rows) == 0 {
			return nil
		}
		if err := visit(page.rows); err != nil {
			if errors.Is(err, types.ErrStopWalk) {
				return nil
			}
			return err
		}
	}
}

func decodeScrollPage(body io.Reader) (scrollPage, error) {
	var resp struct {
		ScrollID        string      `json:"_scroll_id"`
		TimedOut        *bool       `json:"timed_out"`
		TerminatedEarly bool        `json:"terminated_early"`
		Shards          shardStatus `json:"_shards"`
		Hits            struct {
			Hits []struct {
				ID     string         `json:"_id"`
				Index  string         `json:"_index"`
				Score  float64        `json:"_score"`
				Source ChunkSource    `json:"_source"`
				Fields map[string]any `json:"fields"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err := json.NewDecoder(body).Decode(&resp); err != nil {
		return scrollPage{scrollID: resp.ScrollID}, fmt.Errorf("scroll decode: %w", err)
	}
	// Even the final empty page must be complete. Return the latest cursor
	// on failure so the caller can release it without visiting partial hits.
	page := scrollPage{scrollID: resp.ScrollID}
	if resp.TimedOut == nil || resp.Shards.Failed == nil || resp.Hits.Hits == nil {
		return page, fmt.Errorf("scroll response missing status or hits")
	}
	if *resp.TimedOut || resp.TerminatedEarly || *resp.Shards.Failed != 0 {
		return page, fmt.Errorf("incomplete scroll: timed_out=%t terminated_early=%t failed_shards=%d",
			*resp.TimedOut, resp.TerminatedEarly, *resp.Shards.Failed)
	}
	if len(resp.Hits.Hits) > 0 && resp.ScrollID == "" {
		return page, fmt.Errorf("scroll response missing cursor")
	}
	page.rows = make([]map[string]any, 0, len(resp.Hits.Hits))
	for _, hit := range resp.Hits.Hits {
		row := hit.Source
		if row == nil {
			row = map[string]interface{}{}
		}
		MergeHitFields(row, hit.Fields)
		row["_score"] = hit.Score
		row["_id"] = hit.ID
		row["id"] = hit.ID // shim id to _id, matching the paged search path
		row["_index"] = hit.Index
		page.rows = append(page.rows, row)
	}
	return page, nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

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
