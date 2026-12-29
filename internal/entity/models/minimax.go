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
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"ragflow/internal/common"
	"strings"
)

// MinimaxModel implements ModelDriver for Minimax
type MinimaxModel struct {
	baseModel BaseModel
}

// minimaxCredentials extracts the API key and group ID from the stored
// api_key. When a group ID is set, the model settings form stores api_key as
// a JSON object:
//
//	{"api_key": "...", "group_id": "..."}
//
// Otherwise, api_key is the plain key and no group ID is sent. MiniMax
// authenticates the group through the GroupId query parameter, so a bundle
// that is never unwrapped sends the whole JSON object as the Bearer token and
// every call fails authentication.
func minimaxCredentials(apiConfig *APIConfig) (apiKey, groupID string) {
	if apiConfig == nil || apiConfig.ApiKey == nil {
		return "", ""
	}
	key := strings.TrimSpace(*apiConfig.ApiKey)
	if strings.HasPrefix(key, "{") {
		var bundle struct {
			APIKey  string `json:"api_key"`
			GroupID string `json:"group_id"`
		}
		if err := json.Unmarshal([]byte(key), &bundle); err == nil {
			return strings.TrimSpace(bundle.APIKey), strings.TrimSpace(bundle.GroupID)
		}
	}
	return key, ""
}

// NewMinimaxModel creates a new Minimax model instance
func NewMinimaxModel(baseURL map[string]string, urlSuffix URLSuffix) *MinimaxModel {
	return &MinimaxModel{
		baseModel: BaseModel{
			BaseURL:    baseURL,
			URLSuffix:  urlSuffix,
			httpClient: common.GetSSRFHTTPClient(),
			// The Bearer token is the bundle's api_key, not the stored
			// JSON object.
			authHeader: func(cfg *APIConfig) (string, string) {
				apiKey, _ := minimaxCredentials(cfg)
				return "Authorization", "Bearer " + apiKey
			},
		},
	}
}

// APIConfigCheck requires the bundle's api_key, not the raw stored value, so
// an instance that only filled in the group ID fails here instead of sending
// an empty Bearer token.
func (m *MinimaxModel) APIConfigCheck(apiConfig *APIConfig) error {
	if m.baseModel.AllowEmptyAPIKey {
		return nil
	}
	apiKey, _ := minimaxCredentials(apiConfig)
	if apiKey == "" {
		return fmt.Errorf("api key is required")
	}
	return nil
}

// endpointURL resolves suffix against the configured base URL and attaches the
// GroupId query parameter when the stored credentials carry one.
func (m *MinimaxModel) endpointURL(apiConfig *APIConfig, suffix string) (string, error) {
	endpoint, err := m.baseModel.EndpointURL(apiConfig, suffix)
	if err != nil {
		return "", err
	}
	_, groupID := minimaxCredentials(apiConfig)
	if groupID == "" {
		return endpoint, nil
	}
	separator := "?"
	if strings.Contains(endpoint, "?") {
		separator = "&"
	}
	return endpoint + separator + "GroupId=" + url.QueryEscape(groupID), nil
}

func (m *MinimaxModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewMinimaxModel(baseURL, m.baseModel.URLSuffix)
}

func (m *MinimaxModel) Name() string {
	return "minimax"
}

func validateMinimaxModelName(modelName string) (string, error) {
	if strings.TrimSpace(modelName) == "" {
		return "", fmt.Errorf("model name is required")
	}
	return strings.TrimSpace(modelName), nil
}

// extractMinimaxAPIError checks a parsed MiniMax response for
// provider-specific or OpenAI-compatible error payloads.
//
// MiniMax can embed errors in the response body even when the HTTP
// status is 200 — the classic case is rate limiting, where the body
// carries a `base_resp` block with a non-zero `status_code` instead
// of the expected `choices` array. Returning the original message
// (which typically contains "rate limit" / "frequency limit" / "429")
// lets the upstream retry predicates match and retry appropriately.
//
// Returns the error description, or "" when no error is present.
func extractMinimaxAPIError(result map[string]interface{}) string {
	if br, ok := result["base_resp"].(map[string]interface{}); ok {
		if sc, _ := br["status_code"].(float64); sc != 0 {
			msg, _ := br["status_msg"].(string)
			if msg == "" {
				return fmt.Sprintf("status_code %v", sc)
			}
			return msg
		}
	}
	if e, ok := result["error"].(map[string]interface{}); ok {
		if msg, _ := e["message"].(string); msg != "" {
			return msg
		}
	}
	return ""
}

