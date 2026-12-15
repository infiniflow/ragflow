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
	"unicode/utf8"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/utility"
)

const tinyFishSearchToolName = "tinyfish_search"

const tinyFishSearchToolDescription = `TinyFish Search searches the web, news or research papers and returns ranked results with titles, URLs and snippets. When searching:
   - Use a focused query of the most important terms (and synonyms).
   - Use domain_type "news" for recent news articles and "research_paper" for academic papers.`

const tinyFishSearchEndpoint = "https://api.search.tinyfish.ai"

// tinyFishSearchMaxResults caps how many results one search returns. The API
// answers with one page of about 10 results and has no result-count
// parameter, so results are trimmed here.
const tinyFishSearchMaxResults = 10

const tinyFishSearchDefaultTopN = 10

// tinyFishSearchMaxQueryRunes is the API's query limit (2000 characters).
const tinyFishSearchMaxQueryRunes = 2000

const tinyFishSearchPromptMaxTokens = 200000

// Reject responses larger than 4 MiB to bound memory use.
const tinyFishSearchMaxResponseBytes = 4 << 20

var tinyFishSearchDomainTypeValues = []string{"web", "news", "research_paper"}

// tinyFishSearchArgs is the JSON shape the model sends into InvokableRun.
// max_results is decoded loosely: a missing, blank or non-numeric value means
// "use the node's Top N" rather than failing the run.
type tinyFishSearchArgs struct {
	Query      string `json:"query" doc:"The search keywords to execute with TinyFish Search. The most important words/terms (and synonyms) from the original request." required:"true"`
	DomainType string `json:"domain_type,omitempty" doc:"What to search: \"web\", \"news\" or \"research_paper\". Omit to use the node's setting." enum:"web,news,research_paper"`
	MaxResults any    `json:"max_results,omitempty" doc:"Number of results to return, 1 to 10. Leave it out to use the Top N set on the node." type:"integer"`
}

type tinyFishSearchDefaults struct {
	DomainType string
	Location   string
	Language   string
	TopN       int
	// Query is the variable selected on a standalone Canvas node, such as
	// sys.query or begin@terms. Agent tool calls ignore it.
	Query string
}

// Keep result fields for the Canvas json output; InvokableRun limits the result count.
type tinyFishSearchResponse struct {
	Results []map[string]any `json:"results"`
}

type tinyFishSearchEnvelope struct {
	Results []map[string]any `json:"results"`
	Error   string           `json:"_ERROR,omitempty"`
}

// TinyFishSearchTool is the TinyFish web search tool. It sends GET requests
// to https://api.search.tinyfish.ai and returns the ranked results. The API
// key is node configuration only and never model-visible.
type TinyFishSearchTool struct {
	helper   *HTTPHelper
	apiKey   string
	defaults tinyFishSearchDefaults
}

var _ ToolComponent = (*TinyFishSearchTool)(nil)
var _ ReferenceBuilder = (*TinyFishSearchTool)(nil)
var _ ComponentInputResolver = (*TinyFishSearchTool)(nil)

// NewTinyFishSearchTool returns a TinyFishSearchTool with no API key and the
// default HTTPHelper.
func NewTinyFishSearchTool() *TinyFishSearchTool {
	return newTinyFishSearchTool(nil, "", tinyFishSearchDefaults{})
}

// NewTinyFishSearchToolWith returns a TinyFishSearchTool that uses the
// provided HTTPHelper and API key. Useful for tests that want to inject a
// custom transport.
func NewTinyFishSearchToolWith(h *HTTPHelper, apiKey string) *TinyFishSearchTool {
	return newTinyFishSearchTool(h, apiKey, tinyFishSearchDefaults{})
}

func newTinyFishSearchTool(h *HTTPHelper, apiKey string, defaults tinyFishSearchDefaults) *TinyFishSearchTool {
	if h == nil {
		h = NewHTTPHelper()
	}
	if defaults.DomainType == "" {
		defaults.DomainType = "web"
	}
	if defaults.TopN <= 0 {
		defaults.TopN = tinyFishSearchDefaultTopN
	}
	return &TinyFishSearchTool{helper: h, apiKey: strings.TrimSpace(apiKey), defaults: defaults}
}

