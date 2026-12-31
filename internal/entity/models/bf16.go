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

import "context"

const bf16ProviderName = "BF16"

type BF16Model struct {
	*OpenAIAPICompatibleModel
}

func NewBF16Model(baseURL map[string]string, urlSuffix URLSuffix) *BF16Model {
	return &BF16Model{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *BF16Model) Name() string {
	return "bf16"
}

func (m *BF16Model) NewInstance(baseURL map[string]string) ModelDriver {
	return NewBF16Model(baseURL, m.baseModel.URLSuffix)
}

type bf16ModelListItem struct {
	catalogModelFields
	BF16 *struct {
		SupportsVision *bool `json:"supports_vision"`
	} `json:"bf16"`
}

func (m *BF16Model) ListModels(ctx context.Context, api *APIConfig) ([]ListModelResponse, error) {
	return listCatalogModels(ctx, &m.baseModel, api, bf16ProviderName, func(item bf16ModelListItem) catalogModelEntry {
		if item.SupportsVision == nil && item.BF16 != nil {
			item.SupportsVision = item.BF16.SupportsVision
		}
		return catalogModelEntry{catalogModelFields: item.catalogModelFields}
	})
}

// CheckConnection verifies connectivity with BF16's model-list endpoint.
func (m *BF16Model) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}
