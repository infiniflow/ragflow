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

// ModelCache stores model responses keyed by model, endpoint, and request.
// Callers cache raw model output and always re-run parsing and post-processing
// on a hit.
package models

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kaptinlin/jsonrepair"
	"golang.org/x/sync/singleflight"

	appcommon "ragflow/internal/common"
)

// Model cache setting names and defaults are shared by Admin and model callers.
const (
	modelCacheKeyPrefix = "model:v2:"
	modelCacheIndexKey  = "model:index:global"

	ModelCacheSettingMaxEntries = "model_cache.max_entries"
	ModelCacheSettingTTLHours   = "model_cache.ttl_hours"
	DefaultModelCacheMaxEntries = int64(10000)
	DefaultModelCacheTTLHours   = int64(24)
	MaxModelCacheEntries        = int64(1<<53 - 1)
	MaxModelCacheTTLHours       = int64((1<<63 - 1) / int64(time.Hour))
)

// ModelCacheBackend is the subset of the Kvrocks client used by the cache. The sorted
// set methods maintain a global expiry index for bounded capacity; the remaining
// methods store and read the cached response.
type ModelCacheBackend interface {
	GetModelCache(ctx context.Context, key string) (string, bool, error)
	Delete(ctx context.Context, key string) bool
	SetWithGlobalLimit(ctx context.Context, key, value string, exp time.Duration, maxEntries int64) (bool, int64, error)
	DeleteWithGlobalLimit(ctx context.Context, key string) error
}

// ModelCacheStats is a snapshot of process-wide cache counters.
type ModelCacheStats struct {
	Hits         int64
	Misses       int64
	Writes       int64
	WriteErrors  int64
	LookupErrors int64
	Evictions    int64
}

var stats struct {
	hits         atomic.Int64
	misses       atomic.Int64
	writes       atomic.Int64
	writeErrors  atomic.Int64
	lookupErrors atomic.Int64
	evictions    atomic.Int64
}

// SnapshotModelCacheStats returns the current process-wide cache counters.
func SnapshotModelCacheStats() ModelCacheStats {
	return ModelCacheStats{
		Hits:         stats.hits.Load(),
		Misses:       stats.misses.Load(),
		Writes:       stats.writes.Load(),
		WriteErrors:  stats.writeErrors.Load(),
		LookupErrors: stats.lookupErrors.Load(),
		Evictions:    stats.evictions.Load(),
	}
}

// RecordModelCacheEvictions records entries removed while applying an Admin
// limit or TTL change.
func RecordModelCacheEvictions(count int64) {
	if count > 0 {
		stats.evictions.Add(count)
	}
}

// Sub returns the counter delta from before to s.
func (s ModelCacheStats) Sub(before ModelCacheStats) ModelCacheStats {
	return ModelCacheStats{
		Hits:         s.Hits - before.Hits,
		Misses:       s.Misses - before.Misses,
		Writes:       s.Writes - before.Writes,
		WriteErrors:  s.WriteErrors - before.WriteErrors,
		LookupErrors: s.LookupErrors - before.LookupErrors,
		Evictions:    s.Evictions - before.Evictions,
	}
}

// ModelCacheOptions configures one ModelCache instance.
type ModelCacheOptions struct {
	TTL        time.Duration
	MaxEntries int64
}

// DefaultModelCacheOptions reads the deployment cache limits from the environment.
func DefaultModelCacheOptions() ModelCacheOptions {
	hours := appcommon.GetEnvInt(appcommon.EnvLLMCacheTTLHours, int(DefaultModelCacheTTLHours))
	if hours <= 0 || int64(hours) > MaxModelCacheTTLHours {
		hours = int(DefaultModelCacheTTLHours)
	}
	maxEntries := int64(appcommon.GetEnvInt(appcommon.EnvLLMCacheMaxEntries, int(DefaultModelCacheMaxEntries)))
	if maxEntries <= 0 || maxEntries > MaxModelCacheEntries {
		maxEntries = DefaultModelCacheMaxEntries
	}
	return ModelCacheOptions{
		TTL:        time.Duration(hours) * time.Hour,
		MaxEntries: maxEntries,
	}
}

// ModelCacheOption overrides one field of ModelCacheOptions.
type ModelCacheOption func(*ModelCacheOptions)

func WithModelCacheTTL(ttl time.Duration) ModelCacheOption {
	return func(o *ModelCacheOptions) {
		if ttl > 0 {
			o.TTL = ttl
		}
	}
}

func WithModelCacheMaxEntries(n int64) ModelCacheOption {
	return func(o *ModelCacheOptions) {
		if n > 0 && n <= MaxModelCacheEntries {
			o.MaxEntries = n
		}
	}
}

// ModelCache stores raw chat and embedding responses.
type ModelCache struct {
	backend    ModelCacheBackend
	ttl        time.Duration
	maxEntries int64
	group      singleflight.Group
	callID     atomic.Uint64
}

