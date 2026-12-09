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

package document

import (
	"context"
	"fmt"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
)

const (
	// resyncPageSize bounds one document-id page read.
	resyncPageSize = 500
	// resyncIngestBatchSize bounds one ingest call so a failure costs at most
	// one batch instead of the whole dataset.
	resyncIngestBatchSize = 100
)

// ResyncDatasetRequest controls a dataset-wide index rebuild.
//
// DryRun reports what would be submitted without enqueueing anything. Limit
// caps how many documents are submitted (0 means the whole dataset). Delete
// defaults to true: a rebuild has to clear the existing chunks, and without it
// the ingest path skips documents whose last task already completed.
type ResyncDatasetRequest struct {
	DryRun *bool `json:"dry_run"`
	Delete *bool `json:"delete"`
	Limit  *int  `json:"limit"`
}

// ResyncBatch reports one ingest call.
type ResyncBatch struct {
	Offset  int `json:"offset"`
	Started int `json:"started"`
}

// ResyncDatasetResponse is the outcome of a resync request.
type ResyncDatasetResponse struct {
	DatasetID string `json:"dataset_id"`
	DryRun    bool   `json:"dry_run"`
	// Total is the number of enabled documents read from the dataset.
	Total int `json:"total"`
	// Authorized is how many of those the caller may re-ingest.
	Authorized int `json:"authorized"`
	// Started is how many documents were enqueued. Zero for a dry run.
	Started int `json:"started"`
	// Failed counts the documents in batches the ingest call rejected.
	Failed int `json:"failed"`
	// Truncated reports that Limit stopped the run before the dataset ended.
	Truncated bool          `json:"truncated"`
	Batches   []ResyncBatch `json:"batches"`
}

// ResyncDataset rebuilds a dataset's document index by re-ingesting its enabled
// documents through the ordinary ingest path.
//
// There is no "only the missing documents" mode: the document engine exposes no
// per-document chunk count, and document.chunk_num is exactly the stale
// projection a rebuild is meant to repair, so using it to skip would skip the
// broken documents. Callers that want to inspect before committing pass
// DryRun.
//
// The dataset must have no ingestion task in flight. Starting a rebuild on top
// of a running one would interleave two delete-then-reparse passes over the same
// documents.
func (s *DocumentService) ResyncDataset(ctx context.Context, datasetID string, req *ResyncDatasetRequest) (*ResyncDatasetResponse, common.ErrorCode, error) {
	if permission.UserIDFromContext(ctx) == "" {
		return nil, common.CodeAuthenticationError, permission.ErrUnauthenticated
	}
	if _, err := s.kbDAO.GetByID(ctx, dao.DB, datasetID); err != nil {
		if dao.IsNotFoundErr(err) {
			code, permissionErr := permissionresponse.Normalize(permission.ErrResourceNotFound)
			return nil, code, permissionErr
		}
		return nil, common.CodeExceptionError, fmt.Errorf("failed to fetch dataset: %w", err)
	}

	checker := permission.NewDatabaseChecker(dao.DB)
	if err := checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationRead); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}

	active, err := s.HasActiveIngestionTasks(ctx, datasetID)
	if err != nil {
		return nil, common.CodeExceptionError, fmt.Errorf("failed to check active ingestion tasks: %w", err)
	}
	if active {
		return nil, common.CodeDataError, fmt.Errorf("dataset has ingestion tasks in flight; retry once it is idle")
	}

	dryRun := req != nil && req.DryRun != nil && *req.DryRun
	deletePrevious := true
	if req != nil && req.Delete != nil {
		deletePrevious = *req.Delete
	}
	limit := 0
	if req != nil && req.Limit != nil && *req.Limit > 0 {
		limit = *req.Limit
	}

	response := &ResyncDatasetResponse{DatasetID: datasetID, DryRun: dryRun, Batches: []ResyncBatch{}}

	offset := 0
	for {
		page, err := s.documentDAO.ListValidDocumentIDsByKBID(ctx, dao.DB, datasetID, offset, resyncPageSize)
		if err != nil {
			return nil, common.CodeExceptionError, fmt.Errorf("failed to list dataset documents: %w", err)
		}
		if len(page) == 0 {
			break
		}
		pageOffset := offset
		offset += len(page)
		response.Total += len(page)

		allowed, err := filterWritableDocuments(ctx, checker, page)
		if err != nil {
			code, permissionErr := permissionresponse.Normalize(err)
			return nil, code, permissionErr
		}
		response.Authorized += len(allowed)

		if limit > 0 {
			remaining := limit - response.Started
			if remaining <= 0 {
				response.Truncated = true
				break
			}
			if len(allowed) > remaining {
				allowed = allowed[:remaining]
				response.Truncated = true
			}
		}

		if !dryRun {
			for start := 0; start < len(allowed); start += resyncIngestBatchSize {
				end := start + resyncIngestBatchSize
				if end > len(allowed) {
					end = len(allowed)
				}
				batch := allowed[start:end]
				code, err := s.Ingest(ctx, &IngestDocumentRequest{
					DocIDs: batch,
					Run:    string(entity.TaskStatusRunning),
					Delete: deletePrevious,
				})
				if err != nil {
					// One unreadable document must not abandon the rebuild, so
					// the batch is counted as failed and the next one proceeds.
					// The error code is kept for the caller when nothing at all
					// could be started.
					common.Warn(fmt.Sprintf("resync dataset %s batch at offset %d failed: %v", datasetID, pageOffset+start, err))
					response.Failed += len(batch)
					if response.Started == 0 {
						return response, code, err
					}
					continue
				}
				response.Started += len(batch)
				response.Batches = append(response.Batches, ResyncBatch{Offset: pageOffset + start, Started: len(batch)})
			}
		}

		if response.Truncated {
			break
		}
	}

	return response, common.CodeSuccess, nil
}

// filterWritableDocuments keeps the ids the caller may re-ingest. The batch
// check keeps a resync from becoming an N-query permission sweep.
func filterWritableDocuments(ctx context.Context, checker *permission.Checker, docIDs []string) ([]string, error) {
	refs := make([]permission.ResourceRef, 0, len(docIDs))
	for _, id := range docIDs {
		refs = append(refs, permission.ResourceRef{Kind: permission.ResourceKindDocument, ID: id})
	}
	allowed, err := checker.FilterResources(ctx, refs, permission.OperationUpdate)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(allowed))
	for _, ref := range allowed {
		ids = append(ids, ref.ID)
	}
	return ids, nil
}
