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
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"

	"ragflow/internal/common"

	"go.uber.org/zap"
)

// SoMarkModel drives the SoMark document-understanding service
// (https://somark.cn / https://somark.ai). The provider exposes an
// asynchronous parse protocol: POST {base}/parse/async uploads the document
// and returns a task_id, POST {base}/parse/async_check polls the task until
// it reaches SUCCESS and carries the parsed block structure in
// data.result.outputs.json. Authentication is a form field (api_key), not an
// Authorization header, and self-hosted deployments may run without a key -
// hence AllowEmptyAPIKey. The OXR Free API never gets one. The same protocol is implemented by the DeepDoc
// parser path (internal/parser/parser/pdf_parser_somark.go); this driver
// serves the model-provider surface (connection verification and the
// /v1/file/ocr route).
type SoMarkModel struct {
	baseModel BaseModel
}

func NewSoMarkModel(baseURL map[string]string, urlSuffix URLSuffix) *SoMarkModel {
	return &SoMarkModel{
		baseModel: BaseModel{
			BaseURL:          baseURL,
			URLSuffix:        urlSuffix,
			AllowEmptyAPIKey: true,
			httpClient:       common.SoMarkHTTPClient(),
		},
	}
}

func (s *SoMarkModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewSoMarkModel(baseURL, s.baseModel.URLSuffix)
}

func (s *SoMarkModel) Name() string {
	return "somark"
}

// GetBaseURL resolves the configured region when an instance has no custom URL.
func (s *SoMarkModel) GetBaseURL(apiConfig *APIConfig) (string, error) {
	return s.baseModel.GetBaseURL(apiConfig)
}

func (s *SoMarkModel) ChatWithMessages(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, chatModelConfig *ChatConfig, modelUsage *common.ModelUsage) (*ChatResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ChatWithMessages", s.Name())
}

func (s *SoMarkModel) ChatStreamlyWithSender(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, modelConfig *ChatConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: ChatStreamlyWithSender", s.Name())
}

func (s *SoMarkModel) Embed(ctx context.Context, modelName *string, request EmbedRequest, apiConfig *APIConfig, embeddingConfig *EmbeddingConfig, modelUsage *common.ModelUsage) ([]EmbeddingData, error) {
	return nil, fmt.Errorf("%s: no such method: Embed", s.Name())
}

func (s *SoMarkModel) Rerank(ctx context.Context, modelName *string, request RerankRequest, apiConfig *APIConfig, rerankConfig *RerankConfig, modelUsage *common.ModelUsage) (*RerankResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Rerank", s.Name())
}

func (s *SoMarkModel) Decide(ctx context.Context, modelName *string, request *DecideRequest, apiConfig *APIConfig, modelUsage *common.ModelUsage) (*DecideResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Decide", s.Name())
}

func (s *SoMarkModel) TranscribeAudio(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage) (*ASRResponse, error) {
	return nil, fmt.Errorf("%s: no such method: TranscribeAudio", s.Name())
}

func (s *SoMarkModel) TranscribeAudioWithSender(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: TranscribeAudioWithSender", s.Name())
}

func (s *SoMarkModel) AudioSpeech(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage) (*TTSResponse, error) {
	return nil, fmt.Errorf("%s: no such method: AudioSpeech", s.Name())
}

func (s *SoMarkModel) AudioSpeechWithSender(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: AudioSpeechWithSender", s.Name())
}

// maxSoMarkDriverPollFailures caps consecutive transient poll failures.
const maxSoMarkDriverPollFailures = 5

// soMarkDriverPollInterval is the first delay between polls. It is a variable
// only so tests can shorten it.
var soMarkDriverPollInterval = 2 * time.Second

type soMarkPollResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Status       string         `json:"status"`
		Message      string         `json:"message"`
		Error        string         `json:"error"`
		ErrorMessage string         `json:"error_message"`
		Detail       string         `json:"detail"`
		Reason       string         `json:"reason"`
		Result       map[string]any `json:"result"`
	} `json:"data"`
}

func (r soMarkPollResponse) taskFailureMessage() string {
	for _, message := range []string{
		r.Data.ErrorMessage,
		r.Data.Error,
		r.Data.Detail,
		r.Data.Reason,
		r.Data.Message,
		r.Message,
	} {
		message = strings.TrimSpace(message)
		if message != "" && !isSoMarkQueryStatusMessage(message) {
			return message
		}
	}
	return ""
}

