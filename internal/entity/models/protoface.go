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

type ProtofaceModel struct {
	*OpenAIAPICompatibleModel
}

func NewProtofaceModel(baseURL map[string]string, urlSuffix URLSuffix) *ProtofaceModel {
	model := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	model.baseModel.AllowEmptyAPIKey = false
	model.chatRequestBuilder = buildProtofaceRequestBody
	return &ProtofaceModel{OpenAIAPICompatibleModel: model}
}

func (m *ProtofaceModel) Name() string {
	return "protoface"
}

func (m *ProtofaceModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewProtofaceModel(baseURL, m.baseModel.URLSuffix)
}

func buildProtofaceRequestBody(config *ChatConfig, modelName string, messages []Message, stream bool) map[string]any {
	body := buildRequestBody(config, modelName, messages, stream)
	if config != nil {
		// BuildChatConfig uses false when no thinking preference was selected.
		// Keep that default without overriding a saved effort or explicit off.
		hasEffort := config.Effort != nil && *config.Effort != "" && *config.Effort != "default"
		requestedOff := config.RequireThinkingOff || (config.Thinking != nil && !*config.Thinking && !hasEffort)
		if requestedOff {
			body["reasoning_effort"] = "none"
		} else if hasEffort {
			body["reasoning_effort"] = *config.Effort
		}
	}
	return body
}
