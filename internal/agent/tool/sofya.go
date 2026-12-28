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
	"strconv"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

const sofyaToolName = "sofya_search"

const sofyaToolDescription = `Sofya is a web search API for AI agents. It returns the content of the result pages, not just a snippet, so results carry usable context without a separate fetch. When searching:
   - Use a focused query of the most important terms (and synonyms).
   - Use the news topic for current events, and the general topic otherwise.
   - Optionally restrict results by how recently they were published.`

// sofyaMaxResults is the most results Sofya returns for one search.
const sofyaMaxResults = 20

const sofyaPromptMaxTokens = 200000

// "basic" reads the result pages and returns their content; "snippets"
// returns the search snippets only, which is faster and cheaper.
var sofyaSearchDepths = []string{"basic", "snippets"}

var sofyaTopics = []string{"general", "news"}

// Sofya also accepts a date range for freshness. Only the named windows are
// offered, so the value can be checked against a fixed list. "any" means no
// limit and is not sent.
var sofyaFreshnessValues = []string{"any", "day", "week", "month", "year"}

// sofyaEndpoint is the Sofya search URL. Exposed as a package var so tests
// can substitute it through rewriteHostTransport.
var sofyaEndpoint = "https://sofya.co/v1/search"

// sofyaArgs is the JSON shape the model sends into InvokableRun.
// max_results is decoded loosely: a missing, blank or non-numeric value means
// "use the node's Top N" rather than failing the run.
type sofyaArgs struct {
	Query      string `json:"query" doc:"The search keywords to execute with Sofya. The most important words/terms (and synonyms) from the original request." required:"true"`
	Topic      string `json:"topic,omitempty" doc:"Search category: \"news\" for current events, \"general\" (default) for a broader web search." enum:"news,general"`
	Freshness  string `json:"freshness,omitempty" doc:"Restrict results by recency: \"day\", \"week\", \"month\", \"year\", or \"any\" (default) for no limit." enum:"day,week,month,year,any"`
	MaxResults any    `json:"max_results,omitempty" doc:"Number of results to return, 1 to 20. Leave it out to use the Top N set on the node." type:"integer"`
}

// sofyaDefaults holds the node-level configuration.
type sofyaDefaults struct {
	SearchDepth string
	TopN        int
}

type sofyaRequestBody struct {
	Query       string `json:"query"`
	SearchDepth string `json:"search_depth"`
	MaxResults  int    `json:"max_results"`
	Topic       string `json:"topic"`
	Freshness   string `json:"freshness,omitempty"`
}

// sofyaResponse preserves every upstream result field because the Canvas json
// output exposes the result list unchanged.
type sofyaResponse struct {
	Results []map[string]any `json:"results"`
}

type sofyaEnvelope struct {
	Results []map[string]any `json:"results"`
	Error   string           `json:"_ERROR,omitempty"`
}

// SofyaTool is the Sofya web search tool. It POSTs a search to
// https://sofya.co/v1/search and returns the upstream `results` array.
// The API key is node configuration only and never model-visible.
type SofyaTool struct {
	helper   *HTTPHelper
	apiKey   string
	defaults sofyaDefaults
}

var _ ToolComponent = (*SofyaTool)(nil)
var _ ReferenceBuilder = (*SofyaTool)(nil)

// NewSofyaTool returns a SofyaTool with no API key and the default HTTPHelper.
func NewSofyaTool() *SofyaTool {
	return newSofyaTool(nil, "", sofyaDefaults{})
}

// NewSofyaToolWith returns a SofyaTool that uses the provided HTTPHelper and
// API key. Useful for tests that want to inject a custom transport.
func NewSofyaToolWith(h *HTTPHelper, apiKey string) *SofyaTool {
	return newSofyaTool(h, apiKey, sofyaDefaults{})
}

func newSofyaTool(h *HTTPHelper, apiKey string, defaults sofyaDefaults) *SofyaTool {
	if h == nil {
		h = NewHTTPHelper()
	}
	if defaults.SearchDepth == "" {
		defaults.SearchDepth = "basic"
	}
	if defaults.TopN <= 0 {
		defaults.TopN = 10
	}
	return &SofyaTool{helper: h, apiKey: strings.TrimSpace(apiKey), defaults: defaults}
}

// Info returns the tool's metadata for the chat model.
func (s *SofyaTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(sofyaToolName, sofyaToolDescription, sofyaArgs{})
}

