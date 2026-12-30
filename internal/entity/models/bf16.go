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
)

const bf16ProviderName = "BF16"

type BF16Model struct {
	*OpenAIAPICompatibleModel
}

func NewBF16Model(baseURL map[string]string, urlSuffix URLSuffix) *BF16Model {
	return &BF16Model{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *BF16Model) Name() string {
	return "bf16"
}

func (m *BF16Model) NewInstance(baseURL map[string]string) ModelDriver {
	return NewBF16Model(baseURL, m.baseModel.URLSuffix)
}

type bf16VisionExtension struct {
	BF16 *struct {
		SupportsVision *bool `json:"supports_vision"`
	} `json:"bf16"`
}

// ListModels fetches BF16's /models response and preserves live token limits
// and vision capability metadata (supports_vision, input_modalities,
// modalities.input, architecture.input_modalities, bf16.supports_vision).
// When a payload omits those fields, it falls back to the bundled
// conf/models/bf16.json catalog so multimodal models such as
// deepseek/deepseek-v4.1-flash-uncensored keep their vision capability instead
// of falling back to name-based inference.
func (m *BF16Model) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	return discoverOpenAIModels(ctx, &m.baseModel, apiConfig, openAIModelDiscoveryOptions{
		providerName:   bf16ProviderName,
		declaredVision: bf16DeclaredVision,
	})
}

// CheckConnection verifies connectivity with BF16's model-list endpoint.
func (m *BF16Model) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}

func bf16DeclaredVision(item openAIModelListItem, raw json.RawMessage) (bool, bool) {
	if item.SupportsVision != nil {
		return *item.SupportsVision, true
	}
	var ext bf16VisionExtension
	if json.Unmarshal(raw, &ext) == nil && ext.BF16 != nil && ext.BF16.SupportsVision != nil {
		return *ext.BF16.SupportsVision, true
	}
	return openAIDeclaredVision(item)
}
