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

package handler

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/mcp"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/service/document"
)

// mcpRerankCandidatesCount is the fixed rerank candidate window sent with every
// retrieval request, so the ranking cannot shift between pages of one
// pagination sequence. Requests whose page * page_size exceeds it are rejected
// up front.
const mcpRerankCandidatesCount = 512

// validateRetrievalWindow checks that the requested page fits inside the fixed
// rerank candidate window. The comparison divides instead of
// multiplying so a hostile page value cannot overflow page * pageSize.
func validateRetrievalWindow(page, pageSize int) error {
	if page <= 0 {
		page = common.DefaultPage
	}
	if pageSize <= 0 {
		pageSize = common.DefaultPageSize
	}
	if page > mcpRerankCandidatesCount/pageSize {
		return fmt.Errorf("page (%d) * page_size (%d) exceeds the fixed rerank candidate window (%d); narrow page or page_size", page, pageSize, mcpRerankCandidatesCount)
	}
	return nil
}

// mcpDatasetService is the dataset surface mcpRetrieval depends on. It exists so
// the MCP retrieval entry point can be tested against a recording fake without
// standing up the full DatasetService.
type mcpDatasetService interface {
	ListDatasets(ctx context.Context, id, name string, page, pageSize int, terms []dao.OrderTerm, keywords string, ownerIDs []string, accessUserID, parserID string, ids []string, permissionFilter int32) ([]map[string]interface{}, int64, common.ErrorCode, error)
	SearchDatasets(ctx context.Context, req *service.SearchDatasetsRequest) (*service.SearchDatasetsResponse, error)
	GetDataset(ctx context.Context, datasetID string) (map[string]interface{}, common.ErrorCode, error)
}

// mcpDocumentService is the document surface mcpRetrieval depends on. It is
// injectable so the per-request lookup count is observable in tests.
type mcpDocumentService interface {
	ListDocumentsByDatasetIDWithOptions(ctx context.Context, opts dao.DocumentListOptions, page, pageSize int) ([]*entity.DocumentListItem, int64, error)
	GetDocumentMetadataByIDs(ctx context.Context, kbID string, docIDs []string) (map[string]map[string]interface{}, error)
}

// mcpRetrieval executes a retrieval request on behalf of the MCP tool handler.
// It translates the mcp.RetrievalRequest into a service.SearchDatasetsRequest
// and calls DatasetService.SearchDatasets.
func mcpRetrieval(ctx context.Context, ds mcpDatasetService, req mcp.RetrievalRequest) (*mcp.RetrievalOutput, error) {
	return mcpRetrievalWithDocs(ctx, ds, document.NewDocumentService(), req)
}

