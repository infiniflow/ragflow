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

//go:build !desktop

package engine

import (
	"context"
	"fmt"
	"sync"
	"time"

	"ragflow/internal/engine/elasticsearch"
	"ragflow/internal/engine/types"
	"ragflow/internal/server/config"

	"gorm.io/gorm"
)

// lazyElasticsearchEngine delays group-cluster setup until a dataset actually
// uses that group. An unused or temporarily unreachable group must not block
// process startup or the primary health probe.
type lazyElasticsearchEngine struct {
	mu       sync.Mutex
	name     string
	cfg      config.ElasticsearchConfig
	impl     DocEngine
	inflight chan struct{}
	lastErr  error
	lastFail time.Time
}

const lazyEngineFailBackoff = 5 * time.Second
const lazyEngineInitTimeout = 20 * time.Second

func newLazyElasticsearchEngine(name string, cfg config.ElasticsearchConfig) *lazyElasticsearchEngine {
	return &lazyElasticsearchEngine{name: name, cfg: cfg}
}

func (e *lazyElasticsearchEngine) get(ctx context.Context) (DocEngine, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		e.mu.Lock()
		if e.impl != nil {
			impl := e.impl
			e.mu.Unlock()
			return impl, nil
		}
		if e.lastErr != nil && time.Since(e.lastFail) < lazyEngineFailBackoff {
			err := e.lastErr
			e.mu.Unlock()
			return nil, err
		}
		if e.inflight != nil {
			wait := e.inflight
			e.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-wait:
				continue
			}
		}
		e.inflight = make(chan struct{})
		e.mu.Unlock()

		// Initialization is shared by every waiter, so one cancelled caller
		// must not fail or delay the others.
		initCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lazyEngineInitTimeout)
		impl, err := elasticsearch.NewEngine(initCtx, e.cfg)
		cancel()

		e.mu.Lock()
		if err != nil {
			e.lastErr = fmt.Errorf("resource_groups.%s.elasticsearch: %w", e.name, err)
			e.lastFail = time.Now()
			close(e.inflight)
			e.inflight = nil
			fail := e.lastErr
			e.mu.Unlock()
			return nil, fail
		}
		e.impl = impl
		e.lastErr = nil
		close(e.inflight)
		e.inflight = nil
		e.mu.Unlock()
		return impl, nil
	}
}

func (e *lazyElasticsearchEngine) CreateChunkStore(ctx context.Context, baseName, datasetID string, vectorSize int, parserID, language string) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	return impl.CreateChunkStore(ctx, baseName, datasetID, vectorSize, parserID, language)
}

func (e *lazyElasticsearchEngine) InsertChunks(ctx context.Context, chunks []map[string]interface{}, baseName string, datasetID string, language string) ([]string, error) {
	return e.insertChunks(ctx, chunks, baseName, datasetID, language, true)
}

func (e *lazyElasticsearchEngine) UpdateChunks(ctx context.Context, condition map[string]interface{}, newValue map[string]interface{}, baseName string, datasetID string) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	return impl.UpdateChunks(ctx, condition, newValue, baseName, datasetID)
}

func (e *lazyElasticsearchEngine) DeleteChunks(ctx context.Context, condition map[string]interface{}, baseName string, datasetID string) (int64, error) {
	return e.deleteChunks(ctx, condition, baseName, datasetID, true)
}

func (e *lazyElasticsearchEngine) Search(ctx context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	impl, err := e.get(ctx)
	if err != nil {
		return nil, err
	}
	return impl.Search(ctx, req)
}

func (e *lazyElasticsearchEngine) GetChunk(ctx context.Context, baseName, chunkID string, datasetIDs []string) (interface{}, error) {
	impl, err := e.get(ctx)
	if err != nil {
		return nil, err
	}
	return impl.GetChunk(ctx, baseName, chunkID, datasetIDs)
}

func (e *lazyElasticsearchEngine) DropChunkStore(ctx context.Context, baseName, datasetID string) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	return impl.DropChunkStore(ctx, baseName, datasetID)
}

func (e *lazyElasticsearchEngine) ChunkStoreExists(ctx context.Context, baseName, datasetID string) (bool, error) {
	impl, err := e.get(ctx)
	if err != nil {
		return false, err
	}
	return impl.ChunkStoreExists(ctx, baseName, datasetID)
}

func (e *lazyElasticsearchEngine) CreateMetadataStore(ctx context.Context, tenantID string) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	return impl.CreateMetadataStore(ctx, tenantID)
}

