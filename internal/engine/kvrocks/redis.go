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

package kvrocks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"ragflow/internal/common"
	"ragflow/internal/server/config"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"ragflow/internal/server"
)

var (
	globalClient *Client
	once         sync.Once
)

// Client wraps go-redis client with additional utility methods
type Client struct {
	client           *redis.Client
	luaDeleteIfEqual *redis.Script
	luaTokenBucket   *redis.Script
	luaMediaPut      *redis.Script
	luaAutoIncrement *redis.Script
	config           config.KvrocksConfig
}

// Message represents a message from Redis Stream
type Message struct {
	consumer  *redis.Client
	queueName string
	groupName string
	msgID     string
	message   map[string]interface{}
}

// Lua scripts
const (
	luaDeleteIfEqualScript = `
		local current_value = redis.call('get', KEYS[1])
		if current_value and current_value == ARGV[1] then
			redis.call('del', KEYS[1])
			return 1
		end
		return 0
	`

	luaTokenBucketScript = `
		local key       = KEYS[1]
		local capacity  = tonumber(ARGV[1])
		local rate      = tonumber(ARGV[2])
		local now       = tonumber(ARGV[3])
		local cost      = tonumber(ARGV[4])

		local data = redis.call("HMGET", key, "tokens", "timestamp")
		local tokens = tonumber(data[1])
		local last_ts = tonumber(data[2])

		if tokens == nil then
			tokens = capacity
			last_ts = now
		end

		local delta = math.max(0, now - last_ts)
		tokens = math.min(capacity, tokens + delta * rate)

		if tokens < cost then
			return {0, tokens}
		end

		tokens = tokens - cost

		redis.call("HMSET", key,
			"tokens", tokens,
			"timestamp", now
		)

		redis.call("EXPIRE", key, math.ceil(capacity / rate * 2))

		return {1, tokens}
	`

	luaMediaPutScript = `
		local media_key  = KEYS[1]
		local digest_key = KEYS[2]
		local state_key  = KEYS[3]
		local digest     = ARGV[1]
		local value      = ARGV[2]
		local max_images = tonumber(ARGV[3])
		local max_bytes  = tonumber(ARGV[4])
		local ttl        = tonumber(ARGV[5])
		local manifest_key = ARGV[6]
		local manifest_member = ARGV[7]

		local function track_manifest()
			if manifest_key ~= "" then
				redis.call("SADD", manifest_key, manifest_member)
				redis.call("EXPIRE", manifest_key, ttl)
			end
		end

		if redis.call("SISMEMBER", digest_key, digest) == 1 then
			if redis.call("EXISTS", media_key) == 0 then
				redis.call("SET", media_key, value, "EX", ttl)
				redis.call("EXPIRE", digest_key, ttl)
				redis.call("EXPIRE", state_key, ttl)
				track_manifest()
			end
			return {1, 0}
		end

		local images = redis.call("SCARD", digest_key)
		local bytes  = tonumber(redis.call("HGET", state_key, "bytes") or "0")
		if max_images > 0 and images >= max_images then
			return {0, 0}
		end
		if max_bytes > 0 and #value > max_bytes - bytes then
			return {0, 0}
		end

		redis.call("SET", media_key, value, "EX", ttl)
		track_manifest()
		redis.call("SADD", digest_key, digest)
		redis.call("HINCRBY", state_key, "bytes", #value)
		redis.call("EXPIRE", digest_key, ttl)
		redis.call("EXPIRE", state_key, ttl)
		return {2, 1}
	`
)

// Init initializes the Kvrocks client. Kvrocks is the only supported cache/queue
// backend for the Go services; if it is unreachable the process fails fast.
func Init(ctx context.Context) error {
	var initErr error
	once.Do(func() {
		globalConfig := server.GetConfig()
		kvrocksConfig := globalConfig.GetKvrocksConfig()

		if kvrocksConfig.Host == "" {
			initErr = fmt.Errorf("kvrocks host not configured")
			return
		}

		globalClient, initErr = Dial(ctx, kvrocksConfig)
		if initErr != nil {
			return
		}
		common.Info("Kvrocks client initialized",
			zap.String("host", kvrocksConfig.Host),
			zap.Int("port", kvrocksConfig.Port),
			zap.Int("db", kvrocksConfig.DB),
		)
	})
	return initErr
}

// Dial opens a client with its own connection pool.
func Dial(ctx context.Context, cfg config.KvrocksConfig) (*Client, error) {
	client := redis.NewClient(&redis.Options{Addr: fmt.Sprintf("%s:%d", cfg.Host, cfg.Port), Password: cfg.Password, DB: cfg.DB})
	check, cancel := context.WithTimeout(ctx, server.DefaultConnectTimeout)
	defer cancel()
	if err := client.Ping(check).Err(); err != nil {
		client.Close()
		return nil, fmt.Errorf("failed to connect to Kvrocks: %w", err)
	}
	return &Client{client: client, config: cfg, luaDeleteIfEqual: redis.NewScript(luaDeleteIfEqualScript), luaTokenBucket: redis.NewScript(luaTokenBucketScript), luaMediaPut: redis.NewScript(luaMediaPutScript)}, nil
}

// Get gets global Redis client instance
func Get() *Client {
	return globalClient
}

// Close closes Redis client
func Close() error {
	if globalClient != nil && globalClient.client != nil {
		return globalClient.client.Close()
	}
	return nil
}

// IsEnabled checks if Redis is enabled (configured and initialized)
func IsEnabled() bool {
	return globalClient != nil && globalClient.client != nil
}

// Health checks if Redis is healthy
func (r *Client) Health(ctx context.Context) bool {
	if r.client == nil {
		return false
	}
	if err := r.client.Ping(ctx).Err(); err != nil {
		return false
	}

	testKey := "health_check_" + uuid.New().String()
	testValue := "yy"
	if err := r.client.Set(ctx, testKey, testValue, 3*time.Second).Err(); err != nil {
		return false
	}

	val, err := r.client.Get(ctx, testKey).Result()
	if err != nil || val != testValue {
		return false
	}
	return true
}

