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
	"net"
	"net/http"
	"ragflow/internal/common"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/service/octen"
)

const octenToolName = "octen_search"

const octenToolDescription = `Octen searches the live web and returns results with titles, URLs, an excerpt relevant to the query and, when known, a publication date. When searching:
   - Use a focused query of the most important terms (and synonyms).
   - Optionally restrict results to a recent time window.`

// octenMaxResults caps one search below the API's limit of 100, because every
// result carries an excerpt that is handed to the model as is.
const octenMaxResults = 20

const octenDefaultTopN = 5

const octenPromptMaxTokens = 200000

// Reject responses larger than 4 MiB to bound memory use.
const octenMaxResponseBytes = 4 << 20

// "any" means no recency limit and is not sent.
var octenTimeRanges = []string{"any", "day", "week", "month", "year"}

// octenArgs is the JSON shape the model sends into InvokableRun.
// max_results is decoded loosely: a missing, blank or non-numeric value means
// "use the node's Top N" rather than failing the run.
type octenArgs struct {
	Query      string `json:"query" doc:"The search keywords to execute with Octen. The most important words/terms (and synonyms) from the original request." required:"true"`
	TimeRange  string `json:"time_range,omitempty" doc:"Restrict results to a recent time window: \"day\", \"week\", \"month\", \"year\", or \"any\" for no limit. Omit to use the node's setting." enum:"any,day,week,month,year"`
	MaxResults any    `json:"max_results,omitempty" doc:"Number of results to return, 1 to 20. Leave it out to use the Top N set on the node." type:"integer"`
}

type octenDefaults struct {
	TimeRange string
	TopN      int
	// Query is the variable selected on a standalone Canvas node, such as
	// sys.query or begin@terms. Agent tool calls ignore it.
	Query string
}

type octenEnvelope struct {
	Results []octen.Result `json:"results"`
	Error   string         `json:"_ERROR,omitempty"`
}

// OctenTool is the Octen web search tool. It sends POST requests to
// https://api.octen.ai/search and returns each result with its highlight.
// The API key is node configuration only and never model-visible.
type OctenTool struct {
	helper   *HTTPHelper
	apiKey   string
	defaults octenDefaults
}

var _ ToolComponent = (*OctenTool)(nil)
var _ ReferenceBuilder = (*OctenTool)(nil)
var _ ComponentInputResolver = (*OctenTool)(nil)

func newOctenTool(h *HTTPHelper, apiKey string, defaults octenDefaults) *OctenTool {
	if h == nil {
		h = NewHTTPHelper()
	}
	if defaults.TimeRange == "" {
		defaults.TimeRange = "any"
	}
	if defaults.TopN <= 0 {
		defaults.TopN = octenDefaultTopN
	}
	return &OctenTool{helper: h, apiKey: strings.TrimSpace(apiKey), defaults: defaults}
}

// NewOctenToolWith builds an Octen tool from node params with the given HTTP helper.
func NewOctenToolWith(h *HTTPHelper, params map[string]any) (*OctenTool, error) {
	apiKey, defaults, err := parseOctenParams(params)
	if err != nil {
		return nil, err
	}
	return newOctenTool(h, apiKey, defaults), nil
}

// ResolveComponentInputs replaces the incoming query with the node's selected
// variable, so a standalone node searches what its Query setting names rather
// than whatever query field the upstream node happens to output.
func (o *OctenTool) ResolveComponentInputs(ctx context.Context, inputs map[string]any) (map[string]any, error) {
	return resolveSearchInputs(ctx, inputs, o.defaults.Query)
}