func isSoMarkQueryStatusMessage(message string) bool {
	switch strings.ToLower(strings.TrimSpace(message)) {
	case "查询成功", "查询成功！", "query success", "query successful":
		return true
	default:
		return false
	}
}

// soMarkFormFileName picks the multipart filename the SoMark API uses for
// content-type detection. OCRFile has no filename parameter, so the driver
// sniffs the well-known magic prefixes; anything else defaults to PDF.
func soMarkFormFileName(content []byte) string {
	if suffix := soMarkFileSuffix(content); suffix != "" && suffix != ".pdf" {
		return "image" + suffix
	}
	return "document.pdf"
}

// soMarkFileSuffix tells the type of a file from its first bytes. It knows the
// types the OXR Free API takes, and returns "" for any other. A PDF comes last:
// its header may follow other bytes, and an image may hold the same text.
func soMarkFileSuffix(content []byte) string {
	switch {
	case bytes.HasPrefix(content, []byte("\x89PNG")):
		return ".png"
	case bytes.HasPrefix(content, []byte("\xff\xd8")):
		return ".jpg"
	case bytes.HasPrefix(content, []byte("BM")):
		return ".bmp"
	case bytes.HasPrefix(content, []byte("II*\x00")), bytes.HasPrefix(content, []byte("MM\x00*")):
		return ".tif"
	case len(content) >= 12 && string(content[:4]) == "RIFF" && string(content[8:12]) == "WEBP":
		return ".webp"
	case bytes.Contains(content[:min(len(content), 1024)], []byte("%PDF-")):
		return ".pdf"
	}
	return ""
}

// The largest file the OXR Free API parses in full.
const (
	soMarkOXRMaxBytes = 10 << 20
	soMarkOXRMaxPages = 20
)

// SoMarkCheckOXR refuses a file the OXR Free API would not parse in full, before
// it is uploaded. Nothing is cut to fit.
func SoMarkCheckOXR(ctx context.Context, content []byte) error {
	const notUploaded = "the file was not uploaded; use the SoMark API for it"
	suffix := soMarkFileSuffix(content)
	if suffix == "" {
		return fmt.Errorf("the OXR Free API takes PDF, PNG, JPG, JPEG, BMP, TIF, TIFF and WebP files only: %s", notUploaded)
	}
	if len(content) > soMarkOXRMaxBytes {
		return fmt.Errorf("the OXR Free API takes files up to 10 MB and this one is %.2f MB: %s", float64(len(content))/(1<<20), notUploaded)
	}
	if suffix != ".pdf" {
		return nil
	}
	pages := soMarkPDFPages(ctx, content)
	if err := ctx.Err(); err != nil {
		return err
	}
	if pages <= 0 {
		return fmt.Errorf("the OXR Free API takes up to %d pages per file and the page count of this PDF could not be read: %s", soMarkOXRMaxPages, notUploaded)
	}
	if pages > soMarkOXRMaxPages {
		return fmt.Errorf("the OXR Free API takes up to %d pages per file and this PDF has %d: %s", soMarkOXRMaxPages, pages, notUploaded)
	}
	return nil
}

// soMarkConfig returns the config to send requests with, and whether it is the
// OXR Free API's, which holds an address and no credential.
func (s *SoMarkModel) soMarkConfig(apiConfig *APIConfig) (*APIConfig, bool, error) {
	baseURL, err := s.baseModel.GetBaseURL(apiConfig)
	if err != nil {
		return nil, false, err
	}
	oxr := common.SoMarkOXRBaseURL(baseURL)
	if oxr == "" {
		return apiConfig, false, nil
	}
	return &APIConfig{BaseURL: &oxr}, true, nil
}

func soMarkCredential(apiConfig *APIConfig) string {
	if apiConfig == nil || apiConfig.ApiKey == nil {
		return ""
	}
	return *apiConfig.ApiKey
}

