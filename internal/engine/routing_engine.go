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
	"sort"
	"strings"
	"sync"

	"ragflow/internal/engine/types"

	"gorm.io/gorm"
)

// DatasetGroupLookup returns the resource group name for a dataset.
// An empty result uses the default document engine.
// A lookup error must fail the operation instead of selecting the default engine.
type DatasetGroupLookup func(ctx context.Context, datasetID string) (string, error)

// RoutingEngine sends dataset-scoped document operations to a named group
// engine, or to the default engine when the dataset has no group.
type RoutingEngine struct {
	primary DocEngine
	groups  map[string]DocEngine
	lookup  DatasetGroupLookup
	pinMu   sync.Mutex
	pins    map[string]datasetPin
}

type datasetPin struct {
	group string
	refs  int
}

// NewRoutingEngine wraps primary with optional named group engines.
func NewRoutingEngine(primary DocEngine, groups map[string]DocEngine, lookup DatasetGroupLookup) *RoutingEngine {
	copied := make(map[string]DocEngine, len(groups))
	for name, impl := range groups {
		copied[name] = impl
	}
	return &RoutingEngine{primary: primary, groups: copied, lookup: lookup, pins: map[string]datasetPin{}}
}

func (r *RoutingEngine) engineForDataset(datasetID string) (DocEngine, error) {
	name, err := r.groupName(context.Background(), datasetID)
	if err != nil {
		return nil, err
	}
	if name == "" {
		return r.primary, nil
	}
	if impl, ok := r.groups[name]; ok && impl != nil {
		return impl, nil
	}
	// Storage-only groups keep the default document engine.
	return r.primary, nil
}

func (r *RoutingEngine) groupName(ctx context.Context, datasetID string) (string, error) {
	datasetID = strings.TrimSpace(datasetID)
	if datasetID == "" {
		return "", nil
	}
	r.pinMu.Lock()
	pin, pinned := r.pins[datasetID]
	r.pinMu.Unlock()
	if pinned {
		return pin.group, nil
	}
	if r.lookup == nil {
		return "", nil
	}
	name, err := r.lookup(ctx, datasetID)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(name), nil
}

// InvalidateDataset is retained for update callers. Lookups are no longer cached.
func (r *RoutingEngine) InvalidateDataset(datasetID string) {
	_ = datasetID
}

func (r *RoutingEngine) PinDataset(datasetID, group string) {
	datasetID = strings.TrimSpace(datasetID)
	r.pinMu.Lock()
	defer r.pinMu.Unlock()
	pin := r.pins[datasetID]
	pin.group = strings.TrimSpace(group)
	pin.refs++
	r.pins[datasetID] = pin
}

func (r *RoutingEngine) UnpinDataset(datasetID string) {
	datasetID = strings.TrimSpace(datasetID)
	r.pinMu.Lock()
	defer r.pinMu.Unlock()
	pin, ok := r.pins[datasetID]
	if !ok {
		return
	}
	pin.refs--
	if pin.refs <= 0 {
		delete(r.pins, datasetID)
		return
	}
	r.pins[datasetID] = pin
}

func (r *RoutingEngine) allEngines() []DocEngine {
	out := make([]DocEngine, 0, 1+len(r.groups))
	out = append(out, r.primary)
	for _, impl := range r.groups {
		out = append(out, impl)
	}
	return out
}

func (r *RoutingEngine) enginesForDatasets(datasetIDs []string) ([]DocEngine, error) {
	if len(datasetIDs) == 0 {
		return r.allEngines(), nil
	}
	seen := map[DocEngine]struct{}{}
	var out []DocEngine
	for _, id := range datasetIDs {
		impl, err := r.engineForDataset(id)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[impl]; ok {
			continue
		}
		seen[impl] = struct{}{}
		out = append(out, impl)
	}
	return out, nil
}

func (r *RoutingEngine) CreateChunkStore(ctx context.Context, baseName, datasetID string, vectorSize int, parserID, language string) error {
	impl, err := r.engineForDataset(datasetID)
	if err != nil {
		return err
	}
	return impl.CreateChunkStore(ctx, baseName, datasetID, vectorSize, parserID, language)
}

func (r *RoutingEngine) InsertChunks(ctx context.Context, chunks []map[string]interface{}, baseName string, datasetID string, language string) ([]string, error) {
	impl, err := r.engineForDataset(datasetID)
	if err != nil {
		return nil, err
	}
	return impl.InsertChunks(ctx, chunks, baseName, datasetID, language)
}

func (r *RoutingEngine) UpdateChunks(ctx context.Context, condition map[string]interface{}, newValue map[string]interface{}, baseName string, datasetID string) error {
	impl, err := r.engineForDataset(datasetID)
	if err != nil {
		return err
	}
	return impl.UpdateChunks(ctx, condition, newValue, baseName, datasetID)
}

