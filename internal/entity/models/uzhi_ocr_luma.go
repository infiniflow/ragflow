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
	"mime/multipart"
	"net/http"
	"sort"
	"strings"
	"time"

	"ragflow/internal/common"
)

const (
	uzhiOCRLumaMaxResponseBytes int64 = 64 << 20
	uzhiOCRLumaHealthTimeout          = 30 * time.Second
	uzhiOCRLumaHealthBodyBytes  int64 = 64 << 10
)

// UzhiOCRLumaModel drives the stateless Uzhi-OCR-Luma-3.1 HTTP API
// (`uzhi-ocr-luma serve`): POST /parse accepts a PDF or image and returns the
// parsed Markdown with per-page results. Verification uses GET /health instead
// of parsing a probe image.
type UzhiOCRLumaModel struct {
	baseModel BaseModel
}

// NewUzhiOCRLumaModel creates an Uzhi-OCR-Luma driver.
func NewUzhiOCRLumaModel(baseURL map[string]string, urlSuffix URLSuffix) *UzhiOCRLumaModel {
	return &UzhiOCRLumaModel{
		baseModel: BaseModel{
			BaseURL:          baseURL,
			URLSuffix:        urlSuffix,
			AllowEmptyAPIKey: true,
			httpClient:       common.GetSchemeSafeLongCallHTTPClient(),
		},
	}
}

func (m *UzhiOCRLumaModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewUzhiOCRLumaModel(baseURL, m.baseModel.URLSuffix)
}

func (m *UzhiOCRLumaModel) Name() string {
	return "uzhi-ocr-luma"
}

func (m *UzhiOCRLumaModel) ChatWithMessages(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, chatModelConfig *ChatConfig, modelUsage *common.ModelUsage) (*ChatResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ChatWithMessages", m.Name())
}

func (m *UzhiOCRLumaModel) ChatStreamlyWithSender(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, modelConfig *ChatConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: ChatStreamlyWithSender", m.Name())
}

func (m *UzhiOCRLumaModel) Embed(ctx context.Context, modelName *string, request EmbedRequest, apiConfig *APIConfig, embeddingConfig *EmbeddingConfig, modelUsage *common.ModelUsage) ([]EmbeddingData, error) {
	return nil, fmt.Errorf("%s: no such method: Embed", m.Name())
}

func (m *UzhiOCRLumaModel) Rerank(ctx context.Context, modelName *string, request RerankRequest, apiConfig *APIConfig, rerankConfig *RerankConfig, modelUsage *common.ModelUsage) (*RerankResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Rerank", m.Name())
}

func (m *UzhiOCRLumaModel) TranscribeAudio(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage) (*ASRResponse, error) {
	return nil, fmt.Errorf("%s: no such method: TranscribeAudio", m.Name())
}

func (m *UzhiOCRLumaModel) TranscribeAudioWithSender(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: TranscribeAudioWithSender", m.Name())
}

func (m *UzhiOCRLumaModel) AudioSpeech(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage) (*TTSResponse, error) {
	return nil, fmt.Errorf("%s: no such method: AudioSpeech", m.Name())
}

func (m *UzhiOCRLumaModel) AudioSpeechWithSender(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: AudioSpeechWithSender", m.Name())
}

func (m *UzhiOCRLumaModel) Balance(ctx context.Context, apiConfig *APIConfig) (map[string]interface{}, error) {
	return nil, fmt.Errorf("%s: no such method: Balance", m.Name())
}

func (m *UzhiOCRLumaModel) ListTasks(ctx context.Context, apiConfig *APIConfig) ([]ListTaskStatus, error) {
	return nil, fmt.Errorf("%s: no such method: ListTasks", m.Name())
}

func (m *UzhiOCRLumaModel) ShowTask(ctx context.Context, taskID string, apiConfig *APIConfig) (*TaskResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ShowTask", m.Name())
}

func (m *UzhiOCRLumaModel) Decide(ctx context.Context, modelName *string, request *DecideRequest, apiConfig *APIConfig, modelUsage *common.ModelUsage) (*DecideResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Decide", m.Name())
}

func (m *UzhiOCRLumaModel) ParseFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, parseFileConfig *ParseFileConfig, modelUsage *common.ModelUsage) (*ParseFileResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ParseFile", m.Name())
}

// ListModels returns the bundled provider catalog models so the provider
// settings picker can offer the model without probing the local service.
func (m *UzhiOCRLumaModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	pm := GetProviderManager()
	if pm == nil {
		return nil, fmt.Errorf("provider manager not initialized")
	}
	provider := pm.FindProvider(m.Name())
	if provider == nil {
		return nil, fmt.Errorf("provider '%s' not found", m.Name())
	}
	modelList := make([]ListModelResponse, 0, len(provider.Models))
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

// CheckConnection verifies the Uzhi-OCR-Luma HTTP service through its health
// endpoint. A 401/403 response is reported as an authentication failure; other
// non-200 responses are connection failures.
func (m *UzhiOCRLumaModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return err
	}
	baseURL, err := m.baseModel.GetBaseURL(apiConfig)
	if err != nil {
		return err
	}
	healthURL := joinURL(baseURL, "health")
	probeCtx, cancel := context.WithTimeout(ctx, uzhiOCRLumaHealthTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, healthURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create health request: %w", err)
	}
	if auth := BearerAuth(apiConfig); auth != "" {
		req.Header.Set("Authorization", auth)
	}

	resp, err := m.baseModel.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("connection failed: %w", err)
	}
	defer resp.Body.Close()

	body, readErr := readModelResponseBodyLimited(resp.Body, uzhiOCRLumaHealthBodyBytes)
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("authentication failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if readErr != nil {
		return fmt.Errorf("failed to read health response: %w", readErr)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Uzhi-OCR-Luma health check returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var health struct {
		Status  string `json:"status"`
		Service string `json:"service"`
	}
	if err := json.Unmarshal(body, &health); err != nil {
		return fmt.Errorf("invalid Uzhi-OCR-Luma health response: %w", err)
	}
	if !strings.EqualFold(strings.TrimSpace(health.Status), "ok") {
		return fmt.Errorf("Uzhi-OCR-Luma service is not ready (status %q)", health.Status)
	}
	if service := strings.TrimSpace(health.Service); service != "" && !strings.Contains(strings.ToLower(service), "uzhi-ocr-luma") {
		return fmt.Errorf("not an Uzhi-OCR-Luma service (service %q)", service)
	}
	return nil
}

