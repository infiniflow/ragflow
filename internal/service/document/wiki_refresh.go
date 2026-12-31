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
	"strings"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/ingestion/knowledge_compile"

	"go.uber.org/zap"
)

const sourceChunkAvailabilityBatchSize = 1000

const (
	// availabilityRefreshAttempts is how many times the derived engine write is
	// tried inside the request that moved the status. The limit is the same as the
	// title mirror's: a store that is not answering now is not repaired by waiting
	// longer in a request, and the document's next save takes over.
	availabilityRefreshAttempts = 3
	// availabilityRefreshDelay is the pause between those attempts - long enough
	// for a momentarily unavailable store to answer, short enough not to hold the
	// request for a write the caller does not wait on.
	availabilityRefreshDelay = 50 * time.Millisecond
)

// refreshDocumentAvailability writes retrieval visibility for the status a switch
// is about to commit, and reports whether the engine accepted it.
//
// The order is deliberate: the engine is brought forward first, and the row is
// committed afterwards. An error therefore means the row never moved, so the
// caller can report the failure without having to explain a half-applied switch -
// and there is no version for a change the engine rejected. What keeps that order
// safe is the intent the caller writes before this (see document_projection_intent.go):
// a process that dies between the two has its engine write put back by the sweep.
func (s *DocumentService) refreshDocumentAvailability(ctx context.Context, tenantID, datasetID, documentID string, status int) error {
	if s.docEngine == nil {
		// No engine, nothing to bring forward: the row is the whole record.
		return nil
	}
	if tenantID == "" || documentID == "" {
		return fmt.Errorf("document: cannot write the visibility of document %q in tenant %q", documentID, tenantID)
	}
	// The write must not be lost to a cancellation: the caller is about to commit
	// the row it belongs to.
	ctx = context.WithoutCancel(ctx)
	var err error
	for attempt := 1; attempt <= availabilityRefreshAttempts; attempt++ {
		if err = s.updateDocumentChunkAvailability(ctx, tenantID, datasetID, documentID, status); err == nil {
			return nil
		}
		if attempt == availabilityRefreshAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(availabilityRefreshDelay):
		}
	}
	common.Warn("document: the document store refused the visibility of a switch; the switch is not applied",
		zap.String("docID", documentID), zap.Int("status", status), zap.Error(err))
	return err
}

// updateDocumentChunkAvailability changes retrieval visibility for every row a
// disabled/enabled document is allowed to expose: its ordinary source chunks and
// its per-document final compiled products (tree / structure / mindmap — the wiki
// variant is hidden at write time, see markCompiledProductsHidden). Wiki staging
// rows and unknown-kwd rows are skipped; see loadAvailabilityToggleChunkIDs.
func (s *DocumentService) updateDocumentChunkAvailability(ctx context.Context, tenantID, datasetID, documentID string, available int) error {
	if s.docEngine == nil {
		return fmt.Errorf("document engine not initialized")
	}
	indexName := fmt.Sprintf("ragflow_%s", tenantID)
	ids, err := s.loadAvailabilityToggleChunkIDs(ctx, indexName, datasetID, documentID)
	if err != nil {
		return err
	}
	for start := 0; start < len(ids); start += sourceChunkAvailabilityBatchSize {
		end := min(start+sourceChunkAvailabilityBatchSize, len(ids))
		if err := s.docEngine.UpdateChunks(ctx,
			map[string]any{"id": ids[start:end]},
			map[string]any{"available_int": available},
			indexName,
			datasetID,
		); err != nil {
			return err
		}
	}
	return nil
}

// loadAvailabilityToggleChunkIDs returns the document's own rows whose
// availability follows the document status: source chunks (no compile_kwd) and
// final compiled products (a compile_kwd mapping to a non-wiki variant). Skipped:
// the wiki variant (wiki_page / wiki_section), whose per-document rows are
// staging for the dataset-level merge, retired PageIndex TOC chunks, and unknown-kwd rows such as the
// wiki_map_active state row or the legacy, KB-scoped wiki_page_graph blob.
func (s *DocumentService) loadAvailabilityToggleChunkIDs(ctx context.Context, indexName, datasetID, documentID string) ([]string, error) {
	ids := make([]string, 0)
	for offset := 0; ; offset += sourceChunkAvailabilityBatchSize {
		searchCtx, cancel := context.WithTimeout(ctx, cleanupBatchTimeout)
		result, err := s.docEngine.Search(searchCtx, &enginetypes.SearchRequest{
			IndexNames:                []string{indexName},
			KbIDs:                     []string{datasetID},
			Offset:                    offset,
			Limit:                     sourceChunkAvailabilityBatchSize,
			SelectFields:              []string{"id", "compile_kwd", "type_kwd", "toc_kwd"},
			IncludeCompilationMarkers: true,
			Filter:                    map[string]any{"doc_id": []string{documentID}},
		})
		cancel()
		if err != nil {
			return nil, err
		}
		if result == nil || len(result.Chunks) == 0 {
			break
		}
		for _, row := range result.Chunks {
			if enginetypes.IsNavigationRow(row) || enginetypes.IsRetiredPageIndexRow(row) {
				continue
			}
			if kwd := strings.TrimSpace(documentStoreString(row["compile_kwd"])); kwd != "" {
				variant, variantErr := knowledge_compile.KwdToVariant(kwd)
				if variantErr != nil || variant == kccommon.VariantWiki {
					continue
				}
			}
			if id := strings.TrimSpace(documentStoreString(row["id"])); id != "" {
				ids = append(ids, id)
			}
		}
		if int64(offset+len(result.Chunks)) >= result.Total {
			break
		}
	}
	return ids, nil
}

