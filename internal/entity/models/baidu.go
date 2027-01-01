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
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"ragflow/internal/common"
	"strings"
)

type BaiduModel struct {
	baseModel BaseModel
}

func (b *BaiduModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewBaiduModel(baseURL, b.baseModel.URLSuffix)
}

func NewBaiduModel(baseURL map[string]string, urlSuffix URLSuffix) *BaiduModel {
	return &BaiduModel{
		baseModel: BaseModel{
			BaseURL:    baseURL,
			URLSuffix:  urlSuffix,
			httpClient: common.GetSSRFHTTPClient(),
		},
	}
}

func (b *BaiduModel) Name() string {
	return "BaiduYiyan"
}

// Legacy ERNIE / Qianfan chat APIs take the system prompt through a dedicated
// top-level `system` field, and older ERNIE versions reject a "system" role
// inside messages. Mirror the Python BaiduYiyanChat driver there: leading
// system messages become the system prompt, and system roles are removed from
// the message list wherever they appear. The v2 API is OpenAI-compatible and
// takes the system prompt as an ordinary message, so it is left untouched.
// baiduSystemText returns the text of a system message. It accepts a string or
// a list of content parts (each a map with type "text" and a text string);
// other part types are ignored.
func baiduSystemText(content interface{}) string {
	var texts []string
	switch v := content.(type) {
	case string:
		return v
	case []map[string]interface{}:
		for _, part := range v {
			if typ, _ := part["type"].(string); typ == "text" {
				if text, ok := part["text"].(string); ok {
					texts = append(texts, text)
				}
			}
		}
	case []interface{}:
		for _, item := range v {
			part, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			if typ, _ := part["type"].(string); typ == "text" {
				if text, ok := part["text"].(string); ok {
					texts = append(texts, text)
				}
			}
		}
	}
	return strings.Join(texts, "")
}

func splitBaiduSystemMessages(messages []Message) (string, []Message) {
	rest := make([]Message, 0, len(messages))
	systemParts := make([]string, 0, 1)
	sawSystem := false
	for _, msg := range messages {
		if isBaiduSystemRole(msg) {
			sawSystem = true
			// Only a leading system run feeds the top-level prompt; a system
			// role later in the conversation has no ERNIE equivalent.
			if len(rest) == 0 {
				if content := baiduSystemText(msg.Content); strings.TrimSpace(content) != "" {
					systemParts = append(systemParts, content)
				}
			}
			continue
		}
		rest = append(rest, msg)
	}
	if !sawSystem {
		return "", messages
	}
	return strings.Join(systemParts, "\n\n"), rest
}

func isBaiduSystemRole(msg Message) bool {
	return strings.EqualFold(strings.TrimSpace(msg.Role), "system")
}

// baiduTakesSystemInMessages reports whether the resolved endpoint is the
// OpenAI-compatible v2 API, where a "system" role inside messages is the
// documented form and a top-level `system` field is not part of the schema.
func baiduTakesSystemInMessages(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	for _, part := range strings.Split(strings.Trim(u.Path, "/"), "/") {
		if part == "v2" {
			return true
		}
	}
	return false
}

func buildBaiduChatBody(endpoint string, cfg *ChatConfig, modelName string, messages []Message, stream bool) (map[string]interface{}, error) {
	if baiduTakesSystemInMessages(endpoint) {
		return buildRequestBody(cfg, modelName, messages, stream), nil
	}
	system, chatMessages := splitBaiduSystemMessages(messages)
	if len(chatMessages) == 0 {
		return nil, fmt.Errorf("baidu: no user/assistant messages after extracting system prompt")
	}
	reqBody := buildRequestBody(cfg, modelName, chatMessages, stream)
	if system != "" {
		reqBody["system"] = system
	}
	return reqBody, nil
}

