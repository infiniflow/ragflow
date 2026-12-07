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
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"ragflow/internal/utility"
)

const searchAPIToolName = "searchapi_search"

const searchAPIToolDescription = `SearchApi runs a Google web search and returns the organic results with titles, URLs, snippets and, when known, a publication date. When searching:
   - Use a focused query of the most important terms (and synonyms).
   - Optionally restrict results by how recently they were published.`

const searchAPIEndpoint = "https://www.searchapi.io/api/v1/search"

// searchAPIMaxResults caps how many results one search returns: the Google
// engine answers with a single page of about 10 organic results and no longer
// honors num, so results are trimmed here instead.
const searchAPIMaxResults = 10

const searchAPIDefaultTopN = 10

const searchAPIPromptMaxTokens = 200000

// Reject responses larger than 4 MiB to bound memory use.
const searchAPIMaxResponseBytes = 4 << 20

var searchAPITimePeriodValues = []string{"any", "last_hour", "last_day", "last_week", "last_month", "last_year"}

// searchAPIArgs is the JSON shape the model sends into InvokableRun.
// max_results is decoded loosely: a missing, blank or non-numeric value means
// "use the node's Top N" rather than failing the run.
type searchAPIArgs struct {
	Query      string `json:"query" doc:"The search keywords to execute with Google through SearchApi. The most important words/terms (and synonyms) from the original request." required:"true"`
	TimePeriod string `json:"time_period,omitempty" doc:"Restrict results by publication time: \"last_hour\", \"last_day\", \"last_week\", \"last_month\", \"last_year\", or \"any\" for no limit. Omit to use the node's setting." enum:"any,last_hour,last_day,last_week,last_month,last_year"`
	MaxResults any    `json:"max_results,omitempty" doc:"Number of results to return, 1 to 10. Leave it out to use the Top N set on the node." type:"integer"`
}

type searchAPIDefaults struct {
	TimePeriod string
	Country    string
	Language   string
	TopN       int
}

// Keep result fields for the Canvas json output; InvokableRun limits the result count.
type searchAPIResponse struct {
	OrganicResults []map[string]any `json:"organic_results"`
}

type searchAPIEnvelope struct {
	Results []map[string]any `json:"results"`
	Error   string           `json:"_ERROR,omitempty"`
}

// SearchAPITool is the SearchApi Google search tool. It sends GET requests to
// https://www.searchapi.io/api/v1/search with engine=google and returns the
// organic results. The API key is node configuration only and never
// model-visible.
type SearchAPITool struct {
	helper   *HTTPHelper
	apiKey   string
	defaults searchAPIDefaults
}

var _ ToolComponent = (*SearchAPITool)(nil)
var _ ReferenceBuilder = (*SearchAPITool)(nil)

// NewSearchAPITool returns a SearchAPITool with no API key and the default
// HTTPHelper.
func NewSearchAPITool() *SearchAPITool {
	return newSearchAPITool(nil, "", searchAPIDefaults{})
}

// NewSearchAPIToolWith returns a SearchAPITool that uses the provided
// HTTPHelper and API key. Useful for tests that want to inject a custom
// transport.
func NewSearchAPIToolWith(h *HTTPHelper, apiKey string) *SearchAPITool {
	return newSearchAPITool(h, apiKey, searchAPIDefaults{})
}

func newSearchAPITool(h *HTTPHelper, apiKey string, defaults searchAPIDefaults) *SearchAPITool {
	if h == nil {
		h = NewHTTPHelper()
	}
	if defaults.TimePeriod == "" {
		defaults.TimePeriod = "any"
	}
	if defaults.TopN <= 0 {
		defaults.TopN = searchAPIDefaultTopN
	}
	return &SearchAPITool{helper: h, apiKey: strings.TrimSpace(apiKey), defaults: defaults}
}

// Info returns the tool's metadata for the chat model.
func (s *SearchAPITool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(searchAPIToolName, searchAPIToolDescription, searchAPIArgs{})
}

// InvokableRun performs the SearchApi search.
//
// Recoverable errors (bad arguments, missing API key, API or network failures)
// are returned as a JSON envelope with an _ERROR field and a nil Go error, so
// the ReAct agent feeds them back to the model instead of failing the run,
// matching YouComTool.
func (s *SearchAPITool) InvokableRun(ctx context.Context, argsJSON string, _ ...tool.Option) (string, error) {
	var args searchAPIArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return searchAPIErrJSON(fmt.Errorf("searchapi: parse arguments: %w", err)), nil
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return searchAPIJSON(searchAPIEnvelope{Results: []map[string]any{}}), nil
	}
	if s.apiKey == "" {
		return searchAPIErrJSON(fmt.Errorf("searchapi: api_key is required")), nil
	}

	timePeriod, err := searchAPIEnumArg("time_period", args.TimePeriod, searchAPITimePeriodValues, s.defaults.TimePeriod)
	if err != nil {
		return searchAPIErrJSON(err), nil
	}
	maxResults := searchAPIMaxResultsArg(args.MaxResults, s.defaults.TopN)

	params := url.Values{}
	params.Set("engine", "google")
	params.Set("q", query)
	if s.defaults.Country != "" {
		params.Set("gl", s.defaults.Country)
	}
	if s.defaults.Language != "" {
		params.Set("hl", s.defaults.Language)
	}
	if timePeriod != "any" {
		params.Set("time_period", timePeriod)
	}

	resp, err := s.helper.Do(ctx,
		http.MethodGet, searchAPIEndpoint+"?"+params.Encode(), "", "",
		map[string]string{
			"Authorization": "Bearer " + s.apiKey,
			"Accept":        "application/json",
		},
	)
	if err != nil {
		return searchAPIErrJSON(fmt.Errorf("searchapi: %w", err)), nil
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return searchAPIErrJSON(searchAPIStatusError(resp.StatusCode)), nil
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, searchAPIMaxResponseBytes+1))
	if err != nil {
		return searchAPIErrJSON(fmt.Errorf("searchapi: read response: %w", err)), nil
	}
	if len(raw) > searchAPIMaxResponseBytes {
		return searchAPIErrJSON(fmt.Errorf("searchapi: response body exceeds %d bytes", searchAPIMaxResponseBytes)), nil
	}
	var decoded searchAPIResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return searchAPIErrJSON(fmt.Errorf("searchapi: decode response: %w", err)), nil
	}
	results := decoded.OrganicResults
	if results == nil {
		results = []map[string]any{}
	}
	if len(results) > maxResults {
		results = results[:maxResults]
	}
	return searchAPIJSON(searchAPIEnvelope{Results: results}), nil
}

