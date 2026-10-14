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

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"

	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
)

// KBDocIDsMap maps a KB ID to its document IDs.
// Example: {"kb1": ["doc1", "doc2"], "kb2": ["doc3"]}
type KBDocIDsMap map[string][]string

// DocMetaMap maps a document ID to its metadata fields.
// Example: {"doc1": {"author": "Zhang San", "date": "2024-01-01"}}
type DocMetaMap map[string]map[string]interface{}

// MetadataService provides common metadata operations
type MetadataService struct {
	kbDAO     *dao.KnowledgebaseDAO
	docEngine engine.DocEngine
}

// NewMetadataService creates a new metadata service
func NewMetadataService() *MetadataService {
	return &MetadataService{
		kbDAO:     dao.NewKnowledgebaseDAO(),
		docEngine: engine.Get(),
	}
}

// NewMetadataServiceForTest creates a MetadataService with injected dependencies
// for tests that need to control the DAO and engine.
func NewMetadataServiceForTest(kbDAO *dao.KnowledgebaseDAO, docEngine engine.DocEngine) *MetadataService {
	return &MetadataService{
		kbDAO:     kbDAO,
		docEngine: docEngine,
	}
}

// Available reports whether the metadata store is wired. A service built without an
// engine cannot read or write metadata, so a caller that only wants to know whether
// a write changed something can skip the store instead of dereferencing a nil
// engine.
func (s *MetadataService) Available() bool {
	return s != nil && s.docEngine != nil
}

// BuildMetadataIndexName constructs the metadata index name for a tenant
func BuildMetadataIndexName(tenantID string) string {
	return fmt.Sprintf("ragflow_doc_meta_%s", tenantID)
}

// EnsureMetadataStore creates the metadata index/table for a tenant if it
// does not already exist. This is the create-on-first-write logic that
// belongs in the service layer; the engine layer should assume the store
// already exists when performing insert/update operations.
func (s *MetadataService) EnsureMetadataStore(ctx context.Context, tenantID string) error {
	if s.docEngine == nil {
		return fmt.Errorf("doc engine is not initialized")
	}
	exists, err := s.docEngine.MetadataStoreExists(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("failed to check metadata store existence: %w", err)
	}
	if exists {
		return nil
	}
	if err := s.docEngine.CreateMetadataStore(ctx, tenantID); err != nil {
		return fmt.Errorf("failed to create metadata store: %w", err)
	}
	return nil
}

// GetTenantIDByKBID retrieves tenant ID from knowledge base ID
func (s *MetadataService) GetTenantIDByKBID(ctx context.Context, kbID string) (string, error) {
	return dao.GetTenantIDByKBID(ctx, dao.DB, kbID)
}

// SearchMetadataResponse holds the result of a metadata search
type SearchMetadataResponse struct {
	MetadataRecords []map[string]interface{}
}

// SearchMetadata searches the metadata index with the given parameters
func (s *MetadataService) SearchMetadata(ctx context.Context, kbID, tenantID string, docIDs []string, size int) (*SearchMetadataResponse, error) {
	searchReq := &types.SearchMetadataRequest{
		TenantID: tenantID,
		Offset:   0,
		Limit:    size,
		Filter: map[string]interface{}{
			"kb_id": kbID,
		},
	}
	if len(docIDs) > 0 {
		searchReq.Filter["id"] = docIDs
	}

	searchResult, err := s.docEngine.SearchMetadata(ctx, searchReq)
	if err != nil {
		return nil, fmt.Errorf("search failed: %w", err)
	}

	return &SearchMetadataResponse{
		MetadataRecords: searchResult.MetadataRecords,
	}, nil
}