// extractMinimaxErrorBody parses a raw HTTP error response body and
// returns the human-readable error message when the body is a
// MiniMax or OpenAI-compatible error JSON. Falls back to the raw
// body string when parsing fails so no information is lost.
func extractMinimaxErrorBody(body []byte) string {
	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return string(body)
	}
	if msg := extractMinimaxAPIError(result); msg != "" {
		return msg
	}
	return string(body)
}

// buildMinimaxRequestBody applies MiniMax thinking controls on both chat paths.
func buildMinimaxRequestBody(config *ChatConfig, modelName string, messages []Message, stream bool) (map[string]any, error) {
	model := strings.ToLower(modelName)
	alwaysThinking := model == "minimax-m4" || model == "minimax-m3.1-flash"
	isM3 := model == "minimax-m3"
	var effort string
	if config != nil && config.Effort != nil {
		effort = strings.ToLower(strings.TrimSpace(*config.Effort))
	}
	requestedOff := config != nil && (config.RequireThinkingOff || effort == "none")
	if alwaysThinking && requestedOff {
		return nil, fmt.Errorf("%s requires adaptive thinking and does not support effort none", modelName)
	}

	body := buildRequestBody(config, modelName, messages, stream)
	if alwaysThinking {
		body["thinking"] = map[string]any{"type": "adaptive"}
		if effort != "" && effort != "default" {
			body["reasoning_effort"] = effort
		}
	} else if config != nil {
		// M3 supports switching thinking on or off, but ignores reasoning depth.
		if !isM3 && config.Effort != nil {
			body["reasoning_effort"] = *config.Effort
		}
		if isM3 && requestedOff {
			body["thinking"] = map[string]any{"type": "disabled"}
		} else if config.Thinking != nil {
			if *config.Thinking {
				body["thinking"] = map[string]any{"type": "adaptive"}
				body["reasoning_split"] = true
			} else {
				body["thinking"] = map[string]any{"type": "disabled"}
			}
		}
	}
	if minimaxReplaysReasoning(model) {
		history := body["messages"].([]map[string]any)
		for i, message := range messages {
			if message.Role == "assistant" && message.ReasoningContent != "" {
				history[i]["reasoning_content"] = message.ReasoningContent
			}
		}
	}
	return body, nil
}

func minimaxReplaysReasoning(model string) bool {
	switch model {
	case "minimax-m4", "minimax-m3.1-flash", "minimax-m3", "deepseek-flash":
		return true
	}
	return false
}

// ChatWithMessages sends multiple messages with roles and returns response
func (m *MinimaxModel) ChatWithMessages(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, modelConfig *ChatConfig, modelUsage *common.ModelUsage) (*ChatResponse, error) {
	if err := m.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	modelName, err := validateMinimaxModelName(modelName)
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, fmt.Errorf("messages is empty")
	}

	modelUrl, err := m.endpointURL(apiConfig, m.baseModel.URLSuffix.Chat)
	if err != nil {
		return nil, err
	}

	reqBody, err := buildMinimaxRequestBody(modelConfig, modelName, messages, false)
	if err != nil {
		return nil, err
	}

	body, err := m.baseModel.doRequest(ctx, modelUrl, apiConfig, reqBody, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}

	// MiniMax can embed errors in a base_resp block with HTTP 200.
	// Check for these before using the shared handler so the caller
	// sees the real error message instead of "no choices in response".
	var result map[string]any
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if errMsg := extractMinimaxAPIError(result); errMsg != "" {
		return nil, fmt.Errorf("minimax API error: %s", errMsg)
	}

	return HandleNonStreamingResponse(ctx, body, modelUsage, modelConfig, OpenAIParserConfig)
}