func (b *BaiduModel) ChatWithMessages(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, chatModelConfig *ChatConfig, modelUsage *common.ModelUsage) (*ChatResponse, error) {
	if err := b.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, fmt.Errorf("messages is empty")
	}

	url, err := b.baseModel.EndpointURL(apiConfig, b.baseModel.URLSuffix.Chat)
	if err != nil {
		return nil, err
	}

	reqBody, err := buildBaiduChatBody(url, chatModelConfig, modelName, messages, false)
	if err != nil {
		return nil, err
	}

	if chatModelConfig != nil {

		if chatModelConfig.Thinking != nil {
			lowerModelName := strings.ToLower(modelName)

			// `enable_think` for qwen and erine
			if strings.HasPrefix(lowerModelName, "qwen") || strings.HasPrefix(lowerModelName, "ernie") {
				reqBody["enable_thinking"] = *chatModelConfig.Thinking
			} else {
				if *chatModelConfig.Thinking {
					thinkingFlag := "enabled"

					if strings.Contains(lowerModelName, "deepseek-v4") {
						effort := "high"
						if chatModelConfig.Effort != nil {
							effort = *chatModelConfig.Effort
						}
						switch effort {
						case "none", "low", "medium":
							thinkingFlag = "disabled"
						case "high", "default":
							thinkingFlag = "enabled"
							reqBody["reasoning_effort"] = "high"
						case "max":
							thinkingFlag = "enabled"
							reqBody["reasoning_effort"] = "max"
						default:
							thinkingFlag = "enabled"
							reqBody["reasoning_effort"] = effort
						}
					}

					reqBody["thinking"] = map[string]interface{}{
						"type": thinkingFlag,
					}
				} else {
					reqBody["thinking"] = map[string]interface{}{
						"type": "disabled",
					}
				}
			}
		}
	}

	body, err := b.baseModel.doRequest(ctx, url, apiConfig, reqBody, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}

	return HandleNonStreamingResponse(ctx, body, modelUsage, chatModelConfig, OpenAIParserConfig)
}

func (b *BaiduModel) ChatStreamlyWithSender(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, modelConfig *ChatConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	if err := b.baseModel.APIConfigCheck(apiConfig); err != nil {
		return err
	}

	if len(messages) == 0 {
		return fmt.Errorf("messages is empty")
	}

	url, err := b.baseModel.EndpointURL(apiConfig, b.baseModel.URLSuffix.Chat)
	if err != nil {
		return err
	}

	// Build request body with streaming enabled
	reqBody, err := buildBaiduChatBody(url, modelConfig, modelName, messages, true)
	if err != nil {
		return err
	}
	reqBody["stream_options"] = map[string]interface{}{
		"include_usage": true,
	}
	if modelConfig != nil && modelConfig.Thinking != nil {
		lowerModelName := strings.ToLower(modelName)

		// `enable_think` for qwen and erine
		if strings.HasPrefix(lowerModelName, "qwen") || strings.HasPrefix(lowerModelName, "ernie") {
			reqBody["enable_thinking"] = *modelConfig.Thinking
		} else {
			if *modelConfig.Thinking {
				thinkingFlag := "enabled"

				if strings.Contains(lowerModelName, "deepseek-v4") {
					effort := "high"
					if modelConfig.Effort != nil {
						effort = *modelConfig.Effort
					}
					switch effort {
					case "none", "low", "medium":
						thinkingFlag = "disabled"
					case "high", "default":
						thinkingFlag = "enabled"
						reqBody["reasoning_effort"] = "high"
					case "max":
						thinkingFlag = "enabled"
						reqBody["reasoning_effort"] = "max"
					default:
						thinkingFlag = "enabled"
						reqBody["reasoning_effort"] = effort
					}
				}

				reqBody["thinking"] = map[string]interface{}{
					"type": thinkingFlag,
				}
			} else {
				reqBody["thinking"] = map[string]interface{}{
					"type": "disabled",
				}
			}
		}
	}

	return b.baseModel.doStreamRequest(ctx, url, apiConfig, reqBody, streamCallTimeout, func(body io.ReadCloser) error {
		return HandleStreamingResponse(body, modelUsage, modelConfig, OpenAIParserConfig, sender)
	})
}

type baiduEmbeddingResponse struct {
	ID      string               `json:"id"`
	Object  string               `json:"object"`
	Created int64                `json:"created"`
	Data    []baiduEmbeddingData `json:"data"`
	Model   string               `json:"model"`
	Usage   baiduUsage           `json:"usage"`
}

type baiduEmbeddingData struct {
	Object    string    `json:"object"`
	Embedding []float64 `json:"embedding"`
	Index     *int      `json:"index"`
}

type baiduUsage struct {
	PromptTokens int `json:"prompt_tokens"`
	TotalTokens  int `json:"total_tokens"`
}

