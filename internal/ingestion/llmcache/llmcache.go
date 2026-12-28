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

// Package llmcache stores raw LLM responses keyed by request identity.
//
// It is deliberately independent of chunkcache: chunk-scoped component results
// and task manifests are run state, while an LLM response is reusable across
// chunks, batches, tasks and compiler variants as long as the request matches.
// Callers cache raw model output and always re-run parsing and post-processing
// on a hit.
package llmcache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"

	appcommon "ragflow/internal/common"
)

const (
	keyPrefix   = "llm:v1:"
	indexPrefix = "llm:index:"
)

// Backend is the subset of the Kvrocks client used by the cache. The sorted
// set methods maintain a per-tenant expiry index for bounded capacity; the
// remaining methods store and read the cached response.
type Backend interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string, exp time.Duration) bool
	Delete(ctx context.Context, key string) bool
	DeleteMany(ctx context.Context, keys ...string) bool
	Expire(ctx context.Context, key string, exp time.Duration) bool
	ZAdd(ctx context.Context, key, member string, score float64) bool
	ZCount(ctx context.Context, key string, min, max float64) int64
	ZRangeByScore(ctx context.Context, key string, min, max float64) ([]string, error)
	ZRemRangeByScore(ctx context.Context, key string, min, max float64) int64
	ZPopMin(ctx context.Context, key string, count int) ([]redis.Z, error)
}

// Stats is a snapshot of process-wide cache counters.
type Stats struct {
	Hits            int64
	Misses          int64
	Writes          int64
	WriteErrors     int64
	LookupErrors    int64
	Evictions       int64
	SkippedOversize int64
}

var stats struct {
	hits            atomic.Int64
	misses          atomic.Int64
	writes          atomic.Int64
	writeErrors     atomic.Int64
	lookupErrors    atomic.Int64
	evictions       atomic.Int64
	skippedOversize atomic.Int64
}

// Snapshot returns the current process-wide cache counters.
func Snapshot() Stats {
	return Stats{
		Hits:            stats.hits.Load(),
		Misses:          stats.misses.Load(),
		Writes:          stats.writes.Load(),
		WriteErrors:     stats.writeErrors.Load(),
		LookupErrors:    stats.lookupErrors.Load(),
		Evictions:       stats.evictions.Load(),
		SkippedOversize: stats.skippedOversize.Load(),
	}
}

// Sub returns the counter delta from before to s.
func (s Stats) Sub(before Stats) Stats {
	return Stats{
		Hits:            s.Hits - before.Hits,
		Misses:          s.Misses - before.Misses,
		Writes:          s.Writes - before.Writes,
		WriteErrors:     s.WriteErrors - before.WriteErrors,
		LookupErrors:    s.LookupErrors - before.LookupErrors,
		Evictions:       s.Evictions - before.Evictions,
		SkippedOversize: s.SkippedOversize - before.SkippedOversize,
	}
}

// Options configures one Cache instance.
type Options struct {
	TTL                 time.Duration
	MaxEntriesPerTenant int
	MaxValueBytes       int
}

// DefaultOptions reads the deployment cache limits from the environment.
func DefaultOptions() Options {
	hours := appcommon.GetEnvInt(appcommon.EnvLLMCacheTTLHours, 720)
	if hours <= 0 {
		hours = 720
	}
	maxEntries := appcommon.GetEnvInt(appcommon.EnvLLMCacheMaxEntriesPerTenant, 10000)
	if maxEntries < 0 {
		maxEntries = 10000
	}
	maxBytes := appcommon.GetEnvInt(appcommon.EnvLLMCacheMaxValueBytes, 1<<20)
	if maxBytes <= 0 {
		maxBytes = 1 << 20
	}
	return Options{
		TTL:                 time.Duration(hours) * time.Hour,
		MaxEntriesPerTenant: maxEntries,
		MaxValueBytes:       maxBytes,
	}
}

// Option overrides one field of Options.
type Option func(*Options)

func WithTTL(ttl time.Duration) Option {
	return func(o *Options) {
		if ttl > 0 {
			o.TTL = ttl
		}
	}
}

func WithMaxEntriesPerTenant(n int) Option {
	return func(o *Options) { o.MaxEntriesPerTenant = n }
}

func WithMaxValueBytes(n int) Option {
	return func(o *Options) { o.MaxValueBytes = n }
}

