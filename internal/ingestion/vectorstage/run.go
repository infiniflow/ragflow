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

// Package vectorstage holds the hand-off between one terminal Tokenizer and
// the index writer. It is not the best-effort, reusable content cache: once a
// vector is staged, a failed read must fail the write.
package vectorstage

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	writeBatchSize  = 32
	deleteBatchSize = 512
	vectorTTL       = 24 * time.Hour
)

// A reference is kept out of the canvas payload and the index. Position, not
// chunk ID, is the identity: IDs may repeat or be assigned only at index time.
type reference struct {
	dim      int
	checksum uint64
}

// Run has a single producer, then a single reader. It is never shared across
// attempts, including concurrent retries of the same document.
type Run struct {
	client  *redis.Client
	prefix  string
	refs    []reference
	pending redis.Pipeliner
}

// NewClient creates one pool for all staged runs of an ingestor. Unlike the
// shared Kvrocks client, its socket I/O must honor the caller's deadline even
// when acquiring a connection has already consumed part of the budget.
func NewClient(opts *redis.Options) *redis.Client {
	stage := *opts
	stage.ContextTimeoutEnabled = true
	// A live client's processor already has its own push handlers registered.
	stage.PushNotificationProcessor = nil
	return redis.NewClient(&stage)
}

// New creates an isolated staging area for one ingestion attempt.
func New(client *redis.Client) *Run {
	return &Run{client: client, prefix: "ingest:vec:" + uuid.NewString() + ":"}
}

func (r *Run) key(i int) string { return r.prefix + strconv.Itoa(i) }

// Begin reserves one position per tokenizer row, including skipped rows.
func (r *Run) Begin(rows int) error {
	if r.refs != nil {
		return fmt.Errorf("vector staging: multiple tokenizer outputs in one run")
	}
	r.refs = make([]reference, rows)
	r.pending = r.client.Pipeline()
	return nil
}

// Rows returns the number of tokenizer rows, or zero for a nil or unused run.
func (r *Run) Rows() int {
	if r == nil {
		return 0
	}
	return len(r.refs)
}

// Has reports whether this position produced a vector. Skipped rows and
// parents appended after tokenization have no entry.
func (r *Run) Has(i int) bool {
	return i >= 0 && i < len(r.refs) && r.refs[i].dim > 0
}

// Put encodes exactly the float64 values the inline path would have exported.
// Record the key before Exec: even a failed pipeline can have written a prefix.
func (r *Run) Put(ctx context.Context, i int, vec []float64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if i < 0 || i >= len(r.refs) || r.Has(i) {
		return fmt.Errorf("vector staging: invalid or duplicate row %d", i)
	}
	if len(vec) == 0 {
		return fmt.Errorf("vector staging: empty vector at row %d", i)
	}
	buf := make([]byte, len(vec)*8)
	for j, v := range vec {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("vector staging: non-finite value at row %d", i)
		}
		binary.LittleEndian.PutUint64(buf[j*8:], math.Float64bits(v))
	}
	r.refs[i] = reference{dim: len(vec), checksum: xxhash.Sum64(buf)}
	r.pending.Set(ctx, r.key(i), buf, vectorTTL)
	if r.pending.Len() >= writeBatchSize {
		return r.Flush(ctx)
	}
	return nil
}

// Flush writes any vectors queued by Put to the staging store.
func (r *Run) Flush(ctx context.Context) error {
	if _, err := r.pending.Exec(ctx); err != nil {
		return fmt.Errorf("vector staging: write to Kvrocks: %w", err)
	}
	return nil
}

// Load reads just the requested range. A nil vector denotes a skipped row
// or a parent appended after tokenization.
func (r *Run) Load(ctx context.Context, start, count int) ([][]float64, error) {
	var keys []string
	for j := range count {
		if r.Has(start + j) {
			keys = append(keys, r.key(start+j))
		}
	}
	if len(keys) == 0 {
		return nil, nil
	}
	values, err := r.client.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, fmt.Errorf("vector staging: read from Kvrocks: %w", err)
	}
	if len(values) != len(keys) {
		return nil, fmt.Errorf("vector staging: got %d values for %d keys", len(values), len(keys))
	}
	batch := make([][]float64, count)
	for j := range count {
		i := start + j
		if !r.Has(i) {
			continue
		}
		ref := r.refs[i]
		raw, ok := values[0].(string)
		values = values[1:]
		if !ok || len(raw) != ref.dim*8 || xxhash.Sum64String(raw) != ref.checksum {
			return nil, fmt.Errorf("vector staging: missing or corrupt vector at row %d", i)
		}
		data := []byte(raw)
		vec := make([]float64, ref.dim)
		for k := range vec {
			vec[k] = math.Float64frombits(binary.LittleEndian.Uint64(data[k*8 : k*8+8]))
		}
		batch[j] = vec
	}
	return batch, nil
}

// Cleanup never scans the store or touches another run's keys. SET's TTL is
// the backstop for a process crash, timeout or unavailable store.
func (r *Run) Cleanup(ctx context.Context) error {
	keys := make([]string, 0, min(len(r.refs), deleteBatchSize))
	for start := 0; start < len(r.refs); start += deleteBatchSize {
		keys = keys[:0]
		for i := start; i < min(start+deleteBatchSize, len(r.refs)); i++ {
			if r.Has(i) {
				keys = append(keys, r.key(i))
			}
		}
		if len(keys) == 0 {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.client.Del(ctx, keys...).Err(); err != nil {
			return err
		}
	}
	return nil
}