// ChatStreamlyWithSender sends messages and streams response via sender function
func (m *MinimaxModel) ChatStreamlyWithSender(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, modelConfig *ChatConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	if err := m.APIConfigCheck(apiConfig); err != nil {
		return err
	}
	modelName, err := validateMinimaxModelName(modelName)
	if err != nil {
		return err
	}
	if len(messages) == 0 {
		return fmt.Errorf("messages is empty")
	}
	if sender == nil {
		return fmt.Errorf("sender is required")
	}

	modelUrl, err := m.endpointURL(apiConfig, m.baseModel.URLSuffix.Chat)
	if err != nil {
		return err
	}

	reqBody, err := buildMinimaxRequestBody(modelConfig, modelName, messages, true)
	if err != nil {
		return err
	}
	reqBody["stream_options"] = map[string]interface{}{"include_usage": true}

	return m.baseModel.doStreamRequest(ctx, modelUrl, apiConfig, reqBody, streamCallTimeout, func(body io.ReadCloser) error {
		// Pipe the response through a base_resp checker. MiniMax can send
		// error events (e.g. rate limits) without a choices array, and the
		// shared handler skips those silently. We surface them so the retry
		// predicates can match and the caller sees the real reason.
		pr, pw := io.Pipe()
		defer pr.Close()
		go func() {
			defer pw.Close()
			// resp.Body is owned by doStreamRequest — do NOT close it here.

			scanner := bufio.NewScanner(body)
			scanner.Buffer(make([]byte, 64*1024), 1024*1024)
			for scanner.Scan() {
				line := scanner.Text()
				if strings.HasPrefix(line, "data:") {
					data := strings.TrimSpace(line[5:])
					if data != "" && data != "[DONE]" {
						var event map[string]any
						if json.Unmarshal([]byte(data), &event) == nil {
							if errMsg := extractMinimaxAPIError(event); errMsg != "" {
								pw.CloseWithError(fmt.Errorf("minimax API error: %s", errMsg))
								return
							}
						}
					}
				}
				if _, err := pw.Write([]byte(line + "\n")); err != nil {
					// The reader stopped consuming, which means
					// HandleStreamingResponse already saw the terminal event
					// and returned. There is nothing left to report.
					return
				}
			}
			// A body read error reaches the reader through the pipe, so the
			// caller sees the actual cause instead of a generic "stream ended
			// before [DONE]" from the shared handler.
			pw.CloseWithError(scanner.Err())
		}()

		// The stream's outcome is decided here and nowhere else:
		// HandleStreamingResponse returns once it sees [DONE] or a terminal
		// finish_reason, and its error is the one worth reporting. This
		// function must NOT then wait for the scanner goroutine to finish.
		// MiniMax ends a stream by sending [DONE] and leaving the connection
		// open, so scanner.Scan() never observes an EOF; a wait here blocked
		// for the whole streamCallTimeout (20 minutes) even though the answer
		// was already complete. Because this returns immediately,
		// doStreamRequest's deferred resp.Body.Close() unblocks the scanner
		// and the goroutine exits.
		return HandleStreamingResponse(pr, modelUsage, modelConfig, OpenAIParserConfig, sender)
	})
}

// Embed embeds a list of texts into embeddings
func (m *MinimaxModel) Embed(ctx context.Context, modelName *string, request EmbedRequest, apiConfig *APIConfig, embeddingConfig *EmbeddingConfig, modelUsage *common.ModelUsage) ([]EmbeddingData, error) {
	return nil, fmt.Errorf("not implemented")
}

func (m *MinimaxModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	if err := m.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	apiKey, _ := minimaxCredentials(apiConfig)

	modelUrl, err := m.endpointURL(apiConfig, m.baseModel.URLSuffix.Models)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, nonStreamCallTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", modelUrl, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", apiKey))
	req.Header.Set("Accept", "application/json")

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
		return nil, fmt.Errorf("minimax API error: status %d: %s", resp.StatusCode, extractMinimaxErrorBody(body))
	}

	// Parse response
	var modelList ModelList
	if err = json.Unmarshal(body, &modelList); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if modelList.Models == nil {
		return nil, fmt.Errorf("invalid models list format")
	}
	models := ParseListModel(modelList)
	if len(models) == 0 {
		return nil, fmt.Errorf("invalid models list format")
	}
	return models, nil
}

func (m *MinimaxModel) Balance(ctx context.Context, apiConfig *APIConfig) (map[string]interface{}, error) {
	return nil, fmt.Errorf("%s: no such method: Balance", m.Name())
}

func (m *MinimaxModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, apiConfig)
	return err
}

// Rerank calculates similarity scores between query and documents
func (m *MinimaxModel) Rerank(ctx context.Context, modelName *string, request RerankRequest, apiConfig *APIConfig, rerankConfig *RerankConfig, modelUsage *common.ModelUsage) (*RerankResponse, error) {
	return nil, fmt.Errorf("%s, Rerank not implemented", m.Name())
}

// TranscribeAudio transcribe audio
func (m *MinimaxModel) TranscribeAudio(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage) (*ASRResponse, error) {
	return nil, fmt.Errorf("%s: no such method: TranscribeAudio", m.Name())
}

func (m *MinimaxModel) TranscribeAudioWithSender(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: TranscribeAudioWithSender", m.Name())
}

