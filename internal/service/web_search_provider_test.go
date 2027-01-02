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

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"ragflow/internal/service/octen"
	"ragflow/internal/service/youcom"
)

func TestWebSearchFuncGatedByProvider(t *testing.T) {
	s := &ChatPipelineService{}
	for _, config := range []map[string]interface{}{nil, {}, {"tavily_api_key": "   "}} {
		if s.webSearchFunc(config) != nil {
			t.Errorf("missing provider must yield no agentic web-search callback: %v", config)
		}
	}
	if s.webSearchFunc(map[string]interface{}{"tavily_api_key": "tvly-test"}) == nil {
		t.Error("configured provider must yield an agentic web-search callback")
	}
}

func TestResolveWebSearchProviderUsesExistingTavilyConfig(t *testing.T) {
	provider := resolveWebSearchProvider(map[string]interface{}{
		"tavily_api_key": "tvly-test",
	})

	if provider == nil {
		t.Fatal("provider is nil")
	}
	if provider.Provider != webSearchProviderTavily {
		t.Fatalf("provider = %q, want %q", provider.Provider, webSearchProviderTavily)
	}
	if provider.APIKey != "tvly-test" {
		t.Fatalf("api key = %q, want %q", provider.APIKey, "tvly-test")
	}
}

func TestResolveWebSearchProviderReturnsNilWithoutTavilyKey(t *testing.T) {
	cases := []struct {
		name   string
		config map[string]interface{}
	}{
		{name: "nil config", config: nil},
		{name: "empty config", config: map[string]interface{}{}},
		{name: "empty key", config: map[string]interface{}{"tavily_api_key": ""}},
		{name: "whitespace key", config: map[string]interface{}{"tavily_api_key": "   "}},
		{name: "non-string key", config: map[string]interface{}{"tavily_api_key": 1}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if provider := resolveWebSearchProvider(tc.config); provider != nil {
				t.Fatalf("provider = %+v, want nil", provider)
			}
		})
	}
}

func TestResolveWebSearchProviderUsesSelectedQueritConfig(t *testing.T) {
	provider := resolveWebSearchProvider(map[string]interface{}{
		"web_search_provider": "querit",
		"querit_api_key":      "querit-test",
		"tavily_api_key":      "tvly-test",
	})

	if provider == nil {
		t.Fatal("provider is nil")
	}
	if provider.Provider != webSearchProviderQuerit {
		t.Fatalf("provider = %q, want %q", provider.Provider, webSearchProviderQuerit)
	}
	if provider.APIKey != "querit-test" {
		t.Fatalf("api key = %q, want %q", provider.APIKey, "querit-test")
	}
}

func TestResolveWebSearchProviderTrimsSelectedKey(t *testing.T) {
	provider := resolveWebSearchProvider(map[string]interface{}{
		"web_search_provider": "querit",
		"querit_api_key":      "  querit-test  ",
	})

	if provider == nil {
		t.Fatal("provider is nil")
	}
	if provider.APIKey != "querit-test" {
		t.Fatalf("api key = %q, want %q", provider.APIKey, "querit-test")
	}
}

func TestResolveWebSearchProviderUsesSelectedSerplyConfig(t *testing.T) {
	provider := resolveWebSearchProvider(map[string]interface{}{
		"web_search_provider": "serply",
		"serply_api_key":      "serply-test",
		"tavily_api_key":      "tvly-test",
	})

	if provider == nil {
		t.Fatal("provider is nil")
	}
	if provider.Provider != webSearchProviderSerply {
		t.Fatalf("provider = %q, want %q", provider.Provider, webSearchProviderSerply)
	}
	if provider.APIKey != "serply-test" {
		t.Fatalf("api key = %q, want %q", provider.APIKey, "serply-test")
	}
}

func TestResolveWebSearchProviderRequiresKeyForSelectedProvider(t *testing.T) {
	cases := []struct {
		name   string
		config map[string]interface{}
	}{
		{name: "querit", config: map[string]interface{}{"web_search_provider": "querit"}},
		{name: "serply", config: map[string]interface{}{"web_search_provider": "serply"}},
		{name: "tavily", config: map[string]interface{}{"web_search_provider": "tavily"}},
		{
			name: "serply does not fall back to tavily",
			config: map[string]interface{}{
				"web_search_provider": "serply",
				"tavily_api_key":      "tvly-test",
			},
		},
		{
			name: "querit whitespace key",
			config: map[string]interface{}{
				"web_search_provider": "querit",
				"querit_api_key":      "   ",
			},
		},
		{
			name: "querit does not fall back to tavily",
			config: map[string]interface{}{
				"web_search_provider": "querit",
				"tavily_api_key":      "tvly-test",
			},
		},
		{
			name: "unsupported provider",
			config: map[string]interface{}{
				"web_search_provider": "unsupported",
				"querit_api_key":      "querit-test",
				"tavily_api_key":      "tvly-test",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if provider := resolveWebSearchProvider(tc.config); provider != nil {
				t.Fatalf("provider = %+v, want nil", provider)
			}
		})
	}
}

func TestRetrieveQueritWebSearchUsesChatDefaultsAndReturnsReferenceShape(t *testing.T) {
	ctx := t.Context()
	var requestBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if got := request.Header.Get("Authorization"); got != "Bearer querit-test" {
			t.Errorf("Authorization = %q, want %q", got, "Bearer querit-test")
		}
		if err := json.NewDecoder(request.Body).Decode(&requestBody); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{
			"results": {
				"result": [{
					"title": "RAGFlow",
					"url": "https://example.com/ragflow",
					"snippet": "RAGFlow is an open-source RAG engine."
				}]
			}
		}`))
	}))
	defer server.Close()

	result, err := retrieveQueritWebSearch(
		ctx,
		server.Client(),
		server.URL,
		"querit-test",
		"What is RAGFlow?",
	)
	if err != nil {
		t.Fatalf("retrieve Querit web search: %v", err)
	}

	if requestBody["query"] != "What is RAGFlow?" {
		t.Fatalf("query = %#v, want %q", requestBody["query"], "What is RAGFlow?")
	}
	if requestBody["count"] != float64(6) {
		t.Fatalf("count = %#v, want 6", requestBody["count"])
	}
	if requestBody["chunksPerDoc"] != float64(1) {
		t.Fatalf("chunksPerDoc = %#v, want 1", requestBody["chunksPerDoc"])
	}

	chunks, ok := result["chunks"].([]map[string]interface{})
	if !ok || len(chunks) != 1 {
		t.Fatalf("chunks = %#v, want one chunk", result["chunks"])
	}
	if chunks[0]["content_with_weight"] != "RAGFlow is an open-source RAG engine." {
		t.Fatalf("content = %#v", chunks[0]["content_with_weight"])
	}
	if chunks[0]["docnm_kwd"] != "RAGFlow" {
		t.Fatalf("title = %#v", chunks[0]["docnm_kwd"])
	}
	if chunks[0]["url"] != "https://example.com/ragflow" {
		t.Fatalf("url = %#v", chunks[0]["url"])
	}
	if chunks[0]["similarity"] != float64(1) {
		t.Fatalf("similarity = %#v, want 1", chunks[0]["similarity"])
	}

	aggs, ok := result["doc_aggs"].([]interface{})
	if !ok || len(aggs) != 1 {
		t.Fatalf("doc_aggs = %#v, want one aggregate", result["doc_aggs"])
	}
}

func TestDecodeQueritWebSearchResultsRejectsMalformedContainers(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "null response", body: `null`},
		{name: "null results", body: `{"results":null}`},
		{name: "array results", body: `{"results":[]}`},
		{name: "null result list", body: `{"results":{"result":null}}`},
		{name: "object result list", body: `{"results":{"result":{}}}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeQueritWebSearchResults([]byte(tc.body)); err == nil {
				t.Fatal("error is nil")
			}
		})
	}
}

