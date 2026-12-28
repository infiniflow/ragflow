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
	engines, err := r.enginesForDatasets(req.KbIDs)
	if err != nil {
		return err
	}
	for _, impl := range engines {
		scoped := *req
		if len(req.KbIDs) > 0 {
			scoped.KbIDs = filterKbIDsForEngine(r, impl, req.KbIDs)
			if len(scoped.KbIDs) == 0 {
				continue
			}
		}
		if walker, ok := impl.(types.RowWalker); ok {
			if err := walker.Walk(ctx, &scoped, visit); err != nil {
				return err
			}
			continue
		}
		if err := WalkRows(ctx, impl, &scoped, visit); err != nil {
			return err
		}
	}
	return nil
}

func (r *RoutingEngine) WalkMetadata(ctx context.Context, tenantID string, kbIDs []string, visit func(rows []map[string]interface{}) error) error {
	engines, err := r.enginesForDatasets(kbIDs)
	if err != nil {
		return err
	}
	for _, impl := range engines {
		scoped := kbIDs
		if len(kbIDs) > 0 {
			scoped = filterKbIDsForEngine(r, impl, kbIDs)
			if len(scoped) == 0 {
				continue
			}
		}
		walker, ok := impl.(types.MetadataRowWalker)
		if !ok {
			return fmt.Errorf("resource group engine does not support metadata walks")
		}
		if err := walker.WalkMetadata(ctx, tenantID, scoped, visit); err != nil {
			return err
		}
	}
	return nil
}

func (r *RoutingEngine) SearchByRegexp(ctx context.Context, req *types.RegexpSearchRequest) (*types.SearchResult, error) {
	if req == nil {
		return nil, fmt.Errorf("regexp search request is required")
	}
	engines, err := r.enginesForDatasets(req.KbIDs)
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
			scoped.KbIDs = filterKbIDsForEngine(r, engines[0], req.KbIDs)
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
			scoped.KbIDs = filterKbIDsForEngine(r, impl, req.KbIDs)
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
	return merged, nil
}