// InvokableRun performs the Sofya search.
//
// Recoverable errors (bad arguments, missing API key, API or network failures)
// are returned as a JSON envelope with an _ERROR field and a nil Go error, so
// the ReAct agent feeds them back to the model instead of failing the run,
// matching TavilyTool.
func (s *SofyaTool) InvokableRun(ctx context.Context, argsJSON string, _ ...tool.Option) (string, error) {
	var args sofyaArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return sofyaErrJSON(fmt.Errorf("sofya: parse arguments: %w", err)), nil
	}
	if strings.TrimSpace(args.Query) == "" {
		return sofyaJSON(sofyaEnvelope{Results: []map[string]any{}}), nil
	}
	if s.apiKey == "" {
		return sofyaErrJSON(fmt.Errorf("sofya: api_key is required")), nil
	}

	topic, err := sofyaEnumArg("topic", args.Topic, sofyaTopics, "general")
	if err != nil {
		return sofyaErrJSON(err), nil
	}
	freshness, err := sofyaEnumArg("freshness", args.Freshness, sofyaFreshnessValues, "any")
	if err != nil {
		return sofyaErrJSON(err), nil
	}
	if freshness == "any" {
		freshness = ""
	}
	maxResults := sofyaMaxResultsArg(args.MaxResults, s.defaults.TopN)

	body, _ := json.Marshal(sofyaRequestBody{
		Query:       args.Query,
		SearchDepth: s.defaults.SearchDepth,
		MaxResults:  maxResults,
		Topic:       topic,
		Freshness:   freshness,
	})
	resp, err := s.helper.Do(ctx,
		http.MethodPost, sofyaEndpoint, string(body), "application/json",
		map[string]string{
			"Authorization": "Bearer " + s.apiKey,
			"Accept":        "application/json",
			// Identifies RAGFlow to Sofya.
			"User-Agent": "RAGFlow sofya-integration/infiniflow-ragflow",
		},
	)
	if err != nil {
		return sofyaErrJSON(err), nil
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return sofyaErrJSON(fmt.Errorf("sofya: upstream returned %d", resp.StatusCode)), nil
	}

	var raw sofyaResponse
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return sofyaErrJSON(fmt.Errorf("sofya: decode response: %w", err)), nil
	}
	results := raw.Results
	if results == nil {
		results = []map[string]any{}
	}
	if len(results) > maxResults {
		results = results[:maxResults]
	}
	return sofyaJSON(sofyaEnvelope{Results: results}), nil
}

// sofyaEnumArg normalizes a model-supplied enum value. Blank means the
// default; anything else must be a known value, because it is forwarded to
// Sofya as-is.
func sofyaEnumArg(name, value string, allowed []string, fallback string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" {
		return fallback, nil
	}
	for _, a := range allowed {
		if v == a {
			return v, nil
		}
	}
	return "", fmt.Errorf("sofya: %s %q is not supported, it should be one of %v", name, value, allowed)
}

// sofyaMaxResultsArg returns the model's result count if it gave a usable
// one, else the node's Top N, clamped to [1, 20].
func sofyaMaxResultsArg(value any, topN int) int {
	n := topN
	switch v := value.(type) {
	case float64:
		n = int(v)
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			n = parsed
		}
	}
	return min(max(n, 1), sofyaMaxResults)
}

// ComponentSpec returns the SofyaSearch Canvas surface.
func (s *SofyaTool) ComponentSpec() ComponentSpec {
	return ComponentSpec{
		Inputs: map[string]string{
			"query":     "The search keywords to execute with Sofya.",
			"topic":     `Search topic: "general" or "news".`,
			"freshness": `Recency limit: "day", "week", "month", "year" or "any".`,
		},
		Outputs: map[string]string{
			"formalized_content": "Rendered Sofya references for downstream prompts.",
			"json":               "Raw Sofya result list.",
		},
		InputForm: map[string]any{
			"query": map[string]any{"name": "Query", "type": "line"},
			"topic": map[string]any{
				"name":    "Topic",
				"type":    "options",
				"value":   "general",
				"options": sofyaTopics,
			},
			"freshness": map[string]any{
				"name":    "Freshness",
				"type":    "options",
				"value":   "any",
				"options": sofyaFreshnessValues,
			},
		},
	}
}

func (s *SofyaTool) BuildReferences(_ context.Context, envelope map[string]any) ([]map[string]any, []map[string]any) {
	return buildSearchReferenceChunks(envelope, []string{"content", "description"}, []string{"url"})
}

func (s *SofyaTool) BuildComponentOutputs(envelope map[string]any) map[string]any {
	return buildSearchComponentOutputs(envelope, []string{"content", "description"}, []string{"url"}, sofyaPromptMaxTokens)
}

func sofyaJSON(env sofyaEnvelope) string {
	b, err := json.Marshal(env)
	if err != nil {
		return fmt.Sprintf(`{"_ERROR":"sofya: marshal result: %s"}`, err)
	}
	return string(b)
}

func sofyaErrJSON(err error) string {
	return sofyaJSON(sofyaEnvelope{Error: err.Error()})
}