func TestRetrieveSerplyWebSearchSendsHeadersAndReturnsReferenceShape(t *testing.T) {
	ctx := t.Context()
	var requestQuery url.Values
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if got := request.Header.Get("X-Api-Key"); got != "serply-test" {
			t.Errorf("X-Api-Key = %q, want %q", got, "serply-test")
		}
		if got := request.Header.Get("User-Agent"); got == "" {
			t.Error("User-Agent is empty; Serply rejects requests without one")
		}
		requestQuery = request.URL.Query()
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{
			"results": [{
				"title": "RAGFlow",
				"link": "https://example.com/ragflow",
				"description": "RAGFlow is an open-source RAG engine."
			}]
		}`))
	}))
	defer server.Close()

	result, err := retrieveSerplyWebSearch(
		ctx,
		server.Client(),
		server.URL,
		"serply-test",
		"What is RAGFlow?",
	)
	if err != nil {
		t.Fatalf("retrieve Serply web search: %v", err)
	}

	if got := requestQuery.Get("q"); got != "What is RAGFlow?" {
		t.Fatalf("q = %q, want %q", got, "What is RAGFlow?")
	}
	if got := requestQuery.Get("num"); got != "6" {
		t.Fatalf("num = %q, want %q", got, "6")
	}

	chunks, ok := result["chunks"].([]map[string]interface{})
	if !ok || len(chunks) != 1 {
		t.Fatalf("chunks = %#v, want one chunk", result["chunks"])
	}
	if chunks[0]["content_with_weight"] != "RAGFlow is an open-source RAG engine." {
		t.Fatalf("content = %#v", chunks[0]["content_with_weight"])
	}
	if chunks[0]["docnm_kwd"] != "RAGFlow" {
		t.Fatalf("title = %#v", chunks[0]["docnm_kwd"])
	}
	if chunks[0]["url"] != "https://example.com/ragflow" {
		t.Fatalf("url = %#v", chunks[0]["url"])
	}
	if chunks[0]["similarity"] != float64(1) {
		t.Fatalf("similarity = %#v, want 1", chunks[0]["similarity"])
	}

	aggs, ok := result["doc_aggs"].([]interface{})
	if !ok || len(aggs) != 1 {
		t.Fatalf("doc_aggs = %#v, want one aggregate", result["doc_aggs"])
	}
}

func TestRetrieveSerplyWebSearchSkipsResultsWithoutDescription(t *testing.T) {
	ctx := t.Context()
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{
			"results": [
				{"title": "No snippet", "link": "https://example.com/empty", "description": ""},
				{"title": "Blank snippet", "link": "https://example.com/blank", "description": " \t\n"},
				{"title": "RAGFlow", "link": "https://example.com/ragflow", "description": " \tAn open-source RAG engine.\n"}
			]
		}`))
	}))
	defer server.Close()

	result, err := retrieveSerplyWebSearch(ctx, server.Client(), server.URL, "serply-test", "ragflow")
	if err != nil {
		t.Fatalf("retrieve Serply web search: %v", err)
	}

	chunks, ok := result["chunks"].([]map[string]interface{})
	if !ok || len(chunks) != 1 {
		t.Fatalf("chunks = %#v, want one chunk", result["chunks"])
	}
	if chunks[0]["docnm_kwd"] != "RAGFlow" {
		t.Fatalf("title = %#v", chunks[0]["docnm_kwd"])
	}
	if chunks[0]["content_with_weight"] != "An open-source RAG engine." {
		t.Fatalf("content = %#v", chunks[0]["content_with_weight"])
	}
}

func TestDecodeSerplyWebSearchResultsRejectsMalformedContainers(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "null response", body: `null`},
		{name: "null results", body: `{"results":null}`},
		{name: "object results", body: `{"results":{}}`},
		{name: "string results", body: `{"results":"nope"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeSerplyWebSearchResults([]byte(tc.body)); err == nil {
				t.Fatal("error is nil")
			}
		})
	}
}

func TestDecodeSerplyWebSearchResultsAcceptsMissingResults(t *testing.T) {
	results, err := decodeSerplyWebSearchResults([]byte(`{"total": 0}`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %#v, want empty", results)
	}
}

func TestResolveWebSearchProviderSelectsYouComWithoutAKey(t *testing.T) {
	// You.com stays usable when no key is saved.
	provider := resolveWebSearchProvider(map[string]interface{}{
		"web_search_provider": "youcom",
	})

	if provider == nil {
		t.Fatal("provider is nil")
	}
	if provider.Provider != webSearchProviderYouCom {
		t.Fatalf("provider = %q, want %q", provider.Provider, webSearchProviderYouCom)
	}
	if provider.APIKey != "" {
		t.Fatalf("api key = %q, want empty", provider.APIKey)
	}
}

// Exa has a free tier of 1,000 requests/month, but it is NOT keyless: every
// REST call must carry a key, so selecting Exa without one leaves web search
// unconfigured. AnySearch and You.com are the providers that allow a blank key.
func TestResolveWebSearchProviderRequiresExaKeyForFreeTier(t *testing.T) {
	if got := resolveWebSearchProvider(map[string]interface{}{
		"web_search_provider": "exa",
	}); got != nil {
		t.Fatalf("provider without a key = %+v, want nil", got)
	}

	provider := resolveWebSearchProvider(map[string]interface{}{
		"web_search_provider": "exa",
		"exa_api_key":         "exa-test",
	})
	if provider == nil {
		t.Fatal("provider is nil")
	}
	if provider.Provider != webSearchProviderExa {
		t.Fatalf("provider = %q, want %q", provider.Provider, webSearchProviderExa)
	}
	if provider.APIKey != "exa-test" {
		t.Fatalf("api key = %q, want %q", provider.APIKey, "exa-test")
	}
}

func TestResolveWebSearchProviderTrimsOptionalYouComKey(t *testing.T) {
	provider := resolveWebSearchProvider(map[string]interface{}{
		"web_search_provider": "youcom",
		"youcom_api_key":      "  ydc-test  ",
		"tavily_api_key":      "tvly-test",
	})

	if provider == nil {
		t.Fatal("provider is nil")
	}
	if provider.APIKey != "ydc-test" {
		t.Fatalf("api key = %q, want %q", provider.APIKey, "ydc-test")
	}
}

func TestResolveWebSearchProviderStillRequiresKeysForKeyedProviders(t *testing.T) {
	// The You.com carve-out must not relax any other provider.
	for _, provider := range []string{"querit", "serply", "tavily"} {
		t.Run(provider, func(t *testing.T) {
			if got := resolveWebSearchProvider(map[string]interface{}{
				"web_search_provider": provider,
			}); got != nil {
				t.Fatalf("provider = %+v, want nil", got)
			}
		})
	}
}

func TestRetrieveYouComWebSearchSendsNoAuthHeaderWhenKeyless(t *testing.T) {
	var gotAuth string
	var gotUserAgent string
	var gotQuery string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("X-API-Key")
		gotUserAgent = r.Header.Get("User-Agent")
		gotQuery = r.URL.Query().Get("query")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":{"web":[]}}`))
	}))
	defer server.Close()

	if _, err := retrieveYouComWebSearch(
		t.Context(),
		server.Client(),
		server.URL,
		"",
		"What is RAGFlow?",
	); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// The keyless endpoint rejects an auth header, so none may be sent.
	if gotAuth != "" {
		t.Fatalf("X-API-Key = %q, want empty", gotAuth)
	}
	if gotUserAgent != youcom.UserAgent {
		t.Fatalf("User-Agent = %q, want %q", gotUserAgent, youcom.UserAgent)
	}
	if gotQuery != "What is RAGFlow?" {
		t.Fatalf("query = %q, want %q", gotQuery, "What is RAGFlow?")
	}
}

