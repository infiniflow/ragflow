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
	"slices"

	"ragflow/internal/common"
)

// OaklmModel uses OakLM's OpenAI-compatible API.
type OaklmModel struct {
	*OpenAIAPICompatibleModel
}

// NewOaklmModel creates an OakLM driver.
func NewOaklmModel(baseURL map[string]string, urlSuffix URLSuffix) *OaklmModel {
	model := &OaklmModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
	// The embedded driver allows blank keys and private hosts for local
	// servers. OakLM is a hosted service that needs a key.
	model.baseModel.AllowEmptyAPIKey = false
	model.baseModel.httpClient = common.GetSSRFHTTPClient()
	return model
}

// Name returns the driver name.
func (m *OaklmModel) Name() string {
	return "oaklm"
}

// NewInstance returns a driver bound to the given base URL.
func (m *OaklmModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewOaklmModel(baseURL, m.baseModel.URLSuffix)
}

// oaklmModel is an entry of the GET /models response.
type oaklmModel struct {
	catalogModelFields
	SupportedParameters []string `json:"supported_parameters"`
}

// ListModels lists the models the key can use, with the limits, image input
// and tool support the list declares. The list needs a valid key, so the
// embedded CheckConnection, which reads it, rejects a wrong one.
func (m *OaklmModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	return listCatalogModels(ctx, &m.baseModel, apiConfig, "OakLM", func(item oaklmModel) catalogModelEntry {
		entry := catalogModelEntry{catalogModelFields: item.catalogModelFields}
		if item.SupportedParameters != nil {
			entry.tools = new(slices.Contains(item.SupportedParameters, "tools"))
		}
		return entry
	})
}
