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
	"time"

	"ragflow/internal/common"
	"ragflow/internal/ingestion/component"

	"go.uber.org/zap"
)

const (
	chunkInsertAttempts       = 3
	chunkInsertRetryBaseDelay = 100 * time.Millisecond
)

// InsertFunc is the signature of the chunk insertion backend (e.g. engine.InsertChunks).
type InsertFunc func(ctx context.Context, chunks []map[string]any, baseName, datasetID string) ([]string, error)

// chunkIndexWriter batches chunks and writes them to the search engine in
// bulkSize-sized batches.
type chunkIndexWriter struct {
	insertFunc      InsertFunc
	finalInsertFunc InsertFunc
	baseName        string
	datasetID       string
	bulkSize        int
	embeddings      *component.IndexEmbeddings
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

// Write returns the number of rows submitted to the backend, including a
// possibly partial last insert. Rollback must skip rows we failed to load.
func (w *chunkIndexWriter) Write(ctx context.Context, chunks []map[string]any) (int, error) {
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
		batch, err := w.embeddings.LoadBatch(ctx, start, chunks[start:end])
		if err != nil {
			return start, fmt.Errorf("load chunk batch %d-%d: %w", start, end, err)
		}
		if err := ctx.Err(); err != nil {
			return start, err
		}
		insert := w.insertFunc
		if end == len(chunks) && w.finalInsertFunc != nil {
			insert = w.finalInsertFunc
		}
		if err := w.insertBatch(ctx, insert, start, batch); err != nil {
			return end, err
		}
	}
	return len(chunks), nil
}

// Retry the same materialized batch without fetching its vectors again.
func (w *chunkIndexWriter) insertBatch(ctx context.Context, insert InsertFunc, start int, batch []map[string]any) error {
	end := start + len(batch)
	for attempt := 1; ; attempt++ {
		_, err := insert(ctx, batch, w.baseName, w.datasetID)
		if err == nil {
			return nil
		}
		// A baseline failure happens after the engine insert already succeeded
		// and its own history retries were spent: do not re-upsert the engine
		// batch. Preserve cancellation so the task is stopped.
		var baselineErr *parseBaselineError
		if errors.As(err, &baselineErr) {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return fmt.Errorf("insert chunk batch %d-%d canceled: %w", start, end, errors.Join(ctxErr, err))
			}
			return fmt.Errorf("insert chunk batch %d-%d: %w", start, end, err)
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if attempt == chunkInsertAttempts {
			return fmt.Errorf("insert chunk batch %d-%d after %d attempts: %w", start, end, attempt, err)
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
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}
