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
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"ragflow/internal/common"
	"regexp"
	"strings"
	"sync"

	"cloud.google.com/go/auth"
	"cloud.google.com/go/auth/credentials"
	"cloud.google.com/go/auth/httptransport"
	"golang.org/x/sync/errgroup"
	"google.golang.org/genai"
)

const (
	// vertexAIProviderName is the provider name in conf/models/google-cloud.json.
	vertexAIProviderName = "Google Cloud"
	// VertexAIDefaultLocation is the EU multi-region: Google commits to
	// keeping ML processing inside EU member states for requests sent there.
	VertexAIDefaultLocation = "eu"
	// vertexAIConnectionCheckModel is embedded once by CheckConnection.
	vertexAIConnectionCheckModel = "gemini-embedding-2"
	// vertexEmbedConcurrency bounds the parallel embedContent calls of one
	// Embed request. Vertex AI accepts a single text per embedContent call
	// for Gemini embedding models.
	vertexEmbedConcurrency = 8
	vertexAIScope          = "https://www.googleapis.com/auth/cloud-platform"
)

// vertexLocationPattern accepts the multi-regions ("eu", "us"), "global",
// and regional IDs such as "europe-west1". The location becomes part of the
// endpoint host name, so anything else is rejected.
var vertexLocationPattern = regexp.MustCompile(`^(global|eu|us|[a-z]+-[a-z]+[0-9]+)$`)

// VertexAIModel implements ModelDriver for the "Google Cloud" provider:
// Gemini models served by Vertex AI, authenticated with a service account
// and pinned to a location. It shares the chat request and response
// conversion of the Gemini driver (google.go) but owns its client
// configuration, embedding and model listing.
type VertexAIModel struct {
	baseModel BaseModel
}

// NewVertexAIModel creates a Vertex AI driver.
func NewVertexAIModel(baseURL map[string]string, urlSuffix URLSuffix) *VertexAIModel {
	return &VertexAIModel{
		baseModel: BaseModel{
			BaseURL:    baseURL,
			URLSuffix:  urlSuffix,
			httpClient: common.GetSSRFHTTPClient(),
		},
	}
}

func (v *VertexAIModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewVertexAIModel(baseURL, v.baseModel.URLSuffix)
}

func (v *VertexAIModel) Name() string {
	return vertexAIProviderName
}

// vertexAIKey is the JSON object stored as the provider instance API key.
type vertexAIKey struct {
	ProjectID         string `json:"google_project_id"`
	Region            string `json:"google_region"`
	ServiceAccountKey string `json:"google_service_account_key"`
}

// parseVertexAIKey decodes and validates the API key JSON. An empty region
// selects VertexAIDefaultLocation.
func parseVertexAIKey(raw string) (*vertexAIKey, []byte, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil, fmt.Errorf("vertex ai: api key is required")
	}
	var key vertexAIKey
	if err := json.Unmarshal([]byte(raw), &key); err != nil {
		return nil, nil, fmt.Errorf("vertex ai: api key must be a JSON object with google_project_id, google_region and google_service_account_key: %w", err)
	}
	key.ProjectID = strings.TrimSpace(key.ProjectID)
	if key.ProjectID == "" {
		return nil, nil, fmt.Errorf("vertex ai: google_project_id is required")
	}
	key.Region = strings.ToLower(strings.TrimSpace(key.Region))
	if key.Region == "" {
		key.Region = VertexAIDefaultLocation
	}
	if !vertexLocationPattern.MatchString(key.Region) {
		return nil, nil, fmt.Errorf("vertex ai: invalid google_region %q (expected eu, us, global or a region such as europe-west1)", key.Region)
	}
	serviceAccountJSON, err := decodeVertexServiceAccountKey(key.ServiceAccountKey)
	if err != nil {
		return nil, nil, err
	}
	return &key, serviceAccountJSON, nil
}

// decodeVertexServiceAccountKey accepts the service account key file content
// either as raw JSON or base64-encoded.
func decodeVertexServiceAccountKey(value string) ([]byte, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, fmt.Errorf("vertex ai: google_service_account_key is required")
	}
	if strings.HasPrefix(value, "{") {
		return []byte(value), nil
	}
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if decoded, err := encoding.DecodeString(value); err == nil && strings.HasPrefix(strings.TrimSpace(string(decoded)), "{") {
			return decoded, nil
		}
	}
	return nil, fmt.Errorf("vertex ai: google_service_account_key must be a service account JSON key, raw or base64-encoded")
}

// vertexCredentialsCache keeps one *auth.Credentials per service account key
// so the OAuth access token is reused across requests instead of being
// fetched again for every call.
var vertexCredentialsCache sync.Map // sha256(key JSON) -> *auth.Credentials