// searchAPIStatusError maps a non-2xx status to a fixed message. The response
// body is not echoed, matching PerplexityTool.
func searchAPIStatusError(status int) error {
	switch status {
	case http.StatusUnauthorized:
		return fmt.Errorf("searchapi: authentication failed (401); update the node's api_key")
	case http.StatusTooManyRequests:
		return fmt.Errorf("searchapi: upstream returned 429 (rate limited or out of credits, retry later)")
	}
	return fmt.Errorf("searchapi: upstream returned %d", status)
}

// Normalize case and whitespace; blank values use fallback.
func searchAPIEnumArg(name, value string, allowed []string, fallback string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" {
		return fallback, nil
	}
	if slices.Contains(allowed, v) {
		return v, nil
	}
	return "", fmt.Errorf("searchapi: %s must be one of %v", name, allowed)
}

// searchAPIMaxResultsArg returns the model's result count if it gave a usable
// one, else the node's Top N, clamped to [1, searchAPIMaxResults].
func searchAPIMaxResultsArg(value any, topN int) int {
	n := topN
	switch v := value.(type) {
	case float64:
		n = int(v)
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			n = parsed
		}
	}
	return min(max(n, 1), searchAPIMaxResults)
}

// ComponentSpec returns the SearchApiSearch Canvas surface.
func (s *SearchAPITool) ComponentSpec() ComponentSpec {
	return ComponentSpec{
		Inputs: map[string]string{
			"query":       "The search keywords to execute with SearchApi.",
			"time_period": `Recency limit: "last_hour", "last_day", "last_week", "last_month", "last_year" or "any".`,
		},
		Outputs: map[string]string{
			"formalized_content": "Rendered SearchApi references for downstream prompts.",
			"json":               "Raw SearchApi organic result list.",
		},
		InputForm: map[string]any{
			"query": map[string]any{"name": "Query", "type": "line"},
			"time_period": map[string]any{
				"name":    "Time period",
				"type":    "options",
				"value":   "any",
				"options": searchAPITimePeriodValues,
			},
		},
	}
}

func (s *SearchAPITool) BuildReferences(_ context.Context, envelope map[string]any) ([]map[string]any, []map[string]any) {
	return buildSearchAPIReferences(envelope)
}

func (s *SearchAPITool) BuildComponentOutputs(envelope map[string]any) map[string]any {
	results := envelopeSlice(envelope, "results")
	chunks, _ := buildSearchAPIReferences(envelope)
	return map[string]any{
		"formalized_content": renderSearchReferences(chunks, searchAPIPromptMaxTokens),
		"json":               results,
	}
}

// buildSearchAPIReferences turns each usable result into the chunk/docAgg
// shape the citation path expects. A result with no snippet is dropped rather
// than stored as a blank chunk.
func buildSearchAPIReferences(envelope map[string]any) ([]map[string]any, []map[string]any) {
	results := envelopeSlice(envelope, "results")
	chunks := make([]map[string]any, 0, len(results))
	docAggs := make([]map[string]any, 0, len(results))
	for _, item := range results {
		result, ok := item.(map[string]any)
		if !ok {
			continue
		}
		content := utility.TruncateRunes(strings.Join(strings.Fields(searchReferenceText(result["snippet"])), " "), 10000)
		if content == "" {
			continue
		}
		title := searchReferenceText(result["title"])
		resultURL := searchReferenceText(result["link"])
		documentID, displayID := referenceIDs(resultURL, content)
		chunks = append(chunks, map[string]any{
			"id":            displayID,
			"chunk_id":      documentID,
			"content":       content,
			"doc_id":        documentID,
			"document_id":   documentID,
			"docnm_kwd":     title,
			"document_name": title,
			"similarity":    1,
			"score":         1,
			"url":           resultURL,
		})
		docAggs = append(docAggs, map[string]any{
			"doc_name": title,
			"doc_id":   documentID,
			"count":    1,
			"url":      resultURL,
		})
	}
	return chunks, docAggs
}

func searchAPIJSON(env searchAPIEnvelope) string {
	b, _ := json.Marshal(env)
	return string(b)
}

func searchAPIErrJSON(err error) string {
	return searchAPIJSON(searchAPIEnvelope{Error: err.Error()})
}
