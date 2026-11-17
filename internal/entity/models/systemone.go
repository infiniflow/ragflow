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
	"fmt"
	"strings"

	"ragflow/internal/common"
)

// systemOneDefaultSuffix is the decision endpoint this protocol uses, declared
// in the provider catalog as url_suffix.decision. Decide builds its URL from it.
const systemOneDefaultSuffix = "systemone"

// systemOneDefaultModelsSuffix lists the models the configured deployment
// serves; it is the standard OpenAI-shaped path, which this API reuses.
const systemOneDefaultModelsSuffix = "models"

// SystemOneModel implements ModelDriver for endpoints speaking TypeSafe System
// One: one request carrying several questions, answered in a single round trip.
//
// It embeds OpenAIAPICompatibleModel only to satisfy the rest of the (wide)
// ModelDriver interface. Decide is one of the two methods it implements itself:
// a probe of the decision endpoint, which is what verification calls.
//
// What this driver is for is REGISTRATION: making the provider appear in the
// picker, making its model appear once a base URL has been shown to work, and
// making that model pass the verification the model form runs before saving.
type SystemOneModel struct {
	*OpenAIAPICompatibleModel
}

// NewSystemOneModel creates a System One provider instance.
//
// Missing URL suffixes are filled in here rather than at each call site: a
// catalog entry that forgets them would otherwise send the decide call to the
// bare host and the model list to the base URL, both of which answer 404 with no
// hint about which suffix was missing.
func NewSystemOneModel(baseURL map[string]string, urlSuffix URLSuffix) *SystemOneModel {
	if urlSuffix.Decision == "" {
		urlSuffix.Decision = systemOneDefaultSuffix
	}
	if urlSuffix.Models == "" {
		urlSuffix.Models = systemOneDefaultModelsSuffix
	}
	return &SystemOneModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

// Name returns the provider identifier.
func (m *SystemOneModel) Name() string {
	return "SystemOne"
}

// NewInstance creates an instance bound to another base URL.
func (m *SystemOneModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewSystemOneModel(baseURL, m.baseModel.URLSuffix)
}

// ListModels returns only decision models advertised by the configured server.
func (m *SystemOneModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	listed, err := m.VllmModel.ListModels(ctx, apiConfig)
	if err != nil {
		return nil, err
	}
	result := make([]ListModelResponse, 0, len(listed))
	for _, model := range listed {
		for _, modelType := range model.ModelTypes {
			if modelType == "decision" {
				result = append(result, model)
				break
			}
		}
	}
	return result, nil
}

// ChatWithMessages refuses rather than forwarding to /chat/completions.
//
// The endpoint has no chat shape. Forwarding would surface the server's 404 as
// an opaque transport error, and a caller that ignores the error would read the
// empty body as an empty answer. Failing here names the actual mistake: this
// model belongs in the decision slot, not the chat one.
func (m *SystemOneModel) ChatWithMessages(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, chatModelConfig *ChatConfig, modelUsage *common.ModelUsage) (*ChatResponse, error) {
	return nil, fmt.Errorf("systemone: %q is a decision model and cannot answer chat completions; select it as the decision model instead", modelName)
}

// Decide asks probability questions about one state in a single request.
func (m *SystemOneModel) Decide(ctx context.Context, modelName *string, request *DecideRequest, apiConfig *APIConfig, modelUsage *common.ModelUsage) (*DecideResponse, error) {
	if apiConfig == nil || apiConfig.ApiKey == nil || strings.TrimSpace(*apiConfig.ApiKey) == "" {
		return nil, fmt.Errorf("systemone: api key is required")
	}
	info := ModelInfoFromContext(ctx)
	modelUsage = resolveModelUsage(ctx, modelUsage, modelName, apiConfig, info, "decision")
	if modelUsage.ProviderName == "" {
		modelUsage.ProviderName = m.Name()
	}
	return m.baseModel.decideMap(ctx, modelName, request, apiConfig, modelUsage, systemOneDefaultSuffix, false, MaxDecisionQuestions)

}
