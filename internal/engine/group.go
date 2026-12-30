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
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"ragflow/internal/engine/types"
)

// ChunkGrouper performs grouping in the document engine. It may report
// ErrChunkGroupingUnsupported before visiting any groups.
type ChunkGrouper interface {
	GroupChunks(context.Context, types.ChunkGroupRequest, types.ChunkGroupVisitor) error
}

// VisitChunkGroups uses native grouping when available. For engines without it,
// each matching row is visited with count one, so callers can use the same reducer.
// The timeout bounds the native grouping call, the cursor walk fallback, or each
// offset-fallback page.
func VisitChunkGroups(ctx context.Context, docEngine DocEngine, req types.ChunkGroupRequest, timeout time.Duration, visit types.ChunkGroupVisitor) error {
	if err := validateChunkGroupRequest(docEngine, req); err != nil {
		return err
	}
	if handled, err := tryNativeChunkGrouping(ctx, docEngine, req, timeout, visit); handled {
		return err
	}

	filter, fields, projectContent := buildChunkGroupFallbackParams(docEngine, req)
	visitRows := chunkGroupRowVisitor(req.RequireNonEmptyContent, projectContent, visit)
	const pageSize = 1000
	searchReq := types.SearchRequest{
		IndexNames:         []string{req.IndexName},
		KbIDs:              []string{req.DatasetID},
		Limit:              pageSize,
		SelectFields:       fields,
		Filter:             filter,
		IncludeUnavailable: req.IncludeUnavailable,
	}
	if _, ok := docEngine.(types.RowWalker); ok {
		return visitChunkGroupsByWalk(ctx, docEngine, searchReq, timeout, visitRows)
	}
	return visitChunkGroupsByOffset(ctx, docEngine, searchReq, timeout, visitRows)
}

func validateChunkGroupRequest(docEngine DocEngine, req types.ChunkGroupRequest) error {
	if docEngine == nil {
		return fmt.Errorf("document engine is not initialized")
	}
	if req.IndexName == "" || req.DatasetID == "" || len(req.Fields) == 0 {
		return fmt.Errorf("chunk grouping requires an index, dataset and fields")
	}
	if req.GroupByMember && len(req.Fields) != 1 {
		return fmt.Errorf("chunk grouping by member requires exactly one field")
	}
	return nil
}

func tryNativeChunkGrouping(ctx context.Context, docEngine DocEngine, req types.ChunkGroupRequest, timeout time.Duration, visit types.ChunkGroupVisitor) (bool, error) {
	grouper, ok := docEngine.(ChunkGrouper)
	if !ok {
		return false, nil
	}
	groupCtx, cancel := chunkGroupContext(ctx, timeout)
	err := grouper.GroupChunks(groupCtx, req, visit)
	cancel()
	if errors.Is(err, types.ErrChunkGroupingUnsupported) {
		return false, nil
	}
	return true, err
}

func buildChunkGroupFallbackParams(docEngine DocEngine, req types.ChunkGroupRequest) (filter map[string]any, fields []string, projectContent bool) {
	filter = make(map[string]any, len(req.Filter)+2)
	maps.Copy(filter, req.Filter)
	filter["kb_id"] = []string{req.DatasetID}
	if len(req.RequireAnyField) > 0 && (Type(docEngine) == EngineElasticsearch || Type(docEngine) == EngineOpenSearch) {
		filter = map[string]any{"and": []map[string]any{filter, types.AnyChunkFieldExists(req.RequireAnyField)}}
	}
	fields = req.Fields
	projectContent = req.RequireNonEmptyContent && !slices.Contains(fields, "content_with_weight")
	if projectContent {
		fields = append(slices.Clone(fields), "content_with_weight")
	}
	return filter, fields, projectContent
}

func chunkGroupRowVisitor(requireNonEmptyContent, projectContent bool, visit types.ChunkGroupVisitor) func([]map[string]any) error {
	return func(rows []map[string]any) error {
		for _, row := range rows {
			if requireNonEmptyContent {
				content, _ := row["content_with_weight"].(string)
				if content == "" {
					continue
				}
				if projectContent {
					delete(row, "content_with_weight")
				}
			}
			if err := visit(types.ChunkGroup{Fields: row, Count: 1}); err != nil {
				return err
			}
		}
		return nil
	}
}

func visitChunkGroupsByWalk(
	ctx context.Context,
	docEngine DocEngine,
	searchReq types.SearchRequest,
	timeout time.Duration,
	visitRows func([]map[string]any) error,
) error {
	walkCtx, cancel := chunkGroupContext(ctx, timeout)
	defer cancel()
	return WalkRows(walkCtx, docEngine, &searchReq, visitRows)
}

func visitChunkGroupsByOffset(
	ctx context.Context,
	docEngine DocEngine,
	searchReq types.SearchRequest,
	timeout time.Duration,
	visitRows func([]map[string]any) error,
) error {
	pageSize := searchReq.Limit
	for offset := 0; ; {
		pageReq := searchReq
		pageReq.Offset = offset
		searchCtx, cancel := chunkGroupContext(ctx, timeout)
		result, err := docEngine.Search(searchCtx, &pageReq)
		cancel()
		if err != nil {
			return err
		}
		if result == nil || len(result.Chunks) == 0 {
			return nil
		}
		if err := visitRows(result.Chunks); err != nil {
			return err
		}
		offset += len(result.Chunks)
		if result.Total > 0 {
			if int64(offset) >= result.Total {
				return nil
			}
			continue
		}
		if len(result.Chunks) < pageSize {
			return nil
		}
	}
}

func chunkGroupContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout > 0 {
		return context.WithTimeout(ctx, timeout)
	}
	return ctx, func() {}
}
