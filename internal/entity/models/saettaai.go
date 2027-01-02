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

// SaettaAIModel uses Saetta AI's OpenAI-compatible API.
type SaettaAIModel struct {
	*OpenAIAPICompatibleModel
}

// NewSaettaAIModel creates a Saetta AI driver.
func NewSaettaAIModel(baseURL map[string]string, urlSuffix URLSuffix) *SaettaAIModel {
	model := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	// The embedded driver allows blank keys and private hosts for local
	// servers. Saetta AI is a hosted service that needs a key.
	model.baseModel.AllowEmptyAPIKey = false
	model.baseModel.httpClient = common.GetSSRFHTTPClient()
	model.adaptChatBody = applySaettaAIEffort
	return &SaettaAIModel{OpenAIAPICompatibleModel: model}
}

// Name returns the driver name.
func (m *SaettaAIModel) Name() string {
	return "saetta ai"
}

// NewInstance returns a driver bound to the given base URL.
func (m *SaettaAIModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewSaettaAIModel(baseURL, m.baseModel.URLSuffix)
}

// applySaettaAIEffort sends the effort as reasoning_effort. Switched-off
// thinking wins over a stored effort: the API reads the shared thinking field
// and then answers without reasoning.
func applySaettaAIEffort(reqBody map[string]any, cfg *ChatConfig, _ []Message) {
	if cfg == nil || cfg.Effort == nil || (cfg.Thinking != nil && !*cfg.Thinking) {
		return
	}
	switch effort := strings.ToLower(strings.TrimSpace(*cfg.Effort)); effort {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra":
		reqBody["reasoning_effort"] = effort
	}
}

// ListModels lists the models the API key can call. The list gives names only,
// so the limits and the image input come from the bundled catalog.
func (m *SaettaAIModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	return listCatalogModels(ctx, &m.baseModel, apiConfig, "Saetta AI", func(item catalogModelFields) catalogModelEntry {
		return catalogModelEntry{catalogModelFields: item}
	})
}

// CheckConnection verifies the API key with a model-list call, which needs a
// valid key.
func (m *SaettaAIModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}
