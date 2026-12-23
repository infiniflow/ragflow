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
	"strings"
	"time"

	"ragflow/internal/common"

	"go.uber.org/zap"
)

// ErrPaddleOCRNoReplay marks an accepted job or a failed document result.
// Switching members would submit the document again.
var ErrPaddleOCRNoReplay = errors.New("PaddleOCR request must not be replayed")

type PaddleOCRModel struct {
	baseModel BaseModel
}

func NewPaddleOCRModel(baseURL map[string]string, urlSuffix URLSuffix) *PaddleOCRModel {
	return &PaddleOCRModel{
		baseModel: BaseModel{
			BaseURL:          baseURL,
			URLSuffix:        urlSuffix,
			AllowEmptyAPIKey: true,
			httpClient:       common.GetSSRFHTTPClient(),
		},
	}
}

func (p *PaddleOCRModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewPaddleOCRModel(baseURL, p.baseModel.URLSuffix)
}

func (p *PaddleOCRModel) Name() string {
	return "paddleocr"
}

func (p *PaddleOCRModel) ChatWithMessages(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, chatModelConfig *ChatConfig, modelUsage *common.ModelUsage) (*ChatResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ChatWithMessages", p.Name())
}

func (p *PaddleOCRModel) ChatStreamlyWithSender(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, modelConfig *ChatConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: ChatStreamlyWithSender", p.Name())
}

func (p *PaddleOCRModel) Embed(ctx context.Context, modelName *string, request EmbedRequest, apiConfig *APIConfig, embeddingConfig *EmbeddingConfig, modelUsage *common.ModelUsage) ([]EmbeddingData, error) {
	return nil, fmt.Errorf("%s: no such method: Embed", p.Name())
}

func (p *PaddleOCRModel) Rerank(ctx context.Context, modelName *string, request RerankRequest, apiConfig *APIConfig, rerankConfig *RerankConfig, modelUsage *common.ModelUsage) (*RerankResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Rerank", p.Name())
}

func (p *PaddleOCRModel) TranscribeAudio(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage) (*ASRResponse, error) {
	return nil, fmt.Errorf("%s: no such method: TranscribeAudio", p.Name())
}

func (p *PaddleOCRModel) TranscribeAudioWithSender(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: TranscribeAudioWithSender", p.Name())
}

func (p *PaddleOCRModel) AudioSpeech(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage) (*TTSResponse, error) {
	return nil, fmt.Errorf("%s: no such method: AudioSpeech", p.Name())
}

func (p *PaddleOCRModel) AudioSpeechWithSender(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: AudioSpeechWithSender", p.Name())
}

type paddleSubmitResponse struct {
	Data struct {
		JobId string `json:"jobId"`
	} `json:"data"`
}

type paddlePollResponse struct {
	Data struct {
		State         string `json:"state"`
		ResultJSONURL string `json:"resultJsonUrl"`
		ErrorMsg      string `json:"errorMsg"`
		ResultUrl     struct {
			JsonUrl string `json:"jsonUrl"`
		} `json:"resultUrl"`
	} `json:"data"`
}

// maxErrorBodyBytes caps how much of a failed HTTP response body is read and
// logged so an oversized or erroneous payload cannot consume unbounded memory
// or produce unbounded log lines / error strings.
const maxErrorBodyBytes = 64 * 1024

// readErrorBody drains at most maxErrorBodyBytes of an error response body for
// logging. It must be called before the body is otherwise consumed.
func readErrorBody(body io.Reader) string {
	data, _ := io.ReadAll(io.LimitReader(body, maxErrorBodyBytes))
	return string(data)
}