func mcpRetrievalWithDocs(ctx context.Context, ds mcpDatasetService, docs mcpDocumentService, req mcp.RetrievalRequest) (*mcp.RetrievalOutput, error) {
	if permission.UserIDFromContext(ctx) == "" {
		return nil, permission.ErrUnauthenticated
	}

	if err := validateRetrievalWindow(req.Page, req.PageSize); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Question) == "" {
		return nil, fmt.Errorf("question must not be empty")
	}
	if req.SearchAll && req.DatasetIDs != nil {
		return nil, fmt.Errorf("dataset_ids and search_all=true cannot be used together")
	}
	if !req.SearchAll && len(req.DatasetIDs) == 0 {
		return nil, fmt.Errorf("provide dataset_ids from ragflow_list_datasets, or set search_all=true to search all datasets")
	}
	for _, id := range req.DatasetIDs {
		if strings.TrimSpace(id) == "" {
			return nil, fmt.Errorf("dataset_ids must not contain empty IDs")
		}
	}
	metadataCondition, err := buildMCPMetadataCondition(req.MetadataCondition)
	if err != nil {
		return nil, err
	}
	datasetIDs := common.AppendUnique(nil, req.DatasetIDs)
	if req.SearchAll {
		ids, err := fetchAllDatasetIDs(func(page, pageSize int) ([]map[string]interface{}, int64, error) {
			data, total, _, err := ds.ListDatasets(ctx,
				"", "", page, pageSize, []dao.OrderTerm{{Column: "create_time", Desc: true}},
				"", nil, "", "", nil, 0,
			)
			return data, total, err
		}, common.MaxPageSize)
		if err != nil {
			return nil, fmt.Errorf("cannot resolve accessible datasets: %w", err)
		}
		if len(ids) == 0 {
			return nil, fmt.Errorf("no accessible datasets found")
		}
		datasetIDs = ids
	}

	hybrid := req.RerankID == "" && req.VectorSimilarityWeight < 1
	diversify := hybrid && !req.SearchAll && len(datasetIDs) > 1
	searchReq := &service.SearchDatasetsRequest{
		DatasetIDs:        datasetIDs,
		BoostEvidence:     hybrid && !diversify,
		DiversifyDatasets: diversify,
		Question:          req.Question,
		DocumentIDs:       req.DocumentIDs,
		MetadataCondition: metadataCondition,
	}

	if req.Page > 0 {
		v := req.Page
		searchReq.Page = &v
	}
	if req.PageSize > 0 {
		v := req.PageSize
		searchReq.PageSize = &v
	}
	if req.TopK > 0 {
		v := req.TopK
		searchReq.TopK = &v
	}
	{
		v := req.SimilarityThreshold
		searchReq.SimilarityThreshold = &v
	}
	{
		v := req.VectorSimilarityWeight
		searchReq.VectorSimilarityWeight = &v
	}
	if req.RerankID != "" {
		v := req.RerankID
		searchReq.RerankID = &v
	}
	{
		v := mcpRerankCandidatesCount
		searchReq.RerankCandidatesCount = &v
	}
	{
		v := req.Keyword
		searchReq.Keyword = &v
	}

	resp, err := ds.SearchDatasets(ctx, searchReq)
	if err != nil {
		return nil, err
	}

	// Metadata reads use the same authorized service paths as the REST API.
	datasetNames := make(map[string]string)
	documentMetadata := make(map[string]map[string]any)

	// Only enrich datasets represented on this page. Walk the authorized IDs
	// in request order so the first successful dataset still owns a shared document.
	byDataset := make(map[string][]string)
	for _, chunk := range resp.Chunks {
		id := chunkDatasetID(chunk)
		if _, ok := byDataset[id]; !ok {
			byDataset[id] = nil
		}
		if docID, _ := chunk["document_id"].(string); !req.Compact && docID != "" {
			byDataset[id] = append(byDataset[id], docID)
		}
	}
	seenDocIDs := make(map[string]bool)
	for _, id := range datasetIDs {
		ids, hit := byDataset[id]
		if !hit {
			continue
		}
		info, code, err := ds.GetDataset(ctx, id)
		if err != nil || code != common.CodeSuccess {
			continue
		}
		datasetNames[id], _ = info["name"].(string)
		docIDs := ids[:0]
		for _, docID := range ids {
			if !seenDocIDs[docID] {
				seenDocIDs[docID] = true
				docIDs = append(docIDs, docID)
			}
		}
		if len(docIDs) == 0 {
			continue
		}
		listOpts := dao.DocumentListOptions{KbID: id, DocIDs: docIDs, DocIDFilterApplied: true}
		listedDocs, _, err := docs.ListDocumentsByDatasetIDWithOptions(ctx, listOpts, 1, len(docIDs))
		if err != nil {
			// One bounded retry keeps a transient list failure from dropping
			// enrichment for every document in the dataset.
			listedDocs, _, err = docs.ListDocumentsByDatasetIDWithOptions(ctx, listOpts, 1, len(docIDs))
		}
		if err != nil || len(listedDocs) == 0 {
			continue
		}
		docByID := make(map[string]*entity.DocumentListItem, len(listedDocs))
		listedIDs := make([]string, 0, len(listedDocs))
		for _, listed := range listedDocs {
			if listed != nil {
				docByID[listed.ID] = listed
				listedIDs = append(listedIDs, listed.ID)
			}
		}
		metaByID, metaErr := docs.GetDocumentMetadataByIDs(ctx, id, listedIDs)
		if metaErr != nil {
			metaByID = nil
		}
		for _, docID := range docIDs {
			doc := docByID[docID]
			if doc == nil {
				continue
			}
			fields := metaByID[docID]
			if fields == nil {
				fields = map[string]any{}
			}
			item := mapDocumentListItem(doc, fields, nil)
			metadata := map[string]any{"document_id": docID}
			for _, key := range []string{"name", "location", "type", "size", "chunk_count", "create_date", "update_date", "token_count", "thumbnail", "dataset_id", "meta_fields"} {
				metadata[key] = item[key]
			}
			documentMetadata[docID] = metadata
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := mcpRetrievalResult(req, datasetIDs, resp, datasetNames, documentMetadata)
	if req.Compact && req.SharedSource {
		shareRetrievalSource(out)
	}
	if err := limitRetrieval(out, req); err != nil {
		return nil, err
	}
	return out, nil
}

// fetchAllDatasetIDs pages through listPage collecting dataset IDs until the
// total reported by the service is reached, or a short or empty page arrives.
// Stopping at the reported total avoids an extra empty-page request when the
// dataset count is an exact multiple of pageSize.
func fetchAllDatasetIDs(listPage func(page, pageSize int) ([]map[string]interface{}, int64, error), pageSize int) ([]string, error) {
	var ids []string
	seen := make(map[string]bool)
	page := 1
	fetched := 0
	for {
		data, total, err := listPage(page, pageSize)
		if err != nil {
			return nil, err
		}
		if len(data) == 0 {
			break
		}
		fetched += len(data)
		for _, d := range data {
			if id, ok := d["id"].(string); ok && id != "" && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		// Stop once the reported total is reached so exact multiples of
		// pageSize do not pay an extra empty-page request.
		if total > 0 && int64(fetched) >= total {
			break
		}
		// A page smaller than pageSize is the last page.
		if len(data) < pageSize {
			break
		}
		page++
	}
	return ids, nil
}

func chunkDatasetID(chunk map[string]any) string {
	id, _ := chunk["dataset_id"].(string)
	if id == "" {
		id, _ = chunk["kb_id"].(string)
	}
	return id
}

// mcpRetrievalResult projects the requested fields without mutating search results.
func mcpRetrievalResult(req mcp.RetrievalRequest, datasetIDs []string, resp *service.SearchDatasetsResponse, names map[string]string, metadata map[string]map[string]any) *mcp.RetrievalOutput {
	chunks := make([]map[string]any, 0, len(resp.Chunks))
	for _, raw := range resp.Chunks {
		id := chunkDatasetID(raw)
		name, ok := names[id]
		if !ok {
			name = "Unknown"
		}
		documentName, ok := raw["document_keyword"]
		if !ok {
			documentName = ""
		}
		if req.Compact {
			chunks = append(chunks, map[string]any{
				"id": raw["id"], "dataset_id": id, "dataset_name": name,
				"document_id": raw["document_id"], "document_name": documentName,
				"similarity": raw["similarity"], "content": raw["content"],
			})
			continue
		}
		chunk := maps.Clone(raw)
		chunk["dataset_name"] = name
		chunk["document_name"] = documentName
		docID, _ := chunk["document_id"].(string)
		if doc, ok := metadata[docID]; ok {
			chunk["document_metadata"] = doc
		}
		chunks = append(chunks, chunk)
	}
	page, size := req.Page, req.PageSize
	if page <= 0 {
		page = common.DefaultPage
	}
	if size <= 0 {
		size = common.DefaultPageSize
	}
	info := map[string]any{"dataset_count": len(datasetIDs)}
	if resp.Total == 0 && req.SearchAll {
		info["message"] = "No relevant content found; check the question, dataset scope, or similarity threshold."
	}
	if !req.Compact {
		info["question"] = req.Question
		info["similarity_threshold"] = req.SimilarityThreshold
		info["vector_weight"] = req.VectorSimilarityWeight
		info["keyword_search"] = req.Keyword
	}
	return &mcp.RetrievalOutput{
		Chunks:     chunks,
		Pagination: map[string]any{"page": page, "page_size": size, "total_chunks": resp.Total, "total_pages": (resp.Total + int64(size) - 1) / int64(size)},
		QueryInfo:  info,
	}
}

var allowedMCPMetadataOperators = map[string]bool{
	"=": true, "≠": true, ">": true, "<": true, "≥": true, "≤": true,
	"in": true, "not in": true,
	"contains": true, "not contains": true,
	"start with": true, "end with": true,
	"empty": true, "not empty": true,
}

// buildMCPMetadataCondition validates the MCP metadata_condition payload and
// encodes it into the map[string]any shape expected by SearchDatasetsRequest.
func buildMCPMetadataCondition(mc *mcp.MetadataCondition) (map[string]any, error) {
	if mc == nil {
		return nil, nil
	}
	logic := strings.ToLower(strings.TrimSpace(mc.Logic))
	if logic == "" {
		logic = "and"
	}
	if logic != "and" && logic != "or" {
		return nil, fmt.Errorf("metadata_condition.logic must be \"and\" or \"or\"")
	}
	if len(mc.Conditions) == 0 {
		return nil, fmt.Errorf("metadata_condition.conditions must not be empty")
	}
	// SearchDatasets asserts MetadataCondition["conditions"].([]interface{}), so
	// preserve []any with map[string]any elements rather than typed slices.
	rawConditions := make([]any, 0, len(mc.Conditions))
	for i, cond := range mc.Conditions {
		name := strings.TrimSpace(cond.Name)
		if name == "" {
			return nil, fmt.Errorf("metadata_condition.conditions[%d].name must not be empty", i)
		}
		rawOp := strings.TrimSpace(cond.ComparisonOperator)
		if rawOp == "" {
			return nil, fmt.Errorf("metadata_condition.conditions[%d].comparison_operator must not be empty", i)
		}
		canonicalOp := common.NormalizeOperator(rawOp)
		if !allowedMCPMetadataOperators[canonicalOp] {
			return nil, fmt.Errorf("metadata_condition.conditions[%d].comparison_operator %q is not supported", i, rawOp)
		}
		entry := map[string]any{
			"name":                name,
			"comparison_operator": rawOp,
		}
		if canonicalOp != "empty" && canonicalOp != "not empty" {
			if cond.Value == nil {
				return nil, fmt.Errorf("metadata_condition.conditions[%d].value is required for operator %q", i, rawOp)
			}
			entry["value"] = cond.Value
		}
		rawConditions = append(rawConditions, entry)
	}
	return map[string]any{
		"logic":      logic,
		"conditions": rawConditions,
	}, nil
}
