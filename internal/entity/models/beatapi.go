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
	"strings"

	"ragflow/internal/common"
)

const beatAPIProviderName = "BeatAPI"

// BeatAPIModel uses Anthropic Messages for Claude and OpenAI Chat Completions
// for the other text models. The public model list omits capability fields.
type BeatAPIModel struct {
	*OpenAIAPICompatibleModel
	claude *AnthropicModel
}

// NewBeatAPIModel creates a BeatAPI model driver.
func NewBeatAPIModel(baseURL map[string]string, urlSuffix URLSuffix) *BeatAPIModel {
	model := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	model.baseModel.httpClient = common.GetSSRFHTTPClient()
	model.baseModel.AllowEmptyAPIKey = false
	return &BeatAPIModel{
		OpenAIAPICompatibleModel: model,
		claude:                   NewAnthropicModel(baseURL, URLSuffix{Chat: "messages"}),
	}
}

// Name returns the driver name.
func (m *BeatAPIModel) Name() string {
	return "beatapi"
}

// NewInstance returns a driver bound to the given base URL.
func (m *BeatAPIModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewBeatAPIModel(baseURL, m.baseModel.URLSuffix)
}

func (m *BeatAPIModel) chatDriver(name string) ModelDriver {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(name)), "claude-") {
		return m.claude
	}
	return m.OpenAIAPICompatibleModel
}

func (m *BeatAPIModel) ChatWithMessages(ctx context.Context, name string, messages []Message, api *APIConfig, cfg *ChatConfig, usage *common.ModelUsage) (*ChatResponse, error) {
	return m.chatDriver(name).ChatWithMessages(ctx, name, messages, api, cfg, usage)
}

func (m *BeatAPIModel) ChatStreamlyWithSender(ctx context.Context, name string, messages []Message, api *APIConfig, cfg *ChatConfig, usage *common.ModelUsage, send func(*string, *string) error) error {
	return m.chatDriver(name).ChatStreamlyWithSender(ctx, name, messages, api, cfg, usage, send)
}

type beatAPIModelList struct {
	Data []beatAPIModelListItem `json:"data"`
}

type beatAPIModelListItem struct {
	ID               string   `json:"id"`
	ContextLength    *int     `json:"context_length"`
	ContextWindow    *int     `json:"context_window"`
	MaxOutputTokens  *int     `json:"max_output_tokens"`
	MaxTokens        *int     `json:"max_tokens"`
	SupportsVision   *bool    `json:"supports_vision"`
	SupportsTools    *bool    `json:"supports_tools"`
	Capabilities     []string `json:"capabilities"`
	InputModalities  []string `json:"input_modalities"`
	OutputModalities []string `json:"output_modalities"`
	Modalities       struct {
		Input  []string `json:"input"`
		Output []string `json:"output"`
	} `json:"modalities"`
	Architecture struct {
		InputModalities  []string `json:"input_modalities"`
		OutputModalities []string `json:"output_modalities"`
	} `json:"architecture"`
}

