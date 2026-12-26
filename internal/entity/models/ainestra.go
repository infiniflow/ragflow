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
	"strings"
)

const ainestraProviderName = "Ainestra Cloud"

type AinestraModel struct {
	*OpenAIAPICompatibleModel
}

func NewAinestraModel(baseURL map[string]string, urlSuffix URLSuffix) *AinestraModel {
	compat := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	compat.baseModel.httpClient = common.GetSSRFHTTPClient()
	return &AinestraModel{
		OpenAIAPICompatibleModel: compat,
	}
}

func (m *AinestraModel) Name() string {
	return "ainestra"
}

func (m *AinestraModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewAinestraModel(baseURL, m.baseModel.URLSuffix)
}

type ainestraModelList struct {
	Data []ainestraModelListItem `json:"data"`
}

type ainestraModelListItem struct {
	ID               string   `json:"id"`
	Type             string   `json:"type"`
	Task             string   `json:"task"`
	SupportAPIs      []string `json:"support_apis"`
	SupportedAPIs    []string `json:"supported_apis"`
	Endpoints        []string `json:"endpoints"`
	ContextLength    *int     `json:"context_length"`
	ContextWindow    *int     `json:"context_window"`
	MaxOutputTokens  *int     `json:"max_output_tokens"`
	MaxTokens        *int     `json:"max_tokens"`
	SupportsVision   *bool    `json:"supports_vision"`
	SupportsTools    *bool    `json:"supports_tools"`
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

// ListModels fetches Ainestra Cloud's live /models response, filters out
// non-chat media models (image, video, music, 3D, audio, embedding, rerank),
// deduplicates entries, and preserves live token limits and vision metadata.
// When a payload omits metadata — including multi-group aggregated model IDs
// formatted as "<route_slug>/<model>" — it falls back to the bundled
// conf/models/ainestra.json catalog before falling back to name inference.
func (m *AinestraModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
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

	var list ainestraModelList
	if err = json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if list.Data == nil {
		return nil, fmt.Errorf("invalid models list format")
	}

	pm := GetProviderManager()
	var provider *Provider
	if pm != nil {
		provider = pm.FindProvider(ainestraProviderName)
	}

	seen := make(map[string]struct{}, len(list.Data))
	models := make([]ListModelResponse, 0, len(list.Data))
	for _, item := range list.Data {
		name := strings.TrimSpace(item.ID)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		if !ainestraIsChatCandidate(item) {
			continue
		}
		seen[name] = struct{}{}

		entry := ainestraLookupCatalogEntry(pm, provider, name)
		resp := ListModelResponse{Name: name}

		if ctxLen := ainestraFirstPositiveInt(item.ContextLength, item.ContextWindow); ctxLen != nil {
			resp.ContextLength = ctxLen
		} else if entry != nil && entry.ContextLength != nil {
			v := *entry.ContextLength
			resp.ContextLength = &v
		}

		if maxOut := ainestraFirstPositiveInt(item.MaxOutputTokens, item.MaxTokens); maxOut != nil {
			resp.MaxOutput = maxOut
		} else if entry != nil && entry.MaxOutput != nil {
			v := *entry.MaxOutput
			resp.MaxOutput = &v
		}

		if hasVision, declared := ainestraDeclaredVision(item); declared {
			resp.ModelTypes = []string{modelTypeChat}
			if hasVision {
				resp.ModelTypes = append(resp.ModelTypes, modelTypeVision)
			}
			resp.ModelTypesInferred = false
		} else if entry != nil && len(entry.ModelTypes) > 0 {
			resp.ModelTypes = append([]string(nil), entry.ModelTypes...)
			resp.ModelTypesInferred = false
		} else {
			inferTarget := name
			if baseName, ok := ainestraStripRouteSlug(name); ok {
				inferTarget = baseName
			}
			inferred := InferModelTypes(inferTarget)
			if !ainestraContainsFold(inferred, modelTypeChat) {
				continue
			}
			resp.ModelTypes = inferred
			resp.ModelTypesInferred = true
		}

		resp.Features = ainestraResolvedFeatures(item, entry)

		models = append(models, resp)
	}
	return models, nil
}

// CheckConnection verifies connectivity with Ainestra Cloud's model-list endpoint.
func (m *AinestraModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}

func ainestraLookupCatalogEntry(pm *ProviderManager, provider *Provider, name string) *Model {
	if pm == nil || provider == nil {
		return nil
	}
	if entry := pm.FindModel(provider, name); entry != nil {
		return entry
	}
	if baseName, ok := ainestraStripRouteSlug(name); ok {
		return pm.FindModel(provider, baseName)
	}
	return nil
}

func ainestraStripRouteSlug(name string) (string, bool) {
	idx := strings.IndexByte(name, '/')
	if idx <= 0 || idx >= len(name)-1 {
		return "", false
	}
	return strings.TrimSpace(name[idx+1:]), true
}

func ainestraIsChatCandidate(item ainestraModelListItem) bool {
	if apis := ainestraSupportedAPIs(item); len(apis) > 0 {
		if !ainestraSupportsChatCompletions(apis) {
			return false
		}
	}
	if ainestraIsNonChatType(item.Type) || ainestraIsNonChatType(item.Task) {
		return false
	}
	if outMods := ainestraOutputModalities(item); len(outMods) > 0 && !ainestraContainsFold(outMods, "text") {
		return false
	}
	return true
}

func ainestraSupportedAPIs(item ainestraModelListItem) []string {
	if len(item.SupportAPIs) > 0 {
		return item.SupportAPIs
	}
	if len(item.SupportedAPIs) > 0 {
		return item.SupportedAPIs
	}
	return item.Endpoints
}

func ainestraSupportsChatCompletions(apis []string) bool {
	for _, api := range apis {
		normalized := strings.ToLower(strings.TrimSpace(api))
		if normalized == "chat" || strings.Contains(normalized, "chat/completions") {
			return true
		}
	}
	return false
}

func ainestraIsNonChatType(raw string) bool {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	if normalized == "" {
		return false
	}
	switch normalized {
	case "image", "image_generation", "image-generation",
		"video", "video_generation", "video-generation",
		"music", "music_generation", "music-generation",
		"audio", "tts", "stt", "asr", "speech", "transcription",
		"3d", "3d_generation", "3d-generation",
		"embedding", "embeddings", "rerank", "reranker", "moderation":
		return true
	default:
		return false
	}
}

func ainestraFirstPositiveInt(values ...*int) *int {
	for _, ptr := range values {
		if ptr != nil && *ptr > 0 {
			v := *ptr
			return &v
		}
	}
	return nil
}

func ainestraOutputModalities(item ainestraModelListItem) []string {
	if len(item.OutputModalities) > 0 {
		return item.OutputModalities
	}
	if len(item.Modalities.Output) > 0 {
		return item.Modalities.Output
	}
	return item.Architecture.OutputModalities
}

func ainestraDeclaredVision(item ainestraModelListItem) (bool, bool) {
	if item.SupportsVision != nil {
		return *item.SupportsVision, true
	}
	for _, mods := range [][]string{
		item.InputModalities,
		item.Modalities.Input,
		item.Architecture.InputModalities,
	} {
		if len(mods) > 0 {
			return ainestraContainsFold(mods, "image"), true
		}
	}
	return false, false
}

func ainestraResolvedFeatures(item ainestraModelListItem, entry *Model) []string {
	if item.SupportsTools != nil {
		if *item.SupportsTools {
			return []string{FeatureTools}
		}
		return []string{}
	}
	if entry != nil && entry.Tools != nil && entry.Tools.Support {
		return []string{FeatureTools}
	}
	return nil
}

func ainestraContainsFold(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), target) {
			return true
		}
	}
	return false
}
