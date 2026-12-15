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
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

// atlaraCatalogueSuffix is Atlara's public model catalogue. It needs no key
// and declares each model's capabilities and context window.
const atlaraCatalogueSuffix = "model-catalogue"

// atlaraCatalogueTimeout bounds the catalogue read. ListModels falls back to
// the bundled list when it fails, so a stalled catalogue must not hold the
// provider-list request past the HTTP server's write timeout.
const atlaraCatalogueTimeout = 10 * time.Second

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

type atlaraCatalogueEntry struct {
	ModelID       string   `json:"model_id"`
	Capabilities  []string `json:"capabilities"`
	ContextWindow *int     `json:"context_window"`
	Deprecated    bool     `json:"deprecated"`
}

// ListModels lists the models the key can use (GET /models) and takes each
// model's types and context window from Atlara's catalogue rather than from
// its name: a model is chat when the catalogue lists the "chat" capability,
// plus vlm when it also lists "vision". Models without chat (image
// generation, transcription, embeddings) and deprecated models are left out,
// since this driver only serves chat. If the catalogue cannot be read, only
// ids bundled in conf/models/atlara.json are returned, with their bundled
// types; nothing is guessed from a name.
func (m *AtlaraModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	listed, err := m.VllmModel.ListModels(ctx, apiConfig)
	if err != nil {
		return nil, err
	}

	catalogue, catalogueErr := m.fetchCatalogue(ctx, apiConfig)
	models := make([]ListModelResponse, 0, len(listed))
	for _, model := range listed {
		if catalogueErr != nil {
			if types := atlaraBundledTypes(model.Name); len(types) > 0 {
				model.ModelTypes = types
				model.ModelTypesInferred = false
				models = append(models, model)
			}
			continue
		}
		entry, ok := catalogue[model.Name]
		if !ok || entry.Deprecated {
			continue
		}
		types := atlaraModelTypes(entry.Capabilities)
		if len(types) == 0 {
			continue
		}
		model.ModelTypes = types
		model.ModelTypesInferred = false
		if entry.ContextWindow != nil && *entry.ContextWindow > 0 {
			model.ContextLength = entry.ContextWindow
		}
		models = append(models, model)
	}
	return models, nil
}

// atlaraModelTypes maps catalogue capabilities to RAGFlow model types.
func atlaraModelTypes(capabilities []string) []string {
	if !slices.Contains(capabilities, "chat") {
		return nil
	}
	if slices.Contains(capabilities, "vision") {
		return []string{modelTypeChat, modelTypeVision}
	}
	return []string{modelTypeChat}
}

// atlaraBundledTypes returns the types of a model bundled in
// conf/models/atlara.json, or nil when the id is not bundled.
func atlaraBundledTypes(name string) []string {
	pm := GetProviderManager()
	if pm == nil {
		return nil
	}
	provider := pm.FindProvider("Atlara")
	if provider == nil {
		return nil
	}
	known := pm.FindModel(provider, name)
	if known == nil || len(known.ModelTypes) == 0 {
		return nil
	}
	return canonicalModelTypeNames(known.ModelTypes)
}

// fetchCatalogue reads the public catalogue next to the configured base URL,
// keyed by model id.
func (m *AtlaraModel) fetchCatalogue(ctx context.Context, apiConfig *APIConfig) (map[string]atlaraCatalogueEntry, error) {
	url, err := m.baseModel.EndpointURL(apiConfig, atlaraCatalogueSuffix)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, atlaraCatalogueTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	resp, err := m.baseModel.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("model catalogue request failed with status %d", resp.StatusCode)
	}

	var envelope struct {
		Data []atlaraCatalogueEntry `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("failed to parse model catalogue: %w", err)
	}
	if envelope.Data == nil {
		return nil, fmt.Errorf("invalid model catalogue format")
	}
	catalogue := make(map[string]atlaraCatalogueEntry, len(envelope.Data))
	for _, entry := range envelope.Data {
		if id := strings.TrimSpace(entry.ModelID); id != "" {
			catalogue[id] = entry
		}
	}
	return catalogue, nil
}
