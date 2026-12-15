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
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/ingestion/vectorstage"

	"go.uber.org/zap"
)

const (
	chunkInsertAttempts       = 3
	chunkInsertRetryBaseDelay = 100 * time.Millisecond
	chunkRollbackBatchSize    = 4096
)

// InsertFunc is the signature of the chunk insertion backend (e.g. engine.InsertChunks).
type InsertFunc func(ctx context.Context, chunks []map[string]any, baseName, datasetID string) ([]string, error)

// chunkIndexWriter writes chunks in batches and rolls back partial writes.
type chunkIndexWriter struct {
	insertFunc      InsertFunc
	finalInsertFunc InsertFunc
	deleteFunc      DeleteChunksFunc
	rollbackIndex   chunkRollbackIndex
	baseName        string
	datasetID       string
	bulkSize        int
}

// newChunkIndexWriter creates a chunkIndexWriter. When bulkSize is <= 0 the
// entire chunk slice is sent in one call.
func newChunkIndexWriter(
	insertFunc InsertFunc,
	baseName string,
	datasetID string,
	bulkSize int,
) *chunkIndexWriter {
	return &chunkIndexWriter{
		insertFunc:      insertFunc,
		finalInsertFunc: insertFunc,
		baseName:        baseName,
		datasetID:       datasetID,
		bulkSize:        bulkSize,
	}
}

func (w *chunkIndexWriter) withFinalInsertFunc(insertFunc InsertFunc) *chunkIndexWriter {
	w.finalInsertFunc = insertFunc
	return w
}

// validateStagedRows checks that source chunks still match the tokenizer positions.
func validateStagedRows(rows []map[string]any, count int) error {
	if len(rows) != count {
		return fmt.Errorf("vector staging: got %d rows for %d positions", len(rows), count)
	}
	for i, row := range rows {
		// ChunkDoc.ToMap decodes JSON numbers as float64. Never truncate a
		// fractional position to an apparently valid index.
		if pos := row["chunk_order_int"]; pos != i && pos != float64(i) {
			return fmt.Errorf("vector staging: unexpected chunk order at row %d", i)
		}
	}
	return nil
}

// loadVectorBatch attaches vectors only to the batch copy shared by retries,
// not to the full document retained by the executor.
func loadVectorBatch(ctx context.Context, stage *vectorstage.Run, start int, rows []map[string]any) ([]map[string]any, error) {
	vectors, err := stage.Load(ctx, start, len(rows))
	if err != nil {
		return nil, fmt.Errorf("load batch at %d: %w", start, err)
	}
	if len(vectors) == 0 {
		return rows, nil
	}
	batch := slices.Clone(rows)
	for j, vec := range vectors {
		if vec != nil {
			batch[j] = maps.Clone(rows[j])
			common.PutVectorColumn(batch[j], vec)
		}
	}
	return batch, nil
}

// Write returns the end of the last batch sent to the engine. A failed insert
// may have partially succeeded; a failed read cannot have written anything.
func (w *chunkIndexWriter) Write(ctx context.Context, chunks []map[string]any, stage *vectorstage.Run) (int, error) {
	stagedRows := stage.Rows()
	if stagedRows > 0 {
		// Recheck after index preparation, before sending any batch. Parents
		// follow the source rows; a shortened slice must fail validation.
		source := chunks[:min(stagedRows, len(chunks))]
		if err := validateStagedRows(source, stagedRows); err != nil {
			return 0, err
		}
	}
	if len(chunks) == 0 {
		_, err := w.insertFunc(ctx, chunks, w.baseName, w.datasetID)
		return 0, err
	}
	bulkSize := w.bulkSize
	if bulkSize <= 0 {
		bulkSize = len(chunks)
	}
	for start := 0; start < len(chunks); start += bulkSize {
		end := min(start+bulkSize, len(chunks))
		if err := ctx.Err(); err != nil {
			return start, err
		}
		insert := w.insertFunc
		if end == len(chunks) && w.finalInsertFunc != nil {
			insert = w.finalInsertFunc
		}
		batch := chunks[start:end]
		var err error
		if stagedRows > 0 {
			batch, err = loadVectorBatch(ctx, stage, start, batch)
			if err != nil {
				return start, err
			}
			// A successful MGET can race cancellation; no insert was attempted yet.
			if err := ctx.Err(); err != nil {
				return start, err
			}
		}
		for attempt := 1; attempt <= chunkInsertAttempts; attempt++ {
			_, err = insert(ctx, batch, w.baseName, w.datasetID)
			if err == nil {
				break
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return end, ctxErr
			}
			if attempt == chunkInsertAttempts {
				continue
			}

			delay := chunkInsertRetryBaseDelay << (attempt - 1)
			common.Warn("retrying chunk index write",
				zap.Int("batch_start", start),
				zap.Int("batch_end", end),
				zap.Int("attempt", attempt+1),
				zap.Int("max_attempts", chunkInsertAttempts),
				zap.Duration("delay", delay),
				zap.Error(err),
			)
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return end, ctx.Err()
			case <-timer.C:
			}
		}
		if err != nil {
			return end, fmt.Errorf("insert chunk batch %d-%d after %d attempts: %w", start, end, chunkInsertAttempts, err)
		}
	}
	return len(chunks), nil
}

