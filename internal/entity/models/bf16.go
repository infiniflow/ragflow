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

type bf16ModelList struct {
	Data []bf16ModelListItem `json:"data"`
}

type bf16ModelListItem struct {
	ID               string   `json:"id"`
	ContextLength    *int     `json:"context_length"`
	ContextWindow    *int     `json:"context_window"`
	MaxOutputTokens  *int     `json:"max_output_tokens"`
	MaxTokens        *int     `json:"max_tokens"`
	SupportsVision   *bool    `json:"supports_vision"`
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

	var list bf16ModelList
	if err = json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if list.Data == nil {
		return nil, fmt.Errorf("invalid models list format")
	}

	pm := GetProviderManager()
	var provider *Provider
	if pm != nil {
		provider = pm.FindProvider(bf16ProviderName)
	}

	models := make([]ListModelResponse, 0, len(list.Data))
	for _, item := range list.Data {
		name := strings.TrimSpace(item.ID)
		if name == "" {
			continue
		}
		if outMods := bf16OutputModalities(item); len(outMods) > 0 && !bf16ContainsFold(outMods, "text") {
			continue
		}

		var entry *Model
		if pm != nil && provider != nil {
			entry = pm.FindModel(provider, name)
		}

		resp := ListModelResponse{Name: name}

		if ctxLen := bf16FirstPositiveInt(item.ContextLength, item.ContextWindow); ctxLen != nil {
			resp.ContextLength = ctxLen
		} else if entry != nil && entry.ContextLength != nil {
			v := *entry.ContextLength
			resp.ContextLength = &v
		}

		if maxOut := bf16FirstPositiveInt(item.MaxOutputTokens, item.MaxTokens); maxOut != nil {
			resp.MaxOutput = maxOut
		} else if entry != nil && entry.MaxOutput != nil {
			v := *entry.MaxOutput
			resp.MaxOutput = &v
		}

		if hasVision, declared := bf16DeclaredVision(item); declared {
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

		models = append(models, resp)
	}
	return models, nil
}

// CheckConnection verifies connectivity with BF16's model-list endpoint.
func (m *BF16Model) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}

func bf16FirstPositiveInt(values ...*int) *int {
	for _, ptr := range values {
		if ptr != nil && *ptr > 0 {
			v := *ptr
			return &v
		}
	}
	return nil
}

func bf16OutputModalities(item bf16ModelListItem) []string {
	if len(item.OutputModalities) > 0 {
		return item.OutputModalities
	}
	if len(item.Modalities.Output) > 0 {
		return item.Modalities.Output
	}
	return item.Architecture.OutputModalities
}

func bf16DeclaredVision(item bf16ModelListItem) (bool, bool) {
	if item.SupportsVision != nil {
		return *item.SupportsVision, true
	}
	if item.BF16 != nil && item.BF16.SupportsVision != nil {
		return *item.BF16.SupportsVision, true
	}
	for _, mods := range [][]string{
		item.InputModalities,
		item.Modalities.Input,
		item.Architecture.InputModalities,
	} {
		if len(mods) > 0 {
			return bf16ContainsFold(mods, "image"), true
		}
	}
	return false, false
}

func bf16ContainsFold(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), target) {
			return true
		}
	}
	return false
}