type noRefreshChunkDeleter interface {
	DeleteChunksNoRefresh(ctx context.Context, condition map[string]interface{}, baseName string, datasetID string) (int64, error)
}

type chunkIndexRefresher interface {
	RefreshChunkIndex(ctx context.Context, index string) error
}

func (s *DocumentService) loadSourceChunkIDs(ctx context.Context, indexName, datasetID, documentID string, includeUnavailable bool) ([]string, error) {
	ids := make([]string, 0)
	err := engine.WalkRows(ctx, s.docEngine, &enginetypes.SearchRequest{
		IndexNames:                []string{indexName},
		KbIDs:                     []string{datasetID},
		Limit:                     sourceChunkAvailabilityBatchSize,
		SelectFields:              []string{"id", "compile_kwd", "type_kwd"},
		IncludeCompilationMarkers: true,
		Filter:                    map[string]any{"doc_id": []string{documentID}},
		IncludeUnavailable:        includeUnavailable,
	}, func(page []map[string]interface{}) error {
		for _, row := range page {
			if enginetypes.IsNavigationRow(row) || enginetypes.IsCompilationRow(row) {
				continue
			}
			if id := strings.TrimSpace(documentStoreString(row["id"])); id != "" {
				ids = append(ids, id)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

func (s *DocumentService) deleteSourceChunks(ctx context.Context, indexName, datasetID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	noRefresh, hasNoRefresh := s.docEngine.(noRefreshChunkDeleter)
	refresher, hasRefresher := s.docEngine.(chunkIndexRefresher)
	multiBatch := len(ids) > sourceChunkAvailabilityBatchSize
	unflushed := false
	refreshUnflushed := func() error {
		if !unflushed || !hasRefresher {
			return nil
		}
		refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupBatchTimeout)
		defer cancel()
		return refresher.RefreshChunkIndex(refreshCtx, indexName)
	}
	for start := 0; start < len(ids); start += sourceChunkAvailabilityBatchSize {
		end := min(start+sourceChunkAvailabilityBatchSize, len(ids))
		batchCtx, cancel := context.WithTimeout(ctx, cleanupBatchTimeout)
		cond := map[string]any{
			"id":    ids[start:end],
			"kb_id": datasetID,
		}
		var err error
		if hasNoRefresh && multiBatch && (hasRefresher || end < len(ids)) {
			// Mark unflushed before dispatching: ES/OpenSearch delete_by_query
			// can partially delete chunks and still return a timeout/failure error.
			unflushed = true
			_, err = noRefresh.DeleteChunksNoRefresh(batchCtx, cond, indexName, datasetID)
		} else {
			_, err = s.docEngine.DeleteChunks(batchCtx, cond, indexName, datasetID)
		}
		cancel()
		if err != nil {
			if refreshErr := refreshUnflushed(); refreshErr != nil {
				common.Warn("document: failed to refresh index after partial chunk delete",
					zap.String("index", indexName), zap.Error(refreshErr))
			}
			return err
		}
	}
	return refreshUnflushed()
}

// deleteDocumentGeneratedChunks removes document-scoped compiler products
// without touching source chunks or dataset-level merged products.
func (s *DocumentService) deleteDocumentGeneratedChunks(ctx context.Context, tenantID, datasetID, documentID string) error {
	if s.docEngine == nil {
		return nil
	}
	batchCtx, cancel := context.WithTimeout(ctx, cleanupBatchTimeout)
	_, err := s.docEngine.DeleteChunks(batchCtx, map[string]any{
		"doc_id":        documentID,
		"kb_id":         datasetID,
		"available_int": 0,
	}, fmt.Sprintf("ragflow_%s", tenantID), datasetID)
	cancel()
	return err
}

func (s *DocumentService) markDocumentWikiDirty(ctx context.Context, tenantID, datasetID, documentID string, sourceVersion int64) {
	markCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if err := knowledge_compile.MarkWikiDocumentDirty(markCtx, tenantID, datasetID, documentID, nil, sourceVersion); err != nil {
		common.Warn("document mutation: failed to schedule Wiki refresh",
			zap.String("document_id", documentID), zap.Error(err))
	}
}

func documentStoreString(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []string:
		if len(typed) == 1 {
			return typed[0]
		}
	case []any:
		if len(typed) == 1 {
			if text, ok := typed[0].(string); ok {
				return text
			}
		}
	}
	return ""
}