func (p *PaddleOCRModel) OCRFile(ctx context.Context, modelName *string, content []byte, fileURL *string, apiConfig *APIConfig, ocrConfig *OCRConfig, modelUsage *common.ModelUsage) (*OCRFileResponse, error) {
	if err := p.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}

	model := ""
	if modelName != nil {
		model = strings.TrimSpace(*modelName)
	}
	if model == "" {
		return nil, fmt.Errorf("PaddleOCR requires a non-empty model name")
	}

	apiConfig = paddleOCRResolvedAPIConfig(apiConfig)

	if (content == nil || len(content) == 0) && (fileURL == nil || *fileURL == "") {
		return nil, fmt.Errorf("content and fileURL cannot be both empty")
	}

	url, err := p.baseModel.EndpointURL(apiConfig, p.baseModel.URLSuffix.OCR)
	if err != nil {
		return nil, err
	}

	optionalPayload := map[string]bool{
		"useDocOrientationClassify": false,
		"useDocUnwarping":           false,
		"useChartRecognition":       false,
	}
	optBytes, _ := json.Marshal(optionalPayload)

	// One generous deadline bounds the whole OCR operation (submit + poll +
	// result download), so the poll loop below can no longer spin forever.
	ctx, cancel := context.WithTimeout(ctx, paddleOCRCallTimeout(ocrConfig))
	defer cancel()

	var req *http.Request

	if fileURL != nil && strings.HasPrefix(*fileURL, "http") {
		reqData := map[string]interface{}{
			"fileUrl":         *fileURL,
			"model":           model,
			"optionalPayload": optionalPayload,
		}
		jsonData, err := json.Marshal(reqData)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal json: %w", err)
		}
		req, err = http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(jsonData))
		if err != nil {
			return nil, fmt.Errorf("failed to create submit request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
	} else {
		body := &bytes.Buffer{}
		writer := multipart.NewWriter(body)

		_ = writer.WriteField("model", model)
		_ = writer.WriteField("optionalPayload", string(optBytes))

		part, err := writer.CreateFormFile("file", ocrUploadFilename(content))
		if err != nil {
			return nil, fmt.Errorf("failed to create form file: %w", err)
		}
		part.Write(content)
		writer.Close()

		req, err = http.NewRequestWithContext(ctx, "POST", url, body)
		if err != nil {
			return nil, fmt.Errorf("failed to create submit request: %w", err)
		}
		req.Header.Set("Content-Type", writer.FormDataContentType())
	}

	if auth := BearerAuth(apiConfig); auth != "" {
		req.Header.Set("Authorization", auth)
	}
	req.Header.Set("Client-Platform", "ragflow")

	common.Info("paddleocr submit: sending job",
		zap.String("driver", p.Name()),
		zap.String("url", url),
		zap.String("model", model),
		zap.Int("content_bytes", len(content)),
		zap.Bool("by_url", fileURL != nil && strings.HasPrefix(*fileURL, "http")))

	resp, err := p.baseModel.httpClient.Do(req)
	if err != nil {
		common.Error("paddleocr submit: request failed",
			err,
			zap.String("driver", p.Name()),
			zap.String("url", url))
		return nil, fmt.Errorf("failed to submit job: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBody := readErrorBody(resp.Body)
		common.Error("paddleocr submit: non-200",
			fmt.Errorf("status %d", resp.StatusCode),
			zap.String("driver", p.Name()),
			zap.String("url", url),
			zap.Int("status", resp.StatusCode),
			zap.String("body", errBody))
		return nil, fmt.Errorf("submit job failed: %w", &APIStatusError{Status: resp.StatusCode, Body: errBody})
	}
	respBody, _ := io.ReadAll(resp.Body)

	var submitResp paddleSubmitResponse
	if err := json.Unmarshal(respBody, &submitResp); err != nil {
		common.Error("paddleocr submit: parse failed",
			err,
			zap.String("driver", p.Name()),
			zap.String("url", url))
		return nil, fmt.Errorf("failed to parse submit response: %w", err)
	}

	jobId := submitResp.Data.JobId
	if jobId == "" {
		return nil, fmt.Errorf("failed to get jobId from response")
	}

	common.Info("paddleocr submit: ok",
		zap.String("driver", p.Name()),
		zap.String("url", url),
		zap.String("job_id", jobId))

	// Once the provider issues a job ID, losing the result does not cancel the job.
	result, err := p.awaitJob(ctx, apiConfig, url, jobId)
	if err != nil && !errors.Is(err, ErrPaddleOCRNoReplay) {
		return nil, fmt.Errorf("%w: %w", ErrPaddleOCRNoReplay, err)
	}
	return result, err
}

func (p *PaddleOCRModel) awaitJob(ctx context.Context, apiConfig *APIConfig, url, jobId string) (*OCRFileResponse, error) {
	pollUrl := fmt.Sprintf("%s/%s", url, jobId)
	var jsonlUrl string

	pollInterval := 3 * time.Second
	const pollMultiplier = 1.5
	maxPollInterval := 15 * time.Second

	attempt := 0
	for {
		attempt++
		pollReq, err := http.NewRequestWithContext(ctx, "GET", pollUrl, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to create poll request: %w", err)
		}
		if auth := BearerAuth(apiConfig); auth != "" {
			pollReq.Header.Set("Authorization", auth)
		}
		pollReq.Header.Set("Client-Platform", "ragflow")

		pollResp, err := p.baseModel.httpClient.Do(pollReq)
		if err != nil {
			common.Error("paddleocr poll: request failed",
				err,
				zap.String("job_id", jobId),
				zap.Int("attempt", attempt))
			return nil, fmt.Errorf("failed to poll job status: %w", err)
		}

		if pollResp.StatusCode != http.StatusOK {
			errBody := readErrorBody(pollResp.Body)
			pollResp.Body.Close()
			common.Error("paddleocr poll: non-200",
				fmt.Errorf("status %d", pollResp.StatusCode),
				zap.String("job_id", jobId),
				zap.Int("attempt", attempt),
				zap.Int("status", pollResp.StatusCode),
				zap.String("body", errBody))
			return nil, fmt.Errorf("poll job failed: %s", errBody)
		}
		pollBody, _ := io.ReadAll(pollResp.Body)
		pollResp.Body.Close()

		var pollData paddlePollResponse
		if err = json.Unmarshal(pollBody, &pollData); err != nil {
			common.Error("paddleocr poll: parse failed",
				err,
				zap.String("job_id", jobId),
				zap.Int("attempt", attempt))
			return nil, fmt.Errorf("failed to parse poll response: %w", err)
		}

		// end if 'done' or 'failed'
		state := pollData.Data.State
		if state == "done" {
			common.Info("paddleocr poll: done",
				zap.String("job_id", jobId),
				zap.Int("attempt", attempt),
				zap.String("state", state))
			jsonlUrl = pollData.Data.ResultUrl.JsonUrl
			if jsonlUrl == "" {
				jsonlUrl = pollData.Data.ResultJSONURL
			}
			break
		} else if state == "failed" {
			common.Error("paddleocr poll: failed",
				fmt.Errorf("job failed on server"),
				zap.String("job_id", jobId),
				zap.Int("attempt", attempt),
				zap.String("state", state),
				zap.String("error_msg", pollData.Data.ErrorMsg))
			return nil, fmt.Errorf("ocr job failed on server: %s", pollData.Data.ErrorMsg)
		}

		common.Debug("paddleocr poll: in progress",
			zap.String("job_id", jobId),
			zap.Int("attempt", attempt),
			zap.String("state", state),
			zap.Duration("next_poll_in", pollInterval))

		// Exponential backoff
		pollInterval = min(time.Duration(float64(pollInterval)*pollMultiplier), maxPollInterval)

		select {
		case <-time.After(pollInterval):
		case <-ctx.Done():
			common.Error("paddleocr poll: context done while waiting",
				ctx.Err(),
				zap.String("job_id", jobId),
				zap.Int("attempt", attempt),
				zap.String("last_state", state))
			return nil, ctx.Err()
		}
	}

	if jsonlUrl == "" {
		return nil, fmt.Errorf("job done but jsonl url is empty")
	}

	common.Info("paddleocr result: downloading",
		zap.String("job_id", jobId),
		zap.String("jsonl_url", jsonlUrl))

	resReq, err := http.NewRequestWithContext(ctx, "GET", jsonlUrl, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request for jsonl: %w", err)
	}

	resResp, err := p.baseModel.httpClient.Do(resReq)
	if err != nil {
		common.Error("paddleocr result: download request failed",
			err,
			zap.String("job_id", jobId),
			zap.String("jsonl_url", jsonlUrl))
		return nil, fmt.Errorf("failed to download jsonl result: %w", err)
	}
	defer resResp.Body.Close()

	if resResp.StatusCode != http.StatusOK {
		common.Error("paddleocr result: non-200",
			fmt.Errorf("status %d", resResp.StatusCode),
			zap.String("job_id", jobId),
			zap.String("jsonl_url", jsonlUrl),
			zap.Int("status", resResp.StatusCode))
		return nil, fmt.Errorf("failed to download jsonl, status: %d", resResp.StatusCode)
	}

	common.Info("paddleocr result: downloaded",
		zap.String("job_id", jobId),
		zap.String("jsonl_url", jsonlUrl))

	rawBody, err := io.ReadAll(resResp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read result body: %w", err)
	}

	response, err := parsePaddleOCRResultBody(rawBody)
	if err != nil {
		common.Error("paddleocr result: parse failed", err,
			zap.String("driver", p.Name()), zap.String("job_id", jobId),
			zap.Int("body_bytes", len(rawBody)))
		return nil, err
	}
	if len(response.Warnings) > 0 {
		common.Warn("paddleocr result: partial failure", zap.String("job_id", jobId), zap.Strings("warnings", response.Warnings))
	}
	extractedText := *response.Text
	common.Info("paddleocr result: parsed",
		zap.String("job_id", jobId), zap.Int("body_bytes", len(rawBody)),
		zap.Int("text_len", len(extractedText)), zap.Int("page_count", len(response.Pages)))

	// OCR text can contain sensitive document content; keep any preview out of
	// default (Info) logs and only surface it when debug logging is enabled.
	preview := extractedText
	if len(preview) > 200 {
		preview = preview[:200]
	}
	common.Debug("paddleocr result: text preview",
		zap.String("job_id", jobId),
		zap.String("text_preview", preview))

	return response, nil
}

// ocrUploadFilename preserves the content-derived format expected by the
// job API without trusting a user-supplied filename. Unknown data stays PDF.
func ocrUploadFilename(content []byte) string {
	// net/http's sniffer does not recognize TIFF, which the image parser accepts.
	if bytes.HasPrefix(content, []byte("II*\x00")) || bytes.HasPrefix(content, []byte("MM\x00*")) {
		return "document.tiff"
	}
	switch http.DetectContentType(content) {
	case "image/png":
		return "document.png"
	case "image/jpeg":
		return "document.jpg"
	case "image/gif":
		return "document.gif"
	case "image/webp":
		return "document.webp"
	case "image/bmp":
		return "document.bmp"
	case "image/tiff":
		return "document.tiff"
	default:
		return "document.pdf"
	}
}

func (p *PaddleOCRModel) ParseFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, parseFileConfig *ParseFileConfig, modelUsage *common.ModelUsage) (*ParseFileResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ParseFile", p.Name())
}

