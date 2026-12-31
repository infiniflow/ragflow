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
	"strings"

	"ragflow/internal/common"
)

// lebrelCheckModel and lebrelCheckMaxTokens set the chat call CheckConnection
// makes: the cheapest catalog model, a few output tokens at most. The check
// depends on that model being served. If Lebrel retires it, or an account
// cannot use it, the check fails with the API's own error even for a valid
// key, and this constant has to name another catalog model.
const (
	lebrelCheckModel     = "qwen/qwen3.8-flash"
	lebrelCheckMaxTokens = 8
)

// LebrelModel drives Lebrel (https://attested.lebrel.ai/v1), one
// OpenAI-compatible endpoint for an uncensored variant of DeepSeek V4.1 Flash
// served by Lebrel and for DeepSeek, Kimi, Qwen and GLM models it routes to
// their upstreams.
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
	model.adaptChatBody = adaptLebrelChatBody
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

// adaptLebrelChatBody adjusts the shared chat request body. It drops
// do_sample, which is not a Chat Completions parameter, and replaces the
// shared vLLM thinking fields, which this API refuses or ignores, with the
// ones the model's family takes.
func adaptLebrelChatBody(reqBody map[string]any, cfg *ChatConfig, _ []Message) {
	for _, field := range []string{"thinking", "chat_template_kwargs", "do_sample"} {
		delete(reqBody, field)
	}
	if cfg != nil {
		applyLebrelReasoning(reqBody, cfg)
	}
}

// applyLebrelReasoning writes the thinking switch and the effort. The switch
// differs by model family:
//
//   - lebrel/... (the uncensored edition) takes a boolean thinking and refuses
//     the {"type": ...} object.
//   - qwen/... takes a boolean enable_thinking; chat_template_kwargs is ignored,
//     so the model would keep reasoning when asked not to.
//   - deepseek/... and moonshotai/... take thinking {"type": "enabled" |
//     "disabled"}.
//   - z-ai/... (GLM) always reasons and GLM-5.3 Flash refuses a disabled
//     switch, so "off" is sent as the lowest effort, reasoning_effort low.
//
// Switched-off thinking wins over a stored effort. RAGFlow's chat paths
// (ChatModel.withDefaults, BuildChatConfig) always set Thinking, false unless
// enabled, so in the app thinking is off by default for every model. A model
// of another family gets no reasoning field and keeps its own default.
func applyLebrelReasoning(reqBody map[string]any, cfg *ChatConfig) {
	off := cfg.Thinking != nil && !*cfg.Thinking
	effort := lebrelEffort(cfg.Effort)
	if off {
		effort = ""
	}

	modelName, _ := reqBody["model"].(string)
	family, _, _ := strings.Cut(strings.ToLower(modelName), "/")
	switch family {
	case "lebrel":
		setOpt(reqBody, "thinking", cfg.Thinking)
	case "qwen":
		setOpt(reqBody, "enable_thinking", cfg.Thinking)
	case "deepseek", "moonshotai":
		if off {
			reqBody["thinking"] = map[string]any{"type": "disabled"}
		} else if cfg.Thinking != nil {
			reqBody["thinking"] = map[string]any{"type": "enabled"}
		}
	case "z-ai":
		if off {
			effort = "low"
		}
	default:
		return
	}
	if effort != "" {
		reqBody["reasoning_effort"] = effort
	}
}

// lebrelEffort maps a requested effort to low, high or max, the three levels
// every model of the catalog accepts; GLM-5.3 Flash refuses any other. The
// levels in between go where Lebrel's API puts them for its own edition:
// minimal is low, medium is high and xhigh is max. Any other value is not
// sent, and the model keeps its default.
func lebrelEffort(requested *string) string {
	if requested == nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(*requested)) {
	case "minimal", "low":
		return "low"
	case "medium", "high":
		return "high"
	case "xhigh", "max":
		return "max"
	}
	return ""
}

// CheckConnection verifies the API key. Lebrel's model list is public and
// answers any key, so the check is a short chat call, billed as one, which
// needs a valid key and a positive balance.
func (m *LebrelModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	thinking, maxTokens := false, lebrelCheckMaxTokens
	_, err := m.ChatWithMessages(ctx, lebrelCheckModel, []Message{{Role: "user", Content: "ping"}}, apiConfig,
		&ChatConfig{Thinking: &thinking, MaxTokens: &maxTokens}, &common.ModelUsage{})
	return err
}
