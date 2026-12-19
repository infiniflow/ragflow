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
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"google.golang.org/genai"
)

// testServiceAccountJSON returns a service account key whose token_uri
// points at tokenURL.
func testServiceAccountJSON(t *testing.T, tokenURL string) string {
	t.Helper()
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	raw, err := json.Marshal(map[string]string{
		"type":           "service_account",
		"project_id":     "test-project",
		"private_key_id": "key-id",
		"private_key":    string(keyPEM),
		"client_email":   "ragflow@test-project.iam.gserviceaccount.com",
		"client_id":      "1234567890",
		"token_uri":      tokenURL,
	})
	if err != nil {
		t.Fatalf("marshal service account: %v", err)
	}
	return string(raw)
}

func vertexAPIKey(t *testing.T, project, region, serviceAccountKey string) *string {
	t.Helper()
	raw, err := json.Marshal(map[string]string{
		"google_project_id":          project,
		"google_region":              region,
		"google_service_account_key": serviceAccountKey,
	})
	if err != nil {
		t.Fatalf("marshal api key: %v", err)
	}
	value := string(raw)
	return &value
}

func TestParseVertexAIKeyDefaultsToEULocation(t *testing.T) {
	serviceAccount := `{"type":"service_account"}`
	key, decoded, err := parseVertexAIKey(*vertexAPIKey(t, " project-1 ", "", serviceAccount))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if key.ProjectID != "project-1" {
		t.Fatalf("project = %q, want project-1", key.ProjectID)
	}
	if key.Region != VertexAIDefaultLocation {
		t.Fatalf("region = %q, want %q", key.Region, VertexAIDefaultLocation)
	}
	if string(decoded) != serviceAccount {
		t.Fatalf("service account = %q, want %q", decoded, serviceAccount)
	}
}

func TestParseVertexAIKeyAcceptsBase64ServiceAccount(t *testing.T) {
	serviceAccount := `{"type":"service_account"}`
	encoded := base64.StdEncoding.EncodeToString([]byte(serviceAccount))
	_, decoded, err := parseVertexAIKey(*vertexAPIKey(t, "project-1", "europe-west1", encoded))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if string(decoded) != serviceAccount {
		t.Fatalf("service account = %q, want %q", decoded, serviceAccount)
	}
}

