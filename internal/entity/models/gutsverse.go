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
	"ragflow/internal/common"
	"slices"
	"strings"
)

// GutsVerseModel uses Guts Verse's OpenAI-compatible API.
type GutsVerseModel struct {
	*OpenAIAPICompatibleModel
}

// NewGutsVerseModel creates a Guts Verse driver.
func NewGutsVerseModel(baseURL map[string]string, urlSuffix URLSuffix) *GutsVerseModel {
	model := &GutsVerseModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
	// The embedded driver allows blank keys and private hosts for local
	// servers. Guts Verse is a hosted service that needs a key.
	model.baseModel.AllowEmptyAPIKey = false
	model.baseModel.httpClient = common.GetSSRFHTTPClient()
	return model
}

// Name returns the driver name.
func (m *GutsVerseModel) Name() string {
	return "guts verse"
}

// NewInstance returns a driver bound to the given base URL.
func (m *GutsVerseModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewGutsVerseModel(baseURL, m.baseModel.URLSuffix)
}

// gutsVerseModelList is the part of the GET /models response the driver reads.
type gutsVerseModelList struct {
	Models []struct {
		ID            string `json:"id"`
		Status        string `json:"status"`
		ContextLength *int   `json:"context_length"`
		Architecture  struct {
			InputModalities  []string `json:"input_modalities"`
			OutputModalities []string `json:"output_modalities"`
		} `json:"architecture"`
		TopProvider struct {
			MaxCompletionTokens *int `json:"max_completion_tokens"`
		} `json:"top_provider"`
		SupportedParameters []string `json:"supported_parameters"`
	} `json:"data"`
}

// ListModels lists the models that answer in text, with the limits, image
// input and tool support the list declares. The list also has image generation
// models, which this driver does not serve, and marks inactive models offline.
func (m *GutsVerseModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	body, err := m.get(ctx, apiConfig, m.baseModel.URLSuffix.Models)
	if err != nil {
		return nil, err
	}

	var list gutsVerseModelList
	if err = json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if list.Models == nil {
		return nil, fmt.Errorf("invalid models list format")
	}

	models := make([]ListModelResponse, 0, len(list.Models))
	for _, item := range list.Models {
		name := strings.TrimSpace(item.ID)
		if name == "" || item.Status == "offline" || !slices.Contains(item.Architecture.OutputModalities, "text") {
			continue
		}
		model := ListModelResponse{
			Name:          name,
			ContextLength: item.ContextLength,
			MaxOutput:     item.TopProvider.MaxCompletionTokens,
			ModelTypes:    []string{modelTypeChat},
		}
		if slices.Contains(item.Architecture.InputModalities, "image") {
			model.ModelTypes = append(model.ModelTypes, modelTypeVision)
		}
		if slices.Contains(item.SupportedParameters, "tools") {
			model.Features = []string{FeatureTools}
		}
		models = append(models, model)
	}
	return models, nil
}

// CheckConnection reads the key's own limits. The model list is public, so it
// cannot tell a valid key from a wrong one.
func (m *GutsVerseModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.get(ctx, apiConfig, "key")
	return err
}

func (m *GutsVerseModel) get(ctx context.Context, apiConfig *APIConfig, suffix string) ([]byte, error) {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	url, err := m.baseModel.EndpointURL(apiConfig, suffix)
	if err != nil {
		return nil, err
	}
	return m.baseModel.doGetRequest(ctx, url, apiConfig, nonStreamCallTimeout)
}
