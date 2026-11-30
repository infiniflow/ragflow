package models

import (
	"context"
	"encoding/json"
	"fmt"

	"ragflow/internal/common"
)

type AssetFeedModel struct {
	*OpenAIAPICompatibleModel
}

func NewAssetFeedModel(baseURL map[string]string, urlSuffix URLSuffix) *AssetFeedModel {
	return &AssetFeedModel{
		OpenAIAPICompatibleModel: NewOpenAIAPICompatibleModel(baseURL, urlSuffix),
	}
}

func (m *AssetFeedModel) Name() string {
	return "assetfeed"
}

func (m *AssetFeedModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewAssetFeedModel(baseURL, m.baseModel.URLSuffix)
}

// Embed sends the OpenAI-format embeddings request with input_type set to
// "query" or "document", since AssetFeed encodes the two sides differently.
func (m *AssetFeedModel) Embed(ctx context.Context, modelName *string, request EmbedRequest, apiConfig *APIConfig, embeddingConfig *EmbeddingConfig, modelUsage *common.ModelUsage) ([]EmbeddingData, error) {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	if len(request.Texts) == 0 {
		return []EmbeddingData{}, nil
	}
	if modelName == nil || *modelName == "" {
		return nil, fmt.Errorf("model name is required")
	}
	baseURL, err := m.baseModel.GetBaseURL(apiConfig)
	if err != nil {
		return nil, err
	}
	if baseURL == "" {
		return nil, fmt.Errorf("missing base URL for AssetFeed")
	}

	inputType := "document"
	if request.Query {
		inputType = "query"
	}
	reqBody := map[string]interface{}{
		"model":      *modelName,
		"input":      request.Texts,
		"input_type": inputType,
	}
	if embeddingConfig != nil && embeddingConfig.Dimension > 0 {
		reqBody["dimensions"] = embeddingConfig.Dimension
	}
	body, err := m.baseModel.doRequest(ctx, joinURL(baseURL, m.baseModel.URLSuffix.Embedding), apiConfig, reqBody, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}

	var parsed vllmEmbeddingResponse
	if err = json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	embeddings := make([]EmbeddingData, 0, len(parsed.Data))
	for _, d := range parsed.Data {
		embeddings = append(embeddings, EmbeddingData{Embedding: d.Embedding, Index: d.Index})
	}
	recordResponseUsage(modelUsage, parsed.ID, &TokenUsage{
		PromptTokens: parsed.Usage.PromptTokens,
		TotalTokens:  parsed.Usage.TotalTokens,
	}, "embedding")
	return embeddings, nil
}
