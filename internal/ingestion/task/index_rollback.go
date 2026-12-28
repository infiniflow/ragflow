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

package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"

	agentruntime "ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/ingestion/component"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/service/chunkversion"
)

const (
	indexRollbackKeyPrefix = "ragflow:ingestion:index-rollback:"
	indexRollbackTimeout   = 5 * time.Second
)

// pendingIndexRollback is the durable record of chunks an attempt is about to
// write. It lives in the ingestion KV (a required production dependency) and
// is saved before indexWriter.Write. If the attempt fails before its replacement
// is published, the next delivery replays the delete before it snapshots or
// writes. Once active MAP publication commits the replacement, the record is
// marked committed before the previous compiled generation is retired; replay
// then only clears it, so a failed clear or a later retirement error cannot
// delete the only remaining generation.
type pendingIndexRollback struct {
	TenantID       string   `json:"tenant_id"`
	DatasetID      string   `json:"dataset_id"`
	DocumentID     string   `json:"document_id"`
	DatasetVersion int64    `json:"dataset_version,omitempty"`
	ChunkIDs       []string `json:"chunk_ids"`
	Committed      bool     `json:"committed,omitempty"`
}

func (s *PipelineExecutor) pendingIndexRollbackKey() string {
	return indexRollbackKeyPrefix + s.taskCtx.Tenant.ID + ":" + s.taskCtx.Doc.KbID + ":" + s.taskCtx.Doc.ID
}

func (s *PipelineExecutor) hasPendingIndexRollbackStore() bool {
	return s != nil && s.deps != nil && s.deps.KV != nil && s.deps.KV.GetClient() != nil
}

func (s *PipelineExecutor) savePendingIndexRollback(ctx context.Context, record pendingIndexRollback) error {
	if !s.hasPendingIndexRollbackStore() {
		return errors.New("pending chunk rollback store is not configured")
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode pending chunk rollback: %w", err)
	}
	if !s.deps.KV.Set(ctx, s.pendingIndexRollbackKey(), string(raw), 0) {
		return errors.New("could not store pending chunk rollback")
	}
	return nil
}

func (s *PipelineExecutor) clearPendingIndexRollback(ctx context.Context) error {
	if !s.hasPendingIndexRollbackStore() {
		return nil
	}
	if !s.deps.KV.Delete(ctx, s.pendingIndexRollbackKey()) {
		return errors.New("could not clear pending chunk rollback")
	}
	return nil
}

func (s *PipelineExecutor) loadPendingIndexRollback(ctx context.Context) (*pendingIndexRollback, error) {
	if !s.hasPendingIndexRollbackStore() {
		return nil, nil
	}
	raw, err := s.deps.KV.Get(ctx, s.pendingIndexRollbackKey())
	if err != nil {
		return nil, err
	}
	if raw == "" {
		return nil, nil
	}
	var record pendingIndexRollback
	if err := json.Unmarshal([]byte(raw), &record); err != nil {
		return nil, fmt.Errorf("decode pending chunk rollback: %w", err)
	}
	if record.TenantID != s.taskCtx.Tenant.ID || record.DatasetID != s.taskCtx.Doc.KbID ||
		record.DocumentID != s.taskCtx.Doc.ID || len(record.ChunkIDs) == 0 {
		return nil, fmt.Errorf("pending chunk rollback does not match document %s", s.taskCtx.Doc.ID)
	}
	return &record, nil
}

// replayPendingIndexRollback finishes a rollback whose delete failed on an
// earlier delivery. The retry must not write over the failed attempt: until
// these rows are gone the previous document generation is not known, and a
// successful retry could complete with both chunk sets searchable. A committed
// record is different: its rows are the published replacement, so replay only
// releases the lingering record.
func (s *PipelineExecutor) replayPendingIndexRollback(ctx context.Context) error {
	record, err := s.loadPendingIndexRollback(ctx)
	if err != nil {
		return fmt.Errorf("load pending chunk rollback: %w", err)
	}
	if record == nil {
		return nil
	}
	if record.Committed {
		clearCtx, clearCancel := context.WithTimeout(context.WithoutCancel(ctx), indexRollbackTimeout)
		defer clearCancel()
		if err := s.clearPendingIndexRollback(clearCtx); err != nil {
			return fmt.Errorf("clear committed pending chunk rollback: %w", err)
		}
		return nil
	}
	if s.deps == nil || s.deps.Engine == nil {
		return errors.New("retry pending chunk rollback requires a document engine")
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), indexRollbackTimeout)
	defer cancel()
	if err := s.refreshRollbackIndex(cleanupCtx); err != nil {
		return fmt.Errorf("refresh index before retrying pending chunk rollback: %w", err)
	}
	if err := s.deleteRollbackChunks(cleanupCtx, *record); err != nil {
		return fmt.Errorf("retry pending chunk rollback: %w", err)
	}
	s.recordIndexRollbackTombstones(cleanupCtx, record.DatasetVersion, record.ChunkIDs)
	clearCtx, clearCancel := context.WithTimeout(context.WithoutCancel(ctx), indexRollbackTimeout)
	defer clearCancel()
	if err := s.clearPendingIndexRollback(clearCtx); err != nil {
		return fmt.Errorf("clear pending chunk rollback: %w", err)
	}
	return nil
}

