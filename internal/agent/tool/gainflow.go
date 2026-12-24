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
	"slices"
	"strconv"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"ragflow/internal/common"
)

const gainflowToolName = "gainflow_search"

const gainflowToolDescription = `Gainflow searches the live web and returns results with titles, URLs, a snippet relevant to the query and, when known, a publication date. When searching:
   - Use a focused query of the most important terms (and synonyms).
   - Optionally restrict results to a recent time window.`

// gainflowEndpoint is the Gainflow search API: https://docs.gainflow.ai/features/search
const gainflowEndpoint = "https://api.gainflow.ai/v1/search"

// gainflowMaxResults caps one search below the API's limit of 20, because
// every result carries a snippet that is handed to the model as is.
const gainflowMaxResults = 10

const gainflowDefaultTopN = 5

const gainflowPromptMaxTokens = 200000

// Reject responses larger than 4 MiB to bound memory use.
const gainflowMaxResponseBytes = 4 << 20

// "any" means no recency limit and is not sent.
var gainflowFreshnessValues = []string{"any", "day", "week", "month", "year"}

// gainflowArgs is the JSON shape the model sends into InvokableRun.
// max_results is decoded loosely: a missing, blank or non-numeric value means
// "use the node's Top N" rather than failing the run.
type gainflowArgs struct {
	Query      string `json:"query" doc:"The search keywords to execute with Gainflow. The most important words/terms (and synonyms) from the original request." required:"true"`
	Freshness  string `json:"freshness,omitempty" doc:"Restrict results to a recent time window: \"day\", \"week\", \"month\", \"year\", or \"any\" for no limit. Omit to use the node's setting." enum:"any,day,week,month,year"`
	MaxResults any    `json:"max_results,omitempty" doc:"Number of results to return, 1 to 10. Leave it out to use the Top N set on the node." type:"integer"`
}

type gainflowDefaults struct {
	Freshness string
	TopN      int
	// Query is the variable selected on a standalone Canvas node, such as
	// sys.query or begin@terms. Agent tool calls ignore it.
	Query string
}

type gainflowRequestBody struct {
	Query     string `json:"query"`
	Limit     int    `json:"limit"`
	Freshness string `json:"freshness,omitempty"`
}

// gainflowResult keeps the fields RAGFlow reads from one search result. The
// API also returns position, domain and published_at; published_at is a date
// string, or null when the date is unknown.
type gainflowResult struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Snippet     string `json:"snippet"`
	PublishedAt string `json:"published_at,omitempty"`
}

type gainflowResponse struct {
	Data *struct {
		Results []gainflowResult `json:"results"`
	} `json:"data"`
}

type gainflowEnvelope struct {
	Results []gainflowResult `json:"results"`
	Error   string           `json:"_ERROR,omitempty"`
}

// GainflowTool is the Gainflow web search tool. It sends POST requests to
// https://api.gainflow.ai/v1/search and returns each result with its snippet.
// The API key is node configuration only and never model-visible.
type GainflowTool struct {
	helper   *HTTPHelper
	apiKey   string
	defaults gainflowDefaults
}

var _ ToolComponent = (*GainflowTool)(nil)
var _ ReferenceBuilder = (*GainflowTool)(nil)
var _ ComponentInputResolver = (*GainflowTool)(nil)

func newGainflowTool(h *HTTPHelper, apiKey string, defaults gainflowDefaults) *GainflowTool {
	if h == nil {
		h = newGainflowHTTPHelper()
	}
	if defaults.Freshness == "" {
		defaults.Freshness = "any"
	}
	if defaults.TopN <= 0 {
		defaults.TopN = gainflowDefaultTopN
	}
	return &GainflowTool{helper: h, apiKey: strings.TrimSpace(apiKey), defaults: defaults}
}

