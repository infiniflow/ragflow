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
	"strings"
)

func fetchModelEntries[T any](ctx context.Context, base *BaseModel, api *APIConfig, policy modelListPolicy) ([]T, error) {
	if err := base.APIConfigCheck(api); err != nil {
		return nil, err
	}
	return requestModelEntries[T](ctx, base, api, base.URLSuffix.Models, policy)
}

func listStandardModels(ctx context.Context, base *BaseModel, api *APIConfig, policy modelListPolicy) ([]ListModelResponse, error) {
	entries, err := fetchModelEntries[ModelListItem](ctx, base, api, policy)
	if err != nil {
		return nil, err
	}
	return ParseListModel(ModelList{Models: entries}), nil
}

type catalogModelFields struct {
	ID               string   `json:"id"`
	ContextLength    *int     `json:"context_length"`
	ContextWindow    *int     `json:"context_window"`
	MaxOutputTokens  *int     `json:"max_output_tokens"`
	MaxTokens        *int     `json:"max_tokens"`
	SupportsVision   *bool    `json:"supports_vision"`
	InputModalities  []string `json:"input_modalities"`
	OutputModalities []string `json:"output_modalities"`
	Modalities       struct {
		Input  []string `json:"input"`
		Output []string `json:"output"`
	} `json:"modalities"`
	Architecture struct {
		InputModalities  []string `json:"input_modalities"`
		OutputModalities []string `json:"output_modalities"`
	} `json:"architecture"`
}

// Each provider decodes its own extension fields, then supplies the common
// metadata and optional declarations to the catalog merger.
type catalogModelEntry struct {
	catalogModelFields
	tools           *bool
	includeThinking bool
	capabilities    []string
}

func listCatalogModels[T any](ctx context.Context, base *BaseModel, api *APIConfig, providerName string, extract func(T) catalogModelEntry) ([]ListModelResponse, error) {
	items, err := fetchModelEntries[T](ctx, base, api, requireModelData)
	if err != nil {
		return nil, err
	}
	manager := GetProviderManager()
	var provider *Provider
	if manager != nil {
		provider = manager.FindProvider(providerName)
	}
	result := make([]ListModelResponse, 0, len(items))
	for _, raw := range items {
		item := extract(raw)
		name := strings.TrimSpace(item.ID)
		if name == "" {
			continue
		}
		if out := outputModalities(item.catalogModelFields); len(out) > 0 && !containsFold(out, "text") {
			continue
		}
		var bundled *Model
		if provider != nil {
			bundled = manager.FindModel(provider, name)
		}
		row := item.resolve(name, bundled)
		if len(row.ModelTypes) > 0 {
			result = append(result, row)
		}
	}
	return result, nil
}

func (item catalogModelEntry) resolve(name string, bundled *Model) ListModelResponse {
	row := ListModelResponse{Name: name}
	if bundled != nil {
		if bundled.ContextLength != nil {
			row.ContextLength = new(*bundled.ContextLength)
		}
		if bundled.MaxOutput != nil {
			row.MaxOutput = new(*bundled.MaxOutput)
		}
		row.ModelTypes = append([]string(nil), bundled.ModelTypes...)
	}
	if v := firstPositiveInt(item.ContextLength, item.ContextWindow); v != nil {
		row.ContextLength = v
	}
	if v := firstPositiveInt(item.MaxOutputTokens, item.MaxTokens); v != nil {
		row.MaxOutput = v
	}
	if vision, known := declaredVision(item); known {
		row.ModelTypes = []string{modelTypeChat}
		if vision {
			row.ModelTypes = append(row.ModelTypes, modelTypeVision)
		}
	} else if len(row.ModelTypes) == 0 {
		row.ModelTypes = InferModelTypes(name)
		row.ModelTypesInferred = true
	}
	if item.tools != nil {
		row.FeaturesDeclared = true
		if *item.tools {
			row.Features = []string{FeatureTools}
		}
	}
	if item.includeThinking && bundled != nil && bundled.Thinking != nil {
		row.Thinking = new(*bundled.Thinking)
	}
	return row
}

func firstPositiveInt(values ...*int) *int {
	for _, ptr := range values {
		if ptr != nil && *ptr > 0 {
			return new(*ptr)
		}
	}
	return nil
}

func outputModalities(item catalogModelFields) []string {
	if len(item.OutputModalities) > 0 {
		return item.OutputModalities
	}
	if len(item.Modalities.Output) > 0 {
		return item.Modalities.Output
	}
	return item.Architecture.OutputModalities
}

func declaredVision(item catalogModelEntry) (bool, bool) {
	if item.SupportsVision != nil {
		return *item.SupportsVision, true
	}
	for _, mods := range [][]string{
		item.InputModalities,
		item.Modalities.Input,
		item.Architecture.InputModalities,
	} {
		if len(mods) > 0 {
			return containsFold(mods, "image"), true
		}
	}
	if len(item.capabilities) > 0 {
		return containsFold(item.capabilities, "vision"), true
	}
	return false, false
}

func containsFold(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), target) {
			return true
		}
	}
	return false
}