func (v *VertexAIModel) vertexCredentials(serviceAccountJSON []byte) (*auth.Credentials, error) {
	cacheKey := sha256.Sum256(serviceAccountJSON)
	if cached, ok := vertexCredentialsCache.Load(cacheKey); ok {
		return cached.(*auth.Credentials), nil
	}
	// Only service_account keys are accepted: other credential types
	// (external_account, impersonation) make the library call URLs taken
	// from the submitted JSON. The token exchange goes through the SSRF-safe
	// client because token_uri also comes from that JSON.
	creds, err := credentials.NewCredentialsFromJSON(credentials.ServiceAccount, serviceAccountJSON, &credentials.DetectOptions{
		Scopes: []string{vertexAIScope},
		Client: v.baseModel.httpClient,
	})
	if err != nil {
		return nil, fmt.Errorf("vertex ai: invalid service account key: %w", err)
	}
	actual, _ := vertexCredentialsCache.LoadOrStore(cacheKey, creds)
	return actual.(*auth.Credentials), nil
}

// clientConfig builds the genai configuration for Vertex AI. The SDK
// derives the endpoint from the location (aiplatform.eu.rep.googleapis.com
// for "eu"); a base URL set on the provider instance replaces it, e.g. for a
// Private Service Connect endpoint.
func (v *VertexAIModel) clientConfig(apiConfig *APIConfig) (*genai.ClientConfig, error) {
	key, serviceAccountJSON, err := parseVertexAIKey(*apiConfig.ApiKey)
	if err != nil {
		return nil, err
	}
	creds, err := v.vertexCredentials(serviceAccountJSON)
	if err != nil {
		return nil, err
	}
	httpClient, err := httptransport.NewClient(&httptransport.Options{
		Credentials:      creds,
		BaseRoundTripper: v.baseModel.httpClient.Transport,
	})
	if err != nil {
		return nil, fmt.Errorf("vertex ai: create HTTP client: %w", err)
	}
	return &genai.ClientConfig{
		Backend:     genai.BackendVertexAI,
		Project:     key.ProjectID,
		Location:    key.Region,
		Credentials: creds,
		HTTPClient:  httpClient,
		HTTPOptions: genai.HTTPOptions{BaseURL: v.baseURL(apiConfig)},
	}, nil
}

// baseURL returns the base URL set on the provider instance, or "" to let
// the SDK derive the regional endpoint from the location.
func (v *VertexAIModel) baseURL(apiConfig *APIConfig) string {
	baseURL, err := v.baseModel.GetBaseURL(apiConfig)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(baseURL)
}

func (v *VertexAIModel) newClient(ctx context.Context, apiConfig *APIConfig) (*genai.Client, error) {
	config, err := v.clientConfig(apiConfig)
	if err != nil {
		return nil, err
	}
	return genai.NewClient(ctx, config)
}

