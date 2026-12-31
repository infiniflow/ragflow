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
)

// quickSilverProProviderName is QuickSilver Pro's name in the provider catalogue.
const quickSilverProProviderName = "QuickSilver Pro"

// QuickSilverProModel drives QuickSilver Pro (https://api.quicksilverpro.io/v1),
// an OpenAI-compatible API for models of several vendors.
type QuickSilverProModel struct {
	*OpenAIAPICompatibleModel
}

// NewQuickSilverProModel creates a QuickSilver Pro driver.
func NewQuickSilverProModel(baseURL map[string]string, urlSuffix URLSuffix) *QuickSilverProModel {
	model := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	model.baseModel.AllowEmptyAPIKey = false
	model.adaptChatBody = adaptQuickSilverProChatBody
	return &QuickSilverProModel{OpenAIAPICompatibleModel: model}
}

// Name returns the driver name.
func (m *QuickSilverProModel) Name() string {
	return "quicksilver pro"
}

// NewInstance returns a driver bound to the given base URL.
func (m *QuickSilverProModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewQuickSilverProModel(baseURL, m.baseModel.URLSuffix)
}

// adaptQuickSilverProChatBody drops the shared fields that QuickSilver Pro
// answers with HTTP 400: do_sample, repetition_penalty, chat_template_kwargs
// and, for some models, an empty stop list. The Qwen models get the thinking
// switch in the thinking field, like the others.
func adaptQuickSilverProChatBody(reqBody map[string]any, cfg *ChatConfig, _ []Message) {
	for _, field := range []string{"do_sample", "repetition_penalty", "chat_template_kwargs"} {
		delete(reqBody, field)
	}
	if stop, ok := reqBody["stop"].([]string); ok && len(stop) == 0 {
		delete(reqBody, "stop")
	}
	if cfg != nil && cfg.Thinking != nil {
		thinking := "disabled"
		if *cfg.Thinking {
			thinking = "enabled"
		}
		reqBody["thinking"] = map[string]any{"type": thinking}
	}
}

// quickSilverProModelListItem is one model of GET /v1/models. ContextLength is
// not set for image and audio models.
type quickSilverProModelListItem struct {
	ID            string `json:"id"`
	ContextLength *int   `json:"context_length"`
}

// ListModels lists the chat models the API key can call. Image and audio models
// and the decision models Jev and Trio are left out, because they do not work
// with chat completions. The list states no output limit and no image input, so
// models of the bundled catalogue take both from there.
func (m *QuickSilverProModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	items, err := fetchModelList[quickSilverProModelListItem](ctx, &m.baseModel, "quicksilver pro", apiConfig)
	if err != nil {
		return nil, err
	}

	pm := GetProviderManager()
	models := make([]ListModelResponse, 0, len(items))
	for _, item := range items {
		name := strings.TrimSpace(item.ID)
		if name == "" || item.ContextLength == nil || strings.HasPrefix(name, "jev-") || strings.HasPrefix(name, "trio-") {
			continue
		}
		model := ListModelResponse{Name: name, ModelTypes: InferModelTypes(name), ModelTypesInferred: true}
		if pm != nil {
			if entry, err := pm.GetModelByName(quickSilverProProviderName, name); err == nil {
				applyCatalogModel(&model, entry)
				model.ModelTypesInferred = false
			}
		}
		model.ContextLength = item.ContextLength
		models = append(models, model)
	}
	return models, nil
}

// CheckConnection verifies the API key with a model-list call, which
// requires the key.
func (m *QuickSilverProModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}
