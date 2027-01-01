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
	"os"
	"reflect"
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

// vertexTestInstance returns the driver and the configuration of an instance in
// region whose requests reach a fake Vertex AI server that answers with handler.
// It also returns the number of access tokens requested so far.
func vertexTestInstance(t *testing.T, region string, handler http.HandlerFunc) (*VertexAIModel, *APIConfig, *atomic.Int32) {
	t.Helper()
	withVertexTestServers(t)
	tokenCalls := &atomic.Int32{}
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		vertexTestAnswer(http.StatusOK, `{"access_token":"vertex-token","token_type":"Bearer","expires_in":3600}`)(w, r)
	}))
	t.Cleanup(tokenServer.Close)
	vertexServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer vertex-token" {
			t.Errorf("authorization = %q, want Bearer vertex-token", got)
		}
		handler(w, r)
	}))
	t.Cleanup(vertexServer.Close)
	return NewVertexAIModel(nil, URLSuffix{}), &APIConfig{
		ApiKey:  vertexAPIKey(t, "project-1", region, testServiceAccountJSON(t, tokenServer.URL+"/token")),
		BaseURL: &vertexServer.URL,
	}, tokenCalls
}

// vertexTestAnswer answers every request with the status and JSON body.
func vertexTestAnswer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// embedVertexTestTexts embeds texts with gemini-embedding-2.
func embedVertexTestTexts(t *testing.T, model *VertexAIModel, apiConfig *APIConfig, texts ...string) ([]EmbeddingData, error) {
	t.Helper()
	modelName := "gemini-embedding-2"
	return model.Embed(t.Context(), &modelName, EmbedRequest{Texts: texts}, apiConfig, nil, nil)
}

// loadVertexTestCatalog loads the provider catalogs in conf for one test.
func loadVertexTestCatalog(t *testing.T) {
	t.Helper()
	saved := GetProviderManager()
	t.Cleanup(func() { setProviderManager(saved) })
	if err := InitProviderManager("../../../conf/models"); err != nil {
		t.Fatalf("load catalog: %v", err)
	}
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
	model, apiConfig, tokenCalls := vertexTestInstance(t, "eu", vertexTestAnswer(http.StatusOK, `{"embedding":{"values":[1]}}`))
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			if _, err := embedVertexTestTexts(t, model, apiConfig, "a"); err != nil {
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
		"gemini-3.8-flash":                              true,
		"gemini-embedding-2":                            true,
		"text-embedding-005":                            true,
		"gemini-3.1-flash-image":                        false,
		"gemini-3-pro-image-preview":                    false,
		"gemini-3.1-flash-live-preview":                 false,
		"imagen-4.0-generate-001":                       false,
		"gemini-2.5-flash-native-audio-preview-12-2025": false,
		"gemini-nano-banana-3":                          false,
		"gemini-omni-1.2-flash":                         false,
		"gemini-robotics-er-2-streaming-preview":        false,
	} {
		if got := vertexServesModel(name); got != want {
			t.Errorf("vertexServesModel(%q) = %v, want %v", name, got, want)
		}
	}
}