// VerifyOCRConnection checks the service health rather than submitting a
// verification image to the document parser.
func (m *UzhiOCRLumaModel) VerifyOCRConnection(ctx context.Context, apiConfig *APIConfig) error {
	return m.CheckConnection(ctx, apiConfig)
}

type uzhiOCRLumaPage struct {
	PageIdx  int    `json:"page_idx"`
	Markdown string `json:"md_content"`
}

type uzhiOCRLumaParseResponse struct {
	Markdown        string            `json:"md_content"`
	Model           string            `json:"model"`
	Pages           []uzhiOCRLumaPage `json:"pages"`
	RuntimeWarnings []string          `json:"runtime_warnings"`
	Detail          string            `json:"detail"`
}

// OCRFile uploads a PDF or image to POST /parse and maps the page Markdown to
// the OCR response contract. Pages carry a single unlocated text block because
// the stateless API returns Markdown per page without bounding boxes.
func (m *UzhiOCRLumaModel) OCRFile(ctx context.Context, modelName *string, content []byte, fileURL *string, apiConfig *APIConfig, ocrConfig *OCRConfig, modelUsage *common.ModelUsage) (*OCRFileResponse, error) {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	if len(content) == 0 {
		return nil, fmt.Errorf("Uzhi-OCR-Luma requires PDF or image content")
	}
	parseURL, err := m.baseModel.EndpointURL(apiConfig, m.baseModel.URLSuffix.OCR)
	if err != nil {
		return nil, err
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", ocrUploadFilename(content))
	if err != nil {
		return nil, fmt.Errorf("failed to create upload field: %w", err)
	}
	if _, err := part.Write(content); err != nil {
		return nil, fmt.Errorf("failed to write upload content: %w", err)
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("failed to finalize upload form: %w", err)
	}

	callCtx, cancel := context.WithTimeout(ctx, paddleOCRCallTimeout(ocrConfig))
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, parseURL, &body)
	if err != nil {
		return nil, fmt.Errorf("failed to create parse request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if auth := BearerAuth(apiConfig); auth != "" {
		req.Header.Set("Authorization", auth)
	}

	resp, err := m.baseModel.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send Uzhi-OCR-Luma parse request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		errorBody, _ := readModelErrorBody(resp.Body)
		return nil, fmt.Errorf("Uzhi-OCR-Luma parse failed: %w", &APIStatusError{
			Status: resp.StatusCode,
			Body:   strings.TrimSpace(string(errorBody)),
		})
	}
	responseBody, err := readModelResponseBodyLimited(resp.Body, uzhiOCRLumaMaxResponseBytes)
	if err != nil {
		return nil, fmt.Errorf("failed to read Uzhi-OCR-Luma response: %w", err)
	}
	var payload uzhiOCRLumaParseResponse
	if err := json.Unmarshal(responseBody, &payload); err != nil {
		return nil, fmt.Errorf("failed to parse Uzhi-OCR-Luma response: %w", err)
	}
	if strings.TrimSpace(payload.Detail) != "" {
		return nil, fmt.Errorf("Uzhi-OCR-Luma parse failed: %s", strings.TrimSpace(payload.Detail))
	}

	text := payload.Markdown
	orderedPages := append([]uzhiOCRLumaPage(nil), payload.Pages...)
	sort.SliceStable(orderedPages, func(i, j int) bool {
		return orderedPages[i].PageIdx < orderedPages[j].PageIdx
	})
	ocrPages := make([]OCRPage, 0, len(orderedPages))
	pageTexts := make([]string, 0, len(orderedPages))
	for _, page := range orderedPages {
		if page.PageIdx < 0 {
			continue
		}
		ocrPage := OCRPage{Index: page.PageIdx}
		if page.Markdown != "" {
			ocrPage.Blocks = []OCRBlock{{Text: page.Markdown}}
		}
		ocrPages = append(ocrPages, ocrPage)
		pageTexts = append(pageTexts, page.Markdown)
	}
	if text == "" && len(pageTexts) > 0 {
		text = strings.Join(pageTexts, "\n\n---\n\n")
	}
	if len(ocrPages) == 0 && text != "" {
		ocrPages = []OCRPage{{Index: 0, Blocks: []OCRBlock{{Text: text}}}}
	}

	response := &OCRFileResponse{
		Text:     &text,
		Pages:    ocrPages,
		Warnings: append([]string(nil), payload.RuntimeWarnings...),
	}
	return response, nil
}

// ResolveImageOCREndpoint implements ImageOCREndpointResolver using only the
// configured instance URL or catalog URL map; it never falls back to process
// environment variables or a hardcoded localhost address.
func (m *UzhiOCRLumaModel) ResolveImageOCREndpoint(apiConfig *APIConfig) (string, error) {
	return m.baseModel.GetBaseURL(apiConfig)
}
