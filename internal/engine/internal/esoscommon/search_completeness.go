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
	"fmt"

	"ragflow/internal/engine/types"
)

// SearchCompleteness describes whether the backend searched all targeted shards.
type SearchCompleteness struct {
	TimedOut bool `json:"timed_out"`
	Shards   struct {
		Total      int `json:"total"`
		Successful int `json:"successful"`
		Failed     int `json:"failed"`
	} `json:"_shards"`
}

// CheckCompleteness treats incomplete success replies as errors only for strict reads.
func (r SearchCompleteness) CheckCompleteness(rejectPartial bool) error {
	// Pre-filtered shards count as successful. Unavailable shards may contribute
	// to total without appearing in failed.
	if rejectPartial && (r.TimedOut || r.Shards.Failed > 0 || r.Shards.Successful < r.Shards.Total) {
		return fmt.Errorf("incomplete search results (timed_out=%t, successful_shards=%d, total_shards=%d, failed_shards=%d)", r.TimedOut, r.Shards.Successful, r.Shards.Total, r.Shards.Failed)
	}
	return nil
}

// StrictKNNResponse preserves score presence: a missing or null _score must
// not be decoded as the numeric zero used by an ordinary search hit.
type StrictKNNResponse struct {
	SearchCompleteness
	Hits struct {
		Hits []map[string]any `json:"hits"`
	} `json:"hits"`
}

// CompleteResult requires a numeric score for each requested candidate. A
// lexical hit can have no vector for the current model; only an exact complete
// read proving that absence permits a zero vector contribution.
func (r StrictKNNResponse) CompleteResult(ctx context.Context, ids []string, candidates []map[string]any, vectorField string, search func(context.Context, *types.SearchRequest) (*types.SearchResult, error)) (map[string]any, error) {
	if err := r.CheckCompleteness(true); err != nil {
		return nil, err
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	scored := make(map[string]bool, len(r.Hits.Hits))
	for _, hit := range r.Hits.Hits {
		id, _ := hit["_id"].(string)
		if !wanted[id] {
			continue
		}
		if _, ok := hit["_score"].(float64); !ok {
			return nil, fmt.Errorf("incomplete KNN scores: missing candidate score")
		}
		scored[id] = true
	}
	for _, id := range ids {
		if scored[id] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := verifyVectorAbsent(ctx, id, candidates, vectorField, search); err != nil {
			return nil, err
		}
		r.Hits.Hits = append(r.Hits.Hits, map[string]any{"_id": id, "_score": float64(0)})
		scored[id] = true
	}
	return map[string]any{"hits": map[string]any{"hits": r.Hits.Hits}}, nil
}

func exactIdentityString(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case []string:
		if len(v) == 1 {
			return v[0]
		}
	case []any:
		if len(v) == 1 {
			s, _ := v[0].(string)
			return s
		}
	}
	return ""
}

func projectedVectorPresent(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case []float64:
		return len(v) > 0
	case []any:
		return len(v) > 0
	default:
		return true
	}
}

// A projected field may be absent even if the backend stores it. Confirm the
// same authorized hit has no indexed vector rather than assuming a missing score
// is zero. Do not try to relabel an ambiguous, changed or missing hit.
func verifyVectorAbsent(ctx context.Context, id string, candidates []map[string]any, vectorField string, search func(context.Context, *types.SearchRequest) (*types.SearchResult, error)) error {
	missing := fmt.Errorf("incomplete KNN scores: missing candidate score")
	var candidate map[string]any
	for _, hit := range candidates {
		if exactIdentityString(hit["_id"]) != id {
			continue
		}
		if candidate != nil {
			return missing
		}
		candidate = hit
	}
	if candidate == nil || projectedVectorPresent(candidate[vectorField]) {
		return missing
	}
	index, kb, doc := exactIdentityString(candidate["_index"]), exactIdentityString(candidate["kb_id"]), exactIdentityString(candidate["doc_id"])
	if id == "" || index == "" || kb == "" || doc == "" || vectorField == "" || search == nil {
		return missing
	}
	result, err := search(ctx, &types.SearchRequest{
		IndexNames: []string{index}, KbIDs: []string{kb},
		Filter:       map[string]any{"id": id, "doc_id": doc, "available_int": 1, "must_not": map[string]any{"exists": vectorField}},
		SelectFields: []string{"id", "kb_id", "doc_id"}, Limit: 1, RejectPartialResults: true,
	})
	if err != nil {
		return fmt.Errorf("incomplete KNN scores: verify missing candidate vector: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if result == nil || result.Total != 1 || len(result.Chunks) != 1 {
		return missing
	}
	row := result.Chunks[0]
	if exactIdentityString(row["_id"]) != id || exactIdentityString(row["_index"]) != index ||
		exactIdentityString(row["kb_id"]) != kb || exactIdentityString(row["doc_id"]) != doc {
		return missing
	}
	return nil
}