// documentChunkIDs lists the rows that exist before this attempt writes. The
// rollback uses them to leave an existing chunk alone when the failed attempt
// happened to reuse its ID: chunk IDs are not unique to one run, and deleting
// every ID the attempt sent would remove the previous document generation too.
func (s *PipelineExecutor) documentChunkIDs(ctx context.Context) (map[string]struct{}, error) {
	ids := make(map[string]struct{})
	if s == nil || s.deps == nil || s.deps.Engine == nil {
		return ids, nil
	}
	// Pin one sort order for the whole enumeration: OpenSearch serves offset
	// pages in its default order and switches to search_after with an id sort
	// past max_result_window. Without an explicit order a row can be seen twice
	// and another missed across that handoff, and this snapshot authorizes
	// deletion. Elasticsearch scroll and Infinity walks ignore OrderBy.
	err := engine.WalkRows(ctx, s.deps.Engine, &enginetypes.SearchRequest{
		IndexNames:         []string{s.indexWriter.baseName},
		KbIDs:              []string{s.taskCtx.Doc.KbID},
		IncludeUnavailable: true,
		SelectFields:       []string{"id"},
		Filter:             map[string]any{"doc_id": []string{s.taskCtx.Doc.ID}},
		OrderBy:            (&enginetypes.OrderByExpr{}).Asc("id"),
	}, func(rows []map[string]any) error {
		for _, row := range rows {
			if id := common.FirstEngineString(row["id"]); id != "" {
				ids[id] = struct{}{}
			}
		}
		return nil
	})
	if errors.Is(err, enginetypes.ErrIndexNotFound) {
		return ids, nil
	}
	if err != nil {
		return nil, err
	}
	return ids, nil
}

func newIndexedChunkIDs(written []map[string]any, prior map[string]struct{}) []string {
	all := writtenChunkIDs(written)
	ids := make([]string, 0, len(all))
	for _, id := range all {
		if _, existed := prior[id]; existed {
			continue
		}
		ids = append(ids, id)
	}
	return ids
}

// beginIndexWriteRollback records the IDs this attempt would introduce before
// the engine write. A failure to persist the intent aborts the attempt before
// any row is written: without a durable record a later cleanup failure could
// leave rows nobody knows to remove.
func (s *PipelineExecutor) beginIndexWriteRollback(ctx context.Context, written []map[string]any, prior map[string]struct{}) (*pendingIndexRollback, error) {
	ids := newIndexedChunkIDs(written, prior)
	if len(ids) == 0 || !s.hasPendingIndexRollbackStore() {
		return nil, nil
	}
	record := &pendingIndexRollback{
		TenantID:   s.taskCtx.Tenant.ID,
		DatasetID:  s.taskCtx.Doc.KbID,
		DocumentID: s.taskCtx.Doc.ID,
		ChunkIDs:   ids,
	}
	saveCtx, cancel := context.WithTimeout(ctx, indexRollbackTimeout)
	defer cancel()
	if err := s.savePendingIndexRollback(saveCtx, *record); err != nil {
		return nil, fmt.Errorf("persist rollback intent before indexing: %w", err)
	}
	return record, nil
}

// markIndexWriteRollbackCommitted persists the decision that the rows written
// by this attempt are the document's published generation. It runs before any
// previous compiled products are retired: if this write fails, the previous
// generation is still intact and the caller can roll the new rows back. Once it
// succeeds, a later failure (including a failed clear) must never replay the
// deletion of these rows.
func (s *PipelineExecutor) markIndexWriteRollbackCommitted(ctx context.Context, intent *pendingIndexRollback) error {
	if intent == nil {
		return nil
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), indexRollbackTimeout)
	defer cancel()
	intent.Committed = true
	if err := s.savePendingIndexRollback(saveCtx, *intent); err != nil {
		intent.Committed = false
		return fmt.Errorf("persist committed index write rollback: %w", err)
	}
	return nil
}

// clearIndexWriteRollback releases a committed intent. If the delete fails, the
// committed record remains and replay only retries that delete; the new rows
// stay in the index.
func (s *PipelineExecutor) clearIndexWriteRollback(ctx context.Context, intent *pendingIndexRollback) error {
	if intent == nil {
		return nil
	}
	clearCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), indexRollbackTimeout)
	defer cancel()
	if err := s.clearPendingIndexRollback(clearCtx); err != nil {
		return fmt.Errorf("clear committed index write rollback: %w", err)
	}
	return nil
}

// refreshRollbackIndex makes rows acknowledged by no-refresh batches visible
// before delete-by-query and image-owner reads. Without it a delete can return
// without seeing the rows, which would let a retry record an empty cleanup as
// complete. Engines without a refresh hook and test doubles are a no-op.
func (s *PipelineExecutor) refreshRollbackIndex(ctx context.Context) error {
	if s == nil || s.deps == nil || s.deps.Engine == nil {
		return nil
	}
	return chunkversion.RefreshImageOwners(ctx, s.deps.Engine, s.indexWriter.baseName)
}

