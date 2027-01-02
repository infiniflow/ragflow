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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"ragflow/internal/agentic_rag"
	"ragflow/internal/service/octen"
	"ragflow/internal/service/youcom"
)

// Providers, endpoints and clients are listed alphabetically by provider id
// (anysearch, automatio, brave, exa, firecrawl, keirolabs, linkup, octen, olostep, parallel, perplexity,
// querit, search1api, searchapi, serply, specstream, tapline, tavily, youcom) so a new provider has exactly
// one obvious place in each list.
// Tavily's endpoint lives with its retrieval code in chat_pipeline.go, which is
// why it has no entry here.
const (
	webSearchProviderAnySearch  = "anysearch"
	webSearchProviderAutomatio  = "automatio"
	webSearchProviderBrave      = "brave"
	webSearchProviderExa        = "exa"
	webSearchProviderFirecrawl  = "firecrawl"
	webSearchProviderKeirolabs  = "keirolabs"
	webSearchProviderLinkup     = "linkup"
	webSearchProviderOcten      = "octen"
	webSearchProviderOlostep    = "olostep"
	webSearchProviderParallel   = "parallel"
	webSearchProviderPerplexity = "perplexity"
	webSearchProviderQuerit     = "querit"
	webSearchProviderSearch1API = "search1api"
	webSearchProviderSearchAPI  = "searchapi"
	webSearchProviderSerply     = "serply"
	webSearchProviderSpecStream = "specstream"
	webSearchProviderTapline    = "tapline"
	webSearchProviderTavily     = "tavily"
	webSearchProviderYouCom     = "youcom"

	anySearchWebSearchEndpoint = "https://api.anysearch.com/v1/search"
	automatioWebSearchEndpoint = "https://automatio.ai/api/v1/tools/web_search"
	braveWebSearchEndpoint     = "https://api.search.brave.com/res/v1/web/search"
	exaWebSearchEndpoint       = "https://api.exa.ai/search"
	// v2 is Firecrawl's current search shape; the v1 endpoint is deprecated.
	firecrawlWebSearchEndpoint  = "https://api.firecrawl.dev/v2/search"
	keirolabsWebSearchEndpoint  = "https://api.keirolabs.cloud/api/v2/search/lite"
	linkupWebSearchEndpoint     = "https://api.linkup.so/v1/search"
	olostepWebSearchEndpoint    = "https://api.olostep.com/v1/searches"
	parallelWebSearchEndpoint   = "https://api.parallel.ai/v1/search"
	perplexityWebSearchEndpoint = "https://api.perplexity.ai/search"
	queritWebSearchEndpoint     = "https://api.querit.ai/v1/search"
	search1apiWebSearchEndpoint = "https://api.search1api.com/search"
	searchapiWebSearchEndpoint  = "https://www.searchapi.io/api/v1/search"
	serplyWebSearchEndpoint     = "https://api.serply.io/v1/search/"
	specstreamWebSearchEndpoint = "https://api.specstream.ai/v1/web-search"
	taplineWebSearchEndpoint    = "https://api.tapline.sh/v1/brave-search/search"
	// webSearchResultCount is how many hits every provider is asked for. Six
	// keeps the web block in a prompt the size of one corpus chunk set — the
	// point is to give the model something to cite, not to mirror a full SERP.
	webSearchResultCount = 6
	// exaWebSearchMaxCharacters caps the page text Exa returns per hit: Exa
	// bills for extracted content and an uncapped page would swamp the prompt.
	exaWebSearchMaxCharacters = 2000
	// webSearchMaxResponseBytes caps how much of a provider's response body is
	// read: six hits of JSON are a few KiB, so 4 MiB is far above any legitimate
	// answer while still bounding what a misbehaving provider can make us allocate.
	webSearchMaxResponseBytes = 4 << 20
)

var (
	anySearchWebSearchHTTPClient  = &http.Client{Timeout: 30 * time.Second, CheckRedirect: refuseWebSearchRedirect}
	automatioWebSearchHTTPClient  = &http.Client{Timeout: 60 * time.Second, CheckRedirect: refuseWebSearchRedirect}
	braveWebSearchHTTPClient      = &http.Client{Timeout: 30 * time.Second}
	exaWebSearchHTTPClient        = &http.Client{Timeout: 30 * time.Second}
	firecrawlWebSearchHTTPClient  = &http.Client{Timeout: 30 * time.Second}
	keirolabsWebSearchHTTPClient  = &http.Client{Timeout: 30 * time.Second}
	linkupWebSearchHTTPClient     = &http.Client{Timeout: 30 * time.Second}
	octenWebSearchHTTPClient      = &http.Client{Timeout: 30 * time.Second, CheckRedirect: refuseWebSearchRedirect}
	olostepWebSearchHTTPClient    = &http.Client{Timeout: 30 * time.Second}
	parallelWebSearchHTTPClient   = &http.Client{Timeout: 30 * time.Second}
	perplexityWebSearchHTTPClient = &http.Client{Timeout: 30 * time.Second}
	queritWebSearchHTTPClient     = &http.Client{Timeout: 30 * time.Second}
	search1apiWebSearchHTTPClient = &http.Client{Timeout: 30 * time.Second}
	searchapiWebSearchHTTPClient  = &http.Client{Timeout: 30 * time.Second}
	serplyWebSearchHTTPClient     = &http.Client{Timeout: 30 * time.Second}
	specstreamWebSearchHTTPClient = &http.Client{Timeout: 30 * time.Second}
	taplineWebSearchHTTPClient    = &http.Client{Timeout: 30 * time.Second, CheckRedirect: refuseWebSearchRedirect}
	youComWebSearchHTTPClient     = &http.Client{Timeout: 30 * time.Second}
	// Tavily is reached from two call sites (the chat pipeline and the deep
	// researcher) and they used different timeouts; keeping one client per
	// call site preserves both while allowing connection reuse — a fresh
	// http.Client per request on a hot path shares no connections at all.
	tavilyWebSearchHTTPClient    = &http.Client{Timeout: 30 * time.Second}
	tavilyDeepResearchHTTPClient = &http.Client{Timeout: 15 * time.Second}
	errWebSearchResponseTooLarge = fmt.Errorf("response body exceeds %d bytes", webSearchMaxResponseBytes)
)