func resolveSearchInputs(ctx context.Context, inputs map[string]any, queryRef string) (map[string]any, error) {
	ref := strings.TrimSpace(queryRef)
	if ref == "" {
		return inputs, nil
	}
	// Debug submits the Query form field ("query" when the DSL stores its own
	// form); in a run, an upstream output must not shadow the selected variable.
	query, ok := "", false
	if runtime.IsComponentDebug(ctx) {
		for _, key := range []string{searchQueryFormKey(ref), "query"} {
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

func resolveOctenQuery(ref string, state *runtime.CanvasState) string {
	if !isOctenVariableRef(ref) {
		return runtime.ResolveTemplateForDisplay(ref, state)
	}
	value, err := state.GetVar(ref)
	if err != nil || value == nil {
		return ""
	}
	return runtime.FormatDisplayValue(value)
}

// octenComponentIDPattern is the component-id grammar of runtime.VarRefPattern,
// plus the hyphens the editor allows in node-id suffixes.
var octenComponentIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_:-]+$`)

// isOctenVariableRef reports whether the whole value is one Canvas variable
// reference. Output names may contain spaces (CodeExec allows them), so this
// follows CanvasState.GetVar rather than the template pattern.
func isOctenVariableRef(ref string) bool {
	if ref == "item" || ref == "index" {
		return true
	}
	for _, prefix := range []string{"sys.", "env."} {
		if strings.HasPrefix(ref, prefix) {
			return len(ref) > len(prefix) && !strings.ContainsAny(ref, " \t\n@")
		}
	}
	cpnID, output, found := strings.Cut(ref, "@")
	return found && octenComponentIDPattern.MatchString(cpnID) && strings.TrimSpace(output) != ""
}

// Info returns the tool's metadata for the chat model.
func (o *OctenTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(octenToolName, octenToolDescription, octenArgs{})
}

// InvokableRun performs the Octen search.
//
// Recoverable errors (bad arguments, missing API key, API or network failures)
// are returned as a JSON envelope with an _ERROR field and a nil Go error, so
// the ReAct agent feeds them back to the model instead of failing the run.
func (o *OctenTool) InvokableRun(ctx context.Context, argsJSON string, _ ...tool.Option) (string, error) {
	var args octenArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return octenErrJSON(fmt.Errorf("octen: parse arguments: %w", err)), nil
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return octenJSON(octenEnvelope{Results: []octen.Result{}}), nil
	}
	if o.apiKey == "" {
		return octenErrJSON(fmt.Errorf("octen: api_key is required")), nil
	}
	timeRange, err := octenTimeRangeArg(args.TimeRange, o.defaults.TimeRange)
	if err != nil {
		return octenErrJSON(err), nil
	}
	if timeRange == "any" {
		timeRange = ""
	}

	count := octenMaxResultsArg(args.MaxResults, o.defaults.TopN)
	results, err := octen.Search(ctx, o.fetch, octen.Request{
		Endpoint:  octen.SearchEndpoint,
		APIKey:    o.apiKey,
		Query:     query,
		Count:     count,
		TimeRange: timeRange,
	})
	if err != nil {
		return octenErrJSON(err), nil
	}
	if len(results) > count {
		results = results[:count]
	}
	return octenJSON(octenEnvelope{Results: results}), nil
}

// fetch performs the HTTP POST for the octen leaf package, applying the status
// check and response-body cap that the leaf leaves to its caller.
func (o *OctenTool) fetch(ctx context.Context, endpoint string, headers map[string]string, body []byte) ([]byte, error) {
	resp, err := o.helper.Do(ctx, http.MethodPost, endpoint, string(body), "application/json", headers)
	if err != nil {
		return nil, octenTransportError(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, octenStatusError(resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, octenMaxResponseBytes+1))
	if err != nil {
		return nil, octenTransportError(err)
	}
	if len(raw) > octenMaxResponseBytes {
		return nil, fmt.Errorf("octen: response body exceeds %d bytes", octenMaxResponseBytes)
	}
	return raw, nil
}

// octenStatusError maps a non-2xx status to a fixed message that names the
// next step. The response body is not echoed.
func octenStatusError(status int) error {
	switch status {
	case http.StatusBadRequest:
		return fmt.Errorf("octen: request rejected (400); check the query")
	case http.StatusUnauthorized:
		return fmt.Errorf("octen: authentication failed (401); update the node's api_key")
	case http.StatusForbidden:
		return fmt.Errorf("octen: insufficient balance (403); add credits to the Octen account")
	case http.StatusTooManyRequests:
		return fmt.Errorf("octen: rate limited (429); retry later")
	}
	return fmt.Errorf("octen: request failed (HTTP %d); retry later", status)
}

// octenTransportError maps a transport failure to a fixed message, because
// the underlying error names the endpoint and can carry response fragments.
func octenTransportError(err error) error {
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("octen: search canceled")
	}
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return fmt.Errorf("octen: search timed out; retry")
	}
	return fmt.Errorf("octen: search request failed; verify network access, then retry")
}

// Normalize case and whitespace; blank values use fallback.
func octenTimeRangeArg(value, fallback string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" {
		return fallback, nil
	}
	if slices.Contains(octenTimeRanges, v) {
		return v, nil
	}
	return "", fmt.Errorf("octen: time_range must be one of %v", octenTimeRanges)
}

// octenMaxResultsArg returns the model's result count if it gave a usable one,
// else the node's Top N, clamped to [1, octenMaxResults].
func octenMaxResultsArg(value any, topN int) int {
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
	return int(min(max(n, 1), octenMaxResults))
}

// ComponentSpec returns the OctenSearch Canvas surface.
func (o *OctenTool) ComponentSpec() ComponentSpec {
	return ComponentSpec{
		Inputs: map[string]string{
			"query":      "The search keywords to execute with Octen.",
			"time_range": `Recent time window: "day", "week", "month", "year" or "any".`,
		},
		Outputs: map[string]string{
			"formalized_content": "Rendered Octen references for downstream prompts.",
			"json":               "Raw Octen search result list.",
		},
		InputForm: map[string]any{
			searchQueryFormKey(o.defaults.Query): map[string]any{"name": "Query", "type": "line"},
			"time_range": map[string]any{
				"name":    "Time range",
				"type":    "options",
				"value":   "any",
				"options": octenTimeRanges,
			},
		},
	}
}

// searchQueryFormKey names the debug input after the selected variable, which is
// the key ResolveComponentInputs reads in a debug run.
func searchQueryFormKey(queryRef string) string {
	if ref := strings.TrimSpace(queryRef); isOctenVariableRef(ref) {
		return ref
	}
	return "query"
}

func (o *OctenTool) BuildReferences(_ context.Context, envelope map[string]any) ([]map[string]any, []map[string]any) {
	return buildOctenReferences(envelope)
}

func (o *OctenTool) BuildComponentOutputs(envelope map[string]any) map[string]any {
	results := envelopeSlice(envelope, "results")
	chunks, _ := buildOctenReferences(envelope)
	return map[string]any{
		"formalized_content": renderSearchReferences(chunks, octenPromptMaxTokens),
		"json":               results,
	}
}

// buildOctenReferences turns each usable result into the chunk/docAgg shape
// the citation path expects. A result with no highlight is dropped rather than
// stored as a blank chunk.
func buildOctenReferences(envelope map[string]any) ([]map[string]any, []map[string]any) {
	results := envelopeSlice(envelope, "results")
	chunks := make([]map[string]any, 0, len(results))
	docAggs := make([]map[string]any, 0, len(results))
	for _, item := range results {
		result, ok := item.(map[string]any)
		if !ok {
			continue
		}
		content := common.TruncateRunes(strings.Join(strings.Fields(searchReferenceText(result["highlight"])), " "), 10000)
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

func octenJSON(env octenEnvelope) string {
	b, _ := json.Marshal(env)
	return string(b)
}

func octenErrJSON(err error) string {
	return octenJSON(octenEnvelope{Error: err.Error()})
}