// AudioSpeech convert text to audio
func (m *MinimaxModel) AudioSpeech(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage) (*TTSResponse, error) {
	if err := m.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	if audioContent == nil || *audioContent == "" {
		return nil, fmt.Errorf("text content is empty")
	}
	apiKey, _ := minimaxCredentials(apiConfig)

	modelUrl, err := m.endpointURL(apiConfig, m.baseModel.URLSuffix.TTS)
	if err != nil {
		return nil, err
	}

	reqBody := map[string]interface{}{
		"model": modelName,
		"text":  audioContent,
	}
	if ttsConfig != nil && ttsConfig.Params != nil {
		for key, value := range ttsConfig.Params {
			reqBody[key] = value
		}
	}
	if ttsConfig != nil && ttsConfig.Format != "" {
		reqBody["audio_setting"] = map[string]interface{}{
			"format": ttsConfig.Format,
		}
	}
	reqBody["stream"] = false

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, longOpCallTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "POST", modelUrl, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", apiKey))

	resp, err := m.baseModel.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("MiniMax TTS API error: status %d, body: %s", resp.StatusCode, string(body))
	}

	var result struct {
		BaseResp struct {
			StatusCode int    `json:"status_code"`
			StatusMsg  string `json:"status_msg"`
		} `json:"base_resp"`
		Data struct {
			Audio string `json:"audio"` // HEX
		} `json:"data"`
	}

	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	if result.BaseResp.StatusCode != 0 {
		return nil, fmt.Errorf("MiniMax TTS returned error: %d - %s", result.BaseResp.StatusCode, result.BaseResp.StatusMsg)
	}

	// format HEX
	audioBytes, err := hex.DecodeString(result.Data.Audio)
	if err != nil {
		return nil, fmt.Errorf("failed to decode MiniMax hex audio: %w", err)
	}

	return &TTSResponse{
		Audio: audioBytes,
	}, nil
}

func (m *MinimaxModel) AudioSpeechWithSender(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	if err := m.APIConfigCheck(apiConfig); err != nil {
		return err
	}
	if audioContent == nil || *audioContent == "" {
		return fmt.Errorf("text content is empty")
	}
	apiKey, _ := minimaxCredentials(apiConfig)

	ttsSuffix := m.baseModel.URLSuffix.TTS
	if ttsSuffix == "" {
		ttsSuffix = "v1/t2a_v2"
	}
	modelUrl, err := m.endpointURL(apiConfig, ttsSuffix)
	if err != nil {
		return err
	}

	reqBody := map[string]interface{}{
		"model": modelName,
		"text":  audioContent,
	}
	if ttsConfig != nil && ttsConfig.Params != nil {
		for key, value := range ttsConfig.Params {
			reqBody[key] = value
		}
	}
	reqBody["stream"] = false

	if ttsConfig != nil && ttsConfig.Format != "" {
		reqBody["audio_setting"] = map[string]interface{}{
			"format": ttsConfig.Format,
		}
	}

	reqBody["stream"] = true

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("failed to marshal request: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, streamCallTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "POST", modelUrl, bytes.NewBuffer(jsonData))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", apiKey))

	resp, err := m.baseModel.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("MiniMax stream TTS API error: %d, body: %s", resp.StatusCode, string(body))
	}

	type minimaxTTSEvent struct {
		Data struct {
			Audio  string `json:"audio"`
			Status int    `json:"status"`
		} `json:"data"`
	}

	if _, err := ParseSSEStream[minimaxTTSEvent](resp.Body, func(event minimaxTTSEvent) error {
		if event.Data.Audio != "" {
			audioBytes, err := hex.DecodeString(event.Data.Audio)
			if err == nil && len(audioBytes) > 0 {
				chunk := string(audioBytes)
				if errSend := sender(&chunk, nil); errSend != nil {
					return errSend
				}
			}
		}

		return nil
	}); err != nil {
		return fmt.Errorf("failed to scan response body: %w", err)
	}

	return nil
}

// OCRFile OCR file
func (m *MinimaxModel) OCRFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, ocrConfig *OCRConfig, modelUsage *common.ModelUsage) (*OCRFileResponse, error) {
	return nil, fmt.Errorf("%s: no such method: OCRFile", m.Name())
}

// ParseFile parse file
func (m *MinimaxModel) ParseFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, parseFileConfig *ParseFileConfig, modelUsage *common.ModelUsage) (*ParseFileResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ParseFile", m.Name())
}

func (m *MinimaxModel) ListTasks(ctx context.Context, apiConfig *APIConfig) ([]ListTaskStatus, error) {
	return nil, fmt.Errorf("%s: no such method: ListTasks", m.Name())
}

func (m *MinimaxModel) ShowTask(ctx context.Context, taskID string, apiConfig *APIConfig) (*TaskResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ShowTask", m.Name())
}

func (m *MinimaxModel) Decide(ctx context.Context, modelName *string, request *DecideRequest, apiConfig *APIConfig, modelUsage *common.ModelUsage) (*DecideResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Decide", m.Name())
}