func TestRetrieveYouComWebSearchReturnsReferenceShape(t *testing.T) {
	var gotAuth string
	var gotCount string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("X-API-Key")
		gotCount = r.URL.Query().Get("count")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":{"web":[{"url":"https://example.com/ragflow","title":"RAGFlow","description":"Meta description.","snippets":["First passage.","Second passage."]}],"news":[{"url":"https://news.example.com/ragflow","title":"RAGFlow ships","description":"News description only."}]}}`))
	}))
	defer server.Close()

	result, err := retrieveYouComWebSearch(
		t.Context(),
		server.Client(),
		server.URL,
		"ydc-test",
		"What is RAGFlow?",
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if gotAuth != "ydc-test" {
		t.Fatalf("X-API-Key = %q, want %q", gotAuth, "ydc-test")
	}
	if gotCount != "6" {
		t.Fatalf("count = %q, want %q", gotCount, "6")
	}

	chunks, ok := result["chunks"].([]map[string]interface{})
	if !ok {
		t.Fatalf("chunks type = %T, want []map[string]interface{}", result["chunks"])
	}
	if len(chunks) != 2 {
		t.Fatalf("chunks = %d, want 2", len(chunks))
	}
	// Web hits carry extracted passages; news hits fall back to the description.
	if got := chunks[0]["content_with_weight"]; got != "First passage.\nSecond passage." {
		t.Fatalf("web content = %q", got)
	}
	if got := chunks[1]["content_with_weight"]; got != "News description only." {
		t.Fatalf("news content = %q", got)
	}
	if got := chunks[0]["url"]; got != "https://example.com/ragflow" {
		t.Fatalf("url = %q", got)
	}

	docAggs, ok := result["doc_aggs"].([]interface{})
	if !ok {
		t.Fatalf("doc_aggs type = %T, want []interface{}", result["doc_aggs"])
	}
	if len(docAggs) != 2 {
		t.Fatalf("doc_aggs = %d, want 2", len(docAggs))
	}
}

func TestRetrieveYouComWebSearchSkipsBlankContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":{"web":[{"url":"https://example.com/blank","title":"Blank","description":"   "}]}}`))
	}))
	defer server.Close()

	result, err := retrieveYouComWebSearch(t.Context(), server.Client(), server.URL, "", "q")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if chunks := result["chunks"].([]map[string]interface{}); len(chunks) != 0 {
		t.Fatalf("chunks = %d, want 0", len(chunks))
	}
}

func TestRetrieveYouComWebSearchCapsMergedSections(t *testing.T) {
	web := make([]map[string]string, 0, 6)
	news := make([]map[string]string, 0, 6)
	for i := 0; i < 6; i++ {
		web = append(web, map[string]string{"url": fmt.Sprintf("https://example.com/w%d", i), "description": "d"})
		news = append(news, map[string]string{"url": fmt.Sprintf("https://example.com/n%d", i), "description": "d"})
	}
	payload, err := json.Marshal(map[string]interface{}{
		"results": map[string]interface{}{"web": web, "news": news},
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	result, err := retrieveYouComWebSearch(t.Context(), server.Client(), server.URL, "", "q")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// `count` applies per section, so the merged list is trimmed back to 6.
	chunks := result["chunks"].([]map[string]interface{})
	if len(chunks) != webSearchResultCount {
		t.Fatalf("chunks = %d, want %d", len(chunks), webSearchResultCount)
	}
}

func TestRetrieveYouComWebSearchRejectsErrorStatuses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
	}))
	defer server.Close()

	if _, err := retrieveYouComWebSearch(t.Context(), server.Client(), server.URL, "", "q"); err == nil {
		t.Fatal("expected an error for a non-2xx status")
	}
}

// TestResolveWebSearchProviderSelectsKeyedProviders asserts that Brave, Exa, Firecrawl,
// Linkup and Parallel all authenticate with a key and ship no keyless path, so
// selecting one without a key must leave web search unconfigured rather than silently
// degrade. (Exa has a free tier, but the key is still mandatory — see its own test.)
func TestResolveWebSearchProviderSelectsKeyedProviders(t *testing.T) {
	cases := []struct {
		provider   string
		apiKeyName string
		apiKey     string
	}{
		{provider: "automatio", apiKeyName: "automatio_api_key", apiKey: "automatio-test"},
		{provider: "brave", apiKeyName: "brave_api_key", apiKey: "brave-test"},
		{provider: "exa", apiKeyName: "exa_api_key", apiKey: "exa-test"},
		{provider: "firecrawl", apiKeyName: "firecrawl_api_key", apiKey: "firecrawl-test"},
		{provider: "linkup", apiKeyName: "linkup_api_key", apiKey: "linkup-test"},
		{provider: "octen", apiKeyName: "octen_api_key", apiKey: "octen-test"},
		{provider: "parallel", apiKeyName: "parallel_api_key", apiKey: "parallel-test"},
		{provider: "perplexity", apiKeyName: "perplexity_api_key", apiKey: "pplx-test"},
		{provider: "search1api", apiKeyName: "search1api_api_key", apiKey: "search1api-test"},
		{provider: "searchapi", apiKeyName: "searchapi_api_key", apiKey: "searchapi-test"},
		{provider: "specstream", apiKeyName: "specstream_api_key", apiKey: "specstream-test"},
		{provider: "tapline", apiKeyName: "tapline_api_key", apiKey: "tapline-test"},
		{provider: "keirolabs", apiKeyName: "keirolabs_api_key", apiKey: "keirolabs-test"},
		{provider: "olostep", apiKeyName: "olostep_api_key", apiKey: "olostep-test"},
	}

	for _, tc := range cases {
		t.Run(tc.provider, func(t *testing.T) {
			provider := resolveWebSearchProvider(map[string]interface{}{
				"web_search_provider": tc.provider,
				tc.apiKeyName:         "  " + tc.apiKey + "  ",
				// A configured Tavily key must not be picked up instead.
				"tavily_api_key": "tvly-test",
			})
			if provider == nil {
				t.Fatal("provider is nil")
			}
			if provider.Provider != tc.provider {
				t.Fatalf("provider = %q, want %q", provider.Provider, tc.provider)
			}
			if provider.APIKey != tc.apiKey {
				t.Fatalf("api key = %q, want %q", provider.APIKey, tc.apiKey)
			}

			if got := resolveWebSearchProvider(map[string]interface{}{
				"web_search_provider": tc.provider,
			}); got != nil {
				t.Fatalf("provider without a key = %+v, want nil", got)
			}
		})
	}
}

// assertWebSearchChunk checks the one chunk every provider must produce: it
// carries the hit's URL twice (as the chunk/document id suffix and as `url`) so
// the citation machinery can resolve it.
func assertWebSearchChunk(t *testing.T, result map[string]interface{}, wantID, wantTitle, wantContent string) {
	t.Helper()
	chunks, ok := result["chunks"].([]map[string]interface{})
	if !ok || len(chunks) != 1 {
		t.Fatalf("chunks = %#v, want one chunk", result["chunks"])
	}
	if chunks[0]["chunk_id"] != wantID {
		t.Fatalf("chunk_id = %#v, want %q", chunks[0]["chunk_id"], wantID)
	}
	if chunks[0]["docnm_kwd"] != wantTitle {
		t.Fatalf("title = %#v, want %q", chunks[0]["docnm_kwd"], wantTitle)
	}
	if chunks[0]["content_with_weight"] != wantContent {
		t.Fatalf("content = %#v, want %q", chunks[0]["content_with_weight"], wantContent)
	}
	if chunks[0]["url"] != "https://example.com/ragflow" {
		t.Fatalf("url = %#v", chunks[0]["url"])
	}
	if chunks[0]["similarity"] != float64(1) {
		t.Fatalf("similarity = %#v, want 1", chunks[0]["similarity"])
	}
	aggs, ok := result["doc_aggs"].([]interface{})
	if !ok || len(aggs) != 1 {
		t.Fatalf("doc_aggs = %#v, want one aggregate", result["doc_aggs"])
	}
}