// NewModelCache returns a cache backed by backend, or nil when backend is nil.
func NewModelCache(backend ModelCacheBackend, opts ...ModelCacheOption) *ModelCache {
	if backend == nil {
		return nil
	}
	options := DefaultModelCacheOptions()
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}
	if options.TTL <= 0 {
		options.TTL = 24 * time.Hour
	}
	return &ModelCache{
		backend:    backend,
		ttl:        options.TTL,
		maxEntries: options.MaxEntries,
	}
}

// Enabled reports whether the cache can be used.
func (c *ModelCache) Enabled() bool {
	return c != nil && c.backend != nil
}

// ModelCacheKey hashes length-prefixed key parts into one namespaced cache key.
func ModelCacheKey(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		_, _ = fmt.Fprintf(h, "%d:%s\x00", len(part), part)
	}
	return modelCacheKeyPrefix + hex.EncodeToString(h.Sum(nil))
}

// Get returns a cached response. Cache lookup failures degrade to a miss.
func (c *ModelCache) Get(ctx context.Context, key string) (string, bool) {
	if !c.Enabled() || key == "" {
		return "", false
	}
	value, found, err := c.backend.GetModelCache(ctx, key)
	if err != nil {
		stats.lookupErrors.Add(1)
		return "", false
	}
	if !found || value == "" {
		return "", false
	}
	return value, true
}

func (c *ModelCache) delete(ctx context.Context, key string) {
	if !c.Enabled() || key == "" {
		return
	}
	if err := c.backend.DeleteWithGlobalLimit(ctx, key); err != nil {
		c.backend.Delete(ctx, key)
	}
}

// Do returns a cached response or invokes load. load reports whether its
// response is safe to cache; invalid model replies must return cacheable=false
// so a later retry asks the model again instead of replaying the bad answer.
// Concurrent misses for the same key are coalesced per process. A coalesced load
// may finish after this caller's context is canceled, so load must use only its
// owned state and must not mutate caller-owned inputs after returning.
func (c *ModelCache) Do(ctx context.Context, key string, load func(context.Context) (string, bool, error)) (string, error) {
	value, _, _, err := c.do(ctx, key, nil, func(loadCtx context.Context) (string, bool, any, error) {
		value, cacheable, err := load(loadCtx)
		return value, cacheable, nil, err
	})
	return value, err
}

type modelCacheDoResult struct {
	value   string
	loaded  bool
	ownerID uint64
	payload any
}

func (c *ModelCache) do(ctx context.Context, key string, valid func(string) bool, load func(context.Context) (string, bool, any, error)) (string, bool, any, error) {
	if err := ctx.Err(); err != nil {
		return "", false, nil, err
	}
	if !c.Enabled() || key == "" {
		value, _, payload, err := load(ctx)
		return value, true, payload, err
	}
	if value, ok := c.getValid(ctx, key, valid); ok {
		stats.hits.Add(1)
		return value, false, nil, nil
	}
	stats.misses.Add(1)
	ownerID := c.callID.Add(1)
	ch := c.group.DoChan(key, func() (any, error) {
		getCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		value, ok := c.getValid(getCtx, key, valid)
		cancel()
		if ok {
			stats.hits.Add(1)
			return modelCacheDoResult{value: value}, nil
		}
		deadline := time.Now().Add(5 * time.Minute)
		if callerDeadline, ok := ctx.Deadline(); ok && callerDeadline.Before(deadline) {
			deadline = callerDeadline
		}
		loadCtx, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline)
		defer cancel()
		value, cacheable, payload, err := load(loadCtx)
		if err != nil {
			return modelCacheDoResult{loaded: true, ownerID: ownerID, payload: payload}, err
		}
		if cacheable && value != "" {
			c.store(loadCtx, key, value)
		}
		return modelCacheDoResult{value: value, loaded: true, ownerID: ownerID, payload: payload}, nil
	})
	select {
	case <-ctx.Done():
		return "", false, nil, ctx.Err()
	case result := <-ch:
		loaded, _ := result.Val.(modelCacheDoResult)
		loadOwner := loaded.loaded && loaded.ownerID == ownerID
		if result.Err != nil {
			return "", loadOwner, loaded.payload, result.Err
		}
		return loaded.value, loadOwner, loaded.payload, nil
	}
}

func (c *ModelCache) getValid(ctx context.Context, key string, valid func(string) bool) (string, bool) {
	value, ok := c.Get(ctx, key)
	if !ok || valid == nil || valid(value) {
		return value, ok
	}
	c.delete(ctx, key)
	stats.lookupErrors.Add(1)
	return "", false
}