// SearchMetadataByKBs searches each tenant's metadata store, with size as the
// per-tenant limit and the KB filter scoped to that tenant.
func (s *MetadataService) SearchMetadataByKBs(ctx context.Context, kbIDs []string, size int) (*SearchMetadataResponse, error) {
	if len(kbIDs) == 0 {
		return &SearchMetadataResponse{MetadataRecords: []map[string]interface{}{}}, nil
	}

	groups, err := dao.GroupKBIDsByTenant(ctx, dao.DB, kbIDs)
	if err != nil {
		return nil, err
	}

	response := &SearchMetadataResponse{MetadataRecords: make([]map[string]interface{}, 0)}
	for _, group := range groups {
		searchReq := &types.SearchMetadataRequest{
			TenantID: group.TenantID,
			Limit:    size,
			Filter: map[string]interface{}{
				"kb_id": group.KBIDs,
			},
		}
		searchResult, err := s.docEngine.SearchMetadata(ctx, searchReq)
		if err != nil {
			return nil, fmt.Errorf("metadata search for tenant %s failed: %w", group.TenantID, err)
		}
		response.MetadataRecords = append(response.MetadataRecords, searchResult.MetadataRecords...)
	}
	return response, nil
}

// MetadataForDocIDs returns doc_id → its metadata fields, reading ONLY the given documents
// (the doc-scoped query runtime.MetadataResolver.MetadataForDocIDs needs).
//
// Best effort: a dataset whose tenant lookup or index read fails contributes nothing and
// the failure is returned, but the documents another dataset answered for are still
// returned. The caller has already resolved the document ids, so a missing context block
// must not turn a successful selection into an error.
func (s *MetadataService) MetadataForDocIDs(ctx context.Context, kbIDs, docIDs []string) (map[string]map[string]any, error) {
	if s == nil || s.docEngine == nil || len(kbIDs) == 0 || len(docIDs) == 0 {
		return nil, nil
	}
	out := make(map[string]map[string]any, len(docIDs))
	var firstErr error
	for _, kbID := range kbIDs {
		tenantID, err := s.GetTenantIDByKBID(ctx, kbID)
		if err != nil || tenantID == "" {
			if err != nil && firstErr == nil {
				firstErr = err
			}
			continue
		}
		res, err := s.SearchMetadata(ctx, kbID, tenantID, docIDs, len(docIDs))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for docID, meta := range ConvertSearchResultToDocMeta(res.MetadataRecords) {
			if _, exists := out[docID]; !exists {
				out[docID] = meta
			}
		}
	}
	return out, firstErr
}

// DeclaredMetadataFields implements runtime.DeclaredMetadataResolver: it reads the metadata
// fields each dataset DECLARES in its parser_config — the {key, type, description, enum}
// definitions the metadata config API writes for extraction.
//
// One row read per dataset and no index scan, so it is cheap enough to run per
// metadata_search call. An unknown dataset is skipped rather than failing the read, and a
// dataset that declares nothing contributes nothing: the caller always has the metadata
// index as its other half.
func (s *MetadataService) DeclaredMetadataFields(ctx context.Context, kbIDs []string) ([]common.MetadataFieldDef, error) {
	if len(kbIDs) == 0 {
		return nil, nil
	}
	var out []common.MetadataFieldDef
	for _, kbID := range kbIDs {
		kb, err := s.kbDAO.GetByID(ctx, dao.DB, kbID)
		if err != nil || kb == nil {
			continue
		}
		out = append(out, common.DeclaredMetadataFieldsFromParserConfig(kb.ParserConfig)...)
	}
	return out, nil
}

// GetFlattedMetaByKBs returns flattened metadata in the format:
// {field_name: {value: [doc_ids]}}
func (s *MetadataService) GetFlattedMetaByKBs(ctx context.Context, kbIDs []string) (common.MetaData, error) {
	if len(kbIDs) == 0 {
		return make(common.MetaData), nil
	}

	limit := 10000
	if engine.Type(s.docEngine) == engine.EngineOpenGauss {
		// Read each tenant's complete result in one repeatable-read snapshot.
		limit = math.MaxInt
	}
	result, err := s.SearchMetadataByKBs(ctx, kbIDs, limit)
	if err != nil {
		return nil, err
	}

	flattedMeta := make(common.MetaData)

	for _, chunk := range result.MetadataRecords {
		// Extract doc_id from chunk
		docID := ""
		if id, ok := chunk["id"].(string); ok {
			docID = id
		} else if id, ok := chunk["doc_id"].(string); ok {
			docID = id
		}

		if docID == "" {
			continue
		}

		// Extract metadata fields
		metaFields, err := ExtractMetaFields(chunk)
		if err != nil || len(metaFields) == 0 {
			continue
		}

		// Flatten each field
		for fieldName, fieldValue := range metaFields {
			if fieldValue == nil {
				continue
			}

			// Initialize field map if not exists
			if _, exists := flattedMeta[fieldName]; !exists {
				flattedMeta[fieldName] = make(common.MetaValueDocs)
			}

			valueMap := flattedMeta[fieldName]

			// A list contributes its elements.
			items := []interface{}{fieldValue}
			if list, ok := fieldValue.([]interface{}); ok {
				items = list
			}
			for _, item := range items {
				value, ok := flattedMetaValue(item)
				if !ok {
					continue
				}
				if _, exists := valueMap[value]; !exists {
					valueMap[value] = []string{docID}
				} else {
					valueMap[value] = appendDocID(valueMap[value], docID)
				}
			}
		}
	}

	return flattedMeta, nil
}