// refuseWebSearchRedirect stops at the redirect response: http.Client forwards
// custom key headers such as X-API-Key to the redirect target.
func refuseWebSearchRedirect(_ *http.Request, _ []*http.Request) error {
	return http.ErrUseLastResponse
}

type webSearchRetriever func(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error)

// webSearchProviderSpec says how to reach one provider. client points at the
// package variable so replacing that variable takes effect on the next search.
type webSearchProviderSpec struct {
	keyOptional bool
	client      **http.Client
	endpoint    string
	retrieve    webSearchRetriever
}

// webSearchProviders is the one list of supported providers. The prompt config
// key of each is its id followed by "_api_key".
//
// keyOptional marks providers usable with no key. Free tier != keyless: Exa's
// free 1,000 requests/month still requires a key on every call, so it does not
// get this carve-out.
var webSearchProviders = map[string]webSearchProviderSpec{
	// AnySearch accepts anonymous requests on the same search endpoint and
	// sends Authorization only when a key is saved.
	webSearchProviderAnySearch: {
		keyOptional: true,
		client:      &anySearchWebSearchHTTPClient,
		endpoint:    anySearchWebSearchEndpoint,
		retrieve:    retrieveAnySearchWebSearch,
	},
	webSearchProviderAutomatio: {
		client:   &automatioWebSearchHTTPClient,
		endpoint: automatioWebSearchEndpoint,
		retrieve: retrieveAutomatioWebSearch,
	},
	webSearchProviderBrave: {
		client:   &braveWebSearchHTTPClient,
		endpoint: braveWebSearchEndpoint,
		retrieve: retrieveBraveWebSearch,
	},
	webSearchProviderExa: {
		client:   &exaWebSearchHTTPClient,
		endpoint: exaWebSearchEndpoint,
		retrieve: retrieveExaWebSearch,
	},
	webSearchProviderFirecrawl: {
		client:   &firecrawlWebSearchHTTPClient,
		endpoint: firecrawlWebSearchEndpoint,
		retrieve: retrieveFirecrawlWebSearch,
	},
	webSearchProviderKeirolabs: {
		client:   &keirolabsWebSearchHTTPClient,
		endpoint: keirolabsWebSearchEndpoint,
		retrieve: retrieveKeirolabsWebSearch,
	},
	webSearchProviderLinkup: {
		client:   &linkupWebSearchHTTPClient,
		endpoint: linkupWebSearchEndpoint,
		retrieve: retrieveLinkupWebSearch,
	},
	webSearchProviderOcten: {
		client:   &octenWebSearchHTTPClient,
		endpoint: octen.SearchEndpoint,
		retrieve: retrieveOctenWebSearch,
	},
	webSearchProviderOlostep: {
		client:   &olostepWebSearchHTTPClient,
		endpoint: olostepWebSearchEndpoint,
		retrieve: retrieveOlostepWebSearch,
	},
	webSearchProviderParallel: {
		client:   &parallelWebSearchHTTPClient,
		endpoint: parallelWebSearchEndpoint,
		retrieve: retrieveParallelWebSearch,
	},
	webSearchProviderPerplexity: {
		client:   &perplexityWebSearchHTTPClient,
		endpoint: perplexityWebSearchEndpoint,
		retrieve: retrievePerplexityWebSearch,
	},
	webSearchProviderQuerit: {
		client:   &queritWebSearchHTTPClient,
		endpoint: queritWebSearchEndpoint,
		retrieve: retrieveQueritWebSearch,
	},
	webSearchProviderSearch1API: {
		client:   &search1apiWebSearchHTTPClient,
		endpoint: search1apiWebSearchEndpoint,
		retrieve: retrieveSearch1APIWebSearch,
	},
	webSearchProviderSearchAPI: {
		client:   &searchapiWebSearchHTTPClient,
		endpoint: searchapiWebSearchEndpoint,
		retrieve: retrieveSearchAPIWebSearch,
	},
	webSearchProviderSerply: {
		client:   &serplyWebSearchHTTPClient,
		endpoint: serplyWebSearchEndpoint,
		retrieve: retrieveSerplyWebSearch,
	},
	webSearchProviderSpecStream: {
		client:   &specstreamWebSearchHTTPClient,
		endpoint: specstreamWebSearchEndpoint,
		retrieve: retrieveSpecStreamWebSearch,
	},
	webSearchProviderTapline: {
		client:   &taplineWebSearchHTTPClient,
		endpoint: taplineWebSearchEndpoint,
		retrieve: retrieveTaplineWebSearch,
	},
	// Tavily has no retrieve func: retrieveWebSearchWithTavily calls the one its
	// caller passes in.
	webSearchProviderTavily: {},
	// You.com serves a dedicated keyless endpoint (a different path, same
	// response shape, rate limited per source IP, and it rejects an X-API-Key
	// header; see youcom.EndpointFor). A key moves to the keyed endpoint and
	// lifts the limit.
	webSearchProviderYouCom: {
		keyOptional: true,
		client:      &youComWebSearchHTTPClient,
		retrieve: func(ctx context.Context, client *http.Client, _ string, apiKey, query string) (map[string]interface{}, error) {
			return retrieveYouComWebSearch(ctx, client, youcom.EndpointFor(apiKey), apiKey, query)
		},
	},
}

type webSearchProviderConfig struct {
	Provider string
	APIKey   string
}

func resolveWebSearchProvider(promptConfig map[string]interface{}) *webSearchProviderConfig {
	if promptConfig == nil {
		return nil
	}

	provider := webSearchProviderTavily
	if configuredProvider, exists := promptConfig["web_search_provider"]; exists {
		var ok bool
		provider, ok = configuredProvider.(string)
		if !ok {
			return nil
		}
	}

	spec, supported := webSearchProviders[provider]
	if !supported {
		return nil
	}

	apiKey, _ := promptConfig[provider+"_api_key"].(string)
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" && !spec.keyOptional {
		return nil
	}
	return &webSearchProviderConfig{
		Provider: provider,
		APIKey:   apiKey,
	}
}

// retrieveWebSearch dispatches one query to the configured provider for the chat
// pipeline.
func (s *ChatPipelineService) retrieveWebSearch(
	ctx context.Context,
	provider *webSearchProviderConfig,
	question string,
) (map[string]interface{}, error) {
	return retrieveWebSearchWithTavily(ctx, provider, question, s.tavilyRetrieve)
}

