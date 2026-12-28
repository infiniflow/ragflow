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

package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

const (
	serpWizProvider        = "serpwiz"
	serpWizToolName        = "serpwiz_search"
	serpWizEndpoint        = "https://api.serpwiz.com/v1/google/search"
	serpWizMaxResults      = 10
	serpWizDefaultTopN     = 10
	serpWizMaxQueryRunes   = 2048
	serpWizMaxPage         = 100
	serpWizToolDescription = `SerpWiz runs a live Google web search and returns organic results with titles, URLs, descriptions and, when known, a publication date. When searching:
   - Use a focused query of the most important terms (and synonyms).
   - Optionally restrict results by how recently they were published or request another page.`
)

var (
	serpWizTimePeriodToTBS = map[string]string{
		"last_hour":  "qdr:h",
		"last_day":   "qdr:d",
		"last_week":  "qdr:w",
		"last_month": "qdr:m",
		"last_year":  "qdr:y",
	}
	serpWizStatusErrors = map[int]string{
		http.StatusBadRequest:      "request rejected (400); check the query and parameters",
		http.StatusUnauthorized:    "authentication failed (401); update the node's api_key",
		http.StatusPaymentRequired: "out of credits (402); top up or upgrade your SerpWiz account",
		http.StatusForbidden:       "access denied (403); verify your SerpWiz account status",
		http.StatusTooManyRequests: "rate limited (429); retry later",
	}
	serpWizContentKeys = []string{"description", "snippet"}
	serpWizURLKeys     = []string{"url", "link"}
)

type serpWizArgs struct {
	Query      string `json:"query" doc:"The search keywords to execute with Google through SerpWiz. The most important words/terms (and synonyms) from the original request." required:"true"`
	TimePeriod string `json:"time_period,omitempty" doc:"Restrict results by publication time: \"last_hour\", \"last_day\", \"last_week\", \"last_month\", \"last_year\", or \"any\" for no limit. Omit to use the node's setting." enum:"any,last_hour,last_day,last_week,last_month,last_year"`
	Page       any    `json:"page,omitempty" doc:"Results page number, 1 to 100 (10 results per page). Omit for page 1." type:"integer"`
	MaxResults any    `json:"max_results,omitempty" doc:"Number of results to return, 1 to 10. Leave it out to use the Top N set on the node." type:"integer"`
}

type serpWizDefaults struct {
	TimePeriod string
	Country    string
	Language   string
	TopN       int
	Query      string
}

type serpWizRunParams struct {
	query      string
	timePeriod string
	page       int
	maxResults int
}

type serpWizResponse struct {
	Results []map[string]any `json:"results"`
}

// SerpWizTool queries the SerpWiz Google Search API using X-API-Key auth.
type SerpWizTool struct {
	helper   *HTTPHelper
	apiKey   string
	defaults serpWizDefaults
}

var (
	_ ToolComponent          = (*SerpWizTool)(nil)
	_ ReferenceBuilder       = (*SerpWizTool)(nil)
	_ ComponentInputResolver = (*SerpWizTool)(nil)
)

func NewSerpWizTool() *SerpWizTool {
	return newSerpWizTool(nil, "", serpWizDefaults{})
}

func NewSerpWizToolWith(h *HTTPHelper, apiKey string) *SerpWizTool {
	return newSerpWizTool(h, apiKey, serpWizDefaults{})
}

func newSerpWizTool(h *HTTPHelper, apiKey string, defaults serpWizDefaults) *SerpWizTool {
	if h == nil {
		h = newNoRedirectHTTPHelper()
	}
	if defaults.TimePeriod == "" {
		defaults.TimePeriod = "any"
	}
	if defaults.TopN <= 0 {
		defaults.TopN = serpWizDefaultTopN
	}
	return &SerpWizTool{helper: h, apiKey: strings.TrimSpace(apiKey), defaults: defaults}
}

func (s *SerpWizTool) ResolveComponentInputs(ctx context.Context, inputs map[string]any) (map[string]any, error) {
	return resolveSearchInputs(ctx, inputs, s.defaults.Query)
}

func (s *SerpWizTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(serpWizToolName, serpWizToolDescription, serpWizArgs{})
}

