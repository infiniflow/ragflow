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
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"ragflow/internal/common"
)

const serpWizToolName = "serpwiz_search"

const serpWizToolDescription = `SerpWiz runs a live Google web search and returns organic results with titles, URLs, descriptions and, when known, a publication date. When searching:
   - Use a focused query of the most important terms (and synonyms).
   - Optionally restrict results by how recently they were published or request another page.`

// serpWizEndpoint is the SerpWiz Google Search API: https://serpwiz.com/docs/google-search
const serpWizEndpoint = "https://api.serpwiz.com/v1/google/search"

// serpWizMaxResults caps how many results one search returns: SerpWiz returns
// 10 organic results per page, so results are trimmed client-side to top_n /
// max_results.
const serpWizMaxResults = 10

const serpWizDefaultTopN = 10

// serpWizMaxQueryRunes is the API's query limit (2,048 characters).
const serpWizMaxQueryRunes = 2048

// serpWizMaxPage is the API's maximum page number (1 to 100).
const serpWizMaxPage = 100

const serpWizPromptMaxTokens = 200000

// Reject responses larger than 4 MiB to bound memory use.
const serpWizMaxResponseBytes = 4 << 20

var serpWizTimePeriodValues = []string{"any", "last_hour", "last_day", "last_week", "last_month", "last_year"}

var serpWizTimePeriodToTBS = map[string]string{
	"last_hour":  "qdr:h",
	"last_day":   "qdr:d",
	"last_week":  "qdr:w",
	"last_month": "qdr:m",
	"last_year":  "qdr:y",
}

// serpWizArgs is the JSON shape the model sends into InvokableRun.
// max_results and page are decoded loosely: a missing, blank or non-numeric
// value falls back to the node's setting instead of failing the run.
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
	// Query is the variable selected on a standalone Canvas node, such as
	// sys.query or begin@terms. Agent tool calls ignore it.
	Query string
}

// Keep result fields for the Canvas json output; InvokableRun limits the result count.
type serpWizResponse struct {
	Results []map[string]any `json:"results"`
}

type serpWizEnvelope struct {
	Results []map[string]any `json:"results"`
	Error   string           `json:"_ERROR,omitempty"`
}

// SerpWizTool is the SerpWiz Google search tool. It sends GET requests to
// https://api.serpwiz.com/v1/google/search with X-API-Key authentication and
// returns organic results. The API key is node configuration only and never
// model-visible.
type SerpWizTool struct {
	helper   *HTTPHelper
	apiKey   string
	defaults serpWizDefaults
}

var _ ToolComponent = (*SerpWizTool)(nil)
var _ ReferenceBuilder = (*SerpWizTool)(nil)
var _ ComponentInputResolver = (*SerpWizTool)(nil)

// NewSerpWizTool returns a SerpWizTool with no API key and the default
// HTTPHelper.
func NewSerpWizTool() *SerpWizTool {
	return newSerpWizTool(nil, "", serpWizDefaults{})
}

// NewSerpWizToolWith returns a SerpWizTool that uses the provided HTTPHelper
// and API key. Useful for tests that inject a custom transport.
func NewSerpWizToolWith(h *HTTPHelper, apiKey string) *SerpWizTool {
	return newSerpWizTool(h, apiKey, serpWizDefaults{})
}

func newSerpWizTool(h *HTTPHelper, apiKey string, defaults serpWizDefaults) *SerpWizTool {
	if h == nil {
		h = newSerpWizHTTPHelper()
	}
	if defaults.TimePeriod == "" {
		defaults.TimePeriod = "any"
	}
	if defaults.TopN <= 0 {
		defaults.TopN = serpWizDefaultTopN
	}
	return &SerpWizTool{helper: h, apiKey: strings.TrimSpace(apiKey), defaults: defaults}
}

// newSerpWizHTTPHelper returns the default helper with redirects disabled, so
// a redirect cannot replay the query and API key to another host.
func newSerpWizHTTPHelper() *HTTPHelper {
	helper := NewHTTPHelper()
	helper.client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return helper
}

