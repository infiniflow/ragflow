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
)

// DropRouterModel uses DropRouter's OpenAI-compatible API.
type DropRouterModel struct {
	*OpenAIAPICompatibleModel
}

func NewDropRouterModel(baseURL map[string]string, urlSuffix URLSuffix) *DropRouterModel {
	model := &DropRouterModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
	// The embedded driver may reach private hosts for local servers. DropRouter is hosted.
	model.baseModel.httpClient = common.GetSSRFHTTPClient()
	return model
}

func (m *DropRouterModel) Name() string {
	return "droprouter"
}

func (m *DropRouterModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewDropRouterModel(baseURL, m.baseModel.URLSuffix)
}

// ListModels lists the chat models. The catalog also has image, video and
// embedding models, which this driver does not serve.
func (m *DropRouterModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	body, err := m.get(ctx, apiConfig, m.baseModel.URLSuffix.Models)
	if err != nil {
		return nil, err
	}

	var list struct {
		Data []struct {
			ID            string `json:"id"`
			Type          string `json:"type"`
			ContextLength *int   `json:"context_length"`
			Capabilities  struct {
				MaxOutputTokens *int `json:"max_output_tokens"`
			} `json:"capabilities"`
		} `json:"data"`
	}
	if err = json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	models := make([]ListModelResponse, 0, len(list.Data))
	for _, item := range list.Data {
		if item.ID != "" && item.Type == "chat" {
			models = append(models, ListModelResponse{
				Name:          item.ID,
				ContextLength: item.ContextLength,
				MaxOutput:     item.Capabilities.MaxOutputTokens,
				ModelTypes:    []string{"chat"},
			})
		}
	}
	return models, nil
}

// CheckConnection reads the key's status. The model list is public, so it
// cannot tell a valid key from a wrong one.
func (m *DropRouterModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.get(ctx, apiConfig, "key/status")
	return err
}

func (m *DropRouterModel) get(ctx context.Context, apiConfig *APIConfig, suffix string) ([]byte, error) {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}

	url, err := m.baseModel.EndpointURL(apiConfig, suffix)
	if err != nil {
		return nil, err
	}
	return m.baseModel.doGetRequest(ctx, url, apiConfig, nonStreamCallTimeout)
}
