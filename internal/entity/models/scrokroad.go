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

import "ragflow/internal/common"

// ScrokroadModel uses Scrokroad's OpenAI-compatible API.
type ScrokroadModel struct {
	*OpenAIAPICompatibleModel
}

// NewScrokroadModel creates a Scrokroad driver.
func NewScrokroadModel(baseURL map[string]string, urlSuffix URLSuffix) *ScrokroadModel {
	model := &ScrokroadModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
	// The embedded driver allows blank keys and private hosts for local
	// servers. Scrokroad is a hosted service that needs a key.
	model.baseModel.AllowEmptyAPIKey = false
	model.baseModel.httpClient = common.GetSSRFHTTPClient()
	return model
}

// Name returns the driver name.
func (m *ScrokroadModel) Name() string {
	return "scrokroad"
}

// NewInstance returns a driver bound to the given base URL.
func (m *ScrokroadModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewScrokroadModel(baseURL, m.baseModel.URLSuffix)
}
