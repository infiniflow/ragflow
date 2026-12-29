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
	submitted := 0
	bulkSize := w.bulkSize
	if bulkSize <= 0 {
		bulkSize = len(chunks)
	}
	for b := 0; b < len(chunks); b += bulkSize {
		end := b + bulkSize
		if end > len(chunks) {
			end = len(chunks)
		}
		if err := ctx.Err(); err != nil {
			return submitted, err
		}
		insert := w.insertFunc
		if end == len(chunks) && w.finalInsertFunc != nil {
			insert = w.finalInsertFunc
		}
		batch, err := w.embeddings.LoadBatch(ctx, b, chunks[b:end])
		if err != nil {
			return submitted, fmt.Errorf("load chunk batch %d-%d: %w", b, end, err)
		}
		if err := ctx.Err(); err != nil {
			return submitted, err
		}
		submitted = end
		for attempt := 1; attempt <= chunkInsertAttempts; attempt++ {
			_, err = insert(ctx, batch, w.baseName, w.datasetID)
			if err == nil {
				break
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return submitted, ctxErr
			}
			if attempt == chunkInsertAttempts {
				continue
			}

			delay := chunkInsertRetryBaseDelay << (attempt - 1)
			common.Warn("retrying chunk index write",
				zap.Int("batch_start", b),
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
				return submitted, ctx.Err()
			case <-timer.C:
			}
		}
		if err != nil {
			return submitted, fmt.Errorf("insert chunk batch %d-%d after %d attempts: %w", b, end, chunkInsertAttempts, err)
		}
	}
	return submitted, nil
}