// retrieveWebSearch dispatches one query to the configured provider for the deep
// researcher.
func (dr *DeepResearcher) retrieveWebSearch(
	ctx context.Context,
	provider *webSearchProviderConfig,
	query string,
) (map[string]interface{}, error) {
	return retrieveWebSearchWithTavily(ctx, provider, query, dr.tavilyRetrieve)
}

// retrieveWebSearchWithTavily dispatches one web-search query to the configured
// provider. The chat pipeline and the deep researcher share it: the only difference
// between their former near-identical copies was which tavilyRetrieve receiver they
// called, and Tavily is the one provider implemented outside this file, so that call
// is the parameter.
func retrieveWebSearchWithTavily(
	ctx context.Context,
	provider *webSearchProviderConfig,
	question string,
	tavilyRetrieve func(context.Context, string, string) (map[string]interface{}, error),
) (map[string]interface{}, error) {
	if provider == nil {
		return nil, fmt.Errorf("web search provider is not configured")
	}
	if provider.Provider == webSearchProviderTavily {
		return tavilyRetrieve(ctx, provider.APIKey, question)
	}
	spec, supported := webSearchProviders[provider.Provider]
	if !supported {
		return nil, fmt.Errorf("unsupported web search provider %q", provider.Provider)
	}
	return spec.retrieve(ctx, *spec.client, spec.endpoint, provider.APIKey, question)
}

// webSearchHit is what every provider's response collapses into: the three
// fields a model can quote and cite.
type webSearchHit struct {
	Title   string
	URL     string
	Content string
}

// webSearchPayload turns web hits into the {chunks, doc_aggs} map retrieval
// expects — the same shape a corpus chunk would have had, because everything
// downstream (the prompt, the citation markers, the reference payload) only
// knows that shape. A web hit has no knowledge base, no positions and no
// embedding, and its "document" is the URL itself; idPrefix keeps chunk_id and
// doc_id scoped per provider so two providers cannot collide on one URL.
//
// Hits with no usable text are dropped: a result the model cannot quote is
// noise in the context and a citation it cannot defend.
func webSearchPayload(idPrefix string, hits []webSearchHit) map[string]interface{} {
	chunks := make([]map[string]interface{}, 0, len(hits))
	docAggs := make([]interface{}, 0, len(hits))
	for _, hit := range hits {
		content := strings.TrimSpace(hit.Content)
		if content == "" || hit.URL == "" {
			continue
		}
		// The cap lives HERE, after the filter: a provider's hit list can carry
		// unusable entries (You.com merges web and news results), and stopping the
		// collection loop on a raw count would skip the usable hits behind them.
		if len(chunks) >= webSearchResultCount {
			break
		}
		chunkID := idPrefix + "-" + hit.URL
		chunks = append(chunks, map[string]interface{}{
			"chunk_id":            chunkID,
			"content_ltks":        tokenizeText(content),
			"content_with_weight": content,
			"doc_id":              chunkID,
			"docnm_kwd":           hit.Title,
			"kb_id":               []interface{}{},
			"important_kwd":       []interface{}{},
			"image_id":            "",
			"similarity":          float64(1),
			"vector_similarity":   float64(1),
			"term_similarity":     float64(0),
			"vector":              []float64{},
			"positions":           []interface{}{},
			"url":                 hit.URL,
		})
		docAggs = append(docAggs, map[string]interface{}{
			"doc_name": hit.Title,
			"doc_id":   chunkID,
			"count":    1,
			"url":      hit.URL,
		})
	}
	return map[string]interface{}{
		"chunks":   chunks,
		"doc_aggs": docAggs,
	}
}

// buildWebSearchPayload maps one provider's results to hits and builds the
// retrieval payload from them.
func buildWebSearchPayload[T any](provider string, results []T, buildHit func(T) webSearchHit) map[string]interface{} {
	hits := make([]webSearchHit, 0, len(results))
	for _, result := range results {
		hits = append(hits, buildHit(result))
	}
	return webSearchPayload(provider, hits)
}

func decodeWebSearchEnvelope(responseBody []byte, provider string) (map[string]json.RawMessage, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(responseBody, &envelope); err != nil {
		return nil, fmt.Errorf("%s: decode response: %w", provider, err)
	}
	if envelope == nil {
		return nil, fmt.Errorf("%s: response must be an object", provider)
	}
	return envelope, nil
}

// decodeWebSearchResultsField reads the result list at field. A missing field
// means no hits; null or a non-array is an error.
func decodeWebSearchResultsField[T any](envelope map[string]json.RawMessage, provider, field string) ([]T, error) {
	fieldValue, exists := envelope[field]
	if !exists {
		return []T{}, nil
	}
	if strings.TrimSpace(string(fieldValue)) == "null" {
		return nil, fmt.Errorf("%s: response field %s must be an array", provider, field)
	}
	var results []T
	if err := json.Unmarshal(fieldValue, &results); err != nil {
		return nil, fmt.Errorf("%s: response field %s must be an array: %w", provider, field, err)
	}
	return results, nil
}

func decodeWebSearchResults[T any](responseBody []byte, provider, field string) ([]T, error) {
	envelope, err := decodeWebSearchEnvelope(responseBody, provider)
	if err != nil {
		return nil, err
	}
	return decodeWebSearchResultsField[T](envelope, provider, field)
}

type webSearchHTTPStatusError int

func (e webSearchHTTPStatusError) Error() string {
	return fmt.Sprintf("status %d", int(e))
}