func (s *SerpWizTool) InvokableRun(ctx context.Context, argsJSON string, _ ...tool.Option) (string, error) {
	run, skip, err := s.parseRunParams(argsJSON)
	if err != nil {
		return marshalSearchError(err), nil
	}
	if skip {
		return marshalSearchResults([]map[string]any{}), nil
	}
	results, err := s.fetchResults(ctx, s.buildRequestURL(run), run.maxResults)
	if err != nil {
		return marshalSearchError(err), nil
	}
	return marshalSearchResults(results), nil
}

func (s *SerpWizTool) parseRunParams(argsJSON string) (serpWizRunParams, bool, error) {
	var args serpWizArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return serpWizRunParams{}, false, fmt.Errorf("serpwiz: parse arguments: %w", err)
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return serpWizRunParams{}, true, nil
	}
	if s.apiKey == "" {
		return serpWizRunParams{}, false, fmt.Errorf("serpwiz: api_key is required")
	}
	if utf8.RuneCountInString(query) > serpWizMaxQueryRunes {
		return serpWizRunParams{}, false, fmt.Errorf("serpwiz: query must be at most %d characters", serpWizMaxQueryRunes)
	}
	timePeriod, err := parseSearchEnumArg(serpWizProvider, "time_period", args.TimePeriod, googleSearchTimePeriodValues, s.defaults.TimePeriod)
	if err != nil {
		return serpWizRunParams{}, false, err
	}
	return serpWizRunParams{
		query:      query,
		timePeriod: timePeriod,
		page:       parseClampedIntArg(args.Page, 1, 1, serpWizMaxPage),
		maxResults: parseClampedIntArg(args.MaxResults, s.defaults.TopN, 1, serpWizMaxResults),
	}, false, nil
}

func (s *SerpWizTool) buildRequestURL(run serpWizRunParams) string {
	params := url.Values{}
	params.Set("q", run.query)
	if s.defaults.Country != "" {
		params.Set("gl", s.defaults.Country)
	}
	if s.defaults.Language != "" {
		params.Set("hl", s.defaults.Language)
	}
	if tbs, ok := serpWizTimePeriodToTBS[run.timePeriod]; ok {
		params.Set("tbs", tbs)
	}
	if run.page > 1 {
		params.Set("page", strconv.Itoa(run.page))
	}
	return serpWizEndpoint + "?" + params.Encode()
}

func (s *SerpWizTool) fetchResults(ctx context.Context, reqURL string, maxResults int) ([]map[string]any, error) {
	resp, err := s.helper.Do(ctx, http.MethodGet, reqURL, "", "", map[string]string{
		"X-API-Key": s.apiKey,
		"Accept":    "application/json",
	})
	if err != nil {
		return nil, formatSearchTransportError(serpWizProvider, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, formatSearchStatusError(serpWizProvider, resp.StatusCode, serpWizStatusErrors, "%s: request failed (HTTP %d); retry later")
	}
	raw, err := readBoundedBody(resp.Body, searchMaxResponseBytes, serpWizProvider, "could not read the search response; retry")
	if err != nil {
		return nil, err
	}
	var decoded serpWizResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("serpwiz: decode response: %w", err)
	}
	results := decoded.Results
	if results == nil {
		return []map[string]any{}, nil
	}
	if len(results) > maxResults {
		results = results[:maxResults]
	}
	return results, nil
}

func (s *SerpWizTool) ComponentSpec() ComponentSpec {
	return buildSearchToolComponentSpec(searchSpecConfig{
		Provider:      "SerpWiz",
		QueryFormKey:  searchQueryFormKey(s.defaults.Query),
		FilterKey:     "time_period",
		FilterLabel:   "Time period",
		FilterDesc:    `Recency limit: "last_hour", "last_day", "last_week", "last_month", "last_year" or "any".`,
		FilterOptions: googleSearchTimePeriodValues,
		JSONDesc:      "Raw SerpWiz organic result list.",
	})
}

func (s *SerpWizTool) BuildReferences(_ context.Context, envelope map[string]any) ([]map[string]any, []map[string]any) {
	return buildSearchReferenceChunks(envelope, serpWizContentKeys, serpWizURLKeys)
}

func (s *SerpWizTool) BuildComponentOutputs(envelope map[string]any) map[string]any {
	return buildSearchComponentOutputs(envelope, serpWizContentKeys, serpWizURLKeys, searchPromptMaxTokens)
}
