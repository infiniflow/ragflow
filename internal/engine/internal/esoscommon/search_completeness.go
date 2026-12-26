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
	var missingIDs []string
	for _, id := range ids {
		if !scored[id] {
			missingIDs = append(missingIDs, id)
			scored[id] = true
		}
	}
	if len(missingIDs) > 0 {
		if err := verifyVectorsAbsent(ctx, missingIDs, candidates, vectorField, search); err != nil {
			return nil, err
		}
		for _, id := range missingIDs {
			r.Hits.Hits = append(r.Hits.Hits, map[string]any{"_id": id, "_score": float64(0)})
		}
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

// Limit each read to a small batch within one original document and index.
const vectorAbsenceBatchSize = 64

type vectorAbsenceScope struct {
	index, kb, doc string
}

// A projected field may be absent even if the backend stores it. Confirm the
// same authorized hits have no indexed vector rather than treating missing
// scores as zero. Group only hits in the same original scope, and do not
// relabel an ambiguous, changed or missing hit.
func verifyVectorsAbsent(ctx context.Context, ids []string, candidates []map[string]any, vectorField string, search func(context.Context, *types.SearchRequest) (*types.SearchResult, error)) error {
	missing := fmt.Errorf("incomplete KNN scores: missing candidate score")
	if err := ctx.Err(); err != nil {
		return err
	}
	if vectorField == "" || search == nil {
		return missing
	}

	byID := make(map[string]map[string]any, len(candidates))
	for _, hit := range candidates {
		id := exactIdentityString(hit["_id"])
		if _, seen := byID[id]; seen {
			byID[id] = nil // Multiple original rows make this identity ambiguous.
		} else {
			byID[id] = hit
		}
	}

	groups := make(map[vectorAbsenceScope][]string)
	var scopes []vectorAbsenceScope
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		candidate := byID[id]
		if id == "" || candidate == nil || projectedVectorPresent(candidate[vectorField]) {
			return missing
		}
		scope := vectorAbsenceScope{
			index: exactIdentityString(candidate["_index"]),
			kb:    exactIdentityString(candidate["kb_id"]),
			doc:   exactIdentityString(candidate["doc_id"]),
		}
		if scope.index == "" || scope.kb == "" || scope.doc == "" {
			return missing
		}
		if _, seen := groups[scope]; !seen {
			scopes = append(scopes, scope)
		}
		groups[scope] = append(groups[scope], id)
	}

	for _, scope := range scopes {
		remaining := groups[scope]
		for len(remaining) > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			n := min(len(remaining), vectorAbsenceBatchSize)
			batch := remaining[:n]
			remaining = remaining[n:]
			var filterIDs any = batch
			if n == 1 {
				filterIDs = batch[0]
			}
			result, err := search(ctx, &types.SearchRequest{
				IndexNames: []string{scope.index}, KbIDs: []string{scope.kb},
				Filter:       map[string]any{"id": filterIDs, "doc_id": scope.doc, "available_int": 1, "must_not": map[string]any{"exists": vectorField}},
				SelectFields: []string{"id", "kb_id", "doc_id"}, Limit: n, RejectPartialResults: true,
			})
			if err != nil {
				return fmt.Errorf("incomplete KNN scores: verify missing candidate vector: %w", err)
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if result == nil || result.Total != int64(n) || len(result.Chunks) != n {
				return missing
			}
			unconfirmed := make(map[string]bool, n)
			for _, id := range batch {
				unconfirmed[id] = true
			}
			for _, row := range result.Chunks {
				id := exactIdentityString(row["_id"])
				if !unconfirmed[id] || exactIdentityString(row["_index"]) != scope.index ||
					exactIdentityString(row["kb_id"]) != scope.kb || exactIdentityString(row["doc_id"]) != scope.doc {
					return missing
				}
				delete(unconfirmed, id)
			}
			if len(unconfirmed) != 0 {
				return missing
			}
		}
	}
	return nil
}