func (b *BaiduModel) Embed(ctx context.Context, modelName *string, request EmbedRequest, apiConfig *APIConfig, embeddingConfig *EmbeddingConfig, modelUsage *common.ModelUsage) ([]EmbeddingData, error) {
	if err := b.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	if modelName == nil || *modelName == "" {
		return nil, fmt.Errorf("model name is required")
	}
	if len(request.Texts) == 0 {
		return []EmbeddingData{}, nil
	}

	url, err := b.baseModel.EndpointURL(apiConfig, b.baseModel.URLSuffix.Embedding)
	if err != nil {
		return nil, err
	}

	reqBody := map[string]interface{}{
		"model": *modelName,
		"input": request.Texts,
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

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", *apiConfig.ApiKey))

	resp, err := b.baseModel.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("baidu embedding API error: status %d, body: %s", resp.StatusCode, string(body))
	}

	var parsed baiduEmbeddingResponse
	if err = json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	if len(parsed.Data) != len(request.Texts) {
		return nil, fmt.Errorf("expected %d embeddings, got %d", len(request.Texts), len(parsed.Data))
	}

	embeddings := make([]EmbeddingData, len(request.Texts))
	seen := make([]bool, len(request.Texts))
	for _, item := range parsed.Data {
		if item.Index == nil {
			return nil, fmt.Errorf("missing index field in embedding item")
		}
		idx := *item.Index
		if idx < 0 || idx >= len(request.Texts) {
			return nil, fmt.Errorf("embedding index %d out of range", idx)
		}
		if seen[idx] {
			return nil, fmt.Errorf("duplicate embedding index %d", idx)
		}
		if len(item.Embedding) == 0 {
			return nil, fmt.Errorf("empty embedding at index %d", idx)
		}
		seen[idx] = true
		embeddings[idx] = EmbeddingData{
			Embedding: item.Embedding,
			Index:     idx,
		}
	}

	for i, ok := range seen {
		if !ok {
			return nil, fmt.Errorf("missing embedding index %d", i)
		}
	}

	return embeddings, nil
}

func (b *BaiduModel) Rerank(ctx context.Context, modelName *string, request RerankRequest, apiConfig *APIConfig, rerankConfig *RerankConfig, modelUsage *common.ModelUsage) (*RerankResponse, error) {
	if err := b.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	documents := request.Documents
	query := request.Query
	if len(documents) == 0 {
		return &RerankResponse{}, nil
	}

	url, err := b.baseModel.EndpointURL(apiConfig, b.baseModel.URLSuffix.Rerank)
	if err != nil {
		return nil, err
	}

	var topN = rerankConfig.TopN
	if rerankConfig.TopN == 0 {
		topN = len(documents)
	}

	reqBody := map[string]interface{}{
		"model":     *modelName,
		"query":     query,
		"documents": documents,
		"top_n":     topN,
	}

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, nonStreamCallTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", *apiConfig.ApiKey))

	resp, err := b.baseModel.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("baidu rerank API error: status %d, body: %s", resp.StatusCode, string(body))
	}

	var rerankResp struct {
		Results []struct {
			Index          int     `json:"index"`
			RelevanceScore float64 `json:"relevance_score"`
		} `json:"results"`
	}

	if err = json.Unmarshal(body, &rerankResp); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	var rerankResponse RerankResponse
	for _, result := range rerankResp.Results {
		rerankResult := RerankResult{
			Index:          result.Index,
			RelevanceScore: result.RelevanceScore,
		}
		rerankResponse.Data = append(rerankResponse.Data, rerankResult)
	}

	return &rerankResponse, nil
}

// TranscribeAudio transcribe audio
func (b *BaiduModel) TranscribeAudio(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage) (*ASRResponse, error) {
	return nil, fmt.Errorf("%s: no such method: TranscribeAudio", b.Name())
}

func (b *BaiduModel) TranscribeAudioWithSender(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: TranscribeAudioWithSender", b.Name())
}

// AudioSpeech convert text to audio
func (b *BaiduModel) AudioSpeech(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage) (*TTSResponse, error) {
	return nil, fmt.Errorf("%s: no such method: AudioSpeech", b.Name())
}

func (b *BaiduModel) AudioSpeechWithSender(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: AudioSpeechWithSender", b.Name())
}

