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

// ListModels lists BF16's models and enriches cataloged models with the
// context_length, max_output, and model_types declared in conf/models/bf16.json
// so multimodal models such as deepseek/deepseek-v4.1-flash-uncensored keep
// their vision capability instead of falling back to name-based inference.
func (m *BF16Model) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	models, err := m.OpenAIAPICompatibleModel.ListModels(ctx, apiConfig)
	if err != nil {
		return nil, err
	}
	pm := GetProviderManager()
	if pm == nil {
		return models, nil
	}
	provider := pm.FindProvider(bf16ProviderName)
	if provider == nil {
		return models, nil
	}
	for i := range models {
		entry := pm.FindModel(provider, models[i].Name)
		if entry == nil {
			continue
		}
		if entry.ContextLength != nil {
			v := *entry.ContextLength
			models[i].ContextLength = &v
		}
		if entry.MaxOutput != nil {
			v := *entry.MaxOutput
			models[i].MaxOutput = &v
		}
		if len(entry.ModelTypes) > 0 {
			models[i].ModelTypesInferred = false
			models[i].ModelTypes = append([]string(nil), entry.ModelTypes...)
		}
	}
	return models, nil
}
