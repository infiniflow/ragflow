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

import "strings"

type AirubModel struct {
	*OpenAIAPICompatibleModel
}

func NewAirubModel(baseURL map[string]string, urlSuffix URLSuffix) *AirubModel {
	model := &AirubModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
	model.adaptChatBody = useAirubCompletionLimit
	return model
}

func (m *AirubModel) Name() string {
	return "airub"
}

func (m *AirubModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewAirubModel(baseURL, m.baseModel.URLSuffix)
}

// useAirubCompletionLimit sends the output limit of the OpenAI models as
// max_completion_tokens, the parameter OpenAI defines for its reasoning models.
// Models of other vendors keep max_tokens.
func useAirubCompletionLimit(reqBody map[string]any, _ *ChatConfig, _ []Message) {
	modelName, _ := reqBody["model"].(string)
	limit, ok := reqBody["max_tokens"]
	if !ok || !strings.HasPrefix(strings.ToLower(modelName), "gpt-") {
		return
	}
	delete(reqBody, "max_tokens")
	reqBody["max_completion_tokens"] = limit
}