// redactWebSearchError reduces a webSearchRequest failure to a safe category or
// code: transport errors may contain credentials or request data, and callers
// log what they receive.
func redactWebSearchError(provider string, err error) error {
	var status webSearchHTTPStatusError
	var networkError net.Error
	switch {
	case errors.As(err, &status):
		return fmt.Errorf("%s: HTTP status %d", provider, int(status))
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("%s: %w", provider, context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s: %w", provider, context.DeadlineExceeded)
	case errors.As(err, &networkError) && networkError.Timeout():
		return fmt.Errorf("%s: request timed out", provider)
	case errors.Is(err, errWebSearchResponseTooLarge):
		return fmt.Errorf("%s: %w", provider, errWebSearchResponseTooLarge)
	default:
		return fmt.Errorf("%s: request failed", provider)
	}
}

type webSearchResponseObserver func(status int, headers http.Header, body []byte)

// webSearchRequest performs one provider call and returns the response body.
// Providers differ only in method, headers and body; the shared helper bounds
// response size and reports failures for callers to handle.
func webSearchRequest(
	ctx context.Context,
	client *http.Client,
	method string,
	endpoint string,
	headers map[string]string,
	body io.Reader,
	observers ...webSearchResponseObserver,
) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, fmt.Errorf("new request: %w", err)
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("do request: %w", err)
	}
	defer response.Body.Close()

	failed := response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices
	if failed {
		for _, observe := range observers {
			if observe != nil {
				observe(response.StatusCode, response.Header, nil)
			}
		}
		return nil, webSearchHTTPStatusError(response.StatusCode)
	}
	// Cap the body: a misbehaving or compromised provider must not be able to make
	// the server allocate an unbounded buffer. webSearchMaxResponseBytes is far above
	// the largest legitimate response (six hits, and Exa's excerpts are capped at
	// 2000 characters each), and exceeding it is an error rather than a silent
	// truncation that would surface later as an unparseable JSON body.
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, webSearchMaxResponseBytes+1))
	observedBody := responseBody
	if err != nil || len(responseBody) > webSearchMaxResponseBytes {
		observedBody = nil
	}
	for _, observe := range observers {
		if observe != nil {
			observe(response.StatusCode, response.Header, observedBody)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if len(responseBody) > webSearchMaxResponseBytes {
		return nil, errWebSearchResponseTooLarge
	}
	return responseBody, nil
}

// postWebSearchJSON sends payload as JSON with a Bearer key, the request most
// providers share, and returns the response body.
func postWebSearchJSON(
	ctx context.Context,
	client *http.Client,
	provider string,
	endpoint string,
	apiKey string,
	payload map[string]interface{},
) ([]byte, error) {
	requestBody, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%s: marshal request: %w", provider, err)
	}
	responseBody, err := webSearchRequest(ctx, client, http.MethodPost, endpoint, map[string]string{
		"Accept":        "application/json",
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + apiKey,
	}, bytes.NewReader(requestBody))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", provider, err)
	}
	return responseBody, nil
}

// --- AnySearch --------------------------------------------------------------

type anySearchWebSearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Content string `json:"content"`
	Snippet string `json:"snippet"`
}

func retrieveAnySearchWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	requestBody, err := json.Marshal(map[string]interface{}{
		"query":       query,
		"max_results": webSearchResultCount,
	})
	if err != nil {
		return nil, fmt.Errorf("anysearch: marshal request failed")
	}
	headers := map[string]string{
		"Accept":       "application/json",
		"Content-Type": "application/json",
	}
	key := strings.TrimSpace(apiKey)
	if key != "" {
		headers["Authorization"] = "Bearer " + key
	}
	diagnostic := anySearchWebSearchDiagnostic{key: key, query: strings.TrimSpace(query)}
	responseBody, err := webSearchRequest(ctx, client, http.MethodPost, endpoint, headers, bytes.NewReader(requestBody), diagnostic.observe)
	if err != nil {
		safeErr := redactWebSearchError("anysearch", err)
		var status webSearchHTTPStatusError
		if errors.As(err, &status) {
			return nil, diagnostic.withRequestID(safeErr)
		}
		return nil, safeErr
	}
	results, err := decodeAnySearchWebSearchResults(responseBody)
	if err != nil {
		return nil, diagnostic.withRequestID(err)
	}
	hits := make([]webSearchHit, 0, len(results))
	for _, result := range results {
		if hit, ok := anySearchChatHit(result); ok {
			hits = append(hits, hit)
		}
	}
	return webSearchPayload("anysearch", hits), nil
}

func anySearchChatHit(result anySearchWebSearchResult) (webSearchHit, bool) {
	rawURL := strings.TrimSpace(result.URL)
	parsed, err := url.ParseRequestURI(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		return webSearchHit{}, false
	}
	content := strings.TrimSpace(result.Content)
	if content == "" {
		content = strings.TrimSpace(result.Snippet)
	}
	return webSearchHit{Title: result.Title, URL: rawURL, Content: content}, content != ""
}

func decodeAnySearchWebSearchResults(responseBody []byte) ([]anySearchWebSearchResult, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(responseBody, &envelope); err != nil || envelope == nil {
		return nil, fmt.Errorf("anysearch: response must be a JSON object")
	}
	var code *int
	if err := json.Unmarshal(envelope["code"], &code); err != nil || code == nil {
		return nil, fmt.Errorf("anysearch: response code must be an integer")
	}
	if *code != 0 {
		return nil, fmt.Errorf("anysearch: business code %d", *code)
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(envelope["data"], &data); err != nil || data == nil {
		return nil, fmt.Errorf("anysearch: response data must be an object")
	}
	var decoded []*anySearchWebSearchResult
	if err := json.Unmarshal(data["results"], &decoded); err != nil || decoded == nil {
		return nil, fmt.Errorf("anysearch: response data.results must be an array of objects with string fields")
	}
	results := make([]anySearchWebSearchResult, 0, len(decoded))
	for _, result := range decoded {
		if result == nil {
			return nil, fmt.Errorf("anysearch: response result must be an object")
		}
		results = append(results, *result)
	}
	return results, nil
}

// --- Automatio --------------------------------------------------------------

type automatioWebSearchResult struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Description string `json:"description"`
}

// retrieveAutomatioWebSearch sends only the query: the API has no count
// parameter, and webSearchPayload keeps the first webSearchResultCount hits.
func retrieveAutomatioWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	payload := map[string]interface{}{"query": query}
	responseBody, err := postWebSearchJSON(ctx, client, "automatio", endpoint, apiKey, payload)
	if err != nil {
		return nil, err
	}
	envelope, err := decodeWebSearchEnvelope(responseBody, "automatio")
	if err != nil {
		return nil, err
	}
	if string(envelope["success"]) != "true" {
		return nil, errors.New("automatio: the search did not succeed")
	}
	results, err := decodeWebSearchResults[automatioWebSearchResult](envelope["data"], "automatio", "results")
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("automatio", results, func(result automatioWebSearchResult) webSearchHit {
		return webSearchHit{Title: result.Title, URL: result.URL, Content: result.Description}
	}), nil
}

