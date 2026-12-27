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

type VoightModel struct {
	*OpenAIAPICompatibleModel
}

// NewVoightModel creates a Voight model driver. Voight is cloud-hosted, so it
// uses the SSRF-guarded client instead of the lenient one that the compatible
// driver keeps for self-hosted servers.
func NewVoightModel(baseURL map[string]string, urlSuffix URLSuffix) *VoightModel {
	compatible := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	compatible.VllmModel.baseModel.httpClient = common.GetSSRFHTTPClient()
	return &VoightModel{OpenAIAPICompatibleModel: compatible}
}

func (m *VoightModel) Name() string {
	return "voight"
}

func (m *VoightModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewVoightModel(baseURL, m.baseModel.URLSuffix)
}