func TestRetrieveParallelWebSearchSendsKeyAndJoinsExcerpts(t *testing.T) {
	var requestBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("x-api-key"); got != "parallel-test" {
			t.Errorf("x-api-key = %q, want %q", got, "parallel-test")
		}
		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"results": [{
				"url": "https://example.com/ragflow",
				"title": "RAGFlow",
				"excerpts": ["An open-source", "RAG engine."]
			}]
		}`))
	}))
	defer server.Close()

	result, err := retrieveParallelWebSearch(t.Context(), server.Client(), server.URL, "parallel-test", "What is RAGFlow?")
	if err != nil {
		t.Fatalf("retrieve Parallel web search: %v", err)
	}
	queries, ok := requestBody["search_queries"].([]interface{})
	if !ok || len(queries) != 1 || queries[0] != "What is RAGFlow?" {
		t.Fatalf("search_queries = %#v, want the question", requestBody["search_queries"])
	}
	if requestBody["objective"] != "What is RAGFlow?" {
		t.Fatalf("objective = %#v", requestBody["objective"])
	}
	assertWebSearchChunk(t, result, "parallel-https://example.com/ragflow", "RAGFlow", "An open-source\nRAG engine.")
}

func TestRetrieveBraveWebSearchSendsSubscriptionToken(t *testing.T) {
	var requestQuery url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Subscription-Token"); got != "brave-test" {
			t.Errorf("X-Subscription-Token = %q, want %q", got, "brave-test")
		}
		requestQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"web": {"results": [{
				"url": "https://example.com/ragflow",
				"title": "RAGFlow",
				"description": "An open-source RAG engine."
			}]}
		}`))
	}))
	defer server.Close()

	result, err := retrieveBraveWebSearch(t.Context(), server.Client(), server.URL, "brave-test", "What is RAGFlow?")
	if err != nil {
		t.Fatalf("retrieve Brave web search: %v", err)
	}
	if got := requestQuery.Get("q"); got != "What is RAGFlow?" {
		t.Fatalf("q = %q, want %q", got, "What is RAGFlow?")
	}
	if got := requestQuery.Get("count"); got != "6" {
		t.Fatalf("count = %q, want 6", got)
	}
	assertWebSearchChunk(t, result, "brave-https://example.com/ragflow", "RAGFlow", "An open-source RAG engine.")
}

func TestRetrieveExaWebSearchCapsExtractedText(t *testing.T) {
	var requestBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("x-api-key"); got != "exa-test" {
			t.Errorf("x-api-key = %q, want %q", got, "exa-test")
		}
		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"results": [{
				"url": "https://example.com/ragflow",
				"title": "RAGFlow",
				"text": "An open-source RAG engine."
			}]
		}`))
	}))
	defer server.Close()

	result, err := retrieveExaWebSearch(t.Context(), server.Client(), server.URL, "exa-test", "What is RAGFlow?")
	if err != nil {
		t.Fatalf("retrieve Exa web search: %v", err)
	}
	if requestBody["query"] != "What is RAGFlow?" {
		t.Fatalf("query = %#v", requestBody["query"])
	}
	if requestBody["numResults"] != float64(6) {
		t.Fatalf("numResults = %#v, want 6", requestBody["numResults"])
	}
	// Uncapped page text would swamp the prompt and is billed per character.
	contents, ok := requestBody["contents"].(map[string]interface{})
	if !ok {
		t.Fatalf("contents = %#v, want an object", requestBody["contents"])
	}
	text, ok := contents["text"].(map[string]interface{})
	if !ok || text["maxCharacters"] != float64(exaWebSearchMaxCharacters) {
		t.Fatalf("contents.text = %#v, want a maxCharacters cap", contents["text"])
	}
	assertWebSearchChunk(t, result, "exa-https://example.com/ragflow", "RAGFlow", "An open-source RAG engine.")
}

func TestRetrieveLinkupWebSearchAsksForSearchResults(t *testing.T) {
	var requestBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer linkup-test" {
			t.Errorf("Authorization = %q, want %q", got, "Bearer linkup-test")
		}
		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"results": [{
				"type": "text",
				"name": "RAGFlow",
				"url": "https://example.com/ragflow",
				"content": "An open-source RAG engine."
			}]
		}`))
	}))
	defer server.Close()

	result, err := retrieveLinkupWebSearch(t.Context(), server.Client(), server.URL, "linkup-test", "What is RAGFlow?")
	if err != nil {
		t.Fatalf("retrieve Linkup web search: %v", err)
	}
	if requestBody["q"] != "What is RAGFlow?" {
		t.Fatalf("q = %#v", requestBody["q"])
	}
	// searchResults, not sourcedAnswer: the caller wants hits to cite, not a
	// synthesized answer the model would have to take on trust.
	if requestBody["outputType"] != "searchResults" {
		t.Fatalf("outputType = %#v, want searchResults", requestBody["outputType"])
	}
	assertWebSearchChunk(t, result, "linkup-https://example.com/ragflow", "RAGFlow", "An open-source RAG engine.")
}

func TestRetrieveFirecrawlWebSearchUsesSearchSnippets(t *testing.T) {
	var requestBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer firecrawl-test" {
			t.Errorf("Authorization = %q, want %q", got, "Bearer firecrawl-test")
		}
		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"success": true,
			"data": {"web": [{
				"url": "https://example.com/ragflow",
				"title": "RAGFlow",
				"description": "An open-source RAG engine."
			}]}
		}`))
	}))
	defer server.Close()

	result, err := retrieveFirecrawlWebSearch(t.Context(), server.Client(), server.URL, "firecrawl-test", "What is RAGFlow?")
	if err != nil {
		t.Fatalf("retrieve Firecrawl web search: %v", err)
	}
	if requestBody["query"] != "What is RAGFlow?" {
		t.Fatalf("query = %#v", requestBody["query"])
	}
	if requestBody["limit"] != float64(6) {
		t.Fatalf("limit = %#v, want 6", requestBody["limit"])
	}
	assertWebSearchChunk(t, result, "firecrawl-https://example.com/ragflow", "RAGFlow", "An open-source RAG engine.")
}

func TestRetrievePerplexityWebSearchSendsBearerKeyAndUsesSnippets(t *testing.T) {
	var requestBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %q, want POST", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer pplx-test" {
			t.Errorf("Authorization = %q, want %q", got, "Bearer pplx-test")
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", got)
		}
		if got := r.Header.Get("X-Pplx-Integration"); got != "ragflow" {
			t.Errorf("X-Pplx-Integration = %q, want %q", got, "ragflow")
		}
		if got := r.Header.Get("User-Agent"); got == "" {
			t.Error("User-Agent is empty")
		}
		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "search_test",
			"results": [
				{"title": "No snippet", "url": "https://example.com/empty", "snippet": " \t\n", "date": "2026-01-01", "last_updated": "2026-02-02"},
				{"title": "RAGFlow", "url": "https://example.com/ragflow", "snippet": "An open-source RAG engine."}
			],
			"server_time": "2026-03-03T00:00:00Z"
		}`))
	}))
	defer server.Close()

	result, err := retrievePerplexityWebSearch(t.Context(), server.Client(), server.URL, "pplx-test", "What is RAGFlow?")
	if err != nil {
		t.Fatalf("retrieve Perplexity web search: %v", err)
	}
	if requestBody["query"] != "What is RAGFlow?" {
		t.Fatalf("query = %#v", requestBody["query"])
	}
	if requestBody["max_results"] != float64(6) {
		t.Fatalf("max_results = %#v, want 6", requestBody["max_results"])
	}
	if requestBody["search_type"] != "web" {
		t.Fatalf("search_type = %#v, want web", requestBody["search_type"])
	}
	// The blank-snippet hit is dropped and date/last_updated are optional, so
	// the one remaining hit is the undated one.
	assertWebSearchChunk(t, result, "perplexity-https://example.com/ragflow", "RAGFlow", "An open-source RAG engine.")
}

