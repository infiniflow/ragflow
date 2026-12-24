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
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"ragflow/internal/common"
)

// DeepDocModel verifies connectivity to a DeepDoc inference endpoint. All
// inference methods stay unimplemented: DeepDoc parsing is routed by the
// ingestion resolver, not by the generic model-call path.
type DeepDocModel struct {
	baseModel  BaseModel
	httpClient *http.Client
}

func NewDeepDocModel(baseURL map[string]string, urlSuffix URLSuffix) *DeepDocModel {
	return &DeepDocModel{
		baseModel: BaseModel{
			BaseURL:          baseURL,
			URLSuffix:        urlSuffix,
			AllowEmptyAPIKey: true,
		},
		// DeepDoc inference endpoints are self-hosted and often private.
		// Use the scheme-safe client (allows private hosts) rather than the
		// public-IP-only SSRF client, matching DeepDoc's inference client.
		httpClient: common.GetSchemeSafeHTTPClient(),
	}
}

func (m *DeepDocModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewDeepDocModel(baseURL, m.baseModel.URLSuffix)
}

func (m *DeepDocModel) Name() string { return "DeepDoc" }

// CheckConnection and VerifyOCRConnection probe the inference endpoint's
// health route so provider verification reports a real connectivity failure
// instead of an unimplemented-method error.
func (m *DeepDocModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	return m.VerifyOCRConnection(ctx, apiConfig)
}

func (m *DeepDocModel) VerifyOCRConnection(ctx context.Context, apiConfig *APIConfig) error {
	baseURL, err := m.baseModel.GetBaseURL(apiConfig)
	if err != nil || strings.TrimSpace(baseURL) == "" {
		return fmt.Errorf("deepdoc: base_url is required for connection verification")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/health", nil)
	if err != nil {
		return fmt.Errorf("deepdoc: health check request: %w", err)
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("deepdoc: health check failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("deepdoc: health check returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// The remaining ModelDriver methods are unsupported for this verification-only
// driver; they fail loudly rather than silently falling back to another model.
func (m *DeepDocModel) unsupported(method string) error {
	return fmt.Errorf("%s: no such method: %s", m.Name(), method)
}

func (m *DeepDocModel) ChatWithMessages(context.Context, string, []Message, *APIConfig, *ChatConfig, *common.ModelUsage) (*ChatResponse, error) {
	return nil, m.unsupported("ChatWithMessages")
}
func (m *DeepDocModel) ChatStreamlyWithSender(context.Context, string, []Message, *APIConfig, *ChatConfig, *common.ModelUsage, func(*string, *string) error) error {
	return m.unsupported("ChatStreamlyWithSender")
}
func (m *DeepDocModel) Embed(context.Context, *string, EmbedRequest, *APIConfig, *EmbeddingConfig, *common.ModelUsage) ([]EmbeddingData, error) {
	return nil, m.unsupported("Embed")
}
func (m *DeepDocModel) Rerank(context.Context, *string, RerankRequest, *APIConfig, *RerankConfig, *common.ModelUsage) (*RerankResponse, error) {
	return nil, m.unsupported("Rerank")
}
func (m *DeepDocModel) TranscribeAudio(context.Context, *string, *string, *APIConfig, *ASRConfig, *common.ModelUsage) (*ASRResponse, error) {
	return nil, m.unsupported("TranscribeAudio")
}
func (m *DeepDocModel) TranscribeAudioWithSender(context.Context, *string, *string, *APIConfig, *ASRConfig, *common.ModelUsage, func(*string, *string) error) error {
	return m.unsupported("TranscribeAudioWithSender")
}
func (m *DeepDocModel) AudioSpeech(context.Context, *string, *string, *APIConfig, *TTSConfig, *common.ModelUsage) (*TTSResponse, error) {
	return nil, m.unsupported("AudioSpeech")
}
func (m *DeepDocModel) AudioSpeechWithSender(context.Context, *string, *string, *APIConfig, *TTSConfig, *common.ModelUsage, func(*string, *string) error) error {
	return m.unsupported("AudioSpeechWithSender")
}
func (m *DeepDocModel) OCRFile(context.Context, *string, []byte, *string, *APIConfig, *OCRConfig, *common.ModelUsage) (*OCRFileResponse, error) {
	return nil, m.unsupported("OCRFile")
}
func (m *DeepDocModel) ParseFile(context.Context, *string, []byte, *string, *APIConfig, *ParseFileConfig, *common.ModelUsage) (*ParseFileResponse, error) {
	return nil, m.unsupported("ParseFile")
}
func (m *DeepDocModel) ListModels(context.Context, *APIConfig) ([]ListModelResponse, error) {
	return nil, m.unsupported("ListModels")
}
func (m *DeepDocModel) Balance(context.Context, *APIConfig) (map[string]interface{}, error) {
	return nil, m.unsupported("Balance")
}
func (m *DeepDocModel) ListTasks(context.Context, *APIConfig) ([]ListTaskStatus, error) {
	return nil, m.unsupported("ListTasks")
}
func (m *DeepDocModel) ShowTask(context.Context, string, *APIConfig) (*TaskResponse, error) {
	return nil, m.unsupported("ShowTask")
}
func (m *DeepDocModel) Decide(context.Context, *string, *DecideRequest, *APIConfig, *common.ModelUsage) (*DecideResponse, error) {
	return nil, m.unsupported("Decide")
}
