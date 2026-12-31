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

// gutsVerseModel is an entry of the GET /models response.
type gutsVerseModel struct {
	catalogModelFields
	Status      string `json:"status"`
	TopProvider struct {
		MaxCompletionTokens *int `json:"max_completion_tokens"`
	} `json:"top_provider"`
	SupportedParameters []string `json:"supported_parameters"`
}

// ListModels lists the models that answer in text, with the limits, image
// input and tool support the list declares. Limits it leaves out come from the
// bundled catalog. The list marks inactive models offline.
func (m *GutsVerseModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	return listCatalogModels(ctx, &m.baseModel, apiConfig, "Guts Verse", func(item gutsVerseModel) catalogModelEntry {
		if item.Status == "offline" {
			return catalogModelEntry{}
		}
		item.MaxOutputTokens = item.TopProvider.MaxCompletionTokens
		entry := catalogModelEntry{catalogModelFields: item.catalogModelFields}
		if item.SupportedParameters != nil {
			entry.tools = new(slices.Contains(item.SupportedParameters, "tools"))
		}
		return entry
	})
}

// CheckConnection reads the key's own limits. The model list is public, so it
// cannot tell a valid key from a wrong one.
func (m *GutsVerseModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return err
	}
	url, err := m.baseModel.EndpointURL(apiConfig, "key")
	if err != nil {
		return err
	}
	_, err = m.baseModel.doGetRequest(ctx, url, apiConfig, nonStreamCallTimeout)
	return err
}