func TestRetrievePerplexityWebSearchErrorsAreFixedMessages(t *testing.T) {
	const key = "pplx-secret-key-marker"
	const bodyMarker = "upstream-body-marker"
	cases := []struct {
		status int
		want   string
	}{
		{http.StatusUnauthorized, "perplexity: authentication failed (401); update the API key"},
		{http.StatusUnprocessableEntity, "perplexity: request rejected (422); check the query and request parameters"},
		{http.StatusTooManyRequests, "perplexity: rate limited (429); retry later"},
		{http.StatusInternalServerError, "perplexity: request failed (HTTP 500); check the API status and request settings before retrying"},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"error": {"message": "` + bodyMarker + `", "code": ` + fmt.Sprint(tc.status) + `}}`))
			}))
			defer server.Close()

			_, err := retrievePerplexityWebSearch(t.Context(), server.Client(), server.URL, key, "ragflow")
			if err == nil || err.Error() != tc.want {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			assertPerplexityErrorRedacted(t, err, key, bodyMarker, server.URL)
		})
	}
}

func TestRetrievePerplexityWebSearchTransportErrorsAreFixedMessages(t *testing.T) {
	const key = "pplx-secret-key-marker"
	const endpoint = "https://perplexity-endpoint.invalid/search"

	failing := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("dial tcp: connection refused to %s", endpoint)
	})}
	_, err := retrievePerplexityWebSearch(t.Context(), failing, endpoint, key, "ragflow")
	want := "perplexity: search request failed; verify the API key and network access, then retry"
	if err == nil || err.Error() != want {
		t.Fatalf("transport error = %v, want %q", err, want)
	}
	assertPerplexityErrorRedacted(t, err, key, "connection refused", endpoint)

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = retrievePerplexityWebSearch(canceled, http.DefaultClient, endpoint, key, "ragflow")
	if err == nil || !errors.Is(err, context.Canceled) || err.Error() != "perplexity: search canceled; run the query again to retry: context canceled" {
		t.Fatalf("canceled error = %v", err)
	}
	assertPerplexityErrorRedacted(t, err, key, "", endpoint)

	expired, cancelExpired := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelExpired()
	_, err = retrievePerplexityWebSearch(expired, http.DefaultClient, endpoint, key, "ragflow")
	if err == nil || !errors.Is(err, context.DeadlineExceeded) || err.Error() != "perplexity: search timed out; retry: context deadline exceeded" {
		t.Fatalf("deadline error = %v", err)
	}
	assertPerplexityErrorRedacted(t, err, key, "", endpoint)
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func assertPerplexityErrorRedacted(t *testing.T, err error, key, bodyMarker, endpoint string) {
	t.Helper()
	text := err.Error()
	for _, forbidden := range []string{key, bodyMarker, endpoint, "Bearer", "Authorization"} {
		if forbidden != "" && strings.Contains(text, forbidden) {
			t.Errorf("error %q contains %q", text, forbidden)
		}
	}
}

func TestDecodePerplexityWebSearchResultsRejectsMalformedContainers(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "null response", body: `null`},
		{name: "null results", body: `{"results":null}`},
		{name: "object results", body: `{"results":{}}`},
		{name: "string results", body: `{"results":"nope"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodePerplexityWebSearchResults([]byte(tc.body)); err == nil {
				t.Fatal("error is nil")
			}
		})
	}
}

func TestDecodePerplexityWebSearchResultsAcceptsMissingResults(t *testing.T) {
	results, err := decodePerplexityWebSearchResults([]byte(`{"id": "search_test", "server_time": "2026-03-03T00:00:00Z"}`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %#v, want empty", results)
	}
}

func TestPerplexityWebSearchReachesAgenticCallbackWithoutTavilyFallback(t *testing.T) {
	original := perplexityWebSearchHTTPClient
	t.Cleanup(func() { perplexityWebSearchHTTPClient = original })
	calls := 0
	fail := false
	perplexityWebSearchHTTPClient = &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != http.MethodPost || r.URL.String() != "https://api.perplexity.ai/search" || r.Header.Get("Authorization") != "Bearer pplx-test" {
			t.Errorf("unexpected dispatched request: %s %s Authorization=%q", r.Method, r.URL, r.Header.Get("Authorization"))
		}
		var requestBody map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if requestBody["query"] != "ragflow" || requestBody["max_results"] != float64(6) || requestBody["search_type"] != "web" {
			t.Errorf("request body = %#v", requestBody)
		}
		status := http.StatusOK
		body := `{"results":[{"title":"RAGFlow","url":"https://example.com/ragflow","snippet":"An open-source RAG engine."}]}`
		if fail {
			status = http.StatusUnauthorized
			body = `{"error":{"message":"credential-secret"}}`
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	config := map[string]interface{}{"web_search_provider": "perplexity", "perplexity_api_key": "pplx-test", "tavily_api_key": "other-test"}
	service := &ChatPipelineService{}
	agenticCallback := service.webSearchFunc(config)
	if agenticCallback == nil {
		t.Fatal("Perplexity agentic callback is nil")
	}
	if service.webSearchFunc(map[string]interface{}{"web_search_provider": "", "perplexity_api_key": "pplx-test"}) != nil {
		t.Fatal("cleared provider retained an agentic callback")
	}
	hits, err := agenticCallback(t.Context(), "ragflow")
	if err != nil || len(hits) != 1 || hits[0].Title != "RAGFlow" || hits[0].URL != "https://example.com/ragflow" || hits[0].Content != "An open-source RAG engine." || calls != 1 {
		t.Fatalf("agentic result=%#v error=%v requests=%d", hits, err, calls)
	}
	fail = true
	tavilyCalls := 0
	_, err = retrieveWebSearchWithTavily(t.Context(), resolveWebSearchProvider(config), "ragflow", func(context.Context, string, string) (map[string]interface{}, error) {
		tavilyCalls++
		return nil, errors.New("unexpected Tavily fallback")
	})
	if err == nil || tavilyCalls != 0 {
		t.Fatalf("failure error=%v Tavily requests=%d", err, tavilyCalls)
	}
	hits, err = agenticCallback(t.Context(), "ragflow")
	if err == nil || err.Error() != "perplexity: authentication failed (401); update the API key" || len(hits) != 0 || calls != 3 {
		t.Fatalf("agentic failure result=%#v error=%v requests=%d", hits, err, calls)
	}
	assertPerplexityErrorRedacted(t, err, "pplx-test", "credential-secret", "https://api.perplexity.ai/search")
}

func TestRetrieveSearch1APIWebSearchSendsBearerKeyAndUsesSnippets(t *testing.T) {
	var requestBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %q, want POST", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer search1api-test" {
			t.Errorf("Authorization = %q, want %q", got, "Bearer search1api-test")
		}
		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"searchParameters": {"query": "What is RAGFlow?", "max_results": 6},
			"results": [
				{"title": "No snippet", "link": "https://example.com/empty", "snippet": " \t\n"},
				{"title": "RAGFlow", "link": "https://example.com/ragflow", "snippet": "An open-source RAG engine."}
			]
		}`))
	}))
	defer server.Close()

	result, err := retrieveSearch1APIWebSearch(t.Context(), server.Client(), server.URL, "search1api-test", "What is RAGFlow?")
	if err != nil {
		t.Fatalf("retrieve Search1API web search: %v", err)
	}
	if requestBody["query"] != "What is RAGFlow?" {
		t.Fatalf("query = %#v", requestBody["query"])
	}
	if requestBody["max_results"] != float64(6) {
		t.Fatalf("max_results = %#v, want 6", requestBody["max_results"])
	}
	assertWebSearchChunk(t, result, "search1api-https://example.com/ragflow", "RAGFlow", "An open-source RAG engine.")
}

func TestRetrieveSearch1APIWebSearchRejectsErrorStatuses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error": "Unauthorized", "message": "Invalid bearer credential"}`))
	}))
	defer server.Close()

	if _, err := retrieveSearch1APIWebSearch(t.Context(), server.Client(), server.URL, "bad-key", "ragflow"); err == nil {
		t.Fatal("error is nil")
	}
}

