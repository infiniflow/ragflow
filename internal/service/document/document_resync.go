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
	// Failed counts the documents whose parse could not be started. A rejected
	// ingest call stops at the first such document and the run retries the rest
	// of that batch one by one, so the count names documents, not batches.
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

	// planned is what a real run would submit, so a dry run reports the same
	// truncation the rebuild would hit. It advances on a dry run too, while
	// Started stays zero.
	planned := 0
	var (
		failCode common.ErrorCode
		failErr  error
	)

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
			remaining := limit - planned
			if remaining <= 0 {
				response.Truncated = true
				break
			}
			if len(allowed) > remaining {
				allowed = allowed[:remaining]
				response.Truncated = true
			}
		}

		if dryRun {
			planned += len(allowed)
		} else {
			for start := 0; start < len(allowed); start += resyncIngestBatchSize {
				end := start + resyncIngestBatchSize
				if end > len(allowed) {
					end = len(allowed)
				}
				batch := allowed[start:end]
				// Count what the call started, not what it asked for: the ingest
				// path skips a document that already holds an active task, and a
				// completed one when delete is false.
				outcome := &IngestOutcome{}
				code, err := s.Ingest(ctx, &IngestDocumentRequest{
					DocIDs:  batch,
					Run:     string(entity.TaskStatusRunning),
					Delete:  deletePrevious,
					Outcome: outcome,
				})
				started, skipped := len(outcome.Started), len(outcome.Skipped)
				if err != nil {
					// Ingest stops at the first document it cannot start, so the
					// ones behind it in this batch never ran. Retry them one at a
					// time: one unreadable document must cost one document, not
					// the rest of its batch, and every later batch still runs.
					common.Warn(fmt.Sprintf("resync dataset %s batch at offset %d stopped at document %d: %v", datasetID, pageOffset+start, start+started+skipped, err))
					if failErr == nil {
						failCode, failErr = code, err
					}
					for _, docID := range batch[started+skipped:] {
						single := &IngestOutcome{}
						singleCode, singleErr := s.Ingest(ctx, &IngestDocumentRequest{
							DocIDs:  []string{docID},
							Run:     string(entity.TaskStatusRunning),
							Delete:  deletePrevious,
							Outcome: single,
						})
						started += len(single.Started)
						skipped += len(single.Skipped)
						if singleErr != nil {
							common.Warn(fmt.Sprintf("resync dataset %s document %s failed: %v", datasetID, docID, singleErr))
							if failErr == nil {
								failCode, failErr = singleCode, singleErr
							}
						}
					}
				}
				response.Started += started
				response.Failed += len(batch) - started - skipped
				planned += started
				if started > 0 {
					response.Batches = append(response.Batches, ResyncBatch{Offset: pageOffset + start, Started: started})
				}
			}
		}

		if response.Truncated {
			break
		}
	}

	// The batches all ran, so a failure is the answer only when the rebuild
	// started nothing; otherwise Failed already reports it and the caller gets
	// the counts of what did run.
	if failErr != nil && response.Started == 0 {
		return response, failCode, failErr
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
