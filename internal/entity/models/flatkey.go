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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"ragflow/internal/common"
)

// flatkeyProviderName is Flatkey's name in the provider catalogue.
const flatkeyProviderName = "Flatkey"

// flatkeyUserAgent is sent on every request. Flatkey logs the calling program,
// so its support can find the calls that RAGFlow made.
const flatkeyUserAgent = "RAGFlow"

// FlatkeyModel drives Flatkey (https://router.flatkey.ai/v1), a gateway that
// serves DeepSeek, GLM, Kimi, Qwen, MiniMax, Gemini and other models through
// OpenAI-compatible chat and model-list endpoints, and TypeSafe's Jev through
// the System One decision endpoint.
//
// The embedded OpenAIAPICompatibleModel supplies the shared plumbing. Chat
// requests are built here, because the models do not agree on how reasoning is
// switched and some refuse the thinking payload that the embedded driver adds.
type FlatkeyModel struct {
	*OpenAIAPICompatibleModel
}

// NewFlatkeyModel creates a Flatkey driver. Flatkey authenticates every call,
// so the driver does not keep the embedded driver's allowance for an empty
// API key.
func NewFlatkeyModel(baseURL map[string]string, urlSuffix URLSuffix) *FlatkeyModel {
	model := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	model.baseModel.AllowEmptyAPIKey = false
	model.baseModel.requestHeaders = setFlatkeyUserAgent
	return &FlatkeyModel{OpenAIAPICompatibleModel: model}
}

func setFlatkeyUserAgent(req *http.Request) {
	req.Header.Set("User-Agent", flatkeyUserAgent)
}

// Name returns the driver name.
func (m *FlatkeyModel) Name() string {
	return "flatkey"
}

// NewInstance returns a driver bound to the given base URL.
func (m *FlatkeyModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewFlatkeyModel(baseURL, m.baseModel.URLSuffix)
}

// flatkeyReasoning says how a model takes its reasoning level.
type flatkeyReasoning struct {
	// off is the reasoning_effort closest to switched-off reasoning. It is
	// empty for models that are switched off by thinking.type.
	off string
	// highest is the highest reasoning_effort the model accepts.
	highest string
	// replay is set for models that want the reasoning of earlier assistant
	// turns back once tools are in use, and that can be switched off.
	replay bool
}

// flatkeyReasoningFor returns how a model takes its reasoning level. A model
// it does not know gets no reasoning field and keeps its own default, because
// one refused value fails the whole request. GLM 5.4, MiniMax M4 and Gemini 4
// always reason, so "off" asks them for their lowest level. The values each
// model accepts are listed at
// https://docs.flatkey.ai/guides/pydantic-ai#change-the-model
func flatkeyReasoningFor(modelName string) (flatkeyReasoning, bool) {
	name := strings.ToLower(strings.TrimSpace(modelName))
	switch {
	case strings.HasPrefix(name, "deepseek-v4-"):
		return flatkeyReasoning{highest: "max", replay: true}, true
	case name == "kimi-k3":
		return flatkeyReasoning{off: "none", highest: "max", replay: true}, true
	case name == "glm-5.4":
		return flatkeyReasoning{off: "low", highest: "max"}, true
	case name == "minimax-m4", strings.HasPrefix(name, "gemini-4-"):
		return flatkeyReasoning{off: "low", highest: "high"}, true
	}
	return flatkeyReasoning{}, false
}

// missesFlatkeyReasoning reports whether an earlier assistant turn lacks the
// reasoning that a thinking model wants back: every assistant turn once the
// request offers tools, and every turn that called one. The tool loop gets
// here, because it keeps a turn's tool calls but not its reasoning.
func missesFlatkeyReasoning(chatModelConfig *ChatConfig, messages []Message) bool {
	offersTools := chatModelConfig != nil && chatModelConfig.Tools != nil
	for _, message := range messages {
		if message.Role == "assistant" && message.ReasoningContent == "" && (offersTools || len(message.ToolCalls) > 0) {
			return true
		}
	}
	return false
}

// applyFlatkeyReasoning turns the thinking switch and the effort into the
// field the model accepts. Switched-off thinking wins over an effort. With
// thinking on and no effort nothing is sent: these models reason by default.
// A model that would refuse the history for its missing reasoning answers
// this request without thinking.
func applyFlatkeyReasoning(reqBody map[string]any, modelName string, chatModelConfig *ChatConfig, messages []Message) {
	reasoning, known := flatkeyReasoningFor(modelName)
	if !known {
		return
	}

	effort, thinking := "", true
	if chatModelConfig != nil {
		if chatModelConfig.Effort != nil {
			effort = strings.ToLower(strings.TrimSpace(*chatModelConfig.Effort))
		}
		thinking = effort != "none" && (chatModelConfig.Thinking == nil || *chatModelConfig.Thinking)
	}
	if reasoning.replay && missesFlatkeyReasoning(chatModelConfig, messages) {
		thinking = false
	}
	if !thinking {
		if reasoning.off == "" {
			reqBody["thinking"] = map[string]any{"type": "disabled"}
		} else {
			reqBody["reasoning_effort"] = reasoning.off
		}
		return
	}

	switch effort {
	case "minimal", "low":
		reqBody["reasoning_effort"] = "low"
	case "medium", "high", "xhigh":
		reqBody["reasoning_effort"] = "high"
	case "max", "ultra":
		reqBody["reasoning_effort"] = reasoning.highest
	}
}

