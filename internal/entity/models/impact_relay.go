package models

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// ImpactRelayModel drives Impact Relay (https://api.impact-relay.com/v1), an
// OpenAI-compatible gateway. Chat goes through the embedded
// OpenAIAPICompatibleModel.
type ImpactRelayModel struct {
	*OpenAIAPICompatibleModel
}

func NewImpactRelayModel(baseURL map[string]string, urlSuffix URLSuffix) *ImpactRelayModel {
	return &ImpactRelayModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *ImpactRelayModel) Name() string {
	return "impact_relay"
}

func (m *ImpactRelayModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewImpactRelayModel(baseURL, m.baseModel.URLSuffix)
}

// ListModels lists the models with a bodyless GET. The embedded vLLM driver
// sends a "{}" body on GET /models, which api.impact-relay.com answers with
// 502, so this driver issues the request itself, as the cheapaimodel driver
// does.
//
// Ids in conf/models/impact-relay.json take its model types and max output,
// so vision models keep image input instead of the chat-only result of name
// inference. A context length in the response wins over the catalog. The
// provider configures only the chat endpoint, so ids left without a chat or
// vision type are not listed.
func (m *ImpactRelayModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}

	modelsSuffix := strings.Trim(strings.TrimSpace(m.baseModel.URLSuffix.Models), "/")
	if modelsSuffix == "" {
		return nil, fmt.Errorf("impact relay: models URL suffix is not configured")
	}
	url, err := m.baseModel.EndpointURL(apiConfig, modelsSuffix)
	if err != nil {
		return nil, err
	}

	body, err := m.baseModel.doGetRequest(ctx, url, apiConfig, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}

	var modelList ModelList
	if err = json.Unmarshal(body, &modelList); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if modelList.Models == nil {
		return nil, fmt.Errorf("invalid models list format")
	}

	var provider *Provider
	pm := GetProviderManager()
	if pm != nil {
		provider = pm.FindProvider("Impact Relay")
	}

	remoteContext := make(map[string]*int, len(modelList.Models))
	for _, item := range modelList.Models {
		if item.ContextLength != nil && *item.ContextLength > 0 {
			remoteContext[strings.TrimSpace(item.ID)] = item.ContextLength
		}
	}

	models := ParseListModel(modelList)
	filtered := make([]ListModelResponse, 0, len(models))
	for _, model := range models {
		if provider != nil {
			if known := pm.FindModel(provider, model.Name); known != nil {
				applyCatalogModel(&model, known)
			}
		}
		if contextLength, ok := remoteContext[model.Name]; ok {
			model.ContextLength = contextLength
		}
		model.ModelTypes = chatModelTypes(model.ModelTypes)
		if len(model.ModelTypes) == 0 {
			continue
		}
		filtered = append(filtered, model)
	}
	return filtered, nil
}

// CheckConnection verifies the API key with a model-list call; GET /models
// answers 401 for an invalid key.
func (m *ImpactRelayModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}