// --- Brave Search -----------------------------------------------------------

type braveWebSearchResult struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

type braveWebSearchResponse struct {
	Web struct {
		Results []braveWebSearchResult `json:"results"`
	} `json:"web"`
}

func decodeBraveWebSearchResults(responseBody []byte) ([]braveWebSearchResult, error) {
	var decoded braveWebSearchResponse
	if err := json.Unmarshal(responseBody, &decoded); err != nil {
		return nil, fmt.Errorf("brave: decode response: %w", err)
	}
	return decoded.Web.Results, nil
}

func retrieveBraveWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	parameters := url.Values{}
	parameters.Set("q", query)
	parameters.Set("count", strconv.Itoa(webSearchResultCount))

	responseBody, err := webSearchRequest(ctx, client, http.MethodGet,
		endpoint+"?"+parameters.Encode(), map[string]string{
			"Accept":               "application/json",
			"X-Subscription-Token": apiKey,
		}, nil)
	if err != nil {
		return nil, fmt.Errorf("brave: %w", err)
	}
	results, err := decodeBraveWebSearchResults(responseBody)
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("brave", results, func(result braveWebSearchResult) webSearchHit {
		return webSearchHit{
			Title:   result.Title,
			URL:     result.URL,
			Content: result.Description,
		}
	}), nil
}

// --- Exa --------------------------------------------------------------------

type exaWebSearchResult struct {
	Title      string   `json:"title"`
	URL        string   `json:"url"`
	Text       string   `json:"text"`
	Summary    string   `json:"summary"`
	Highlights []string `json:"highlights"`
}

func decodeExaWebSearchResults(responseBody []byte) ([]exaWebSearchResult, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(responseBody, &envelope); err != nil {
		return nil, fmt.Errorf("exa: decode response: %w", err)
	}
	if envelope == nil {
		return nil, fmt.Errorf("exa: response must be an object")
	}

	resultsValue, exists := envelope["results"]
	if !exists || strings.TrimSpace(string(resultsValue)) == "null" {
		return []exaWebSearchResult{}, nil
	}
	var results []exaWebSearchResult
	if err := json.Unmarshal(resultsValue, &results); err != nil {
		return nil, fmt.Errorf("exa: response field results must be an array: %w", err)
	}
	return results, nil
}

// exaContent prefers the page text Exa extracted, then its summary, then the
// matched highlights — whichever the response actually carries.
func exaContent(result exaWebSearchResult) string {
	if text := strings.TrimSpace(result.Text); text != "" {
		return text
	}
	if summary := strings.TrimSpace(result.Summary); summary != "" {
		return summary
	}
	passages := make([]string, 0, len(result.Highlights))
	for _, highlight := range result.Highlights {
		if strings.TrimSpace(highlight) != "" {
			passages = append(passages, highlight)
		}
	}
	return strings.Join(passages, "\n")
}

func retrieveExaWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	requestBody, err := json.Marshal(map[string]interface{}{
		"query":      query,
		"numResults": webSearchResultCount,
		// Cap the extracted text: a full page would blow the web block of the
		// prompt, and the model only needs enough to quote.
		"contents": map[string]interface{}{
			"text": map[string]interface{}{"maxCharacters": exaWebSearchMaxCharacters},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("exa: marshal request: %w", err)
	}

	// Exa authenticates every request, including on its free tier — there is no
	// unauthenticated search path, so the header is unconditional here.
	responseBody, err := webSearchRequest(ctx, client, http.MethodPost, endpoint, map[string]string{
		"Accept":       "application/json",
		"Content-Type": "application/json",
		"x-api-key":    apiKey,
	}, bytes.NewReader(requestBody))
	if err != nil {
		return nil, fmt.Errorf("exa: %w", err)
	}
	results, err := decodeExaWebSearchResults(responseBody)
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("exa", results, func(result exaWebSearchResult) webSearchHit {
		return webSearchHit{
			Title:   result.Title,
			URL:     result.URL,
			Content: exaContent(result),
		}
	}), nil
}

// --- Firecrawl --------------------------------------------------------------

type firecrawlWebSearchResult struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Markdown    string `json:"markdown"`
}

type firecrawlWebSearchResponse struct {
	Data struct {
		Web []firecrawlWebSearchResult `json:"web"`
	} `json:"data"`
}

func decodeFirecrawlWebSearchResults(responseBody []byte) ([]firecrawlWebSearchResult, error) {
	var decoded firecrawlWebSearchResponse
	if err := json.Unmarshal(responseBody, &decoded); err != nil {
		return nil, fmt.Errorf("firecrawl: decode response: %w", err)
	}
	return decoded.Data.Web, nil
}

// firecrawlContent prefers the snippet the search already returned. Markdown is
// only present when the caller asked the endpoint to scrape the hits, which
// costs extra credits per result — this integration does not.
func firecrawlContent(result firecrawlWebSearchResult) string {
	if description := strings.TrimSpace(result.Description); description != "" {
		return description
	}
	return strings.TrimSpace(result.Markdown)
}

func retrieveFirecrawlWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	responseBody, err := postWebSearchJSON(ctx, client, "firecrawl", endpoint, apiKey, map[string]interface{}{
		"query": query,
		"limit": webSearchResultCount,
	})
	if err != nil {
		return nil, err
	}
	results, err := decodeFirecrawlWebSearchResults(responseBody)
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("firecrawl", results, func(result firecrawlWebSearchResult) webSearchHit {
		return webSearchHit{
			Title:   result.Title,
			URL:     result.URL,
			Content: firecrawlContent(result),
		}
	}), nil
}

// --- Keirolabs --------------------------------------------------------------

type keirolabsWebSearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

func retrieveKeirolabsWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	requestBody, err := json.Marshal(map[string]interface{}{
		"query":      query,
		"maxResults": webSearchResultCount,
	})
	if err != nil {
		return nil, fmt.Errorf("keirolabs: marshal request: %w", err)
	}

	responseBody, err := webSearchRequest(ctx, client, http.MethodPost, endpoint, map[string]string{
		"Accept":        "application/json",
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + apiKey,
		"User-Agent":    "ragflow-web-search",
	}, bytes.NewReader(requestBody))
	if err != nil {
		return nil, fmt.Errorf("keirolabs: %w", err)
	}
	results, err := decodeKeirolabsWebSearchResults(responseBody)
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("keirolabs", results, func(result keirolabsWebSearchResult) webSearchHit {
		return webSearchHit{
			Title:   result.Title,
			URL:     result.URL,
			Content: result.Snippet,
		}
	}), nil
}

