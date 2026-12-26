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
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"ragflow/internal/common"
	"regexp"
	"strings"
	"sync"
	"time"

	"cloud.google.com/go/auth"
	"cloud.google.com/go/auth/credentials"
	"cloud.google.com/go/auth/httptransport"
	"golang.org/x/sync/errgroup"
	"google.golang.org/genai"
)

const (
	// vertexAIProviderName is the provider name in conf/models/google-cloud.json.
	vertexAIProviderName = "Google Cloud"
	// VertexAIDefaultLocation is the global endpoint, which serves most
	// Gemini models, including those not yet released in regional locations.
	// Deployments that need data residency pick a multi-region ("eu", "us")
	// or a region instead.
	VertexAIDefaultLocation = "global"
	// vertexListTimeout bounds ListModels and CheckConnection: one listing
	// call plus one countTokens probe per candidate model.
	vertexListTimeout = 90 * time.Second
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

// vertexCredentialsCache keeps the parsed credentials of recently used
// service account keys so the OAuth access token is reused across requests
// instead of being fetched for every call. Entries expire after
// vertexCredentialsTTL and the cache holds at most vertexCredentialsCacheSize
// keys, so a rotated or deleted key does not stay in memory for the life of
// the process. Entries are keyed by the SHA-256 of the whole key file: only a
// caller holding the same key can reach an entry.
var vertexCredentialsCache = struct {
	sync.Mutex
	entries map[[sha256.Size]byte]vertexCredentialsEntry
}{entries: map[[sha256.Size]byte]vertexCredentialsEntry{}}

type vertexCredentialsEntry struct {
	creds   *auth.Credentials
	expires time.Time
}

const (
	vertexCredentialsTTL       = 30 * time.Minute
	vertexCredentialsCacheSize = 128
)

// vertexGoogleTokenURI is the only token endpoint a service account key may
// name: the signed JWT assertion is sent to it.
const vertexGoogleTokenURI = "https://oauth2.googleapis.com/token"

// vertexTrustedTokenURI reports whether a token_uri may receive the service
// account's JWT assertion. Tests replace it to reach local fake servers.
var vertexTrustedTokenURI = func(uri string) bool { return uri == vertexGoogleTokenURI }

// vertexTrustedEndpoint reports whether a URL may receive the service
// account's OAuth bearer token: HTTPS on a googleapis.com host. Tests replace
// it to reach local fake servers.
var vertexTrustedEndpoint = func(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	return u.Scheme == "https" && (host == "googleapis.com" || strings.HasSuffix(host, ".googleapis.com"))
}

// vertexCheckRedirect refuses redirects that leave Google's API hosts: the
// transport adds the bearer token to every request, redirected ones included.
func vertexCheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("vertex ai: stopped after 10 redirects")
	}
	if !vertexTrustedEndpoint(req.URL) {
		return fmt.Errorf("vertex ai: refusing redirect to %s://%s", req.URL.Scheme, req.URL.Host)
	}
	return nil
}