// soMarkSubmit uploads the document and returns the async task id. The form
// mirrors parser.SoMarkSubmit's wire format with the parser defaults for the
// element/feature switches; the configurable variants stay on the parser
// path, which reads the knowledge-base setup. budget bounds the submission with
// its retries; zero sends it once.
func (s *SoMarkModel) soMarkSubmit(ctx context.Context, submitURL string, content []byte, apiKey string, budget time.Duration) (string, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", soMarkFormFileName(content))
	if err != nil {
		return "", fmt.Errorf("SoMark create file: %w", err)
	}
	if _, err := part.Write(content); err != nil {
		return "", fmt.Errorf("SoMark write file: %w", err)
	}
	_ = writer.WriteField("output_formats", "json")
	elementFormats, _ := json.Marshal(map[string]any{
		"image":   "url",
		"formula": "latex",
		"table":   "html",
		"cs":      "image",
	})
	features := map[string]any{
		"enable_text_cross_page":         false,
		"enable_table_cross_page":        false,
		"enable_title_level_recognition": true,
		"enable_inline_image":            true,
		"enable_table_image":             true,
		"enable_image_understanding":     true,
		"keep_header_footer":             false,
	}
	common.SoMarkSetPageRotate(features, submitURL, false)
	featureConfig, _ := json.Marshal(features)
	_ = writer.WriteField("element_formats", string(elementFormats))
	_ = writer.WriteField("feature_config", string(featureConfig))
	if key := common.SoMarkFormKey(apiKey); strings.TrimSpace(key) != "" {
		_ = writer.WriteField("api_key", key)
	}
	if err = writer.Close(); err != nil {
		return "", fmt.Errorf("SoMark finalize form: %w", err)
	}
	taskID, err := common.SoMarkSubmitTask(ctx, s.baseModel.httpClient, submitURL, writer.FormDataContentType(), body.Bytes(), budget, apiKey)
	if err != nil {
		var refusal *common.SoMarkError
		if errors.As(err, &refusal) {
			return "", err
		}
		return "", fmt.Errorf("SoMark submit: %w", err)
	}
	return taskID, nil
}

// soMarkPoll polls the async task until it reaches SUCCESS and returns the
// result payload. FAILED and ERROR fail the task; any other status keeps
// polling until the caller's deadline. A transient failure is retried against
// the same task: giving up would leave the caller to submit, and pay, again. A
// busy SoMark is not a failure, so it is asked until the deadline.
func (s *SoMarkModel) soMarkPoll(ctx context.Context, pollURL, taskID, apiKey string) (map[string]any, error) {
	pollInterval := soMarkDriverPollInterval
	const pollMultiplier = 1.5
	maxPollInterval := 15 * time.Second

	failures := 0
	lastStatus := ""
	for attempt := 1; ; attempt++ {
		payload, transient, err := s.soMarkPollOnce(ctx, pollURL, taskID, apiKey)
		if err != nil {
			if !transient || ctx.Err() != nil {
				return nil, err
			}
			var refusal *common.SoMarkError
			if errors.As(err, &refusal) && refusal.RateLimited() {
				failures = 0
			} else {
				failures++
			}
			if failures >= maxSoMarkDriverPollFailures {
				return nil, fmt.Errorf("SoMark task %s: %w (after %d consecutive failures)", taskID, err, failures)
			}
			common.Warn("somark poll: retrying",
				zap.String("task_id", taskID),
				zap.Int("failures", failures),
				zap.Error(err))
		} else {
			failures = 0
			lastStatus = payload.Data.Status
			switch strings.ToUpper(strings.TrimSpace(payload.Data.Status)) {
			case "SUCCESS":
				if payload.Data.Result == nil {
					return nil, fmt.Errorf("SoMark task %s SUCCESS without result", taskID)
				}
				return payload.Data.Result, nil
			case "FAILED", "ERROR":
				if message := payload.taskFailureMessage(); message != "" {
					return nil, fmt.Errorf("SoMark task %s failed with status=%s: %s", taskID, payload.Data.Status, message)
				}
				return nil, fmt.Errorf("SoMark task %s failed with status=%s; no task error details were returned", taskID, payload.Data.Status)
			}
			common.Debug("somark poll: in progress",
				zap.String("task_id", taskID),
				zap.Int("attempt", attempt),
				zap.String("status", payload.Data.Status),
				zap.Duration("next_poll_in", pollInterval))
		}

		select {
		case <-time.After(pollInterval):
		case <-ctx.Done():
			common.Error("somark poll: context done while waiting",
				ctx.Err(),
				zap.String("task_id", taskID),
				zap.Int("attempt", attempt),
				zap.String("last_status", lastStatus))
			return nil, ctx.Err()
		}
		pollInterval = min(time.Duration(float64(pollInterval)*pollMultiplier), maxPollInterval)
	}
}

