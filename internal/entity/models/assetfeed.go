package models

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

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
	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, nonStreamCallTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, joinURL(baseURL, m.baseModel.URLSuffix.Embedding), bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if auth := BearerAuth(apiConfig); auth != "" {
		req.Header.Set("Authorization", auth)
	}

	resp, err := m.baseModel.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("AssetFeed embeddings API error: %s, body: %s", resp.Status, string(body))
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
