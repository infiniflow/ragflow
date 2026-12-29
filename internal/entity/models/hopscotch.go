package models

import "context"

type HopscotchModel struct {
	*OpenAIAPICompatibleModel
}

func NewHopscotchModel(baseURL map[string]string, urlSuffix URLSuffix) *HopscotchModel {
	return &HopscotchModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *HopscotchModel) Name() string {
	return "hopscotch"
}

func (m *HopscotchModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewHopscotchModel(baseURL, m.baseModel.URLSuffix)
}

// ListModels returns the chat catalog this driver supports (conf/models/hopscotch.json).
// Hopscotch's /models also lists embedding, speech and image offerings, which
// this chat-only provider cannot serve. CheckConnection still calls /models
// with the key through the embedded driver.
func (m *HopscotchModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	glmContext, glmOutput := 1000000, 128000
	flashContext, flashOutput := 262144, 65536
	return []ListModelResponse{
		{Name: "z-ai/glm-5.3", ContextLength: &glmContext, MaxOutput: &glmOutput, ModelTypes: []string{"chat"}},
		{Name: "z-ai/glm-5.3-flash", ContextLength: &flashContext, MaxOutput: &flashOutput, ModelTypes: []string{"chat", "vision"}},
	}, nil
}