// flattedMetaValue renders one stored metadata value -- a scalar, or an element
// of a list -- as the string GetFlattedMetaByKBs keys it by and metadata
// filters compare against: a non-empty string as itself, a number the way
// Python's str() writes it. Anything else (an empty string, a boolean, a
// nested object or list) is not a filterable value.
func flattedMetaValue(value interface{}) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, v != ""
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	case int:
		return strconv.Itoa(v), true
	}
	return "", false
}

// metaValueSpaceProvider is implemented by doc engines that can aggregate the
// metadata value space instead of scanning documents. Only the Elasticsearch
// backend has one; values come back typed the way encoding/json decodes them.
type metaValueSpaceProvider interface {
	MetaValueSpace(ctx context.Context, tenantID string, kbIDs []string) (map[string][]interface{}, error)
}

// metaFacetProvider is implemented by doc engines that can count the file
// list's metadata facet with an aggregation instead of reading every
// document's metadata. Only the Elasticsearch backend has one.
type metaFacetProvider interface {
	MetaFacets(ctx context.Context, tenantID, kbID string, docIDs []string) ([]types.MetaValueCount, int64, error)
}

// GetMetadataFacets counts, among docIDs, how many documents hold each
// metadata value, and how many hold any metadata value at all.
//
// ok=false means the doc store cannot give an exact answer -- the backend has
// no aggregation path, or the aggregation came back partial
// (types.ErrMetaValueSpaceIncomplete) -- and the caller counts the documents
// itself. Any other failure is returned: a doc store that cannot be reached
// would fail the scan too.
func (s *MetadataService) GetMetadataFacets(ctx context.Context, kbID string, docIDs []string) ([]types.MetaValueCount, int64, bool, error) {
	provider, ok := s.docEngine.(metaFacetProvider)
	if !ok {
		return nil, 0, false, nil
	}
	tenantID, err := s.GetTenantIDByKBID(ctx, kbID)
	if err != nil {
		return nil, 0, false, err
	}
	facets, carrying, err := provider.MetaFacets(ctx, tenantID, kbID, docIDs)
	if errors.Is(err, types.ErrMetaValueSpaceIncomplete) {
		common.Warn("metadata facets came back incomplete; counting the documents instead", zap.String("kb_id", kbID), zap.Error(err))
		return nil, 0, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	return facets, carrying, true, nil
}

// GetMetaValueSpaceByKBs returns the distinct metadata values per key across
// kbIDs -- what GenMetaFilter shows the model.
//
// GetFlattedMetaByKBs reads the doc-meta index with a fixed size cap, so past
// the doc store's result window it covers an arbitrary prefix of the dataset
// and the model is asked to pick a value that may not be in it. An
// aggregation sees every document regardless of the window, and its cost
// scales with the metadata's cardinality rather than the document count. Its
// values go through flattedMetaValue like the scan's, so a value the model
// picks is the string the metadata filters compare against.
//
// Each tenant has its own doc-meta index, so the datasets are aggregated per
// tenant and the value spaces merged.
//
// Returns types.ErrMetaValueSpaceIncomplete when the doc store answers with
// partial results. That is deliberately not softened into the flattened scan:
// the scan is result-window limited, so substituting it would answer an
// incomplete read with a differently incomplete one.
//
// Backends without an aggregation path fall back to flattening
// GetFlattedMetaByKBs, so behaviour there is unchanged.
func (s *MetadataService) GetMetaValueSpaceByKBs(ctx context.Context, kbIDs []string) (common.MetaValueSpace, error) {
	if len(kbIDs) == 0 {
		return common.MetaValueSpace{}, nil
	}

	provider, ok := s.docEngine.(metaValueSpaceProvider)
	if !ok {
		metas, err := s.GetFlattedMetaByKBs(ctx, kbIDs)
		if err != nil {
			return nil, err
		}
		return metas.ValueSpace(), nil
	}

	groups, err := dao.GroupKBIDsByTenant(ctx, dao.DB, kbIDs)
	if err != nil {
		return nil, err
	}
	merged := make(map[string]map[string]struct{})
	for _, group := range groups {
		space, err := provider.MetaValueSpace(ctx, group.TenantID, group.KBIDs)
		if err != nil {
			return nil, err
		}
		for key, values := range space {
			for _, raw := range values {
				value, ok := flattedMetaValue(raw)
				if !ok {
					continue
				}
				if merged[key] == nil {
					merged[key] = make(map[string]struct{})
				}
				merged[key][value] = struct{}{}
			}
		}
	}
	result := make(common.MetaValueSpace, len(merged))
	for key, values := range merged {
		list := make([]string, 0, len(values))
		for value := range values {
			list = append(list, value)
		}
		sort.Strings(list)
		result[key] = list
	}
	return result, nil
}

// FilterDocIDsByMetaPushdown runs ONLY the metadata-index push-down, which is the first
// half of the agentic metadata_search pipeline (the caller falls back to
// GetFlattedMetaByKBs + ApplyMetaFilter when the push-down is not viable).
//
// ok=false means the push-down is not viable or errored; ok=true with an empty slice is
// the definitive "no document matches". That split is the engine's own contract
// (engine.DocEngine.FilterDocIdsByMetaPushdown returns nil for "not viable"), surfaced
// here so the caller does not have to reach into the engine itself.
func (s *MetadataService) FilterDocIDsByMetaPushdown(ctx context.Context, kbIDs []string, filters []map[string]any, logic string) ([]string, bool) {
	if s == nil || s.docEngine == nil || len(kbIDs) == 0 || len(filters) == 0 {
		return nil, false
	}
	docIDs := s.docEngine.FilterDocIdsByMetaPushdown(ctx, dao.DB, kbIDs, filters, logic)
	if docIDs == nil {
		return nil, false
	}
	return docIDs, true
}

// CollectDocIDsByKB collects unique (kb_id, doc_id) pairs from chunks.
func CollectDocIDsByKB(chunks []map[string]interface{}) KBDocIDsMap {
	seen := make(map[string]struct{})
	result := make(KBDocIDsMap)
	for _, chunk := range chunks {
		kbID := extractKBID(chunk)
		docID := extractDocID(chunk)
		if kbID == "" || docID == "" {
			continue
		}
		key := kbID + ":" + docID
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result[kbID] = append(result[kbID], docID)
	}
	return result
}

// ConvertSearchResultToDocMeta converts SearchMetadataResult chunks into a DocMetaMap.
// Pure function, no dependencies.
func ConvertSearchResultToDocMeta(chunks []map[string]interface{}) DocMetaMap {
	metaByDoc := make(DocMetaMap)
	for _, metaChunk := range chunks {
		docID := extractDocID(metaChunk)
		if docID == "" {
			continue
		}
		metaFields, err := ExtractMetaFields(metaChunk)
		if err != nil || len(metaFields) == 0 {
			continue
		}
		metaByDoc[docID] = metaFields
	}
	return metaByDoc
}

// FetchDocMetaByKB fetches document metadata for every KB while keeping each
// engine request within the result window. The per-KB document lists are
// combined into bounded batches keyed by all KB IDs and a slice of document
// IDs; the store is queried once per window instead of once per KB. A failed
// batch contributes nothing but does not discard metadata from other batches,
// matching the old per-KB best-effort behavior.
func (s *MetadataService) FetchDocMetaByKB(ctx context.Context, docIDsByKB KBDocIDsMap, tenantID string) DocMetaMap {
	metaByDoc := make(DocMetaMap)
	kbIDs := make([]string, 0, len(docIDsByKB))
	docIDs := make([]string, 0)
	for kbID, ids := range docIDsByKB {
		if len(ids) == 0 {
			continue
		}
		kbIDs = append(kbIDs, kbID)
		docIDs = append(docIDs, ids...)
	}
	if len(kbIDs) == 0 || s.docEngine == nil {
		return metaByDoc
	}

	for start := 0; start < len(docIDs); start += common.MAX_RESULT_WINDOW {
		end := min(start+common.MAX_RESULT_WINDOW, len(docIDs))
		searchReq := &types.SearchMetadataRequest{
			TenantID: tenantID,
			Limit:    end - start,
			Filter: map[string]interface{}{
				"kb_id": kbIDs,
				"id":    docIDs[start:end],
			},
		}
		searchResult, err := s.docEngine.SearchMetadata(ctx, searchReq)
		if err != nil {
			continue
		}
		for docID, meta := range ConvertSearchResultToDocMeta(searchResult.MetadataRecords) {
			metaByDoc[docID] = meta
		}
	}
	return metaByDoc
}

// AttachDocMetaToChunks attaches document metadata to matching chunks in-place.
func AttachDocMetaToChunks(chunks []map[string]interface{}, metaByDoc DocMetaMap, metadataFields []string) {
	filter := make(map[string]struct{}, len(metadataFields))
	for _, f := range metadataFields {
		filter[f] = struct{}{}
	}
	for _, chunk := range chunks {
		docID := extractDocID(chunk)
		if docID == "" {
			continue
		}
		meta, ok := metaByDoc[docID]
		if !ok {
			continue
		}
		if len(filter) > 0 {
			filtered := make(map[string]interface{}, len(filter))
			for k, v := range meta {
				if _, ok := filter[k]; ok {
					filtered[k] = v
				}
			}
			if len(filtered) > 0 {
				chunk["document_metadata"] = filtered
			}
		} else {
			chunk["document_metadata"] = meta
		}
	}
}

// EnrichChunksWithDocMetadata attaches document metadata to each chunk in-place.
// Combines CollectDocIDsByKB, FetchDocMetaByKB, and AttachDocMetaToChunks.
func (s *MetadataService) EnrichChunksWithDocMetadata(ctx context.Context, chunks []map[string]interface{}, tenantID string, metadataFields []string) {
	if len(chunks) == 0 || s.docEngine == nil {
		return
	}
	docIDsByKB := CollectDocIDsByKB(chunks)
	if len(docIDsByKB) == 0 {
		return
	}
	metaByDoc := s.FetchDocMetaByKB(ctx, docIDsByKB, tenantID)
	if len(metaByDoc) == 0 {
		return
	}
	AttachDocMetaToChunks(chunks, metaByDoc, metadataFields)
}

// extractKBID extracts the KB ID from a chunk, checking common field names.
func extractKBID(chunk map[string]interface{}) string {
	if id, ok := chunk["kb_id"].(string); ok && id != "" {
		return id
	}
	if id, ok := chunk["dataset_id"].(string); ok && id != "" {
		return id
	}
	return ""
}

// extractDocID extracts the document ID from a chunk, checking both id and doc_id.
func extractDocID(chunk map[string]interface{}) string {
	if id, ok := chunk["id"].(string); ok {
		return id
	}
	if id, ok := chunk["doc_id"].(string); ok {
		return id
	}
	return ""
}

// ExtractDocumentID extracts the document ID from a chunk
func ExtractDocumentID(chunk map[string]interface{}) (string, bool) {
	docID, ok := chunk["id"].(string)
	return docID, ok
}

// ExtractMetaFields extracts meta_fields from a chunk, handling different types
func ExtractMetaFields(chunk map[string]interface{}) (map[string]interface{}, error) {
	metaFieldsVal := chunk["meta_fields"]
	if metaFieldsVal == nil {
		return make(map[string]interface{}), nil
	}

	var metaFields map[string]interface{}
	switch v := metaFieldsVal.(type) {
	case map[string]interface{}:
		metaFields = v
	case string:
		if err := json.Unmarshal([]byte(v), &metaFields); err != nil {
			return make(map[string]interface{}), nil
		}
	case []byte:
		allResults := ParseAllLengthPrefixedJSON(v)
		if len(allResults) > 0 {
			// Merge all JSON objects - when same key appears with different values, collect all
			metaFields = make(map[string]interface{})
			for _, result := range allResults {
				for k, val := range result {
					if existing, exists := metaFields[k]; exists {
						// Key already exists - merge values
						metaFields[k] = MergeFieldValues(existing, val)
					} else {
						metaFields[k] = val
					}
				}
			}
		} else if err := json.Unmarshal(v, &metaFields); err != nil {
			return make(map[string]interface{}), nil
		}
	default:
		return make(map[string]interface{}), nil
	}

	return metaFields, nil
}

// MergeFieldValues merges two field values when the same key appears multiple times
// If both are arrays, append all elements. If one is array and other is string, append string to array.
// Returns []interface{} with all merged values (flattened).
func MergeFieldValues(existing, new interface{}) []interface{} {
	result := []interface{}{}

	var addValue func(v interface{})
	addValue = func(v interface{}) {
		if v == nil {
			return
		}
		switch val := v.(type) {
		case string:
			if val != "" {
				result = append(result, val)
			}
		case float64, float32, int, int8, int16, int32, int64, bool:
			result = append(result, val)
		case []interface{}:
			for _, item := range val {
				addValue(item)
			}
		case []string:
			for _, item := range val {
				addValue(item)
			}
		}
	}

	addValue(existing)
	addValue(new)

	return result
}

// appendDocID appends a docID to an existing value that may be []string or []interface{}
func appendDocID(existing interface{}, docID string) []string {
	result := []string{docID}
	if existing == nil {
		return result
	}
	switch v := existing.(type) {
	case []string:
		return append(v, docID)
	case []interface{}:
		for _, item := range v {
			if s, ok := item.(string); ok {
				result = append(result, s)
			}
		}
		return result
	case string:
		return append(result, v)
	}
	return result
}

// ParseLengthPrefixedJSON parses Infinity's length-prefixed JSON
// Format: [4-byte length (little-endian)][JSON][4-byte length][JSON]...
// Returns the FIRST valid JSON object found
func ParseLengthPrefixedJSON(data []byte) map[string]interface{} {
	if len(data) < 4 {
		return nil
	}

	// Try to find the first valid JSON object by skipping length prefixes
	offset := 0
	for offset < len(data) {
		// Skip non-'{' bytes
		for offset < len(data) && data[offset] != '{' {
			offset++
		}
		if offset >= len(data) {
			break
		}

		// Try to parse JSON from current position
		var result map[string]interface{}
		err := json.Unmarshal(data[offset:], &result)
		if err == nil {
			return result
		}

		// Move forward to try next position
		offset++
	}
	return nil
}

// ParseAllLengthPrefixedJSON parses Infinity's length-prefixed JSON format
// and returns ALL JSON objects found (for cases where multiple rows are concatenated)
// Format: [4-byte length (little-endian)][JSON][4-byte length][JSON]...
func ParseAllLengthPrefixedJSON(data []byte) []map[string]interface{} {
	if len(data) < 4 {
		return nil
	}

	var results []map[string]interface{}
	offset := 0

	// Use length prefix to extract each JSON
	for offset+4 <= len(data) {
		// Read 4-byte length (little-endian)
		length := uint32(data[offset]) | uint32(data[offset+1])<<8 |
			uint32(data[offset+2])<<16 | uint32(data[offset+3])<<24

		// Check if length looks reasonable
		if length == 0 || offset+4+int(length) > len(data) {
			// Length invalid, try to find next '{'
			nextBrace := -1
			for i := offset + 4; i < len(data) && i < offset+104; i++ {
				if data[i] == '{' {
					nextBrace = i
					break
				}
			}
			if nextBrace > offset {
				offset = nextBrace
				continue
			}
			break
		}

		// Extract JSON bytes (skip the 4-byte length prefix)
		jsonStart := offset + 4
		jsonEnd := jsonStart + int(length)
		jsonBytes := data[jsonStart:jsonEnd]

		var result map[string]interface{}
		if err := json.Unmarshal(jsonBytes, &result); err == nil {
			results = append(results, result)
			offset = jsonEnd
			continue
		} else {
			// Try to find next '{'
			nextBrace := -1
			for i := offset + 4; i < len(data) && i < offset+104; i++ {
				if data[i] == '{' {
					nextBrace = i
					break
				}
			}
			if nextBrace > offset {
				offset = nextBrace
				continue
			}
			break
		}
	}
	return results
}
