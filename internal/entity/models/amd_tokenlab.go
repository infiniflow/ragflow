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
	"net/http"
	"slices"
	"strings"
)

// amdTokenLabSource is sent as X-Source on every request so AMD Token Lab can
// attribute traffic to RAGFlow.
const amdTokenLabSource = "ragflow"

// AMDTokenLabModel drives AMD Token Lab (https://api.tokenlab.amd.com/v1), an
// OpenAI-compatible API. Chat and streaming come from the embedded
// OpenAIAPICompatibleModel. GET /models needs an API key and also lists
// routing services that do not return text, so the driver requires a key and
// lists only the models that answer with text.
type AMDTokenLabModel struct {
	*OpenAIAPICompatibleModel
}

// NewAMDTokenLabModel creates an AMD Token Lab driver.
func NewAMDTokenLabModel(baseURL map[string]string, urlSuffix URLSuffix) *AMDTokenLabModel {
	model := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	model.baseModel.AllowEmptyAPIKey = false
	model.baseModel.requestHeaders = setAMDTokenLabSource
	return &AMDTokenLabModel{OpenAIAPICompatibleModel: model}
}

func setAMDTokenLabSource(req *http.Request) {
	req.Header.Set("X-Source", amdTokenLabSource)
}

// Name returns the driver name.
func (m *AMDTokenLabModel) Name() string {
	return "amd-tokenlab"
}

// NewInstance returns a driver bound to the given base URL.
func (m *AMDTokenLabModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewAMDTokenLabModel(baseURL, m.baseModel.URLSuffix)
}

// amdModelList is the GET /models response of AMD Token Lab and Radeon Cloud,
// which expose the same API. Each entry's architecture lists the modalities
// the model takes and returns.
type amdModelList struct {
	Data []struct {
		ID            string `json:"id"`
		ContextLength *int   `json:"context_length"`
		Architecture  struct {
			InputModalities  []string `json:"input_modalities"`
			OutputModalities []string `json:"output_modalities"`
		} `json:"architecture"`
	} `json:"data"`
}

// ListModels lists the models the API key can call. A model that returns text
// is a chat model, and also a vision model when it takes images; anything
// else is left out.
func (m *AMDTokenLabModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	return listAMDModels(ctx, &m.baseModel, apiConfig)
}

// listAMDModels reads GET /models through base, so the request carries the
// calling driver's headers, and keeps the models that answer with text.
func listAMDModels(ctx context.Context, base *BaseModel, apiConfig *APIConfig) ([]ListModelResponse, error) {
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

	var list amdModelList
	if err = json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	models := make([]ListModelResponse, 0, len(list.Data))
	for _, item := range list.Data {
		name := strings.TrimSpace(item.ID)
		if name == "" || !slices.Contains(item.Architecture.OutputModalities, "text") {
			continue
		}
		model := ListModelResponse{Name: name, ModelTypes: []string{modelTypeChat}}
		if slices.Contains(item.Architecture.InputModalities, "image") {
			model.ModelTypes = append(model.ModelTypes, modelTypeVision)
		}
		if item.ContextLength != nil && *item.ContextLength > 0 {
			model.ContextLength = item.ContextLength
		}
		models = append(models, model)
	}
	return models, nil
}

// CheckConnection verifies the API key with a model-list call.
func (m *AMDTokenLabModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}