// A delete-by-query cannot see no-refresh writes until a refresh has run.
type chunkRollbackIndex interface {
	RefreshChunkIndex(ctx context.Context, indexName string) error
	MissingChunkIDs(ctx context.Context, indexName string, ids []string) ([]string, error)
}

// rollback reports confirmed removals per page, even if another page fails.
func (w *chunkIndexWriter) rollback(ctx context.Context, ids []string, staged bool, onRemoved func([]string)) error {
	ctx = context.WithoutCancel(ctx)
	var errs []error
	pageSize := len(ids)
	if staged {
		// A missed final insert also misses its refresh. Even if refreshing
		// fails, give deletion of already visible rows a fresh budget.
		if w.rollbackIndex != nil {
			refreshCtx, cancel := context.WithTimeout(ctx, runStateCleanupTimeout)
			if err := w.rollbackIndex.RefreshChunkIndex(refreshCtx, w.baseName); err != nil {
				errs = append(errs, fmt.Errorf("refresh before rollback: %w", err))
			}
			cancel()
		}
		// Keep the terms query bounded even for very large documents.
		pageSize = chunkRollbackBatchSize
	}
	pageNum := 0
	for page := range slices.Chunk(ids, pageSize) {
		pageNum++
		deleteCtx, cancel := context.WithTimeout(ctx, runStateCleanupTimeout)
		deleted, err := w.deleteFunc(deleteCtx, map[string]any{"id": page, "kb_id": w.datasetID}, w.baseName, w.datasetID)
		cancel()
		countMismatch := deleted != int64(len(page))
		removed := page
		if err != nil {
			if staged {
				err = fmt.Errorf("delete rollback page %d: %w", pageNum, err)
			}
			errs = append(errs, err)
			if onRemoved == nil {
				continue // No history to reconcile after a failed delete.
			}
			removed = nil
		} else if staged && countMismatch && w.rollbackIndex == nil {
			// A count alone cannot tell us which IDs are safe to tombstone.
			errs = append(errs, fmt.Errorf("rollback page %d unconfirmed: deleted %d of %d chunks", pageNum, deleted, len(page)))
			continue
		}
		// A short count can mean either an insert never landed or an
		// unpublished row survived. Only a realtime lookup distinguishes them.
		if staged && w.rollbackIndex != nil && (err != nil || countMismatch) {
			checkCtx, cancel := context.WithTimeout(ctx, runStateCleanupTimeout)
			var checkErr error
			removed, checkErr = w.rollbackIndex.MissingChunkIDs(checkCtx, w.baseName, page)
			cancel()
			if checkErr != nil {
				errs = append(errs, fmt.Errorf("verify rollback page %d: %w", pageNum, checkErr))
			} else if err == nil && len(removed) < len(page) {
				errs = append(errs, fmt.Errorf("rollback page %d: %d of %d chunks still present", pageNum, len(page)-len(removed), len(page)))
			}
		}
		if onRemoved != nil && len(removed) > 0 {
			onRemoved(removed)
		}
	}
	return errors.Join(errs...)
}
