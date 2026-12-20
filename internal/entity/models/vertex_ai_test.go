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
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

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

// withVertexTestServers lets the driver reach local httptest servers: it
// bypasses the SSRF guard and trusts http://127.0.0.1 as a Google endpoint.
func withVertexTestServers(t *testing.T) {
	t.Helper()
	withSSRFBypass(t)
	savedEndpoint, savedTokenURI := vertexTrustedEndpoint, vertexTrustedTokenURI
	vertexTrustedEndpoint = func(u *url.URL) bool { return u.Hostname() == "127.0.0.1" || savedEndpoint(u) }
	vertexTrustedTokenURI = func(uri string) bool {
		return strings.HasPrefix(uri, "http://127.0.0.1:") || savedTokenURI(uri)
	}
	t.Cleanup(func() { vertexTrustedEndpoint, vertexTrustedTokenURI = savedEndpoint, savedTokenURI })
}

func TestVertexAIRejectsUntrustedEndpoints(t *testing.T) {
	model := NewVertexAIModel(nil, URLSuffix{})
	attacker := "https://attacker.example.com"
	if _, err := model.clientConfig(&APIConfig{
		ApiKey:  vertexAPIKey(t, "p", "global", testServiceAccountJSON(t, "https://oauth2.googleapis.com/token")),
		BaseURL: &attacker,
	}); err == nil || !strings.Contains(err.Error(), "base URL must be") {
		t.Fatalf("base URL error = %v, want rejection of a non-googleapis host", err)
	}
	for _, tokenURI := range []string{attacker + "/token", "https://storage.googleapis.com/token"} {
		if _, err := model.clientConfig(&APIConfig{
			ApiKey: vertexAPIKey(t, "p", "global", testServiceAccountJSON(t, tokenURI)),
		}); err == nil || !strings.Contains(err.Error(), "token_uri must be") {
			t.Fatalf("token_uri %s: error = %v, want rejection", tokenURI, err)
		}
	}
	psc := "https://europe-west4-aiplatform.googleapis.com"
	if _, err := model.clientConfig(&APIConfig{
		ApiKey:  vertexAPIKey(t, "p", "europe-west4", testServiceAccountJSON(t, "https://oauth2.googleapis.com/token")),
		BaseURL: &psc,
	}); err != nil {
		t.Fatalf("googleapis base URL rejected: %v", err)
	}
}

func TestVertexCredentialsCacheIsBounded(t *testing.T) {
	model := NewVertexAIModel(nil, URLSuffix{})
	var base map[string]string
	if err := json.Unmarshal([]byte(testServiceAccountJSON(t, "https://oauth2.googleapis.com/token")), &base); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for i := 0; i < vertexCredentialsCacheSize+5; i++ {
		// Distinct key files (different client_id) give distinct cache keys.
		base["client_id"] = fmt.Sprintf("client-%d", i)
		decoded, err := json.Marshal(base)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if _, err := model.vertexCredentials(decoded); err != nil {
			t.Fatalf("credentials %d: %v", i, err)
		}
	}
	vertexCredentialsCache.Lock()
	size := len(vertexCredentialsCache.entries)
	vertexCredentialsCache.Unlock()
	if size > vertexCredentialsCacheSize {
		t.Fatalf("cache size = %d, want at most %d", size, vertexCredentialsCacheSize)
	}
}

// An unused key leaves the cache when its retention period ends, without a
// further request for it or a full cache.
func TestVertexCredentialsCacheDropsUnusedKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		serviceAccount := []byte(testServiceAccountJSON(t, vertexGoogleTokenURI))
		cacheKey := sha256.Sum256(serviceAccount)
		cached := func() bool {
			vertexCredentialsCache.Lock()
			defer vertexCredentialsCache.Unlock()
			_, ok := vertexCredentialsCache.entries[cacheKey]
			return ok
		}
		if _, err := NewVertexAIModel(nil, URLSuffix{}).vertexCredentials(serviceAccount); err != nil {
			t.Fatalf("credentials: %v", err)
		}
		time.Sleep(vertexCredentialsTTL - time.Second)
		synctest.Wait()
		if !cached() {
			t.Fatal("key dropped before its retention period ended")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if cached() {
			t.Fatal("key still cached after its retention period")
		}
	})
}