// Info returns Redis server information
func (r *Client) Info(ctx context.Context) map[string]interface{} {
	if r.client == nil {
		return nil
	}
	infoStr, err := r.client.Info(ctx).Result()
	if err != nil {
		common.Warn("Failed to get Redis info", zap.Error(err))
		return nil
	}

	// Parse info string to map
	info := make(map[string]string)
	lines := splitLines(infoStr)
	for _, line := range lines {
		if line == "" || line[0] == '#' {
			continue
		}
		parts := splitN(line, ":", 2)
		if len(parts) == 2 {
			info[parts[0]] = parts[1]
		}
	}

	result := map[string]interface{}{
		"redis_version":             info["redis_version"],
		"server_mode":               getServerMode(info),
		"used_memory":               info["used_memory_human"],
		"total_system_memory":       totalSystemMemoryHuman(info),
		"mem_fragmentation_ratio":   info["mem_fragmentation_ratio"],
		"connected_clients":         parseInt(info["connected_clients"]),
		"blocked_clients":           parseInt(info["blocked_clients"]),
		"instantaneous_ops_per_sec": parseInt(info["instantaneous_ops_per_sec"]),
		"total_commands_processed":  parseInt(info["total_commands_processed"]),
	}
	return result
}

func getServerMode(info map[string]string) string {
	if mode, ok := info["server_mode"]; ok {
		return mode
	}
	return info["redis_mode"]
}

// totalSystemMemoryHuman returns host RAM from INFO MEMORY when present.
// Managed Redis-compatible services (e.g. Alibaba Cloud Tair) may omit
// total_system_memory_human; fall back to maxmemory_human when configured.
func totalSystemMemoryHuman(info map[string]string) string {
	if v, ok := info["total_system_memory_human"]; ok && v != "" {
		return v
	}
	if v, ok := info["maxmemory_human"]; ok && v != "" {
		return v
	}
	return ""
}

func splitLines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			lines = append(lines, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

func splitN(s, sep string, n int) []string {
	if n <= 0 {
		return []string{s}
	}
	idx := -1
	for i := 0; i < len(s)-len(sep)+1; i++ {
		if s[i:i+len(sep)] == sep {
			idx = i
			break
		}
	}
	if idx == -1 {
		return []string{s}
	}
	return []string{s[:idx], s[idx+len(sep):]}
}

func parseInt(s string) int {
	v, _ := strconv.Atoi(s)
	return v
}

// IsAlive checks if Redis client is alive
func (r *Client) IsAlive() bool {
	return r.client != nil
}

// Exist checks if key exists
func (r *Client) Exist(ctx context.Context, key string) (bool, error) {
	if r.client == nil {
		return false, nil
	}
	exists, err := r.client.Exists(ctx, key).Result()
	if err != nil {
		common.Warn("Redis Exist error", zap.String("key", key), zap.Error(err))
		return false, err
	}
	return exists > 0, nil
}

// Get gets value by key
func (r *Client) Get(ctx context.Context, key string) (string, error) {
	if r.client == nil {
		return "", nil
	}
	val, err := r.client.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	if err != nil {
		common.Warn("Redis Get error", zap.String("key", key), zap.Error(err))
		return "", err
	}
	return val, nil
}

// SetObj sets object with JSON serialization
func (r *Client) SetObj(ctx context.Context, key string, obj interface{}, exp time.Duration) bool {
	if r.client == nil {
		return false
	}
	data, err := json.Marshal(obj)
	if err != nil {
		common.Warn("Redis SetObj marshal error", zap.String("key", key), zap.Error(err))
		return false
	}
	if err := r.client.Set(ctx, key, data, exp).Err(); err != nil {
		common.Warn("Redis SetObj error", zap.String("key", key), zap.Error(err))
		return false
	}
	return true
}

// GetObj gets and unmarshal object from Redis
func (r *Client) GetObj(ctx context.Context, key string, dest interface{}) bool {
	if r.client == nil {
		return false
	}
	data, err := r.client.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return false
	}
	if err != nil {
		common.Warn("Redis GetObj error", zap.String("key", key), zap.Error(err))
		return false
	}
	if err := json.Unmarshal([]byte(data), dest); err != nil {
		common.Warn("Redis GetObj unmarshal error", zap.String("key", key), zap.Error(err))
		return false
	}
	return true
}

// Set sets value with expiration
func (r *Client) Set(ctx context.Context, key string, value string, exp time.Duration) bool {
	if r.client == nil {
		return false
	}
	if err := r.client.Set(ctx, key, value, exp).Err(); err != nil {
		common.Warn("Redis Set error", zap.String("key", key), zap.Error(err))
		return false
	}
	return true
}

const (
	modelCacheIndexKey       = "model:index:global"
	modelCacheTTLConfigKey   = "model:config:ttl_ms"
	modelCacheLimitConfigKey = "model:config:max_entries"
	modelCacheMetricsKey     = "model:metrics:global"
	maxModelCacheEntries     = int64(1<<53 - 1)
)

var getModelCacheScript = redis.NewScript(`
local value = redis.call('GET', KEYS[1])
if value then
	redis.call('HINCRBY', KEYS[2], 'hits', 1)
	return {1, value}
end
redis.call('HINCRBY', KEYS[2], 'misses', 1)
return {0, ''}
`)

var setWithGlobalLimitScript = redis.NewScript(`
local index_key = KEYS[1]
local cache_key = KEYS[2]
local ttl_key = KEYS[3]
local max_entries_key = KEYS[4]
local metrics_key = KEYS[5]
local value = ARGV[1]
local ttl_ms = tonumber(redis.call('GET', ttl_key))
if ttl_ms == nil then
	ttl_ms = tonumber(ARGV[2])
	redis.call('SET', ttl_key, ttl_ms)
end
local max_entries = tonumber(redis.call('GET', max_entries_key))
if max_entries == nil then
	max_entries = tonumber(ARGV[3])
	redis.call('SET', max_entries_key, max_entries)
end
local redis_time = redis.call('TIME')
local now = tonumber(redis_time[1]) * 1000 + math.floor(tonumber(redis_time[2]) / 1000)
local expiry = now + ttl_ms

local entries = redis.call('ZRANGE', index_key, 0, -1, 'WITHSCORES')
for i = 1, #entries, 2 do
	local member = entries[i]
	local expiry = tonumber(entries[i + 1]) or 0
	if expiry <= now or redis.call('EXISTS', member) == 0 then
		redis.call('DEL', member)
		redis.call('ZREM', index_key, member)
	end
end

redis.call('SET', cache_key, value, 'PX', ttl_ms)
redis.call('ZADD', index_key, expiry, cache_key)
local evictions = 0
while redis.call('ZCARD', index_key) > max_entries do
	local oldest = redis.call('ZRANGE', index_key, 0, 0)
	if #oldest > 0 and oldest[1] == cache_key then
		oldest = redis.call('ZRANGE', index_key, 1, 1)
	end
	if #oldest == 0 then
		break
	end
	redis.call('ZREM', index_key, oldest[1])
	redis.call('DEL', oldest[1])
	evictions = evictions + 1
end

local stored = redis.call('EXISTS', cache_key)
if stored == 1 then
	redis.call('HINCRBY', metrics_key, 'writes', 1)
end
if evictions > 0 then
	redis.call('HINCRBY', metrics_key, 'evictions', evictions)
end
return {stored, evictions}
`)

