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
	"strings"
	"testing"
)

// AMD Token Lab and Radeon Cloud list their models in the same format. The names
// give no hint of what the models do: Qwen4-35B-A3B takes images, and d3 and
// Clef are decision services. Only the modalities tell them apart.
const amdModelListAnswer = `{"data":[
	{"id":"Clef","context_length":0,"architecture":{"input_modalities":["text","image"],"output_modalities":["decision"]}},
	{"id":"d3","context_length":0,"architecture":{"input_modalities":["text","image"],"output_modalities":["decision"]}},
	{"id":"DeepSeek-V4-Flash","context_length":1048576,"architecture":{"input_modalities":["text"],"output_modalities":["text"]}},
	{"id":"Gemma-4-31B-IT","context_length":262144,"architecture":{"input_modalities":["text","image"],"output_modalities":["text"]}},
	{"id":"Qwen4-35B-A3B","context_length":1048576,"architecture":{"input_modalities":["text","image"],"output_modalities":["text"]}}
]}`

var amdListedModels = []ListModelResponse{
	{Name: "DeepSeek-V4-Flash", ModelTypes: []string{modelTypeChat}, ContextLength: ptr(1048576)},
	{Name: "Gemma-4-31B-IT", ModelTypes: []string{modelTypeChat, modelTypeVision}, ContextLength: ptr(262144)},
	{Name: "Qwen4-35B-A3B", ModelTypes: []string{modelTypeChat, modelTypeVision}, ContextLength: ptr(1048576)},
}

var amdTokenLabSpec = compatibleProviderSpec{
	name:       "AMD Token Lab",
	driverName: "amd-tokenlab",
	configFile: "amd_tokenlab.json",
	chatModel:  "DeepSeek-V4.1-Flash",
	construct: func(baseURL map[string]string, urlSuffix URLSuffix) ModelDriver {
		return NewAMDTokenLabModel(baseURL, urlSuffix)
	},
	headers:    map[string]string{"X-Source": "ragflow"},
	modelList:  amdModelListAnswer,
	wantModels: amdListedModels,
}

func TestAMDTokenLabProvider(t *testing.T) {
	testCompatibleProvider(t, amdTokenLabSpec)
}

// Neither provider lists its models without an API key.
func TestAMDListModelsRequiresAPIKey(t *testing.T) {
	for _, spec := range []compatibleProviderSpec{amdTokenLabSpec, radeonCloudSpec} {
		_, err := spec.driver("http://unused").ListModels(t.Context(), &APIConfig{})
		if err == nil || !strings.Contains(err.Error(), "api key is required") {
			t.Errorf("%s: err=%v, want api key is required", spec.name, err)
		}
	}
}