// Requests with the same key run concurrently without sharing mutable
// credentials (checked by the race detector) and still fetch one token.
func TestVertexAIConcurrentRequestsShareToken(t *testing.T) {
	withVertexTestServers(t)
	var tokenCalls atomic.Int32
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"vertex-token","token_type":"Bearer","expires_in":3600}`)
	}))
	defer tokenServer.Close()
	vertexServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"embedding":{"values":[1]}}`)
	}))
	defer vertexServer.Close()

	model := NewVertexAIModel(nil, URLSuffix{})
	baseURL := vertexServer.URL
	apiConfig := &APIConfig{
		ApiKey:  vertexAPIKey(t, "project-1", "eu", testServiceAccountJSON(t, tokenServer.URL+"/token")),
		BaseURL: &baseURL,
	}
	modelName := "gemini-embedding-2"
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			if _, err := model.Embed(t.Context(), &modelName, EmbedRequest{Texts: []string{"a"}}, apiConfig, nil, nil); err != nil {
				t.Errorf("embed: %v", err)
			}
		})
	}
	group.Wait()
	if got := tokenCalls.Load(); got != 1 {
		t.Fatalf("token requests = %d, want 1", got)
	}
}

// The publisher catalog is read from the global endpoint whatever the
// location, and a base URL set on the instance applies to both clients.
func TestVertexListClientsReadCatalogFromGlobalEndpoint(t *testing.T) {
	const global = "https://aiplatform.googleapis.com/"
	override := "https://europe-west4-aiplatform.googleapis.com"
	tests := []struct {
		region, wantList, wantLocation string
		baseURL                        *string
	}{
		{region: "europe-west4", wantList: global, wantLocation: "https://europe-west4-aiplatform.googleapis.com/"},
		{region: "eu", wantList: global, wantLocation: "https://aiplatform.eu.rep.googleapis.com/"},
		{region: "eu", baseURL: &override, wantList: override, wantLocation: override},
	}
	model := NewVertexAIModel(nil, URLSuffix{})
	serviceAccount := testServiceAccountJSON(t, vertexGoogleTokenURI)
	for _, tc := range tests {
		config, err := model.clientConfig(&APIConfig{ApiKey: vertexAPIKey(t, "p", tc.region, serviceAccount), BaseURL: tc.baseURL})
		if err != nil {
			t.Fatalf("client config: %v", err)
		}
		listClient, client, err := vertexListClients(t.Context(), config)
		if err != nil {
			t.Fatalf("list clients: %v", err)
		}
		if got := listClient.ClientConfig().HTTPOptions.BaseURL; got != tc.wantList {
			t.Errorf("%s: catalog endpoint = %q, want %q", tc.region, got, tc.wantList)
		}
		if got := client.ClientConfig().HTTPOptions.BaseURL; got != tc.wantLocation {
			t.Errorf("%s: location endpoint = %q, want %q", tc.region, got, tc.wantLocation)
		}
	}
}