// buildFlatkeyRequestBody builds a Chat Completions request. It starts from
// the shared request builder, leaves out do_sample and an empty stop list,
// adds the reasoning field the model accepts, and sends the reasoning of
// earlier assistant turns back, which DeepSeek V4 requires once tools are in
// use.
func buildFlatkeyRequestBody(chatModelConfig *ChatConfig, modelName string, messages []Message, stream bool) map[string]any {
	reqBody := buildRequestBody(chatModelConfig, modelName, messages, stream)
	delete(reqBody, "do_sample")
	if stop, ok := reqBody["stop"].([]string); ok && len(stop) == 0 {
		delete(reqBody, "stop")
	}
	applyFlatkeyReasoning(reqBody, modelName, chatModelConfig, messages)

	if history, ok := reqBody["messages"].([]map[string]any); ok {
		for i, message := range messages {
			if message.Role == "assistant" && message.ReasoningContent != "" {
				history[i]["reasoning_content"] = message.ReasoningContent
			}
		}
	}

	if stream {
		reqBody["stream_options"] = map[string]any{"include_usage": true}
	}
	return reqBody
}

// ChatWithMessages sends multiple messages with roles and returns response
func (m *FlatkeyModel) ChatWithMessages(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, chatModelConfig *ChatConfig, modelUsage *common.ModelUsage) (*ChatResponse, error) {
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

	reqBody := buildFlatkeyRequestBody(chatModelConfig, modelName, messages, false)

	body, err := m.baseModel.doRequest(ctx, url, apiConfig, reqBody, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}

	return HandleNonStreamingResponse(ctx, body, modelUsage, chatModelConfig, OpenAIParserConfig)
}

// ChatStreamlyWithSender sends messages and streams response via sender function
func (m *FlatkeyModel) ChatStreamlyWithSender(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, chatModelConfig *ChatConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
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

	reqBody := buildFlatkeyRequestBody(chatModelConfig, modelName, messages, true)

	return m.baseModel.doStreamRequest(ctx, url, apiConfig, reqBody, streamCallTimeout, func(body io.ReadCloser) error {
		return HandleStreamingResponse(body, modelUsage, chatModelConfig, OpenAIParserConfig, sender)
	})
}

// flatkeyModelList is the response of GET /v1/models.
type flatkeyModelList struct {
	Models []flatkeyModelListItem `json:"data"`
}

// flatkeyModelListItem is one model of the list. Type is "text", "image",
// "video" or "audio", and ContextLength is set for text models only.
type flatkeyModelListItem struct {
	ID            string `json:"id"`
	Type          string `json:"type"`
	ContextLength *int   `json:"context_length"`
}

// ListModels lists the text models the API key can call. Picture, video and
// audio models are left out, because they do not work with chat completions.
// The list states no output limit and no image input, so models of the
// Flatkey catalogue take both from there; other models get name-inferred
// types.
func (m *FlatkeyModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	modelsSuffix := strings.Trim(strings.TrimSpace(m.baseModel.URLSuffix.Models), "/")
	if modelsSuffix == "" {
		return nil, fmt.Errorf("flatkey: models URL suffix is not configured")
	}
	url, err := m.baseModel.EndpointURL(apiConfig, modelsSuffix)
	if err != nil {
		return nil, err
	}
	body, err := m.baseModel.doGetRequest(ctx, url, apiConfig, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}
	var modelList flatkeyModelList
	if err = json.Unmarshal(body, &modelList); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if modelList.Models == nil {
		return nil, fmt.Errorf("invalid models list format")
	}

	var provider *Provider
	pm := GetProviderManager()
	if pm != nil {
		provider = pm.FindProvider(flatkeyProviderName)
	}

	models := make([]ListModelResponse, 0, len(modelList.Models))
	for _, item := range modelList.Models {
		name := strings.TrimSpace(item.ID)
		if name == "" || (item.Type != "" && item.Type != "text") {
			continue
		}
		model := ListModelResponse{
			Name:               name,
			ModelTypes:         flatkeyModelTypes(name),
			ModelTypesInferred: true,
		}
		if item.ContextLength != nil && *item.ContextLength > 0 {
			model.ContextLength = item.ContextLength
		}
		if provider != nil {
			if entry := pm.FindModel(provider, name); entry != nil {
				if len(entry.ModelTypes) > 0 {
					model.ModelTypes = append([]string(nil), entry.ModelTypes...)
					model.ModelTypesInferred = false
				}
				if model.ContextLength == nil {
					model.ContextLength = entry.ContextLength
				}
				model.MaxOutput = entry.MaxOutput
			}
		}
		models = append(models, model)
	}
	return models, nil
}

// flatkeyModelTypes infers a listed model's types from its name. The shared
// name rules do not know Jev, TypeSafe's decision model, which cannot chat.
func flatkeyModelTypes(modelName string) []string {
	name := strings.ToLower(modelName)
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	if strings.HasPrefix(name, "jev-") {
		return []string{modelTypeDecision}
	}
	return InferModelTypes(modelName)
}

// CheckConnection verifies the API key with a model-list call, which
// requires the key.
func (m *FlatkeyModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}

// Decide asks a decision model such as Jev the given questions about a state.
func (m *FlatkeyModel) Decide(ctx context.Context, modelName *string, request *DecideRequest, apiConfig *APIConfig, modelUsage *common.ModelUsage) (*DecideResponse, error) {
	return m.baseModel.decideMap(ctx, modelName, request, apiConfig, modelUsage, "systemone", false, MaxDecisionQuestions)
}