func (v *VertexAIModel) vertexCredentials(serviceAccountJSON []byte) (*auth.Credentials, error) {
	cacheKey := sha256.Sum256(serviceAccountJSON)
	now := time.Now()
	vertexCredentialsCache.Lock()
	if entry, ok := vertexCredentialsCache.entries[cacheKey]; ok {
		if now.Before(entry.expires) {
			vertexCredentialsCache.Unlock()
			return entry.creds, nil
		}
		delete(vertexCredentialsCache.entries, cacheKey)
	}
	vertexCredentialsCache.Unlock()

	var meta struct {
		Type     string `json:"type"`
		TokenURI string `json:"token_uri"`
	}
	if err := json.Unmarshal(serviceAccountJSON, &meta); err != nil {
		return nil, fmt.Errorf("vertex ai: invalid service account key: not a JSON object")
	}
	if meta.Type != "service_account" {
		return nil, fmt.Errorf("vertex ai: invalid service account key: type must be service_account")
	}
	if meta.TokenURI != "" && !vertexTrustedTokenURI(meta.TokenURI) {
		return nil, fmt.Errorf("vertex ai: invalid service account key: token_uri must be %s", vertexGoogleTokenURI)
	}
	// Only service_account keys are accepted: other credential types
	// (external_account, impersonation) make the library call URLs taken
	// from the submitted JSON. The token exchange also goes through the
	// SSRF-safe client.
	creds, err := credentials.NewCredentialsFromJSON(credentials.ServiceAccount, serviceAccountJSON, &credentials.DetectOptions{
		Scopes: []string{vertexAIScope},
		Client: v.baseModel.httpClient,
	})
	if err != nil {
		return nil, fmt.Errorf("vertex ai: invalid service account key: %w", err)
	}

	vertexCredentialsCache.Lock()
	defer vertexCredentialsCache.Unlock()
	if entry, ok := vertexCredentialsCache.entries[cacheKey]; ok && now.Before(entry.expires) {
		return entry.creds, nil
	}
	if len(vertexCredentialsCache.entries) >= vertexCredentialsCacheSize {
		evictVertexCredentials(now)
	}
	expires := now.Add(vertexCredentialsTTL)
	vertexCredentialsCache.entries[cacheKey] = vertexCredentialsEntry{creds: creds, expires: expires}
	time.AfterFunc(vertexCredentialsTTL, func() {
		vertexCredentialsCache.Lock()
		defer vertexCredentialsCache.Unlock()
		// The key may have been cached again since: leave a newer entry.
		if entry, ok := vertexCredentialsCache.entries[cacheKey]; ok && entry.expires.Equal(expires) {
			delete(vertexCredentialsCache.entries, cacheKey)
		}
	})
	return creds, nil
}

// evictVertexCredentials drops expired entries and, if the cache is still
// full, the entry closest to expiry. The caller holds the cache lock.
func evictVertexCredentials(now time.Time) {
	var oldestKey [sha256.Size]byte
	var oldest time.Time
	for key, entry := range vertexCredentialsCache.entries {
		if !now.Before(entry.expires) {
			delete(vertexCredentialsCache.entries, key)
			continue
		}
		if oldest.IsZero() || entry.expires.Before(oldest) {
			oldest, oldestKey = entry.expires, key
		}
	}
	if len(vertexCredentialsCache.entries) >= vertexCredentialsCacheSize {
		delete(vertexCredentialsCache.entries, oldestKey)
	}
}

// clientConfig builds the genai configuration for Vertex AI. The SDK
// derives the endpoint from the location (aiplatform.googleapis.com for
// "global", aiplatform.eu.rep.googleapis.com for "eu"); a base URL set on the
// provider instance replaces it, e.g. for a Private Service Connect endpoint.
func (v *VertexAIModel) clientConfig(apiConfig *APIConfig) (*genai.ClientConfig, error) {
	key, serviceAccountJSON, err := parseVertexAIKey(*apiConfig.ApiKey)
	if err != nil {
		return nil, err
	}
	baseURL, err := v.baseURL(apiConfig)
	if err != nil {
		return nil, err
	}
	cachedCreds, err := v.vertexCredentials(serviceAccountJSON)
	if err != nil {
		return nil, err
	}
	// httptransport.NewClient writes to the credentials it is given, so each
	// request gets its own copy. The copies share one token provider, which
	// keeps the access token cached across requests.
	requestCreds := *cachedCreds
	creds := &requestCreds
	httpClient, err := httptransport.NewClient(&httptransport.Options{
		Credentials:      creds,
		BaseRoundTripper: v.baseModel.httpClient.Transport,
	})
	if err != nil {
		return nil, fmt.Errorf("vertex ai: create HTTP client: %w", err)
	}
	httpClient.CheckRedirect = vertexCheckRedirect
	return &genai.ClientConfig{
		Backend:     genai.BackendVertexAI,
		Project:     key.ProjectID,
		Location:    key.Region,
		Credentials: creds,
		HTTPClient:  httpClient,
		HTTPOptions: genai.HTTPOptions{BaseURL: baseURL},
	}, nil
}