// Info returns the tool's metadata for the chat model.
func (s *TinyFishSearchTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(tinyFishSearchToolName, tinyFishSearchToolDescription, tinyFishSearchArgs{})
}

// ResolveComponentInputs replaces the incoming query with the node's selected
// variable, so a standalone node searches what its Query setting names rather
// than whatever query field the upstream node outputs. It resolves the
// selection the same way as OctenTool.
func (s *TinyFishSearchTool) ResolveComponentInputs(ctx context.Context, inputs map[string]any) (map[string]any, error) {
	ref := strings.TrimSpace(s.defaults.Query)
	if ref == "" {
		return inputs, nil
	}
	// Debug submits the Query form field ("query" when the DSL stores its own
	// form); in a run, an upstream output must not shadow the selected variable.
	query, ok := "", false
	if runtime.IsComponentDebug(ctx) {
		for _, key := range []string{s.queryFormKey(), "query"} {
			if submitted := inputs[key]; submitted != nil {
				query, ok = runtime.FormatDisplayValue(submitted), true
				break
			}
		}
	}
	if !ok {
		state, err := runtime.GetStateFromContext(ctx)
		if err != nil || state == nil {
			return inputs, nil
		}
		// Unset variables resolve to "", which skips the request.
		query = resolveOctenQuery(ref, state)
	}
	resolved := make(map[string]any, len(inputs)+1)
	for key, value := range inputs {
		resolved[key] = value
	}
	resolved["query"] = query
	return resolved, nil
}

// queryFormKey names the debug input after the selected variable, which is
// the key ResolveComponentInputs reads in a debug run.
func (s *TinyFishSearchTool) queryFormKey() string {
	if ref := strings.TrimSpace(s.defaults.Query); isOctenVariableRef(ref) {
		return ref
	}
	return "query"
}

// InvokableRun performs the TinyFish search.
//
// Recoverable errors (bad arguments, missing API key, API or network failures)
// are returned as a JSON envelope with an _ERROR field and a nil Go error, so
// the ReAct agent feeds them back to the model instead of failing the run,
// matching SearchAPITool.
func (s *TinyFishSearchTool) InvokableRun(ctx context.Context, argsJSON string, _ ...tool.Option) (string, error) {
	var args tinyFishSearchArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return tinyFishSearchErrJSON(fmt.Errorf("tinyfish: parse arguments: %w", err)), nil
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return tinyFishSearchJSON(tinyFishSearchEnvelope{Results: []map[string]any{}}), nil
	}
	if s.apiKey == "" {
		return tinyFishSearchErrJSON(fmt.Errorf("tinyfish: api_key is required")), nil
	}
	if utf8.RuneCountInString(query) > tinyFishSearchMaxQueryRunes {
		return tinyFishSearchErrJSON(fmt.Errorf("tinyfish: query must be at most %d characters", tinyFishSearchMaxQueryRunes)), nil
	}

	domainType, err := tinyFishSearchEnumArg("domain_type", args.DomainType, tinyFishSearchDomainTypeValues, s.defaults.DomainType)
	if err != nil {
		return tinyFishSearchErrJSON(err), nil
	}
	maxResults := tinyFishSearchMaxResultsArg(args.MaxResults, s.defaults.TopN)

	params := url.Values{}
	params.Set("query", query)
	if domainType != "web" {
		params.Set("domain_type", domainType)
	}
	if s.defaults.Location != "" {
		params.Set("location", s.defaults.Location)
	}
	if s.defaults.Language != "" {
		params.Set("language", s.defaults.Language)
	}

	resp, err := s.helper.Do(ctx,
		http.MethodGet, tinyFishSearchEndpoint+"?"+params.Encode(), "", "",
		map[string]string{
			"X-API-Key":        s.apiKey,
			"X-TF-Client-Name": "ragflow",
			"Accept":           "application/json",
		},
	)
	if err != nil {
		return tinyFishSearchErrJSON(fmt.Errorf("tinyfish: %w", err)), nil
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return tinyFishSearchErrJSON(tinyFishSearchStatusError(resp.StatusCode)), nil
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, tinyFishSearchMaxResponseBytes+1))
	if err != nil {
		return tinyFishSearchErrJSON(fmt.Errorf("tinyfish: read response: %w", err)), nil
	}
	if len(raw) > tinyFishSearchMaxResponseBytes {
		return tinyFishSearchErrJSON(fmt.Errorf("tinyfish: response body exceeds %d bytes", tinyFishSearchMaxResponseBytes)), nil
	}
	var decoded tinyFishSearchResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return tinyFishSearchErrJSON(fmt.Errorf("tinyfish: decode response: %w", err)), nil
	}
	results := decoded.Results
	if results == nil {
		results = []map[string]any{}
	}
	if len(results) > maxResults {
		results = results[:maxResults]
	}
	return tinyFishSearchJSON(tinyFishSearchEnvelope{Results: results}), nil
}