// Cache is a prompt-keyed raw LLM response cache.
type Cache struct {
	backend             Backend
	ttl                 time.Duration
	maxEntriesPerTenant int
	maxValueBytes       int
	group               singleflight.Group
}

// New returns a cache backed by backend, or nil when backend is nil.
func New(backend Backend, opts ...Option) *Cache {
	if backend == nil {
		return nil
	}
	options := DefaultOptions()
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}
	if options.TTL <= 0 {
		options.TTL = 720 * time.Hour
	}
	return &Cache{
		backend:             backend,
		ttl:                 options.TTL,
		maxEntriesPerTenant: options.MaxEntriesPerTenant,
		maxValueBytes:       options.MaxValueBytes,
	}
}

// Enabled reports whether the cache can be used.
func (c *Cache) Enabled() bool {
	return c != nil && c.backend != nil
}

// Key hashes length-prefixed key parts into one namespaced cache key.
func Key(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		_, _ = fmt.Fprintf(h, "%d:%s\x00", len(part), part)
	}
	return keyPrefix + hex.EncodeToString(h.Sum(nil))
}

// Get returns a cached response. Cache lookup failures degrade to a miss.
func (c *Cache) Get(ctx context.Context, key string) (string, bool) {
	if !c.Enabled() || key == "" {
		return "", false
	}
	value, err := c.backend.Get(ctx, key)
	if err != nil {
		stats.lookupErrors.Add(1)
		return "", false
	}
	if value == "" {
		return "", false
	}
	return value, true
}

// Do returns a cached response or invokes load. load reports whether its
// response is safe to cache; invalid model replies must return cacheable=false
// so a later retry asks the model again instead of replaying the bad answer.
// Concurrent misses for the same key are coalesced per process.
func (c *Cache) Do(ctx context.Context, tenantID, key string, load func(context.Context) (string, bool, error)) (string, error) {
	if !c.Enabled() || key == "" {
		value, _, err := load(ctx)
		return value, err
	}
	if value, ok := c.Get(ctx, key); ok {
		stats.hits.Add(1)
		return value, nil
	}
	stats.misses.Add(1)
	ch := c.group.DoChan(key, func() (any, error) {
		getCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		value, ok := c.Get(getCtx, key)
		cancel()
		if ok {
			stats.hits.Add(1)
			return value, nil
		}
		value, cacheable, err := load(ctx)
		if err != nil {
			return nil, err
		}
		if cacheable && value != "" {
			c.store(ctx, tenantID, key, value)
		}
		return value, nil
	})
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case result := <-ch:
		if result.Err != nil {
			return "", result.Err
		}
		value, _ := result.Val.(string)
		return value, nil
	}
}

func (c *Cache) store(ctx context.Context, tenantID, key, value string) {
	if c.maxValueBytes > 0 && len(value) > c.maxValueBytes {
		stats.skippedOversize.Add(1)
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if !c.backend.Set(writeCtx, key, value, c.ttl) {
		stats.writeErrors.Add(1)
		return
	}
	stats.writes.Add(1)
	if tenantID == "" || c.maxEntriesPerTenant <= 0 {
		return
	}
	indexKey := indexPrefix + tenantID
	now := time.Now()
	nowUnix := float64(now.Unix())
	expiry := float64(now.Add(c.ttl).Unix())
	if !c.backend.ZAdd(writeCtx, indexKey, key, expiry) {
		stats.writeErrors.Add(1)
		return
	}
	c.backend.Expire(writeCtx, indexKey, c.ttl+time.Hour)
	if expired, err := c.backend.ZRangeByScore(writeCtx, indexKey, 0, nowUnix); err == nil && len(expired) > 0 {
		c.backend.DeleteMany(writeCtx, expired...)
		c.backend.ZRemRangeByScore(writeCtx, indexKey, 0, nowUnix)
	}
	active := c.backend.ZCount(writeCtx, indexKey, nowUnix, math.Inf(1))
	for active > int64(c.maxEntriesPerTenant) {
		popped, err := c.backend.ZPopMin(writeCtx, indexKey, 1)
		if err != nil || len(popped) == 0 {
			break
		}
		for _, item := range popped {
			if member, ok := item.Member.(string); ok && member != "" {
				c.backend.Delete(writeCtx, member)
			}
			active--
			stats.evictions.Add(1)
		}
	}
}