func (e *lazyElasticsearchEngine) InsertMetadata(ctx context.Context, metadata []map[string]interface{}, tenantID string) ([]string, error) {
	impl, err := e.get(ctx)
	if err != nil {
		return nil, err
	}
	return impl.InsertMetadata(ctx, metadata, tenantID)
}

func (e *lazyElasticsearchEngine) UpdateMetadata(ctx context.Context, docID string, datasetID string, metaFields map[string]interface{}, tenantID string) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	return impl.UpdateMetadata(ctx, docID, datasetID, metaFields, tenantID)
}

func (e *lazyElasticsearchEngine) DeleteMetadata(ctx context.Context, condition map[string]interface{}, tenantID string) (int64, error) {
	impl, err := e.get(ctx)
	if err != nil {
		return 0, err
	}
	return impl.DeleteMetadata(ctx, condition, tenantID)
}

func (e *lazyElasticsearchEngine) DeleteMetadataKeys(ctx context.Context, docID string, datasetID string, keys []string, tenantID string) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	return impl.DeleteMetadataKeys(ctx, docID, datasetID, keys, tenantID)
}

func (e *lazyElasticsearchEngine) DropMetadataStore(ctx context.Context, tenantID string) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	return impl.DropMetadataStore(ctx, tenantID)
}

func (e *lazyElasticsearchEngine) MetadataStoreExists(ctx context.Context, tenantID string) (bool, error) {
	impl, err := e.get(ctx)
	if err != nil {
		return false, err
	}
	return impl.MetadataStoreExists(ctx, tenantID)
}

func (e *lazyElasticsearchEngine) SearchMetadata(ctx context.Context, req *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	impl, err := e.get(ctx)
	if err != nil {
		return nil, err
	}
	return impl.SearchMetadata(ctx, req)
}

func (e *lazyElasticsearchEngine) IndexDocument(ctx context.Context, indexName, docID string, doc interface{}) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	return impl.IndexDocument(ctx, indexName, docID, doc)
}

func (e *lazyElasticsearchEngine) DeleteDocument(ctx context.Context, indexName, docID string) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	return impl.DeleteDocument(ctx, indexName, docID)
}

func (e *lazyElasticsearchEngine) BulkIndex(ctx context.Context, indexName string, docs []interface{}) (interface{}, error) {
	impl, err := e.get(ctx)
	if err != nil {
		return nil, err
	}
	return impl.BulkIndex(ctx, indexName, docs)
}

func (e *lazyElasticsearchEngine) GetFields(chunks []map[string]interface{}, fields []string) map[string]map[string]interface{} {
	impl, err := e.get(context.Background())
	if err != nil {
		return nil
	}
	return impl.GetFields(chunks, fields)
}

func (e *lazyElasticsearchEngine) GetAggregation(chunks []map[string]interface{}, fieldName string) []map[string]interface{} {
	impl, err := e.get(context.Background())
	if err != nil {
		return nil
	}
	return impl.GetAggregation(chunks, fieldName)
}

func (e *lazyElasticsearchEngine) GetHighlight(chunks []map[string]interface{}, keywords []string, fieldName string) map[string]string {
	impl, err := e.get(context.Background())
	if err != nil {
		return nil
	}
	return impl.GetHighlight(chunks, keywords, fieldName)
}

func (e *lazyElasticsearchEngine) RunSQL(ctx context.Context, sqlText string, format string) ([]map[string]interface{}, error) {
	impl, err := e.get(ctx)
	if err != nil {
		return nil, err
	}
	return impl.RunSQL(ctx, sqlText, format)
}

func (e *lazyElasticsearchEngine) GetChunkIDs(chunks []map[string]interface{}) []string {
	impl, err := e.get(context.Background())
	if err != nil {
		return nil
	}
	return impl.GetChunkIDs(chunks)
}

func (e *lazyElasticsearchEngine) KNNScores(ctx context.Context, chunks []map[string]interface{}, queryVector []float64, topK int) (map[string]interface{}, error) {
	impl, err := e.get(ctx)
	if err != nil {
		return nil, err
	}
	return impl.KNNScores(ctx, chunks, queryVector, topK)
}

func (e *lazyElasticsearchEngine) GetScores(searchResult map[string]interface{}) map[string]float64 {
	impl, err := e.get(context.Background())
	if err != nil {
		return nil
	}
	return impl.GetScores(searchResult)
}

func (e *lazyElasticsearchEngine) Ping(ctx context.Context) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	return impl.Ping(ctx)
}

