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
	"strings"
)

const popNowProviderName = "PopNow"

// PopNowModel drives PopNow (https://api.popnow.ai/v1), an OpenAI-compatible
// AI API serving frontier chat and vision models alongside media generation
// endpoints. Chat and streaming come from the embedded OpenAIAPICompatibleModel;
// ListModels fetches /models via GET, filters to text/chat endpoints (excluding
// non-chat media endpoints), and preserves bundled catalog metadata for
// PopNow's <vendor>/<model>/chat model IDs.
type PopNowModel struct {
	*OpenAIAPICompatibleModel
}

// NewPopNowModel creates a PopNow driver.
func NewPopNowModel(baseURL map[string]string, urlSuffix URLSuffix) *PopNowModel {
	compatible := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	compatible.baseModel.AllowEmptyAPIKey = false
	return &PopNowModel{
		OpenAIAPICompatibleModel: compatible,
	}
}

// Name returns the driver name.
func (m *PopNowModel) Name() string {
	return "popnow"
}

// NewInstance returns a driver bound to the given base URL.
func (m *PopNowModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewPopNowModel(baseURL, m.baseModel.URLSuffix)
}

type popNowModelList struct {
	Data []popNowModelListItem `json:"data"`
}

type popNowModelListItem struct {
	ID               string   `json:"id"`
	Type             string   `json:"type"`
	ModelType        string   `json:"model_type"`
	ContextLength    *int     `json:"context_length"`
	ContextWindow    *int     `json:"context_window"`
	MaxOutputTokens  *int     `json:"max_output_tokens"`
	MaxTokens        *int     `json:"max_tokens"`
	SupportsVision   *bool    `json:"supports_vision"`
	InputModalities  []string `json:"input_modalities"`
	OutputModalities []string `json:"output_modalities"`
	Modalities       struct {
		Input  []string `json:"input"`
		Output []string `json:"output"`
	} `json:"modalities"`
	Architecture struct {
		InputModalities  []string `json:"input_modalities"`
		OutputModalities []string `json:"output_modalities"`
	} `json:"architecture"`
}

// ListModels fetches PopNow's /models response and preserves live token limits
// and vision capability metadata while excluding non-chat media endpoints.
func (m *PopNowModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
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

	var list popNowModelList
	if err = json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if list.Data == nil {
		return nil, fmt.Errorf("invalid models list format")
	}

	pm := GetProviderManager()
	var provider *Provider
	if pm != nil {
		provider = pm.FindProvider(popNowProviderName)
	}

	models := make([]ListModelResponse, 0, len(list.Data))
	for _, item := range list.Data {
		name := strings.TrimSpace(item.ID)
		if name == "" {
			continue
		}
		if popNowIsExcludedMediaID(name) {
			continue
		}
		if outMods := popNowOutputModalities(item); len(outMods) > 0 && !popNowContainsFold(outMods, "text") {
			continue
		}

		var entry *Model
		if pm != nil && provider != nil {
			entry = pm.FindModel(provider, name)
		}

		resp := ListModelResponse{Name: name}

		if ctxLen := popNowFirstPositiveInt(item.ContextLength, item.ContextWindow); ctxLen != nil {
			resp.ContextLength = ctxLen
		} else if entry != nil && entry.ContextLength != nil {
			v := *entry.ContextLength
			resp.ContextLength = &v
		}

		if maxOut := popNowFirstPositiveInt(item.MaxOutputTokens, item.MaxTokens); maxOut != nil {
			resp.MaxOutput = maxOut
		} else if entry != nil && entry.MaxOutput != nil {
			v := *entry.MaxOutput
			resp.MaxOutput = &v
		}

		if hasVision, declared := popNowDeclaredVision(item); declared {
			resp.ModelTypes = []string{modelTypeChat}
			if hasVision {
				resp.ModelTypes = append(resp.ModelTypes, modelTypeVision)
			}
			resp.ModelTypesInferred = false
		} else if entry != nil && len(entry.ModelTypes) > 0 {
			resp.ModelTypes = append([]string(nil), entry.ModelTypes...)
			resp.ModelTypesInferred = false
		} else if strings.HasSuffix(strings.ToLower(name), "/chat") {
			resp.ModelTypes = []string{modelTypeChat}
			resp.ModelTypesInferred = true
		} else {
			inferred := InferModelTypes(name)
			if len(inferred) == 0 {
				continue
			}
			resp.ModelTypes = inferred
			resp.ModelTypesInferred = true
		}

		models = append(models, resp)
	}
	return models, nil
}

// CheckConnection verifies connectivity with PopNow's /models endpoint.
func (m *PopNowModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}

func popNowIsExcludedMediaID(id string) bool {
	low := strings.ToLower(id)
	mediaSuffixes := []string{
		"/text-to-image",
		"/image-to-image",
		"/edit",
		"/text-to-video",
		"/image-to-video",
		"/reference-to-video",
		"/video-to-video",
		"/text-to-speech",
		"/speech-to-text",
		"/realtime",
		"/realtime-transcription",
		"/text-to-music",
		"/upscale",
	}
	for _, s := range mediaSuffixes {
		if strings.HasSuffix(low, s) {
			return true
		}
	}
	return false
}

func popNowFirstPositiveInt(values ...*int) *int {
	for _, ptr := range values {
		if ptr != nil && *ptr > 0 {
			v := *ptr
			return &v
		}
	}
	return nil
}

func popNowOutputModalities(item popNowModelListItem) []string {
	if len(item.OutputModalities) > 0 {
		return item.OutputModalities
	}
	if len(item.Modalities.Output) > 0 {
		return item.Modalities.Output
	}
	return item.Architecture.OutputModalities
}

func popNowDeclaredVision(item popNowModelListItem) (bool, bool) {
	if item.SupportsVision != nil {
		return *item.SupportsVision, true
	}
	for _, mods := range [][]string{
		item.InputModalities,
		item.Modalities.Input,
		item.Architecture.InputModalities,
	} {
		if len(mods) > 0 {
			for _, mod := range mods {
				low := strings.ToLower(strings.TrimSpace(mod))
				if low == "image" || strings.HasPrefix(low, "image/") {
					return true, true
				}
			}
			return false, true
		}
	}
	return false, false
}

func popNowContainsFold(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), target) {
			return true
		}
	}
	return false
}
