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
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"

	"ragflow/internal/common"
)

const (
	// lingeeOCRMaxResponseBytes bounds one synchronous document parse. OXR
	// returns Markdown only, so this leaves generous headroom for large tables
	// while still rejecting an unbounded or misconfigured response.
	lingeeOCRMaxResponseBytes int64 = 64 << 20
	lingeeOCRVerifyTimeout          = 60 * time.Second
	lingeeOCRVerifyMaxBytes   int64 = 4 << 20
	lingeeOCRDefaultAPIKey          = "dummy"
	// lingeeOXRInvalidParamCode is the validation-error code in the pinned
	// OXR /v1/parse/sync contract (SoMarkAI/OXR b2ee4ac). OXR reports document
	// decode failures and upstream processing failures alike as code 1137,
	// so 1137 stays retryable.
	lingeeOXRInvalidParamCode = 1133
)

// LingeeOCRModel drives the self-hosted Lingee-OCR model served by the
// official SoMark OXR HTTP API pinned by the model's deployment script:
// POST {base}/v1/parse/sync with a multipart file, api_key and
// output_formats=markdown. The response carries data.result.outputs.markdown
// and an optional list of warnings. There is no hosted Lingee-OCR service, so
// this driver never uses a catalog, environment or localhost fallback endpoint.
type LingeeOCRModel struct {
	baseModel BaseModel
}

func NewLingeeOCRModel(baseURL map[string]string, urlSuffix URLSuffix) *LingeeOCRModel {
	client := *common.GetSchemeSafeLongCallHTTPClient()
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) == 0 {
			return nil
		}
		if len(via) >= 10 {
			return fmt.Errorf("Lingee-OCR stopped after 10 redirects")
		}
		if !sameURLOrigin(req.URL, via[0].URL) {
			return fmt.Errorf("Lingee-OCR refused redirect to another origin")
		}
		return nil
	}
	return &LingeeOCRModel{
		baseModel: BaseModel{
			BaseURL:          baseURL,
			URLSuffix:        urlSuffix,
			AllowEmptyAPIKey: true,
			httpClient:       &client,
		},
	}
}

func (m *LingeeOCRModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewLingeeOCRModel(baseURL, m.baseModel.URLSuffix)
}

func (m *LingeeOCRModel) Name() string {
	return "lingee-ocr"
}

func (m *LingeeOCRModel) ChatWithMessages(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, chatModelConfig *ChatConfig, modelUsage *common.ModelUsage) (*ChatResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ChatWithMessages", m.Name())
}

func (m *LingeeOCRModel) ChatStreamlyWithSender(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, modelConfig *ChatConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: ChatStreamlyWithSender", m.Name())
}

func (m *LingeeOCRModel) Embed(ctx context.Context, modelName *string, request EmbedRequest, apiConfig *APIConfig, embeddingConfig *EmbeddingConfig, modelUsage *common.ModelUsage) ([]EmbeddingData, error) {
	return nil, fmt.Errorf("%s: no such method: Embed", m.Name())
}

func (m *LingeeOCRModel) Rerank(ctx context.Context, modelName *string, request RerankRequest, apiConfig *APIConfig, rerankConfig *RerankConfig, modelUsage *common.ModelUsage) (*RerankResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Rerank", m.Name())
}

func (m *LingeeOCRModel) TranscribeAudio(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage) (*ASRResponse, error) {
	return nil, fmt.Errorf("%s: no such method: TranscribeAudio", m.Name())
}

func (m *LingeeOCRModel) TranscribeAudioWithSender(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: TranscribeAudioWithSender", m.Name())
}

func (m *LingeeOCRModel) AudioSpeech(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage) (*TTSResponse, error) {
	return nil, fmt.Errorf("%s: no such method: AudioSpeech", m.Name())
}

func (m *LingeeOCRModel) AudioSpeechWithSender(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: AudioSpeechWithSender", m.Name())
}

// parseEndpoint ensures the OXR /v1 prefix is present exactly once whether the
// configured base URL is http://host:18000 or http://host:18000/v1.
func (m *LingeeOCRModel) parseEndpoint(apiConfig *APIConfig) (string, error) {
	baseURL, err := m.baseModel.GetBaseURL(apiConfig)
	if err != nil {
		return "", fmt.Errorf("Lingee-OCR: %w", err)
	}
	suffix := strings.Trim(strings.TrimSpace(m.baseModel.URLSuffix.OCR), "/")
	if suffix == "" {
		suffix = "parse/sync"
	}
	if !strings.HasPrefix(suffix, "v1/") {
		suffix = "v1/" + suffix
	}
	return joinURL(baseURL, suffix), nil
}

