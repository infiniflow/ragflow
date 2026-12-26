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
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/mcp"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/utility"
)

const (
	mcpListDocumentsDefaultPageSize = 30
	mcpListChunksDefaultPageSize    = 20
	mcpListMaxPageSize              = 100
	mcpMaxCharsMin                  = 512
	mcpMaxCharsMax                  = 100000
)

// mcpChunkService is the chunk listing surface needed by the MCP chunk tool.
type mcpChunkService interface {
	List(ctx context.Context, req *service.ListChunksRequest) (*service.ListChunksResponse, error)
}

type mcpDocumentAccessScopeFunc func(ctx context.Context, datasetID string) (permission.QueryScope, error)

// mcpListDocuments lists documents in one authorized dataset, enriching the
// returned page with a single batched metadata lookup.
func mcpListDocuments(ctx context.Context, docs mcpDocumentService, accessScopeFn mcpDocumentAccessScopeFunc, req mcp.ListDocumentsRequest) (*mcp.ListDocumentsOutput, error) {
	if permission.UserIDFromContext(ctx) == "" {
		return nil, permission.ErrUnauthenticated
	}
	if docs == nil {
		return nil, fmt.Errorf("document service is not configured")
	}

	datasetID := strings.TrimSpace(req.DatasetID)
	if datasetID == "" {
		return nil, fmt.Errorf("dataset_id must not be empty")
	}
	page, pageSize, err := normalizeMCPPage(req.Page, req.PageSize, mcpListDocumentsDefaultPageSize)
	if err != nil {
		return nil, err
	}

	accessScope, err := accessScopeFn(ctx, datasetID)
	if err != nil {
		return nil, err
	}

	opts := dao.DocumentListOptions{
		KbID:        datasetID,
		Keywords:    strings.TrimSpace(req.Keywords),
		Name:        req.Name,
		OrderBy:     "create_time",
		Desc:        true,
		AccessScope: &accessScope,
	}
	listedDocs, total, err := docs.ListDocumentsByDatasetIDWithOptions(ctx, opts, page, pageSize)
	if err != nil {
		return nil, err
	}

	docIDs := make([]string, 0, len(listedDocs))
	for _, doc := range listedDocs {
		if doc != nil && doc.ID != "" {
			docIDs = append(docIDs, doc.ID)
		}
	}

	// Metadata is optional. A failed lookup leaves the page readable.
	var metaByDoc map[string]map[string]any
	if len(docIDs) > 0 {
		metaByDoc, _ = docs.GetDocumentMetadataByIDs(ctx, datasetID, docIDs)
	}
	documents := make([]map[string]any, 0, len(listedDocs))
	for _, doc := range listedDocs {
		if doc == nil {
			continue
		}
		fields := metaByDoc[doc.ID]
		if fields == nil {
			fields = map[string]any{}
		}
		status := stringValue(doc.IngestionStatus)
		if status == "" {
			status = common.UNSTART
		}
		documents = append(documents, map[string]any{
			"id": doc.ID, "dataset_id": doc.KbID, "name": stringValue(doc.Name),
			"type": doc.Type, "suffix": doc.Suffix, "size": doc.Size,
			"chunk_count": doc.ChunkNum, "token_count": doc.TokenNum,
			"ingestion_status": status, "status": stringValue(doc.Status),
			"location": stringValue(doc.Location), "meta_fields": fields,
			"create_date": formatTimePtr(doc.CreateDate), "update_date": formatTimePtr(doc.UpdateDate),
		})
	}

	return &mcp.ListDocumentsOutput{
		DatasetID: datasetID,
		Documents: documents,
		Pagination: map[string]any{
			"page":            page,
			"page_size":       pageSize,
			"total_documents": total,
			"total_pages":     mcpTotalPages(total, pageSize),
		},
	}, nil
}