func (c *ModelCache) store(ctx context.Context, key, value string) {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	stored, evictions, err := c.backend.SetWithGlobalLimit(writeCtx, key, value, c.ttl, c.maxEntries)
	if err != nil {
		stats.writeErrors.Add(1)
		return
	}
	stats.evictions.Add(evictions)
	if stored {
		stats.writes.Add(1)
	}
}

// ModelCallTask identifies the work performed by one model call. Cache policy
// is resolved centrally from the task rather than passed by each caller.
type ModelCallTask string

const (
	ModelCallTaskKnowledgeCompiler        ModelCallTask = "knowledge_compiler"
	ModelCallTaskIngestionEmbedding       ModelCallTask = "ingestion_embedding"
	ModelCallTaskRetrievalEmbedding       ModelCallTask = "retrieval_embedding"
	ModelCallTaskSkillEmbedding           ModelCallTask = "skill_embedding"
	ModelCallTaskMemoryEmbedding          ModelCallTask = "memory_embedding"
	ModelCallTaskKeywordExtraction        ModelCallTask = "keyword_extraction"
	ModelCallTaskCrossLanguageTranslation ModelCallTask = "cross_language_translation"
	ModelCallTaskMetadataFilter           ModelCallTask = "metadata_filter"
	ModelCallTaskNavigationMerge          ModelCallTask = "navigation_merge"
	ModelCallTaskMemoryExtraction         ModelCallTask = "memory_extraction"
	ModelCallTaskExtractor                ModelCallTask = "extractor"
	ModelCallTaskCADVisionEnrichment      ModelCallTask = "cad_vision_enrichment"
	ModelCallTaskVisionEnhancement        ModelCallTask = "vision_enhancement"
	ModelCallTaskSpreadsheetParsing       ModelCallTask = "spreadsheet_parsing"
	ModelCallTaskPDFVision                ModelCallTask = "pdf_vision"
	ModelCallTaskMediaDescription         ModelCallTask = "media_description"
	ModelCallTaskQuestionRewrite          ModelCallTask = "question_rewrite"

	ModelCallTaskRelatedQuestions  ModelCallTask = "related_questions"
	ModelCallTaskInteractiveChat   ModelCallTask = "interactive_chat"
	ModelCallTaskDeepResearch      ModelCallTask = "deep_research"
	ModelCallTaskAgenticRAG        ModelCallTask = "agentic_rag"
	ModelCallTaskExternalModelAPI  ModelCallTask = "external_model_api"
	ModelCallTaskModelVerification ModelCallTask = "model_verification"
	ModelCallTaskGraphResponse     ModelCallTask = "graph_response"
	ModelCallTaskMindMapGeneration ModelCallTask = "mind_map_generation"
	ModelCallTaskAgentWorkflow     ModelCallTask = "agent_workflow"
)

func resolveModelCallTask(tasks []ModelCallTask) ModelCallTask {
	var task ModelCallTask
	for _, candidate := range tasks {
		if candidate != "" {
			task = candidate
		}
	}
	return task
}

var modelCacheTaskPolicy = map[ModelCallTask]bool{
	// Stable preprocessing, extraction, translation, and embedding calls benefit
	// from reuse. The complete normalized request is part of each key.
	ModelCallTaskKnowledgeCompiler:        true,
	ModelCallTaskIngestionEmbedding:       true,
	ModelCallTaskRetrievalEmbedding:       true,
	ModelCallTaskSkillEmbedding:           true,
	ModelCallTaskMemoryEmbedding:          true,
	ModelCallTaskKeywordExtraction:        true,
	ModelCallTaskCrossLanguageTranslation: true,
	ModelCallTaskMetadataFilter:           true,
	ModelCallTaskNavigationMerge:          true,
	ModelCallTaskMemoryExtraction:         true,
	ModelCallTaskExtractor:                true,
	ModelCallTaskCADVisionEnrichment:      true,
	ModelCallTaskQuestionRewrite:          true,
	ModelCallTaskVisionEnhancement:        true,
	ModelCallTaskSpreadsheetParsing:       true,
	ModelCallTaskPDFVision:                true,
	ModelCallTaskMediaDescription:         true,

	// Keep interactive generation, agent/tool decisions, and diagnostics live.
	// Related questions retain their configured variation; verification calls must
	// reach the provider to check current connectivity and credentials.
	ModelCallTaskRelatedQuestions:  false,
	ModelCallTaskInteractiveChat:   false,
	ModelCallTaskDeepResearch:      false,
	ModelCallTaskAgenticRAG:        false,
	ModelCallTaskExternalModelAPI:  false,
	ModelCallTaskModelVerification: false,
	ModelCallTaskGraphResponse:     false,
	ModelCallTaskMindMapGeneration: false,
	ModelCallTaskAgentWorkflow:     false,
}

var sharedModelCache struct {
	sync.RWMutex
	cache *ModelCache
}

