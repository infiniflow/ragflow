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
	"image"
	"image/draw"
	"image/png"
	"net/http"
	"time"

	"ragflow/internal/common"

	"go.uber.org/zap"
)

// Verification runs synchronously in a request handler against a user-supplied
// URL, so the probe gets a much smaller budget than a document parse.
const (
	paddleOCRVerifyTimeout          = 60 * time.Second
	paddleOCRVerifyMaxResponseBytes = 4 << 20
)

type PaddleOCRLocalModel struct {
	baseModel BaseModel
}

func NewPaddleOCRLocalModel(baseURL map[string]string, urlSuffix URLSuffix) *PaddleOCRLocalModel {
	return &PaddleOCRLocalModel{
		baseModel: BaseModel{
			BaseURL:    baseURL,
			URLSuffix:  urlSuffix,
			httpClient: common.GetSchemeSafeHTTPClient(),
		},
	}
}

func (p *PaddleOCRLocalModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewPaddleOCRLocalModel(baseURL, p.baseModel.URLSuffix)
}

func (p *PaddleOCRLocalModel) Name() string {
	return "paddleocr.local"
}

func (p *PaddleOCRLocalModel) ChatWithMessages(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, chatModelConfig *ChatConfig, modelUsage *common.ModelUsage) (*ChatResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ChatWithMessages", p.Name())
}

func (p *PaddleOCRLocalModel) ChatStreamlyWithSender(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, modelConfig *ChatConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: ChatStreamlyWithSender", p.Name())
}

func (p *PaddleOCRLocalModel) Embed(ctx context.Context, modelName *string, request EmbedRequest, apiConfig *APIConfig, embeddingConfig *EmbeddingConfig, modelUsage *common.ModelUsage) ([]EmbeddingData, error) {
	return nil, fmt.Errorf("%s: no such method: Embed", p.Name())
}

func (p *PaddleOCRLocalModel) Rerank(ctx context.Context, modelName *string, request RerankRequest, apiConfig *APIConfig, rerankConfig *RerankConfig, modelUsage *common.ModelUsage) (*RerankResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Rerank", p.Name())
}

func (p *PaddleOCRLocalModel) TranscribeAudio(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage) (*ASRResponse, error) {
	return nil, fmt.Errorf("%s: no such method: TranscribeAudio", p.Name())
}

func (p *PaddleOCRLocalModel) TranscribeAudioWithSender(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: TranscribeAudioWithSender", p.Name())
}

func (p *PaddleOCRLocalModel) AudioSpeech(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage) (*TTSResponse, error) {
	return nil, fmt.Errorf("%s: no such method: AudioSpeech", p.Name())
}

func (p *PaddleOCRLocalModel) AudioSpeechWithSender(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: AudioSpeechWithSender", p.Name())
}

func (p *PaddleOCRLocalModel) OCRFile(ctx context.Context, modelName *string, content []byte, fileURL *string, apiConfig *APIConfig, ocrConfig *OCRConfig, modelUsage *common.ModelUsage) (*OCRFileResponse, error) {
	if len(content) == 0 {
		return nil, fmt.Errorf("local PaddleOCR requires file content, but content is empty")
	}

	ctx, cancel := context.WithTimeout(ctx, paddleOCRCallTimeout(ocrConfig))
	defer cancel()

	req, err := p.newOCRRequest(ctx, content, fileURL, apiConfig)
	if err != nil {
		return nil, err
	}
	url := req.URL.String()

	model := ""
	if modelName != nil {
		model = *modelName
	}
	common.Info("paddleocr local submit: sending",
		zap.String("driver", p.Name()),
		zap.String("url", url),
		zap.String("model", model),
		zap.Int("content_bytes", len(content)))

	// The service answers only when OCR is done, so a configured timeout must
	// not be cut short by the shared client's response-header timeout.
	client := p.baseModel.httpClient
	if ocrConfig != nil && ocrConfig.Timeout > 0 {
		client = common.GetSchemeSafeLongCallHTTPClient()
	}
	respBody, err := submitPaddleOCR(client, req)
	if err != nil {
		common.Error("paddleocr local submit: request failed",
			err,
			zap.String("driver", p.Name()),
			zap.String("url", url))
		return nil, fmt.Errorf("failed to send request to local PaddleOCR: %w", err)
	}

	response, err := parsePaddleOCRResultBody(respBody)
	if err != nil {
		common.Error("paddleocr local result: parse failed", err,
			zap.String("driver", p.Name()), zap.String("url", url),
			zap.Int("body_bytes", len(respBody)))
		return nil, fmt.Errorf("local PaddleOCR result: %w", err)
	}
	if len(response.Warnings) > 0 {
		common.Warn("paddleocr local result: partial failure", zap.String("driver", p.Name()), zap.Strings("warnings", response.Warnings))
	}
	common.Info("paddleocr local submit: ok", zap.String("driver", p.Name()), zap.String("url", url), zap.Int("status", http.StatusOK))
	return response, nil
}