var deleteWithGlobalLimitScript = redis.NewScript(`
redis.call('ZREM', KEYS[1], KEYS[2])
redis.call('DEL', KEYS[2])
redis.call('HINCRBY', KEYS[3], 'lookup_errors', 1)
return 1
`)

var setModelCacheConfigScript = redis.NewScript(`
local ttl_key = KEYS[1]
local max_entries_key = KEYS[2]
local index_key = KEYS[3]
local metrics_key = KEYS[4]
local requested_ttl_ms = tonumber(ARGV[1])
local requested_max_entries = tonumber(ARGV[2])
local default_ttl_ms = tonumber(ARGV[3])
local default_max_entries = tonumber(ARGV[4])
local redis_time = redis.call('TIME')
local now = tonumber(redis_time[1]) * 1000 + math.floor(tonumber(redis_time[2]) / 1000)
if requested_ttl_ms > 0 then
	redis.call('SET', ttl_key, requested_ttl_ms)
end
if requested_max_entries > 0 then
	redis.call('SET', max_entries_key, requested_max_entries)
end
local ttl_ms = tonumber(redis.call('GET', ttl_key))
if ttl_ms == nil then
	ttl_ms = default_ttl_ms
	redis.call('SET', ttl_key, ttl_ms)
end
local max_entries = tonumber(redis.call('GET', max_entries_key))
if max_entries == nil then
	max_entries = default_max_entries
	redis.call('SET', max_entries_key, max_entries)
end
local expiry_limit = now + ttl_ms

local entries = redis.call('ZRANGE', index_key, 0, -1, 'WITHSCORES')
for i = 1, #entries, 2 do
	local member = entries[i]
	local expiry = tonumber(entries[i + 1]) or 0
	if expiry <= now or redis.call('EXISTS', member) == 0 then
		redis.call('ZREM', index_key, member)
		redis.call('DEL', member)
	elseif expiry > expiry_limit then
		redis.call('ZADD', index_key, expiry_limit, member)
		redis.call('PEXPIRE', member, ttl_ms)
	end
end

local evictions = 0
while redis.call('ZCARD', index_key) > max_entries do
	local oldest = redis.call('ZPOPMIN', index_key, 1)
	if #oldest == 0 then
		break
	end
	redis.call('DEL', oldest[1])
	evictions = evictions + 1
end
if evictions > 0 then
	redis.call('HINCRBY', metrics_key, 'evictions', evictions)
end
return {evictions, redis.call('ZCARD', index_key)}
`)

var modelCacheMetricsScript = redis.NewScript(`
local metrics_key = KEYS[1]
local index_key = KEYS[2]
local redis_time = redis.call('TIME')
local now = tonumber(redis_time[1]) * 1000 + math.floor(tonumber(redis_time[2]) / 1000)
local entries = redis.call('ZRANGE', index_key, 0, -1, 'WITHSCORES')
for i = 1, #entries, 2 do
	local member = entries[i]
	local expiry = tonumber(entries[i + 1]) or 0
	if expiry <= now or redis.call('EXISTS', member) == 0 then
		redis.call('DEL', member)
		redis.call('ZREM', index_key, member)
	end
end
return {
	tonumber(redis.call('HGET', metrics_key, 'hits')) or 0,
	tonumber(redis.call('HGET', metrics_key, 'misses')) or 0,
	tonumber(redis.call('HGET', metrics_key, 'writes')) or 0,
	tonumber(redis.call('HGET', metrics_key, 'write_errors')) or 0,
	tonumber(redis.call('HGET', metrics_key, 'lookup_errors')) or 0,
	tonumber(redis.call('HGET', metrics_key, 'evictions')) or 0,
	redis.call('ZCARD', index_key),
	tonumber(redis.call('GET', KEYS[3])) or 0,
	tonumber(redis.call('GET', KEYS[4])) or 0,
}
`)

func scriptInt(value any) (int64, error) {
	return strconv.ParseInt(fmt.Sprint(value), 10, 64)
}

// ModelCacheMetrics is the globally aggregated cache activity snapshot.
type ModelCacheMetrics struct {
	Hits         int64
	Misses       int64
	Writes       int64
	WriteErrors  int64
	LookupErrors int64
	Evictions    int64
	Entries      int64
	MaxEntries   int64
	TTLSeconds   int64
}

func (r *Client) recordModelCacheMetric(name string, count int64) {
	if r == nil || r.client == nil || count <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = r.client.HIncrBy(ctx, modelCacheMetricsKey, name, count).Err()
}

// GetModelCache reads one model response and increments the shared hit or miss
// counter atomically so usage from every model-calling process is observable.
func (r *Client) GetModelCache(ctx context.Context, key string) (string, bool, error) {
	if r == nil || r.client == nil {
		return "", false, errors.New("kvrocks client is not initialized")
	}
	result, err := getModelCacheScript.Run(ctx, r.client, []string{key, modelCacheMetricsKey}).Result()
	if err != nil {
		r.recordModelCacheMetric("lookup_errors", 1)
		return "", false, fmt.Errorf("get model cache entry: %w", err)
	}
	values, ok := result.([]interface{})
	if !ok || len(values) != 2 {
		r.recordModelCacheMetric("lookup_errors", 1)
		return "", false, fmt.Errorf("unexpected model cache get result %T", result)
	}
	found, err := scriptInt(values[0])
	if err != nil {
		r.recordModelCacheMetric("lookup_errors", 1)
		return "", false, fmt.Errorf("parse model cache get result: %w", err)
	}
	return fmt.Sprint(values[1]), found == 1, nil
}