func TestVertexServesModelSkipsImageAndLiveVariants(t *testing.T) {
	for name, want := range map[string]bool{
		"gemini-3.8-flash":              true,
		"gemini-embedding-2":            true,
		"text-embedding-005":            true,
		"gemini-3.1-flash-image":        false,
		"gemini-3-pro-image-preview":    false,
		"gemini-3.1-flash-live-preview": false,
		"imagen-4.0-generate-001":       false,
	} {
		if got := vertexServesModel(name); got != want {
			t.Errorf("vertexServesModel(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestParseVertexAIKeyDefaultsToGlobalLocation(t *testing.T) {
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
		{region: "", wantBaseURL: "https://aiplatform.googleapis.com/"},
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
	withVertexTestServers(t)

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
	wantPath := "/v1beta1/projects/project-1/locations/global/publishers/google/models/gemini-embedding-2:embedContent"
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
	withVertexTestServers(t)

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
	withVertexTestServers(t)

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
	resp, err := model.ChatWithMessages(t.Context(), "gemini-3.8-flash", []Message{{Role: "user", Content: "hello"}}, apiConfig, nil, nil)
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	if resp.Answer == nil || *resp.Answer != "bonjour" {
		t.Fatalf("answer = %v, want bonjour", resp.Answer)
	}
	wantPath := "/v1beta1/projects/project-1/locations/europe-west1/publishers/google/models/gemini-3.8-flash:generateContent"
	if gotPath != wantPath {
		t.Fatalf("path = %q, want %q", gotPath, wantPath)
	}
}

// retiredVertexModel is listed by the fake catalog but answers countTokens
// with FAILED_PRECONDITION, as Vertex AI does for a retired model.
const retiredVertexModel = "gemini-1.5-pro-002"

// fakeVertexListServer serves publishers/google/models in two pages and
// answers countTokens per model: models in notServed get 404 (not available
// in the location), models in status get that HTTP status, others succeed.
func fakeVertexListServer(t *testing.T, location string, notServed map[string]bool, status map[string]int) (*httptest.Server, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var listPageTokens []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer vertex-token" {
			t.Errorf("authorization = %q, want Bearer vertex-token", got)
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1beta1/publishers/google/models" {
			pageToken := r.URL.Query().Get("pageToken")
			mu.Lock()
			listPageTokens = append(listPageTokens, pageToken)
			mu.Unlock()
			if pageToken == "" {
				_, _ = io.WriteString(w, `{"publisherModels":[{"name":"publishers/google/models/gemini-3.8-flash"},{"name":"publishers/google/models/gemini-4-neon"},{"name":"publishers/google/models/imagen-4.0-generate-001"}],"nextPageToken":"page-2"}`)
				return
			}
			_, _ = io.WriteString(w, `{"publisherModels":[{"name":"publishers/google/models/gemini-embedding-2"},{"name":"publishers/google/models/text-embedding-005"},{"name":"publishers/google/models/veo-3.0-generate-001"},{"name":"publishers/google/models/gemini-transcribe-1"},{"name":"publishers/google/models/`+retiredVertexModel+`"}]}`)
			return
		}
		prefix := "/v1beta1/projects/project-1/locations/" + location + "/publishers/google/models/"
		if !strings.HasPrefix(r.URL.Path, prefix) || !strings.HasSuffix(r.URL.Path, ":countTokens") {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, prefix), ":countTokens")
		if notServed[name] {
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprintf(w, `{"error":{"code":404,"message":"Publisher Model %s was not found","status":"NOT_FOUND"}}`, name)
			return
		}
		if code, ok := status[name]; ok {
			w.WriteHeader(code)
			_, _ = fmt.Fprintf(w, `{"error":{"code":%d,"message":"status %d for %s","status":"ERROR"}}`, code, code, name)
			return
		}
		if name == retiredVertexModel {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"error":{"code":400,"message":"%s is no longer available","status":"FAILED_PRECONDITION"}}`, name)
			return
		}
		_, _ = io.WriteString(w, `{"totalTokens":1}`)
	}))
	t.Cleanup(server.Close)
	return server, &listPageTokens
}

func vertexTokenServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"vertex-token","token_type":"Bearer","expires_in":3600}`)
	}))
	t.Cleanup(server.Close)
	return server
}

