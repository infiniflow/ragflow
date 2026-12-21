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
	"ragflow/internal/common"
	"runtime"
	"slices"
	"strings"
)

type SarvamModel struct {
	*OpenAIAPICompatibleModel
}

func NewSarvamModel(baseURL map[string]string, urlSuffix URLSuffix) *SarvamModel {
	model := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	model.baseModel.requestHeaders = applySarvamUserAgent
	return &SarvamModel{OpenAIAPICompatibleModel: model}
}

// applySarvamUserAgent identifies RAGFlow traffic to Sarvam while preserving a
// User-Agent the caller set explicitly. It checks for the header's presence, not
// its value: net/http sends no User-Agent for an explicitly empty one, and that
// choice is kept too.
func applySarvamUserAgent(req *http.Request) {
	if req == nil {
		return
	}
	if _, ok := req.Header["User-Agent"]; ok {
		return
	}
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	req.Header.Set("User-Agent", fmt.Sprintf(
		"ragflow/%s Go/%s",
		common.GetRAGFlowVersion(),
		strings.TrimPrefix(runtime.Version(), "go"),
	))
}

func (m *SarvamModel) Name() string {
	return "sarvam"
}

func (m *SarvamModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewSarvamModel(baseURL, m.baseModel.URLSuffix)
}

// sarvamModelListItem is one entry of Sarvam's GET /v2/models. Besides the
// OpenAI fields it declares the model's type ("chat", "decision",
// "embedding") and whether chat accepts image input.
type sarvamModelListItem struct {
	ID                 string `json:"id"`
	Type               string `json:"type"`
	SupportsImageInput bool   `json:"supports_image_input"`
	ContextLength      *int   `json:"context_length"`
}

// ListModels reads the model types Sarvam declares in /v2/models instead of
// guessing them from the model name, so models outside the bundled catalog
// (for example Provisioned Throughput models) keep their vision type. Only
// chat models are returned, because this driver serves only chat completions:
// decision and embedding models use other endpoints. Entries without a type
// fall back to name-based inference and are kept only if inferred as chat.
func (m *SarvamModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	baseURL, err := m.baseModel.GetBaseURL(apiConfig)
	if err != nil {
		return nil, err
	}
	if baseURL == "" {
		return nil, fmt.Errorf("missing base URL for Sarvam")
	}

	ctx, cancel := context.WithTimeout(ctx, nonStreamCallTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, joinURL(baseURL, m.baseModel.URLSuffix.Models), nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	m.baseModel.applyAuth(req, apiConfig)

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
		return nil, fmt.Errorf("API request failed with status %d: %s", resp.StatusCode, string(body))
	}

	var list struct {
		Data []sarvamModelListItem `json:"data"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if list.Data == nil {
		return nil, fmt.Errorf("invalid models list format")
	}

	models := make([]ListModelResponse, 0, len(list.Data))
	for _, item := range list.Data {
		name := strings.TrimSpace(item.ID)
		if name == "" {
			continue
		}
		entry := ListModelResponse{Name: name}
		if item.ContextLength != nil && *item.ContextLength > 0 {
			entry.ContextLength = item.ContextLength
		}
		switch strings.ToLower(strings.TrimSpace(item.Type)) {
		case "":
			entry.ModelTypes = InferModelTypes(name)
			entry.ModelTypesInferred = true
			if !slices.Contains(entry.ModelTypes, modelTypeChat) {
				continue
			}
		case modelTypeChat:
			entry.ModelTypes = []string{modelTypeChat}
			if item.SupportsImageInput {
				entry.ModelTypes = append(entry.ModelTypes, modelTypeVision)
			}
		default:
			continue
		}
		models = append(models, entry)
	}
	return models, nil
}

// CheckConnection verifies the key and base URL with a model listing.
func (m *SarvamModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}
