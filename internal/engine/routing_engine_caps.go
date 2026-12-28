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
	"math"

	"ragflow/internal/engine/types"
)

const (
	regexpSearchCap      = 30
	metadataWalkPageSize = 1000
)

type regexpSearcher interface {
	SearchByRegexp(ctx context.Context, req *types.RegexpSearchRequest) (*types.SearchResult, error)
}

var (
	_ types.RowWalker         = (*RoutingEngine)(nil)
	_ types.MetadataRowWalker = (*RoutingEngine)(nil)
	_ regexpSearcher          = (*RoutingEngine)(nil)
)

func (r *RoutingEngine) Walk(ctx context.Context, req *types.SearchRequest, visit func(page []map[string]interface{}) error) error {
	if req == nil {
		return nil
	}
	engines, err := r.enginesForDatasets(ctx, req.KbIDs)
	if err != nil {
		return err
	}
	stopped := false
	wrapped := func(page []map[string]interface{}) error {
		if stopped {
			return types.ErrStopWalk
		}
		err := visit(page)
		if errors.Is(err, types.ErrStopWalk) {
			stopped = true
		}
		return err
	}
	for _, impl := range engines {
		if stopped {
			return nil
		}
		scoped := *req
		if len(req.KbIDs) > 0 {
			filtered, filterErr := filterKbIDsForEngine(ctx, r, impl, req.KbIDs)
			if filterErr != nil {
				return filterErr
			}
			scoped.KbIDs = filtered
			if len(scoped.KbIDs) == 0 {
				continue
			}
		}
		var walkErr error
		if walker, ok := impl.(types.RowWalker); ok {
			walkErr = walker.Walk(ctx, &scoped, wrapped)
		} else {
			walkErr = WalkRows(ctx, impl, &scoped, wrapped)
		}
		if errors.Is(walkErr, types.ErrStopWalk) || stopped {
			return nil
		}
		if walkErr != nil {
			return walkErr
		}
	}
	return nil
}

func (r *RoutingEngine) WalkMetadata(ctx context.Context, tenantID string, kbIDs []string, visit func(rows []map[string]interface{}) error) error {
	engines, err := r.enginesForDatasets(ctx, kbIDs)
	if err != nil {
		return err
	}
	stopped := false
	wrapped := func(rows []map[string]interface{}) error {
		if stopped {
			return types.ErrStopWalk
		}
		err := visit(rows)
		if errors.Is(err, types.ErrStopWalk) {
			stopped = true
		}
		return err
	}
	for _, impl := range engines {
		if stopped {
			return nil
		}
		scoped := kbIDs
		if len(kbIDs) > 0 {
			filtered, filterErr := filterKbIDsForEngine(ctx, r, impl, kbIDs)
			if filterErr != nil {
				return filterErr
			}
			scoped = filtered
			if len(scoped) == 0 {
				continue
			}
		}
		var walkErr error
		if walker, ok := impl.(types.MetadataRowWalker); ok {
			walkErr = walker.WalkMetadata(ctx, tenantID, scoped, wrapped)
		} else {
			walkErr = walkMetadataBySearch(ctx, impl, tenantID, scoped, wrapped)
		}
		if errors.Is(walkErr, types.ErrStopWalk) || stopped {
			return nil
		}
		if walkErr != nil {
			return walkErr
		}
	}
	return nil
}

func walkMetadataBySearch(ctx context.Context, impl DocEngine, tenantID string, kbIDs []string, visit func(rows []map[string]interface{}) error) error {
	filter := map[string]interface{}{"kb_id": kbIDs}
	if Type(impl) == EngineOpenGauss {
		result, err := impl.SearchMetadata(ctx, &types.SearchMetadataRequest{
			TenantID: tenantID,
			Limit:    math.MaxInt,
			Filter:   filter,
		})
		if err != nil {
			return err
		}
		if result == nil || len(result.MetadataRecords) == 0 {
			return nil
		}
		return visit(result.MetadataRecords)
	}
	for offset := 0; ; {
		result, err := impl.SearchMetadata(ctx, &types.SearchMetadataRequest{
			TenantID: tenantID,
			Offset:   offset,
			Limit:    metadataWalkPageSize,
			Filter:   filter,
		})
		if err != nil {
			return err
		}
		if result == nil || len(result.MetadataRecords) == 0 {
			return nil
		}
		if err := visit(result.MetadataRecords); err != nil {
			return err
		}
		offset += len(result.MetadataRecords)
		if result.Total > 0 {
			if int64(offset) >= result.Total {
				return nil
			}
			continue
		}
		if len(result.MetadataRecords) < metadataWalkPageSize {
			return nil
		}
	}
}

func (r *RoutingEngine) SearchByRegexp(ctx context.Context, req *types.RegexpSearchRequest) (*types.SearchResult, error) {
	if req == nil {
		return nil, fmt.Errorf("regexp search request is required")
	}
	engines, err := r.enginesForDatasets(ctx, req.KbIDs)
	if err != nil {
		return nil, err
	}
	if len(engines) == 1 {
		searcher, ok := engines[0].(regexpSearcher)
		if !ok {
			return nil, fmt.Errorf("document engine does not support regexp search")
		}
		scoped := *req
		if len(req.KbIDs) > 0 {
			filtered, filterErr := filterKbIDsForEngine(ctx, r, engines[0], req.KbIDs)
			if filterErr != nil {
				return nil, filterErr
			}
			if len(filtered) == 0 {
				return &types.SearchResult{}, nil
			}
			scoped.KbIDs = filtered
		}
		return searcher.SearchByRegexp(ctx, &scoped)
	}
	merged := &types.SearchResult{}
	for _, impl := range engines {
		searcher, ok := impl.(regexpSearcher)
		if !ok {
			return nil, fmt.Errorf("document engine does not support regexp search")
		}
		scoped := *req
		if len(req.KbIDs) > 0 {
			filtered, filterErr := filterKbIDsForEngine(ctx, r, impl, req.KbIDs)
			if filterErr != nil {
				return nil, filterErr
			}
			scoped.KbIDs = filtered
			if len(scoped.KbIDs) == 0 {
				continue
			}
		}
		part, err := searcher.SearchByRegexp(ctx, &scoped)
		if err != nil {
			return nil, err
		}
		if part == nil {
			continue
		}
		merged.Chunks = append(merged.Chunks, part.Chunks...)
		merged.Total += part.Total
	}
	sortSearchChunks(merged.Chunks, req.Sort)
	if !req.ReturnAll && len(merged.Chunks) > regexpSearchCap {
		merged.Chunks = merged.Chunks[:regexpSearchCap]
	}
	return merged, nil
}
