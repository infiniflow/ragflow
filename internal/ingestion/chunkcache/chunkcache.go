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

// Package chunkcache owns the per-chunk result cache shared by the ingestion
// components that call an expensive external model (Extractor → chat LLM,
// Tokenizer → embedding model) and by Parser for normalized parser output.
//
// Why it exists: the pipeline checkpoints only after the Parser, so a resumed
// task re-executes every stage after it. That is affordable only if the
// expensive per-chunk work is memoised, which is what this cache does — a
// resumed run re-walks the same chunks, hits the cache, and issues no model
// calls.
//
// Entries are reusable across tasks and reparses: a parser output or a
// per-chunk model result keyed by stable content/config identity must survive
// a cancelled task's cleanup and a successful task's persist. Lifetime is
// bounded by TTL only; callers must not record these entries on a task
// manifest because task cleanup owns only run-scoped media state.
package chunkcache

import (
	"context"
	"fmt"
	"time"

	"github.com/cespare/xxhash/v2"

	"ragflow/internal/engine/kvrocks"
)

// TTL bounds how long a cached per-chunk result stays useful. It matches the
// pipeline checkpoint TTL on purpose: a task that can still be resumed must
// still find its cache, and one that can no longer be resumed has no reader.
const TTL = 7 * 24 * time.Hour

// keyNamespace prefixes every key this package writes, so a live store can be
// inspected (or bulk-scanned) per concern.
const keyNamespace = "kc"

// Store is the slice of the Redis client this package needs.
// *kvrocks.Client satisfies it; tests supply an in-memory double.
type Store interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string, exp time.Duration) bool
	SAdd(ctx context.Context, key, member string) bool
	SMembers(ctx context.Context, key string) ([]string, error)
	Delete(ctx context.Context, key string) bool
	DeleteMany(ctx context.Context, keys ...string) bool
	Expire(ctx context.Context, key string, exp time.Duration) bool
}

// Client resolves the process-wide Redis client as a Store, or nil when Redis
// is not configured. Always resolve through this function: passing kvrocks.Get()
// directly into a Store parameter would wrap a typed nil pointer in a non-nil
// interface, defeating the nil guards below.
//
// Reading the process-wide kvrocks singleton here is intentional and correct
// (design-by-intent), NOT a convergence gap: the chunkcache.Store seam is the
// one place components legitimately reach the singleton, because the canvas
// runtime that carries chunk-cache callers does not thread a kvrocks handle.
// This is the sanctioned resolver whitelisted in internal/ingestion/arch_test.go,
// so the AST guard treats it as an explicit, reviewer-approved access rather
// than an unguarded global read.
func Client() Store {
	if c := kvrocks.Get(); c != nil {
		return c
	}
	return nil
}

// Key builds the cache key for one (kind, model, chunk) triple, mixing any
// extra config that changes the result (a prompt, a JSON schema, a top-N).
//
// modelID is the identity of the model that produced the cached value:
// for the "emb" kind that is the dataset's embedding model id (kb.embd_id);
// for the "extractor:*"/"meta"/"tagger" kinds it is the chat model id (llm_id,
// or — when that is empty — the resolved tenant-default chat model). Callers
// must resolve the model id to the value that actually generated the result
// before calling Key, never a raw/possibly-empty override string: keying on an
// empty modelID would collapse every model onto one bucket and serve a result
// produced by a model the tenant no longer uses. The tokenizer keys on embd_id;
// the extractor resolves its chat target (see extractorCacheModelID in the
// component package) for the same reason.
//
// The chunk id — not the chunk text — is the identity input: it is the stable
// per-chunk handle the chunker assigns (component.ChunkID), and it already
// derives from the text, so keying on it keeps entries short and keeps the
// pipeline and the persist stage agreeing on what "the same chunk" means.
//
// Either an empty chunk id or an empty modelID yields an empty key: in both
// cases the caller must skip the cache rather than let every unidentified
// chunk (or every model-less entry) share one bucket.
func Key(kind, modelID, chunkID string, config ...string) string {
	if chunkID == "" || modelID == "" {
		return ""
	}
	h := xxhash.New()
	// Length-prefix every field so no two different field splits can hash to
	// the same digest (…"ab","c" vs …"a","bc").
	writeField := func(s string) {
		_, _ = fmt.Fprintf(h, "%d:%s", len(s), s)
	}
	writeField(kind)
	writeField(modelID)
	writeField(chunkID)
	for _, c := range config {
		writeField(c)
	}
	return fmt.Sprintf("%s:%s:%x", keyNamespace, kind, h.Sum64())
}

// Get returns the cached value for key. The boolean distinguishes a miss from
// a cached empty string; Set refuses empty values, so a hit is always
// meaningful. Degrades to a miss when the store is unavailable.
func Get(ctx context.Context, s Store, key string) (string, bool) {
	if s == nil || key == "" {
		return "", false
	}
	v, err := s.Get(ctx, key)
	if err != nil || v == "" {
		return "", false
	}
	return v, true
}

// Set caches value under key for TTL. Best-effort throughout: a store outage
// costs a recomputation, never a failed run. The entry is not added to any task
// manifest; it remains reusable across tasks until TTL expiry.
func Set(ctx context.Context, s Store, key, value string) bool {
	if s == nil || key == "" || value == "" {
		return false
	}
	return s.Set(ctx, key, value, TTL)
}