// baseURL returns the base URL set on the provider instance, or "" to let
// the SDK derive the regional endpoint from the location.
func (v *VertexAIModel) baseURL(apiConfig *APIConfig) (string, error) {
	baseURL, err := v.baseModel.GetBaseURL(apiConfig)
	if err != nil {
		return "", nil
	}
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return "", nil
	}
	// Every request carries the service account's OAuth token, so a base
	// URL override must stay on Google's API hosts (regional or Private
	// Service Connect endpoints under googleapis.com).
	parsed, err := url.Parse(baseURL)
	if err != nil || !vertexTrustedEndpoint(parsed) {
		return "", fmt.Errorf("vertex ai: base URL must be an https://*.googleapis.com endpoint")
	}
	return baseURL, nil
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

// vertexListModels returns the models RAGFlow can serve that are available
// in the client's location. Vertex AI has no per-location model listing, so
// it lists the Google publisher models (a location-independent catalog) with
// listClient and then probes each candidate with a free countTokens call in
// the configured location: a model the location does not serve answers 404
// and is left out. Types and limits come from conf/models/google-cloud.json
// when the model is listed there, otherwise from the model name.
func vertexListModels(ctx context.Context, listClient, client *genai.Client) ([]ListModelResponse, error) {
	var published []ModelListItem
	pageToken := ""
	for {
		page, err := listClient.Models.List(ctx, &genai.ListModelsConfig{QueryBase: genai.Ptr(true), PageToken: pageToken})
		if err != nil {
			return nil, fmt.Errorf("vertex ai: list models: %w", err)
		}
		for _, model := range page.Items {
			if name := vertexModelID(model.Name); vertexServesModel(name) {
				published = append(published, ModelListItem{ID: name, OwnedBy: vertexAIProviderName})
			}
		}
		if page.NextPageToken == "" {
			break
		}
		pageToken = page.NextPageToken
	}

	candidates := vertexDriverModels(finalizeGoogleModelList(ParseListModel(ModelList{Models: published})))
	available := make([]bool, len(candidates))
	// probeErrs holds the failures that say nothing about the model itself.
	probeErrs := make([]error, len(candidates))
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(vertexEmbedConcurrency)
	for i, candidate := range candidates {
		group.Go(func() error {
			ok, probeErr, err := vertexModelAvailable(groupCtx, client, candidate.Name)
			available[i], probeErrs[i] = ok, probeErr
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}

	// A model whose probe failed temporarily stays listed next to models that
	// were confirmed. With none confirmed, the location itself is not answering
	// and the failure is reported instead.
	listed := make([]ListModelResponse, 0, len(candidates))
	confirmed := false
	var probeErr error
	for i, candidate := range candidates {
		if available[i] {
			confirmed = true
		} else if probeErrs[i] != nil {
			probeErr = probeErrs[i]
		} else {
			continue
		}
		listed = append(listed, candidate)
	}
	if !confirmed && probeErr != nil {
		return nil, probeErr
	}
	return listed, nil
}

// vertexDriverTypes are the model types this driver implements: chat and
// vision through generateContent, embedding through embedContent.
var vertexDriverTypes = map[string]bool{"chat": true, "vision": true, "image2text": true, "vlm": true, "embedding": true}

// vertexDriverModels keeps only the types the driver can call. A gemini-*
// model whose types are all unsupported (ASR, TTS, image generation) is
// dropped, because every call to it would fail.
func vertexDriverModels(list []ListModelResponse) []ListModelResponse {
	kept := make([]ListModelResponse, 0, len(list))
	for _, item := range list {
		types := make([]string, 0, len(item.ModelTypes))
		for _, t := range item.ModelTypes {
			if vertexDriverTypes[strings.ToLower(t)] {
				types = append(types, t)
			}
		}
		if len(types) == 0 {
			continue
		}
		item.ModelTypes = types
		kept = append(kept, item)
	}
	return kept
}

// vertexModelAvailable reports whether the client's location serves the
// model. 404 NOT_FOUND and FAILED_PRECONDITION (a retired model, or one not
// enabled for the project or location) mean it cannot be used here.
// Authentication and permission failures are returned, because they mean the
// credentials, project or API enablement are wrong rather than the model.
// Rate limiting and server errors say nothing about the model and are returned
// as probeErr. Other answers (a model that does not support countTokens) mean
// the model exists.
func vertexModelAvailable(ctx context.Context, client *genai.Client, name string) (available bool, probeErr, err error) {
	_, err = client.Models.CountTokens(ctx, name, []*genai.Content{genai.NewContentFromText("ping", genai.RoleUser)}, nil)
	if err == nil {
		return true, nil, nil
	}
	err = fmt.Errorf("vertex ai: check model %s: %w", name, err)
	var apiErr genai.APIError
	if !errors.As(err, &apiErr) {
		return false, nil, err
	}
	switch {
	case apiErr.Status == "FAILED_PRECONDITION", apiErr.Code == http.StatusNotFound:
		return false, nil, nil
	case apiErr.Code == http.StatusUnauthorized, apiErr.Code == http.StatusForbidden:
		return false, nil, err
	case apiErr.Code == http.StatusTooManyRequests, apiErr.Code >= http.StatusInternalServerError:
		return false, err, nil
	default:
		return true, nil, nil
	}
}

// vertexModelID turns "publishers/google/models/gemini-2.5-flash" into the
// model ID used in requests ("gemini-2.5-flash").
func vertexModelID(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return name
}

// vertexServesModel keeps the model families the driver can call:
// generateContent (gemini-*) and embedContent (gemini-embedding-*,
// text-embedding-*, text-multilingual-embedding-*). Imagen, Veo, Chirp and
// other Model Garden entries are skipped, and so are the Gemini image
// generation and Live API variants, which the name-based type inference would
// otherwise list as chat models.
func vertexServesModel(name string) bool {
	for _, part := range strings.Split(name, "-") {
		if part == "image" || part == "live" {
			return false
		}
	}
	for _, prefix := range []string{"gemini-", "text-embedding-", "text-multilingual-embedding-"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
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

// ListModels returns the Gemini and embedding models available in the
// instance's location, queried live with the instance's credentials.
func (v *VertexAIModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	if err := v.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, vertexListTimeout)
	defer cancel()
	config, err := v.clientConfig(apiConfig)
	if err != nil {
		return nil, err
	}
	listClient, client, err := vertexListClients(ctx, config)
	if err != nil {
		return nil, err
	}
	return vertexListModels(ctx, listClient, client)
}

// vertexListClients returns the client that reads the publisher model catalog
// and the client of the configured location. The catalog is
// location-independent; it is read from the global endpoint, which serves it
// for every project. genai.NewClient writes the location's endpoint into the
// config it is given, so the config is copied before either client is created.
func vertexListClients(ctx context.Context, config *genai.ClientConfig) (listClient, client *genai.Client, err error) {
	listConfig := *config
	listConfig.Location = "global"
	if listClient, err = genai.NewClient(ctx, &listConfig); err != nil {
		return nil, nil, err
	}
	if client, err = genai.NewClient(ctx, config); err != nil {
		return nil, nil, err
	}
	return listClient, client, nil
}

// CheckConnection lists the models available in the instance's location,
// which checks the service account, the project, the Vertex AI API
// enablement and the location without generating anything. It fails when
// the location serves no model RAGFlow can use.
func (v *VertexAIModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	listed, err := v.ListModels(ctx, apiConfig)
	if err != nil {
		return err
	}
	if len(listed) == 0 {
		return fmt.Errorf("vertex ai: no Gemini or embedding model is available in this location")
	}
	return nil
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