func (e *lazyElasticsearchEngine) Close() error {
	e.mu.Lock()
	impl := e.impl
	e.mu.Unlock()
	if impl == nil {
		return nil
	}
	return impl.Close()
}

func (e *lazyElasticsearchEngine) GetType() string {
	return string(EngineElasticsearch)
}

func (e *lazyElasticsearchEngine) SupportsPageRank() bool {
	impl, err := e.get(context.Background())
	if err != nil {
		return false
	}
	return impl.SupportsPageRank()
}

func (e *lazyElasticsearchEngine) FilterDocIdsByMetaPushdown(ctx context.Context, sqlDB *gorm.DB, kbIDs []string, conditions []map[string]interface{}, logic string) []string {
	impl, err := e.get(ctx)
	if err != nil {
		return nil
	}
	return impl.FilterDocIdsByMetaPushdown(ctx, sqlDB, kbIDs, conditions, logic)
}

func (e *lazyElasticsearchEngine) SearchByRegexp(ctx context.Context, req *types.RegexpSearchRequest) (*types.SearchResult, error) {
	impl, err := e.get(ctx)
	if err != nil {
		return nil, err
	}
	searcher, ok := impl.(regexpSearcher)
	if !ok {
		return nil, fmt.Errorf("document engine does not support regexp search")
	}
	return searcher.SearchByRegexp(ctx, req)
}

func (e *lazyElasticsearchEngine) Walk(ctx context.Context, req *types.SearchRequest, visit func(page []map[string]interface{}) error) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	if walker, ok := impl.(types.RowWalker); ok {
		return walker.Walk(ctx, req, visit)
	}
	return WalkRows(ctx, impl, req, visit)
}

func (e *lazyElasticsearchEngine) WalkMetadata(ctx context.Context, tenantID string, kbIDs []string, visit func(rows []map[string]interface{}) error) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	if walker, ok := impl.(types.MetadataRowWalker); ok {
		return walker.WalkMetadata(ctx, tenantID, kbIDs, visit)
	}
	return walkMetadataBySearch(ctx, impl, tenantID, kbIDs, visit)
}

func (e *lazyElasticsearchEngine) AdjustChunkPagerank(ctx context.Context, indexName, chunkID, kbID string, delta, minWeight, maxWeight float64) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	adjuster, ok := impl.(chunkPagerankAdjuster)
	if !ok {
		return fmt.Errorf("document engine does not support pagerank adjust")
	}
	return adjuster.AdjustChunkPagerank(ctx, indexName, chunkID, kbID, delta, minWeight, maxWeight)
}

func (e *lazyElasticsearchEngine) InsertChunksNoRefresh(ctx context.Context, chunks []map[string]interface{}, baseName string, datasetID string, language string) ([]string, error) {
	return e.insertChunks(ctx, chunks, baseName, datasetID, language, false)
}

func (e *lazyElasticsearchEngine) DeleteChunksNoRefresh(ctx context.Context, condition map[string]interface{}, baseName string, datasetID string) (int64, error) {
	return e.deleteChunks(ctx, condition, baseName, datasetID, false)
}

func (e *lazyElasticsearchEngine) insertChunks(ctx context.Context, chunks []map[string]interface{}, baseName, datasetID, language string, refresh bool) ([]string, error) {
	impl, err := e.get(ctx)
	if err != nil {
		return nil, err
	}
	return insertChunksOnEngine(ctx, impl, chunks, baseName, datasetID, language, refresh)
}

func (e *lazyElasticsearchEngine) deleteChunks(ctx context.Context, condition map[string]interface{}, baseName, datasetID string, refresh bool) (int64, error) {
	impl, err := e.get(ctx)
	if err != nil {
		return 0, err
	}
	return deleteChunksOnEngine(ctx, impl, condition, baseName, datasetID, refresh)
}

func (e *lazyElasticsearchEngine) RefreshChunkIndex(ctx context.Context, index string) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	refresher, ok := impl.(chunkIndexRefresher)
	if !ok {
		return nil
	}
	return refresher.RefreshChunkIndex(ctx, index)
}

func (e *lazyElasticsearchEngine) GroupChunks(ctx context.Context, req types.ChunkGroupRequest, visit types.ChunkGroupVisitor) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	grouper, ok := impl.(ChunkGrouper)
	if !ok {
		return types.ErrChunkGroupingUnsupported
	}
	return grouper.GroupChunks(ctx, req, visit)
}