// vertexEmbedTexts embeds each text with its own call, running at most
// vertexEmbedConcurrency calls at once, and returns the vectors in input
// order.
func vertexEmbedTexts(ctx context.Context, texts []string, embedOne func(context.Context, string) ([]float32, error)) ([]EmbeddingData, error) {
	result := make([]EmbeddingData, len(texts))
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(vertexEmbedConcurrency)
	for i, text := range texts {
		group.Go(func() error {
			values, err := embedOne(groupCtx, text)
			if err != nil {
				return err
			}
			result[i] = EmbeddingData{Embedding: float32sToFloat64s(values), Index: i}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	return result, nil
}

// vertexCatalogModels returns the models declared in
// conf/models/google-cloud.json. Vertex AI has no per-project listing of the
// Gemini models a location serves, so the catalog is the model list.
func vertexCatalogModels() []ListModelResponse {
	pm := GetProviderManager()
	if pm == nil {
		return nil
	}
	provider := pm.FindProvider(vertexAIProviderName)
	if provider == nil {
		return nil
	}
	items := make([]ModelListItem, 0, len(provider.Models))
	for _, model := range provider.Models {
		items = append(items, ModelListItem{ID: model.Name, OwnedBy: vertexAIProviderName})
	}
	return ParseListModel(ModelList{Models: items})
}

func (v *VertexAIModel) ChatWithMessages(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, chatModelConfig *ChatConfig, modelUsage *common.ModelUsage) (*ChatResponse, error) {
	if err := v.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	if strings.TrimSpace(modelName) == "" {
		return nil, fmt.Errorf("model name is empty")
	}
	if len(messages) == 0 {
		return nil, fmt.Errorf("messages is empty")
	}
	client, err := v.newClient(ctx, apiConfig)
	if err != nil {
		return nil, err
	}
	return googleGenerateContent(ctx, client, modelName, messages, chatModelConfig, modelUsage)
}

func (v *VertexAIModel) ChatStreamlyWithSender(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, chatModelConfig *ChatConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	if err := v.baseModel.APIConfigCheck(apiConfig); err != nil {
		return err
	}
	if len(messages) == 0 {
		return fmt.Errorf("messages is empty")
	}
	if strings.TrimSpace(modelName) == "" {
		return fmt.Errorf("model name is empty")
	}
	if sender == nil {
		return fmt.Errorf("sender is nil")
	}
	client, err := v.newClient(ctx, apiConfig)
	if err != nil {
		return err
	}
	return googleGenerateContentStream(ctx, client, modelName, messages, chatModelConfig, modelUsage, sender)
}

// Embed embeds each text with its own embedContent call (Vertex AI accepts a
// single text per call for Gemini embedding models), running at most
// vertexEmbedConcurrency calls at once.
func (v *VertexAIModel) Embed(ctx context.Context, modelName *string, request EmbedRequest, apiConfig *APIConfig, embeddingConfig *EmbeddingConfig, modelUsage *common.ModelUsage) ([]EmbeddingData, error) {
	if err := v.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	if modelName == nil || *modelName == "" {
		return nil, fmt.Errorf("model name is required")
	}
	if len(request.Texts) == 0 {
		return nil, fmt.Errorf("texts is empty")
	}

	ctx, cancel := context.WithTimeout(ctx, nonStreamCallTimeout)
	defer cancel()

	client, err := v.newClient(ctx, apiConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create client: %w", err)
	}
	cfg := googleEmbedContentConfig(embeddingConfig)
	return vertexEmbedTexts(ctx, request.Texts, func(ctx context.Context, text string) ([]float32, error) {
		resp, err := client.Models.EmbedContent(ctx, *modelName, []*genai.Content{genai.NewContentFromText(text, genai.RoleUser)}, cfg)
		if err != nil {
			return nil, fmt.Errorf("failed to embed content: %w", err)
		}
		if len(resp.Embeddings) != 1 {
			return nil, fmt.Errorf("expected 1 embedding, got %d", len(resp.Embeddings))
		}
		return resp.Embeddings[0].Values, nil
	})
}

func (v *VertexAIModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	if err := v.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	return vertexCatalogModels(), nil
}

// CheckConnection embeds one short text, which exercises the service
// account, the project, the location and the Vertex AI API enablement.
func (v *VertexAIModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	model := vertexAIConnectionCheckModel
	_, err := v.Embed(ctx, &model, EmbedRequest{Texts: []string{"ping"}}, apiConfig, nil, nil)
	return err
}

func (v *VertexAIModel) Balance(ctx context.Context, apiConfig *APIConfig) (map[string]interface{}, error) {
	return nil, fmt.Errorf("%s: no such method: Balance", v.Name())
}

func (v *VertexAIModel) Rerank(ctx context.Context, modelName *string, request RerankRequest, apiConfig *APIConfig, rerankConfig *RerankConfig, modelUsage *common.ModelUsage) (*RerankResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Rerank", v.Name())
}

func (v *VertexAIModel) TranscribeAudio(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage) (*ASRResponse, error) {
	return nil, fmt.Errorf("%s: no such method: TranscribeAudio", v.Name())
}

func (v *VertexAIModel) TranscribeAudioWithSender(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: TranscribeAudioWithSender", v.Name())
}

func (v *VertexAIModel) AudioSpeech(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage) (*TTSResponse, error) {
	return nil, fmt.Errorf("%s: no such method: AudioSpeech", v.Name())
}

func (v *VertexAIModel) AudioSpeechWithSender(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: AudioSpeechWithSender", v.Name())
}

func (v *VertexAIModel) OCRFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, ocrConfig *OCRConfig, modelUsage *common.ModelUsage) (*OCRFileResponse, error) {
	return nil, fmt.Errorf("%s: no such method: OCRFile", v.Name())
}

func (v *VertexAIModel) ParseFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, parseFileConfig *ParseFileConfig, modelUsage *common.ModelUsage) (*ParseFileResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ParseFile", v.Name())
}

func (v *VertexAIModel) ListTasks(ctx context.Context, apiConfig *APIConfig) ([]ListTaskStatus, error) {
	return nil, fmt.Errorf("%s: no such method: ListTasks", v.Name())
}

func (v *VertexAIModel) ShowTask(ctx context.Context, taskID string, apiConfig *APIConfig) (*TaskResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ShowTask", v.Name())
}

func (v *VertexAIModel) Decide(ctx context.Context, modelName *string, request *DecideRequest, apiConfig *APIConfig, modelUsage *common.ModelUsage) (*DecideResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Decide", v.Name())
}
