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

package models

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// MemoryBackend is an in-memory Backend used by tests and local tooling.
type MemoryBackend struct {
	mu      sync.Mutex
	values  map[string]string
	expires map[string]time.Time
	zsets   map[string]map[string]float64
}

// NewMemoryBackend returns an empty in-memory cache backend.
func NewMemoryBackend() *MemoryBackend {
	return &MemoryBackend{
		values:  map[string]string{},
		expires: map[string]time.Time{},
		zsets:   map[string]map[string]float64{},
	}
}

func (m *MemoryBackend) expiredLocked(key string, now time.Time) bool {
	exp, ok := m.expires[key]
	if !ok {
		return false
	}
	if !exp.IsZero() && !now.Before(exp) {
		delete(m.values, key)
		delete(m.expires, key)
		return true
	}
	return false
}

func (m *MemoryBackend) Get(_ context.Context, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expiredLocked(key, time.Now())
	return m.values[key], nil
}

func (m *MemoryBackend) GetModelCache(ctx context.Context, key string) (string, bool, error) {
	value, err := m.Get(ctx, key)
	return value, value != "", err
}

func (m *MemoryBackend) Set(_ context.Context, key, value string, exp time.Duration) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.values[key] = value
	if exp > 0 {
		m.expires[key] = time.Now().Add(exp)
	} else {
		delete(m.expires, key)
	}
	return true
}

func (m *MemoryBackend) SetWithGlobalLimit(_ context.Context, key, value string, exp time.Duration, maxEntries int64) (bool, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	if m.zsets[modelCacheIndexKey] == nil {
		m.zsets[modelCacheIndexKey] = map[string]float64{}
	}
	m.removeExpiredCacheEntriesLocked(now)

	m.values[key] = value
	m.expires[key] = now.Add(exp)
	m.zsets[modelCacheIndexKey][key] = float64(now.Add(exp).UnixMilli())

	var evictions int64
	stored := true
	for int64(len(m.zsets[modelCacheIndexKey])) > maxEntries {
		oldest, found := m.oldestCacheEntryLocked(key)
		if !found {
			break
		}
		m.deleteCacheEntryLocked(oldest)
		evictions++
		if oldest == key {
			stored = false
		}
	}
	return stored, evictions, nil
}

func (m *MemoryBackend) removeExpiredCacheEntriesLocked(now time.Time) {
	for member, score := range m.zsets[modelCacheIndexKey] {
		memberExpiry, hasExpiry := m.expires[member]
		if score > float64(now.UnixMilli()) && (!hasExpiry || now.Before(memberExpiry)) {
			continue
		}
		m.deleteCacheEntryLocked(member)
	}
}

func (m *MemoryBackend) oldestCacheEntryLocked(protectedKey string) (string, bool) {
	var oldest string
	var oldestScore float64
	found := false
	for member, score := range m.zsets[modelCacheIndexKey] {
		if member == protectedKey && len(m.zsets[modelCacheIndexKey]) > 1 {
			continue
		}
		if !found || score < oldestScore || (score == oldestScore && member < oldest) {
			oldest = member
			oldestScore = score
			found = true
		}
	}
	return oldest, found
}

func (m *MemoryBackend) deleteCacheEntryLocked(key string) {
	delete(m.zsets[modelCacheIndexKey], key)
	delete(m.values, key)
	delete(m.expires, key)
}

func (m *MemoryBackend) DeleteWithGlobalLimit(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.zsets[modelCacheIndexKey], key)
	delete(m.values, key)
	delete(m.expires, key)
	return nil
}

func (m *MemoryBackend) Delete(_ context.Context, key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, existed := m.values[key]
	delete(m.values, key)
	delete(m.expires, key)
	return existed
}

func (m *MemoryBackend) DeleteMany(_ context.Context, keys ...string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, key := range keys {
		delete(m.values, key)
		delete(m.expires, key)
	}
	return true
}

func (m *MemoryBackend) Expire(_ context.Context, key string, exp time.Duration) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.values[key]; !ok {
		if _, ok := m.zsets[key]; !ok {
			return false
		}
	}
	if exp > 0 {
		m.expires[key] = time.Now().Add(exp)
	}
	return true
}

func (m *MemoryBackend) ZAdd(_ context.Context, key, member string, score float64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.zsets[key] == nil {
		m.zsets[key] = map[string]float64{}
	}
	m.zsets[key][member] = score
	return true
}

func (m *MemoryBackend) ZCount(_ context.Context, key string, min, max float64) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for _, score := range m.zsets[key] {
		if score >= min && score <= max {
			n++
		}
	}
	return n
}

func (m *MemoryBackend) ZRangeByScore(_ context.Context, key string, min, max float64) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	type item struct {
		member string
		score  float64
	}
	var items []item
	for member, score := range m.zsets[key] {
		if score >= min && score <= max {
			items = append(items, item{member, score})
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].score == items[j].score {
			return items[i].member < items[j].member
		}
		return items[i].score < items[j].score
	})
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.member
	}
	return out, nil
}

func (m *MemoryBackend) ZRemRangeByScore(_ context.Context, key string, min, max float64) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for member, score := range m.zsets[key] {
		if score >= min && score <= max {
			delete(m.zsets[key], member)
			n++
		}
	}
	return n
}

func (m *MemoryBackend) ZPopMin(_ context.Context, key string, count int) ([]redis.Z, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	items := make([]redis.Z, 0, len(m.zsets[key]))
	for member, score := range m.zsets[key] {
		items = append(items, redis.Z{Score: score, Member: member})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Score == items[j].Score {
			return items[i].Member.(string) < items[j].Member.(string)
		}
		return items[i].Score < items[j].Score
	})
	if count < len(items) {
		items = items[:count]
	}
	for _, item := range items {
		delete(m.zsets[key], item.Member.(string))
	}
	return items, nil
}