func TestParseVertexAIKeyRejectsInvalidInput(t *testing.T) {
	serviceAccount := `{"type":"service_account"}`
	tests := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{name: "empty", raw: " ", wantErr: "api key is required"},
		{name: "not json", raw: "plain-key", wantErr: "must be a JSON object"},
		{name: "missing project", raw: *vertexAPIKey(t, "", "eu", serviceAccount), wantErr: "google_project_id is required"},
		{name: "missing service account", raw: *vertexAPIKey(t, "p", "eu", ""), wantErr: "google_service_account_key is required"},
		{name: "garbage service account", raw: *vertexAPIKey(t, "p", "eu", "not-a-key"), wantErr: "service account JSON key"},
		{name: "host injection", raw: *vertexAPIKey(t, "p", "evil.example.com/x", serviceAccount), wantErr: "invalid google_region"},
		{name: "uppercase dotted", raw: *vertexAPIKey(t, "p", "eu.evil", serviceAccount), wantErr: "invalid google_region"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := parseVertexAIKey(tc.raw)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestVertexAIModelRejectsNonServiceAccountCredentials(t *testing.T) {
	model := NewVertexAIModel(nil, URLSuffix{})
	externalAccount := `{"type":"external_account","audience":"a","subject_token_type":"t","token_url":"https://sts.googleapis.com/v1/token","credential_source":{"url":"http://169.254.169.254/"}}`
	apiConfig := &APIConfig{ApiKey: vertexAPIKey(t, "p", "eu", externalAccount)}
	if _, err := model.clientConfig(apiConfig); err == nil || !strings.Contains(err.Error(), "invalid service account key") {
		t.Fatalf("error = %v, want invalid service account key", err)
	}
}

func TestVertexAIClientUsesLocationEndpoint(t *testing.T) {
	model := NewVertexAIModel(nil, URLSuffix{})
	serviceAccount := testServiceAccountJSON(t, "https://oauth2.googleapis.com/token")
	tests := []struct {
		region      string
		wantBaseURL string
	}{
		{region: "", wantBaseURL: "https://aiplatform.eu.rep.googleapis.com/"},
		{region: "eu", wantBaseURL: "https://aiplatform.eu.rep.googleapis.com/"},
		{region: "us", wantBaseURL: "https://aiplatform.us.rep.googleapis.com/"},
		{region: "global", wantBaseURL: "https://aiplatform.googleapis.com/"},
		{region: "europe-west1", wantBaseURL: "https://europe-west1-aiplatform.googleapis.com/"},
	}
	for _, tc := range tests {
		t.Run(tc.region, func(t *testing.T) {
			client, err := model.newClient(t.Context(), &APIConfig{ApiKey: vertexAPIKey(t, "project-1", tc.region, serviceAccount)})
			if err != nil {
				t.Fatalf("new client: %v", err)
			}
			config := client.ClientConfig()
			if config.Backend != genai.BackendVertexAI {
				t.Fatalf("backend = %v, want Vertex AI", config.Backend)
			}
			if config.HTTPOptions.BaseURL != tc.wantBaseURL {
				t.Fatalf("base URL = %q, want %q", config.HTTPOptions.BaseURL, tc.wantBaseURL)
			}
			wantLocation := tc.region
			if wantLocation == "" {
				wantLocation = VertexAIDefaultLocation
			}
			if config.Location != wantLocation || config.Project != "project-1" {
				t.Fatalf("project/location = %q/%q, want project-1/%q", config.Project, config.Location, wantLocation)
			}
		})
	}
}

// TestVertexAIEmbedSendsOneTextPerRequest drives Embed against fake token and
// Vertex AI servers and checks the request path, the bearer token, the
// single-text requests and the order of the returned vectors.
func TestVertexAIEmbedSendsOneTextPerRequest(t *testing.T) {
	withSSRFBypass(t)

	var tokenCalls atomic.Int32
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"vertex-token","token_type":"Bearer","expires_in":3600}`)
	}))
	defer tokenServer.Close()

	var mu sync.Mutex
	var paths []string
	vertexServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer vertex-token" {
			t.Errorf("authorization = %q, want Bearer vertex-token", got)
		}
		var body struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		if len(body.Content.Parts) != 1 {
			t.Errorf("parts = %d, want 1", len(body.Content.Parts))
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		// Encode the text length so the test can check ordering.
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"embedding":{"values":[%d,0.5]}}`, len(body.Content.Parts[0].Text))
	}))
	defer vertexServer.Close()

	model := NewVertexAIModel(nil, URLSuffix{})
	baseURL := vertexServer.URL
	apiConfig := &APIConfig{
		ApiKey:  vertexAPIKey(t, "project-1", "", testServiceAccountJSON(t, tokenServer.URL+"/token")),
		BaseURL: &baseURL,
	}
	modelName := "gemini-embedding-2"
	texts := []string{"a", "bb", "ccc", "dddd", "eeeee", "ffffff", "ggggggg", "hhhhhhhh", "iiiiiiiii", "jjjjjjjjjj"}

	result, err := model.Embed(t.Context(), &modelName, EmbedRequest{Texts: texts}, apiConfig, nil, nil)
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	if len(result) != len(texts) {
		t.Fatalf("embeddings = %d, want %d", len(result), len(texts))
	}
	for i, data := range result {
		if data.Index != i || data.Embedding[0] != float64(len(texts[i])) {
			t.Fatalf("embedding %d = %+v, want index %d and first value %d", i, data, i, len(texts[i]))
		}
	}
	wantPath := "/v1beta1/projects/project-1/locations/eu/publishers/google/models/gemini-embedding-2:embedContent"
	for _, path := range paths {
		if path != wantPath {
			t.Fatalf("path = %q, want %q", path, wantPath)
		}
	}

	// A second request with the same service account reuses the token.
	if _, err := model.Embed(t.Context(), &modelName, EmbedRequest{Texts: texts[:1]}, apiConfig, nil, nil); err != nil {
		t.Fatalf("second embed: %v", err)
	}
	if got := tokenCalls.Load(); got != 1 {
		t.Fatalf("token requests = %d, want 1", got)
	}
}

