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

package common

import (
	"context"
	"encoding/json"
	"strings"

	"ragflow/internal/ingestion/llmcache"
)

// LLMCacheScope isolates cached LLM responses by tenant and resolved model.
type LLMCacheScope struct {
	TenantID      string
	ModelIdentity string
}

// LLMCacheRequestKey hashes every model-facing input of one chat request.
// Internal retry plumbing is intentionally excluded so a prompt cached through
// GenJSON can also serve a direct Chat call with the same model-facing input.
func LLMCacheRequestKey(scope LLMCacheScope, req ChatRequest) string {
	payload, err := json.Marshal(struct {
		Version          string   `json:"version"`
		TenantID         string   `json:"tenant_id"`
		ModelIdentity    string   `json:"model_identity"`
		LLMID            string   `json:"llm_id"`
		SystemPrompt     string   `json:"system_prompt"`
		UserPrompt       string   `json:"user_prompt"`
		JSONMode         bool     `json:"json_mode"`
		JSONArray        bool     `json:"json_array"`
		Temperature      *float64 `json:"temperature,omitempty"`
		TopP             *float64 `json:"top_p,omitempty"`
		PresencePenalty  *float64 `json:"presence_penalty,omitempty"`
		FrequencyPenalty *float64 `json:"frequency_penalty,omitempty"`
		MaxTokens        *int     `json:"max_tokens,omitempty"`
		Thinking         *bool    `json:"thinking,omitempty"`
		DisableThinking  bool     `json:"disable_thinking"`
		BaseURL          string   `json:"base_url,omitempty"`
	}{
		Version:          "knowledge-compiler-llm-v1",
		TenantID:         scope.TenantID,
		ModelIdentity:    scope.ModelIdentity,
		LLMID:            req.LLMID,
		SystemPrompt:     req.SystemPrompt,
		UserPrompt:       req.UserPrompt,
		JSONMode:         req.JSONMode,
		JSONArray:        req.JSONArray,
		Temperature:      req.Temperature,
		TopP:             req.TopP,
		PresencePenalty:  req.PresencePenalty,
		FrequencyPenalty: req.FrequencyPenalty,
		MaxTokens:        req.MaxTokens,
		Thinking:         req.Thinking,
		DisableThinking:  req.DisableThinking,
		BaseURL:          req.BaseURL,
	})
	if err != nil {
		return ""
	}
	return llmcache.Key("knowledge-compiler-llm-v1", scope.TenantID, scope.ModelIdentity, string(payload))
}

// WithLLMCache wraps next with the prompt-keyed raw-response cache. The
// returned invoker must be wrapped by WithChatSettings outside (or called with
// already-effective request settings) so run-level overrides participate in
// the cache key.
func WithLLMCache(next ChatInvoker, cache *llmcache.Cache, scope LLMCacheScope) ChatInvoker {
	if next == nil || cache == nil || !cache.Enabled() {
		return next
	}
	return &llmCacheInvoker{next: next, cache: cache, scope: scope}
}

type llmCacheInvoker struct {
	next  ChatInvoker
	cache *llmcache.Cache
	scope LLMCacheScope
}

func (c *llmCacheInvoker) Chat(ctx context.Context, req ChatRequest) (*ChatResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := LLMCacheRequestKey(c.scope, req)
	content, err := c.cache.Do(ctx, c.scope.TenantID, key, func(loadCtx context.Context) (string, bool, error) {
		resp, err := c.next.Chat(loadCtx, req)
		if err != nil {
			return "", false, err
		}
		if resp == nil {
			return "", false, nil
		}
		return resp.Content, cacheableChatResponse(req, resp.Content), nil
	})
	if err != nil {
		return nil, err
	}
	return &ChatResponse{Content: content}, nil
}

// cacheableChatResponse rejects replies that GenJSON would retry, so a bad
// model response is never persisted and replayed on the next attempt.
func cacheableChatResponse(req ChatRequest, content string) bool {
	if strings.TrimSpace(content) == "" || strings.Contains(content, "**ERROR**") {
		return false
	}
	if !req.JSONMode {
		return true
	}
	repaired, err := RepairJSONText(content)
	if err != nil {
		return false
	}
	repaired = strings.TrimSpace(repaired)
	if req.JSONArray {
		var value any
		if json.Unmarshal([]byte(repaired), &value) != nil {
			return false
		}
		switch value.(type) {
		case map[string]any, []any:
			return true
		default:
			return false
		}
	}
	var object map[string]any
	return json.Unmarshal([]byte(repaired), &object) == nil
}
