package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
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
// up front. Keep in sync with _RERANK_CANDIDATES_COUNT in mcp/server/server.py.
const mcpRerankCandidatesCount = 512

// validateRetrievalWindow checks that the requested page fits inside the fixed
// rerank candidate window. page/page_size default to the same values as the
// Python MCP server (1/30) when unset. The comparison divides instead of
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
	ListDatasets(ctx context.Context, id, name string, page, pageSize int, terms []dao.OrderTerm, keywords string, ownerIDs []string, accessUserID, parserID string, ids []string, permissionFilter int32, includeParsingStatus bool) ([]map[string]interface{}, int64, common.ErrorCode, error)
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
// and calls DatasetService.SearchDatasets. The result is serialized as JSON.
func mcpRetrieval(ctx context.Context, ds mcpDatasetService, req mcp.RetrievalRequest) (string, error) {
	return mcpRetrievalWithDocs(ctx, ds, document.NewDocumentService(), req)
}

func mcpRetrievalWithDocs(ctx context.Context, ds mcpDatasetService, docs mcpDocumentService, req mcp.RetrievalRequest) (string, error) {
	if permission.UserIDFromContext(ctx) == "" {
		return "", permission.ErrUnauthenticated
	}

	if err := validateRetrievalWindow(req.Page, req.PageSize); err != nil {
		return "", err
	}
	// Resolve dataset IDs: if none provided, fetch ALL accessible datasets
	// across all pages (matching Python _fetch_all_datasets behaviour).
	datasetIDs := req.DatasetIDs
	if len(datasetIDs) == 0 {
		ids, err := fetchAllDatasetIDs(func(page, pageSize int) ([]map[string]interface{}, int64, error) {
			data, total, _, err := ds.ListDatasets(ctx,
				"", "", page, pageSize, []dao.OrderTerm{{Column: "create_time", Desc: true}},
				"", nil, "", "", nil, 0, false,
			)
			return data, total, err
		}, common.MaxPageSize)
		if err != nil {
			return "", fmt.Errorf("cannot resolve accessible datasets: %w", err)
		}
		if len(ids) == 0 {
			return "", fmt.Errorf("No accessible datasets found.")
		}
		datasetIDs = ids
	}

	searchReq := &service.SearchDatasetsRequest{
		DatasetIDs:  datasetIDs,
		Question:    req.Question,
		DocumentIDs: req.DocumentIDs,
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
		return "", err
	}

	// Metadata reads use the same authorized service paths as the REST API.
	datasetNames := make(map[string]string)
	documentMetadata := make(map[string]map[string]any)

	// Collect the unique document IDs per dataset first, so each dataset needs
	// only one document-list and one metadata query. The first dataset that
	// references a document wins, matching the previous per-chunk dedup order.
	docIDsByDataset := make(map[string][]string, len(datasetIDs))
	seenDocIDs := make(map[string]bool)
	seenDatasetIDs := make(map[string]bool, len(datasetIDs))
	uniqueDatasetIDs := make([]string, 0, len(datasetIDs))
	for _, id := range datasetIDs {
		if seenDatasetIDs[id] {
			continue
		}
		seenDatasetIDs[id] = true
		uniqueDatasetIDs = append(uniqueDatasetIDs, id)
	}
	for _, id := range uniqueDatasetIDs {
		info, code, err := ds.GetDataset(ctx, id)
		if err != nil || code != common.CodeSuccess {
			continue
		}
		name, _ := info["name"].(string)
		datasetNames[id] = name
		for _, chunk := range resp.Chunks {
			chunkDataset, _ := chunk["dataset_id"].(string)
			docID, _ := chunk["document_id"].(string)
			if chunkDataset != id || docID == "" || seenDocIDs[docID] {
				continue
			}
			seenDocIDs[docID] = true
			docIDsByDataset[id] = append(docIDsByDataset[id], docID)
		}
	}

	for _, id := range uniqueDatasetIDs {
		docIDs := docIDsByDataset[id]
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
		return "", err
	}
	result, err := json.Marshal(mcpRetrievalResult(req, datasetIDs, resp, datasetNames, documentMetadata))
	if err != nil {
		return "", fmt.Errorf("failed to serialize retrieval result: %w", err)
	}
	return string(result), nil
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

// mcpRetrievalResult preserves REST chunk fields while adding the MCP envelope.
func mcpRetrievalResult(req mcp.RetrievalRequest, datasetIDs []string, resp *service.SearchDatasetsResponse, names map[string]string, metadata map[string]map[string]any) map[string]any {
	chunks := make([]map[string]any, 0, len(resp.Chunks))
	for _, raw := range resp.Chunks {
		chunk := maps.Clone(raw)
		id, _ := chunk["dataset_id"].(string)
		if id == "" {
			id, _ = chunk["kb_id"].(string)
		}
		name, ok := names[id]
		if !ok {
			name = "Unknown"
		}
		chunk["dataset_name"] = name
		documentName, ok := chunk["document_keyword"]
		if !ok {
			documentName = ""
		}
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
	return map[string]any{
		"chunks":     chunks,
		"pagination": map[string]any{"page": page, "page_size": size, "total_chunks": resp.Total, "total_pages": (resp.Total + int64(size) - 1) / int64(size)},
		"query_info": map[string]any{"question": req.Question, "similarity_threshold": req.SimilarityThreshold, "vector_weight": req.VectorSimilarityWeight, "keyword_search": req.Keyword, "dataset_count": len(datasetIDs)},
	}
}