func decodeKeirolabsWebSearchResults(responseBody []byte) ([]keirolabsWebSearchResult, error) {
	return decodeWebSearchResults[keirolabsWebSearchResult](responseBody, "keirolabs", "results")
}

// --- Linkup -----------------------------------------------------------------

type linkupWebSearchResult struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Content string `json:"content"`
}

func decodeLinkupWebSearchResults(responseBody []byte) ([]linkupWebSearchResult, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(responseBody, &envelope); err != nil {
		return nil, fmt.Errorf("linkup: decode response: %w", err)
	}
	if envelope == nil {
		return nil, fmt.Errorf("linkup: response must be an object")
	}

	resultsValue, exists := envelope["results"]
	if !exists || strings.TrimSpace(string(resultsValue)) == "null" {
		return []linkupWebSearchResult{}, nil
	}
	var results []linkupWebSearchResult
	if err := json.Unmarshal(resultsValue, &results); err != nil {
		return nil, fmt.Errorf("linkup: response field results must be an array: %w", err)
	}
	return results, nil
}

func retrieveLinkupWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	responseBody, err := postWebSearchJSON(ctx, client, "linkup", endpoint, apiKey, map[string]interface{}{
		"q":          query,
		"depth":      "standard",
		"outputType": "searchResults",
	})
	if err != nil {
		return nil, err
	}
	results, err := decodeLinkupWebSearchResults(responseBody)
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("linkup", results, func(result linkupWebSearchResult) webSearchHit {
		return webSearchHit{
			Title:   result.Name,
			URL:     result.URL,
			Content: result.Content,
		}
	}), nil
}

// --- Octen ------------------------------------------------------------------

// octenFetcher adapts the shared request helper to the octen leaf package and
// keeps the key, URL and query out of the errors callers log.
func octenFetcher(client *http.Client) octen.Fetcher {
	return func(ctx context.Context, endpoint string, headers map[string]string, body []byte) ([]byte, error) {
		responseBody, err := webSearchRequest(ctx, client, http.MethodPost, endpoint, headers, bytes.NewReader(body))
		if err != nil {
			return nil, redactWebSearchError("octen", err)
		}
		return responseBody, nil
	}
}

func retrieveOctenWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	results, err := octen.Search(ctx, octenFetcher(client), octen.Request{
		Endpoint: endpoint,
		APIKey:   apiKey,
		Query:    query,
		Count:    webSearchResultCount,
	})
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("octen", results, func(result octen.Result) webSearchHit {
		return webSearchHit{Title: result.Title, URL: result.URL, Content: result.Highlight}
	}), nil
}

// --- Olostep ----------------------------------------------------------------

type olostepWebSearchLink struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Description string `json:"description"`
}

func retrieveOlostepWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	payload := map[string]interface{}{"query": query, "limit": webSearchResultCount}
	responseBody, err := postWebSearchJSON(ctx, client, "olostep", endpoint, apiKey, payload)
	if err != nil {
		return nil, err
	}
	envelope, err := decodeWebSearchEnvelope(responseBody, "olostep")
	if err != nil {
		return nil, err
	}
	// The hits are in result.links; a response with no result has none.
	result, exists := envelope["result"]
	if !exists {
		return webSearchPayload("olostep", nil), nil
	}
	links, err := decodeWebSearchResults[olostepWebSearchLink](result, "olostep", "links")
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("olostep", links, func(link olostepWebSearchLink) webSearchHit {
		return webSearchHit{Title: link.Title, URL: link.URL, Content: link.Description}
	}), nil
}

// --- Parallel ---------------------------------------------------------------

type parallelWebSearchResult struct {
	URL      string   `json:"url"`
	Title    string   `json:"title"`
	Excerpts []string `json:"excerpts"`
}

func decodeParallelWebSearchResults(responseBody []byte) ([]parallelWebSearchResult, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(responseBody, &envelope); err != nil {
		return nil, fmt.Errorf("parallel: decode response: %w", err)
	}
	if envelope == nil {
		return nil, fmt.Errorf("parallel: response must be an object")
	}

	resultsValue, exists := envelope["results"]
	if !exists || strings.TrimSpace(string(resultsValue)) == "null" {
		return []parallelWebSearchResult{}, nil
	}
	var results []parallelWebSearchResult
	if err := json.Unmarshal(resultsValue, &results); err != nil {
		return nil, fmt.Errorf("parallel: response field results must be an array: %w", err)
	}
	return results, nil
}

// parallelContent joins the excerpts Parallel extracted for a page. It returns
// nothing when a result carries no passage at all — such a hit gives the model
// a URL to cite but no text to quote.
func parallelContent(result parallelWebSearchResult) string {
	passages := make([]string, 0, len(result.Excerpts))
	for _, excerpt := range result.Excerpts {
		if strings.TrimSpace(excerpt) != "" {
			passages = append(passages, excerpt)
		}
	}
	return strings.Join(passages, "\n")
}

func retrieveParallelWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	// search_queries carries the literal terms; objective is the same question
	// in natural language and steers which of the matched pages come back.
	requestBody, err := json.Marshal(map[string]interface{}{
		"search_queries": []string{query},
		"objective":      query,
	})
	if err != nil {
		return nil, fmt.Errorf("parallel: marshal request: %w", err)
	}

	responseBody, err := webSearchRequest(ctx, client, http.MethodPost, endpoint, map[string]string{
		"Accept":       "application/json",
		"Content-Type": "application/json",
		"x-api-key":    apiKey,
	}, bytes.NewReader(requestBody))
	if err != nil {
		return nil, fmt.Errorf("parallel: %w", err)
	}
	results, err := decodeParallelWebSearchResults(responseBody)
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("parallel", results, func(result parallelWebSearchResult) webSearchHit {
		return webSearchHit{
			Title:   result.Title,
			URL:     result.URL,
			Content: parallelContent(result),
		}
	}), nil
}

// --- Perplexity -------------------------------------------------------------

type perplexityWebSearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

func retrievePerplexityWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	// "web" is the Perplexity Search API's default ranking; it is sent
	// explicitly so the request shape does not depend on a server-side default.
	requestBody, _ := json.Marshal(map[string]interface{}{
		"query":       query,
		"max_results": webSearchResultCount,
		"search_type": "web",
	})

	responseBody, err := webSearchRequest(ctx, client, http.MethodPost, endpoint, map[string]string{
		"Accept":        "application/json",
		"Authorization": "Bearer " + apiKey,
		"Content-Type":  "application/json",
		// Perplexity asks integrations to identify themselves so API usage can be
		// attributed to the calling product.
		"User-Agent":         "ragflow-web-search",
		"X-Pplx-Integration": "ragflow",
	}, bytes.NewReader(requestBody))
	if err != nil {
		return nil, perplexityWebSearchError(err)
	}
	results, err := decodePerplexityWebSearchResults(responseBody)
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("perplexity", results, func(result perplexityWebSearchResult) webSearchHit {
		return webSearchHit{
			Title:   result.Title,
			URL:     result.URL,
			Content: result.Snippet,
		}
	}), nil
}

// perplexityWebSearchError maps a webSearchRequest failure to a fixed message
// that names the next step and never includes the endpoint, headers, or body.
func perplexityWebSearchError(err error) error {
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("perplexity: search canceled; run the query again to retry: %w", context.Canceled)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("perplexity: search timed out; retry: %w", context.DeadlineExceeded)
	}
	var status webSearchHTTPStatusError
	if errors.As(err, &status) {
		switch int(status) {
		case http.StatusUnauthorized:
			return fmt.Errorf("perplexity: authentication failed (401); update the API key")
		case http.StatusUnprocessableEntity:
			return fmt.Errorf("perplexity: request rejected (422); check the query and request parameters")
		case http.StatusTooManyRequests:
			return fmt.Errorf("perplexity: rate limited (429); retry later")
		default:
			return fmt.Errorf("perplexity: request failed (HTTP %d); check the API status and request settings before retrying", int(status))
		}
	}
	return fmt.Errorf("perplexity: search request failed; verify the API key and network access, then retry")
}

// Dates are ignored because webSearchHit has no date fields.
func decodePerplexityWebSearchResults(responseBody []byte) ([]perplexityWebSearchResult, error) {
	return decodeWebSearchResults[perplexityWebSearchResult](responseBody, "perplexity", "results")
}

type queritWebSearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

func retrieveQueritWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	responseBody, err := postWebSearchJSON(ctx, client, "querit", endpoint, apiKey, map[string]interface{}{
		"query":        query,
		"count":        webSearchResultCount,
		"chunksPerDoc": 1,
	})
	if err != nil {
		return nil, err
	}
	results, err := decodeQueritWebSearchResults(responseBody)
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("querit", results, func(result queritWebSearchResult) webSearchHit {
		return webSearchHit{
			Title:   result.Title,
			URL:     result.URL,
			Content: result.Snippet,
		}
	}), nil
}

func decodeQueritWebSearchResults(responseBody []byte) ([]queritWebSearchResult, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(responseBody, &envelope); err != nil {
		return nil, fmt.Errorf("querit: decode response: %w", err)
	}
	if envelope == nil {
		return nil, fmt.Errorf("querit: response must be an object")
	}

	resultsValue, exists := envelope["results"]
	if !exists {
		return []queritWebSearchResult{}, nil
	}
	if strings.TrimSpace(string(resultsValue)) == "null" {
		return nil, fmt.Errorf("querit: response field results must be an object")
	}

	var resultsContainer map[string]json.RawMessage
	if err := json.Unmarshal(resultsValue, &resultsContainer); err != nil {
		return nil, fmt.Errorf("querit: response field results must be an object: %w", err)
	}
	resultValue, exists := resultsContainer["result"]
	if !exists {
		return []queritWebSearchResult{}, nil
	}
	if strings.TrimSpace(string(resultValue)) == "null" {
		return nil, fmt.Errorf("querit: response field results.result must be an array")
	}

	var results []queritWebSearchResult
	if err := json.Unmarshal(resultValue, &results); err != nil {
		return nil, fmt.Errorf("querit: response field results.result must be an array: %w", err)
	}
	return results, nil
}

type search1apiWebSearchResult struct {
	Title   string `json:"title"`
	Link    string `json:"link"`
	Snippet string `json:"snippet"`
}

func retrieveSearch1APIWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	responseBody, err := postWebSearchJSON(ctx, client, "search1api", endpoint, apiKey, map[string]interface{}{
		"query":       query,
		"max_results": webSearchResultCount,
	})
	if err != nil {
		return nil, err
	}
	results, err := decodeSearch1APIWebSearchResults(responseBody)
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("search1api", results, func(result search1apiWebSearchResult) webSearchHit {
		return webSearchHit{
			Title:   result.Title,
			URL:     result.Link,
			Content: result.Snippet,
		}
	}), nil
}

func decodeSearch1APIWebSearchResults(responseBody []byte) ([]search1apiWebSearchResult, error) {
	return decodeWebSearchResults[search1apiWebSearchResult](responseBody, "search1api", "results")
}

type searchapiWebSearchResult struct {
	Title   string `json:"title"`
	Link    string `json:"link"`
	Snippet string `json:"snippet"`
}

func retrieveSearchAPIWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	parameters := url.Values{}
	// SearchApi fronts several engines behind one endpoint; google is the web
	// search one, and the parameter is mandatory.
	parameters.Set("engine", "google")
	parameters.Set("q", query)
	parameters.Set("num", strconv.Itoa(webSearchResultCount))

	responseBody, err := webSearchRequest(ctx, client, http.MethodGet,
		endpoint+"?"+parameters.Encode(), map[string]string{
			"Accept":        "application/json",
			"Authorization": "Bearer " + apiKey,
			"User-Agent":    "ragflow-web-search",
		}, nil)
	if err != nil {
		return nil, fmt.Errorf("searchapi: %w", err)
	}
	results, err := decodeSearchAPIWebSearchResults(responseBody)
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("searchapi", results, func(result searchapiWebSearchResult) webSearchHit {
		return webSearchHit{
			Title:   result.Title,
			URL:     result.Link,
			Content: result.Snippet,
		}
	}), nil
}