// mcpListDocumentChunks returns chunks of one authorized document in document
// order (or keyword-filtered order when keywords is non-empty).
func mcpListDocumentChunks(ctx context.Context, chunks mcpChunkService, req mcp.ListDocumentChunksRequest) (*mcp.DocumentChunksOutput, error) {
	if permission.UserIDFromContext(ctx) == "" {
		return nil, permission.ErrUnauthenticated
	}
	if chunks == nil {
		return nil, fmt.Errorf("chunk service is not configured")
	}

	datasetID := strings.TrimSpace(req.DatasetID)
	if datasetID == "" {
		return nil, fmt.Errorf("dataset_id must not be empty")
	}
	documentID := strings.TrimSpace(req.DocumentID)
	if documentID == "" {
		return nil, fmt.Errorf("document_id must not be empty")
	}
	page, pageSize, err := normalizeMCPPage(req.Page, req.PageSize, mcpListChunksDefaultPageSize)
	if err != nil {
		return nil, err
	}
	if req.MaxChars != 0 && (req.MaxChars < mcpMaxCharsMin || req.MaxChars > mcpMaxCharsMax) {
		return nil, fmt.Errorf("max_chars must be between %d and %d", mcpMaxCharsMin, mcpMaxCharsMax)
	}

	listReq := &service.ListChunksRequest{
		DatasetID: datasetID,
		DocID:     documentID,
		Page:      &page,
		Size:      &pageSize,
		Keywords:  strings.TrimSpace(req.Keywords),
	}
	if !req.IncludeDisabled {
		available := 1
		listReq.AvailableInt = &available
	}

	resp, err := chunks.List(ctx, listReq)
	if err != nil {
		return nil, err
	}

	if status := resp.Doc["ingestion_status"]; resp.Total == 0 && resp.Doc["chunk_count"] == int64(0) && status != common.COMPLETED {
		return nil, fmt.Errorf("document has no chunks (ingestion status: %v)", status)
	}
	out := mcpDocumentChunksResult(datasetID, documentID, page, pageSize, resp)
	if req.MaxChars > 0 {
		if err := limitDocumentChunks(out, req.MaxChars); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func mcpDocumentChunksResult(datasetID, documentID string, page, pageSize int, resp *service.ListChunksResponse) *mcp.DocumentChunksOutput {
	docSummary := map[string]any{"id": documentID, "dataset_id": datasetID}
	for _, key := range []string{"name", "type", "size", "chunk_count", "token_count", "ingestion_status"} {
		if v := resp.Doc[key]; v != nil {
			docSummary[key] = v
		}
	}
	projected := make([]map[string]any, 0, len(resp.Chunks))
	for _, raw := range resp.Chunks {
		item := map[string]any{"id": raw["id"], "content": raw["content"], "available": raw["available"]}
		for _, key := range []string{"positions", "important_keywords", "questions", "image_id", "source_image_id", entity.ChunkImageRefsKey} {
			if v := raw[key]; !utility.IsEmpty(v) {
				item[key] = v
			}
		}
		projected = append(projected, item)
	}
	return &mcp.DocumentChunksOutput{
		Document: docSummary,
		Chunks:   projected,
		Pagination: map[string]any{
			"page":         page,
			"page_size":    pageSize,
			"total_chunks": resp.Total,
			"total_pages":  mcpTotalPages(resp.Total, pageSize),
		},
	}
}

// limitDocumentChunks trims the serialized JSON response to at most maxChars
// Unicode code points while preserving document order.
func limitDocumentChunks(out *mcp.DocumentChunksOutput, maxChars int) error {
	chunks := out.Chunks
	setPage := func(n int, shortened bool) {
		out.Chunks = chunks[:n]
		out.Pagination["returned_count"] = n
		out.Pagination["omitted_chunks"] = len(chunks) - n
		out.Pagination["truncated"] = shortened || n < len(chunks)
	}
	// Find the longest complete prefix, then shorten only the first chunk
	// that did not fit. Measure the same escaped JSON the client receives.
	longest := func(high int, apply func(int)) (int, error) {
		low := 0
		for low < high {
			mid := (low + high + 1) / 2
			apply(mid)
			data, err := json.Marshal(out)
			if err != nil {
				return 0, err
			}
			if utf8.RuneCount(data) <= maxChars {
				low = mid
			} else {
				high = mid - 1
			}
		}
		apply(low)
		return low, nil
	}
	if len(chunks) == 0 {
		setPage(0, false)
		data, err := json.Marshal(out)
		if err != nil || utf8.RuneCount(data) <= maxChars {
			return err
		}
	} else {
		n, err := longest(len(chunks), func(n int) { setPage(n, false) })
		if err != nil || n == len(chunks) {
			return err
		}
		text, _ := chunks[n]["content"].(string)
		runes := []rune(text)
		setPage(n+1, true)
		used, err := longest(min(maxChars, max(0, len(runes)-1)), func(k int) { chunks[n]["content"] = string(runes[:k]) })
		if err != nil || used > 0 {
			return err
		}
		setPage(n, false)
		if n > 0 {
			return nil
		}
	}
	return fmt.Errorf("max_chars=%d is too small for the document header and first chunk; increase max_chars or omit it", maxChars)
}

func normalizeMCPPage(page, pageSize, defaultPageSize int) (int, int, error) {
	if page == 0 {
		page = common.DefaultPage
	} else if page < 0 {
		return 0, 0, fmt.Errorf("page must be at least 1")
	}
	if pageSize == 0 {
		pageSize = defaultPageSize
	} else if pageSize < 1 || pageSize > mcpListMaxPageSize {
		return 0, 0, fmt.Errorf("page_size must be between 1 and %d", mcpListMaxPageSize)
	}
	if page > math.MaxInt/pageSize {
		return 0, 0, fmt.Errorf("page is too large")
	}
	return page, pageSize, nil
}

func mcpTotalPages(total int64, pageSize int) int64 {
	if total <= 0 || pageSize <= 0 {
		return 0
	}
	return 1 + (total-1)/int64(pageSize)
}
