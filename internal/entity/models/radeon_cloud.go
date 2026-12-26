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
	"net/http"
)

// radeonCloudSource is sent as X-Source on every request so Radeon Cloud can
// attribute traffic to RAGFlow.
const radeonCloudSource = "ragflow"

// RadeonCloudModel drives Radeon Cloud
// (https://developer.amd.com.cn/radeon/api/v1), AMD's OpenAI-compatible API
// for the China region. Chat and streaming come from the embedded
// OpenAIAPICompatibleModel. It exposes the same API as AMD Token Lab: GET
// /models needs an API key and also lists decision services that do not
// return text, so the driver requires a key and lists only the models that
// answer with text.
type RadeonCloudModel struct {
	*OpenAIAPICompatibleModel
}

// NewRadeonCloudModel creates a Radeon Cloud model driver.
func NewRadeonCloudModel(baseURL map[string]string, urlSuffix URLSuffix) *RadeonCloudModel {
	model := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	model.baseModel.AllowEmptyAPIKey = false
	model.baseModel.requestHeaders = setRadeonCloudSource
	return &RadeonCloudModel{OpenAIAPICompatibleModel: model}
}

func setRadeonCloudSource(req *http.Request) {
	req.Header.Set("X-Source", radeonCloudSource)
}

// Name returns the provider name.
func (m *RadeonCloudModel) Name() string {
	return "Radeon Cloud"
}

// NewInstance binds a Radeon Cloud driver to the supplied base URL.
func (m *RadeonCloudModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewRadeonCloudModel(baseURL, m.baseModel.URLSuffix)
}

// ListModels lists the models the API key can call. The types come from the
// modalities the API reports, not from the model name: a model that returns
// text is a chat model, and also a vision model when it takes images.
func (m *RadeonCloudModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	return listAMDModels(ctx, &m.baseModel, apiConfig)
}

// CheckConnection verifies the API key with a model-list call.
func (m *RadeonCloudModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}
