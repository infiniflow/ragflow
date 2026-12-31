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
	"fmt"
	"strings"
)

type openAIModelListItem struct {
	ID               string   `json:"id"`
	Type             string   `json:"type"`
	Task             string   `json:"task"`
	SupportAPIs      []string `json:"support_apis"`
	SupportedAPIs    []string `json:"supported_apis"`
	Endpoints        []string `json:"endpoints"`
	ContextLength    *int     `json:"context_length"`
	ContextWindow    *int     `json:"context_window"`
	MaxOutputTokens  *int     `json:"max_output_tokens"`
	MaxTokens        *int     `json:"max_tokens"`
	SupportsVision   *bool    `json:"supports_vision"`
	SupportsTools    *bool    `json:"supports_tools"`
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

type openAIModelDiscoveryOptions struct {
	providerName          string
	dedupe                bool
	requireChatInference  bool
	includeItem           func(item openAIModelListItem) bool
	hasExplicitChatSignal func(item openAIModelListItem) bool
	lookupCatalog         func(pm *ProviderManager, provider *Provider, name string) *Model
	declaredVision        func(item openAIModelListItem, raw json.RawMessage) (bool, bool)
	inferName             func(name string) string
	resolveFeatures       func(item openAIModelListItem, entry *Model) []string
}

func discoverOpenAIModels(
	ctx context.Context,
	base *BaseModel,
	apiConfig *APIConfig,
	opts openAIModelDiscoveryOptions,
) ([]ListModelResponse, error) {
	body, err := base.fetchModelsBody(ctx, apiConfig)
	if err != nil {
		return nil, err
	}
	rawItems, err := parseOpenAIModelList(body)
	if err != nil {
		return nil, err
	}

	pm, provider := findCatalogProvider(opts.providerName)
	seen := make(map[string]struct{}, len(rawItems))
	result := make([]ListModelResponse, 0, len(rawItems))
	for _, raw := range rawItems {
		resp, ok, err := buildOpenAIModelResponse(raw, seen, pm, provider, opts)
		if err != nil {
			return nil, err
		}
		if ok {
			result = append(result, resp)
		}
	}
	return result, nil
}

type openAIModelListEnvelope struct {
	Data []json.RawMessage `json:"data"`
}

func parseOpenAIModelList(body []byte) ([]json.RawMessage, error) {
	var payload openAIModelListEnvelope
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if payload.Data == nil {
		return nil, fmt.Errorf("invalid models list format")
	}
	return payload.Data, nil
}

func findCatalogProvider(name string) (*ProviderManager, *Provider) {
	pm := GetProviderManager()
	if pm == nil || name == "" {
		return pm, nil
	}
	return pm, pm.FindProvider(name)
}

func buildOpenAIModelResponse(
	raw json.RawMessage,
	seen map[string]struct{},
	pm *ProviderManager,
	provider *Provider,
	opts openAIModelDiscoveryOptions,
) (ListModelResponse, bool, error) {
	var item openAIModelListItem
	if err := json.Unmarshal(raw, &item); err != nil {
		return ListModelResponse{}, false, fmt.Errorf("failed to parse response: %w", err)
	}
	name := strings.TrimSpace(item.ID)
	if name == "" || isDuplicateModel(name, seen, opts.dedupe) {
		return ListModelResponse{}, false, nil
	}
	if !shouldIncludeOpenAIModel(item, opts) {
		return ListModelResponse{}, false, nil
	}

	entry := lookupOpenAICatalogEntry(pm, provider, name, opts)
	modelTypes, inferred, ok := resolveOpenAIModelTypes(item, raw, name, entry, opts)
	if !ok {
		return ListModelResponse{}, false, nil
	}
	seen[name] = struct{}{}

	resp := ListModelResponse{
		Name:               name,
		ContextLength:      resolveOpenAITokenLimit(entryContextLength(entry), item.ContextLength, item.ContextWindow),
		MaxOutput:          resolveOpenAITokenLimit(entryMaxOutput(entry), item.MaxOutputTokens, item.MaxTokens),
		ModelTypes:         modelTypes,
		ModelTypesInferred: inferred,
	}
	if opts.resolveFeatures != nil {
		resp.Features = opts.resolveFeatures(item, entry)
	}
	return resp, true, nil
}

func isDuplicateModel(name string, seen map[string]struct{}, dedupe bool) bool {
	if !dedupe {
		return false
	}
	_, exists := seen[name]
	return exists
}

func shouldIncludeOpenAIModel(item openAIModelListItem, opts openAIModelDiscoveryOptions) bool {
	if opts.includeItem != nil && !opts.includeItem(item) {
		return false
	}
	outMods := openAIOutputModalities(item)
	return len(outMods) == 0 || sliceContainsFold(outMods, "text")
}

func lookupOpenAICatalogEntry(
	pm *ProviderManager,
	provider *Provider,
	name string,
	opts openAIModelDiscoveryOptions,
) *Model {
	if pm == nil || provider == nil {
		return nil
	}
	if opts.lookupCatalog != nil {
		return opts.lookupCatalog(pm, provider, name)
	}
	return pm.FindModel(provider, name)
}

func entryContextLength(entry *Model) *int {
	if entry == nil {
		return nil
	}
	return entry.ContextLength
}

func entryMaxOutput(entry *Model) *int {
	if entry == nil {
		return nil
	}
	return entry.MaxOutput
}

func resolveOpenAITokenLimit(fallback *int, live ...*int) *int {
	if val := firstPositiveInt(live...); val != nil {
		return val
	}
	return firstPositiveInt(fallback)
}

func resolveOpenAIModelTypes(
	item openAIModelListItem,
	raw json.RawMessage,
	name string,
	entry *Model,
	opts openAIModelDiscoveryOptions,
) ([]string, bool, bool) {
	inferTarget := name
	if opts.inferName != nil {
		inferTarget = opts.inferName(name)
	}

	if hasVision, declared := resolveOpenAIVision(item, raw, opts); declared {
		if !acceptsDeclaredChatModel(item, inferTarget, entry, opts) {
			return nil, false, false
		}
		types := []string{modelTypeChat}
		if hasVision {
			types = append(types, modelTypeVision)
		}
		return types, false, true
	}

	if entry != nil && len(entry.ModelTypes) > 0 {
		return append([]string(nil), entry.ModelTypes...), false, true
	}

	return resolveInferredOpenAIModelTypes(item, inferTarget, opts)
}

func resolveInferredOpenAIModelTypes(
	item openAIModelListItem,
	inferTarget string,
	opts openAIModelDiscoveryOptions,
) ([]string, bool, bool) {
	inferred := InferModelTypes(inferTarget)
	if hasExplicitOpenAIChatSignal(item, opts) {
		if sliceContainsFold(inferred, modelTypeChat) {
			return inferred, false, true
		}
		return []string{modelTypeChat}, false, true
	}
	if len(inferred) == 0 {
		return nil, false, false
	}
	if opts.requireChatInference && !sliceContainsFold(inferred, modelTypeChat) {
		return nil, false, false
	}
	return inferred, true, true
}

func hasExplicitOpenAIChatSignal(item openAIModelListItem, opts openAIModelDiscoveryOptions) bool {
	return opts.hasExplicitChatSignal != nil && opts.hasExplicitChatSignal(item)
}

func resolveOpenAIVision(
	item openAIModelListItem,
	raw json.RawMessage,
	opts openAIModelDiscoveryOptions,
) (bool, bool) {
	if opts.declaredVision != nil {
		return opts.declaredVision(item, raw)
	}
	return openAIDeclaredVision(item)
}

func acceptsDeclaredChatModel(
	item openAIModelListItem,
	inferTarget string,
	entry *Model,
	opts openAIModelDiscoveryOptions,
) bool {
	if !opts.requireChatInference || entry != nil {
		return true
	}
	if opts.hasExplicitChatSignal != nil && opts.hasExplicitChatSignal(item) {
		return true
	}
	return sliceContainsFold(InferModelTypes(inferTarget), modelTypeChat)
}

func firstPositiveInt(values ...*int) *int {
	for _, ptr := range values {
		if ptr != nil && *ptr > 0 {
			v := *ptr
			return &v
		}
	}
	return nil
}

func openAIOutputModalities(item openAIModelListItem) []string {
	if len(item.OutputModalities) > 0 {
		return item.OutputModalities
	}
	if len(item.Modalities.Output) > 0 {
		return item.Modalities.Output
	}
	return item.Architecture.OutputModalities
}

func openAIDeclaredVision(item openAIModelListItem) (bool, bool) {
	if item.SupportsVision != nil {
		return *item.SupportsVision, true
	}
	for _, mods := range [][]string{
		item.InputModalities,
		item.Modalities.Input,
		item.Architecture.InputModalities,
	} {
		if len(mods) > 0 {
			return sliceContainsFold(mods, "image"), true
		}
	}
	return false, false
}

func sliceContainsFold(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), target) {
			return true
		}
	}
	return false
}
