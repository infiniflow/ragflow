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

// flatkeyProviderName is Flatkey's name in the provider catalogue.
const flatkeyProviderName = "Flatkey"

// flatkeyUserAgent is sent on every request. Flatkey logs the calling program,
// so its support can find the calls that RAGFlow made.
const flatkeyUserAgent = "RAGFlow"

// FlatkeyModel drives Flatkey (https://router.flatkey.ai/v1), an AI
// infrastructure platform for image, video and text models. RAGFlow uses its
// text models through OpenAI-compatible chat and model-list endpoints, and
// TypeSafe's Jev through the System One decision endpoint.
type FlatkeyModel struct {
	*OpenAIAPICompatibleModel
}

// NewFlatkeyModel creates a Flatkey driver.
func NewFlatkeyModel(baseURL map[string]string, urlSuffix URLSuffix) *FlatkeyModel {
	model := newAttributedCompatibleModel(baseURL, urlSuffix, "User-Agent", flatkeyUserAgent)
	model.adaptChatBody = adaptFlatkeyChatBody
	return &FlatkeyModel{OpenAIAPICompatibleModel: model}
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
// here, because it keeps a turn's tool calls but not its reasoning. Kimi K3.1
// Pro always reasons and cannot be asked for an answer without it, so it does
// not complete a tool round until the loop keeps the reasoning too.
func missesFlatkeyReasoning(cfg *ChatConfig, messages []Message) bool {
	offersTools := cfg != nil && cfg.Tools != nil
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
func applyFlatkeyReasoning(reqBody map[string]any, cfg *ChatConfig, messages []Message) {
	modelName, _ := reqBody["model"].(string)
	reasoning, known := flatkeyReasoningFor(modelName)
	if !known {
		return
	}

	effort, thinking := "", true
	if cfg != nil {
		if cfg.Effort != nil {
			effort = strings.ToLower(strings.TrimSpace(*cfg.Effort))
		}
		thinking = effort != "none" && (cfg.Thinking == nil || *cfg.Thinking)
	}
	if reasoning.replay && missesFlatkeyReasoning(cfg, messages) {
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

// adaptFlatkeyChatBody adjusts the shared chat request body. The models do not
// agree on how reasoning is switched and some refuse the shared thinking
// fields, so each model gets the field it accepts instead. do_sample and an
// empty stop list are left out. The reasoning of earlier assistant turns goes
// back with them, which DeepSeek V4 requires once tools are in use.
func adaptFlatkeyChatBody(reqBody map[string]any, cfg *ChatConfig, messages []Message) {
	for _, field := range []string{"thinking", "chat_template_kwargs", "do_sample"} {
		delete(reqBody, field)
	}
	if stop, ok := reqBody["stop"].([]string); ok && len(stop) == 0 {
		delete(reqBody, "stop")
	}
	applyFlatkeyReasoning(reqBody, cfg, messages)

	if history, ok := reqBody["messages"].([]map[string]any); ok {
		for i, message := range messages {
			if message.Role == "assistant" && message.ReasoningContent != "" {
				history[i]["reasoning_content"] = message.ReasoningContent
			}
		}
	}
}

// flatkeyModelListItem is one model of GET /v1/models. Type is "text",
// "image", "video" or "audio", and ContextLength is set for text models only.
type flatkeyModelListItem struct {
	ID            string `json:"id"`
	Type          string `json:"type"`
	ContextLength *int   `json:"context_length"`
}

// ListModels lists the text models the API key can call. Picture, video and
// audio models are left out, because they do not work with chat completions.
func (m *FlatkeyModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	items, err := fetchModelList[flatkeyModelListItem](ctx, &m.baseModel, "flatkey", apiConfig)
	if err != nil {
		return nil, err
	}

	models := make([]ListModelResponse, 0, len(items))
	for _, item := range items {
		if name := strings.TrimSpace(item.ID); name != "" && (item.Type == "" || item.Type == "text") {
			models = append(models, flatkeyListedModel(name, item.ContextLength))
		}
	}
	return models, nil
}

// flatkeyListedModel describes one model of the list. The list states no
// output limit and no image input, so models of the Flatkey catalogue take
// both from there; other models get name-inferred types.
func flatkeyListedModel(name string, contextLength *int) ListModelResponse {
	model := ListModelResponse{Name: name, ModelTypes: InferModelTypes(name), ModelTypesInferred: true}
	if pm := GetProviderManager(); pm != nil {
		if entry, err := pm.GetModelByName(flatkeyProviderName, name); err == nil {
			applyCatalogModel(&model, entry)
			model.ModelTypesInferred = false
		}
	}
	if contextLength != nil && *contextLength > 0 {
		model.ContextLength = contextLength
	}
	return model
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
