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
	"context"
	"fmt"

	"ragflow/internal/engine/internal/esoscommon"
	"ragflow/internal/engine/types"
)

// Walk scans a filter-only request with a scroll cursor, independent of the result window.
func (e *Engine) Walk(ctx context.Context, req *types.SearchRequest, visit func([]map[string]any) error) error {
	return esoscommon.WalkChunks(ctx, e.client.Perform, req, buildBoolQueryFromCondition, visit)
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

	query := e.buildMetadataQueryFromCondition(map[string]any{"kb_id": kbIDs})
	if query == nil {
		query = map[string]any{"match_all": map[string]any{}}
	}
	index := esoscommon.BuildMetadataIndexName(tenantID)
	return esoscommon.Scroll(ctx, e.client.Perform, []string{index}, query, nil, visit)
}

var _ types.MetadataRowWalker = (*Engine)(nil)