// ConfigureModelCache installs the shared backend used by tasks enabled in
// modelCacheTaskPolicy. The first non-nil backend configures the process cache.
func ConfigureModelCache(backend ModelCacheBackend) {
	if backend == nil {
		return
	}
	sharedModelCache.Lock()
	defer sharedModelCache.Unlock()
	if sharedModelCache.cache == nil {
		sharedModelCache.cache = NewModelCache(backend)
	}
}

func modelCacheForTask(task ModelCallTask) *ModelCache {
	if !modelCacheTaskPolicy[task] {
		return nil
	}
	sharedModelCache.RLock()
	defer sharedModelCache.RUnlock()
	return sharedModelCache.cache
}

func clearProviderUsage(usage *appcommon.ModelUsage) {
	if usage == nil {
		return
	}
	usage.RequestID = ""
	usage.ResponseTimeMS = 0
	usage.ErrorMessage = ""
	usage.InputTokens = 0
	usage.OutputTokens = 0
	usage.TotalTokens = 0
}

// JSONResponseMode describes the accepted top-level shape used when deciding
// whether a successful JSON-mode response is safe to cache.
type JSONResponseMode string

const (
	JSONResponseModeUnspecified   JSONResponseMode = ""
	JSONResponseModeObject        JSONResponseMode = "object"
	JSONResponseModeObjectOrArray JSONResponseMode = "object-or-array"
)

type cacheMessage struct {
	Role             string                   `json:"role"`
	Content          any                      `json:"content"`
	Name             any                      `json:"name,omitempty"`
	ToolCallID       string                   `json:"tool_call_id,omitempty"`
	ToolCalls        []map[string]interface{} `json:"tool_calls,omitempty"`
	FunctionCall     any                      `json:"function_call,omitempty"`
	Refusal          any                      `json:"refusal,omitempty"`
	Audio            any                      `json:"audio,omitempty"`
	ReasoningContent string                   `json:"reasoning_content,omitempty"`
}

type chatCacheConfig struct {
	Stream             *bool            `json:"stream,omitempty"`
	Vision             *bool            `json:"vision,omitempty"`
	Thinking           *bool            `json:"thinking,omitempty"`
	MaxTokens          *int             `json:"max_tokens,omitempty"`
	Temperature        *float64         `json:"temperature,omitempty"`
	TopP               *float64         `json:"top_p,omitempty"`
	PresencePenalty    *float64         `json:"presence_penalty,omitempty"`
	FrequencyPenalty   *float64         `json:"frequency_penalty,omitempty"`
	RepetitionPenalty  *float64         `json:"repetition_penalty,omitempty"`
	DoSample           *bool            `json:"do_sample,omitempty"`
	Stop               *[]string        `json:"stop,omitempty"`
	ModelClass         *string          `json:"model_class,omitempty"`
	Effort             *string          `json:"effort,omitempty"`
	Verbosity          *string          `json:"verbosity,omitempty"`
	JSONMode           *bool            `json:"json_mode,omitempty"`
	JSONResponseMode   JSONResponseMode `json:"json_response_mode,omitempty"`
	RequireThinkingOff bool             `json:"require_thinking_off,omitempty"`
	Tools              any              `json:"tools,omitempty"`
	ToolChoice         *string          `json:"tool_choice,omitempty"`
	ToolChoiceValue    any              `json:"tool_choice_value,omitempty"`
}

type chatCacheRequest struct {
	Messages         []cacheMessage   `json:"messages"`
	Config           chatCacheConfig  `json:"config"`
	JSONResponseMode JSONResponseMode `json:"json_response_mode,omitempty"`
}

type cachedChatResponse struct {
	Answer          *string                  `json:"answer,omitempty"`
	ReasonContent   *string                  `json:"reason_content,omitempty"`
	ToolCalls       []map[string]interface{} `json:"tool_calls,omitempty"`
	ConfigToolCalls []map[string]interface{} `json:"config_tool_calls,omitempty"`
	NilResponse     bool                     `json:"nil_response,omitempty"`
}

type cachedStreamDelta struct {
	Content *string `json:"content,omitempty"`
	Reason  *string `json:"reason,omitempty"`
}

type cachedChatStream struct {
	Deltas    []cachedStreamDelta      `json:"deltas"`
	ToolCalls []map[string]interface{} `json:"tool_calls,omitempty"`
}

type chatCacheLoadOutput struct {
	response *ChatResponse
	config   *ChatConfig
	usage    *appcommon.ModelUsage
}

type embeddingCacheLoadOutput struct {
	embeddings []EmbeddingData
	usage      *appcommon.ModelUsage
}

type embeddingCacheRequest struct {
	Request EmbedRequest     `json:"request"`
	Config  *EmbeddingConfig `json:"config,omitempty"`
}

type modelCacheScope struct {
	operation string
	identity  []string
}

