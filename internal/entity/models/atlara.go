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
	"slices"
	"strings"
)

// AtlaraModel drives Atlara (https://api.atlara.ai/v1), an OpenAI-compatible
// API, so the embedded OpenAIAPICompatibleModel covers chat. Only model
// discovery is Atlara-specific.
type AtlaraModel struct {
	*OpenAIAPICompatibleModel
}

// NewAtlaraModel creates an Atlara driver.
func NewAtlaraModel(baseURL map[string]string, urlSuffix URLSuffix) *AtlaraModel {
	return &AtlaraModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

// Name returns the driver name.
func (m *AtlaraModel) Name() string {
	return "atlara"
}

// NewInstance returns a driver bound to the given base URL.
func (m *AtlaraModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewAtlaraModel(baseURL, m.baseModel.URLSuffix)
}

// atlaraModelEntry is the part of a GET /models entry that decides how a
// model is listed. Atlara types every entry with `model_type` (chat,
// embedding, image or transcription) and gives chat models their context
// window and OpenRouter-style input modalities.
type atlaraModelEntry struct {
	ID            string `json:"id"`
	ModelType     string `json:"model_type"`
	ContextLength *int   `json:"context_length"`
	Architecture  struct {
		InputModalities []string `json:"input_modalities"`
	} `json:"architecture"`
}

// ListModels lists the models of the API key through GET /models and keeps
// those whose `model_type` is chat, since this driver only serves chat:
// image generation, transcription and embedding models are left out. A chat
// model that takes image input is also listed as vision, and each model takes
// its context window from `context_length`.
func (m *AtlaraModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	url, err := m.baseModel.EndpointURL(apiConfig, m.baseModel.URLSuffix.Models)
	if err != nil {
		return nil, err
	}
	body, err := m.baseModel.doGetRequest(ctx, url, apiConfig, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}

	var envelope struct {
		Data []atlaraModelEntry `json:"data"`
	}
	if err = json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if envelope.Data == nil {
		return nil, fmt.Errorf("invalid models list format")
	}

	// ParseListModel takes each context window from context_length and adds
	// the catalog's limits for known ids; the types are then set here.
	entries := make([]atlaraModelEntry, 0, len(envelope.Data))
	list := ModelList{Models: make([]ModelListItem, 0, len(envelope.Data))}
	for _, entry := range envelope.Data {
		entry.ID = strings.TrimSpace(entry.ID)
		if entry.ID == "" || !strings.EqualFold(strings.TrimSpace(entry.ModelType), modelTypeChat) {
			continue
		}
		entries = append(entries, entry)
		list.Models = append(list.Models, ModelListItem{ID: entry.ID, ContextLength: entry.ContextLength})
	}

	parsed := ParseListModel(list)
	models := make([]ListModelResponse, 0, len(parsed))
	for i, model := range parsed {
		model.ModelTypes = []string{modelTypeChat}
		if slices.Contains(entries[i].Architecture.InputModalities, "image") {
			model.ModelTypes = append(model.ModelTypes, modelTypeVision)
		}
		model.ModelTypesInferred = false
		models = append(models, model)
	}
	return models, nil
}
