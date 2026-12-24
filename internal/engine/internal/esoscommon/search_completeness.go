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

import "fmt"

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

// CompleteResult requires a numeric score for each requested candidate.
func (r StrictKNNResponse) CompleteResult(ids []string) (map[string]any, error) {
	if err := r.CheckCompleteness(true); err != nil {
		return nil, err
	}
	scored := make(map[string]bool, len(r.Hits.Hits))
	for _, hit := range r.Hits.Hits {
		id, idOK := hit["_id"].(string)
		_, scoreOK := hit["_score"].(float64)
		if idOK && scoreOK {
			scored[id] = true
		}
	}
	for _, id := range ids {
		if !scored[id] {
			return nil, fmt.Errorf("incomplete KNN scores: missing candidate score")
		}
	}
	return map[string]any{"hits": map[string]any{"hits": r.Hits.Hits}}, nil
}