func (s modelCacheScope) key(request any) string {
	payload, err := json.Marshal(request)
	if err != nil {
		return ""
	}
	parts := []string{"model-cache-v2", s.operation}
	parts = append(parts, s.identity...)
	parts = append(parts, string(payload))
	return ModelCacheKey(parts...)
}

func chatModelCacheScope(operation, modelName string, driver ModelDriver, apiConfig *APIConfig, info *ModelInfo, modelID string) modelCacheScope {
	parts := []string{modelID, modelName}
	if driver != nil {
		parts = append(parts, driver.Name())
	}
	if info != nil {
		parts = append(parts, info.ID, info.GroupID, info.ProviderName, info.InstanceID, info.InstanceName)
	}
	region, baseURL := modelEndpointFingerprint(apiConfig)
	parts = append(parts, region, baseURL)
	return modelCacheScope{operation: operation, identity: parts}
}

func modelEndpointFingerprint(apiConfig *APIConfig) (region, baseURL string) {
	if apiConfig == nil {
		return "", ""
	}
	if apiConfig.Region != nil {
		region = strings.TrimSpace(*apiConfig.Region)
	}
	if apiConfig.BaseURL != nil {
		baseURL = strings.TrimRight(strings.TrimSpace(*apiConfig.BaseURL), "/")
	}
	return region, baseURL
}

func snapshotChatConfig(config *ChatConfig) chatCacheConfig {
	if config == nil {
		return chatCacheConfig{}
	}
	return chatCacheConfig{
		Stream: config.Stream, Vision: config.Vision, Thinking: config.Thinking,
		MaxTokens: config.MaxTokens, Temperature: config.Temperature, TopP: config.TopP,
		PresencePenalty: config.PresencePenalty, FrequencyPenalty: config.FrequencyPenalty,
		RepetitionPenalty: config.RepetitionPenalty,
		DoSample:          config.DoSample, Stop: config.Stop, ModelClass: config.ModelClass,
		Effort: config.Effort, Verbosity: config.Verbosity, JSONMode: config.JSONMode,
		JSONResponseMode:   config.JSONResponseMode,
		RequireThinkingOff: config.RequireThinkingOff,
		Tools:              config.Tools, ToolChoice: config.ToolChoice, ToolChoiceValue: config.ToolChoiceValue,
	}
}

func snapshotMessages(messages []Message) []cacheMessage {
	out := make([]cacheMessage, len(messages))
	for i, message := range messages {
		out[i] = cacheMessage{
			Role: message.Role, Content: message.Content, Name: message.Name,
			ToolCallID: message.ToolCallID, ToolCalls: message.ToolCalls,
			FunctionCall: message.FunctionCall, Refusal: message.Refusal, Audio: message.Audio,
			ReasoningContent: message.ReasoningContent,
		}
	}
	return out
}

func cloneMessages(messages []Message) []Message {
	if messages == nil {
		return nil
	}
	return cloneModelValue(messages).([]Message)
}

func cloneChatConfig(config *ChatConfig) *ChatConfig {
	if config == nil {
		return nil
	}
	return cloneModelValue(config).(*ChatConfig)
}

func cloneAPIConfig(config *APIConfig) *APIConfig {
	if config == nil {
		return nil
	}
	return cloneModelValue(config).(*APIConfig)
}

func cloneEmbedRequest(request EmbedRequest) EmbedRequest {
	return cloneModelValue(request).(EmbedRequest)
}

func cloneEmbeddingConfig(config *EmbeddingConfig) *EmbeddingConfig {
	if config == nil {
		return nil
	}
	return cloneModelValue(config).(*EmbeddingConfig)
}

func cloneModelUsage(usage *appcommon.ModelUsage) *appcommon.ModelUsage {
	if usage == nil {
		return nil
	}
	copy := *usage
	return &copy
}

func copyChatConfigOutputs(dst, src *ChatConfig) {
	if dst == nil || src == nil {
		return
	}
	if dst.ToolCallsResult != nil && src.ToolCallsResult != nil {
		*dst.ToolCallsResult = cloneToolCalls(*src.ToolCallsResult)
	}
	if dst.UsageResult != nil && src.UsageResult != nil {
		*dst.UsageResult = *src.UsageResult
	}
}

func cloneModelValue(value any) any {
	if value == nil {
		return nil
	}
	return cloneReflectValue(reflect.ValueOf(value)).Interface()
}