// newGainflowHTTPHelper returns the default helper with redirects disabled, so
// a redirect cannot replay the query and the key to whatever host the Location
// names.
func newGainflowHTTPHelper() *HTTPHelper {
	helper := NewHTTPHelper()
	helper.client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return helper
}

// ResolveComponentInputs applies the standalone Canvas node's Query selection.
func (g *GainflowTool) ResolveComponentInputs(ctx context.Context, inputs map[string]any) (map[string]any, error) {
	return resolveSearchInputs(ctx, inputs, g.defaults.Query)
}

// Info returns the tool's metadata for the chat model.
func (g *GainflowTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(gainflowToolName, gainflowToolDescription, gainflowArgs{})
}

// InvokableRun performs the Gainflow search.
//
// Recoverable errors (bad arguments, missing API key, API or network failures)
// are returned as a JSON envelope with an _ERROR field and a nil Go error, so
// the ReAct agent feeds them back to the model instead of failing the run.
func (g *GainflowTool) InvokableRun(ctx context.Context, argsJSON string, _ ...tool.Option) (string, error) {
	var args gainflowArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return gainflowErrJSON(fmt.Errorf("gainflow: parse arguments: %w", err)), nil
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return gainflowJSON(gainflowEnvelope{Results: []gainflowResult{}}), nil
	}
	if g.apiKey == "" {
		return gainflowErrJSON(fmt.Errorf("gainflow: api_key is required")), nil
	}
	freshness, err := gainflowFreshnessArg(args.Freshness, g.defaults.Freshness)
	if err != nil {
		return gainflowErrJSON(err), nil
	}
	if freshness == "any" {
		freshness = ""
	}

	count := gainflowMaxResultsArg(args.MaxResults, g.defaults.TopN)
	body, err := json.Marshal(gainflowRequestBody{
		Query:     common.TruncateRunes(query, 500), // the API rejects queries over 500 characters
		Limit:     count,
		Freshness: freshness,
	})
	if err != nil {
		return gainflowErrJSON(fmt.Errorf("gainflow: encode request: %w", err)), nil
	}
	resp, err := g.helper.Do(ctx,
		http.MethodPost, gainflowEndpoint, string(body), "application/json",
		map[string]string{
			"Authorization": "Bearer " + g.apiKey,
			"Accept":        "application/json",
		},
	)
	if err != nil {
		return gainflowErrJSON(gainflowTransportError(err)), nil
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return gainflowErrJSON(gainflowStatusError(resp.StatusCode)), nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, gainflowMaxResponseBytes+1))
	if err != nil {
		return gainflowErrJSON(fmt.Errorf("gainflow: could not read the search response; retry")), nil
	}
	if len(raw) > gainflowMaxResponseBytes {
		return gainflowErrJSON(fmt.Errorf("gainflow: response body exceeds %d bytes", gainflowMaxResponseBytes)), nil
	}
	results, err := decodeGainflowResults(raw)
	if err != nil {
		return gainflowErrJSON(err), nil
	}
	if len(results) > count {
		results = results[:count]
	}
	return gainflowJSON(gainflowEnvelope{Results: results}), nil
}

// decodeGainflowResults reads data.results from the response. A body that is
// not a JSON object, or has no data.results array, is an error.
func decodeGainflowResults(raw []byte) ([]gainflowResult, error) {
	var decoded gainflowResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("gainflow: response is not the expected JSON object")
	}
	if decoded.Data == nil || decoded.Data.Results == nil {
		return nil, fmt.Errorf("gainflow: response has no data.results list")
	}
	return decoded.Data.Results, nil
}

// gainflowStatusError maps a non-2xx status to a fixed message that names the
// next step. The response body is not echoed.
func gainflowStatusError(status int) error {
	switch status {
	case http.StatusBadRequest:
		return fmt.Errorf("gainflow: request rejected (400); check the query")
	case http.StatusUnauthorized:
		return fmt.Errorf("gainflow: authentication failed (401); update the node's api_key")
	case http.StatusPaymentRequired:
		return fmt.Errorf("gainflow: out of credits (402); add credits to the Gainflow account")
	case http.StatusTooManyRequests:
		return fmt.Errorf("gainflow: rate limited (429); retry later")
	}
	return fmt.Errorf("gainflow: request failed (HTTP %d); retry later", status)
}

