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