func cloneReflectValue(value reflect.Value) reflect.Value {
	if !value.IsValid() {
		return value
	}
	switch value.Kind() {
	case reflect.Interface:
		if value.IsNil() {
			return reflect.Zero(value.Type())
		}
		copy := reflect.New(value.Type()).Elem()
		copy.Set(cloneReflectValue(value.Elem()))
		return copy
	case reflect.Pointer:
		if value.IsNil() {
			return reflect.Zero(value.Type())
		}
		copy := reflect.New(value.Type().Elem())
		copy.Elem().Set(cloneReflectValue(value.Elem()))
		return copy
	case reflect.Map:
		if value.IsNil() {
			return reflect.Zero(value.Type())
		}
		copy := reflect.MakeMapWithSize(value.Type(), value.Len())
		iter := value.MapRange()
		for iter.Next() {
			copy.SetMapIndex(cloneReflectValue(iter.Key()), cloneReflectValue(iter.Value()))
		}
		return copy
	case reflect.Slice:
		if value.IsNil() {
			return reflect.Zero(value.Type())
		}
		copy := reflect.MakeSlice(value.Type(), value.Len(), value.Len())
		for i := 0; i < value.Len(); i++ {
			copy.Index(i).Set(cloneReflectValue(value.Index(i)))
		}
		return copy
	case reflect.Array:
		copy := reflect.New(value.Type()).Elem()
		for i := 0; i < value.Len(); i++ {
			copy.Index(i).Set(cloneReflectValue(value.Index(i)))
		}
		return copy
	case reflect.Struct:
		copy := reflect.New(value.Type()).Elem()
		copy.Set(value)
		for i := 0; i < value.NumField(); i++ {
			if copy.Field(i).CanSet() && value.Field(i).CanInterface() {
				copy.Field(i).Set(cloneReflectValue(value.Field(i)))
			}
		}
		return copy
	default:
		return value
	}
}

func cloneToolCalls(calls []map[string]interface{}) []map[string]interface{} {
	if calls == nil {
		return nil
	}
	return cloneModelValue(calls).([]map[string]interface{})
}

func chatResponseMode(config *ChatConfig) JSONResponseMode {
	if config == nil {
		return JSONResponseModeUnspecified
	}
	if config.JSONResponseMode != JSONResponseModeUnspecified {
		return config.JSONResponseMode
	}
	if config.JSONMode != nil && *config.JSONMode {
		return JSONResponseModeObject
	}
	return JSONResponseModeUnspecified
}

func (c *ModelCache) doChat(ctx context.Context, scope modelCacheScope, messages []Message, config *ChatConfig, load func(context.Context) (*ChatResponse, *ChatConfig, *appcommon.ModelUsage, error)) (*ChatResponse, bool, *chatCacheLoadOutput, error) {
	if c == nil || !c.Enabled() {
		response, driverConfig, usage, err := load(ctx)
		return response, false, &chatCacheLoadOutput{response: response, config: driverConfig, usage: usage}, err
	}
	request, responseMode := prepareChatCacheRequest(messages, config)
	key := scope.key(request)
	if key == "" {
		response, driverConfig, usage, err := load(ctx)
		return response, false, &chatCacheLoadOutput{response: response, config: driverConfig, usage: usage}, err
	}
	value, loaded, payload, err := c.do(ctx, key, func(value string) bool {
		var cached cachedChatResponse
		return json.Unmarshal([]byte(value), &cached) == nil && cacheableChatValue(cached, responseMode)
	}, func(loadCtx context.Context) (string, bool, any, error) {
		response, driverConfig, usage, err := load(loadCtx)
		loaded := &chatCacheLoadOutput{response: response, config: driverConfig, usage: usage}
		if err != nil {
			return "", false, loaded, err
		}
		encoded, cacheable, encodeErr := encodeChatCacheResponse(response, driverConfig, responseMode)
		if encodeErr != nil {
			return "", false, loaded, nil
		}
		return encoded, cacheable, loaded, nil
	})
	if err != nil {
		if loaded {
			output, _ := payload.(*chatCacheLoadOutput)
			if output != nil {
				return output.response, false, output, err
			}
		}
		return nil, !loaded, nil, err
	}
	if loaded {
		output, _ := payload.(*chatCacheLoadOutput)
		if output == nil {
			return nil, false, nil, fmt.Errorf("model cache: chat load returned no result")
		}
		return output.response, false, output, nil
	}
	var cached cachedChatResponse
	if err := json.Unmarshal([]byte(value), &cached); err != nil {
		return nil, true, nil, err
	}
	if cached.NilResponse {
		return nil, true, nil, nil
	}
	applyCachedToolCalls(config, cached.ConfigToolCalls)
	return decodeCachedChatResponse(cached), true, nil, nil
}