// OCRFile OCR file
type qianfanOCRResponse struct {
	Id     string `json:"id"`
	Result struct {
		LayoutParsingResults []struct {
			Markdown struct {
				Text string `json:"text"`
			} `json:"markdown"`
		} `json:"layoutParsingResults"`
	} `json:"result"`
}

func (b *BaiduModel) OCRFile(ctx context.Context, modelName *string, content []byte, fileURL *string, apiConfig *APIConfig, ocrConfig *OCRConfig, modelUsage *common.ModelUsage) (*OCRFileResponse, error) {
	if err := b.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}

	if (fileURL == nil || *fileURL == "") && (content == nil || len(content) == 0) {
		return nil, fmt.Errorf("image url or content is required")
	}
	if modelName == nil || *modelName == "" {
		return nil, fmt.Errorf("model name is required")
	}

	url, err := b.baseModel.EndpointURL(apiConfig, b.baseModel.URLSuffix.OCR)
	if err != nil {
		return nil, err
	}

	reqData := map[string]interface{}{
		"model": *modelName,
	}

	if fileURL != nil && *fileURL != "" {
		reqData["file"] = *fileURL
		if strings.HasSuffix(strings.ToLower(*fileURL), ".pdf") {
			reqData["fileType"] = 0 // PDF
		} else {
			reqData["fileType"] = 1 // img
		}
	} else if content != nil && len(content) > 0 {
		reqData["file"] = base64.StdEncoding.EncodeToString(content)

		mimeType := http.DetectContentType(content)
		if strings.Contains(mimeType, "pdf") {
			reqData["fileType"] = 0 // PDF
		} else {
			reqData["fileType"] = 1 // img
		}
	}

	jsonData, err := json.Marshal(reqData)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal json payload: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, longOpCallTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", *apiConfig.ApiKey))

	resp, err := b.baseModel.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API error: %s, body: %s", resp.Status, string(body))
	}

	var apiResponse qianfanOCRResponse
	if err = json.Unmarshal(body, &apiResponse); err != nil {
		return nil, fmt.Errorf("failed to parse response json: %w", err)
	}

	var extractedText string
	if len(apiResponse.Result.LayoutParsingResults) > 0 {
		extractedText = apiResponse.Result.LayoutParsingResults[0].Markdown.Text
	} else {
		return nil, fmt.Errorf("no parsing results returned from API")
	}

	var ocrResponse = OCRFileResponse{
		Text: &extractedText,
	}

	return &ocrResponse, nil
}

func (b *BaiduModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	if err := b.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}

	url, err := b.baseModel.EndpointURL(apiConfig, b.baseModel.URLSuffix.Models)
	if err != nil {
		return nil, err
	}

	reqBody := map[string]string{}

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, nonStreamCallTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", *apiConfig.ApiKey))

	resp, err := b.baseModel.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API request failed with status %d: %s", resp.StatusCode, string(body))
	}

	// Parse response
	var modelList ModelList
	if err = json.Unmarshal(body, &modelList); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return ParseListModel(modelList), nil
}

func (b *BaiduModel) Balance(ctx context.Context, apiConfig *APIConfig) (map[string]interface{}, error) {
	return nil, fmt.Errorf("%s: no such method: Balance", b.Name())
}

func (b *BaiduModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := b.ListModels(ctx, apiConfig)
	return err
}

func (b *BaiduModel) ParseFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, parseFileConfig *ParseFileConfig, modelUsage *common.ModelUsage) (*ParseFileResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ParseFile", b.Name())
}

func (b *BaiduModel) ListTasks(ctx context.Context, apiConfig *APIConfig) ([]ListTaskStatus, error) {
	return nil, fmt.Errorf("%s: no such method: ListTasks", b.Name())
}

func (b *BaiduModel) ShowTask(ctx context.Context, taskID string, apiConfig *APIConfig) (*TaskResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ShowTask", b.Name())
}

func (b *BaiduModel) Decide(ctx context.Context, modelName *string, request *DecideRequest, apiConfig *APIConfig, modelUsage *common.ModelUsage) (*DecideResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Decide", b.Name())
}

// ResolveImageOCREndpoint implements ImageOCREndpointResolver. The endpoint
// comes from the instance URL or the catalog URL map; neither is a process
// environment or localhost fallback.
func (b *BaiduModel) ResolveImageOCREndpoint(apiConfig *APIConfig) (string, error) {
	return b.baseModel.GetBaseURL(apiConfig)
}
