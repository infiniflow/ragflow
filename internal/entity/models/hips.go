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
	"maps"
	"strings"

	"ragflow/internal/common"
)

// HIPSModel uses the OpenAI-compatible API of HIPS.
type HIPSModel struct {
	*OpenAIAPICompatibleModel
}

// hipsJSONModeModels are the HIPS chat models that take response_format. Any
// other model refuses a request that carries it.
var hipsJSONModeModels = map[string]bool{
	"claude-opus-5-5":                     true,
	"claude-sonnet-5-5":                   true,
	"deepseek-v4-pro":                     true,
	"deepseek-v4-pro-0813":                true,
	"deepseek-v4.1-flash":                 true,
	"deepseek-v4.1-flash-1017":            true,
	"deepseek-v4.1-flash-1214":            true,
	"deepseek-v4.1-flash-1214-uncensored": true,
	"deepseek-v4.1-flash-uncensored-fast": true,
	"gemini-carbon-latest":                true,
	"gemini-helium":                       true,
	"gemini-neon-latest":                  true,
	"glm-5.3":                             true,
	"glm-5.4":                             true,
	"hy4.1-flash":                         true,
	"kimi-k3.1-pro":                       true,
	"mimo-v2.6-pro":                       true,
}

// NewHIPSModel creates a HIPS driver.
func NewHIPSModel(baseURL map[string]string, urlSuffix URLSuffix) *HIPSModel {
	model := &HIPSModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
	// The embedded driver allows blank keys and private hosts for local
	// servers. HIPS is a hosted service that needs a key.
	model.baseModel.AllowEmptyAPIKey = false
	model.baseModel.httpClient = common.GetSSRFHTTPClient()
	// HIPS answers 400 to a request field it does not take.
	model.adaptChatBody = func(reqBody map[string]any, _ *ChatConfig, _ []Message) {
		delete(reqBody, "do_sample")
		if name, _ := reqBody["model"].(string); !hipsJSONModeModels[name] {
			delete(reqBody, "response_format")
		}
	}
	return model
}

// Name returns the driver name.
func (m *HIPSModel) Name() string {
	return "hips"
}

// NewInstance returns a driver bound to the given base URL.
func (m *HIPSModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewHIPSModel(baseURL, m.baseModel.URLSuffix)
}

// AudioSpeech leaves the voice to the model unless the caller names one. Each
// HIPS speech model has its own voices and refuses any other.
func (m *HIPSModel) AudioSpeech(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage) (*TTSResponse, error) {
	// A null voice reads as left out.
	config := TTSConfig{Params: map[string]any{"voice": nil}}
	if ttsConfig != nil {
		config.Format = ttsConfig.Format
		maps.Copy(config.Params, ttsConfig.Params)
	}
	// The agent speech tool adds a language, which HIPS does not take.
	delete(config.Params, "lang")
	return m.OpenAIAPICompatibleModel.AudioSpeech(ctx, modelName, audioContent, apiConfig, &config, modelUsage)
}

// hipsModel is an entry of the GET /models response.
type hipsModel struct {
	ID   string `json:"id"`
	HIPS struct {
		Task     string `json:"task"`
		Modality struct {
			Input []string `json:"input"`
		} `json:"modality"`
		ContextLength   *int     `json:"context_length"`
		MaxOutputTokens *int     `json:"max_output_tokens"`
		PinnedIDs       []string `json:"pinned_ids"`
		Allowed         *bool    `json:"allowed"`
		ToolCalls       *struct {
			State string `json:"state"`
		} `json:"tool_calls"`
	} `json:"hips"`
}

// hipsModelTypes maps a HIPS task to the model type RAGFlow knows it by.
var hipsModelTypes = map[string]string{
	"chat":          modelTypeChat,
	"embedding":     modelTypeEmbedding,
	"rerank":        modelTypeRerank,
	"speech":        modelTypeTTS,
	"transcription": modelTypeASR,
}

// ListModels lists the chat, embedding, rerank, text-to-speech and
// speech-to-text models of the live list. It leaves out other tasks, the
// pinned-version copy of each model and the models the key may not call.
func (m *HIPSModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	tasks := map[string]string{}
	// A model's entry comes before the entry of its pinned version.
	pinned := map[string]bool{}
	listed, err := listCatalogModels(ctx, &m.baseModel, apiConfig, "HIPS", func(item hipsModel) catalogModelEntry {
		for _, id := range item.HIPS.PinnedIDs {
			if id != item.ID {
				pinned[id] = true
			}
		}
		if pinned[item.ID] || hipsModelTypes[item.HIPS.Task] == "" || (item.HIPS.Allowed != nil && !*item.HIPS.Allowed) {
			return catalogModelEntry{}
		}
		tasks[item.ID] = item.HIPS.Task
		entry := catalogModelEntry{catalogModelFields: catalogModelFields{ID: item.ID, ContextLength: item.HIPS.ContextLength}}
		if item.HIPS.Task == "chat" {
			entry.MaxOutputTokens = item.HIPS.MaxOutputTokens
			entry.InputModalities = item.HIPS.Modality.Input
			if calls := item.HIPS.ToolCalls; calls != nil && calls.State != "" {
				entry.tools = new(calls.State != "none")
			}
		}
		return entry
	})
	if err != nil {
		return nil, err
	}
	// Without a bundled entry, a type is guessed from the name. The task is exact.
	for i := range listed {
		if task := tasks[strings.TrimSpace(listed[i].Name)]; task != "chat" {
			listed[i].ModelTypes, listed[i].ModelTypesInferred = []string{hipsModelTypes[task]}, false
		}
	}
	return listed, nil
}