// SetWithGlobalLimit stores a cache value and enforces one global entry limit.
// Admin-persisted Kvrocks settings override the supplied deployment defaults.
func (r *Client) SetWithGlobalLimit(ctx context.Context, key, value string, exp time.Duration, maxEntries int64) (bool, int64, error) {
	if r == nil || r.client == nil {
		return false, 0, errors.New("kvrocks client is not initialized")
	}
	if exp <= 0 || maxEntries <= 0 || maxEntries > maxModelCacheEntries {
		return false, 0, errors.New("kvrocks model cache requires positive ttl and entry limit")
	}
	ttlMillis := exp.Milliseconds()
	if ttlMillis <= 0 {
		ttlMillis = 1
	}
	result, err := setWithGlobalLimitScript.Run(ctx, r.client, []string{
		modelCacheIndexKey,
		key,
		modelCacheTTLConfigKey,
		modelCacheLimitConfigKey,
		modelCacheMetricsKey,
	}, value, ttlMillis, maxEntries).Result()
	if err != nil {
		r.recordModelCacheMetric("write_errors", 1)
		common.Warn("Redis model cache write error", zap.Error(err))
		return false, 0, fmt.Errorf("set cache entry within global limit: %w", err)
	}
	values, ok := result.([]interface{})
	if !ok || len(values) != 2 {
		r.recordModelCacheMetric("write_errors", 1)
		return false, 0, fmt.Errorf("unexpected global cache script result %T", result)
	}
	stored, err := scriptInt(values[0])
	if err != nil {
		r.recordModelCacheMetric("write_errors", 1)
		return false, 0, fmt.Errorf("parse global cache stored result: %w", err)
	}
	evictions, err := scriptInt(values[1])
	if err != nil {
		r.recordModelCacheMetric("write_errors", 1)
		return false, 0, fmt.Errorf("parse global cache eviction result: %w", err)
	}
	return stored == 1, evictions, nil
}

// DeleteWithGlobalLimit removes a cache value and its global index entry.
func (r *Client) DeleteWithGlobalLimit(ctx context.Context, key string) error {
	if r == nil || r.client == nil {
		return errors.New("kvrocks client is not initialized")
	}
	if _, err := deleteWithGlobalLimitScript.Run(ctx, r.client, []string{modelCacheIndexKey, key, modelCacheMetricsKey}).Result(); err != nil {
		r.recordModelCacheMetric("lookup_errors", 1)
		common.Warn("Redis model cache delete error", zap.Error(err))
		return fmt.Errorf("delete cache entry from global index: %w", err)
	}
	return nil
}

// SetModelCacheConfig updates the shared model-cache limit and TTL immediately.
// Lowering the TTL shortens existing entries; raising it does not extend them.
func (r *Client) SetModelCacheConfig(ctx context.Context, maxEntries int64, ttl time.Duration) (int64, int64, error) {
	if r == nil || r.client == nil {
		return 0, 0, errors.New("kvrocks client is not initialized")
	}
	if maxEntries <= 0 || maxEntries > maxModelCacheEntries || ttl <= 0 {
		return 0, 0, errors.New("model cache configuration requires positive ttl and entry limit")
	}
	ttlMillis := ttl.Milliseconds()
	if ttlMillis <= 0 {
		ttlMillis = 1
	}
	return r.setModelCacheConfig(ctx, ttlMillis, maxEntries, ttlMillis, maxEntries)
}

// UpdateModelCacheMaxEntries changes the shared entry limit without racing a
// concurrent TTL update. Missing settings are initialized from defaults.
func (r *Client) UpdateModelCacheMaxEntries(ctx context.Context, maxEntries, defaultMaxEntries int64, defaultTTL time.Duration) (int64, int64, error) {
	if maxEntries <= 0 || maxEntries > maxModelCacheEntries || defaultMaxEntries <= 0 || defaultMaxEntries > maxModelCacheEntries || defaultTTL <= 0 {
		return 0, 0, errors.New("model cache configuration requires positive ttl and entry limit")
	}
	return r.setModelCacheConfig(ctx, 0, maxEntries, defaultTTL.Milliseconds(), defaultMaxEntries)
}

// UpdateModelCacheTTL changes the shared TTL without racing a concurrent entry
// limit update. Missing settings are initialized from defaults.
func (r *Client) UpdateModelCacheTTL(ctx context.Context, ttl time.Duration, defaultMaxEntries int64, defaultTTL time.Duration) (int64, int64, error) {
	if ttl <= 0 || defaultMaxEntries <= 0 || defaultMaxEntries > maxModelCacheEntries || defaultTTL <= 0 {
		return 0, 0, errors.New("model cache configuration requires positive ttl and entry limit")
	}
	ttlMillis := ttl.Milliseconds()
	if ttlMillis <= 0 {
		ttlMillis = 1
	}
	return r.setModelCacheConfig(ctx, ttlMillis, 0, defaultTTL.Milliseconds(), defaultMaxEntries)
}

func (r *Client) setModelCacheConfig(ctx context.Context, ttlMillis, maxEntries, defaultTTLMillis, defaultMaxEntries int64) (int64, int64, error) {
	if r == nil || r.client == nil {
		return 0, 0, errors.New("kvrocks client is not initialized")
	}
	if defaultTTLMillis <= 0 || defaultMaxEntries <= 0 || defaultMaxEntries > maxModelCacheEntries || maxEntries > maxModelCacheEntries {
		return 0, 0, errors.New("model cache configuration requires positive ttl and entry limit")
	}
	result, err := setModelCacheConfigScript.Run(ctx, r.client, []string{
		modelCacheTTLConfigKey,
		modelCacheLimitConfigKey,
		modelCacheIndexKey,
		modelCacheMetricsKey,
	}, ttlMillis, maxEntries, defaultTTLMillis, defaultMaxEntries).Result()
	if err != nil {
		return 0, 0, fmt.Errorf("update shared model cache settings: %w", err)
	}
	values, ok := result.([]interface{})
	if !ok || len(values) != 2 {
		return 0, 0, fmt.Errorf("unexpected model cache config script result %T", result)
	}
	evictions, err := scriptInt(values[0])
	if err != nil {
		return 0, 0, fmt.Errorf("parse model cache config eviction result: %w", err)
	}
	entries, err := scriptInt(values[1])
	if err != nil {
		return 0, 0, fmt.Errorf("parse model cache config entry count: %w", err)
	}
	return evictions, entries, nil
}

