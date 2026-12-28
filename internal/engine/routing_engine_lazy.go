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

	"ragflow/internal/engine/elasticsearch"
	"ragflow/internal/engine/types"
	"ragflow/internal/server/config"

	"gorm.io/gorm"
)

// lazyElasticsearchEngine delays group-cluster setup until a dataset actually
// uses that group. An unused or temporarily unreachable group must not block
// process startup or the primary health probe.
type lazyElasticsearchEngine struct {
	mu   sync.Mutex
	name string
	cfg  config.ElasticsearchConfig
	impl DocEngine
}

func newLazyElasticsearchEngine(name string, cfg config.ElasticsearchConfig) *lazyElasticsearchEngine {
	return &lazyElasticsearchEngine{name: name, cfg: cfg}
}

func (e *lazyElasticsearchEngine) get(ctx context.Context) (DocEngine, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.impl != nil {
		return e.impl, nil
	}
	impl, err := elasticsearch.NewEngine(ctx, e.cfg)
	if err != nil {
		return nil, fmt.Errorf("resource_groups.%s.elasticsearch: %w", e.name, err)
	}
	e.impl = impl
	return impl, nil
}

func (e *lazyElasticsearchEngine) CreateChunkStore(ctx context.Context, baseName, datasetID string, vectorSize int, parserID, language string) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	return impl.CreateChunkStore(ctx, baseName, datasetID, vectorSize, parserID, language)
}

func (e *lazyElasticsearchEngine) InsertChunks(ctx context.Context, chunks []map[string]interface{}, baseName string, datasetID string, language string) ([]string, error) {
	impl, err := e.get(ctx)
	if err != nil {
		return nil, err
	}
	return impl.InsertChunks(ctx, chunks, baseName, datasetID, language)
}

func (e *lazyElasticsearchEngine) UpdateChunks(ctx context.Context, condition map[string]interface{}, newValue map[string]interface{}, baseName string, datasetID string) error {
	impl, err := e.get(ctx)
	if err != nil {
		return err
	}
	return impl.UpdateChunks(ctx, condition, newValue, baseName, datasetID)
}

func (e *lazyElasticsearchEngine) DeleteChunks(ctx context.Context, condition map[string]interface{}, baseName string, datasetID string) (int64, error) {
	impl, err := e.get(ctx)
	if err != nil {
		return 0, err
	}
	return impl.DeleteChunks(ctx, condition, baseName, datasetID)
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