func (p *PaddleOCRModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ListModels", p.Name())
}

func (p *PaddleOCRModel) Balance(ctx context.Context, apiConfig *APIConfig) (map[string]interface{}, error) {
	return nil, fmt.Errorf("%s: no such method: Balance", p.Name())
}

func (p *PaddleOCRModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	return fmt.Errorf("%s: no such method: CheckConnection", p.Name())
}

func (p *PaddleOCRModel) ListTasks(ctx context.Context, apiConfig *APIConfig) ([]ListTaskStatus, error) {
	return nil, fmt.Errorf("%s: no such method: ListTasks", p.Name())
}

func (p *PaddleOCRModel) ShowTask(ctx context.Context, taskID string, apiConfig *APIConfig) (*TaskResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ShowTask", p.Name())
}

func (p *PaddleOCRModel) Decide(ctx context.Context, modelName *string, request *DecideRequest, apiConfig *APIConfig, modelUsage *common.ModelUsage) (*DecideResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Decide", p.Name())
}

// ResolveImageOCREndpoint implements ImageOCREndpointResolver. PaddleOCR
// keeps its compatibility credential keys; the catalog URL map is the default.
func (p *PaddleOCRModel) ResolveImageOCREndpoint(apiConfig *APIConfig) (string, error) {
	if resolved := ProviderJSONConfigValueFromAPIConfig(apiConfig,
		"paddleocr_base_url", "PADDLEOCR_BASE_URL", "paddleocr_api_url", "PADDLEOCR_API_URL"); resolved != "" {
		return resolved, nil
	}
	return p.baseModel.GetBaseURL(apiConfig)
}