// ListModels fetches BeatAPI's /models response using the caller's current API
// key and preserves live token limits and vision metadata when returned. When
// the upstream response omits those fields, it falls back to the bundled
// conf/models/beatapi.json catalog so multimodal models such as
// claude-sonnet-5-5, gpt-6.3-astra, and deepseek-v4.1-flash keep their
// context_length, max_output, and vision model_types rather than falling back
// to name-based inference.
func (m *BeatAPIModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}

	url, err := m.baseModel.EndpointURL(apiConfig, m.baseModel.URLSuffix.Models)
	if err != nil {
		return nil, err
	}

	body, err := m.baseModel.doGetRequest(ctx, url, apiConfig, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}

	var list beatAPIModelList
	if err = json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if list.Data == nil {
		return nil, fmt.Errorf("invalid models list format")
	}

	pm := GetProviderManager()
	var provider *Provider
	if pm != nil {
		provider = pm.FindProvider(beatAPIProviderName)
	}

	models := make([]ListModelResponse, 0, len(list.Data))
	for _, item := range list.Data {
		name := strings.TrimSpace(item.ID)
		// The public list also includes speech models without output metadata.
		if name == "" || strings.HasSuffix(strings.ToLower(name), "-tts") {
			continue
		}
		if outMods := beatAPIOutputModalities(item); len(outMods) > 0 && !beatAPIContainsFold(outMods, "text") {
			continue
		}

		var entry *Model
		if pm != nil && provider != nil {
			entry = pm.FindModel(provider, name)
		}

		resp := ListModelResponse{Name: name}

		if ctxLen := beatAPIFirstPositiveInt(item.ContextLength, item.ContextWindow); ctxLen != nil {
			resp.ContextLength = ctxLen
		} else if entry != nil && entry.ContextLength != nil {
			v := *entry.ContextLength
			resp.ContextLength = &v
		}

		if maxOut := beatAPIFirstPositiveInt(item.MaxOutputTokens, item.MaxTokens); maxOut != nil {
			resp.MaxOutput = maxOut
		} else if entry != nil && entry.MaxOutput != nil {
			v := *entry.MaxOutput
			resp.MaxOutput = &v
		}

		if hasVision, declared := beatAPIDeclaredVision(item); declared {
			resp.ModelTypes = []string{modelTypeChat}
			if hasVision {
				resp.ModelTypes = append(resp.ModelTypes, modelTypeVision)
			}
			resp.ModelTypesInferred = false
		} else if entry != nil && len(entry.ModelTypes) > 0 {
			resp.ModelTypes = append([]string(nil), entry.ModelTypes...)
			resp.ModelTypesInferred = false
		} else {
			inferred := InferModelTypes(name)
			if len(inferred) == 0 {
				continue
			}
			resp.ModelTypes = inferred
			resp.ModelTypesInferred = true
		}

		if hasTools, declared := beatAPIDeclaredTools(item); declared {
			resp.FeaturesDeclared = true
			if hasTools {
				resp.Features = []string{FeatureTools}
			}
		}

		if entry != nil && entry.Thinking != nil {
			thinking := *entry.Thinking
			resp.Thinking = &thinking
		}

		models = append(models, resp)
	}
	return models, nil
}

// CheckConnection verifies connectivity and API key validity with BeatAPI's
// model-list endpoint.
func (m *BeatAPIModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}

func beatAPIFirstPositiveInt(values ...*int) *int {
	for _, ptr := range values {
		if ptr != nil && *ptr > 0 {
			v := *ptr
			return &v
		}
	}
	return nil
}

func beatAPIOutputModalities(item beatAPIModelListItem) []string {
	if len(item.OutputModalities) > 0 {
		return item.OutputModalities
	}
	if len(item.Modalities.Output) > 0 {
		return item.Modalities.Output
	}
	return item.Architecture.OutputModalities
}

func beatAPIDeclaredVision(item beatAPIModelListItem) (bool, bool) {
	if item.SupportsVision != nil {
		return *item.SupportsVision, true
	}
	for _, mods := range [][]string{
		item.InputModalities,
		item.Modalities.Input,
		item.Architecture.InputModalities,
	} {
		if len(mods) > 0 {
			return beatAPIContainsFold(mods, "image"), true
		}
	}
	if len(item.Capabilities) > 0 {
		return beatAPIContainsFold(item.Capabilities, "vision"), true
	}
	return false, false
}

func beatAPIDeclaredTools(item beatAPIModelListItem) (bool, bool) {
	if item.SupportsTools != nil {
		return *item.SupportsTools, true
	}
	if len(item.Capabilities) > 0 {
		return beatAPIContainsFold(item.Capabilities, "tools") || beatAPIContainsFold(item.Capabilities, "工具"), true
	}
	return false, false
}

func beatAPIContainsFold(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), target) {
			return true
		}
	}
	return false
}
