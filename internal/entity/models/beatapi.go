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

type beatAPIModelListItem struct {
	catalogModelFields
	SupportsTools *bool    `json:"supports_tools"`
	Capabilities  []string `json:"capabilities"`
}

func (m *BeatAPIModel) ListModels(ctx context.Context, api *APIConfig) ([]ListModelResponse, error) {
	return listCatalogModels(ctx, &m.baseModel, api, beatAPIProviderName, beatAPIEntry)
}

func beatAPIEntry(item beatAPIModelListItem) catalogModelEntry {
	// Some speech models have no output metadata.
	if strings.HasSuffix(strings.ToLower(strings.TrimSpace(item.ID)), "-tts") {
		return catalogModelEntry{}
	}
	if item.SupportsTools == nil && len(item.Capabilities) > 0 {
		tools := containsFold(item.Capabilities, "tools") || containsFold(item.Capabilities, "工具")
		item.SupportsTools = &tools
	}
	return catalogModelEntry{
		catalogModelFields: item.catalogModelFields,
		tools:              item.SupportsTools,
		capabilities:       item.Capabilities,
		includeThinking:    true,
	}
}

// CheckConnection verifies connectivity and API key validity with BeatAPI's
// model-list endpoint.
func (m *BeatAPIModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}
