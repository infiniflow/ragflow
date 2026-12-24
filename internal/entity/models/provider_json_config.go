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
	"encoding/json"
	"fmt"
	"strings"
)

func providerJSONConfigMap(apiKey string) map[string]any {
	trimmed := strings.TrimSpace(apiKey)
	if trimmed == "" {
		return nil
	}
	var config map[string]any
	if err := json.Unmarshal([]byte(trimmed), &config); err != nil {
		return nil
	}
	if nested, ok := config["api_key"].(map[string]any); ok {
		config = nested
	}
	return config
}

// ProviderJSONConfigValue reads string fields from a tenant provider api_key JSON blob.
// keys are tried in order.
func ProviderJSONConfigValue(apiKey string, keys ...string) string {
	config := providerJSONConfigMap(apiKey)
	if config == nil {
		return ""
	}
	for _, key := range keys {
		if value, ok := config[key]; ok && value != nil {
			return strings.TrimSpace(fmt.Sprint(value))
		}
	}
	return ""
}

func ProviderJSONConfigValueFromAPIConfig(apiConfig *APIConfig, keys ...string) string {
	if apiConfig == nil || apiConfig.ApiKey == nil {
		return ""
	}
	return ProviderJSONConfigValue(*apiConfig.ApiKey, keys...)
}