func lingeeOCRAPIKey(apiConfig *APIConfig) (key string, configured bool) {
	if apiConfig != nil && apiConfig.ApiKey != nil {
		if key = strings.TrimSpace(*apiConfig.ApiKey); key != "" {
			return key, key != lingeeOCRDefaultAPIKey
		}
	}
	return lingeeOCRDefaultAPIKey, false
}

type lingeeOCRResponse struct {
	Code     int      `json:"code"`
	Message  string   `json:"message"`
	Warnings []string `json:"warnings"`
	Data     *struct {
		TaskID string  `json:"task_id"`
		Error  *string `json:"error"`
		Result *struct {
			FileName string `json:"file_name"`
			Outputs  *struct {
				Markdown *string `json:"markdown"`
			} `json:"outputs"`
		} `json:"result"`
	} `json:"data"`
}

func (m *LingeeOCRModel) parse(ctx context.Context, content []byte, apiConfig *APIConfig, maxBytes int64) (string, []string, error) {
	endpoint, err := m.parseEndpoint(apiConfig)
	if err != nil {
		return "", nil, err
	}
	apiKey, configuredKey := lingeeOCRAPIKey(apiConfig)
	if configuredKey {
		parsed, parseErr := url.Parse(endpoint)
		if parseErr != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Hostname() == "" {
			return "", nil, fmt.Errorf("Lingee-OCR requires HTTPS when an API key is configured; use a TLS proxy for credentialed HTTP deployments")
		}
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", ocrUploadFilename(content))
	if err != nil {
		return "", nil, fmt.Errorf("Lingee-OCR create file: %w", err)
	}
	if _, err = part.Write(content); err != nil {
		return "", nil, fmt.Errorf("Lingee-OCR write file: %w", err)
	}
	if err = writer.WriteField("api_key", apiKey); err != nil {
		return "", nil, fmt.Errorf("Lingee-OCR write api_key: %w", err)
	}
	if err = writer.WriteField("output_formats", "markdown"); err != nil {
		return "", nil, fmt.Errorf("Lingee-OCR write output_formats: %w", err)
	}
	if err = writer.Close(); err != nil {
		return "", nil, fmt.Errorf("Lingee-OCR finalize form: %w", err)
	}

	req, err := http.NewRequestWithContext(common.WithoutProviderLogging(ctx), http.MethodPost, endpoint, &body)
	if err != nil {
		return "", nil, fmt.Errorf("Lingee-OCR create request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Accept", "application/json")

	resp, err := m.baseModel.httpClient.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("Lingee-OCR request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode > 299 {
		errorBody, readErr := readModelErrorBody(resp.Body)
		if readErr != nil {
			return "", nil, fmt.Errorf("API request failed with status %d; failed to read error response: %w", resp.StatusCode, readErr)
		}
		return "", nil, &APIStatusError{Status: resp.StatusCode, Body: string(errorBody)}
	}

	responseBody, err := readModelResponseBodyLimited(resp.Body, maxBytes)
	if err != nil {
		return "", nil, fmt.Errorf("Lingee-OCR response: %w", err)
	}
	var payload lingeeOCRResponse
	if err = json.Unmarshal(responseBody, &payload); err != nil {
		return "", nil, fmt.Errorf("Lingee-OCR response: %w", err)
	}
	if payload.Code != 0 {
		message := strings.TrimSpace(payload.Message)
		if message == "" {
			message = "request failed"
		}
		err := fmt.Errorf("Lingee-OCR error code %d: %s", payload.Code, message)
		if payload.Code == lingeeOXRInvalidParamCode {
			return "", nil, &localInputError{err}
		}
		return "", nil, err
	}
	if payload.Data == nil {
		return "", nil, fmt.Errorf("Lingee-OCR returned no data")
	}
	if payload.Data.Error != nil && strings.TrimSpace(*payload.Data.Error) != "" {
		return "", nil, fmt.Errorf("Lingee-OCR: %s", strings.TrimSpace(*payload.Data.Error))
	}
	if payload.Data.Result == nil || payload.Data.Result.Outputs == nil || payload.Data.Result.Outputs.Markdown == nil {
		return "", nil, fmt.Errorf("Lingee-OCR returned no markdown result")
	}
	return *payload.Data.Result.Outputs.Markdown, payload.Warnings, nil
}

func (m *LingeeOCRModel) OCRFile(ctx context.Context, modelName *string, content []byte, _ *string, apiConfig *APIConfig, ocrConfig *OCRConfig, modelUsage *common.ModelUsage) (*OCRFileResponse, error) {
	if len(content) == 0 {
		return nil, &localInputError{fmt.Errorf("Lingee-OCR requires PDF or image content")}
	}
	timeout := longOpCallTimeout
	if ocrConfig != nil && ocrConfig.Timeout > 0 {
		timeout = ocrConfig.Timeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if ocrMIMEType(content) == "application/pdf" {
		// OXR returns a single Markdown document. Render selected pages separately
		// to preserve source positions and avoid uploading excluded pages.
		var warnings []string
		result, err := recognizePDFPages(ctx, "Lingee-OCR", content, ocrConfig, func(page image.Image) (string, error) {
			var buf bytes.Buffer
			if err := png.Encode(&buf, page); err != nil {
				return "", &localInputError{err}
			}
			text, notes, err := m.parse(ctx, buf.Bytes(), apiConfig, lingeeOCRMaxResponseBytes)
			warnings = append(warnings, notes...)
			return text, err
		})
		if err != nil {
			return nil, err
		}
		result.Warnings = warnings
		return result, nil
	}
	text, warnings, err := m.parse(ctx, content, apiConfig, lingeeOCRMaxResponseBytes)
	if err != nil {
		return nil, err
	}
	return &OCRFileResponse{Text: &text, Warnings: warnings}, nil
}

// VerifyOCRConnection sends a small probe image through the same synchronous
// parse route used for real documents, so endpoint, form contract and the
// server's document pipeline are all exercised.
func (m *LingeeOCRModel) VerifyOCRConnection(ctx context.Context, apiConfig *APIConfig) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, lingeeOCRVerifyTimeout)
	defer cancel()
	_, _, err := m.parse(ctx, paddleOCRProbePNG(), apiConfig, lingeeOCRVerifyMaxBytes)
	return err
}

func (m *LingeeOCRModel) ParseFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, parseFileConfig *ParseFileConfig, modelUsage *common.ModelUsage) (*ParseFileResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ParseFile", m.Name())
}