// soMarkPollOnce asks for the task once. transient reports whether asking again
// may succeed: transport failures, HTTP 429/5xx, unreadable bodies and business
// errors (SoMark answers a business error for a task it cannot see yet).
func (s *SoMarkModel) soMarkPollOnce(ctx context.Context, pollURL, taskID, apiKey string) (payload soMarkPollResponse, transient bool, err error) {
	req, err := newSoMarkFormRequest(ctx, pollURL, apiKey, url.Values{"task_id": {taskID}})
	if err != nil {
		// Without a request the address is wrong; with one, the sign-in was not renewed.
		return payload, req != nil && !errors.Is(err, common.ErrSoMarkSignInAgain), fmt.Errorf("SoMark poll: %w", err)
	}
	resp, err := s.baseModel.httpClient.Do(req)
	if err != nil {
		return payload, true, fmt.Errorf("SoMark poll: %w", err)
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		transient = resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= http.StatusInternalServerError
		return payload, transient, fmt.Errorf("SoMark poll: %w", common.NewSoMarkError(resp.StatusCode, raw))
	}
	if readErr != nil {
		return payload, true, fmt.Errorf("SoMark read poll: %w", readErr)
	}
	if err = json.Unmarshal(raw, &payload); err != nil {
		return payload, true, fmt.Errorf("SoMark decode poll: %w", err)
	}
	if payload.Code != 0 {
		return payload, true, common.NewSoMarkError(resp.StatusCode, raw)
	}
	return payload, false, nil
}

// soMarkMarkdown flattens the parsed block structure into markdown: titles
// become ATX headings at their recognized level, tables keep their HTML,
// figures fall back to a placeholder caption, and everything else passes its
// content through. Mirrors parser.soMarkBlockToItem's text mapping.
func soMarkMarkdown(result map[string]any) string {
	outputs, _ := result["outputs"].(map[string]any)
	jsonPayload, _ := outputs["json"].(map[string]any)
	pages, _ := jsonPayload["pages"].([]any)
	var markdown strings.Builder
	for _, pageRaw := range pages {
		page, ok := pageRaw.(map[string]any)
		if !ok {
			continue
		}
		blocks, _ := page["blocks"].([]any)
		for _, blockRaw := range blocks {
			block, ok := blockRaw.(map[string]any)
			if !ok {
				continue
			}
			blockType := strings.ToLower(strings.TrimSpace(soMarkStringValue(block["type"])))
			switch blockType {
			case "cate", "cate_item", "blank":
				continue
			}
			content := strings.TrimSpace(soMarkStringValue(block["content"]))
			switch blockType {
			case "title":
				if content == "" {
					continue
				}
				level := int(soMarkNumberValue(block["title_level"]))
				if level < 1 || level > 6 {
					level = 1
				}
				markdown.WriteString(strings.Repeat("#", level) + " " + content)
			case "figure", "cs", "qrcode", "stamp":
				if content == "" {
					content = "[Image]"
				}
				markdown.WriteString(content)
			default:
				if content == "" {
					continue
				}
				markdown.WriteString(content)
			}
			markdown.WriteString("\n\n")
		}
	}
	return strings.TrimSpace(markdown.String())
}

func soMarkStringValue(value any) string {
	text, _ := value.(string)
	return text
}

func soMarkNumberValue(value any) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case int:
		return float64(v)
	default:
		return 0
	}
}