// A listed model gets the types and limits declared in google-cloud.json: a
// chat model that also accepts audio stays a chat model, and the newest models
// keep their vision type and context length. A speech-only model is left out.
func TestVertexDriverModelsUsesCatalog(t *testing.T) {
	loadVertexTestCatalog(t)
	for name, want := range map[string][]string{
		"gemini-3.5-flash":    {modelTypeChat, modelTypeVision},
		"gemini-3.7-flash":    {modelTypeChat, modelTypeVision},
		"gemini-4-argon":      {modelTypeChat, modelTypeVision},
		"gemini-helium":       {modelTypeChat, modelTypeVision},
		"gemini-embedding-2":  {"embedding"},
		"gemini-transcribe-1": nil,
	} {
		listed := vertexDriverModels(finalizeGoogleModelList(ParseListModel(ModelList{Models: []ModelListItem{{ID: name}}})))
		if want == nil {
			if len(listed) != 0 {
				t.Errorf("%s listed as %v, want it left out", name, listed[0].ModelTypes)
			}
			continue
		}
		if len(listed) != 1 {
			t.Errorf("%s is not listed", name)
			continue
		}
		if got := listed[0]; !slices.Equal(got.ModelTypes, want) {
			t.Errorf("%s types = %v, want %v", name, got.ModelTypes, want)
		}
		if want[0] == "chat" && (listed[0].ContextLength == nil || *listed[0].ContextLength != 1048576) {
			t.Errorf("%s context length = %v, want 1048576", name, listed[0].ContextLength)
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
	if key.Region != vertexAIDefaultLocation {
		t.Fatalf("region = %q, want %q", key.Region, vertexAIDefaultLocation)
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
				wantLocation = vertexAIDefaultLocation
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
	var mu sync.Mutex
	var paths []string
	model, apiConfig, tokenCalls := vertexTestInstance(t, "", func(w http.ResponseWriter, r *http.Request) {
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
		vertexTestAnswer(http.StatusOK, fmt.Sprintf(`{"embedding":{"values":[%d,0.5]}}`, len(body.Content.Parts[0].Text)))(w, r)
	})
	texts := []string{"a", "bb", "ccc", "dddd", "eeeee", "ffffff", "ggggggg", "hhhhhhhh", "iiiiiiiii", "jjjjjjjjjj"}

	result, err := embedVertexTestTexts(t, model, apiConfig, texts...)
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
	if _, err := embedVertexTestTexts(t, model, apiConfig, texts[0]); err != nil {
		t.Fatalf("second embed: %v", err)
	}
	if got := tokenCalls.Load(); got != 1 {
		t.Fatalf("token requests = %d, want 1", got)
	}
}

// TestVertexAIEmbedTaskTypeFollowsQuery checks that gemini-embedding-001 embeds
// documents and queries with their own task type, and that gemini-embedding-2,
// which does not accept one, sends none.
func TestVertexAIEmbedTaskTypeFollowsQuery(t *testing.T) {
	var body string
	model, apiConfig, _ := vertexTestInstance(t, "", func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		body = string(raw)
		answer := `{"embedding":{"values":[0.5]}}`
		if strings.HasSuffix(r.URL.Path, ":predict") {
			answer = `{"predictions":[{"embeddings":{"values":[0.5]}}]}`
		}
		vertexTestAnswer(http.StatusOK, answer)(w, r)
	})
	for _, tc := range []struct {
		modelName string
		query     bool
		want      string
	}{
		{"gemini-embedding-001", false, "RETRIEVAL_DOCUMENT"},
		{"gemini-embedding-001", true, "RETRIEVAL_QUERY"},
		{"gemini-embedding-2", false, ""},
		{"gemini-embedding-2", true, ""},
	} {
		request := EmbedRequest{Texts: []string{"a"}, Query: tc.query}
		if _, err := model.Embed(t.Context(), &tc.modelName, request, apiConfig, &EmbeddingConfig{Dimension: 768}, nil); err != nil {
			t.Fatalf("embed %s query=%v: %v", tc.modelName, tc.query, err)
		}
		if !strings.Contains(body, "768") {
			t.Errorf("%s query=%v: body %s has no output dimension", tc.modelName, tc.query, body)
		}
		if tc.want == "" && strings.Contains(body, "RETRIEVAL_") {
			t.Errorf("%s query=%v: body %s has a task type", tc.modelName, tc.query, body)
		}
		if !strings.Contains(body, tc.want) {
			t.Errorf("%s query=%v: body %s, want task type %s", tc.modelName, tc.query, body, tc.want)
		}
	}
}

func TestVertexAIEmbedReturnsFirstError(t *testing.T) {
	model, apiConfig, _ := vertexTestInstance(t, "eu", vertexTestAnswer(http.StatusNotFound,
		`{"error":{"code":404,"message":"model not found in location","status":"NOT_FOUND"}}`))
	_, err := embedVertexTestTexts(t, model, apiConfig, "a", "b")
	if err == nil || !strings.Contains(err.Error(), "model not found in location") {
		t.Fatalf("error = %v, want the Vertex AI error message", err)
	}
}

// TestVertexAIChatUsesSharedGeminiConversion drives ChatWithMessages against
// fake token and Vertex AI servers: the request goes to the location's
// generateContent path and the answer is parsed by the shared Gemini code.
func TestVertexAIChatUsesSharedGeminiConversion(t *testing.T) {
	var gotPath string
	model, apiConfig, _ := vertexTestInstance(t, "europe-west1", func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		vertexTestAnswer(http.StatusOK, `{"candidates":[{"content":{"role":"model","parts":[{"text":"bonjour"}]}}]}`)(w, r)
	})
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

func TestVertexAIRejectsIncompleteRequests(t *testing.T) {
	model := NewVertexAIModel(nil, URLSuffix{})
	apiConfig := &APIConfig{ApiKey: vertexAPIKey(t, "p", "eu", testServiceAccountJSON(t, vertexGoogleTokenURI))}
	messages := []Message{{Role: "user", Content: "hello"}}
	send := func(*string, *string) error { return nil }
	name, empty := "gemini-3.8-flash", ""
	stream := func(name string, messages []Message, config *APIConfig, sender func(*string, *string) error) error {
		return model.ChatStreamlyWithSender(t.Context(), name, messages, config, nil, nil, sender)
	}
	embed := func(name *string, config *APIConfig, texts ...string) error {
		_, err := model.Embed(t.Context(), name, EmbedRequest{Texts: texts}, config, nil, nil)
		return err
	}
	_, chatErr := model.ChatWithMessages(t.Context(), " ", messages, apiConfig, nil, nil)
	_, listErr := model.ListModels(t.Context(), nil)
	for _, tc := range []struct {
		err  error
		want string
	}{
		{chatErr, "model name is empty"},
		{stream(name, nil, apiConfig, send), "messages is empty"},
		{stream(name, messages, apiConfig, nil), "sender is nil"},
		{stream(name, messages, nil, send), "api key is required"},
		{embed(&empty, apiConfig, "a"), "model name is required"},
		{embed(&name, apiConfig), "texts is empty"},
		{embed(&name, &APIConfig{}, "a"), "api key is required"},
		{listErr, "api key is required"},
	} {
		if tc.err == nil || !strings.Contains(tc.err.Error(), tc.want) {
			t.Errorf("error = %v, want %q", tc.err, tc.want)
		}
	}
}

// retiredVertexModel is listed by the fake catalog but answers countTokens
// with FAILED_PRECONDITION, as Vertex AI does for a retired model.
const retiredVertexModel = "gemini-1.5-pro-002"

// vertexTestListing serves publishers/google/models in two pages and
// answers countTokens per model: models in notServed get 404 (not available
// in the location), models in status get that HTTP status, others succeed.
func vertexTestListing(t *testing.T, location string, notServed map[string]bool, status map[string]int) (http.HandlerFunc, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var listPageTokens []string
	return func(w http.ResponseWriter, r *http.Request) {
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
	}, &listPageTokens
}

// TestVertexAIListModelsKeepsModelsServedInLocation pages through the
// publisher catalog, keeps Gemini and embedding models, and drops the models
// the chosen location answers 404 for. A listed model has the types and limits
// of its google-cloud.json entry: all_models.json has no gemini-4-neon.
func TestVertexAIListModelsKeepsModelsServedInLocation(t *testing.T) {
	loadVertexTestCatalog(t)
	// gemini-3.8-flash is not served in europe-west4; text-embedding-005 does
	// not support countTokens (400) but exists, so it stays listed.
	listing, pageTokens := vertexTestListing(t, "europe-west4",
		map[string]bool{"gemini-3.8-flash": true},
		map[string]int{"text-embedding-005": http.StatusBadRequest})
	model, apiConfig, _ := vertexTestInstance(t, "europe-west4", listing)
	listed, err := model.ListModels(t.Context(), apiConfig)
	if err != nil {
		t.Fatalf("list models: %v", err)
	}
	// Not listed: gemini-3.8-flash (404), the ASR model gemini-transcribe-1
	// (the driver cannot call it) and the retired model.
	want := map[string][]string{
		"gemini-4-neon":      {"chat", "vlm"},
		"gemini-embedding-2": {"embedding"},
		"text-embedding-005": {"embedding"},
	}
	if len(listed) != len(want) {
		t.Fatalf("listed = %+v, want %v", listed, want)
	}
	limits := map[string][][]*int{}
	for _, item := range listed {
		if !slices.Equal(item.ModelTypes, want[item.Name]) {
			t.Errorf("%s types = %v, want %v", item.Name, item.ModelTypes, want[item.Name])
		}
		limits[item.Name] = [][]*int{{item.ContextLength, item.MaxOutput}, {item.MaxDimension, item.MaxBatchSize}}
	}
	hasLimits := func(got []*int, first, second int) bool {
		return got[0] != nil && *got[0] == first && got[1] != nil && *got[1] == second
	}
	if !hasLimits(limits["gemini-4-neon"][0], 1048576, 65536) {
		t.Errorf("gemini-4-neon context length and max output = %v, want 1048576 and 65536", limits["gemini-4-neon"][0])
	}
	if !hasLimits(limits["gemini-embedding-2"][1], 3072, 100) {
		t.Errorf("gemini-embedding-2 max dimension and batch size = %v, want 3072 and 100", limits["gemini-embedding-2"][1])
	}
	if len(*pageTokens) != 2 || (*pageTokens)[1] != "page-2" {
		t.Fatalf("page tokens = %v, want two pages", *pageTokens)
	}
}

// Every model in google-cloud.json is listed with the types, limits and
// thinking support of its entry, with all catalogs loaded.
func TestVertexAIListModelsKeepsBundledMetadata(t *testing.T) {
	loadVertexTestCatalog(t)
	raw, err := os.ReadFile("../../../conf/models/google-cloud.json")
	if err != nil {
		t.Fatalf("read catalog: %v", err)
	}
	var catalog struct {
		Models []ListModelResponse `json:"models"`
	}
	if err := json.Unmarshal(raw, &catalog); err != nil {
		t.Fatalf("parse catalog: %v", err)
	}
	published := make([]string, len(catalog.Models))
	for i, model := range catalog.Models {
		published[i] = `{"name":"publishers/google/models/` + model.Name + `"}`
	}
	model, apiConfig, _ := vertexTestInstance(t, "global", func(w http.ResponseWriter, r *http.Request) {
		answer := `{"totalTokens":1}`
		if r.URL.Path == "/v1beta1/publishers/google/models" {
			answer = `{"publisherModels":[` + strings.Join(published, ",") + `]}`
		}
		vertexTestAnswer(http.StatusOK, answer)(w, r)
	})
	listed, err := model.ListModels(t.Context(), apiConfig)
	if err != nil {
		t.Fatalf("list models: %v", err)
	}
	got := make(map[string]ListModelResponse, len(listed))
	for _, item := range listed {
		got[item.Name] = item
	}
	if len(catalog.Models) == 0 || len(got) != len(catalog.Models) {
		t.Fatalf("listed %d models, want the %d in the catalog", len(got), len(catalog.Models))
	}
	for _, want := range catalog.Models {
		want.ModelTypes = normalizeModelTypes(want.ModelTypes)
		item := got[want.Name]
		item.ModelTypesInferred = false
		item.Features = nil
		if !reflect.DeepEqual(item, want) {
			t.Errorf("%s = %+v, want %+v", want.Name, item, want)
		}
	}
}

func TestVertexAIListModelsReportsPermissionErrors(t *testing.T) {
	probeDenied, _ := vertexTestListing(t, "global", nil, map[string]int{"gemini-3.8-flash": http.StatusForbidden})
	for _, tc := range []struct {
		name, want string
		handler    http.HandlerFunc
	}{
		{name: "catalog", want: "Vertex AI API has not been used", handler: vertexTestAnswer(http.StatusForbidden,
			`{"error":{"code":403,"message":"Vertex AI API has not been used in project","status":"PERMISSION_DENIED"}}`)},
		{name: "probe", want: "status 403", handler: probeDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model, apiConfig, _ := vertexTestInstance(t, "global", tc.handler)
			if _, err := model.ListModels(t.Context(), apiConfig); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q from Vertex AI", err, tc.want)
			}
		})
	}
}

