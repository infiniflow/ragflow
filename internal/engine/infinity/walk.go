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

package infinity

import (
	"context"
	"errors"
	"fmt"

	"ragflow/internal/engine/types"
)

// allRowsPageSize is how many rows one request of a walk returns. It bounds a
// single response, not the walk.
const allRowsPageSize = 1000

// The engine advertises the capability so a caller can type-assert for it
// instead of paging by hand.
var _ types.RowWalker = (*Engine)(nil)

// Walk hands the whole result set of a filter-only request to visit, one page
// at a time.
//
// Infinity has no scroll: it pages with LIMIT/OFFSET, and the API exposes no
// sortable key to walk past the offset with. A walk here therefore still costs
// the engine a re-scan per page, but it does not have the failure mode that made
// the callers wrong - there is no result window to exceed, so a set of any size
// is readable - and it keeps only one page in memory.
//
// Each index is walked on its own: Search merges the rows of several tables and
// truncates the merged result to one page size, so paging across tables would
// drop rows.
//
// Offset, Limit and OrderBy on req are ignored: this reads everything.
func (e *Engine) Walk(ctx context.Context, req *types.SearchRequest, visit func(page []map[string]interface{}) error) error {
	if req == nil {
		return fmt.Errorf("infinity Walk: nil request")
	}
	if visit == nil {
		return fmt.Errorf("infinity Walk: nil visitor")
	}
	if len(req.MatchExprs) > 0 {
		return fmt.Errorf("infinity Walk: match expressions are not supported, this walks filter-only result sets")
	}
	if len(req.IndexNames) == 0 {
		return fmt.Errorf("infinity Walk: no index names")
	}

	for _, indexName := range req.IndexNames {
		page := *req
		page.IndexNames = []string{indexName}
		page.Limit = allRowsPageSize
		// A walk does not care about order, and asking for one costs the engine a
		// sort pass per page.
		page.OrderBy = nil
		if err := walkPages(ctx, e.Search, page, visit); err != nil {
			return err
		}
	}
	return nil
}

// walkPages drives the paging loop over one index. It is separate from the
// engine so the loop can be tested without an Infinity instance.
//
// The walk ends on an empty page, on a short page, or when the reported total is
// reached - the short-page check is what keeps it correct when the total is not
// reported.
func walkPages(
	ctx context.Context,
	search func(context.Context, *types.SearchRequest) (*types.SearchResult, error),
	req types.SearchRequest,
	visit func([]map[string]interface{}) error,
) error {
	page := req
	if page.Limit <= 0 {
		page.Limit = allRowsPageSize
	}
	for offset := 0; ; offset += page.Limit {
		page.Offset = offset
		res, err := search(ctx, &page)
		if err != nil {
			return err
		}
		if res == nil || len(res.Chunks) == 0 {
			return nil
		}
		if err := visit(res.Chunks); err != nil {
			if errors.Is(err, types.ErrStopWalk) {
				return nil
			}
			return err
		}
		if len(res.Chunks) < page.Limit {
			return nil
		}
		if res.Total > 0 && int64(offset+len(res.Chunks)) >= res.Total {
			return nil
		}
	}
}
