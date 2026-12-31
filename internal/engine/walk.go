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

package engine

import (
	"context"
	"fmt"

	"ragflow/internal/engine/types"
)

// fallbackWalkPageSize is the page the offset walk asks for when the caller names
// none. It is a bound on one response, not on the walk.
const fallbackWalkPageSize = 1000

// WalkRows visits every row req matches, one page at a time.
//
// It is the read for callers that need each row - the ids a delete retracts, the
// rows a version puts back, the set a page graph is folded from. Offset paging is
// not safe for those:
//
//   - A filter-only request carries no total order. The logical "id" cannot be
//     sorted on (Elasticsearch drops it: ordering on _id needs id_field_data),
//     so two requests at different offsets may hand back the same row and skip
//     another - a skipped row is a chunk a restore never puts back.
//   - Past index.max_result_window the engine refuses the request outright, so a
//     dataset large enough to need a scan cannot be scanned by offset at all.
//
// An engine that offers types.RowWalker walks a cursor instead (scroll on
// Elasticsearch, a cursor on Infinity); the walk then carries no offset and no
// sort, and neither limit applies. The other engines fall back to offset paging,
// which keeps their behaviour but advances by the rows returned rather than by
// the size asked for, and stops on the engine's total rather than on a short page.
//
// Requests carrying match expressions never take the cursor path: those are ranked
// reads, not scans, and the cursor contract is filter-only.
func WalkRows(ctx context.Context, docEngine DocEngine, req *types.SearchRequest, visit func(page []map[string]interface{}) error) error {
	if docEngine == nil {
		return fmt.Errorf("document engine is not initialized")
	}
	if visit == nil || req == nil {
		return nil
	}
	if searcher, ok := docEngine.(types.RowWalker); ok && len(req.MatchExprs) == 0 && len(req.IndexNames) > 0 {
		return searcher.Walk(ctx, req, visit)
	}
	return walkByOffset(ctx, docEngine, req, visit)
}

// walkByOffset is WalkRows for engines with no cursor: it reads the set one page
// at a time and relies on the engine's total to know where it ends.
//
// The offsets advance by len(page), not by the page size asked for. An engine that
// caps a page below the request would otherwise leave the rows between the cap and
// the next offset unread, and those rows are exactly what the caller is collecting.
func walkByOffset(ctx context.Context, docEngine DocEngine, req *types.SearchRequest, visit func(page []map[string]interface{}) error) error {
	return walkByOffsetWithPageContext(ctx, docEngine, req, nil, visit)
}

func walkByOffsetWithPageContext(
	ctx context.Context,
	docEngine DocEngine,
	req *types.SearchRequest,
	pageContext func(context.Context) (context.Context, context.CancelFunc),
	visit func(page []map[string]interface{}) error,
) error {
	pageSize := req.Limit
	if pageSize <= 0 {
		pageSize = fallbackWalkPageSize
	}
	page := *req
	page.Limit = pageSize
	offset := req.Offset
	if offset < 0 {
		offset = 0
	}
	for {
		page.Offset = offset
		searchCtx := ctx
		cancel := func() {}
		if pageContext != nil {
			searchCtx, cancel = pageContext(ctx)
		}
		res, err := docEngine.Search(searchCtx, &page)
		cancel()
		if err != nil {
			return err
		}
		if res == nil || len(res.Chunks) == 0 {
			return nil
		}
		if err := visit(res.Chunks); err != nil {
			return err
		}
		offset += len(res.Chunks)
		// Total is authoritative when the engine reports one; a short page is the
		// only end-of-result signal the others give.
		if res.Total > 0 {
			if int64(offset) >= res.Total {
				return nil
			}
			continue
		}
		if len(res.Chunks) < pageSize {
			return nil
		}
	}
}
