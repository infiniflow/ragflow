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

const sparkRayProviderName = "SparkRay"

// SparkRayModel drives SparkRay (https://api.sparkray.ai/v1), a multi-provider
// OpenAI-compatible AI API gateway serving chat, vision, and embedding models.
// Chat, streaming, and embeddings come from the embedded
// OpenAIAPICompatibleModel; ListModels uses a bodyless GET /models request and
// preserves bundled catalog metadata for SparkRay's `<vendor>/<model>/<type>`
// model IDs.
type SparkRayModel struct {
	*OpenAIAPICompatibleModel
}

// NewSparkRayModel creates a SparkRay driver.
func NewSparkRayModel(baseURL map[string]string, urlSuffix URLSuffix) *SparkRayModel {
	compatible := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	compatible.baseModel.AllowEmptyAPIKey = false
	return &SparkRayModel{
		OpenAIAPICompatibleModel: compatible,
	}
}

// Name returns the driver name.
func (m *SparkRayModel) Name() string {
	return "sparkray"
}

// NewInstance returns a driver bound to the given base URL.
func (m *SparkRayModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewSparkRayModel(baseURL, m.baseModel.URLSuffix)
}

type sparkRayModelList struct {
	Data []sparkRayModelListItem `json:"data"`
}

type sparkRayModelListItem struct {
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

// ListModels fetches SparkRay's /models response via a bodyless GET and
// preserves live token limits and modality metadata. Because SparkRay model IDs
// end in a capability segment such as `/chat` or `/embedding`, it checks the
// bundled conf/models/sparkray.json catalog before falling back to suffix/name
// classification so multimodal chat models retain their vision capability and
// non-chat/non-embedding media endpoints are excluded.
func (m *SparkRayModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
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

	var list sparkRayModelList
	if err = json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if list.Data == nil {
		return nil, fmt.Errorf("invalid models list format")
	}

	pm := GetProviderManager()
	var provider *Provider
	if pm != nil {
		provider = pm.FindProvider(sparkRayProviderName)
	}

	models := make([]ListModelResponse, 0, len(list.Data))
	for _, item := range list.Data {
		name := strings.TrimSpace(item.ID)
		if name == "" {
			continue
		}

		var entry *Model
		if pm != nil && provider != nil {
			entry = pm.FindModel(provider, name)
		}

		if entry == nil && sparkRayIsExcludedSuffix(name) {
			continue
		}

		resp := ListModelResponse{Name: name}

		if ctxLen := sparkRayFirstPositiveInt(item.ContextLength, item.ContextWindow); ctxLen != nil {
			resp.ContextLength = ctxLen
		} else if entry != nil && entry.ContextLength != nil {
			v := *entry.ContextLength
			resp.ContextLength = &v
		}

		if maxOut := sparkRayFirstPositiveInt(item.MaxOutputTokens, item.MaxTokens); maxOut != nil {
			resp.MaxOutput = maxOut
		} else if entry != nil && entry.MaxOutput != nil {
			v := *entry.MaxOutput
			resp.MaxOutput = &v
		}

		if entry != nil {
			resp.MaxDimension = entry.MaxDimension
			resp.MaxBatchSize = entry.MaxBatchSize
			resp.Dimensions = entry.Dimensions
			resp.Thinking = entry.Thinking
		}

		kind := sparkRayDeclaredKind(item)
		lowerName := strings.ToLower(name)
		isEmbedding := (entry != nil && entry.ModelTypeMap[modelTypeEmbedding]) ||
			strings.HasSuffix(lowerName, "/embedding") ||
			kind == modelTypeEmbedding

		if isEmbedding {
			resp.ModelTypes = []string{modelTypeEmbedding}
			resp.ModelTypesInferred = false
			models = append(models, resp)
			continue
		}

		if outMods := sparkRayOutputModalities(item); len(outMods) > 0 && !sparkRayContainsFold(outMods, "text") {
			continue
		}

		if hasVision, declared := sparkRayDeclaredVision(item); declared {
			resp.ModelTypes = []string{modelTypeChat}
			if hasVision {
				resp.ModelTypes = append(resp.ModelTypes, modelTypeVision)
			}
			resp.ModelTypesInferred = false
		} else if entry != nil && len(entry.ModelTypes) > 0 {
			resp.ModelTypes = append([]string(nil), entry.ModelTypes...)
			resp.ModelTypesInferred = false
		} else if strings.HasSuffix(lowerName, "/chat") || kind == modelTypeChat {
			resp.ModelTypes = []string{modelTypeChat}
			resp.ModelTypesInferred = true
		} else {
			inferred := sparkRayKeepSupportedTypes(InferModelTypes(name))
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

// CheckConnection verifies connectivity and API key validity with SparkRay's
// model-list endpoint.
func (m *SparkRayModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}

func sparkRayFirstPositiveInt(values ...*int) *int {
	for _, ptr := range values {
		if ptr != nil && *ptr > 0 {
			v := *ptr
			return &v
		}
	}
	return nil
}

func sparkRayDeclaredKind(item sparkRayModelListItem) string {
	if kind := strings.ToLower(strings.TrimSpace(item.ModelType)); kind != "" {
		return kind
	}
	return strings.ToLower(strings.TrimSpace(item.Type))
}

func sparkRayOutputModalities(item sparkRayModelListItem) []string {
	if len(item.OutputModalities) > 0 {
		return item.OutputModalities
	}
	if len(item.Modalities.Output) > 0 {
		return item.Modalities.Output
	}
	return item.Architecture.OutputModalities
}

func sparkRayDeclaredVision(item sparkRayModelListItem) (bool, bool) {
	if item.SupportsVision != nil {
		return *item.SupportsVision, true
	}
	for _, mods := range [][]string{
		item.InputModalities,
		item.Modalities.Input,
		item.Architecture.InputModalities,
	} {
		if len(mods) > 0 {
			return sparkRayContainsFold(mods, "image"), true
		}
	}
	return false, false
}

func sparkRayContainsFold(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), target) {
			return true
		}
	}
	return false
}

func sparkRayIsExcludedSuffix(modelName string) bool {
	idx := strings.LastIndex(modelName, "/")
	if idx < 0 || idx+1 >= len(modelName) {
		return false
	}
	switch strings.ToLower(modelName[idx+1:]) {
	case "image", "images", "image-edit", "edit", "t2i", "i2i",
		"video", "t2v", "i2v",
		"audio", "tts", "speech", "asr", "transcription", "transcriptions":
		return true
	default:
		return false
	}
}

func sparkRayKeepSupportedTypes(types []string) []string {
	kept := make([]string, 0, len(types))
	for _, t := range types {
		if t == modelTypeChat || t == modelTypeVision || t == modelTypeEmbedding {
			kept = append(kept, t)
		}
	}
	return kept
}