func TestVertexAICheckConnection(t *testing.T) {
	all := map[string]bool{"gemini-3.8-flash": true, "gemini-4-neon": true, "gemini-embedding-2": true, "text-embedding-005": true}
	for _, tc := range []struct {
		name, region, wantErr string
		notServed             map[string]bool
	}{
		{name: "models available", region: "eu"},
		{name: "no model in location", region: "me-central2", notServed: all, wantErr: "no Gemini or embedding model is available"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listing, _ := vertexTestListing(t, tc.region, tc.notServed, nil)
			model, apiConfig, _ := vertexTestInstance(t, tc.region, listing)
			err := model.CheckConnection(t.Context(), apiConfig)
			if (err == nil) != (tc.wantErr == "") || (err != nil && !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

// Rate limiting and server errors are reported when no model could be
// confirmed, and do not hide a model when others were. gemini-transcribe-1
// answers throughout: a model the driver cannot call confirms nothing.
func TestVertexAIListModelsHandlesTemporaryProbeFailures(t *testing.T) {
	all := []string{"gemini-3.8-flash", "gemini-4-neon", "gemini-embedding-2", "text-embedding-005"}
	instanceWith := func(status map[string]int) (*VertexAIModel, *APIConfig) {
		listing, _ := vertexTestListing(t, "eu", nil, status)
		model, apiConfig, _ := vertexTestInstance(t, "eu", listing)
		return model, apiConfig
	}

	for _, code := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		status := map[string]int{}
		for _, name := range all {
			status[name] = code
		}
		model, apiConfig := instanceWith(status)
		if err := model.CheckConnection(t.Context(), apiConfig); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("status %d", code)) {
			t.Errorf("check connection error = %v, want the %d from Vertex AI", err, code)
		}
	}

	model, apiConfig := instanceWith(map[string]int{"gemini-4-neon": http.StatusServiceUnavailable})
	listed, err := model.ListModels(t.Context(), apiConfig)
	if err != nil {
		t.Fatalf("list models: %v", err)
	}
	if !slices.ContainsFunc(listed, func(item ListModelResponse) bool { return item.Name == "gemini-4-neon" }) {
		t.Fatalf("listed = %+v, want gemini-4-neon kept after a temporary failure", listed)
	}
}

// One probe whose connection drops does not fail the listing of the others.
func TestVertexModelAvailableReportsDroppedConnectionAsTemporary(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	defer server.Close()
	client, err := genai.NewClient(t.Context(), &genai.ClientConfig{
		APIKey: "test", Backend: genai.BackendGeminiAPI, HTTPOptions: genai.HTTPOptions{BaseURL: server.URL},
	})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	available, probeErr, err := vertexModelAvailable(t.Context(), client, "gemini-3.8-flash")
	if available || probeErr == nil || err != nil {
		t.Fatalf("available = %v, probeErr = %v, err = %v, want only probeErr", available, probeErr, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := vertexModelAvailable(ctx, client, "gemini-3.8-flash"); err == nil {
		t.Fatal("a cancelled listing must stop with an error")
	}
}

// A redirect away from Google's API hosts is refused before the bearer token
// is sent to it.
func TestVertexAIRefusesRedirectToOtherHosts(t *testing.T) {
	var leaked atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Add(1) }))
	defer other.Close()
	// Only 127.0.0.1 is trusted in tests; localhost is the untrusted host.
	otherURL := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)
	model, apiConfig, _ := vertexTestInstance(t, "eu", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, otherURL+r.URL.Path, http.StatusTemporaryRedirect)
	})
	if _, err := embedVertexTestTexts(t, model, apiConfig, "a"); err == nil || !strings.Contains(err.Error(), "refusing redirect") {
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