// gainflowTransportError maps a failed HTTP round trip to a fixed message,
// because the underlying error names the endpoint.
func gainflowTransportError(err error) error {
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("gainflow: search canceled")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("gainflow: search timed out; retry")
	}
	return fmt.Errorf("gainflow: search request failed; verify network access, then retry")
}

// Normalize case and whitespace; blank values use fallback.
func gainflowFreshnessArg(value, fallback string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" {
		return fallback, nil
	}
	if slices.Contains(gainflowFreshnessValues, v) {
		return v, nil
	}
	return "", fmt.Errorf("gainflow: freshness must be one of %v", gainflowFreshnessValues)
}

// gainflowMaxResultsArg returns the model's result count if it gave a usable
// one, else the node's Top N, clamped to [1, gainflowMaxResults].
func gainflowMaxResultsArg(value any, topN int) int {
	n := float64(topN)
	switch v := value.(type) {
	case float64:
		n = v
	case string:
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && !math.IsNaN(parsed) {
			n = parsed
		}
	}
	// Clamp before narrowing so values beyond the int range cannot wrap.
	return int(min(max(n, 1), gainflowMaxResults))
}

// ComponentSpec returns the GainflowSearch Canvas surface.
func (g *GainflowTool) ComponentSpec() ComponentSpec {
	return ComponentSpec{
		Inputs: map[string]string{
			"query":     "The search keywords to execute with Gainflow.",
			"freshness": `Recent time window: "day", "week", "month", "year" or "any".`,
		},
		Outputs: map[string]string{
			"formalized_content": "Rendered Gainflow references for downstream prompts.",
			"json":               "Raw Gainflow search result list.",
		},
		InputForm: map[string]any{
			searchQueryFormKey(g.defaults.Query): map[string]any{"name": "Query", "type": "line"},
			"freshness": map[string]any{
				"name":    "Freshness",
				"type":    "options",
				"value":   "any",
				"options": gainflowFreshnessValues,
			},
		},
	}
}

func (g *GainflowTool) BuildReferences(_ context.Context, envelope map[string]any) ([]map[string]any, []map[string]any) {
	return buildGainflowReferences(envelope)
}

func (g *GainflowTool) BuildComponentOutputs(envelope map[string]any) map[string]any {
	results := envelopeSlice(envelope, "results")
	chunks, _ := buildGainflowReferences(envelope)
	return map[string]any{
		"formalized_content": renderSearchReferences(chunks, gainflowPromptMaxTokens),
		"json":               results,
	}
}

// buildGainflowReferences turns each usable result into the chunk/docAgg shape
// the citation path expects. A result with no snippet is dropped rather than
// stored as a blank chunk.
func buildGainflowReferences(envelope map[string]any) ([]map[string]any, []map[string]any) {
	results := envelopeSlice(envelope, "results")
	chunks := make([]map[string]any, 0, len(results))
	docAggs := make([]map[string]any, 0, len(results))
	for _, item := range results {
		result, ok := item.(map[string]any)
		if !ok {
			continue
		}
		content := common.TruncateRunes(strings.Join(strings.Fields(searchReferenceText(result["snippet"])), " "), 10000)
		if content == "" {
			continue
		}
		title := searchReferenceText(result["title"])
		resultURL := searchReferenceText(result["url"])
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

func gainflowJSON(env gainflowEnvelope) string {
	b, _ := json.Marshal(env)
	return string(b)
}

func gainflowErrJSON(err error) string {
	return gainflowJSON(gainflowEnvelope{Error: err.Error()})
}
