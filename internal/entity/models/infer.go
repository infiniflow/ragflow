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
	"encoding/json"
)

// InferModel drives Infer (https://infer.flow7.org/v1), an OpenAI-compatible
// API whose model IDs carry a route suffix, such as
// infer/claude-opus-5-5:low-cost.
//
// Chat goes through the embedded OpenAIAPICompatibleModel. GET /models needs
// an API key and also lists image and video generation models, so the driver
// requires a key and leaves generation models out of the model list.
type InferModel struct {
	*OpenAIAPICompatibleModel
}

// NewInferModel creates an Infer driver.
func NewInferModel(baseURL map[string]string, urlSuffix URLSuffix) *InferModel {
	model := NewOpenAIAPICompatibleModel(baseURL, urlSuffix)
	model.baseModel.AllowEmptyAPIKey = false
	return &InferModel{OpenAIAPICompatibleModel: model}
}

// Name returns the driver name.
func (m *InferModel) Name() string {
	return "infer"
}

// NewInstance returns a driver bound to the given base URL.
func (m *InferModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewInferModel(baseURL, m.baseModel.URLSuffix)
}

type inferModelEntry struct {
	ID    string `json:"id"`
	Relay struct {
		Generation json.RawMessage `json:"generation"`
	} `json:"relay"`
}

// ListModels lists the models the API key can call, without image and video
// generation models.
func (m *InferModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	entries, err := fetchModelEntries[inferModelEntry](ctx, &m.baseModel, apiConfig, allowMissingModelData)
	if err != nil {
		return nil, err
	}
	models := make([]ListModelResponse, 0, len(entries))
	for _, item := range entries {
		if item.ID == "" {
			continue
		}
		if generation := string(item.Relay.Generation); generation != "" && generation != "null" {
			continue
		}
		models = append(models, ListModelResponse{
			Name:               item.ID,
			ModelTypes:         InferModelTypes(item.ID),
			ModelTypesInferred: true,
		})
	}
	return models, nil
}

// CheckConnection verifies the API key with a model-list call.
func (m *InferModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}