func (s *SoMarkModel) OCRFile(ctx context.Context, modelName *string, content []byte, fileURL *string, apiConfig *APIConfig, ocrConfig *OCRConfig, modelUsage *common.ModelUsage) (*OCRFileResponse, error) {
	if err := s.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	if len(content) == 0 {
		// The SoMark API has no fetch-by-URL mode; the parser path uploads
		// the file bytes directly.
		return nil, fmt.Errorf("SoMark requires file content")
	}
	apiConfig, oxr, err := s.soMarkConfig(apiConfig)
	if err != nil {
		return nil, err
	}
	if oxr {
		if err := SoMarkCheckOXR(ctx, content); err != nil {
			return nil, err
		}
	}

	apiKey := soMarkCredential(apiConfig)

	// One generous deadline bounds the whole operation (submit + poll), so
	// the poll loop below cannot spin forever.
	ctx, cancel := context.WithTimeout(ctx, longOpCallTimeout)
	defer cancel()

	submitURL, err := s.baseModel.EndpointURL(apiConfig, s.baseModel.URLSuffix.OCR)
	if err != nil {
		return nil, err
	}
	pollURL, err := s.baseModel.EndpointURL(apiConfig, s.baseModel.URLSuffix.Tasks)
	if err != nil {
		return nil, err
	}

	modelNameValue := ""
	if modelName != nil {
		modelNameValue = *modelName
	}
	common.Info("somark submit: sending task",
		zap.String("driver", s.Name()),
		zap.String("model", modelNameValue),
		zap.Int("content_bytes", len(content)))

	taskID, err := s.soMarkSubmit(ctx, submitURL, content, apiKey, common.SoMarkSubmitBudget)
	if err != nil {
		common.Error("somark submit: request failed", err, zap.String("driver", s.Name()))
		return nil, err
	}
	common.Info("somark submit: ok",
		zap.String("driver", s.Name()),
		zap.String("task_id", taskID))

	result, err := s.soMarkPoll(ctx, pollURL, taskID, apiKey)
	if err != nil {
		common.Error("somark poll: failed", err, zap.String("task_id", taskID))
		return nil, err
	}

	// A SUCCESS task with no usable blocks still proves connectivity, which
	// is what the provider connection check keys on (verifyOCRModel accepts
	// any non-error response), so an empty extraction is returned as-is
	// rather than as an error.
	text := soMarkMarkdown(result)
	common.Info("somark result: parsed",
		zap.String("task_id", taskID),
		zap.Int("text_len", len(text)))
	return &OCRFileResponse{Text: &text}, nil
}

func (s *SoMarkModel) ParseFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, parseFileConfig *ParseFileConfig, modelUsage *common.ModelUsage) (*ParseFileResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ParseFile", s.Name())
}

func (s *SoMarkModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ListModels", s.Name())
}

// soMarkUsageResponse is the answer of POST {base}/usage. The page counts of
// the usage block are consumed_*; servers before 2026-12-10 sent total_pages.
type soMarkUsageResponse struct {
	Code int `json:"code"`
	Data struct {
		RemainingPaidPages          int64  `json:"remaining_paid_pages"`
		RemainingFreePagesToday     int64  `json:"remaining_free_pages_today"`
		RemainingFreePagesThisMonth int64  `json:"remaining_free_pages_this_month"`
		DailyFreeLimit              *int64 `json:"daily_free_limit"`
		MonthlyFreeLimit            *int64 `json:"monthly_free_limit"`
		DashboardURL                string `json:"dashboard_url"`
		Usage                       *struct {
			ConsumedTotalPages *int64 `json:"consumed_total_pages"`
			TotalPages         int64  `json:"total_pages"`
			Projects           []struct {
				ProjectID     *string `json:"project_id"`
				ProjectName   *string `json:"project_name"`
				ConsumedPages *int64  `json:"consumed_pages"`
				TotalPages    int64   `json:"total_pages"`
			} `json:"projects"`
		} `json:"usage"`
	} `json:"data"`
}

// soMarkUsedPages prefers the documented count over the one older servers sent.
func soMarkUsedPages(consumed *int64, legacy int64) int64 {
	if consumed != nil {
		return *consumed
	}
	return legacy
}

// Balance asks SoMark for the remaining pages of the account and the pages each
// project has used. It consumes no pages. "balance" and "currency" match the
// other drivers; the rest is what SoMark adds to them.
func (s *SoMarkModel) Balance(ctx context.Context, apiConfig *APIConfig) (map[string]interface{}, error) {
	if err := s.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	apiConfig, oxr, err := s.soMarkConfig(apiConfig)
	if err != nil {
		return nil, err
	}
	if oxr {
		return nil, errors.New("the OXR Free API has no account, so there is no usage to show; use the SoMark API for it")
	}
	credential := strings.TrimSpace(soMarkCredential(apiConfig))
	// A self-hosted deployment parses without a key, but usage belongs to an account.
	if credential == "" {
		return nil, errors.New("SoMark usage needs an API key or a sign-in")
	}
	usageURL, err := s.baseModel.EndpointURL(apiConfig, s.baseModel.URLSuffix.Balance)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, nonStreamCallTimeout)
	defer cancel()
	usage, err := s.soMarkUsage(ctx, usageURL, credential)
	if err != nil {
		return nil, fmt.Errorf("SoMark usage: %w", err)
	}
	return usage.result(), nil
}