func (c *ModelCache) doChatStream(ctx context.Context, scope modelCacheScope, messages []Message, config *ChatConfig, sender func(*string, *string) error, load func(context.Context, func(*string, *string) error) error) (bool, error) {
	if c == nil || !c.Enabled() || sender == nil {
		return false, load(ctx, sender)
	}
	request, responseMode := prepareChatCacheRequest(messages, config)
	key := scope.key(request)
	if key == "" {
		return false, load(ctx, sender)
	}
	if value, ok := c.getValid(ctx, key, func(value string) bool {
		var cached cachedChatStream
		return json.Unmarshal([]byte(value), &cached) == nil && cacheableChatStream(cached, responseMode)
	}); ok {
		stats.hits.Add(1)
		return replayCachedChatStream(value, config, sender)
	}
	stats.misses.Add(1)
	cached := cachedChatStream{}
	wrappedSender := func(content, reason *string) error {
		cached.Deltas = append(cached.Deltas, cachedStreamDelta{Content: cloneString(content), Reason: cloneString(reason)})
		return sender(content, reason)
	}
	if err := load(ctx, wrappedSender); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if config != nil && config.ToolCallsResult != nil {
		cached.ToolCalls = cloneToolCalls(*config.ToolCallsResult)
	}
	encoded, err := json.Marshal(cached)
	if err != nil {
		return false, nil
	}
	if cacheableChatStream(cached, responseMode) {
		c.store(ctx, key, string(encoded))
	}
	return false, nil
}

func (c *ModelCache) doEmbedding(ctx context.Context, scope modelCacheScope, request EmbedRequest, config *EmbeddingConfig, load func(context.Context) ([]EmbeddingData, *appcommon.ModelUsage, error)) ([]EmbeddingData, bool, *appcommon.ModelUsage, error) {
	if c == nil || !c.Enabled() {
		embeddings, usage, err := load(ctx)
		return embeddings, false, usage, err
	}
	key := scope.key(embeddingCacheRequest{Request: request, Config: config})
	if key == "" {
		embeddings, usage, err := load(ctx)
		return embeddings, false, usage, err
	}
	value, loaded, payload, err := c.do(ctx, key, func(value string) bool {
		var cached []EmbeddingData
		return json.Unmarshal([]byte(value), &cached) == nil && validEmbeddingResponse(cached, len(request.Texts))
	}, func(loadCtx context.Context) (string, bool, any, error) {
		embeddings, usage, err := load(loadCtx)
		output := &embeddingCacheLoadOutput{embeddings: embeddings, usage: usage}
		if err != nil {
			return "", false, output, err
		}
		cached := cloneEmbeddings(embeddings)
		for i := range cached {
			cached[i].TokenCount = 0
		}
		encoded, err := json.Marshal(cached)
		if err != nil {
			return "", false, output, nil
		}
		return string(encoded), validEmbeddingResponse(embeddings, len(request.Texts)), output, nil
	})
	if err != nil {
		if loaded {
			output, _ := payload.(*embeddingCacheLoadOutput)
			if output != nil {
				return output.embeddings, false, output.usage, err
			}
		}
		return nil, !loaded, nil, err
	}
	if loaded {
		output, _ := payload.(*embeddingCacheLoadOutput)
		if output == nil {
			return nil, false, nil, fmt.Errorf("model cache: embedding load returned no result")
		}
		return output.embeddings, false, output.usage, nil
	}
	var embeddings []EmbeddingData
	if err := json.Unmarshal([]byte(value), &embeddings); err != nil {
		return nil, true, nil, err
	}
	return embeddings, true, nil, nil
}

func prepareChatCacheRequest(messages []Message, config *ChatConfig) (chatCacheRequest, JSONResponseMode) {
	responseMode := chatResponseMode(config)
	return chatCacheRequest{Messages: snapshotMessages(messages), Config: snapshotChatConfig(config), JSONResponseMode: responseMode}, responseMode
}

func encodeChatCacheResponse(response *ChatResponse, config *ChatConfig, responseMode JSONResponseMode) (string, bool, error) {
	cached := cachedChatResponse{NilResponse: response == nil}
	cacheable := false
	if response != nil {
		cached.Answer = cloneString(response.Answer)
		cached.ReasonContent = cloneString(response.ReasonContent)
		cached.ToolCalls = cloneToolCalls(response.ToolCalls)
		cacheable = cacheableChatResponse(response, responseMode)
	}
	if config != nil && config.ToolCallsResult != nil {
		cached.ConfigToolCalls = cloneToolCalls(*config.ToolCallsResult)
		if response != nil && len(cached.ConfigToolCalls) > 0 {
			validation := *response
			validation.ToolCalls = append(cloneToolCalls(response.ToolCalls), cached.ConfigToolCalls...)
			cacheable = cacheableChatResponse(&validation, responseMode)
		}
	}
	encoded, err := json.Marshal(cached)
	return string(encoded), cacheable, err
}

func decodeCachedChatResponse(cached cachedChatResponse) *ChatResponse {
	return &ChatResponse{
		Answer: cloneString(cached.Answer), ReasonContent: cloneString(cached.ReasonContent),
		ToolCalls: cloneToolCalls(cached.ToolCalls),
	}
}

func applyCachedToolCalls(config *ChatConfig, calls []map[string]interface{}) {
	if config != nil && config.ToolCallsResult != nil {
		*config.ToolCallsResult = cloneToolCalls(calls)
	}
}