// TestVertexAIListModelsKeepsModelsServedInLocation pages through the
// publisher catalog, keeps Gemini and embedding models, and drops the models
// the chosen location answers 404 for.
func TestVertexAIListModelsKeepsModelsServedInLocation(t *testing.T) {
	withVertexTestServers(t)
	tokenServer := vertexTokenServer(t)
	// gemini-4-neon is not served in europe-west4; text-embedding-005 does
	// not support countTokens (400) but exists, so it stays listed.
	vertexServer, pageTokens := fakeVertexListServer(t, "europe-west4",
		map[string]bool{"gemini-4-neon": true},
		map[string]int{"text-embedding-005": http.StatusBadRequest})

	model := NewVertexAIModel(nil, URLSuffix{})
	baseURL := vertexServer.URL
	apiConfig := &APIConfig{
		ApiKey:  vertexAPIKey(t, "project-1", "europe-west4", testServiceAccountJSON(t, tokenServer.URL+"/token")),
		BaseURL: &baseURL,
	}
	listed, err := model.ListModels(t.Context(), apiConfig)
	if err != nil {
		t.Fatalf("list models: %v", err)
	}
	got := map[string][]string{}
	for _, item := range listed {
		got[item.Name] = item.ModelTypes
	}
	if len(got) != 3 {
		t.Fatalf("listed = %+v, want gemini-3.8-flash, gemini-embedding-2 and text-embedding-005", listed)
	}
	if _, ok := got["gemini-4-neon"]; ok {
		t.Fatal("gemini-4-neon is not served in the location and must not be listed")
	}
	if _, ok := got["gemini-transcribe-1"]; ok {
		t.Fatal("gemini-transcribe-1 is an ASR model the driver cannot call and must not be listed")
	}
	if _, ok := got[retiredVertexModel]; ok {
		t.Fatalf("%s answers FAILED_PRECONDITION and must not be listed", retiredVertexModel)
	}
	if types := got["gemini-3.8-flash"]; !slices.Contains(types, "chat") {
		t.Fatalf("gemini-3.8-flash types = %v, want chat", types)
	}
	for _, name := range []string{"gemini-embedding-2", "text-embedding-005"} {
		if types := got[name]; len(types) != 1 || types[0] != "embedding" {
			t.Fatalf("%s types = %v, want [embedding]", name, types)
		}
	}
	if len(*pageTokens) != 2 || (*pageTokens)[1] != "page-2" {
		t.Fatalf("page tokens = %v, want two pages", *pageTokens)
	}
}

func TestVertexAIListModelsReportsPermissionError(t *testing.T) {
	withVertexTestServers(t)
	tokenServer := vertexTokenServer(t)
	vertexServer, _ := fakeVertexListServer(t, "global", nil, map[string]int{"gemini-3.8-flash": http.StatusForbidden})

	model := NewVertexAIModel(nil, URLSuffix{})
	baseURL := vertexServer.URL
	apiConfig := &APIConfig{
		ApiKey:  vertexAPIKey(t, "project-1", "global", testServiceAccountJSON(t, tokenServer.URL+"/token")),
		BaseURL: &baseURL,
	}
	if _, err := model.ListModels(t.Context(), apiConfig); err == nil || !strings.Contains(err.Error(), "status 403") {
		t.Fatalf("error = %v, want the 403 from Vertex AI", err)
	}
}

func TestVertexAICheckConnection(t *testing.T) {
	withVertexTestServers(t)
	tokenServer := vertexTokenServer(t)
	model := NewVertexAIModel(nil, URLSuffix{})

	t.Run("models available", func(t *testing.T) {
		vertexServer, _ := fakeVertexListServer(t, "eu", nil, nil)
		baseURL := vertexServer.URL
		apiConfig := &APIConfig{
			ApiKey:  vertexAPIKey(t, "project-1", "eu", testServiceAccountJSON(t, tokenServer.URL+"/token")),
			BaseURL: &baseURL,
		}
		if err := model.CheckConnection(t.Context(), apiConfig); err != nil {
			t.Fatalf("check connection: %v", err)
		}
	})

	t.Run("no model in location", func(t *testing.T) {
		notServed := map[string]bool{"gemini-3.8-flash": true, "gemini-4-neon": true, "gemini-embedding-2": true, "text-embedding-005": true}
		vertexServer, _ := fakeVertexListServer(t, "me-central2", notServed, nil)
		baseURL := vertexServer.URL
		apiConfig := &APIConfig{
			ApiKey:  vertexAPIKey(t, "project-1", "me-central2", testServiceAccountJSON(t, tokenServer.URL+"/token")),
			BaseURL: &baseURL,
		}
		if err := model.CheckConnection(t.Context(), apiConfig); err == nil || !strings.Contains(err.Error(), "no Gemini or embedding model is available") {
			t.Fatalf("error = %v, want no model available in this location", err)
		}
	})
}