// ResolveComponentInputs applies the standalone Canvas node's Query selection.
func (s *SerpWizTool) ResolveComponentInputs(ctx context.Context, inputs map[string]any) (map[string]any, error) {
	return resolveSearchInputs(ctx, inputs, s.defaults.Query)
}

// Info returns the tool's metadata for the chat model.
func (s *SerpWizTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(serpWizToolName, serpWizToolDescription, serpWizArgs{})
}

// InvokableRun performs the SerpWiz Google search.
//
// Recoverable errors (bad arguments, missing API key, API or network failures)
// are returned as a JSON envelope with an _ERROR field and a nil Go error, so
// the ReAct agent feeds them back to the model instead of failing the run.
func (s *SerpWizTool) InvokableRun(ctx context.Context, argsJSON string, _ ...tool.Option) (string, error) {
	var args serpWizArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return serpWizErrJSON(fmt.Errorf("serpwiz: parse arguments: %w", err)), nil
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return serpWizJSON(serpWizEnvelope{Results: []map[string]any{}}), nil
	}
	if s.apiKey == "" {
		return serpWizErrJSON(fmt.Errorf("serpwiz: api_key is required")), nil
	}
	if utf8.RuneCountInString(query) > serpWizMaxQueryRunes {
		return serpWizErrJSON(fmt.Errorf("serpwiz: query must be at most %d characters", serpWizMaxQueryRunes)), nil
	}

	timePeriod, err := serpWizEnumArg("time_period", args.TimePeriod, serpWizTimePeriodValues, s.defaults.TimePeriod)
	if err != nil {
		return serpWizErrJSON(err), nil
	}
	page := serpWizClampedIntArg(args.Page, 1, 1, serpWizMaxPage)
	maxResults := serpWizClampedIntArg(args.MaxResults, s.defaults.TopN, 1, serpWizMaxResults)

	params := url.Values{}
	params.Set("q", query)
	if s.defaults.Country != "" {
		params.Set("gl", s.defaults.Country)
	}
	if s.defaults.Language != "" {
		params.Set("hl", s.defaults.Language)
	}
	if tbs, ok := serpWizTimePeriodToTBS[timePeriod]; ok {
		params.Set("tbs", tbs)
	}
	if page > 1 {
		params.Set("page", strconv.Itoa(page))
	}

	resp, err := s.helper.Do(ctx,
		http.MethodGet, serpWizEndpoint+"?"+params.Encode(), "", "",
		map[string]string{
			"X-API-Key": s.apiKey,
			"Accept":    "application/json",
		},
	)
	if err != nil {
		return serpWizErrJSON(serpWizTransportError(err)), nil
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return serpWizErrJSON(serpWizStatusError(resp.StatusCode)), nil
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, serpWizMaxResponseBytes+1))
	if err != nil {
		return serpWizErrJSON(fmt.Errorf("serpwiz: could not read the search response; retry")), nil
	}
	if len(raw) > serpWizMaxResponseBytes {
		return serpWizErrJSON(fmt.Errorf("serpwiz: response body exceeds %d bytes", serpWizMaxResponseBytes)), nil
	}
	var decoded serpWizResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return serpWizErrJSON(fmt.Errorf("serpwiz: decode response: %w", err)), nil
	}
	results := decoded.Results
	if results == nil {
		results = []map[string]any{}
	}
	if len(results) > maxResults {
		results = results[:maxResults]
	}
	return serpWizJSON(serpWizEnvelope{Results: results}), nil
}

// serpWizStatusError maps a non-2xx status to a fixed message. The response
// body is not echoed.
func serpWizStatusError(status int) error {
	switch status {
	case http.StatusBadRequest:
		return fmt.Errorf("serpwiz: request rejected (400); check the query and parameters")
	case http.StatusUnauthorized:
		return fmt.Errorf("serpwiz: authentication failed (401); update the node's api_key")
	case http.StatusPaymentRequired:
		return fmt.Errorf("serpwiz: out of credits (402); top up or upgrade your SerpWiz account")
	case http.StatusForbidden:
		return fmt.Errorf("serpwiz: access denied (403); verify your SerpWiz account status")
	case http.StatusTooManyRequests:
		return fmt.Errorf("serpwiz: rate limited (429); retry later")
	}
	return fmt.Errorf("serpwiz: request failed (HTTP %d); retry later", status)
}