// newOCRRequest builds the request that posts content to the configured
// layout-parsing endpoint.
func (p *PaddleOCRLocalModel) newOCRRequest(ctx context.Context, content []byte, fileURL *string, apiConfig *APIConfig) (*http.Request, error) {
	apiConfig = paddleOCRResolvedAPIConfig(apiConfig)

	url, err := p.baseModel.EndpointURL(apiConfig, p.baseModel.URLSuffix.OCR)
	if err != nil {
		return nil, err
	}

	jsonData, err := json.Marshal(map[string]interface{}{
		"file":                      base64.StdEncoding.EncodeToString(content),
		"fileType":                  paddleOCRDetectFileType(content, fileURL),
		"useDocOrientationClassify": false,
		"useDocUnwarping":           false,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal local PaddleOCR request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	if auth := BearerAuth(apiConfig); auth != "" {
		req.Header.Set("Authorization", auth)
	}
	return req, nil
}

// VerifyOCRConnection sends a blank probe image to the configured OCR
// endpoint, so the base URL, route and access token are all exercised. A
// healthy service answers a blank image with a successful, text-free result,
// which OCRFile rightly rejects for real documents; verification accepts it as
// long as the response is a well-formed, error-free PaddleX result.
func (p *PaddleOCRLocalModel) VerifyOCRConnection(ctx context.Context, apiConfig *APIConfig) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, paddleOCRVerifyTimeout)
	defer cancel()

	req, err := p.newOCRRequest(ctx, paddleOCRProbePNG(), nil, apiConfig)
	if err != nil {
		return err
	}
	url := req.URL.String()

	common.Info("paddleocr local verify: sending", zap.String("driver", p.Name()), zap.String("url", url))
	respBody, err := submitPaddleOCRWithLimit(p.baseModel.httpClient, req, paddleOCRVerifyMaxResponseBytes)
	if err != nil {
		common.Error("paddleocr local verify: request failed", err,
			zap.String("driver", p.Name()), zap.String("url", url))
		return fmt.Errorf("failed to send request to local PaddleOCR: %w", err)
	}
	if err := verifyPaddleOCRProbeBody(respBody); err != nil {
		common.Error("paddleocr local verify: unexpected response", err,
			zap.String("driver", p.Name()), zap.String("url", url),
			zap.Int("body_bytes", len(respBody)))
		return fmt.Errorf("local PaddleOCR result: %w", err)
	}
	common.Info("paddleocr local verify: ok", zap.String("driver", p.Name()), zap.String("url", url), zap.Int("status", http.StatusOK))
	return nil
}

// paddleOCRProbePNG returns a small blank white PNG for connection checks.
// It is larger than 1x1 so detection models that resize their input have
// room to work with.
func paddleOCRProbePNG() []byte {
	img := image.NewGray(image.Rect(0, 0, 32, 32))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	var buf bytes.Buffer
	// Encoding an in-memory image into a bytes.Buffer cannot fail.
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func (p *PaddleOCRLocalModel) ParseFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, parseFileConfig *ParseFileConfig, modelUsage *common.ModelUsage) (*ParseFileResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ParseFile", p.Name())
}

func (p *PaddleOCRLocalModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	provider := GetProviderManager().FindProvider(p.Name())
	if provider == nil {
		return nil, fmt.Errorf("provider '%s' not found", p.Name())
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
		return nil, fmt.Errorf("no models found for provider '%s'", p.Name())
	}

	return modelList, nil
}

func (p *PaddleOCRLocalModel) Balance(ctx context.Context, apiConfig *APIConfig) (map[string]interface{}, error) {
	return nil, fmt.Errorf("%s: no such method: Balance", p.Name())
}

func (p *PaddleOCRLocalModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	return p.VerifyOCRConnection(ctx, apiConfig)
}

func (p *PaddleOCRLocalModel) ListTasks(ctx context.Context, apiConfig *APIConfig) ([]ListTaskStatus, error) {
	return nil, fmt.Errorf("%s: no such method: ListTasks", p.Name())
}

func (p *PaddleOCRLocalModel) ShowTask(ctx context.Context, taskID string, apiConfig *APIConfig) (*TaskResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ShowTask", p.Name())
}

func (p *PaddleOCRLocalModel) Decide(ctx context.Context, modelName *string, request *DecideRequest, apiConfig *APIConfig, modelUsage *common.ModelUsage) (*DecideResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Decide", p.Name())
}

// ResolveImageOCREndpoint implements ImageOCREndpointResolver. PaddleOCR
// keeps its compatibility credential keys; the catalog URL map is the default.
func (p *PaddleOCRLocalModel) ResolveImageOCREndpoint(apiConfig *APIConfig) (string, error) {
	if resolved := ProviderJSONConfigValueFromAPIConfig(apiConfig,
		"paddleocr_base_url", "PADDLEOCR_BASE_URL", "paddleocr_api_url", "PADDLEOCR_API_URL"); resolved != "" {
		return resolved, nil
	}
	return p.baseModel.GetBaseURL(apiConfig)
}