func (m *LingeeOCRModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	manager := GetProviderManager()
	if manager == nil {
		return nil, fmt.Errorf("provider '%s' not found", m.Name())
	}
	provider := manager.FindProvider(m.Name())
	if provider == nil {
		return nil, fmt.Errorf("provider '%s' not found", m.Name())
	}
	var modelList []ListModelResponse
	for _, model := range provider.Models {
		modelList = append(modelList, ListModelResponse{
			Name:          model.Name,
			ContextLength: model.ContextLength,
			MaxOutput:     model.MaxOutput,
			ModelTypes:    model.ModelTypes,
			Thinking:      model.Thinking,
			MaxDimension:  model.MaxDimension,
			MaxBatchSize:  model.MaxBatchSize,
			Dimensions:    model.Dimensions,
		})
	}
	if len(modelList) == 0 {
		return nil, fmt.Errorf("no models found for provider '%s'", m.Name())
	}
	return modelList, nil
}

func (m *LingeeOCRModel) Balance(ctx context.Context, apiConfig *APIConfig) (map[string]interface{}, error) {
	return nil, fmt.Errorf("%s: no such method: Balance", m.Name())
}

func (m *LingeeOCRModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	return m.VerifyOCRConnection(ctx, apiConfig)
}

func (m *LingeeOCRModel) ListTasks(ctx context.Context, apiConfig *APIConfig) ([]ListTaskStatus, error) {
	return nil, fmt.Errorf("%s: no such method: ListTasks", m.Name())
}

func (m *LingeeOCRModel) ShowTask(ctx context.Context, taskID string, apiConfig *APIConfig) (*TaskResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ShowTask", m.Name())
}

func (m *LingeeOCRModel) Decide(ctx context.Context, modelName *string, request *DecideRequest, apiConfig *APIConfig, modelUsage *common.ModelUsage) (*DecideResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Decide", m.Name())
}

// ResolveImageOCREndpoint implements ImageOCREndpointResolver. Only the
// instance URL map supplies the endpoint; there is no cloud or localhost
// fallback for an explicitly selected Lingee-OCR instance.
func (m *LingeeOCRModel) ResolveImageOCREndpoint(apiConfig *APIConfig) (string, error) {
	baseURL, err := m.baseModel.GetBaseURL(apiConfig)
	if err != nil {
		return "", fmt.Errorf("Lingee-OCR: %w", err)
	}
	if strings.TrimSpace(baseURL) == "" {
		return "", fmt.Errorf("Lingee-OCR requires a custom endpoint")
	}
	return baseURL, nil
}