func TestDecodeSearch1APIWebSearchResultsRejectsMalformedContainers(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "null response", body: `null`},
		{name: "null results", body: `{"results":null}`},
		{name: "object results", body: `{"results":{}}`},
		{name: "string results", body: `{"results":"nope"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeSearch1APIWebSearchResults([]byte(tc.body)); err == nil {
				t.Fatal("error is nil")
			}
		})
	}
}

func TestDecodeSearch1APIWebSearchResultsAcceptsMissingResults(t *testing.T) {
	results, err := decodeSearch1APIWebSearchResults([]byte(`{"searchParameters": {"query": "ragflow"}}`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %#v, want empty", results)
	}
}

func TestRetrieveKeirolabsWebSearchSendsBearerKeyAndUsesSnippets(t *testing.T) {
	var requestBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %q, want POST", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer keirolabs-test" {
			t.Errorf("Authorization = %q, want %q", got, "Bearer keirolabs-test")
		}
		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"results": [
				{"position": 1, "title": "No snippet", "url": "https://example.com/empty", "snippet": " \t\n", "domain": "example.com"},
				{"position": 2, "title": "RAGFlow", "url": "https://example.com/ragflow", "snippet": "An open-source RAG engine.", "domain": "example.com", "score": 0.9}
			]
		}`))
	}))
	defer server.Close()

	result, err := retrieveKeirolabsWebSearch(t.Context(), server.Client(), server.URL, "keirolabs-test", "What is RAGFlow?")
	if err != nil {
		t.Fatalf("retrieve Keirolabs web search: %v", err)
	}
	if got := requestBody["query"]; got != "What is RAGFlow?" {
		t.Fatalf("query = %v, want %q", got, "What is RAGFlow?")
	}
	if got := requestBody["maxResults"]; got != float64(webSearchResultCount) {
		t.Fatalf("maxResults = %v, want %d", got, webSearchResultCount)
	}
	assertWebSearchChunk(t, result, "keirolabs-https://example.com/ragflow", "RAGFlow", "An open-source RAG engine.")
}

func TestRetrieveKeirolabsWebSearchRejectsErrorStatuses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error": "Invalid API key"}`))
	}))
	defer server.Close()

	if _, err := retrieveKeirolabsWebSearch(t.Context(), server.Client(), server.URL, "bad-key", "ragflow"); err == nil {
		t.Fatal("error is nil")
	}
}

func TestDecodeKeirolabsWebSearchResultsRejectsMalformedContainers(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "null response", body: `null`},
		{name: "null results", body: `{"results":null}`},
		{name: "object results", body: `{"results":{}}`},
		{name: "string results", body: `{"results":"nope"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeKeirolabsWebSearchResults([]byte(tc.body)); err == nil {
				t.Fatal("error is nil")
			}
		})
	}
}

func TestDecodeKeirolabsWebSearchResultsAcceptsMissingResults(t *testing.T) {
	results, err := decodeKeirolabsWebSearchResults([]byte(`{}`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %#v, want empty", results)
	}
}

func TestRetrieveOlostepWebSearch(t *testing.T) {
	for name, tc := range map[string]struct {
		status  int
		body    string
		wantHit bool
		wantErr string
	}{
		"links": {status: http.StatusOK, wantHit: true, body: `{"id": "search_123", "result": {"links": [
			{"url": "https://example.com/empty", "title": "No description", "description": " \t\n"},
			{"url": "https://example.com/ragflow", "title": "RAGFlow", "description": "An open-source RAG engine."}
		]}}`},
		"no result":     {status: http.StatusOK, body: `{}`},
		"no links":      {status: http.StatusOK, body: `{"result":{}}`},
		"empty links":   {status: http.StatusOK, body: `{"result":{"links":[]}}`},
		"error status":  {status: http.StatusUnauthorized, body: `{"error":"Invalid API key"}`, wantErr: "olostep: status 401"},
		"null response": {status: http.StatusOK, body: `null`, wantErr: "olostep: response must be an object"},
		"null result":   {status: http.StatusOK, body: `{"result":null}`, wantErr: "olostep: response must be an object"},
		"array result":  {status: http.StatusOK, body: `{"result":[]}`, wantErr: "olostep: decode response"},
		"null links":    {status: http.StatusOK, body: `{"result":{"links":null}}`, wantErr: "olostep: response field links must be an array"},
		"object links":  {status: http.StatusOK, body: `{"result":{"links":{}}}`, wantErr: "olostep: response field links must be an array"},
	} {
		t.Run(name, func(t *testing.T) {
			server, _ := startWebSearchStub(t, tc.status, tc.body)
			payload, err := retrieveOlostepWebSearch(t.Context(), server.Client(), server.URL, "olostep-test", "ragflow")
			if tc.wantErr != "" {
				if err == nil || !strings.HasPrefix(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want prefix %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("retrieve Olostep web search: %v", err)
			}
			if tc.wantHit {
				assertWebSearchChunk(t, payload, "olostep-https://example.com/ragflow", "RAGFlow", "An open-source RAG engine.")
			} else if chunks := payload["chunks"].([]map[string]interface{}); len(chunks) != 0 {
				t.Fatalf("chunks = %#v, want none", chunks)
			}
		})
	}
}

func TestRetrieveAutomatioWebSearch(t *testing.T) {
	for name, tc := range map[string]struct {
		status  int
		body    string
		wantHit bool
		wantErr string
	}{
		"results": {status: http.StatusOK, wantHit: true, body: `{"success": true, "data": {"results": [
			{"url": "https://example.com/empty", "title": "No description", "description": " \t\n"},
			{"url": "https://example.com/ragflow", "title": "RAGFlow", "description": "An open-source RAG engine."}
		]}}`},
		"empty results":  {status: http.StatusOK, body: `{"success":true,"data":{"results":[]}}`},
		"error status":   {status: http.StatusUnauthorized, body: `{"error":"Invalid API key"}`, wantErr: "automatio: status 401"},
		"null response":  {status: http.StatusOK, body: `null`, wantErr: "automatio: response must be an object"},
		"failed search":  {status: http.StatusOK, body: `{"success":false,"data":{"results":[]}}`, wantErr: "automatio: the search did not succeed"},
		"no data":        {status: http.StatusOK, body: `{"success":true}`, wantErr: "automatio: decode response"},
		"null data":      {status: http.StatusOK, body: `{"success":true,"data":null}`, wantErr: "automatio: response must be an object"},
		"object results": {status: http.StatusOK, body: `{"success":true,"data":{"results":{}}}`, wantErr: "automatio: response field results must be an array"},
	} {
		t.Run(name, func(t *testing.T) {
			server, _ := startWebSearchStub(t, tc.status, tc.body)
			payload, err := retrieveAutomatioWebSearch(t.Context(), server.Client(), server.URL, "automatio-test", "ragflow")
			if tc.wantErr != "" {
				if err == nil || !strings.HasPrefix(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want prefix %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("retrieve Automatio web search: %v", err)
			}
			if tc.wantHit {
				assertWebSearchChunk(t, payload, "automatio-https://example.com/ragflow", "RAGFlow", "An open-source RAG engine.")
			} else if chunks := payload["chunks"].([]map[string]interface{}); len(chunks) != 0 {
				t.Fatalf("chunks = %#v, want none", chunks)
			}
		})
	}
}

func TestAutomatioWebSearchDispatchSendsQueryAndCapsHits(t *testing.T) {
	original := automatioWebSearchHTTPClient
	t.Cleanup(func() { automatioWebSearchHTTPClient = original })

	rows := make([]string, webSearchResultCount+2)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"url":"https://example.com/%d","title":"Page %d","description":"Text %d"}`, i, i, i)
	}
	var got, authorization string
	automatioWebSearchHTTPClient = &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		got, authorization = r.Method+" "+r.URL.String()+" "+string(raw), r.Header.Get("Authorization")
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(
			`{"success":true,"data":{"results":[` + strings.Join(rows, ",") + `]}}`))}, nil
	})}

	payload, err := retrieveWebSearchWithTavily(t.Context(), resolveWebSearchProvider(map[string]interface{}{
		"web_search_provider": "automatio", "automatio_api_key": "automatio-test",
	}), "What is RAGFlow?", nil)
	if err != nil {
		t.Fatalf("dispatch Automatio web search: %v", err)
	}
	if want := `POST https://automatio.ai/api/v1/tools/web_search {"query":"What is RAGFlow?"}`; got != want {
		t.Errorf("request = %s, want %s", got, want)
	}
	if authorization != "Bearer automatio-test" {
		t.Errorf("Authorization = %q", authorization)
	}
	if chunks := payload["chunks"].([]map[string]interface{}); len(chunks) != webSearchResultCount {
		t.Errorf("chunks = %d, want %d", len(chunks), webSearchResultCount)
	}
}