// ModelCacheMetrics returns globally aggregated cache activity and current live
// entry count from shared Kvrocks state.
func (r *Client) ReadModelCacheMetrics(ctx context.Context) (ModelCacheMetrics, error) {
	if r == nil || r.client == nil {
		return ModelCacheMetrics{}, errors.New("kvrocks client is not initialized")
	}
	result, err := modelCacheMetricsScript.Run(ctx, r.client, []string{
		modelCacheMetricsKey,
		modelCacheIndexKey,
		modelCacheLimitConfigKey,
		modelCacheTTLConfigKey,
	}).Result()
	if err != nil {
		return ModelCacheMetrics{}, fmt.Errorf("read model cache metrics: %w", err)
	}
	values, ok := result.([]interface{})
	if !ok || len(values) != 9 {
		return ModelCacheMetrics{}, fmt.Errorf("unexpected model cache metrics script result %T", result)
	}
	parsed := make([]int64, len(values))
	for i, value := range values {
		parsed[i], err = scriptInt(value)
		if err != nil {
			return ModelCacheMetrics{}, fmt.Errorf("parse model cache metric %d: %w", i, err)
		}
	}
	return ModelCacheMetrics{
		Hits:         parsed[0],
		Misses:       parsed[1],
		Writes:       parsed[2],
		WriteErrors:  parsed[3],
		LookupErrors: parsed[4],
		Evictions:    parsed[5],
		Entries:      parsed[6],
		MaxEntries:   parsed[7],
		TTLSeconds:   parsed[8] / 1000,
	}, nil
}

// MediaPut atomically writes one media payload, records it on the manifest,
// and charges the run quota. accepted is false when a configured count or byte
// cap rejects the payload. inserted is false for a digest already charged by
// this scope; in that case a missing media value is restored without charging
// the quota again.
func (r *Client) MediaPut(
	ctx context.Context,
	mediaKey, digestKey, stateKey, digest, value string,
	manifestKey, manifestMember string,
	maxImages int,
	maxBytes int64,
	ttl time.Duration,
) (accepted, inserted bool, err error) {
	if r == nil || r.client == nil || r.luaMediaPut == nil {
		return false, false, fmt.Errorf("redis: media cache is not initialised")
	}
	ttlSeconds := int64(math.Ceil(ttl.Seconds()))
	if ttlSeconds <= 0 {
		return false, false, fmt.Errorf("redis: media cache ttl must be positive")
	}
	result, err := r.luaMediaPut.Run(
		ctx,
		r.client,
		[]string{mediaKey, digestKey, stateKey},
		digest,
		value,
		maxImages,
		maxBytes,
		ttlSeconds,
		manifestKey,
		manifestMember,
	).Result()
	if err != nil {
		return false, false, fmt.Errorf("media put: %w", err)
	}
	values, ok := result.([]interface{})
	if !ok || len(values) != 2 {
		return false, false, fmt.Errorf("media put: malformed reply")
	}
	status, ok := values[0].(int64)
	if !ok {
		return false, false, fmt.Errorf("media put: malformed status")
	}
	insertedValue, ok := values[1].(int64)
	if !ok {
		return false, false, fmt.Errorf("media put: malformed insert result")
	}
	switch status {
	case 0:
		return false, false, nil
	case 1:
		return true, insertedValue == 1, nil
	case 2:
		return true, true, nil
	default:
		return false, false, fmt.Errorf("media put: unknown status %d", status)
	}
}

// SetNX sets value only if key does not exist.
// It returns false with a nil error when the key already exists.
func (r *Client) SetNX(ctx context.Context, key string, value string, exp time.Duration) (bool, error) {
	if r == nil || r.client == nil {
		return false, errors.New("kvrocks client is not initialized")
	}
	result, err := r.client.SetArgs(ctx, key, value, redis.SetArgs{
		Mode: "NX",
		TTL:  exp,
	}).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		common.Warn("Redis SetNX error", zap.String("key", key), zap.Error(err))
		return false, fmt.Errorf("set key %q if absent: %w", key, err)
	}
	return result == "OK", nil
}

var renewOwnedKey = redis.NewScript(`
if redis.call('get',KEYS[1]) ~= ARGV[1] then return 0 end
return redis.call('pexpire',KEYS[1],ARGV[2])`)

// UpdateLease changes the TTL only if the entire lease value still matches.
// A zero TTL releases the lease.
func (r *Client) UpdateLease(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	if r == nil || r.client == nil {
		return false, errors.New("kvrocks client is not initialized")
	}
	if ttl == 0 {
		return r.DeleteIfEqual(ctx, key, value)
	}
	if ttl < time.Millisecond {
		return false, errors.New("invalid lease duration")
	}
	n, err := renewOwnedKey.Run(ctx, r.client, []string{key}, value, ttl.Milliseconds()).Int()
	return n == 1, err
}

// SAdd adds member to set
func (r *Client) SAdd(ctx context.Context, key string, member string) bool {
	if r.client == nil {
		return false
	}
	if err := r.client.SAdd(ctx, key, member).Err(); err != nil {
		common.Warn("Redis SAdd error", zap.String("key", key), zap.Error(err))
		return false
	}
	return true
}

// SRem removes member from set
func (r *Client) SRem(ctx context.Context, key string, member string) bool {
	if r.client == nil {
		return false
	}
	if err := r.client.SRem(ctx, key, member).Err(); err != nil {
		common.Warn("Redis SRem error", zap.String("key", key), zap.Error(err))
		return false
	}
	return true
}

// SMembers returns all members of a set
func (r *Client) SMembers(ctx context.Context, key string) ([]string, error) {
	if r.client == nil {
		return nil, nil
	}
	members, err := r.client.SMembers(ctx, key).Result()
	if err != nil {
		common.Warn("Redis SMembers error", zap.String("key", key), zap.Error(err))
		return nil, err
	}
	return members, nil
}

// SIsMember checks if member exists in set
func (r *Client) SIsMember(ctx context.Context, key string, member string) bool {
	if r.client == nil {
		return false
	}
	ok, err := r.client.SIsMember(ctx, key, member).Result()
	if err != nil {
		common.Warn("Redis SIsMember error", zap.String("key", key), zap.Error(err))
		return false
	}
	return ok
}

