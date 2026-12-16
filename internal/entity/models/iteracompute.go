package models

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

type IteraComputeModel struct {
	*OpenAIAPICompatibleModel
}

func NewIteraComputeModel(baseURL map[string]string, urlSuffix URLSuffix) *IteraComputeModel {
	return &IteraComputeModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *IteraComputeModel) Name() string {
	return "iteracompute"
}

func (m *IteraComputeModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewIteraComputeModel(baseURL, m.baseModel.URLSuffix)
}

type iteraComputeModelList struct {
	Data []struct {
		ID              string `json:"id"`
		ContextWindow   *int   `json:"context_window"`
		MaxOutputTokens *int   `json:"max_output_tokens"`
		ModelDisclosure *struct {
			RequestContract *struct {
				GatewayEndpoints []string `json:"gateway_endpoints"`
			} `json:"request_contract"`
			ModelParameters *struct {
				Limits *struct {
					ContextTokens   *int `json:"context_tokens"`
					MaxOutputTokens *int `json:"max_output_tokens"`
				} `json:"limits"`
				Features *struct {
					Vision *bool `json:"vision"`
					Tools  *bool `json:"tools"`
				} `json:"features"`
			} `json:"model_parameters"`
		} `json:"model_disclosure"`
	} `json:"data"`
}

func positiveIntPtr(v *int) *int {
	if v == nil || *v <= 0 {
		return nil
	}
	val := *v
	return &val
}

// ListModels queries the IteraCompute /v1/models endpoint, parses declared
// gateway_endpoints and model_disclosure capabilities to exclude non-chat media
// models (video, image-only, speech, realtime) and preserve vision support, and
// falls back to name-based inference only when metadata is absent.
func (m *IteraComputeModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}

	url, err := m.baseModel.EndpointURL(apiConfig, m.baseModel.URLSuffix.Models)
	if err != nil {
		return nil, err
	}

	body, err := m.baseModel.doGetRequest(ctx, url, apiConfig, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}

	var list iteraComputeModelList
	if err = json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if list.Data == nil {
		return nil, fmt.Errorf("invalid models list format")
	}

	result := make([]ListModelResponse, 0, len(list.Data))
	for _, item := range list.Data {
		name := strings.TrimSpace(item.ID)
		if name == "" {
			continue
		}

		var endpoints []string
		var visionPtr, toolsPtr *bool
		var limitCtx, limitOut *int
		hasDeclaredMetadata := false

		if item.ModelDisclosure != nil {
			if item.ModelDisclosure.RequestContract != nil {
				endpoints = item.ModelDisclosure.RequestContract.GatewayEndpoints
				if len(endpoints) > 0 {
					hasDeclaredMetadata = true
				}
			}
			if item.ModelDisclosure.ModelParameters != nil {
				if item.ModelDisclosure.ModelParameters.Features != nil {
					visionPtr = item.ModelDisclosure.ModelParameters.Features.Vision
					toolsPtr = item.ModelDisclosure.ModelParameters.Features.Tools
					hasDeclaredMetadata = true
				}
				if item.ModelDisclosure.ModelParameters.Limits != nil {
					limitCtx = item.ModelDisclosure.ModelParameters.Limits.ContextTokens
					limitOut = item.ModelDisclosure.ModelParameters.Limits.MaxOutputTokens
					hasDeclaredMetadata = true
				}
			}
		}

		if len(endpoints) > 0 && !slices.Contains(endpoints, "/v1/chat/completions") {
			continue
		}

		var modelTypes []string
		var inferred bool
		if hasDeclaredMetadata {
			modelTypes = []string{modelTypeChat}
			if visionPtr != nil && *visionPtr {
				modelTypes = append(modelTypes, modelTypeVision)
			}
		} else {
			guessed := InferModelTypes(name)
			if len(guessed) == 0 {
				continue
			}
			modelTypes = guessed
			inferred = true
		}

		contextLen := positiveIntPtr(item.ContextWindow)
		if contextLen == nil {
			contextLen = positiveIntPtr(limitCtx)
		}
		maxOut := positiveIntPtr(item.MaxOutputTokens)
		if maxOut == nil {
			maxOut = positiveIntPtr(limitOut)
		}

		result = append(result, ListModelResponse{
			Name:               name,
			ContextLength:      contextLen,
			MaxOutput:          maxOut,
			ModelTypes:         modelTypes,
			ModelTypesInferred: inferred,
			Tools:              toolsPtr,
		})
	}
	return result, nil
}

// CheckConnection verifies connectivity using IteraComputeModel.ListModels.
func (m *IteraComputeModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}