// Rate limiting and server errors are reported when no model could be
// confirmed, and do not hide a model when others were. gemini-transcribe-1
// answers throughout: a model the driver cannot call confirms nothing.
func TestVertexAIListModelsHandlesTemporaryProbeFailures(t *testing.T) {
	withVertexTestServers(t)
	tokenServer := vertexTokenServer(t)
	model := NewVertexAIModel(nil, URLSuffix{})
	all := []string{"gemini-3.8-flash", "gemini-4-neon", "gemini-embedding-2", "text-embedding-005"}
	configFor := func(status map[string]int) *APIConfig {
		vertexServer, _ := fakeVertexListServer(t, "eu", nil, status)
		return &APIConfig{
			ApiKey:  vertexAPIKey(t, "project-1", "eu", testServiceAccountJSON(t, tokenServer.URL+"/token")),
			BaseURL: &vertexServer.URL,
		}
	}

	for _, code := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		status := map[string]int{}
		for _, name := range all {
			status[name] = code
		}
		if err := model.CheckConnection(t.Context(), configFor(status)); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("status %d", code)) {
			t.Errorf("check connection error = %v, want the %d from Vertex AI", err, code)
		}
	}

	listed, err := model.ListModels(t.Context(), configFor(map[string]int{"gemini-4-neon": http.StatusServiceUnavailable}))
	if err != nil {
		t.Fatalf("list models: %v", err)
	}
	if !slices.ContainsFunc(listed, func(item ListModelResponse) bool { return item.Name == "gemini-4-neon" }) {
		t.Fatalf("listed = %+v, want gemini-4-neon kept after a temporary failure", listed)
	}
}

// A redirect away from Google's API hosts is refused before the bearer token
// is sent to it.
func TestVertexAIRefusesRedirectToOtherHosts(t *testing.T) {
	withVertexTestServers(t)
	tokenServer := vertexTokenServer(t)
	var leaked atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked.Add(1)
	}))
	defer other.Close()
	// Only 127.0.0.1 is trusted in tests; localhost is the untrusted host.
	otherURL := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)
	vertexServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, otherURL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer vertexServer.Close()

	modelName := "gemini-embedding-2"
	_, err := NewVertexAIModel(nil, URLSuffix{}).Embed(t.Context(), &modelName, EmbedRequest{Texts: []string{"a"}}, &APIConfig{
		ApiKey:  vertexAPIKey(t, "project-1", "eu", testServiceAccountJSON(t, tokenServer.URL+"/token")),
		BaseURL: &vertexServer.URL,
	}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "refusing redirect") {
		t.Errorf("error = %v, want the redirect refused", err)
	}
	if got := leaked.Load(); got != 0 {
		t.Errorf("requests to the other host = %d, want 0", got)
	}
}

// Embedding calls run in parallel, at most 8 at a time.
func TestVertexEmbedTextsLimitsConcurrency(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var inFlight, peak atomic.Int32
		data, err := vertexEmbedTexts(t.Context(), make([]string, 20), func(context.Context, string) ([]float32, error) {
			current := inFlight.Add(1)
			defer inFlight.Add(-1)
			for seen := peak.Load(); current > seen && !peak.CompareAndSwap(seen, current); seen = peak.Load() {
			}
			time.Sleep(time.Second)
			return []float32{1}, nil
		})
		if err != nil || len(data) != 20 {
			t.Fatalf("embeddings = %d, error = %v, want 20", len(data), err)
		}
		if got := peak.Load(); got != 8 {
			t.Fatalf("calls in flight = %d, want 8", got)
		}
	})
}

func TestVertexAIListModelsReportsAPIError(t *testing.T) {
	withVertexTestServers(t)
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"vertex-token","token_type":"Bearer","expires_in":3600}`)
	}))
	defer tokenServer.Close()
	vertexServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"code":403,"message":"Vertex AI API has not been used in project","status":"PERMISSION_DENIED"}}`)
	}))
	defer vertexServer.Close()

	model := NewVertexAIModel(nil, URLSuffix{})
	baseURL := vertexServer.URL
	apiConfig := &APIConfig{
		ApiKey:  vertexAPIKey(t, "project-1", "global", testServiceAccountJSON(t, tokenServer.URL+"/token")),
		BaseURL: &baseURL,
	}
	if _, err := model.ListModels(t.Context(), apiConfig); err == nil || !strings.Contains(err.Error(), "Vertex AI API has not been used") {
		t.Fatalf("error = %v, want the Vertex AI permission error", err)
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
