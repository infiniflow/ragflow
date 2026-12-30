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

package component

import (
	"context"
	"encoding/binary"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/engine/kvrocks"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/ingestion/chunkcache"
)

// Values contain a format tag, a little-endian dimension and the original
// float64 bits. The dimension also detects truncated values without a title.
const embeddingFormat = "EMB1"

func validateEmbedding(vector []float64) error {
	if len(vector) == 0 {
		return fmt.Errorf("empty embedding vector")
	}
	for _, v := range vector {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("non-finite embedding vector")
		}
	}
	return nil
}

func encodeEmbedding(vector []float64) []byte {
	data := make([]byte, 8+8*len(vector))
	copy(data, embeddingFormat)
	binary.LittleEndian.PutUint32(data[4:], uint32(len(vector)))
	for i, v := range vector {
		binary.LittleEndian.PutUint64(data[8+i*8:], math.Float64bits(v))
	}
	return data
}

func decodeEmbedding(value string, expectedDim int) ([]float64, error) {
	if len(value) < 16 || !strings.HasPrefix(value, embeddingFormat) {
		return nil, fmt.Errorf("invalid cached embedding header")
	}
	data := []byte(value)
	dim := int(binary.LittleEndian.Uint32(data[4:]))
	if dim != (len(data)-8)/8 || len(data)%8 != 0 || (expectedDim > 0 && dim != expectedDim) {
		return nil, fmt.Errorf("invalid cached embedding size")
	}
	vector := make([]float64, dim)
	for i := range vector {
		v := math.Float64frombits(binary.LittleEndian.Uint64(data[8+i*8:]))
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("non-finite cached embedding")
		}
		vector[i] = v
	}
	return vector, nil
}

type indexEmbeddingsKey struct{}

// IndexEmbeddings belongs to a single document run. The terminal Tokenizer
// and index writer share row order, with synthetic parents appended last.
// Keep the exact trimmed strings passed to Encode. The index writer no longer
// has the original fields (e.g. summary and embedding_text) to reconstruct them.
type IndexEmbeddings struct {
	client         *kvrocks.Client
	inputs         []embeddingInput
	embedder       Embedder
	batchSize      int
	title          []float64
	weight         float64
	recoveryTokens int
}

// RecoveryTokens reports model usage incurred after the tokenizer finished.
func (refs *IndexEmbeddings) RecoveryTokens() int {
	if refs == nil {
		return 0
	}
	return refs.recoveryTokens
}

// WithIndexEmbeddings lets the terminal tokenizer stage vectors for this writer.
func WithIndexEmbeddings(ctx context.Context, client *kvrocks.Client) (context.Context, *IndexEmbeddings) {
	if client == nil || client.GetClient() == nil {
		return ctx, nil
	}
	refs := &IndexEmbeddings{client: client}
	return context.WithValue(ctx, indexEmbeddingsKey{}, refs), refs
}

func indexEmbeddings(ctx context.Context) *IndexEmbeddings {
	refs, _ := ctx.Value(indexEmbeddingsKey{}).(*IndexEmbeddings)
	return refs
}

func (refs *IndexEmbeddings) has(i int) bool {
	return refs != nil && i < len(refs.inputs) && refs.inputs[i].key != ""
}

// A pipelined TTL checks existence without transferring vectors. Renew only
// entries in their last hour so a long run can still read them at index time.
func (refs *IndexEmbeddings) probe(ctx context.Context, inputs []embeddingInput) ([]embeddingInput, error) {
	ttls := make([]*redis.DurationCmd, len(inputs))
	pipe := refs.client.GetClient().Pipeline()
	for i, input := range inputs {
		if input.key != "" {
			ttls[i] = pipe.TTL(ctx, input.key)
		}
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, fmt.Errorf("probe embedding cache: %w", err)
	}
	renewals := make(map[int]*redis.BoolCmd)
	for i, ttl := range ttls {
		if ttl != nil && ttl.Val() >= 0 && ttl.Val() <= time.Hour {
			renewals[i] = pipe.Expire(ctx, inputs[i].key, chunkcache.TTL)
		}
	}
	if len(renewals) > 0 {
		if _, err := pipe.Exec(ctx); err != nil {
			return nil, fmt.Errorf("renew embedding cache: %w", err)
		}
	}
	misses := inputs[:0]
	for i, ttl := range ttls {
		// A key can expire between TTL and EXPIRE.
		renewed := renewals[i]
		if ttl == nil || ttl.Val() == -2 || (renewed != nil && !renewed.Val()) {
			misses = append(misses, inputs[i])
		}
	}
	return misses, nil
}

