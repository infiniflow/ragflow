package models

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const nodecodeProviderName = "Nodecode"

type NodecodeModel struct {
	*OpenAIAPICompatibleModel
}

func NewNodecodeModel(baseURL map[string]string, urlSuffix URLSuffix) *NodecodeModel {
	return &NodecodeModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *NodecodeModel) Name() string {
	return "nodecode"
}

func (m *NodecodeModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewNodecodeModel(baseURL, m.baseModel.URLSuffix)
}

type nodecodeModelList struct {
	Data []nodecodeModelListItem `json:"data"`
}

type nodecodeModelListItem struct {
	ID               string   `json:"id"`
	Kind             string   `json:"kind"`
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

// ListModels fetches Nodecode's /models response, keeps only chat models
// (skipping entries whose "kind" is not chat, such as nodecode-image-v1), and
// preserves live token limits and vision capability metadata (supports_vision,
// input_modalities, modalities.input, architecture.input_modalities). When a
// payload omits those fields, it falls back to the bundled
// conf/models/nodecode.json catalog so nodecode-cyber-v1 keeps its vision
// capability instead of falling back to name-based inference.
func (m *NodecodeModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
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

	var list nodecodeModelList
	if err = json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if list.Data == nil {
		return nil, fmt.Errorf("invalid models list format")
	}

	pm := GetProviderManager()
	var provider *Provider
	if pm != nil {
		provider = pm.FindProvider(nodecodeProviderName)
	}

	models := make([]ListModelResponse, 0, len(list.Data))
	for _, item := range list.Data {
		name := strings.TrimSpace(item.ID)
		if name == "" {
			continue
		}
		if k := strings.TrimSpace(item.Kind); k != "" && !strings.EqualFold(k, "chat") {
			continue
		}
		if outMods := nodecodeOutputModalities(item); len(outMods) > 0 && !nodecodeContainsFold(outMods, "text") {
			continue
		}

		var entry *Model
		if pm != nil && provider != nil {
			entry = pm.FindModel(provider, name)
		}

		resp := ListModelResponse{Name: name}

		if ctxLen := nodecodeFirstPositiveInt(item.ContextLength, item.ContextWindow); ctxLen != nil {
			resp.ContextLength = ctxLen
		} else if entry != nil && entry.ContextLength != nil {
			v := *entry.ContextLength
			resp.ContextLength = &v
		}

		if maxOut := nodecodeFirstPositiveInt(item.MaxOutputTokens, item.MaxTokens); maxOut != nil {
			resp.MaxOutput = maxOut
		} else if entry != nil && entry.MaxOutput != nil {
			v := *entry.MaxOutput
			resp.MaxOutput = &v
		}

		if hasVision, declared := nodecodeDeclaredVision(item); declared {
			resp.ModelTypes = []string{modelTypeChat}
			if hasVision {
				resp.ModelTypes = append(resp.ModelTypes, modelTypeVision)
			}
			resp.ModelTypesInferred = false
		} else if entry != nil && len(entry.ModelTypes) > 0 {
			resp.ModelTypes = append([]string(nil), entry.ModelTypes...)
			resp.ModelTypesInferred = false
		} else {
			inferred := InferModelTypes(name)
			if len(inferred) == 0 {
				continue
			}
			resp.ModelTypes = inferred
			resp.ModelTypesInferred = true
		}

		models = append(models, resp)
	}
	return models, nil
}

// CheckConnection verifies connectivity with Nodecode's model-list endpoint.
func (m *NodecodeModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}

func nodecodeFirstPositiveInt(values ...*int) *int {
	for _, ptr := range values {
		if ptr != nil && *ptr > 0 {
			v := *ptr
			return &v
		}
	}
	return nil
}

func nodecodeOutputModalities(item nodecodeModelListItem) []string {
	if len(item.OutputModalities) > 0 {
		return item.OutputModalities
	}
	if len(item.Modalities.Output) > 0 {
		return item.Modalities.Output
	}
	return item.Architecture.OutputModalities
}

func nodecodeDeclaredVision(item nodecodeModelListItem) (bool, bool) {
	if item.SupportsVision != nil {
		return *item.SupportsVision, true
	}
	for _, mods := range [][]string{
		item.InputModalities,
		item.Modalities.Input,
		item.Architecture.InputModalities,
	} {
		if len(mods) > 0 {
			return nodecodeContainsFold(mods, "image"), true
		}
	}
	return false, false
}

func nodecodeContainsFold(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), target) {
			return true
		}
	}
	return false
}
