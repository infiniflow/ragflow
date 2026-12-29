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

package types

import (
	"context"
	"errors"
)

// ErrStopWalk ends a Walk early without failing it: whatever the visitor has
// already collected is the answer, and the engine releases its cursor.
var ErrStopWalk = errors.New("engine: stop walking the result set")

// RowWalker is the capability a caller needs when it has to read every row
// of a result set rather than a page of it.
//
// It exists because neither of the two things a caller can do with Search is
// safe for that:
//
//   - Offset paging stops at index.max_result_window: past ten thousand hits the
//     engine refuses the request outright, so a scan either errors or has to be
//     split into queries whose result sets are known to be small.
//   - Sorting by the logical "id" and paging with search_after does not work.
//     "id" is the Elasticsearch _id shimmed into the row, ordering on _id needs
//     indices.id_field_data, and ParseOrderByExpr therefore drops the field. The
//     request still routes to search_after, but the engine emits no sort clause,
//     every response carries no cursor, and the walk returns the first batch and
//     stops - silently, with no error to notice.
//
// An engine that implements this walks the whole set and returns the rows in no
// particular order. Requests carrying match expressions are rejected: the scans
// that need this are filter-only, and a ranked walk would be a different
// contract.
type RowWalker interface {
	// Walk hands the set over one page at a time, so peak memory follows the
	// page size rather than the set. Callers that aggregate - an id set, a name
	// bucket, a count - should use this and drop each page as it goes.
	//
	// Returning ErrStopWalk from visit ends the walk successfully; any other
	// error aborts it and releases the engine's cursor.
	Walk(ctx context.Context, req *SearchRequest, visit func(page []map[string]interface{}) error) error
}

// MetadataRowWalker is the metadata-store counterpart of RowWalker: it walks a
// tenant's metadata rows with a cursor instead of offset paging, whose result
// window would truncate full reads. Rows carry the shape SearchMetadata returns
// ("id" and "meta_fields"); ErrStopWalk ends the walk successfully.
type MetadataRowWalker interface {
	WalkMetadata(ctx context.Context, tenantID string, kbIDs []string, visit func(rows []map[string]interface{}) error) error
}