// ZAdd adds member with score to sorted set
func (r *Client) ZAdd(ctx context.Context, key string, member string, score float64) bool {
	if r.client == nil {
		return false
	}
	if err := r.client.ZAdd(ctx, key, redis.Z{Score: score, Member: member}).Err(); err != nil {
		common.Warn("Redis ZAdd error", zap.String("key", key), zap.Error(err))
		return false
	}
	return true
}

// ZCount returns count of members with score in range
func (r *Client) ZCount(ctx context.Context, key string, min, max float64) int64 {
	if r.client == nil {
		return 0
	}
	count, err := r.client.ZCount(ctx, key, fmt.Sprintf("%f", min), fmt.Sprintf("%f", max)).Result()
	if err != nil {
		common.Warn("Redis ZCount error", zap.String("key", key), zap.Error(err))
		return 0
	}
	return count
}

// ZPopMin pops minimum score members from sorted set
func (r *Client) ZPopMin(ctx context.Context, key string, count int) ([]redis.Z, error) {
	if r.client == nil {
		return nil, nil
	}
	members, err := r.client.ZPopMin(ctx, key, int64(count)).Result()
	if err != nil {
		common.Warn("Redis ZPopMin error", zap.String("key", key), zap.Error(err))
		return nil, err
	}
	return members, nil
}

// ZRangeByScore returns members with score in range
func (r *Client) ZRangeByScore(ctx context.Context, key string, min, max float64) ([]string, error) {
	if r.client == nil {
		return nil, nil
	}
	members, err := r.client.ZRangeByScore(ctx, key, &redis.ZRangeBy{
		Min: fmt.Sprintf("%f", min),
		Max: fmt.Sprintf("%f", max),
	}).Result()
	if err != nil {
		common.Warn("Redis ZRangeByScore error", zap.String("key", key), zap.Error(err))
		return nil, err
	}
	return members, nil
}

// ZRemRangeByScore removes members with score in range
func (r *Client) ZRemRangeByScore(ctx context.Context, key string, min, max float64) int64 {
	if r.client == nil {
		return 0
	}
	count, err := r.client.ZRemRangeByScore(ctx, key, fmt.Sprintf("%f", min), fmt.Sprintf("%f", max)).Result()
	if err != nil {
		common.Warn("Redis ZRemRangeByScore error", zap.String("key", key), zap.Error(err))
		return 0
	}
	return count
}

// IncrBy increments key by increment
func (r *Client) IncrBy(ctx context.Context, key string, increment int64) (int64, error) {
	if r.client == nil {
		return 0, nil
	}
	val, err := r.client.IncrBy(ctx, key, increment).Result()
	if err != nil {
		common.Warn("Redis IncrBy error", zap.String("key", key), zap.Error(err))
		return 0, err
	}
	return val, nil
}

// DecrBy decrements key by decrement
func (r *Client) DecrBy(ctx context.Context, key string, decrement int64) (int64, error) {
	if r.client == nil {
		return 0, nil
	}
	val, err := r.client.DecrBy(ctx, key, decrement).Result()
	if err != nil {
		common.Warn("Redis DecrBy error", zap.String("key", key), zap.Error(err))
		return 0, err
	}
	return val, nil
}

// GenerateAutoIncrementID generates auto-increment ID
func (r *Client) GenerateAutoIncrementID(ctx context.Context, keyPrefix string, namespace string, increment int64, ensureMinimum *int64) int64 {
	if r.client == nil {
		return -1
	}
	if keyPrefix == "" {
		keyPrefix = "id_generator"
	}
	if namespace == "" {
		namespace = "default"
	}
	if increment == 0 {
		increment = 1
	}

	redisKey := fmt.Sprintf("%s:%s", keyPrefix, namespace)

	// Check if key exists
	exists, err := r.client.Exists(ctx, redisKey).Result()
	if err != nil {
		common.Warn("Redis GenerateAutoIncrementID error", zap.Error(err))
		return -1
	}

	if exists == 0 && ensureMinimum != nil {
		startID := int64(math.Max(1, float64(*ensureMinimum)))
		r.client.Set(ctx, redisKey, startID, 0)
		return startID
	}

	// Get current value
	if ensureMinimum != nil {
		current, err := r.client.Get(ctx, redisKey).Int64()
		if err == nil && current < *ensureMinimum {
			r.client.Set(ctx, redisKey, *ensureMinimum, 0)
			return *ensureMinimum
		}
	}

	// Increment
	nextID, err := r.client.IncrBy(ctx, redisKey, increment).Result()
	if err != nil {
		common.Warn("Redis GenerateAutoIncrementID increment error", zap.Error(err))
		return -1
	}

	return nextID
}

// Transaction sets key with NX flag (transaction-like behavior)
func (r *Client) Transaction(ctx context.Context, key string, value string, exp time.Duration) bool {
	if r.client == nil {
		return false
	}
	pipe := r.client.Pipeline()
	pipe.SetNX(ctx, key, value, exp)
	_, err := pipe.Exec(ctx)
	if err != nil {
		common.Warn("Redis Transaction error", zap.String("key", key), zap.Error(err))
		return false
	}
	return true
}

