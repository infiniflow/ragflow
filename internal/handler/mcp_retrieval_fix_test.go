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
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/mcp"
	"ragflow/internal/permission"
	"ragflow/internal/service"
)

func TestMCPRetrievalDeduplicatesRepeatedDatasetIDs(t *testing.T) {
	probe := &recordingDatasetService{response: &service.SearchDatasetsResponse{
		Chunks: []map[string]interface{}{
			{"id": "c1", "dataset_id": "ds-1", "document_id": "doc-a", "document_keyword": "A"},
		},
		Total: 1,
	}}
	docs := batchTestDocuments()

	var result *mcp.RetrievalOutput
	var err error
	result, err = mcpRetrievalWithDocs(permission.WithIdentity(t.Context(), "user-1", ""), probe, docs, mcp.RetrievalRequest{
		DatasetIDs: []string{"ds-1", "ds-1"}, Question: "q", Page: 1, PageSize: 10,
	})
	if err != nil {
		t.Fatalf("mcpRetrievalWithDocs failed: %v", err)
	}
	if probe.getCalls != 1 {
		t.Fatalf("GetDataset calls = %d, want 1 for a repeated dataset ID", probe.getCalls)
	}
	if docs.listCalls != 1 || docs.metaCalls != 1 {
		t.Fatalf("list=%d metadata=%d, want 1/1 for a repeated dataset ID", docs.listCalls, docs.metaCalls)
	}
	queryInfo := result.QueryInfo
	if queryInfo["dataset_count"] != 1 || len(probe.request.DatasetIDs) != 1 {
		t.Fatalf("dataset_count = %v, want 1 unique dataset", queryInfo["dataset_count"])
	}
}

// flakyListDocuments fails the first list call then succeeds, modelling a
// transient lookup error.
type flakyListDocuments struct {
	*countingMCPDocuments
	failRemaining int
}

func (f *flakyListDocuments) ListDocumentsByDatasetIDWithOptions(ctx context.Context, opts dao.DocumentListOptions, page, pageSize int) ([]*entity.DocumentListItem, int64, error) {
	if f.failRemaining > 0 {
		f.failRemaining--
		return nil, 0, fmt.Errorf("transient list failure")
	}
	return f.countingMCPDocuments.ListDocumentsByDatasetIDWithOptions(ctx, opts, page, pageSize)
}

// TestMCPRetrievalRetriesTransientListFailure is the RED test for #8: a single
// transient list error must not drop enrichment for every document in the
// dataset; a bounded retry should recover it.
func TestMCPRetrievalRetriesTransientListFailure(t *testing.T) {
	probe := &recordingDatasetService{response: &service.SearchDatasetsResponse{
		Chunks: []map[string]interface{}{
			{"id": "c1", "dataset_id": "ds-1", "document_id": "doc-a", "document_keyword": "A"},
		},
		Total: 1,
	}}
	base := batchTestDocuments()
	docs := &flakyListDocuments{countingMCPDocuments: base, failRemaining: 1}

	result, err := mcpRetrievalWithDocs(permission.WithIdentity(t.Context(), "user-1", ""), probe, docs, mcp.RetrievalRequest{
		DatasetIDs: []string{"ds-1"}, Question: "q", Page: 1, PageSize: 10,
	})
	if err != nil {
		t.Fatalf("mcpRetrievalWithDocs failed: %v", err)
	}
	chunks := result.Chunks
	if len(chunks) != 1 {
		t.Fatalf("chunks = %d, want 1", len(chunks))
	}
	if _, ok := chunks[0]["document_metadata"]; !ok {
		t.Fatalf("document_metadata missing after a transient list failure (no retry): %#v", chunks[0])
	}
}