// soMarkUsage asks for the usage of the account that credential belongs to.
func (s *SoMarkModel) soMarkUsage(ctx context.Context, usageURL, credential string) (*soMarkUsageResponse, error) {
	req, err := newSoMarkFormRequest(ctx, usageURL, credential, url.Values{})
	if err != nil {
		return nil, err
	}
	resp, err := s.baseModel.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read answer: %w", err)
	}
	// A refusal carries text where a success carries the data object, so the code is read first.
	if refusal := common.NewSoMarkError(resp.StatusCode, raw); resp.StatusCode != http.StatusOK || refusal.Code != 0 {
		return nil, refusal
	}
	var usage soMarkUsageResponse
	if err = json.Unmarshal(raw, &usage); err != nil {
		return nil, fmt.Errorf("decode answer: %w", err)
	}
	return &usage, nil
}

// newSoMarkFormRequest is a form request that carries credential.
func newSoMarkFormRequest(ctx context.Context, address, credential string, form url.Values) (*http.Request, error) {
	if key := common.SoMarkFormKey(credential); strings.TrimSpace(key) != "" {
		form.Set("api_key", key)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req, common.SoMarkAuthorize(ctx, req, credential)
}

func (r *soMarkUsageResponse) result() map[string]interface{} {
	data := r.Data
	result := map[string]interface{}{
		"balance":                         data.RemainingPaidPages,
		"currency":                        "pages",
		"remaining_paid_pages":            data.RemainingPaidPages,
		"remaining_free_pages_today":      data.RemainingFreePagesToday,
		"remaining_free_pages_this_month": data.RemainingFreePagesThisMonth,
	}
	if data.DailyFreeLimit != nil {
		result["daily_free_limit"] = *data.DailyFreeLimit
	}
	if data.MonthlyFreeLimit != nil {
		result["monthly_free_limit"] = *data.MonthlyFreeLimit
	}
	if data.DashboardURL != "" {
		result["dashboard_url"] = data.DashboardURL
	}
	if data.Usage == nil {
		return result
	}
	projects := make([]map[string]interface{}, 0, len(data.Usage.Projects))
	for _, project := range data.Usage.Projects {
		// Pages of deleted projects come as one entry without an id or a name.
		projects = append(projects, map[string]interface{}{
			"project_id":   project.ProjectID,
			"project_name": project.ProjectName,
			"total_pages":  soMarkUsedPages(project.ConsumedPages, project.TotalPages),
		})
	}
	result["usage"] = map[string]interface{}{
		"total_pages": soMarkUsedPages(data.Usage.ConsumedTotalPages, data.Usage.TotalPages),
		"projects":    projects,
	}
	return result
}

func (s *SoMarkModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	return s.VerifyOCRConnection(ctx, apiConfig)
}

// VerifyOCRConnection checks SoMark credentials and endpoint reachability by
// submitting the same tiny probe image used by generic OCR verification. The
// async service may reject parsing a 1x1 image after accepting the request, so
// verification intentionally stops after a task is accepted instead of
// waiting for that probe task to finish.
func (s *SoMarkModel) VerifyOCRConnection(ctx context.Context, apiConfig *APIConfig) error {
	if err := s.baseModel.APIConfigCheck(apiConfig); err != nil {
		return err
	}
	apiConfig, _, err := s.soMarkConfig(apiConfig)
	if err != nil {
		return err
	}
	submitURL, err := s.baseModel.EndpointURL(apiConfig, s.baseModel.URLSuffix.OCR)
	if err != nil {
		return err
	}
	apiKey := soMarkCredential(apiConfig)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// The user is waiting for the answer: send the probe once.
	_, err = s.soMarkSubmit(ctx, submitURL, soMarkVerificationPNG, apiKey, 0)
	return err
}

var soMarkVerificationPNG = []byte{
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

func (s *SoMarkModel) ListTasks(ctx context.Context, apiConfig *APIConfig) ([]ListTaskStatus, error) {
	return nil, fmt.Errorf("%s: no such method: ListTasks", s.Name())
}

func (s *SoMarkModel) ShowTask(ctx context.Context, taskID string, apiConfig *APIConfig) (*TaskResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ShowTask", s.Name())
}

// ResolveImageOCREndpoint implements ImageOCREndpointResolver. The endpoint
// comes from the instance URL or the catalog URL map; neither is a process
// environment or localhost fallback.
func (s *SoMarkModel) ResolveImageOCREndpoint(apiConfig *APIConfig) (string, error) {
	return s.baseModel.GetBaseURL(apiConfig)
}
