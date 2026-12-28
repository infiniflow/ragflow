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

	"ragflow/internal/dao"
	"ragflow/internal/permission"
)

// CheckDocumentAccess requires access to both the dataset and the document.
func CheckDocumentAccess(ctx context.Context, documentID, datasetID string, operation permission.Operation) error {
	checker := permission.NewDatabaseChecker(dao.DB)
	if err := checker.CheckResource(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindDataset,
		ID:   datasetID,
	}, operation); err != nil {
		return err
	}
	return checker.CheckResource(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindDocument,
		ID:   documentID,
	}, operation)
}

// ListReadableDocumentIDs returns the requested documents visible to the
// current user in the given datasets. A nil candidate list means all readable
// documents; a non-nil empty list matches no documents.
func ListReadableDocumentIDs(ctx context.Context, datasetIDs, candidateIDs []string) ([]string, error) {
	return permission.ListReadableDocumentIDs(ctx, dao.DB, datasetIDs, candidateIDs)
}

// CheckDatasetWriteAccess authorizes a write to the dataset itself, whether or
// not the request names a document.
//
// PrepareDocumentWriteCheck only checks the dataset when there is a document to
// check - a batch that targets none has nothing to look up - so a request that
// writes dataset-scoped rows (the metadata field types) while naming no document
// would otherwise reach the store with nothing authorized. This check is the one
// the empty case is missing. The operation pair goes through the same seam as
// the per-document check, so an edition that authorizes writes on the documents
// alone still answers with no dataset-level check.
func CheckDatasetWriteAccess(ctx context.Context, datasetID string, operation permission.Operation) error {
	datasetOperation, _ := documentWriteOperations(operation, "")
	if datasetOperation == "" {
		return nil
	}
	return permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindDataset,
		ID:   datasetID,
	}, datasetOperation)
}

// ListReadableDocumentScope returns the readable documents visible to the
// current user in datasetIDs, and whether they provably cover every document row
// of those datasets. Both answers come from one transaction, so the coverage
// decision cannot be invalidated by a concurrent delete.
func ListReadableDocumentScope(ctx context.Context, datasetIDs, candidateIDs []string) ([]string, bool, error) {
	return permission.ListReadableDocumentScope(ctx, dao.DB, datasetIDs, candidateIDs)
}

// PrepareDocumentWriteCheck batches authorization for documents in one dataset.
// The returned checker preserves individual errors for denied or missing rows.
func PrepareDocumentWriteCheck(ctx context.Context, datasetID string, documentIDs []string, datasetOperation, documentOperation permission.Operation) func(string) error {
	checker := permission.NewDatabaseChecker(dao.DB)
	datasetOperation, documentOperation = documentWriteOperations(datasetOperation, documentOperation)
	if len(documentIDs) > 0 && datasetOperation != "" {
		err := checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, datasetOperation)
		if err != nil {
			return func(string) error { return err }
		}
	}
	if documentOperation == "" {
		return func(string) error { return nil }
	}
	refs := make([]permission.ResourceRef, 0, len(documentIDs))
	for _, id := range documentIDs {
		refs = append(refs, permission.ResourceRef{Kind: permission.ResourceKindDocument, ID: id})
	}
	allowed := make(map[string]struct{}, len(refs))
	if len(refs) > 0 {
		if resources, err := checker.FilterResources(ctx, refs, documentOperation); err == nil {
			for _, resource := range resources {
				allowed[resource.ID] = struct{}{}
			}
		}
	}
	return func(id string) error {
		if _, ok := allowed[id]; ok {
			return nil
		}
		return checker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDocument, ID: id}, documentOperation)
	}
}