// QueueProduct produces a message to Redis Stream
func (r *Client) QueueProduct(ctx context.Context, queue string, message interface{}) bool {
	if r.client == nil {
		return false
	}

	for i := 0; i < 3; i++ {
		data, err := json.Marshal(message)
		if err != nil {
			common.Warn("Redis QueueProduct marshal error", zap.Error(err))
			return false
		}

		_, err = r.client.XAdd(ctx, &redis.XAddArgs{
			Stream: queue,
			Values: map[string]interface{}{"message": string(data)},
		}).Result()
		if err == nil {
			return true
		}
		common.Warn("Redis QueueProduct error", zap.String("queue", queue), zap.Error(err))
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

// QueueConsumer consumes a message from Redis Stream
func (r *Client) QueueConsumer(ctx context.Context, queueName, groupName, consumerName string, msgID string) (*Message, error) {
	if r.client == nil {
		return nil, nil
	}

	for i := 0; i < 3; i++ {
		// Create consumer group if not exists
		groups, err := r.client.XInfoGroups(ctx, queueName).Result()
		if err != nil && err.Error() != "no such key" {
			common.Warn("Redis QueueConsumer XInfoGroups error", zap.Error(err))
		}

		groupExists := false
		for _, g := range groups {
			if g.Name == groupName {
				groupExists = true
				break
			}
		}

		if !groupExists {
			err = r.client.XGroupCreateMkStream(ctx, queueName, groupName, "0").Err()
			if err != nil && err.Error() != "BUSYGROUP Consumer Group name already exists" {
				common.Warn("Redis QueueConsumer XGroupCreate error", zap.Error(err))
			}
		}

		if msgID == "" {
			msgID = ">"
		}

		messages, err := r.client.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group:    groupName,
			Consumer: consumerName,
			Streams:  []string{queueName, msgID},
			Count:    1,
			Block:    5 * time.Second,
		}).Result()

		if errors.Is(err, redis.Nil) {
			return nil, nil
		}
		if err != nil {
			common.Warn("Redis QueueConsumer XReadGroup error", zap.Error(err))
			time.Sleep(100 * time.Millisecond)
			continue
		}

		if len(messages) == 0 || len(messages[0].Messages) == 0 {
			return nil, nil
		}

		msg := messages[0].Messages[0]
		var messageData map[string]interface{}
		if msgStr, ok := msg.Values["message"].(string); ok {
			json.Unmarshal([]byte(msgStr), &messageData)
		}

		return &Message{
			consumer:  r.client,
			queueName: queueName,
			groupName: groupName,
			msgID:     msg.ID,
			message:   messageData,
		}, nil
	}
	return nil, nil
}

// Ack acknowledges the message
func (m *Message) Ack(ctx context.Context) bool {
	if m.consumer == nil {
		return false
	}
	err := m.consumer.XAck(ctx, m.queueName, m.groupName, m.msgID).Err()
	if err != nil {
		common.Warn("Message Ack error", zap.Error(err))
		return false
	}
	return true
}

// GetMessage returns the message data
func (m *Message) GetMessage() map[string]interface{} {
	return m.message
}

// GetMsgID returns the message ID
func (m *Message) GetMsgID() string {
	return m.msgID
}

// GetPendingMsg gets pending messages
func (r *Client) GetPendingMsg(ctx context.Context, queue, groupName string) ([]redis.XPendingExt, error) {
	if r.client == nil {
		return nil, nil
	}

	messages, err := r.client.XPendingExt(ctx, &redis.XPendingExtArgs{
		Stream: queue,
		Group:  groupName,
		Start:  "-",
		End:    "+",
		Count:  10,
	}).Result()
	if err != nil {
		if err.Error() != "No such key" {
			common.Warn("Redis GetPendingMsg error", zap.Error(err))
		}
		return nil, err
	}
	return messages, nil
}

// RequeueMsg re-enqueues a message
func (r *Client) RequeueMsg(ctx context.Context, queue, groupName, msgID string) {
	if r.client == nil {
		return
	}

	for i := 0; i < 3; i++ {
		msgs, err := r.client.XRange(ctx, queue, msgID, msgID).Result()
		if err != nil {
			common.Warn("Redis RequeueMsg XRange error", zap.Error(err))
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if len(msgs) == 0 {
			return
		}

		r.client.XAdd(ctx, &redis.XAddArgs{
			Stream: queue,
			Values: msgs[0].Values,
		})
		r.client.XAck(ctx, queue, groupName, msgID)
		return
	}
}

// QueueInfo returns queue group info
func (r *Client) QueueInfo(ctx context.Context, queue, groupName string) (map[string]interface{}, error) {
	if r.client == nil {
		return nil, nil
	}

	for i := 0; i < 3; i++ {
		groups, err := r.client.XInfoGroups(ctx, queue).Result()
		if err != nil {
			common.Warn("Redis QueueInfo error", zap.Error(err))
			time.Sleep(100 * time.Millisecond)
			continue
		}

		for _, g := range groups {
			if g.Name == groupName {
				return map[string]interface{}{
					"name":           g.Name,
					"consumers":      g.Consumers,
					"pending":        g.Pending,
					"last_delivered": g.LastDeliveredID,
				}, nil
			}
		}
		return nil, nil
	}
	return nil, nil
}

// DeleteIfEqual deletes key if its value equals expected value atomically.
func (r *Client) DeleteIfEqual(ctx context.Context, key, expectedValue string) (bool, error) {
	if r == nil || r.client == nil {
		return false, errors.New("kvrocks client is not initialized")
	}
	if r.luaDeleteIfEqual == nil {
		return false, errors.New("kvrocks delete-if-equal script is not initialized")
	}
	result, err := r.luaDeleteIfEqual.Run(ctx, r.client, []string{key}, expectedValue).Int64()
	if err != nil {
		common.Warn("Redis DeleteIfEqual error", zap.String("key", key), zap.Error(err))
		return false, fmt.Errorf("delete key %q if value matches: %w", key, err)
	}
	return result == 1, nil
}

// Delete deletes a key
func (r *Client) Delete(ctx context.Context, key string) bool {
	if r.client == nil {
		return false
	}
	if err := r.client.Del(ctx, key).Err(); err != nil {
		common.Warn("Redis Delete error", zap.String("key", key), zap.Error(err))
		return false
	}
	return true
}

// deleteBatchSize bounds a single DEL command issued by DeleteMany. The previous
// unbounded DEL scaled its argument list with the task manifest size; splitting
// keeps each command small (avoids Redis/kvrocks proto-size limits and long
// single-threaded stalls) at the cost of losing strict atomicity across the whole
// batch. That loss is acceptable because cache reclaim is best-effort and TTL is
// the fallback. Declared as a var (not a const) so tests can shrink it to
// exercise the multi-batch path; production always uses the default.
var deleteBatchSize = 1024

// splitIntoBatches partitions keys into chunks of at most size, preserving input
// order within and across chunks. A non-positive size degrades to one key per
// chunk so the helper never emits an infinite or empty loop. No key is dropped
// or duplicated; an empty input yields nil.
func splitIntoBatches(keys []string, size int) [][]string {
	if size <= 0 {
		size = 1
	}
	if len(keys) == 0 {
		return nil
	}
	out := make([][]string, 0, (len(keys)+size-1)/size)
	for start := 0; start < len(keys); start += size {
		end := start + size
		if end > len(keys) {
			end = len(keys)
		}
		out = append(out, keys[start:end])
	}
	return out
}

// DeleteMany deletes multiple keys by issuing one DEL per batch of at most
// deleteBatchSize keys. A key that no longer exists is not an error (DEL reports
// only the count removed), so a purge that races a TTL expiration still completes
// instead of failing on a vanished key. An empty key list is a no-op: go-redis
// rejects a zero-argument DEL, and there is nothing to remove anyway. The overall
// result is false if any batch fails, but batches already issued are not rolled
// back — TTL reclaims the rest.
func (r *Client) DeleteMany(ctx context.Context, keys ...string) bool {
	if r.client == nil {
		return false
	}
	if len(keys) == 0 {
		return true
	}
	ok := true
	for _, batch := range splitIntoBatches(keys, deleteBatchSize) {
		if err := r.client.Del(ctx, batch...).Err(); err != nil {
			common.Warn("Redis DeleteMany error", zap.Strings("keys", batch), zap.Error(err))
			ok = false
		}
	}
	return ok
}

// Expire sets expiration on a key
func (r *Client) Expire(ctx context.Context, key string, exp time.Duration) bool {
	if r.client == nil {
		return false
	}
	if err := r.client.Expire(ctx, key, exp).Err(); err != nil {
		common.Warn("Redis Expire error", zap.String("key", key), zap.Error(err))
		return false
	}
	return true
}

// TTL gets remaining time to live of a key
func (r *Client) TTL(ctx context.Context, key string) time.Duration {
	if r.client == nil {
		return -2
	}
	ttl, err := r.client.TTL(ctx, key).Result()
	if err != nil {
		common.Warn("Redis TTL error", zap.String("key", key), zap.Error(err))
		return -2
	}
	return ttl
}

// DistributedLock distributed lock implementation
type DistributedLock struct {
	client          *Client
	lockKey         string
	lockValue       string
	timeout         time.Duration
	blockingTimeout time.Duration
}

// NewDistributedLock creates a new distributed lock
func NewDistributedLock(lockKey string, lockValue string, timeout time.Duration, blockingTimeout time.Duration) *DistributedLock {
	if globalClient == nil {
		return nil
	}
	if lockValue == "" {
		lockValue = uuid.New().String()
	}
	return &DistributedLock{
		client:          globalClient,
		lockKey:         lockKey,
		lockValue:       lockValue,
		timeout:         timeout,
		blockingTimeout: blockingTimeout,
	}
}

// Acquire acquires the lock. It returns false with a nil error when another
// owner holds the lock.
func (l *DistributedLock) Acquire(ctx context.Context) (bool, error) {
	if l == nil || l.client == nil {
		return false, errors.New("distributed lock client is not initialized")
	}
	// Remove a lock left by this owner before trying to acquire it again.
	if _, err := l.client.DeleteIfEqual(ctx, l.lockKey, l.lockValue); err != nil {
		return false, err
	}
	return l.client.SetNX(ctx, l.lockKey, l.lockValue, l.timeout)
}

// SpinAcquire keeps trying to acquire the lock. Returns the underlying
// transport error instead of silently logging it via SetNX so an outage
// surfaces immediately; ctx.Err() still wins when the context is
// cancelled mid-poll.
func (l *DistributedLock) SpinAcquire(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			acquired, err := l.Acquire(ctx)
			if err != nil {
				return err
			}
			if acquired {
				return nil
			}
			time.Sleep(10 * time.Second)
		}
	}
}

