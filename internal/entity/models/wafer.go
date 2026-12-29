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
	"fmt"
	"ragflow/internal/common"
	"strings"
)

// waferProviderName is the provider's name in the bundled catalog
// (conf/models/wafer.json).
const waferProviderName = "Wafer"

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
// loopback address is refused unless ALLOW_ANY_HOST is set. GET /models
// answers without a key while chat does not, so the driver requires a key and
// a connection check cannot pass without one.
func NewWaferModel(baseURL map[string]string, urlSuffix URLSuffix) *WaferModel {
	model := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	model.baseModel.AllowEmptyAPIKey = false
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
// reports no limit for a model, the one in the bundled catalog is kept. Types
// are inferred from the name and marked as inferred: the bundled catalog's
// types apply when the listings are merged. A response with no model list is
// an error, as in the shared OpenAI-compatible driver.
func (m *WaferModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	var list waferModelList
	if err := m.baseModel.getModelList(ctx, apiConfig, &list); err != nil {
		return nil, err
	}
	entries := list.Data
	if entries == nil {
		return nil, fmt.Errorf("invalid models list format")
	}

	models := make([]ListModelResponse, 0, len(entries))
	for _, entry := range entries {
		name := strings.TrimSpace(entry.ID)
		inferred := InferModelTypes(name)
		if name == "" || len(inferred) == 0 {
			continue
		}
		contextLength, maxOutput := waferCatalogLimits(name)
		models = append(models, ListModelResponse{
			Name:               name,
			ModelTypes:         inferred,
			ModelTypesInferred: true,
			ContextLength:      waferLimit(entry.Wafer.ContextLength, contextLength),
			MaxOutput:          waferLimit(entry.Wafer.MaxOutputTokens, maxOutput),
		})
	}
	return models, nil
}

// waferCatalogLimits returns the context length and output limit the bundled
// catalog sets for a model: nil where it sets none or does not list the model.
func waferCatalogLimits(name string) (contextLength, maxOutput *int) {
	pm := GetProviderManager()
	if pm == nil {
		return nil, nil
	}
	provider := pm.FindProvider(waferProviderName)
	if provider == nil {
		return nil, nil
	}
	known := pm.FindModel(provider, name)
	if known == nil {
		return nil, nil
	}
	return known.ContextLength, known.MaxOutput
}

// waferLimit returns the limit the API reports when it reports one, and the
// catalog's otherwise.
func waferLimit(reported, catalog *int) *int {
	if reported != nil && *reported > 0 {
		return reported
	}
	return catalog
}

// CheckConnection verifies the base URL and key with a model-list call.
func (m *WaferModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}
