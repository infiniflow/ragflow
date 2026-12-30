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

type chunkPagerankAdjuster interface {
	AdjustChunkPagerank(ctx context.Context, indexName, chunkID, kbID string, delta, minWeight, maxWeight float64) error
}

type insertChunksNoRefresh interface {
	InsertChunksNoRefresh(ctx context.Context, chunks []map[string]interface{}, baseName string, datasetID string, language string) ([]string, error)
}

type deleteChunksNoRefresh interface {
	DeleteChunksNoRefresh(ctx context.Context, condition map[string]interface{}, baseName string, datasetID string) (int64, error)
}

type chunkIndexRefresher interface {
	RefreshChunkIndex(ctx context.Context, index string) error
}

func (r *RoutingEngine) AdjustChunkPagerank(ctx context.Context, indexName, chunkID, kbID string, delta, minWeight, maxWeight float64) error {
	impl, err := r.engineForDataset(ctx, kbID)
	if err != nil {
		return err
	}
	if adjuster, ok := impl.(chunkPagerankAdjuster); ok {
		return adjuster.AdjustChunkPagerank(ctx, indexName, chunkID, kbID, delta, minWeight, maxWeight)
	}
	raw, err := impl.GetChunk(ctx, indexName, chunkID, []string{kbID})
	if err != nil {
		return err
	}
	chunk, ok := raw.(map[string]interface{})
	if !ok {
		return fmt.Errorf("unexpected chunk shape for pagerank adjust")
	}
	current, _ := chunk["pagerank_fea"].(float64)
	next := current + delta
	if next < minWeight {
		next = minWeight
	}
	if next > maxWeight {
		next = maxWeight
	}
	return impl.UpdateChunks(ctx, map[string]interface{}{"id": chunkID}, map[string]interface{}{"pagerank_fea": next}, indexName, kbID)
}

func (r *RoutingEngine) InsertChunksNoRefresh(ctx context.Context, chunks []map[string]interface{}, baseName string, datasetID string, language string) ([]string, error) {
	return r.insertDatasetChunks(ctx, chunks, baseName, datasetID, language, false)
}

func (r *RoutingEngine) DeleteChunksNoRefresh(ctx context.Context, condition map[string]interface{}, baseName string, datasetID string) (int64, error) {
	return r.deleteDatasetChunks(ctx, condition, baseName, datasetID, false)
}

func (r *RoutingEngine) insertDatasetChunks(ctx context.Context, chunks []map[string]interface{}, baseName, datasetID, language string, refresh bool) ([]string, error) {
	impl, err := r.engineForDataset(ctx, datasetID)
	if err != nil {
		return nil, err
	}
	return insertChunksOnEngine(ctx, impl, chunks, baseName, datasetID, language, refresh)
}

func (r *RoutingEngine) deleteDatasetChunks(ctx context.Context, condition map[string]interface{}, baseName, datasetID string, refresh bool) (int64, error) {
	impl, err := r.engineForDataset(ctx, datasetID)
	if err != nil {
		return 0, err
	}
	return deleteChunksOnEngine(ctx, impl, condition, baseName, datasetID, refresh)
}

func insertChunksOnEngine(ctx context.Context, impl DocEngine, chunks []map[string]interface{}, baseName, datasetID, language string, refresh bool) ([]string, error) {
	if !refresh {
		if bulk, ok := impl.(insertChunksNoRefresh); ok {
			return bulk.InsertChunksNoRefresh(ctx, chunks, baseName, datasetID, language)
		}
	}
	return impl.InsertChunks(ctx, chunks, baseName, datasetID, language)
}

func deleteChunksOnEngine(ctx context.Context, impl DocEngine, condition map[string]interface{}, baseName, datasetID string, refresh bool) (int64, error) {
	if !refresh {
		if bulk, ok := impl.(deleteChunksNoRefresh); ok {
			return bulk.DeleteChunksNoRefresh(ctx, condition, baseName, datasetID)
		}
	}
	return impl.DeleteChunks(ctx, condition, baseName, datasetID)
}

func mergeRouteSearch(routes []datasetRoute, fetch func(datasetRoute) (*types.SearchResult, error)) (*types.SearchResult, error) {
	merged := &types.SearchResult{}
	for _, route := range routes {
		part, err := fetch(route)
		if err != nil {
			return nil, err
		}
		if part == nil {
			continue
		}
		merged.Chunks = append(merged.Chunks, part.Chunks...)
		merged.Total += part.Total
	}
	return merged, nil
}

// RefreshDatasetChunkIndex refreshes index only on the engine that holds
// datasetID. Engines without deferred indexing need no refresh.
func RefreshDatasetChunkIndex(ctx context.Context, docEngine DocEngine, index, datasetID string) error {
	impl, err := ForDataset(ctx, docEngine, datasetID)
	if err != nil {
		return err
	}
	refresher, ok := impl.(chunkIndexRefresher)
	if !ok {
		return nil
	}
	return refresher.RefreshChunkIndex(ctx, index)
}

func (r *RoutingEngine) RefreshChunkIndex(ctx context.Context, index string) error {
	var first error
	for _, impl := range r.allEngines() {
		refresher, ok := impl.(chunkIndexRefresher)
		if !ok {
			continue
		}
		if err := refresher.RefreshChunkIndex(ctx, index); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (r *RoutingEngine) GroupChunks(ctx context.Context, req types.ChunkGroupRequest, visit types.ChunkGroupVisitor) error {
	impl, err := r.engineForDataset(ctx, req.DatasetID)
	if err != nil {
		return err
	}
	grouper, ok := impl.(ChunkGrouper)
	if !ok {
		return types.ErrChunkGroupingUnsupported
	}
	return grouper.GroupChunks(ctx, req, visit)
}