// decodeSearchAPIWebSearchResults reads the organic hits. The response also
// carries knowledge graph, answer box and ads sections; only organic_results is
// a plain list of pages with a snippet the model can quote.
func decodeSearchAPIWebSearchResults(responseBody []byte) ([]searchapiWebSearchResult, error) {
	return decodeWebSearchResults[searchapiWebSearchResult](responseBody, "searchapi", "organic_results")
}

type serplyWebSearchResult struct {
	Title       string `json:"title"`
	Link        string `json:"link"`
	Description string `json:"description"`
}

func retrieveSerplyWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	parameters := url.Values{}
	parameters.Set("q", query)
	parameters.Set("num", strconv.Itoa(webSearchResultCount))

	// Serply sits behind Cloudflare, which rejects requests without an
	// explicit User-Agent, so always send one.
	responseBody, err := webSearchRequest(ctx, client, http.MethodGet,
		endpoint+"?"+parameters.Encode(), map[string]string{
			"Accept":     "application/json",
			"X-Api-Key":  apiKey,
			"User-Agent": "ragflow-web-search",
		}, nil)
	if err != nil {
		return nil, fmt.Errorf("serply: %w", err)
	}
	results, err := decodeSerplyWebSearchResults(responseBody)
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("serply", results, func(result serplyWebSearchResult) webSearchHit {
		return webSearchHit{
			Title:   result.Title,
			URL:     result.Link,
			Content: result.Description,
		}
	}), nil
}

func decodeSerplyWebSearchResults(responseBody []byte) ([]serplyWebSearchResult, error) {
	return decodeWebSearchResults[serplyWebSearchResult](responseBody, "serply", "results")
}

type specstreamWebSearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

func retrieveSpecStreamWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	parameters := url.Values{}
	parameters.Set("q", query)

	responseBody, err := webSearchRequest(ctx, client, http.MethodGet,
		endpoint+"?"+parameters.Encode(), map[string]string{
			"Accept":        "application/json",
			"Authorization": "Bearer " + apiKey,
			"User-Agent":    "ragflow-web-search",
		}, nil)
	if err != nil {
		return nil, fmt.Errorf("specstream: %w", err)
	}
	results, err := decodeSpecStreamWebSearchResults(responseBody)
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("specstream", results, func(result specstreamWebSearchResult) webSearchHit {
		return webSearchHit{
			Title:   result.Title,
			URL:     result.URL,
			Content: result.Snippet,
		}
	}), nil
}

// decodeSpecStreamWebSearchResults reads the ranked sources list from the
// SpecStream /v1/web-search response (either top-level or inside the API's
// "data" envelope).
func decodeSpecStreamWebSearchResults(responseBody []byte) ([]specstreamWebSearchResult, error) {
	envelope, err := decodeWebSearchEnvelope(responseBody, "specstream")
	if err != nil {
		return nil, err
	}

	if _, hasSources := envelope["sources"]; !hasSources {
		if dataRaw, hasData := envelope["data"]; hasData && strings.TrimSpace(string(dataRaw)) != "null" {
			var inner map[string]json.RawMessage
			if err := json.Unmarshal(dataRaw, &inner); err != nil || inner == nil {
				return nil, fmt.Errorf("specstream: response field data must be an object")
			}
			envelope = inner
		}
	}

	return decodeWebSearchResultsField[specstreamWebSearchResult](envelope, "specstream", "sources")
}

type taplineWebSearchResult struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Description string `json:"description"`
}

func retrieveTaplineWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	parameters := url.Values{}
	parameters.Set("query", query)

	responseBody, err := webSearchRequest(ctx, client, http.MethodGet,
		endpoint+"?"+parameters.Encode(), map[string]string{
			"Accept":     "application/json",
			"X-API-Key":  apiKey,
			"User-Agent": "ragflow-web-search",
		}, nil)
	if err != nil {
		return nil, redactWebSearchError("tapline", err)
	}
	// The response also carries news, videos, places and answer cards; only results
	// is a plain list of pages with a description the model can quote.
	results, err := decodeWebSearchResults[taplineWebSearchResult](responseBody, "tapline", "results")
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("tapline", results, func(result taplineWebSearchResult) webSearchHit {
		return webSearchHit{
			Title:   result.Title,
			URL:     result.URL,
			Content: result.Description,
		}
	}), nil
}

// youComFetcher adapts the service's shared web-search request helper to the
// youcom leaf package's transport seam, so the You.com request/response logic
// lives in one place and this package only owns the HTTP client.
func youComFetcher(client *http.Client) youcom.Fetcher {
	return func(ctx context.Context, endpoint string, headers map[string]string) ([]byte, error) {
		return webSearchRequest(ctx, client, http.MethodGet, endpoint, headers, nil)
	}
}

func retrieveYouComWebSearch(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiKey string,
	query string,
) (map[string]interface{}, error) {
	hits, err := youcom.Search(ctx, youComFetcher(client), youcom.Request{
		Endpoint:  endpoint,
		APIKey:    apiKey,
		Query:     query,
		Freshness: "",
		Count:     webSearchResultCount,
	})
	if err != nil {
		return nil, err
	}

	return buildWebSearchPayload("youcom", hits, func(hit youcom.Hit) webSearchHit {
		return webSearchHit{Title: hit.Title, URL: hit.URL, Content: hit.Content}
	}), nil
}

// webSearchFunc adapts the pipeline's configured provider to the agent's
// per-query web_search tool. nil hides the tool entirely (the same rule the
// harness path applies).
func (s *ChatPipelineService) webSearchFunc(promptConfig map[string]interface{}) agentic_rag.WebSearchFunc {
	provider := resolveWebSearchProvider(promptConfig)
	if provider == nil {
		return nil
	}
	return func(ctx context.Context, query string) ([]agentic_rag.WebResult, error) {
		res, err := s.retrieveWebSearch(ctx, provider, query)
		if err != nil {
			return nil, err
		}
		chunks, _ := res["chunks"].([]map[string]interface{})
		out := make([]agentic_rag.WebResult, 0, len(chunks))
		for _, c := range chunks {
			out = append(out, agentic_rag.WebResult{
				Title:   stringValue(c["docnm_kwd"]),
				URL:     stringValue(c["url"]),
				Content: stringValue(c["content_with_weight"]),
			})
		}
		return out, nil
	}
}
