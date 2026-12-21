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

// SidehopModel drives Sidehop (https://api.sidehop.com/v1), an inference API
// that serves open-weight and uncensored models through OpenAI-compatible chat
// and model-list endpoints, so the embedded OpenAIAPICompatibleModel covers
// every call.
type SidehopModel struct {
	*OpenAIAPICompatibleModel
}

// NewSidehopModel creates a Sidehop driver.
func NewSidehopModel(baseURL map[string]string, urlSuffix URLSuffix) *SidehopModel {
	return &SidehopModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

// Name returns the driver name.
func (m *SidehopModel) Name() string {
	return "sidehop"
}

// NewInstance returns a driver bound to the given base URL.
func (m *SidehopModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewSidehopModel(baseURL, m.baseModel.URLSuffix)
}
