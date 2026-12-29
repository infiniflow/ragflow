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
	"strings"
)

type WaferModel struct {
	*OpenAIAPICompatibleModel
}

// waferModelList is the GET /models response. Each entry carries the limits
// the model is served with under `wafer`.
type waferModelList struct {
	Data []struct {
		ID    string `json:"id"`
		Wafer struct {
			ContextLength   *int `json:"context_length"`
			MaxOutputTokens *int `json:"max_output_tokens"`
		} `json:"wafer"`
	} `json:"data"`
}

// NewWaferModel creates a Wafer driver. Wafer is a hosted API, so requests go
// through the strict SSRF guard: a base URL that resolves to a private or
// loopback address is refused unless ALLOW_ANY_HOST is set.
func NewWaferModel(baseURL map[string]string, urlSuffix URLSuffix) *WaferModel {
	model := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	model.baseModel.httpClient = common.GetSSRFHTTPClient()
	return &WaferModel{OpenAIAPICompatibleModel: model}
}

func (m *WaferModel) Name() string {
	return "wafer"
}

func (m *WaferModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewWaferModel(baseURL, m.baseModel.URLSuffix)
}

// ListModels lists the models with the context length and output limit the
// API reports for each, so a refreshed listing keeps them. Where the API
// reports no limit for a model, the one in the bundled catalog
// (conf/models/wafer.json) is kept. Types are inferred from the name and
// marked as inferred: the bundled catalog's types apply when the listings are
// merged. A response with no model list is an error, as in the shared
// OpenAI-compatible driver.
func (m *WaferModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	base := &m.baseModel
	if err := base.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}

	url, err := base.EndpointURL(apiConfig, base.URLSuffix.Models)
	if err != nil {
		return nil, err
	}

	body, err := base.doGetRequest(ctx, url, apiConfig, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}

	var list waferModelList
	if err = json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	if list.Data == nil {
		return nil, fmt.Errorf("invalid models list format")
	}

	var provider *Provider
	pm := GetProviderManager()
	if pm != nil {
		provider = pm.FindProvider("Wafer")
	}

	models := make([]ListModelResponse, 0, len(list.Data))
	for _, item := range list.Data {
		name := strings.TrimSpace(item.ID)
		inferred := InferModelTypes(name)
		if name == "" || len(inferred) == 0 {
			continue
		}
		model := ListModelResponse{Name: name, ModelTypes: inferred, ModelTypesInferred: true}
		if provider != nil {
			if known := pm.FindModel(provider, name); known != nil {
				model.ContextLength = known.ContextLength
				model.MaxOutput = known.MaxOutput
			}
		}
		if limit := item.Wafer.ContextLength; limit != nil && *limit > 0 {
			model.ContextLength = limit
		}
		if limit := item.Wafer.MaxOutputTokens; limit != nil && *limit > 0 {
			model.MaxOutput = limit
		}
		models = append(models, model)
	}
	return models, nil
}

// CheckConnection verifies the base URL and key with a model-list call.
func (m *WaferModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}
