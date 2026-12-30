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

const ainestraProviderName = "Ainestra Cloud"

var ainestraNonChatTypes = map[string]struct{}{
	"image":            {},
	"image_generation": {},
	"image-generation": {},
	"video":            {},
	"video_generation": {},
	"video-generation": {},
	"music":            {},
	"music_generation": {},
	"music-generation": {},
	"audio":            {},
	"tts":              {},
	"stt":              {},
	"asr":              {},
	"speech":           {},
	"transcription":    {},
	"3d":               {},
	"3d_generation":    {},
	"3d-generation":    {},
	"embedding":        {},
	"embeddings":       {},
	"rerank":           {},
	"reranker":         {},
	"moderation":       {},
}

var ainestraExplicitChatTypes = map[string]struct{}{
	"chat":            {},
	"chat_completion": {},
	"chat-completion": {},
	"llm":             {},
	"text":            {},
}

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

// ListModels fetches Ainestra Cloud's live /models response, filters out
// non-chat media models (image, video, music, 3D, audio, embedding, rerank),
// deduplicates entries, and preserves live token limits, vision metadata, and
// tool-calling support. When a payload omits metadata — including multi-group
// aggregated model IDs formatted as "<route_slug>/<model>" — it falls back to
// the bundled conf/models/ainestra.json catalog before falling back to name
// inference.
func (m *AinestraModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	return discoverOpenAIModels(ctx, &m.baseModel, apiConfig, openAIModelDiscoveryOptions{
		providerName:          ainestraProviderName,
		dedupe:                true,
		requireChatInference:  true,
		includeItem:           ainestraIsChatCandidate,
		hasExplicitChatSignal: ainestraHasExplicitChatSignal,
		lookupCatalog:         ainestraLookupCatalogEntry,
		inferName:             ainestraInferenceTarget,
		resolveFeatures:       ainestraResolvedFeatures,
	})
}

// CheckConnection verifies connectivity with Ainestra Cloud's model-list endpoint.
func (m *AinestraModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}

func ainestraLookupCatalogEntry(pm *ProviderManager, provider *Provider, name string) *Model {
	if entry := pm.FindModel(provider, name); entry != nil {
		return entry
	}
	if baseName, ok := ainestraStripRouteSlug(name); ok {
		return pm.FindModel(provider, baseName)
	}
	return nil
}

func ainestraInferenceTarget(name string) string {
	if baseName, ok := ainestraStripRouteSlug(name); ok {
		return baseName
	}
	return name
}

func ainestraStripRouteSlug(name string) (string, bool) {
	idx := strings.IndexByte(name, '/')
	if idx <= 0 || idx >= len(name)-1 {
		return "", false
	}
	return strings.TrimSpace(name[idx+1:]), true
}

func ainestraIsChatCandidate(item openAIModelListItem) bool {
	if apis := ainestraSupportedAPIs(item); len(apis) > 0 && !ainestraSupportsChatCompletions(apis) {
		return false
	}
	return !ainestraIsNonChatType(item.Type) && !ainestraIsNonChatType(item.Task)
}

func ainestraHasExplicitChatSignal(item openAIModelListItem) bool {
	if apis := ainestraSupportedAPIs(item); len(apis) > 0 && ainestraSupportsChatCompletions(apis) {
		return true
	}
	return ainestraIsExplicitChatType(item.Type) || ainestraIsExplicitChatType(item.Task)
}

func ainestraSupportedAPIs(item openAIModelListItem) []string {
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
	_, blocked := ainestraNonChatTypes[strings.ToLower(strings.TrimSpace(raw))]
	return blocked
}

func ainestraIsExplicitChatType(raw string) bool {
	_, explicit := ainestraExplicitChatTypes[strings.ToLower(strings.TrimSpace(raw))]
	return explicit
}

func ainestraResolvedFeatures(item openAIModelListItem, entry *Model) []string {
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
