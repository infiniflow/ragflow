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
	"fmt"
	"io"
	"strings"

	"ragflow/internal/common"
)

// lebrelCheckModel and lebrelCheckMaxTokens set the chat call CheckConnection
// makes: the cheapest catalog model, a few output tokens at most.
const (
	lebrelCheckModel     = "qwen/qwen3.8-flash"
	lebrelCheckMaxTokens = 8
)

// LebrelModel drives Lebrel (https://attested.lebrel.ai/v1), one
// OpenAI-compatible endpoint for an uncensored variant of DeepSeek V4.1 Flash
// served by Lebrel and for DeepSeek, Kimi, Qwen and GLM models it routes to
// their upstreams.
//
// The embedded OpenAIAPICompatibleModel supplies the shared plumbing, the
// response parsing and the model list. Chat requests are built here because
// the reasoning switch differs by model family, and the vLLM payloads the
// embedded driver sends are refused or ignored:
//
//   - lebrel/... (the uncensored edition) takes a boolean thinking and refuses
//     the {"type": ...} object.
//   - qwen/... takes a boolean enable_thinking; chat_template_kwargs is ignored,
//     so the model would keep reasoning when asked not to.
//   - z-ai/... (GLM) always reasons and GLM-5.3 Flash refuses a disabled
//     switch, so "off" is sent as the lowest effort, reasoning_effort low.
//   - deepseek/... and moonshotai/... take thinking {"type": "enabled" |
//     "disabled"}.
type LebrelModel struct {
	*OpenAIAPICompatibleModel
}

// NewLebrelModel creates a Lebrel driver. Every chat call needs an API key, so
// the driver does not keep the embedded driver's allowance for an empty one.
// Lebrel is a public cloud endpoint, so the driver uses the SSRF-guarded
// client of the other cloud drivers instead of the embedded driver's client,
// which allows private and loopback hosts for local inference servers.
func NewLebrelModel(baseURL map[string]string, urlSuffix URLSuffix) *LebrelModel {
	model := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	model.baseModel.AllowEmptyAPIKey = false
	model.baseModel.httpClient = common.GetSSRFHTTPClient()
	return &LebrelModel{OpenAIAPICompatibleModel: model}
}

// Name returns the driver name.
func (m *LebrelModel) Name() string {
	return "lebrel"
}

// NewInstance returns a driver bound to the given base URL.
func (m *LebrelModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewLebrelModel(baseURL, m.baseModel.URLSuffix)
}

// applyLebrelReasoning writes the reasoning switch the model's family takes.
// It sends nothing when cfg carries no preference. RAGFlow's chat paths
// (ChatModel.withDefaults, BuildChatConfig) always set Thinking, false unless
// enabled, so in the app thinking is off by default for every model; a
// missing preference only reaches this driver when it is called directly.
func applyLebrelReasoning(reqBody map[string]any, modelName string, cfg *ChatConfig) {
	if cfg == nil {
		return
	}
	name := strings.ToLower(modelName)
	if strings.HasPrefix(name, "z-ai/") {
		// Thinking off wins over a stored effort: GLM cannot stop reasoning,
		// so off is the lowest effort.
		if cfg.Thinking != nil && !*cfg.Thinking {
			reqBody["reasoning_effort"] = "low"
			return
		}
		if cfg.Effort != nil {
			switch effort := strings.ToLower(strings.TrimSpace(*cfg.Effort)); effort {
			case "low", "high", "max":
				reqBody["reasoning_effort"] = effort
			}
		}
		return
	}
	if cfg.Thinking == nil {
		return
	}
	switch {
	case strings.HasPrefix(name, "lebrel/"):
		reqBody["thinking"] = *cfg.Thinking
	case strings.HasPrefix(name, "qwen/"):
		reqBody["enable_thinking"] = *cfg.Thinking
	case strings.HasPrefix(name, "deepseek/"), strings.HasPrefix(name, "moonshotai/"):
		thinkingType := "disabled"
		if *cfg.Thinking {
			thinkingType = "enabled"
		}
		reqBody["thinking"] = map[string]any{"type": thinkingType}
	}
}

// buildLebrelRequestBody builds a Chat Completions request. It starts from the
// shared request builder, drops do_sample, which is not a Chat Completions
// parameter, and adds the reasoning switch. Streaming requests ask for the
// usage of the final chunk.
func buildLebrelRequestBody(cfg *ChatConfig, modelName string, messages []Message, stream bool) map[string]any {
	reqBody := buildRequestBody(cfg, modelName, messages, stream)
	delete(reqBody, "do_sample")
	applyLebrelReasoning(reqBody, modelName, cfg)
	if stream {
		reqBody["stream_options"] = map[string]any{"include_usage": true}
	}
	return reqBody
}

// ChatWithMessages sends multiple messages with roles and returns response
func (m *LebrelModel) ChatWithMessages(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, chatModelConfig *ChatConfig, modelUsage *common.ModelUsage) (*ChatResponse, error) {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, fmt.Errorf("messages is empty")
	}

	url, err := m.baseModel.EndpointURL(apiConfig, m.baseModel.URLSuffix.Chat)
	if err != nil {
		return nil, err
	}

	reqBody := buildLebrelRequestBody(chatModelConfig, modelName, messages, false)

	body, err := m.baseModel.doRequest(ctx, url, apiConfig, reqBody, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}

	return HandleNonStreamingResponse(ctx, body, modelUsage, chatModelConfig, OpenAIParserConfig)
}

// ChatStreamlyWithSender sends messages and streams response via sender function
func (m *LebrelModel) ChatStreamlyWithSender(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, chatModelConfig *ChatConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return err
	}
	if len(messages) == 0 {
		return fmt.Errorf("messages is empty")
	}
	if sender == nil {
		return fmt.Errorf("sender is required")
	}
	if chatModelConfig != nil {
		chatModelConfig.ToolCallsResult = nil
		chatModelConfig.UsageResult = nil
	}

	url, err := m.baseModel.EndpointURL(apiConfig, m.baseModel.URLSuffix.Chat)
	if err != nil {
		return err
	}

	reqBody := buildLebrelRequestBody(chatModelConfig, modelName, messages, true)

	return m.baseModel.doStreamRequest(ctx, url, apiConfig, reqBody, streamCallTimeout, func(body io.ReadCloser) error {
		return HandleStreamingResponse(body, modelUsage, chatModelConfig, OpenAIParserConfig, sender)
	})
}

// CheckConnection verifies the API key. Lebrel's model list is public and
// answers any key, so the check is a short chat call, which needs a valid key
// and a positive balance.
func (m *LebrelModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	thinking, maxTokens := false, lebrelCheckMaxTokens
	_, err := m.ChatWithMessages(ctx, lebrelCheckModel, []Message{{Role: "user", Content: "ping"}}, apiConfig,
		&ChatConfig{Thinking: &thinking, MaxTokens: &maxTokens}, &common.ModelUsage{})
	return err
}
