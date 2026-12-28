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
	"strings"
)

var xinduNonChatModelPrefixes = []string{
	"gpt-image-",
	"dall-e-",
	"flux-",
	"midjourney",
	"mj-",
	"sora-",
	"veo-",
	"kling-",
	"pixverse-",
	"seedance-",
	"suno-",
	"whisper-",
	"tts-",
	"text-embedding-",
	"bge-",
	"rerank-",
}

// XinduModel drives Xindu's OpenAI-compatible inference gateway.
// Because Xindu keys can expose mixed-modality catalogs (chat, vision,
// image/video generation, audio, embeddings) through /v1/models, ListModels
// restricts dynamic discovery to models usable via /chat/completions.
type XinduModel struct {
	*OpenAIAPICompatibleModel
}

// NewXinduModel creates a Xindu driver.
func NewXinduModel(baseURL map[string]string, urlSuffix URLSuffix) *XinduModel {
	model := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	model.baseModel.AllowEmptyAPIKey = false
	model.baseModel.hideAPIErrorBody = true
	model.baseModel.httpClient = common.GetSSRFHTTPClient()
	return &XinduModel{
		OpenAIAPICompatibleModel: model,
	}
}

// Name returns the driver name.
func (m *XinduModel) Name() string {
	return "xindu"
}

// NewInstance returns a driver bound to the given base URL.
func (m *XinduModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewXinduModel(baseURL, m.baseModel.URLSuffix)
}

// ListModels discovers the chat-capable models available to the tenant's Xindu key.
func (m *XinduModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	models, err := m.OpenAIAPICompatibleModel.ListModels(ctx, apiConfig)
	if err != nil {
		return nil, err
	}

	filtered := make([]ListModelResponse, 0, len(models))
	for _, model := range models {
		if xinduSupportsChatModel(model) {
			filtered = append(filtered, model)
		}
	}
	return filtered, nil
}

func xinduSupportsChatModel(model ListModelResponse) bool {
	name := strings.ToLower(strings.TrimSpace(model.Name))
	if name == "" || name == "mock-test" {
		return false
	}
	for _, prefix := range xinduNonChatModelPrefixes {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	for _, modelType := range model.ModelTypes {
		if modelType == modelTypeChat {
			return true
		}
	}
	return false
}