// tinyFishSearchStatusError maps a non-2xx status to a fixed message. The
// response body is not echoed, matching SearchAPITool.
func tinyFishSearchStatusError(status int) error {
	switch status {
	case http.StatusUnauthorized:
		return fmt.Errorf("tinyfish: authentication failed (401); update the node's api_key")
	case http.StatusBadRequest:
		return fmt.Errorf("tinyfish: request rejected (400); check the query and the node's location and language")
	case http.StatusPaymentRequired:
		return fmt.Errorf("tinyfish: upstream returned 402 (INSUFFICIENT_CREDITS); check the TinyFish account")
	case http.StatusTooManyRequests:
		return fmt.Errorf("tinyfish: upstream returned 429 (RATE_LIMIT_EXCEEDED); retry later")
	}
	return fmt.Errorf("tinyfish: upstream returned %d", status)
}

// Normalize case and whitespace; blank values use fallback.
func tinyFishSearchEnumArg(name, value string, allowed []string, fallback string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" {
		return fallback, nil
	}
	if slices.Contains(allowed, v) {
		return v, nil
	}
	return "", fmt.Errorf("tinyfish: %s must be one of %v", name, allowed)
}

// tinyFishSearchMaxResultsArg returns the model's result count if it gave a
// usable one, else the node's Top N, clamped to [1, tinyFishSearchMaxResults].
func tinyFishSearchMaxResultsArg(value any, topN int) int {
	n := topN
	switch v := value.(type) {
	case float64:
		n = int(v)
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			n = parsed
		}
	}
	return min(max(n, 1), tinyFishSearchMaxResults)
}

// ComponentSpec returns the TinyFishSearch Canvas surface.
func (s *TinyFishSearchTool) ComponentSpec() ComponentSpec {
	return ComponentSpec{
		Inputs: map[string]string{
			"query":       "The search keywords to execute with TinyFish Search.",
			"domain_type": `What to search: "web", "news" or "research_paper".`,
		},
		Outputs: map[string]string{
			"formalized_content": "Rendered TinyFish Search references for downstream prompts.",
			"json":               "Raw TinyFish Search result list.",
		},
		InputForm: map[string]any{
			s.queryFormKey(): map[string]any{"name": "Query", "type": "line"},
			"domain_type": map[string]any{
				"name":    "Domain type",
				"type":    "options",
				"value":   "web",
				"options": tinyFishSearchDomainTypeValues,
			},
		},
	}
}

func (s *TinyFishSearchTool) BuildReferences(_ context.Context, envelope map[string]any) ([]map[string]any, []map[string]any) {
	return buildTinyFishSearchReferences(envelope)
}

func (s *TinyFishSearchTool) BuildComponentOutputs(envelope map[string]any) map[string]any {
	results := envelopeSlice(envelope, "results")
	chunks, _ := buildTinyFishSearchReferences(envelope)
	return map[string]any{
		"formalized_content": renderSearchReferences(chunks, tinyFishSearchPromptMaxTokens),
		"json":               results,
	}
}

// buildTinyFishSearchReferences turns each usable result into the
// chunk/docAgg shape the citation path expects. A result with no snippet is
// dropped rather than stored as a blank chunk.
func buildTinyFishSearchReferences(envelope map[string]any) ([]map[string]any, []map[string]any) {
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

func tinyFishSearchJSON(env tinyFishSearchEnvelope) string {
	b, _ := json.Marshal(env)
	return string(b)
}

func tinyFishSearchErrJSON(err error) string {
	return tinyFishSearchJSON(tinyFishSearchEnvelope{Error: err.Error()})
}
