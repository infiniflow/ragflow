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
	routes, err := r.chunkRoutes(ctx, req.KbIDs, req.IndexNames)
	if err != nil {
		return err
	}
	if len(routes) == 1 && len(req.KbIDs) == 0 && len(routes[0].kbIDs) == 0 && routes[0].engine == r.primary {
		if walker, ok := r.primary.(types.RowWalker); ok {
			return walker.Walk(ctx, req, visit)
		}
		return WalkRows(ctx, r.primary, req, visit)
	}
	stop := &walkStop{}
	wrapped := stop.wrap(visit)
	for _, route := range routes {
		if stop.stopped {
			return nil
		}
		impl := route.engine
		scoped := *req
		if len(route.kbIDs) > 0 {
			scoped.KbIDs = route.kbIDs
		}
		var walkErr error
		if walker, ok := impl.(types.RowWalker); ok {
			walkErr = walker.Walk(ctx, &scoped, wrapped)
		} else {
			walkErr = WalkRows(ctx, impl, &scoped, wrapped)
		}
		if stop.done(walkErr) {
			return nil
		}
		if walkErr != nil {
			return walkErr
		}
	}
	return nil
}

type walkStop struct {
	stopped bool
}

func (s *walkStop) wrap(visit func(page []map[string]interface{}) error) func(page []map[string]interface{}) error {
	return func(page []map[string]interface{}) error {
		if s.stopped {
			return types.ErrStopWalk
		}
		err := visit(page)
		if errors.Is(err, types.ErrStopWalk) {
			s.stopped = true
		}
		return err
	}
}

func (s *walkStop) done(err error) bool {
	return s.stopped || errors.Is(err, types.ErrStopWalk)
}

func (r *RoutingEngine) WalkMetadata(ctx context.Context, tenantID string, kbIDs []string, visit func(rows []map[string]interface{}) error) error {
	routes, err := r.metadataRoutes(ctx, kbIDs)
	if err != nil {
		return err
	}
	stop := &walkStop{}
	wrapped := stop.wrap(visit)
	for _, route := range routes {
		if stop.stopped {
			return nil
		}
		impl, scoped := route.engine, route.kbIDs
		var walkErr error
		if walker, ok := impl.(types.MetadataRowWalker); ok {
			walkErr = walker.WalkMetadata(ctx, tenantID, scoped, wrapped)
		} else {
			walkErr = walkMetadataBySearch(ctx, impl, tenantID, scoped, wrapped)
		}
		if stop.done(walkErr) {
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
	routes, err := r.chunkRoutes(ctx, req.KbIDs, req.IndexNames)
	if err != nil {
		return nil, err
	}
	if len(routes) == 1 && len(routes[0].kbIDs) == 0 {
		searcher, ok := routes[0].engine.(regexpSearcher)
		if !ok {
			return nil, fmt.Errorf("document engine does not support regexp search")
		}
		return searcher.SearchByRegexp(ctx, req)
	}
	if len(routes) == 1 {
		searcher, ok := routes[0].engine.(regexpSearcher)
		if !ok {
			return nil, fmt.Errorf("document engine does not support regexp search")
		}
		return searcher.SearchByRegexp(ctx, req)
	}
	merged := &types.SearchResult{}
	for _, route := range routes {
		searcher, ok := route.engine.(regexpSearcher)
		if !ok {
			return nil, fmt.Errorf("document engine does not support regexp search")
		}
		scoped := *req
		if len(route.kbIDs) > 0 {
			scoped.KbIDs = route.kbIDs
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