// serpWizTransportError maps a failed HTTP round trip to a fixed message,
// avoiding leaking the endpoint URL in tool output.
func serpWizTransportError(err error) error {
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("serpwiz: search canceled")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("serpwiz: search timed out; retry")
	}
	return fmt.Errorf("serpwiz: search request failed; verify network access, then retry")
}

// Normalize case and whitespace; blank values use fallback.
func serpWizEnumArg(name, value string, allowed []string, fallback string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" {
		return fallback, nil
	}
	if slices.Contains(allowed, v) {
		return v, nil
	}
	return "", fmt.Errorf("serpwiz: %s must be one of %v", name, allowed)
}

// serpWizClampedIntArg parses an optional integer argument loosely and clamps
// it to [minVal, maxVal], falling back to defaultVal when missing or invalid.
func serpWizClampedIntArg(value any, defaultVal, minVal, maxVal int) int {
	n := float64(defaultVal)
	switch v := value.(type) {
	case float64:
		if !math.IsNaN(v) {
			n = v
		}
	case string:
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && !math.IsNaN(parsed) {
			n = parsed
		}
	}
	return int(min(max(n, float64(minVal)), float64(maxVal)))
}

// ComponentSpec returns the SerpWizSearch Canvas surface.
func (s *SerpWizTool) ComponentSpec() ComponentSpec {
	return ComponentSpec{
		Inputs: map[string]string{
			"query":       "The search keywords to execute with SerpWiz.",
			"time_period": `Recency limit: "last_hour", "last_day", "last_week", "last_month", "last_year" or "any".`,
		},
		Outputs: map[string]string{
			"formalized_content": "Rendered SerpWiz references for downstream prompts.",
			"json":               "Raw SerpWiz organic result list.",
		},
		InputForm: map[string]any{
			searchQueryFormKey(s.defaults.Query): map[string]any{"name": "Query", "type": "line"},
			"time_period": map[string]any{
				"name":    "Time period",
				"type":    "options",
				"value":   "any",
				"options": serpWizTimePeriodValues,
			},
		},
	}
}

func (s *SerpWizTool) BuildReferences(_ context.Context, envelope map[string]any) ([]map[string]any, []map[string]any) {
	return buildSerpWizReferences(envelope)
}

func (s *SerpWizTool) BuildComponentOutputs(envelope map[string]any) map[string]any {
	results := envelopeSlice(envelope, "results")
	chunks, _ := buildSerpWizReferences(envelope)
	return map[string]any{
		"formalized_content": renderSearchReferences(chunks, serpWizPromptMaxTokens),
		"json":               results,
	}
}

// buildSerpWizReferences turns each usable result into the chunk/docAgg shape
// the citation path expects. A result with no description is dropped rather
// than stored as a blank chunk.
func buildSerpWizReferences(envelope map[string]any) ([]map[string]any, []map[string]any) {
	results := envelopeSlice(envelope, "results")
	chunks := make([]map[string]any, 0, len(results))
	docAggs := make([]map[string]any, 0, len(results))
	for _, item := range results {
		result, ok := item.(map[string]any)
		if !ok {
			continue
		}
		rawContent := searchReferenceText(result["description"])
		if rawContent == "" {
			rawContent = searchReferenceText(result["snippet"])
		}
		content := common.TruncateRunes(strings.Join(strings.Fields(rawContent), " "), 10000)
		if content == "" {
			continue
		}
		title := searchReferenceText(result["title"])
		resultURL := searchReferenceText(result["url"])
		if resultURL == "" {
			resultURL = searchReferenceText(result["link"])
		}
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

func serpWizJSON(env serpWizEnvelope) string {
	b, _ := json.Marshal(env)
	return string(b)
}

func serpWizErrJSON(err error) string {
	return serpWizJSON(serpWizEnvelope{Error: err.Error()})
}
