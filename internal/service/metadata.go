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
	"fmt"
	"math"
	"strconv"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"

	"go.uber.org/zap"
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
	// metadataFieldDAO reads the recorded field types of hand-added keys, so a
	// field's type does not have to be re-inferred from its values.
	metadataFieldDAO *dao.DatasetMetadataFieldDAO
}

// NewMetadataService creates a new metadata service
func NewMetadataService() *MetadataService {
	return &MetadataService{
		kbDAO:            dao.NewKnowledgebaseDAO(),
		docEngine:        engine.Get(),
		metadataFieldDAO: dao.NewDatasetMetadataFieldDAO(),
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
	// An engine that answers nothing holds nothing: the callers read "no record"
	// as "no values", and a nil result would turn that into a panic on the way to
	// the caller's pre-image.
	if searchResult == nil {
		return &SearchMetadataResponse{}, nil
	}

	return &SearchMetadataResponse{
		MetadataRecords: searchResult.MetadataRecords,
	}, nil
}

// SearchMetadataByKBs searches each tenant's metadata store, with size as the
// per-tenant limit and the KB filter scoped to that tenant.
func (s *MetadataService) SearchMetadataByKBs(ctx context.Context, kbIDs []string, size int) (*SearchMetadataResponse, error) {
	return s.searchMetadataByKBs(ctx, kbIDs, size, nil)
}

func (s *MetadataService) searchMetadataByKBs(ctx context.Context, kbIDs []string, size int, docIDs []string) (*SearchMetadataResponse, error) {
	if len(kbIDs) == 0 {
		return &SearchMetadataResponse{MetadataRecords: []map[string]interface{}{}}, nil
	}
	if docIDs != nil && len(docIDs) == 0 {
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
		if docIDs != nil {
			searchReq.Filter["id"] = docIDs
		}
		searchResult, err := s.docEngine.SearchMetadata(ctx, searchReq)
		if err != nil {
			return nil, fmt.Errorf("metadata search for tenant %s failed: %w", group.TenantID, err)
		}
		// An engine that answers nothing holds nothing: "no record" must not
		// turn into a nil-dereference on the way to the caller.
		if searchResult == nil {
			continue
		}
		response.MetadataRecords = append(response.MetadataRecords, searchResult.MetadataRecords...)
	}
	return response, nil
}

// metadataScanPageSize is the page size of a full metadata scan.
const metadataScanPageSize = 1000

// searchAllMetadataByKBs reads every metadata row of the given datasets: via
// MetadataRowWalker when the engine supports it, a single snapshot on
// OpenGauss, otherwise offset paging.
func (s *MetadataService) searchAllMetadataByKBs(ctx context.Context, kbIDs []string) (*SearchMetadataResponse, error) {
	if len(kbIDs) == 0 {
		return &SearchMetadataResponse{MetadataRecords: []map[string]interface{}{}}, nil
	}
	if s == nil || s.docEngine == nil {
		return &SearchMetadataResponse{MetadataRecords: []map[string]interface{}{}}, nil
	}

	groups, err := dao.GroupKBIDsByTenant(ctx, dao.DB, kbIDs)
	if err != nil {
		return nil, err
	}

	response := &SearchMetadataResponse{MetadataRecords: make([]map[string]interface{}, 0)}
	for _, group := range groups {
		filter := map[string]interface{}{"kb_id": group.KBIDs}
		if walker, ok := s.docEngine.(types.MetadataRowWalker); ok {
			walkErr := walker.WalkMetadata(ctx, group.TenantID, group.KBIDs, func(rows []map[string]interface{}) error {
				response.MetadataRecords = append(response.MetadataRecords, rows...)
				return nil
			})
			if walkErr != nil {
				return nil, fmt.Errorf("metadata scan for tenant %s failed: %w", group.TenantID, walkErr)
			}
			continue
		}
		if engine.Type(s.docEngine) == engine.EngineOpenGauss {
			searchResult, err := s.docEngine.SearchMetadata(ctx, &types.SearchMetadataRequest{
				TenantID: group.TenantID,
				Limit:    math.MaxInt,
				Filter:   filter,
			})
			if err != nil {
				return nil, fmt.Errorf("metadata search for tenant %s failed: %w", group.TenantID, err)
			}
			if searchResult == nil {
				continue
			}
			response.MetadataRecords = append(response.MetadataRecords, searchResult.MetadataRecords...)
			continue
		}
		for offset := 0; ; {
			searchResult, err := s.docEngine.SearchMetadata(ctx, &types.SearchMetadataRequest{
				TenantID: group.TenantID,
				Offset:   offset,
				Limit:    metadataScanPageSize,
				Filter:   filter,
			})
			if err != nil {
				return nil, fmt.Errorf("metadata search for tenant %s failed: %w", group.TenantID, err)
			}
			if searchResult == nil || len(searchResult.MetadataRecords) == 0 {
				break
			}
			response.MetadataRecords = append(response.MetadataRecords, searchResult.MetadataRecords...)
			offset += len(searchResult.MetadataRecords)
			// The backend's exact total is the stop condition that cannot lie:
			// a short page does not prove the set ended (an engine may cap the
			// page), and stopping early would hand back a truncated universe
			// dressed up as complete. Without a total, the short page remains
			// the only signal there is.
			if searchResult.Total > 0 {
				if int64(offset) >= searchResult.Total {
					break
				}
				continue
			}
			if len(searchResult.MetadataRecords) < metadataScanPageSize {
				break
			}
		}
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

// metadataFlatReadLimit bounds GetFlattedMetaByKBs.
const metadataFlatReadLimit = 10000

// GetFlattedMetaByKBs returns flattened metadata ({field: {value: [doc ids]}})
// from a bounded read (at most metadataFlatReadLimit rows, no document
// universe). It is for key/value discovery, not for answering filters; filter
// paths use GetFlattedMetaByKBsWithDocIDs.
func (s *MetadataService) GetFlattedMetaByKBs(ctx context.Context, kbIDs []string) (common.MetaData, error) {
	if len(kbIDs) == 0 || s == nil || s.docEngine == nil {
		return make(common.MetaData), nil
	}
	return s.getFlattedMetaByKBs(ctx, kbIDs, nil)
}

// GetFlattedMetaByKBsForDocuments returns flattened metadata only for the
// supplied document IDs. Callers must resolve those IDs through document
// authorization before calling this method.
func (s *MetadataService) GetFlattedMetaByKBsForDocuments(ctx context.Context, kbIDs, docIDs []string) (common.MetaData, error) {
	if len(docIDs) == 0 {
		return make(common.MetaData), nil
	}
	return s.getFlattedMetaByKBs(ctx, kbIDs, docIDs)
}

func (s *MetadataService) getFlattedMetaByKBs(ctx context.Context, kbIDs, docIDs []string) (common.MetaData, error) {
	if len(kbIDs) == 0 || s == nil || s.docEngine == nil {
		return make(common.MetaData), nil
	}
	if docIDs != nil && len(docIDs) == 0 {
		return make(common.MetaData), nil
	}

	limit := metadataFlatReadLimit
	if engine.Type(s.docEngine) == engine.EngineOpenGauss {
		// Read each tenant's complete result in one repeatable-read snapshot.
		limit = math.MaxInt
	}
	result, err := s.searchMetadataByKBs(ctx, kbIDs, limit, docIDs)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return make(common.MetaData), nil
	}
	meta, _, _ := flattenMetadataRecords(result.MetadataRecords)
	return meta, nil
}

// GetFlattedMetaByKBsWithDocIDs returns the flattened metadata and the complete
// document universe (metadata rows plus documents with no row at all).
func (s *MetadataService) GetFlattedMetaByKBsWithDocIDs(ctx context.Context, kbIDs []string) (common.MetaData, []string, error) {
	return s.GetFlattedMetaForFilter(ctx, kbIDs, true)
}

// GetFlattedMetaForFilter reads the full metadata store and returns the flattened
// metadata plus the document universe. When needDocUniverse is false the
// document-table read is skipped and the universe only names metadata-row docs.
func (s *MetadataService) GetFlattedMetaForFilter(ctx context.Context, kbIDs []string, needDocUniverse bool) (common.MetaData, []string, error) {
	if len(kbIDs) == 0 {
		return make(common.MetaData), []string{}, nil
	}

	result, err := s.searchAllMetadataByKBs(ctx, kbIDs)
	if err != nil {
		return nil, nil, err
	}

	flattedMeta, docIDs, seenDocs := flattenMetadataRecords(result.MetadataRecords)
	if needDocUniverse {
		docIDs = append(docIDs, s.documentUniverse(ctx, kbIDs, seenDocs)...)
	}
	return flattedMeta, docIDs, nil
}

// Loader returns a lazy MetaDataLoader for these datasets.
func (s *MetadataService) Loader(kbIDs []string) MetaDataLoader {
	return func(ctx context.Context) (common.MetaData, []string, error) {
		if s == nil || s.docEngine == nil {
			return nil, nil, nil
		}
		return s.GetFlattedMetaByKBsWithDocIDs(ctx, kbIDs)
	}
}

// flattenMetadataRecords turns store rows into {field: {value: [doc ids]}} and
// collects the documents the rows name in first-seen order (as both a slice
// and a set).
func flattenMetadataRecords(records []map[string]interface{}) (common.MetaData, []string, map[string]struct{}) {
	flattedMeta := make(common.MetaData)
	docIDs := make([]string, 0, len(records))
	seenDocs := make(map[string]struct{}, len(records))

	for _, chunk := range records {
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
		if _, seen := seenDocs[docID]; !seen {
			seenDocs[docID] = struct{}{}
			docIDs = append(docIDs, docID)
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

			// Handle string, number (float64/int), boolean, and a list of them
			switch v := fieldValue.(type) {
			case string:
				// Single string value (including time strings)
				if v != "" {
					if _, exists := valueMap[v]; !exists {
						valueMap[v] = []string{docID}
					} else {
						valueMap[v] = appendDocID(valueMap[v], docID)
					}
				}
			case float64:
				// Numeric value - convert to string
				strVal := strconv.FormatFloat(v, 'f', -1, 64)
				if _, exists := valueMap[strVal]; !exists {
					valueMap[strVal] = []string{docID}
				} else {
					valueMap[strVal] = appendDocID(valueMap[strVal], docID)
				}
			case int:
				// Integer value - convert to string
				strVal := fmt.Sprintf("%d", v)
				if _, exists := valueMap[strVal]; !exists {
					valueMap[strVal] = []string{docID}
				} else {
					valueMap[strVal] = appendDocID(valueMap[strVal], docID)
				}
			case bool:
				// A boolean is a value like any other: both engines index it
				// ("false" is neither "" nor absent), so dropping it here made
				// `empty` report a document that holds `false` as empty.
				strVal := strconv.FormatBool(v)
				if _, exists := valueMap[strVal]; !exists {
					valueMap[strVal] = []string{docID}
				} else {
					valueMap[strVal] = appendDocID(valueMap[strVal], docID)
				}
			case []interface{}:
				// List of values (string, number, or time)
				for _, item := range v {
					switch itemVal := item.(type) {
					case string:
						if itemVal != "" {
							if _, exists := valueMap[itemVal]; !exists {
								valueMap[itemVal] = []string{docID}
							} else {
								valueMap[itemVal] = appendDocID(valueMap[itemVal], docID)
							}
						}
					case float64:
						strVal := strconv.FormatFloat(itemVal, 'f', -1, 64)
						if _, exists := valueMap[strVal]; !exists {
							valueMap[strVal] = []string{docID}
						} else {
							valueMap[strVal] = appendDocID(valueMap[strVal], docID)
						}
					case int:
						strVal := fmt.Sprintf("%d", itemVal)
						if _, exists := valueMap[strVal]; !exists {
							valueMap[strVal] = []string{docID}
						} else {
							valueMap[strVal] = appendDocID(valueMap[strVal], docID)
						}
					case bool:
						strVal := strconv.FormatBool(itemVal)
						if _, exists := valueMap[strVal]; !exists {
							valueMap[strVal] = []string{docID}
						} else {
							valueMap[strVal] = appendDocID(valueMap[strVal], docID)
						}
					}
				}
			}
		}
	}

	return flattedMeta, docIDs, seenDocs
}

// documentUniverse returns the documents of the given datasets that the
// metadata store holds no row for. `empty` is true of every key on such a
// document — it never held a value — but a store-only universe cannot name it,
// so `empty` used to answer with the documents that merely have a row whose
// meta_fields lacks the key.
//
// Best effort: a failed read leaves the universe as the metadata rows alone.
// That direction is safe — a row without the key is still a genuinely empty
// document, so the answer can come up short, never return a document that has
// the value. known is extended in place with the ids added.
func (s *MetadataService) documentUniverse(ctx context.Context, kbIDs []string, known map[string]struct{}) []string {
	if len(kbIDs) == 0 || dao.DB == nil {
		return nil
	}
	rows, err := dao.NewDocumentDAO().GetAllDocIDsByKBIDs(ctx, dao.DB, kbIDs)
	if err != nil {
		common.Warn("metadata universe: document ids could not be read; empty/not empty only see documents that have metadata",
			zap.Strings("kb_ids", kbIDs), zap.Error(err))
		return nil
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		id := row["id"]
		if id == "" {
			continue
		}
		if _, exists := known[id]; exists {
			continue
		}
		known[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// FilterDocIDsByMetaPushdown runs the metadata-index push-down. ok=false means
// not viable or errored; ok=true with an empty slice is a definitive no-match.
// For `empty`, rowlessDocumentIDs adds the documents the index has no row for.
func (s *MetadataService) FilterDocIDsByMetaPushdown(ctx context.Context, kbIDs []string, filters []map[string]any, logic string) ([]string, bool) {
	return s.filterDocIDsByMetaPushdown(ctx, kbIDs, filters, logic, nil)
}

// FilterDocIDsByMetaPushdownWithTypes is FilterDocIDsByMetaPushdown for callers
// that already resolved the datasets' field types (avoids a second query).
func (s *MetadataService) FilterDocIDsByMetaPushdownWithTypes(ctx context.Context, kbIDs []string, filters []map[string]any, logic string, fieldTypes map[string]string) ([]string, bool) {
	return s.filterDocIDsByMetaPushdown(ctx, kbIDs, filters, logic, fieldTypes)
}

// filterDocIDsByMetaPushdown is the shared body; nil fieldTypes means the types
// are read only when metaFiltersNeedFieldTypes requires them.
func (s *MetadataService) filterDocIDsByMetaPushdown(ctx context.Context, kbIDs []string, filters []map[string]any, logic string, fieldTypes map[string]string) ([]string, bool) {
	if s == nil || s.docEngine == nil || len(kbIDs) == 0 || len(filters) == 0 {
		return nil, false
	}
	if fieldTypes == nil && metaFiltersNeedFieldTypes(filters) {
		resolved, err := s.GetMetadataFieldTypeNames(ctx, kbIDs)
		if err != nil {
			return nil, false
		}
		fieldTypes = resolved
	}
	if !canPushDownMetaFiltersWithTypes(filters, fieldTypes) {
		return nil, false
	}
	logic = common.NormalizeMetaLogic(logic) // the engines only know the lower-case spelling
	docIDs := s.docEngine.FilterDocIdsByMetaPushdown(ctx, dao.DB, kbIDs, filters, logic)
	if docIDs == nil {
		return nil, false
	}
	if !metaFilterMatchesRowlessDocs(filters, logic) {
		return docIDs, true
	}
	rowless, ok := s.rowlessDocumentIDs(ctx, kbIDs, filters)
	if !ok {
		return nil, false
	}
	// The two halves cannot overlap: one is "has a row", the other "has none".
	return append(docIDs, rowless...), true
}

// rowlessDocumentIDs returns the dataset documents the metadata index has no
// row for. Rows are enumerated as empty OR not-empty on one key; ok=false means
// the read failed or overflowed the push-down cap, so the caller falls back to
// the in-memory filter.
func (s *MetadataService) rowlessDocumentIDs(ctx context.Context, kbIDs []string, filters []map[string]any) ([]string, bool) {
	key := ""
	for _, filter := range filters {
		if op, _ := filter["op"].(string); common.NormalizeOperator(op) == "empty" {
			key, _ = filter["key"].(string)
			break
		}
	}
	if key == "" || dao.DB == nil {
		return nil, false
	}
	rows := s.docEngine.FilterDocIdsByMetaPushdown(ctx, dao.DB, kbIDs, []map[string]any{
		{"key": key, "op": "empty"},
		{"key": key, "op": "not empty"},
	}, "or")
	if rows == nil {
		return nil, false
	}
	documents, err := dao.NewDocumentDAO().GetAllDocIDsByKBIDs(ctx, dao.DB, kbIDs)
	if err != nil {
		common.Warn("metadata push-down: document ids could not be read; `empty` cannot see documents without metadata",
			zap.Strings("kb_ids", kbIDs), zap.Error(err))
		return nil, false
	}
	hasRow := make(map[string]struct{}, len(rows))
	for _, id := range rows {
		hasRow[id] = struct{}{}
	}
	out := make([]string, 0, len(documents))
	for _, document := range documents {
		id := document["id"]
		if id == "" {
			continue
		}
		if _, ok := hasRow[id]; ok {
			continue
		}
		out = append(out, id)
	}
	return out, true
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

// DocMetadataEnricher attaches the document metadata of one tenant to chunks.
type DocMetadataEnricher interface {
	EnrichChunksWithDocMetadata(ctx context.Context, chunks []map[string]interface{}, tenantID string, metadataFields []string)
}

// AttachDocumentMetadata sets document_metadata on retrieved chunks. Chunks are
// enriched per owning tenant because each tenant has its own metadata index.
// Only kbs are read: a chunk naming any other dataset gets no metadata.
func AttachDocumentMetadata(ctx context.Context, enricher DocMetadataEnricher, chunks []map[string]interface{}, kbs []*entity.Knowledgebase, metadataFields []string) {
	if enricher == nil {
		return
	}
	tenantByKB := make(map[string]string, len(kbs))
	for _, kb := range kbs {
		tenantByKB[kb.ID] = kb.TenantID
	}
	chunksByTenant := make(map[string][]map[string]interface{})
	for _, chunk := range chunks {
		if tenantID, ok := tenantByKB[extractKBID(chunk)]; ok {
			chunksByTenant[tenantID] = append(chunksByTenant[tenantID], chunk)
		}
	}
	for tenantID, tenantChunks := range chunksByTenant {
		enricher.EnrichChunksWithDocMetadata(ctx, tenantChunks, tenantID, metadataFields)
	}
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