func (r *RoutingEngine) DeleteChunks(ctx context.Context, condition map[string]interface{}, baseName string, datasetID string) (int64, error) {
	impl, err := r.engineForDataset(datasetID)
	if err != nil {
		return 0, err
	}
	return impl.DeleteChunks(ctx, condition, baseName, datasetID)
}

func (r *RoutingEngine) Search(ctx context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	engines, err := r.enginesForDatasets(nil)
	if err != nil {
		return nil, err
	}
	if req != nil {
		engines, err = r.enginesForDatasets(req.KbIDs)
		if err != nil {
			return nil, err
		}
	}
	if len(engines) == 1 {
		return engines[0].Search(ctx, req)
	}
	merged := &types.SearchResult{}
	fetch := *req
	if req.Offset > 0 || req.Limit > 0 {
		fetch.Offset = 0
		fetch.Limit = req.Offset + req.Limit
		if fetch.Limit <= 0 {
			fetch.Limit = req.Limit
		}
	}
	for _, impl := range engines {
		part, err := impl.Search(ctx, &fetch)
		if err != nil {
			return nil, err
		}
		if part == nil {
			continue
		}
		merged.Chunks = append(merged.Chunks, part.Chunks...)
		merged.Total += part.Total
	}
	sortSearchChunks(merged.Chunks, req.OrderBy)
	merged.Chunks = sliceChunks(merged.Chunks, req.Offset, req.Limit)
	return merged, nil
}