func (s *PipelineExecutor) rollbackIndexWrite(ctx context.Context, written []map[string]any, prior map[string]struct{}, intent *pendingIndexRollback, cause error) error {
	ids := newIndexedChunkIDs(written, prior)
	if intent != nil && len(ids) > 0 {
		// recordParseBaseline reserves the run's version during the write, after
		// the intent was stored. Persist it before cleanup so a rollback whose
		// delete fails still knows which tombstones to replay.
		if version := s.historyAnchor.Version(); version != intent.DatasetVersion {
			intent.DatasetVersion = version
			saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), indexRollbackTimeout)
			if err := s.savePendingIndexRollback(saveCtx, *intent); err != nil {
				common.Warn("Ingestion: could not store the rollback record version",
					zap.String("document_id", s.taskCtx.Doc.ID),
					zap.Error(err))
			}
			cancel()
		}
	}
	if cleanupErr := s.compensateWrittenChunks(ctx, written, prior, intent); cleanupErr != nil {
		component.ImageUploadRunFromContext(ctx).DeferSettlement()
		return fmt.Errorf("%w; compensate partial index write: %v", cause, cleanupErr)
	}
	return cause
}

func (s *PipelineExecutor) compensateWrittenChunks(ctx context.Context, written []map[string]any, prior map[string]struct{}, intent *pendingIndexRollback) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), indexRollbackTimeout)
	defer cancel()
	// Refresh before the empty-id return too: an earlier no-refresh batch may
	// have overwritten an existing row before a later batch failed, and the
	// deferred image settlement must see the current owners.
	if err := s.refreshRollbackIndex(cleanupCtx); err != nil {
		return fmt.Errorf("refresh index before chunk rollback: %w", err)
	}
	ids := newIndexedChunkIDs(written, prior)
	if len(ids) == 0 {
		return nil
	}
	if s.deleteChunksFunc == nil {
		return errors.New("chunk rollback requires a chunk deleter")
	}
	record := pendingIndexRollback{
		TenantID:       s.taskCtx.Tenant.ID,
		DatasetID:      s.taskCtx.Doc.KbID,
		DocumentID:     s.taskCtx.Doc.ID,
		DatasetVersion: s.historyAnchor.Version(),
		ChunkIDs:       ids,
	}
	if intent != nil {
		record = *intent
		record.ChunkIDs = ids
	}
	if err := s.deleteRollbackChunks(cleanupCtx, record); err != nil {
		return err
	}
	s.recordIndexRollbackTombstones(cleanupCtx, record.DatasetVersion, ids)
	if intent != nil {
		clearCtx, clearCancel := context.WithTimeout(context.WithoutCancel(ctx), indexRollbackTimeout)
		defer clearCancel()
		if err := s.clearPendingIndexRollback(clearCtx); err != nil {
			return err
		}
	}
	return nil
}

func (s *PipelineExecutor) deleteRollbackChunks(ctx context.Context, record pendingIndexRollback) error {
	if s.deleteChunksFunc == nil {
		return errors.New("chunk rollback requires a chunk deleter")
	}
	started := time.Now()
	finish := agentruntime.TrackIO(ctx, "Indexer", "Delete partial write", fmt.Sprintf("count=%d", len(record.ChunkIDs)))
	_, err := s.deleteChunksFunc(
		ctx,
		map[string]any{"id": record.ChunkIDs, "kb_id": record.DatasetID},
		fmt.Sprintf("ragflow_%s", record.TenantID),
		record.DatasetID,
	)
	finish()
	message := fmt.Sprintf("Delete partial write | count=%d elapsed=%s", len(record.ChunkIDs), time.Since(started).Round(time.Millisecond))
	if err != nil {
		message += " error=" + kccommon.CompactError(err)
	}
	agentruntime.ReportIOProgress(ctx, "Indexer", message)
	return err
}

func (s *PipelineExecutor) recordIndexRollbackTombstones(ctx context.Context, datasetVersion int64, ids []string) {
	if s == nil || s.deps == nil || s.deps.DB == nil || datasetVersion <= 0 || len(ids) == 0 {
		return
	}
	// A failed batch already recorded its parse baselines. The tombstones
	// cancel exactly the newly introduced chunks the rollback removed, at the
	// number the run already reserved for those baselines: a run that fails
	// must not take a dataset version of its own, and a later successful parse
	// revives a chunk past its tombstone. Existing IDs were left in place, so
	// they are not tombstoned.
	historyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), indexRollbackTimeout)
	defer cancel()
	if err := chunkversion.AppendTombstones(historyCtx, s.deps.DB, s.taskCtx.Doc.KbID, s.taskCtx.Doc.ID, datasetVersion, ids, ""); err != nil {
		common.Warn("Ingestion: failed to record the chunks a failed index write cancelled",
			zap.String("dataset_id", s.taskCtx.Doc.KbID),
			zap.String("document_id", s.taskCtx.Doc.ID),
			zap.Int64("dataset_version", datasetVersion),
			zap.Error(err))
	}
}