// Release releases the lock
func (l *DistributedLock) Release(ctx context.Context) bool {
	if l == nil || l.client == nil {
		return false
	}
	released, err := l.client.DeleteIfEqual(ctx, l.lockKey, l.lockValue)
	return err == nil && released
}

// TokenBucket token bucket rate limiter
type TokenBucket struct {
	client   *Client
	key      string
	capacity float64
	rate     float64
}

// NewTokenBucket creates a new token bucket
func NewTokenBucket(key string, capacity, rate float64) *TokenBucket {
	if globalClient == nil {
		return nil
	}
	return &TokenBucket{
		client:   globalClient,
		key:      key,
		capacity: capacity,
		rate:     rate,
	}
}

// Allow checks if request is allowed
func (tb *TokenBucket) Allow(ctx context.Context, cost float64) (bool, float64) {
	if tb.client == nil || tb.client.client == nil {
		return true, 0
	}
	now := float64(time.Now().Unix())

	result, err := tb.client.luaTokenBucket.Run(ctx, tb.client.client, []string{tb.key},
		tb.capacity, tb.rate, now, cost).Result()
	if err != nil {
		common.Warn("TokenBucket Allow error", zap.Error(err))
		return true, 0
	}

	values := result.([]interface{})
	allowed := values[0].(int64) == 1
	tokens := values[1].(int64)
	return allowed, float64(tokens)
}

// GetClient returns the underlying go-redis client for advanced usage
func (r *Client) GetClient() *redis.Client {
	return r.client
}

// EvalTokenBucketStrict is the fail-closed counterpart to TokenBucket.Allow.
// It surfaces Lua errors and the uninitialised-Redis case to the caller so
// security gates (e.g. webhook rate limiter) can deny on transport failure
// rather than silently passing traffic. The existing TokenBucket.Allow
// silently fails-open and is reserved for the chat driver path where
// transient Redis outages should not block traffic.
//
// Cost is fixed at 1.0; callers wanting variable cost should compose their
// own Lua. ctx is used for both the EVALSHA round-trip and the deadline.
func (r *Client) EvalTokenBucketStrict(
	ctx context.Context, key string, capacity, rate float64,
) (allowed bool, err error) {
	if r == nil || r.client == nil {
		return false, fmt.Errorf("redis: not initialised")
	}
	now := float64(time.Now().Unix())
	res, err := r.luaTokenBucket.Run(ctx, r.client, []string{key},
		capacity, rate, now, 1.0).Result()
	if err != nil {
		return false, fmt.Errorf("token bucket: %w", err)
	}
	values, ok := res.([]interface{})
	if !ok || len(values) < 1 {
		return false, fmt.Errorf("token bucket: malformed reply")
	}
	allowedI, ok := values[0].(int64)
	if !ok {
		return false, fmt.Errorf("token bucket: malformed reply")
	}
	return allowedI == 1, nil
}

// RandomSleep sleeps for random duration between min and max milliseconds
func RandomSleep(minMs, maxMs int) {
	duration := time.Duration(rand.Intn(maxMs-minMs)+minMs) * time.Millisecond
	time.Sleep(duration)
}