func replayCachedChatStream(value string, config *ChatConfig, sender func(*string, *string) error) (bool, error) {
	var cached cachedChatStream
	if err := json.Unmarshal([]byte(value), &cached); err != nil {
		return true, err
	}
	for _, delta := range cached.Deltas {
		if err := sender(cloneString(delta.Content), cloneString(delta.Reason)); err != nil {
			return true, err
		}
	}
	applyCachedToolCalls(config, cached.ToolCalls)
	if config != nil && config.UsageResult != nil {
		*config.UsageResult = TokenUsage{}
	}
	return true, nil
}

func cacheableChatResponse(response *ChatResponse, responseMode JSONResponseMode) bool {
	if response == nil {
		return false
	}
	answer := ""
	if response.Answer != nil {
		answer = strings.TrimSpace(*response.Answer)
	}
	if strings.Contains(answer, "**ERROR**") {
		return false
	}
	if answer == "" && strings.TrimSpace(valueOrEmpty(response.ReasonContent)) == "" && len(response.ToolCalls) == 0 {
		return false
	}
	return validJSONResponse(answer, responseMode)
}

func cacheableChatValue(response cachedChatResponse, responseMode JSONResponseMode) bool {
	if response.NilResponse {
		return false
	}
	return cacheableChatResponse(&ChatResponse{
		Answer: response.Answer, ReasonContent: response.ReasonContent,
		ToolCalls: append(append([]map[string]interface{}(nil), response.ToolCalls...), response.ConfigToolCalls...),
	}, responseMode)
}

func cacheableChatStream(stream cachedChatStream, responseMode JSONResponseMode) bool {
	var answer, reasoning strings.Builder
	for _, delta := range stream.Deltas {
		if delta.Content != nil {
			answer.WriteString(*delta.Content)
		}
		if delta.Reason != nil {
			reasoning.WriteString(*delta.Reason)
		}
	}
	content := strings.TrimSpace(answer.String())
	if strings.Contains(content, "**ERROR**") {
		return false
	}
	if content == "" && strings.TrimSpace(reasoning.String()) == "" && len(stream.ToolCalls) == 0 {
		return false
	}
	return validJSONResponse(content, responseMode)
}

func validJSONResponse(answer string, mode JSONResponseMode) bool {
	if mode == JSONResponseModeUnspecified {
		return true
	}
	if answer == "" {
		return false
	}
	for _, candidate := range jsonResponseCandidates(answer) {
		if validJSONShape(candidate, mode) {
			return true
		}
		repaired, err := jsonrepair.Repair(candidate)
		if err == nil && validJSONShape(repaired, mode) {
			return true
		}
	}
	return false
}

func validJSONShape(answer string, mode JSONResponseMode) bool {
	var value any
	if json.Unmarshal([]byte(strings.TrimSpace(answer)), &value) != nil {
		return false
	}
	switch mode {
	case JSONResponseModeObject:
		_, ok := value.(map[string]any)
		return ok
	case JSONResponseModeObjectOrArray:
		switch value.(type) {
		case map[string]any, []any:
			return true
		default:
			return false
		}
	default:
		return false
	}
}

func jsonResponseCandidates(answer string) []string {
	answer = strings.TrimSpace(appcommon.StripThinkTrailing(answer))
	candidates := []string{answer}
	if start := strings.Index(answer, "```"); start >= 0 {
		body := answer[start+3:]
		if newline := strings.IndexByte(body, '\n'); newline >= 0 {
			body = body[newline+1:]
		} else {
			body = strings.TrimSpace(body)
			if strings.HasPrefix(strings.ToLower(body), "json") {
				body = strings.TrimSpace(body[4:])
			}
		}
		if end := strings.Index(body, "```"); end >= 0 {
			candidates = append(candidates, strings.TrimSpace(body[:end]))
		}
	}
	for _, delimiters := range [][2]string{{"{", "}"}, {"[", "]"}} {
		start := strings.Index(answer, delimiters[0])
		end := strings.LastIndex(answer, delimiters[1])
		if start >= 0 && end > start {
			candidates = append(candidates, answer[start:end+1])
		}
	}
	return candidates
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func cloneString(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func validEmbeddingResponse(embeddings []EmbeddingData, expected int) bool {
	if expected <= 0 || len(embeddings) != expected {
		return false
	}
	for _, embedding := range embeddings {
		if len(embedding.Embedding) == 0 {
			return false
		}
	}
	return true
}

func cloneEmbeddings(embeddings []EmbeddingData) []EmbeddingData {
	out := make([]EmbeddingData, len(embeddings))
	for i, embedding := range embeddings {
		out[i] = embedding
		out[i].Embedding = append([]float64(nil), embedding.Embedding...)
	}
	return out
}