func (r *RoutingEngine) GetChunk(ctx context.Context, baseName, chunkID string, datasetIDs []string) (interface{}, error) {
	engines, err := r.enginesForDatasets(datasetIDs)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for _, impl := range engines {
		chunk, err := impl.GetChunk(ctx, baseName, chunkID, datasetIDs)
		if err == nil && chunk != nil {
			return chunk, nil
		}
		if err != nil {
			lastErr = err
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, types.ErrDocumentNotFound
}

func (r *RoutingEngine) DropChunkStore(ctx context.Context, baseName, datasetID string) error {
	if strings.TrimSpace(datasetID) == "" {
		var first error
		for _, impl := range r.allEngines() {
			if err := impl.DropChunkStore(ctx, baseName, datasetID); err != nil && first == nil {
				first = err
			}
		}
		return first
	}
	impl, err := r.engineForDataset(datasetID)
	if err != nil {
		return err
	}
	return impl.DropChunkStore(ctx, baseName, datasetID)
}

func (r *RoutingEngine) ChunkStoreExists(ctx context.Context, baseName, datasetID string) (bool, error) {
	impl, err := r.engineForDataset(datasetID)
	if err != nil {
		return false, err
	}
	return impl.ChunkStoreExists(ctx, baseName, datasetID)
}

func (r *RoutingEngine) CreateMetadataStore(ctx context.Context, tenantID string) error {
	var first error
	for _, impl := range r.allEngines() {
		if err := impl.CreateMetadataStore(ctx, tenantID); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (r *RoutingEngine) InsertMetadata(ctx context.Context, metadata []map[string]interface{}, tenantID string) ([]string, error) {
	if len(r.groups) == 0 {
		return r.primary.InsertMetadata(ctx, metadata, tenantID)
	}
	buckets := map[DocEngine][]map[string]interface{}{}
	order := []DocEngine{}
	for _, doc := range metadata {
		kbID, _ := doc["kb_id"].(string)
		impl, err := r.engineForDataset(kbID)
		if err != nil {
			return nil, err
		}
		if _, ok := buckets[impl]; !ok {
			order = append(order, impl)
		}
		buckets[impl] = append(buckets[impl], doc)
	}
	var ids []string
	for _, impl := range order {
		part, err := impl.InsertMetadata(ctx, buckets[impl], tenantID)
		if err != nil {
			return ids, err
		}
		ids = append(ids, part...)
	}
	return ids, nil
}

func (r *RoutingEngine) UpdateMetadata(ctx context.Context, docID string, datasetID string, metaFields map[string]interface{}, tenantID string) error {
	impl, err := r.engineForDataset(datasetID)
	if err != nil {
		return err
	}
	return impl.UpdateMetadata(ctx, docID, datasetID, metaFields, tenantID)
}

func (r *RoutingEngine) DeleteMetadata(ctx context.Context, condition map[string]interface{}, tenantID string) (int64, error) {
	if kbID := kbIDFromCondition(condition); kbID != "" {
		impl, err := r.engineForDataset(kbID)
		if err != nil {
			return 0, err
		}
		return impl.DeleteMetadata(ctx, condition, tenantID)
	}
	var total int64
	for _, impl := range r.allEngines() {
		n, err := impl.DeleteMetadata(ctx, condition, tenantID)
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

func (r *RoutingEngine) DeleteMetadataKeys(ctx context.Context, docID string, datasetID string, keys []string, tenantID string) error {
	impl, err := r.engineForDataset(datasetID)
	if err != nil {
		return err
	}
	return impl.DeleteMetadataKeys(ctx, docID, datasetID, keys, tenantID)
}

func (r *RoutingEngine) DropMetadataStore(ctx context.Context, tenantID string) error {
	var first error
	for _, impl := range r.allEngines() {
		if err := impl.DropMetadataStore(ctx, tenantID); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (r *RoutingEngine) MetadataStoreExists(ctx context.Context, tenantID string) (bool, error) {
	for _, impl := range r.allEngines() {
		ok, err := impl.MetadataStoreExists(ctx, tenantID)
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

func (r *RoutingEngine) SearchMetadata(ctx context.Context, req *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	engines := r.allEngines()
	if len(engines) == 1 {
		return engines[0].SearchMetadata(ctx, req)
	}
	merged := &types.SearchMetadataResult{}
	fetch := *req
	if req.Offset > 0 || req.Limit > 0 {
		fetch.Offset = 0
		fetch.Limit = req.Offset + req.Limit
		if fetch.Limit <= 0 {
			fetch.Limit = req.Limit
		}
	}
	seen := map[string]struct{}{}
	for _, impl := range engines {
		part, err := impl.SearchMetadata(ctx, &fetch)
		if err != nil {
			return nil, err
		}
		if part == nil {
			continue
		}
		merged.Total += part.Total
		for _, record := range part.MetadataRecords {
			id, _ := record["id"].(string)
			if id != "" {
				if _, ok := seen[id]; ok {
					continue
				}
				seen[id] = struct{}{}
			}
			merged.MetadataRecords = append(merged.MetadataRecords, record)
		}
	}
	sortSearchChunks(merged.MetadataRecords, req.OrderBy)
	merged.MetadataRecords = sliceChunks(merged.MetadataRecords, req.Offset, req.Limit)
	return merged, nil
}

func (r *RoutingEngine) IndexDocument(ctx context.Context, indexName, docID string, doc interface{}) error {
	return r.primary.IndexDocument(ctx, indexName, docID, doc)
}

func (r *RoutingEngine) DeleteDocument(ctx context.Context, indexName, docID string) error {
	return r.primary.DeleteDocument(ctx, indexName, docID)
}

func (r *RoutingEngine) BulkIndex(ctx context.Context, indexName string, docs []interface{}) (interface{}, error) {
	return r.primary.BulkIndex(ctx, indexName, docs)
}

func (r *RoutingEngine) GetFields(chunks []map[string]interface{}, fields []string) map[string]map[string]interface{} {
	return r.primary.GetFields(chunks, fields)
}

func (r *RoutingEngine) GetAggregation(chunks []map[string]interface{}, fieldName string) []map[string]interface{} {
	return r.primary.GetAggregation(chunks, fieldName)
}

func (r *RoutingEngine) GetHighlight(chunks []map[string]interface{}, keywords []string, fieldName string) map[string]string {
	return r.primary.GetHighlight(chunks, keywords, fieldName)
}

func (r *RoutingEngine) RunSQL(ctx context.Context, sqlText string, format string) ([]map[string]interface{}, error) {
	return r.primary.RunSQL(ctx, sqlText, format)
}

func (r *RoutingEngine) GetChunkIDs(chunks []map[string]interface{}) []string {
	return r.primary.GetChunkIDs(chunks)
}

func (r *RoutingEngine) KNNScores(ctx context.Context, chunks []map[string]interface{}, queryVector []float64, topK int) (map[string]interface{}, error) {
	return r.primary.KNNScores(ctx, chunks, queryVector, topK)
}

func (r *RoutingEngine) GetScores(searchResult map[string]interface{}) map[string]float64 {
	return r.primary.GetScores(searchResult)
}

func (r *RoutingEngine) Ping(ctx context.Context) error {
	return r.primary.Ping(ctx)
}

func (r *RoutingEngine) Close() error {
	var first error
	for _, impl := range r.allEngines() {
		if err := impl.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (r *RoutingEngine) GetType() string {
	return r.primary.GetType()
}

func (r *RoutingEngine) SupportsPageRank() bool {
	return r.primary.SupportsPageRank()
}

func (r *RoutingEngine) FilterDocIdsByMetaPushdown(ctx context.Context, sqlDB *gorm.DB, kbIDs []string, conditions []map[string]interface{}, logic string) []string {
	engines, err := r.enginesForDatasets(kbIDs)
	if err != nil {
		return nil
	}
	if len(engines) == 1 {
		ids := kbIDs
		if len(kbIDs) > 0 {
			filtered, filterErr := filterKbIDsForEngine(r, engines[0], kbIDs)
			if filterErr != nil {
				return nil
			}
			if len(filtered) == 0 {
				return []string{}
			}
			ids = filtered
		}
		return engines[0].FilterDocIdsByMetaPushdown(ctx, sqlDB, ids, conditions, logic)
	}
	var out []string
	seen := map[string]struct{}{}
	for _, impl := range engines {
		filtered, filterErr := filterKbIDsForEngine(r, impl, kbIDs)
		if filterErr != nil {
			return nil
		}
		if len(kbIDs) > 0 && len(filtered) == 0 {
			continue
		}
		part := impl.FilterDocIdsByMetaPushdown(ctx, sqlDB, filtered, conditions, logic)
		if part == nil {
			return nil
		}
		for _, id := range part {
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out
}

func filterKbIDsForEngine(r *RoutingEngine, impl DocEngine, kbIDs []string) ([]string, error) {
	if len(kbIDs) == 0 {
		return kbIDs, nil
	}
	var out []string
	for _, id := range kbIDs {
		resolved, err := r.engineForDataset(id)
		if err != nil {
			return nil, err
		}
		if resolved == impl {
			out = append(out, id)
		}
	}
	return out, nil
}

func kbIDFromCondition(condition map[string]interface{}) string {
	if condition == nil {
		return ""
	}
	switch value := condition["kb_id"].(type) {
	case string:
		return strings.TrimSpace(value)
	default:
		return ""
	}
}

func sortChunksByScore(chunks []map[string]interface{}) {
	sort.SliceStable(chunks, func(i, j int) bool {
		return chunkScore(chunks[i]) > chunkScore(chunks[j])
	})
}

func sortSearchChunks(chunks []map[string]interface{}, order *types.OrderByExpr) {
	if order == nil || len(order.Fields) == 0 {
		sortChunksByScore(chunks)
		return
	}
	sort.SliceStable(chunks, func(i, j int) bool {
		for _, field := range order.Fields {
			cmp := compareChunkField(chunks[i][field.Field], chunks[j][field.Field])
			if cmp == 0 {
				continue
			}
			if field.Type == types.SortDesc {
				return cmp > 0
			}
			return cmp < 0
		}
		return false
	})
}

func compareChunkField(left, right interface{}) int {
	switch l := left.(type) {
	case float64:
		r, _ := right.(float64)
		switch {
		case l < r:
			return -1
		case l > r:
			return 1
		default:
			return 0
		}
	case string:
		r, _ := right.(string)
		return strings.Compare(l, r)
	default:
		return strings.Compare(fmt.Sprint(left), fmt.Sprint(right))
	}
}

func chunkScore(chunk map[string]interface{}) float64 {
	if chunk == nil {
		return 0
	}
	switch value := chunk["_score"].(type) {
	case float64:
		return value
	case float32:
		return float64(value)
	case int:
		return float64(value)
	default:
		return 0
	}
}

func sliceChunks(chunks []map[string]interface{}, offset, limit int) []map[string]interface{} {
	if offset < 0 {
		offset = 0
	}
	if offset >= len(chunks) {
		return []map[string]interface{}{}
	}
	chunks = chunks[offset:]
	if limit > 0 && limit < len(chunks) {
		return chunks[:limit]
	}
	return chunks
}

var (
	routingEngineMu sync.Mutex
	routingEngine   *RoutingEngine
)

func setRoutingEngine(engine *RoutingEngine) {
	routingEngineMu.Lock()
	defer routingEngineMu.Unlock()
	routingEngine = engine
}

// InvalidateDatasetResourceGroup is kept for update callers. Lookups are no
// longer cached, so the next operation reads the current group.
func InvalidateDatasetResourceGroup(datasetID string) {
	_ = datasetID
}

// PinDatasetResourceGroup pins cleanup to the group captured before delete.
func PinDatasetResourceGroup(datasetID, group string) {
	routingEngineMu.Lock()
	engine := routingEngine
	routingEngineMu.Unlock()
	if engine != nil {
		engine.PinDataset(datasetID, group)
	}
}

// UnpinDatasetResourceGroup releases a cleanup pin.
func UnpinDatasetResourceGroup(datasetID string) {
	routingEngineMu.Lock()
	engine := routingEngine
	routingEngineMu.Unlock()
	if engine != nil {
		engine.UnpinDataset(datasetID)
	}
}
