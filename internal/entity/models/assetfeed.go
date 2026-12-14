package models

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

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

// assetFeedMaxRerankDocuments is the AssetFeed API limit of documents per rerank request.
const assetFeedMaxRerankDocuments = 100

// Rerank splits documents into batches of at most 100 (the API limit), calls
// the shared vLLM-compatible rerank per batch, maps indexes back to the full
// input and returns the merged results by descending score, trimmed to TopN.
func (m *AssetFeedModel) Rerank(ctx context.Context, modelName *string, request RerankRequest, apiConfig *APIConfig, rerankConfig *RerankConfig, modelUsage *common.ModelUsage) (*RerankResponse, error) {
	docs := request.Documents
	if len(docs) <= assetFeedMaxRerankDocuments {
		return m.OpenAIAPICompatibleModel.Rerank(ctx, modelName, request, apiConfig, rerankConfig, modelUsage)
	}
	merged := make([]RerankResult, 0, len(docs))
	for start := 0; start < len(docs); start += assetFeedMaxRerankDocuments {
		end := min(start+assetFeedMaxRerankDocuments, len(docs))
		batch := request
		batch.Documents = docs[start:end]
		resp, err := m.OpenAIAPICompatibleModel.Rerank(ctx, modelName, batch, apiConfig, rerankConfig, modelUsage)
		if err != nil {
			return nil, err
		}
		for _, r := range resp.Data {
			merged = append(merged, RerankResult{Index: r.Index + start, RelevanceScore: r.RelevanceScore})
		}
	}
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].RelevanceScore > merged[j].RelevanceScore })
	if rerankConfig != nil && rerankConfig.TopN > 0 && rerankConfig.TopN < len(merged) {
		merged = merged[:rerankConfig.TopN]
	}
	return &RerankResponse{Data: merged}, nil
}
