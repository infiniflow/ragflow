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
	"slices"
	"strings"
)

// Tokenlane uses OpenRouter's chat, streaming, embedding and reranking formats.
type TokenlaneModel struct {
	*OpenRouterModel
}

func NewTokenlaneModel(baseURL map[string]string, urlSuffix URLSuffix) *TokenlaneModel {
	if urlSuffix.Decision == "" {
		urlSuffix.Decision = systemOneDefaultSuffix
	}
	return &TokenlaneModel{OpenRouterModel: NewOpenRouterModel(baseURL, urlSuffix)}
}

func (m *TokenlaneModel) Name() string {
	return "tokenlane"
}

func (m *TokenlaneModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewTokenlaneModel(baseURL, m.baseModel.URLSuffix)
}

func (m *TokenlaneModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	url, err := m.baseModel.EndpointURL(apiConfig, m.baseModel.URLSuffix.Models)
	if err != nil {
		return nil, err
	}
	// The catalog is public. In particular, listing it cannot validate an API key.
	body, err := m.baseModel.doGetRequest(ctx, url, nil, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}
	var catalog struct {
		Data []struct {
			ID                  string   `json:"id"`
			Context             int      `json:"context_length"`
			GuaranteedContext   int      `json:"guaranteed_context_length"`
			SupportedParameters []string `json:"supported_parameters"`
			TopProvider         struct {
				MaxCompletionTokens int `json:"max_completion_tokens"`
			} `json:"top_provider"`
			Architecture struct {
				Input  []string `json:"input_modalities"`
				Output []string `json:"output_modalities"`
			} `json:"architecture"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &catalog); err != nil {
		return nil, fmt.Errorf("tokenlane: decode model catalog: %w", err)
	}
	if catalog.Data == nil {
		return nil, fmt.Errorf("tokenlane: missing model catalog")
	}

	models := make([]ListModelResponse, 0, len(catalog.Data))
	for _, item := range catalog.Data {
		model := ListModelResponse{Name: strings.TrimSpace(item.ID)}
		// Image generators can also return text. They are not vision chat models.
		if model.Name == "" || len(item.Architecture.Output) != 1 {
			continue
		}
		switch item.Architecture.Output[0] {
		case "text":
			model.ModelTypes = []string{modelTypeChat}
			if slices.Contains(item.Architecture.Input, "image") {
				model.ModelTypes = append(model.ModelTypes, modelTypeVision)
			}
		case "embeddings":
			model.ModelTypes = []string{modelTypeEmbedding}
		case "rerank":
			model.ModelTypes = []string{modelTypeRerank}
		case "decisions":
			model.ModelTypes = []string{modelTypeDecision}
		default:
			continue
		}
		// Use a window that fits every route, even when the gateway fails over.
		if item.GuaranteedContext > 0 {
			model.ContextLength = new(item.GuaranteedContext)
		} else if item.Context > 0 {
			model.ContextLength = new(item.Context)
		}
		if item.TopProvider.MaxCompletionTokens > 0 {
			model.MaxOutput = new(item.TopProvider.MaxCompletionTokens)
		}
		model.PreferLiveContext = model.ContextLength != nil
		if slices.Contains(item.SupportedParameters, "tools") {
			model.Features = []string{FeatureTools}
		} else if item.SupportedParameters != nil {
			model.Features = []string{}
		}
		models = append(models, model)
	}
	return models, nil
}

func (m *TokenlaneModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	return m.VerifyCredentials(ctx, apiConfig)
}

// VerifyCredentials checks the inference key without running a billable model.
func (m *TokenlaneModel) VerifyCredentials(ctx context.Context, apiConfig *APIConfig) error {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return err
	}
	url, err := m.baseModel.EndpointURL(apiConfig, "key")
	if err != nil {
		return err
	}
	body, err := m.baseModel.doGetRequest(ctx, url, apiConfig, nonStreamCallTimeout)
	if err != nil {
		return err
	}
	var key struct {
		Data struct {
			Management *bool `json:"is_management_key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &key); err != nil || key.Data.Management == nil || *key.Data.Management {
		return fmt.Errorf("tokenlane: expected an inference key")
	}
	return nil
}

// Key spending limits are not an OpenRouter account balance.
func (m *TokenlaneModel) Balance(context.Context, *APIConfig) (map[string]any, error) {
	return nil, fmt.Errorf("%s: no such method: Balance", m.Name())
}
