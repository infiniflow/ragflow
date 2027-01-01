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

	"ragflow/internal/common"
)

// waferProviderName is the provider's name in the bundled catalog
// (conf/models/wafer.json).
const waferProviderName = "Wafer"

type WaferModel struct {
	*OpenAIAPICompatibleModel
}

// waferModelEntry is an entry of the GET /models response. Each carries the
// limits the model is served with under `wafer`.
type waferModelEntry struct {
	ID    string `json:"id"`
	Wafer struct {
		ContextLength   *int `json:"context_length"`
		MaxOutputTokens *int `json:"max_output_tokens"`
	} `json:"wafer"`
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
// reports no limit for a model, the one in the bundled catalog is kept, and so
// are the catalog's types. A model outside the catalog gets types inferred
// from its name. A response with no model list is an error.
func (m *WaferModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	return listCatalogModels(ctx, &m.baseModel, apiConfig, waferProviderName, func(item waferModelEntry) catalogModelEntry {
		entry := catalogModelEntry{}
		entry.ID = item.ID
		entry.ContextLength = item.Wafer.ContextLength
		entry.MaxOutputTokens = item.Wafer.MaxOutputTokens
		return entry
	})
}

// CheckConnection verifies the base URL and key with a model-list call.
func (m *WaferModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}