func TestAutomatioWebSearchClientDoesNotFollowRedirects(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the redirect was followed")
	}))
	t.Cleanup(target.Close)
	redirecting := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusTemporaryRedirect))
	t.Cleanup(redirecting.Close)

	_, err := retrieveAutomatioWebSearch(t.Context(), automatioWebSearchHTTPClient, redirecting.URL, "automatio-test", "ragflow")
	if err == nil || !strings.HasPrefix(err.Error(), "automatio: status 307") {
		t.Fatalf("error = %v, want the 307 status", err)
	}
}

func TestPostWebSearchJSONSendsBearerKeyAndPayload(t *testing.T) {
	var body, contentType, authorization string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body, contentType, authorization = r.Method+" "+string(raw), r.Header.Get("Content-Type"), r.Header.Get("Authorization")
	}))
	t.Cleanup(server.Close)

	_, err := retrieveOlostepWebSearch(t.Context(), server.Client(), server.URL, "olostep-test", "What is RAGFlow?")
	if err == nil || !strings.HasPrefix(err.Error(), "olostep: decode response") {
		t.Fatalf("error = %v, want a decode error for the empty response", err)
	}
	if want := fmt.Sprintf(`POST {"limit":%d,"query":"What is RAGFlow?"}`, webSearchResultCount); body != want {
		t.Errorf("request = %s, want %s", body, want)
	}
	if contentType != "application/json" || authorization != "Bearer olostep-test" {
		t.Errorf("Content-Type = %q, Authorization = %q", contentType, authorization)
	}
}

func TestRetrieveSearchAPIWebSearchSendsBearerKeyAndUsesSnippets(t *testing.T) {
	var requestQuery url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %q, want GET", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer searchapi-test" {
			t.Errorf("Authorization = %q, want %q", got, "Bearer searchapi-test")
		}
		if got := r.Header.Get("User-Agent"); got == "" {
			t.Error("User-Agent is empty")
		}
		requestQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"search_metadata": {"id": "search_test", "status": "Success"},
			"search_parameters": {"engine": "google", "q": "What is RAGFlow?", "num": 6},
			"search_information": {"query_displayed": "What is RAGFlow?"},
			"organic_results": [
				{"position": 1, "title": "No snippet", "link": "https://example.com/empty", "snippet": " \t\n"},
				{"position": 2, "title": "RAGFlow", "link": "https://example.com/ragflow", "source": "RAGFlow", "domain": "example.com", "snippet": "An open-source RAG engine."}
			],
			"pagination": {"current": 1}
		}`))
	}))
	defer server.Close()

	result, err := retrieveSearchAPIWebSearch(t.Context(), server.Client(), server.URL, "searchapi-test", "What is RAGFlow?")
	if err != nil {
		t.Fatalf("retrieve SearchApi web search: %v", err)
	}
	if got := requestQuery.Get("engine"); got != "google" {
		t.Fatalf("engine = %q, want %q", got, "google")
	}
	if got := requestQuery.Get("q"); got != "What is RAGFlow?" {
		t.Fatalf("q = %q, want %q", got, "What is RAGFlow?")
	}
	if got := requestQuery.Get("num"); got != "6" {
		t.Fatalf("num = %q, want 6", got)
	}
	// The key travels in the header only; SearchApi also accepts it as a query
	// parameter, which would put it in access logs.
	if requestQuery.Has("api_key") {
		t.Fatal("api_key must not be sent as a query parameter")
	}
	assertWebSearchChunk(t, result, "searchapi-https://example.com/ragflow", "RAGFlow", "An open-source RAG engine.")
}

func TestRetrieveSearchAPIWebSearchRejectsErrorStatuses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error": "Invalid API key."}`))
	}))
	defer server.Close()

	if _, err := retrieveSearchAPIWebSearch(t.Context(), server.Client(), server.URL, "bad-key", "ragflow"); err == nil {
		t.Fatal("error is nil")
	}
}

func TestDecodeSearchAPIWebSearchResultsRejectsMalformedContainers(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "null response", body: `null`},
		{name: "null results", body: `{"organic_results":null}`},
		{name: "object results", body: `{"organic_results":{}}`},
		{name: "string results", body: `{"organic_results":"nope"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeSearchAPIWebSearchResults([]byte(tc.body)); err == nil {
				t.Fatal("error is nil")
			}
		})
	}
}

// A query with no organic hits still answers with the metadata sections, just
// without organic_results.
func TestDecodeSearchAPIWebSearchResultsAcceptsMissingResults(t *testing.T) {
	results, err := decodeSearchAPIWebSearchResults([]byte(`{"search_metadata": {"status": "Success"}, "search_information": {"total_results": 0}}`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %#v, want empty", results)
	}
}

func TestRetrieveSpecStreamWebSearchSendsBearerKeyAndUsesSources(t *testing.T) {
	var requestQuery url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %q, want GET", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer specstream-test" {
			t.Errorf("Authorization = %q, want %q", got, "Bearer specstream-test")
		}
		if got := r.Header.Get("User-Agent"); got == "" {
			t.Error("User-Agent is empty")
		}
		requestQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": {
				"id": "req_test",
				"kind": "fact",
				"query": "What is RAGFlow?",
				"sources": [
					{"title": "Empty snippet", "url": "https://example.com/empty", "snippet": " \t\n"},
					{"title": "RAGFlow", "url": "https://example.com/ragflow", "site": "example.com", "snippet": "An open-source RAG engine.", "cited": true}
				]
			}
		}`))
	}))
	defer server.Close()

	result, err := retrieveSpecStreamWebSearch(t.Context(), server.Client(), server.URL, "specstream-test", "What is RAGFlow?")
	if err != nil {
		t.Fatalf("retrieve SpecStream web search: %v", err)
	}
	if got := requestQuery.Get("q"); got != "What is RAGFlow?" {
		t.Fatalf("q = %q, want %q", got, "What is RAGFlow?")
	}
	if requestQuery.Has("api_key") {
		t.Fatal("api_key must not be sent as a query parameter")
	}
	assertWebSearchChunk(t, result, "specstream-https://example.com/ragflow", "RAGFlow", "An open-source RAG engine.")
}

func TestRetrieveSpecStreamWebSearchRejectsErrorStatuses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error": "Unauthorized"}`))
	}))
	defer server.Close()

	if _, err := retrieveSpecStreamWebSearch(t.Context(), server.Client(), server.URL, "bad-key", "ragflow"); err == nil {
		t.Fatal("error is nil")
	}
}

