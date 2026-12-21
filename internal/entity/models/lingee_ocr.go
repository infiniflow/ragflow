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
	"io"
	"mime/multipart"
	"net/http"
	"sort"
	"strings"
	"time"

	"ragflow/internal/common"

	"go.uber.org/zap"
)

const (
	lingeeOCRMaxResponseBytes int64 = 64 << 20
	lingeeOCRVerifyTimeout          = 30 * time.Second
)

// LingeeOCRModel drives a locally deployed Lingee-OCR model through the
// SoMark OXR all-in-one parsing service. Lingee-OCR is a derivative of SoMark
// OXR-1.0 and uses the same HTTP contract: POST {base}/v1/parse/sync uploads a
// PDF or image as multipart form data and returns Markdown plus optional
// structured page blocks in data.result.outputs.
type LingeeOCRModel struct {
	baseModel BaseModel
}

// NewLingeeOCRModel creates a Lingee-OCR driver.
func NewLingeeOCRModel(baseURL map[string]string, urlSuffix URLSuffix) *LingeeOCRModel {
	return &LingeeOCRModel{
		baseModel: BaseModel{
			BaseURL:          baseURL,
			URLSuffix:        urlSuffix,
			AllowEmptyAPIKey: true,
			// The sync parse endpoint answers only after the document has been
			// processed, so it uses the client without a response-header
			// timeout and relies on the per-call context deadline.
			httpClient: common.GetSchemeSafeLongCallHTTPClient(),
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

func (m *LingeeOCRModel) Decide(ctx context.Context, modelName *string, request *DecideRequest, apiConfig *APIConfig, modelUsage *common.ModelUsage) (*DecideResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Decide", m.Name())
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

type lingeeOCRSyncResponse struct {
	Code     int                `json:"code"`
	Message  string             `json:"message"`
	Warnings []string           `json:"warnings"`
	Data     *lingeeOCRSyncData `json:"data"`
}

type lingeeOCRSyncData struct {
	TaskID string               `json:"task_id"`
	Error  *string              `json:"error"`
	Result *lingeeOCRSyncResult `json:"result"`
}

type lingeeOCRSyncResult struct {
	FileName string                 `json:"file_name"`
	Outputs  lingeeOCRResultOutputs `json:"outputs"`
}

type lingeeOCRResultOutputs struct {
	Markdown *string              `json:"markdown"`
	JSON     *lingeeOCRJSONOutput `json:"json"`
}

type lingeeOCRJSONOutput struct {
	Pages []lingeeOCRPage `json:"pages"`
}

type lingeeOCRPage struct {
	PageNum   *int `json:"page_num"`
	PageIndex *int `json:"page_index"`
	PageSize  *struct {
		Width  float64 `json:"w"`
		Height float64 `json:"h"`
	} `json:"page_size"`
	Blocks []lingeeOCRBlock `json:"blocks"`
}

type lingeeOCRBlock struct {
	Idx     int       `json:"idx"`
	Type    string    `json:"type"`
	Label   string    `json:"label"`
	BBox    []float64 `json:"bbox"`
	Content string    `json:"content"`
	Text    string    `json:"text"`
	Format  string    `json:"format"`
}

func lingeeOCRAPIKey(apiConfig *APIConfig) string {
	if apiConfig == nil || apiConfig.ApiKey == nil {
		return ""
	}
	raw := strings.TrimSpace(*apiConfig.ApiKey)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "{") {
		return ProviderJSONConfigValue(raw, "lingee_ocr_api_key", "LINGEE_OCR_API_KEY", "api_key")
	}
	return raw
}

// OCRFile parses a PDF or image through the synchronous OXR endpoint and
// returns the Markdown plus structured page blocks when the service includes
// JSON output.
func (m *LingeeOCRModel) OCRFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, ocrConfig *OCRConfig, modelUsage *common.ModelUsage) (*OCRFileResponse, error) {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	if len(content) == 0 {
		return nil, fmt.Errorf("Lingee-OCR requires file content")
	}
	endpoint, err := m.baseModel.EndpointURL(apiConfig, m.baseModel.URLSuffix.OCR)
	if err != nil {
		return nil, err
	}

	timeout := longOpCallTimeout
	if ocrConfig != nil && ocrConfig.Timeout > 0 {
		timeout = ocrConfig.Timeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	payload, err := m.syncParse(ctx, endpoint, content, lingeeOCRAPIKey(apiConfig))
	if err != nil {
		return nil, err
	}
	if payload.Data == nil || payload.Data.Result == nil {
		if payload.Data != nil && payload.Data.Error != nil && strings.TrimSpace(*payload.Data.Error) != "" {
			return nil, fmt.Errorf("Lingee-OCR: parse failed: %s", strings.TrimSpace(*payload.Data.Error))
		}
		return nil, fmt.Errorf("Lingee-OCR: parse response carries no result")
	}
	response, err := payload.Data.Result.ocrResponse()
	if err != nil {
		return nil, err
	}
	response.Warnings = append(response.Warnings, payload.Warnings...)
	common.Info("Lingee-OCR parse finished",
		zap.Int("text_len", len(*response.Text)),
		zap.Int("page_count", len(response.Pages)))
	return response, nil
}

func (m *LingeeOCRModel) syncParse(ctx context.Context, endpoint string, content []byte, apiKey string) (*lingeeOCRSyncResponse, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", ocrUploadFilename(content))
	if err != nil {
		return nil, fmt.Errorf("Lingee-OCR create file: %w", err)
	}
	if _, err = part.Write(content); err != nil {
		return nil, fmt.Errorf("Lingee-OCR write file: %w", err)
	}
	_ = writer.WriteField("api_key", apiKey)
	_ = writer.WriteField("output_formats", "markdown")
	_ = writer.WriteField("output_formats", "json")
	if err = writer.Close(); err != nil {
		return nil, fmt.Errorf("Lingee-OCR finalize form: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return nil, fmt.Errorf("Lingee-OCR request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := m.baseModel.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Lingee-OCR parse: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, lingeeOCRMaxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("Lingee-OCR read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Lingee-OCR: %w", &APIStatusError{Status: resp.StatusCode, Body: lingeeErrorBody(raw)})
	}
	if int64(len(raw)) > lingeeOCRMaxResponseBytes {
		return nil, fmt.Errorf("Lingee-OCR response exceeds %d bytes", lingeeOCRMaxResponseBytes)
	}
	var payload lingeeOCRSyncResponse
	if err = json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("Lingee-OCR decode response: %w", err)
	}
	if payload.Code != 0 {
		message := strings.TrimSpace(payload.Message)
		if message != "" {
			return nil, fmt.Errorf("Lingee-OCR: parse rejected (code=%d): %s", payload.Code, message)
		}
		return nil, fmt.Errorf("Lingee-OCR: parse rejected (code=%d)", payload.Code)
	}
	return &payload, nil
}

func (r *lingeeOCRSyncResult) ocrResponse() (*OCRFileResponse, error) {
	response := &OCRFileResponse{}
	if r.Outputs.JSON != nil {
		response.Pages = lingeeOCRPages(r.Outputs.JSON.Pages)
	}
	if r.Outputs.Markdown != nil {
		markdown := *r.Outputs.Markdown
		response.Text = &markdown
		lingeeOCRMarkdownFallbackPage(response, markdown)
		return response, nil
	}
	if r.Outputs.JSON == nil {
		return nil, fmt.Errorf("Lingee-OCR: parse response carries neither markdown nor json output")
	}
	var texts []string
	for _, page := range response.Pages {
		for _, block := range page.Blocks {
			if text := strings.TrimSpace(block.Text); text != "" {
				texts = append(texts, text)
			}
		}
	}
	markdown := strings.Join(texts, "\n\n")
	response.Text = &markdown
	return response, nil
}

// lingeeOCRMarkdownFallbackPage keeps a Markdown-only response usable by
// ingestion, which reads page blocks. The result carries no layout blocks, so
// its text goes on page 1 without a region.
func lingeeOCRMarkdownFallbackPage(response *OCRFileResponse, markdown string) {
	if len(response.Pages) > 0 || strings.TrimSpace(markdown) == "" {
		return
	}
	response.Pages = []OCRPage{{
		Index:            0,
		KeepPagePosition: true,
		Blocks:           []OCRBlock{{Text: markdown, Label: "text"}},
	}}
}

func lingeeOCRPages(rawPages []lingeeOCRPage) []OCRPage {
	pages := make([]OCRPage, 0, len(rawPages))
	for i, raw := range rawPages {
		page := OCRPage{Index: i}
		if raw.PageNum != nil {
			page.Index = *raw.PageNum
		} else if raw.PageIndex != nil {
			page.Index = *raw.PageIndex
		}
		if raw.PageSize != nil {
			page.Width, page.Height = raw.PageSize.Width, raw.PageSize.Height
		}
		blocks := append([]lingeeOCRBlock(nil), raw.Blocks...)
		sort.SliceStable(blocks, func(a, b int) bool { return blocks[a].Idx < blocks[b].Idx })
		for _, block := range blocks {
			kind := block.Type
			if strings.TrimSpace(kind) == "" {
				kind = block.Label
			}
			content := block.Content
			if content == "" {
				content = block.Text
			}
			page.Blocks = append(page.Blocks, OCRBlock{
				Text:  content,
				Label: lingeeOCRBlockLabel(kind),
				BBox:  append([]float64(nil), block.BBox...),
			})
		}
		pages = append(pages, page)
	}
	return pages
}

func lingeeOCRBlockLabel(kind string) string {
	label := strings.ToLower(strings.TrimSpace(kind))
	switch label {
	case "picture":
		return "image"
	case "page-header":
		return "header"
	case "page-footer":
		return "footer"
	case "code block", "code_block":
		return "code"
	case "chemical equation", "chemical_equation", "formula":
		return "formula"
	case "chemical structure", "chemical_structure":
		return "chemical_structure"
	}
	label = strings.ReplaceAll(label, " ", "_")
	return strings.ReplaceAll(label, "-", "_")
}

func lingeeErrorBody(raw []byte) string {
	const maxErrorBodyBytes = 1024
	if len(raw) > maxErrorBodyBytes {
		return string(raw[:maxErrorBodyBytes]) + "..."
	}
	return string(raw)
}

func (m *LingeeOCRModel) ParseFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, parseFileConfig *ParseFileConfig, modelUsage *common.ModelUsage) (*ParseFileResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ParseFile", m.Name())
}

func (m *LingeeOCRModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	pm := GetProviderManager()
	if pm == nil {
		return nil, fmt.Errorf("provider manager not initialized")
	}
	provider := pm.FindProvider(m.Name())
	if provider == nil {
		return nil, fmt.Errorf("provider 'Lingee-OCR' not found")
	}
	models := make([]ListModelResponse, 0, len(provider.Models))
	for _, model := range provider.Models {
		models = append(models, ListModelResponse{
			Name:          model.Name,
			ContextLength: model.ContextLength,
			MaxOutput:     model.MaxOutput,
			ModelTypes:    append([]string(nil), model.ModelTypes...),
			Thinking:      model.Thinking,
			MaxDimension:  model.MaxDimension,
			MaxBatchSize:  model.MaxBatchSize,
			Dimensions:    append([]int(nil), model.Dimensions...),
		})
	}
	if len(models) == 0 {
		return nil, fmt.Errorf("no models found for provider 'Lingee-OCR'")
	}
	return models, nil
}

func (m *LingeeOCRModel) Balance(ctx context.Context, apiConfig *APIConfig) (map[string]interface{}, error) {
	return nil, fmt.Errorf("%s: no such method: Balance", m.Name())
}

func (m *LingeeOCRModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	return m.VerifyOCRConnection(ctx, apiConfig)
}

// VerifyOCRConnection sends the shared tiny OCR probe to the synchronous OXR
// endpoint and treats a successful response envelope as proof of connectivity.
func (m *LingeeOCRModel) VerifyOCRConnection(ctx context.Context, apiConfig *APIConfig) error {
	if err := m.baseModel.APIConfigCheck(apiConfig); err != nil {
		return err
	}
	endpoint, err := m.baseModel.EndpointURL(apiConfig, m.baseModel.URLSuffix.OCR)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, lingeeOCRVerifyTimeout)
	defer cancel()
	_, err = m.syncParse(ctx, endpoint, lingeeOCRVerificationPNG, lingeeOCRAPIKey(apiConfig))
	return err
}

var lingeeOCRVerificationPNG = []byte{
	0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
	0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
	0xDE, 0x00, 0x00, 0x00, 0x0C, 0x49, 0x44, 0x41,
	0x54, 0x78, 0xDA, 0x63, 0xF8, 0xFF, 0xFF, 0x3F,
	0x00, 0x05, 0xFE, 0x02, 0xFE, 0x33, 0x12, 0x95,
	0x14, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4E,
	0x44, 0xAE, 0x42, 0x60, 0x82,
}

func (m *LingeeOCRModel) ListTasks(ctx context.Context, apiConfig *APIConfig) ([]ListTaskStatus, error) {
	return nil, fmt.Errorf("%s: no such method: ListTasks", m.Name())
}

func (m *LingeeOCRModel) ShowTask(ctx context.Context, taskID string, apiConfig *APIConfig) (*TaskResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ShowTask", m.Name())
}

// GetBaseURL resolves the configured OXR endpoint.
func (m *LingeeOCRModel) GetBaseURL(apiConfig *APIConfig) (string, error) {
	return m.baseModel.GetBaseURL(apiConfig)
}

// ResolveImageOCREndpoint implements ImageOCREndpointResolver using only the
// configured instance/catalog URL, never a process environment or localhost
// fallback.
func (m *LingeeOCRModel) ResolveImageOCREndpoint(apiConfig *APIConfig) (string, error) {
	return m.baseModel.GetBaseURL(apiConfig)
}