func TestVertexAIEmbedReturnsFirstError(t *testing.T) {
	withSSRFBypass(t)

	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"vertex-token","token_type":"Bearer","expires_in":3600}`)
	}))
	defer tokenServer.Close()
	vertexServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":404,"message":"model not found in location","status":"NOT_FOUND"}}`)
	}))
	defer vertexServer.Close()

	model := NewVertexAIModel(nil, URLSuffix{})
	baseURL := vertexServer.URL
	apiConfig := &APIConfig{
		ApiKey:  vertexAPIKey(t, "project-1", "eu", testServiceAccountJSON(t, tokenServer.URL+"/token")),
		BaseURL: &baseURL,
	}
	modelName := "gemini-embedding-2"
	_, err := model.Embed(t.Context(), &modelName, EmbedRequest{Texts: []string{"a", "b"}}, apiConfig, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "model not found in location") {
		t.Fatalf("error = %v, want the Vertex AI error message", err)
	}
}

// TestVertexAIChatUsesSharedGeminiConversion drives ChatWithMessages against
// fake token and Vertex AI servers: the request goes to the location's
// generateContent path and the answer is parsed by the shared Gemini code.
func TestVertexAIChatUsesSharedGeminiConversion(t *testing.T) {
	withSSRFBypass(t)

	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"vertex-token","token_type":"Bearer","expires_in":3600}`)
	}))
	defer tokenServer.Close()
	var gotPath string
	vertexServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"bonjour"}]}}]}`)
	}))
	defer vertexServer.Close()

	model := NewVertexAIModel(nil, URLSuffix{})
	baseURL := vertexServer.URL
	apiConfig := &APIConfig{
		ApiKey:  vertexAPIKey(t, "project-1", "europe-west1", testServiceAccountJSON(t, tokenServer.URL+"/token")),
		BaseURL: &baseURL,
	}
	resp, err := model.ChatWithMessages(t.Context(), "gemini-2.5-flash", []Message{{Role: "user", Content: "hello"}}, apiConfig, nil, nil)
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	if resp.Answer == nil || *resp.Answer != "bonjour" {
		t.Fatalf("answer = %v, want bonjour", resp.Answer)
	}
	wantPath := "/v1beta1/projects/project-1/locations/europe-west1/publishers/google/models/gemini-2.5-flash:generateContent"
	if gotPath != wantPath {
		t.Fatalf("path = %q, want %q", gotPath, wantPath)
	}
}

func TestVertexAIListModelsReturnsCatalog(t *testing.T) {
	saved := GetProviderManager()
	defer setProviderManager(saved)
	setProviderManager(&ProviderManager{Providers: []Provider{{
		Name: vertexAIProviderName,
		Models: []*Model{
			{Name: "gemini-embedding-2", ModelTypes: []string{"embedding"}},
			{Name: "gemini-2.5-flash", ModelTypes: []string{"chat"}},
		},
	}}})

	model := NewVertexAIModel(nil, URLSuffix{})
	apiKey := `{"google_project_id":"p"}`
	listed, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &apiKey})
	if err != nil {
		t.Fatalf("list models: %v", err)
	}
	if len(listed) != 2 || listed[0].Name != "gemini-embedding-2" || listed[1].Name != "gemini-2.5-flash" {
		t.Fatalf("listed = %+v, want the two catalog models", listed)
	}
}

func TestModelFactoryCreatesVertexAIDriver(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("Google Cloud", nil, URLSuffix{})
	if err != nil {
		t.Fatalf("create driver: %v", err)
	}
	model, ok := driver.(*VertexAIModel)
	if !ok {
		t.Fatalf("driver = %T, want *VertexAIModel", driver)
	}
	if _, ok := model.NewInstance(nil).(*VertexAIModel); !ok {
		t.Fatal("NewInstance must return a *VertexAIModel")
	}
	if model.Name() != "Google Cloud" {
		t.Fatalf("name = %q, want Google Cloud", model.Name())
	}
}