func TestDecodeSpecStreamWebSearchResultsRejectsMalformedContainers(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "null response", body: `null`},
		{name: "null sources", body: `{"sources":null}`},
		{name: "null sources in data", body: `{"data":{"sources":null}}`},
		{name: "object sources", body: `{"sources":{}}`},
		{name: "string data", body: `{"data":"nope"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeSpecStreamWebSearchResults([]byte(tc.body)); err == nil {
				t.Fatal("error is nil")
			}
		})
	}
}

func TestDecodeSpecStreamWebSearchResultsAcceptsMissingSources(t *testing.T) {
	results, err := decodeSpecStreamWebSearchResults([]byte(`{"data": {"id": "req_empty", "kind": "fact"}}`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %#v, want empty", results)
	}
}

// startWebSearchStub serves one fixed provider response and records the last
// request it received.
func startWebSearchStub(t *testing.T, status int, body string) (*httptest.Server, *http.Request) {
	t.Helper()
	received := &http.Request{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*received = *r
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server, received
}

func TestRetrieveTaplineWebSearchSendsAPIKeyHeaderAndUsesDescriptions(t *testing.T) {
	server, received := startWebSearchStub(t, http.StatusOK, `{
		"results": [
			{"title": "Empty description", "url": "https://example.com/empty", "description": " \t\n", "type": "search_result"},
			{"title": "RAGFlow", "url": "https://example.com/ragflow", "description": "An open-source RAG engine.", "type": "search_result", "source": {"name": "RAGFlow"}}
		],
		"news": [],
		"pagination": {"next_cursor": "cursor-2"}
	}`)

	payload, err := retrieveTaplineWebSearch(t.Context(), server.Client(), server.URL, "tapline-test", "What is RAGFlow?")
	if err != nil {
		t.Fatalf("retrieve Tapline web search: %v", err)
	}
	assertWebSearchChunk(t, payload, "tapline-https://example.com/ragflow", "RAGFlow", "An open-source RAG engine.")

	wantQuery := url.Values{"query": {"What is RAGFlow?"}}.Encode()
	if received.Method != http.MethodGet || received.URL.RawQuery != wantQuery {
		t.Errorf("request = %s ?%s, want GET ?%s", received.Method, received.URL.RawQuery, wantQuery)
	}
	for header, want := range map[string]string{"X-Api-Key": "tapline-test", "User-Agent": "ragflow-web-search"} {
		if got := received.Header.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
}

func TestRetrieveTaplineWebSearchAcceptsMissingResults(t *testing.T) {
	server, _ := startWebSearchStub(t, http.StatusOK, `{"news": [], "pagination": {"next_cursor": null}}`)

	payload, err := retrieveTaplineWebSearch(t.Context(), server.Client(), server.URL, "tapline-test", "ragflow")
	if err != nil {
		t.Fatalf("retrieve Tapline web search: %v", err)
	}
	if chunks := payload["chunks"].([]map[string]interface{}); len(chunks) != 0 {
		t.Fatalf("chunks = %#v, want none", chunks)
	}
}

func TestRetrieveTaplineWebSearchRejectsBadResponses(t *testing.T) {
	for name, tc := range map[string]struct {
		status  int
		body    string
		wantErr string
	}{
		"error status":   {http.StatusUnauthorized, `{"detail": "Invalid API key."}`, "tapline: HTTP status 401"},
		"null response":  {http.StatusOK, `null`, "tapline: response must be an object"},
		"null results":   {http.StatusOK, `{"results":null}`, "tapline: response field results must be an array"},
		"object results": {http.StatusOK, `{"results":{}}`, "tapline: response field results must be an array"},
		"string results": {http.StatusOK, `{"results":"nope"}`, "tapline: response field results must be an array"},
	} {
		t.Run(name, func(t *testing.T) {
			server, _ := startWebSearchStub(t, tc.status, tc.body)
			_, err := retrieveTaplineWebSearch(t.Context(), server.Client(), server.URL, "tapline-test", "ragflow")
			if err == nil || !strings.HasPrefix(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want prefix %q", err, tc.wantErr)
			}
		})
	}
}

func TestTaplineWebSearchClientDoesNotFollowRedirects(t *testing.T) {
	target, received := startWebSearchStub(t, http.StatusOK, `{"results": []}`)
	redirecting := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusFound))
	t.Cleanup(redirecting.Close)

	_, err := retrieveTaplineWebSearch(t.Context(), taplineWebSearchHTTPClient, redirecting.URL, "tapline-test", "ragflow")
	if err == nil || err.Error() != "tapline: HTTP status 302" {
		t.Fatalf("error = %v, want tapline: HTTP status 302", err)
	}
	if received.Method != "" {
		t.Fatalf("redirect target received X-API-Key %q", received.Header.Get("X-API-Key"))
	}
}

func TestRetrieveTaplineWebSearchHidesQueryInTransportErrors(t *testing.T) {
	server, _ := startWebSearchStub(t, http.StatusOK, `{}`)
	server.Close()

	_, err := retrieveTaplineWebSearch(t.Context(), taplineWebSearchHTTPClient, server.URL, "tapline-test", "private question")
	if err == nil || err.Error() != "tapline: request failed" {
		t.Fatalf("error = %v, want tapline: request failed", err)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = retrieveTaplineWebSearch(canceled, taplineWebSearchHTTPClient, server.URL, "tapline-test", "private question")
	if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "private") {
		t.Fatalf("error = %v, want a bare context.Canceled", err)
	}
}

func TestOctenWebSearchDispatchesConfiguredProvider(t *testing.T) {
	original := octenWebSearchHTTPClient
	t.Cleanup(func() { octenWebSearchHTTPClient = original })
	provider := resolveWebSearchProvider(map[string]interface{}{
		"web_search_provider": "octen", "octen_api_key": "octen-test", "tavily_api_key": "other-test",
	})

	var sent *http.Request
	var sentBody []byte
	octenWebSearchHTTPClient = &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		sent = r
		sentBody, _ = io.ReadAll(r.Body)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"code": 0, "msg": "success", "data": {"results": [
			{"title": "No highlight", "url": "https://example.com/empty", "highlight": " \t\n"},
			{"title": "RAGFlow", "url": "https://example.com/ragflow", "highlight": "An open-source RAG engine.", "authors": "RAGFlow"}
		]}, "meta": {"latency": 108}}`))}, nil
	})}

	payload, err := retrieveWebSearchWithTavily(t.Context(), provider, "What is RAGFlow?", func(context.Context, string, string) (map[string]interface{}, error) {
		return nil, errors.New("unexpected Tavily fallback")
	})
	if err != nil {
		t.Fatalf("dispatch Octen web search: %v", err)
	}
	assertWebSearchChunk(t, payload, "octen-https://example.com/ragflow", "RAGFlow", "An open-source RAG engine.")

	if got := sent.Method + " " + sent.URL.String(); got != "POST https://api.octen.ai/search" {
		t.Errorf("request = %q", got)
	}
	if auth := sent.Header.Get("Authorization"); auth != "Bearer octen-test" {
		t.Errorf("Authorization = %q", auth)
	}
	if want := `{"query":"What is RAGFlow?","count":6,"highlight":{"enable":true}}`; string(sentBody) != want {
		t.Errorf("body = %s, want %s", sentBody, want)
	}
}

// Exact messages show that the key, URL, query and response text stay out of
// the error, because callers log it. One request per case shows that the
// production client does not follow redirects.
func TestOctenWebSearchClientRedactsFailures(t *testing.T) {
	answer := func(status int, header http.Header, body string) roundTripperFunc {
		return func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body))}, nil
		}
	}
	for want, respond := range map[string]roundTripperFunc{
		"octen: HTTP status 302":           answer(http.StatusFound, http.Header{"Location": {"https://redirect.invalid/"}}, ""),
		"octen: HTTP status 401":           answer(http.StatusUnauthorized, nil, `{"code": 401, "msg": "upstream-text"}`),
		"octen: search failed (code 4031)": answer(http.StatusOK, nil, `{"code": 4031, "msg": "upstream-text"}`),
		"octen: request failed": func(r *http.Request) (*http.Response, error) {
			return nil, fmt.Errorf("dial %s with %s", r.URL, r.Header.Get("Authorization"))
		},
		"octen: context canceled": func(*http.Request) (*http.Response, error) {
			return nil, context.Canceled
		},
	} {
		requests := 0
		client := *octenWebSearchHTTPClient
		client.Transport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			requests++
			return respond(r)
		})
		_, err := retrieveOctenWebSearch(t.Context(), &client, octen.SearchEndpoint, "octen-test", "private question")
		if err == nil || err.Error() != want || requests != 1 {
			t.Errorf("error = %v after %d requests, want %q after 1", err, requests, want)
		}
	}
}

// A hit with no text is dropped rather than shipped as an empty citation.
func TestWebSearchPayloadSkipsHitsWithoutContent(t *testing.T) {
	payload := webSearchPayload("exa", []webSearchHit{
		{Title: "No text", URL: "https://example.com/empty", Content: "   "},
		{Title: "No url", URL: "", Content: "orphan text"},
		{Title: "RAGFlow", URL: "https://example.com/ragflow", Content: "  An open-source RAG engine.  "},
	})
	assertWebSearchChunk(t, payload, "exa-https://example.com/ragflow", "RAGFlow", "An open-source RAG engine.")
}