func (refs *IndexEmbeddings) save(ctx context.Context, inputs []embeddingInput, results []EmbeddingResult) error {
	pipe := refs.client.GetClient().Pipeline()
	for i, input := range inputs {
		if input.key != "" {
			pipe.Set(ctx, input.key, encodeEmbedding(results[i].Vector), chunkcache.TTL)
		}
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("save embedding batch: %w", err)
	}
	return nil
}

// loadVectors resolves each distinct key once. A failed read stops the batch;
// only a successful MGET can identify individual missing or corrupt values.
func (refs *IndexEmbeddings) loadVectors(ctx context.Context, inputs []embeddingInput) (map[string][]float64, error) {
	vectors := make(map[string][]float64, len(inputs))
	keys := make([]string, 0, len(inputs))
	unique := make([]embeddingInput, 0, len(inputs))
	for _, input := range inputs {
		if _, seen := vectors[input.key]; input.key == "" || seen {
			continue
		}
		vectors[input.key] = nil
		keys = append(keys, input.key)
		unique = append(unique, input)
	}
	if len(keys) == 0 {
		return nil, nil
	}
	values, err := refs.client.GetClient().MGet(ctx, keys...).Result()
	if err != nil {
		return nil, fmt.Errorf("load embedding batch: %w", err)
	}
	if len(values) != len(keys) {
		return nil, fmt.Errorf("MGET returned %d values for %d keys", len(values), len(keys))
	}
	missing := unique[:0]
	invalid := 0
	for i, input := range unique {
		raw, _ := values[i].(string)
		vector, err := decodeEmbedding(raw, len(refs.title))
		if err != nil {
			if values[i] != nil {
				invalid++
			}
			missing = append(missing, input)
			continue
		}
		vectors[input.key] = vector
	}
	if len(missing) > 0 {
		if err := refs.repairVectors(ctx, missing, vectors, invalid); err != nil {
			return nil, err
		}
	}
	// Weight only after saving the raw content, once per distinct key.
	if refs.title != nil {
		for _, vector := range vectors {
			if err := weightEmbedding(vector, refs.title, refs.weight); err != nil {
				return nil, err
			}
		}
	}
	return vectors, nil
}

func (refs *IndexEmbeddings) repairVectors(ctx context.Context, missing []embeddingInput, vectors map[string][]float64, invalid int) error {
	before := refs.recoveryTokens
	for batch := range slices.Chunk(missing, refs.batchSize) {
		results, tokens, err := encodeEmbeddingBatch(ctx, refs.embedder, batch, refs.title)
		if err != nil {
			return fmt.Errorf("repair embedding batch: %w", err)
		}
		refs.recoveryTokens += tokens
		if err := refs.save(ctx, batch, results); err != nil {
			return err
		}
		for i, input := range batch {
			vectors[input.key] = slices.Clone(results[i].Vector)
		}
	}
	common.InfoCtx(ctx, "Repaired cached embeddings", zap.Int("missing", len(missing)-invalid),
		zap.Int("invalid", invalid), zap.Int("tokens", refs.recoveryTokens-before))
	return nil
}

// LoadBatch materializes only the rows that need a cached vector. Shallow
// copies keep the batch's vectors out of the document retained for rollback.
func (refs *IndexEmbeddings) LoadBatch(ctx context.Context, start int, rows []map[string]any) ([]map[string]any, error) {
	if refs == nil || start >= len(refs.inputs) {
		return rows, nil
	}
	inputs := refs.inputs[start:min(start+len(rows), len(refs.inputs))]
	vectors, err := refs.loadVectors(ctx, inputs)
	if err != nil {
		return nil, err
	}
	if len(vectors) == 0 {
		return rows, nil
	}
	batch := slices.Clone(rows)
	for i, input := range inputs {
		if input.key == "" {
			continue
		}
		// Wiki staging snapshots consume the original row after all writes.
		if !enginetypes.IsWikiStagingRow(rows[i]) {
			batch[i] = maps.Clone(rows[i])
		}
		common.PutVectorColumn(batch[i], vectors[input.key])
	}
	return batch, nil
}
