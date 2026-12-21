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
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"ragflow/internal/utility"
)

const exaToolName = "exa_search"

const exaToolDescription = `Search the live web for up-to-date, relevant information. Returns the most relevant pages with titles, URLs, publication dates when known, and highlights: the passages of each page that best match the query. Use it for information that may be newer than your training data.`

// exaMaxObjectiveRunes is the API's limit on objective.
const exaMaxObjectiveRunes = 4096

// exaServerDefaultNumResults is the API's numResults default; a request for
// that many results leaves numResults out instead of restating it.
const exaServerDefaultNumResults = 10

const exaEndpoint = "https://api.exa.ai/search"

// exaMaxResults caps how many results one search returns. Each result carries
// highlights, so ten keeps the prompt bounded while covering a full page of
// results.
const exaMaxResults = 10

const exaDefaultTopN = 10

const exaPromptMaxTokens = 200000

// exaMaxDomainFilters is the API's limit on includeDomains and excludeDomains
// entries.
const exaMaxDomainFilters = 1200

// Reject responses larger than 4 MiB to bound memory use.
const exaMaxResponseBytes = 4 << 20

const (
	exaSearchTypeAuto = "auto"
	exaSearchTypeLite = "lite"
)

var exaSearchTypes = []string{exaSearchTypeAuto, exaSearchTypeLite}

// exaArgs is the JSON shape the model sends into InvokableRun and the source of
// the model-visible schema built by BuildToolInfo. objective is advertised as
// required, as Exa recommends for a search an agent calls as a tool, but a
// call without one still runs. max_results is decoded loosely: a missing,
// blank or non-numeric value means "use the node's Top N" rather than failing
// the run. The objective description is Exa's recommended wording, kept
// verbatim so it matches the Exa SDK search tools.
type exaArgs struct {
	Query      string `json:"query" doc:"Natural language search query. Should be a semantically rich description of the ideal page, not just keywords." required:"true"`
	Objective  string `json:"objective" doc:"Goal for this search turn; say which documents should rank first, which should be excluded, and what specific facts or figures to pull from them." required:"true"`
	MaxResults any    `json:"max_results,omitempty" doc:"Number of results to return, 1 to 10. Leave it out to use the Top N set on the node." type:"integer"`
}

type exaDefaults struct {
	Query          string
	SearchType     string
	IncludeDomains []string
	ExcludeDomains []string
	TopN           int
}

type exaContents struct {
	Highlights bool `json:"highlights"`
}

type exaRequestBody struct {
	Query          string      `json:"query"`
	Objective      string      `json:"objective,omitempty"`
	Type           string      `json:"type"`
	NumResults     int         `json:"numResults,omitempty"`
	Contents       exaContents `json:"contents"`
	IncludeDomains []string    `json:"includeDomains,omitempty"`
	ExcludeDomains []string    `json:"excludeDomains,omitempty"`
}

// Keep result fields for the Canvas json output; InvokableRun limits the result count.
// Notices describe how the results were produced and are written for the
// model, so their messages are passed on with the results. Warnings describe
// the request and are meant for developers, so they are not decoded and never
// reach the model. Notices are decoded separately so a notices field in an
// unexpected shape is skipped instead of failing an otherwise good search.
type exaResponse struct {
	Results []map[string]any `json:"results"`
	Notices json.RawMessage  `json:"notices"`
}

type exaNotice struct {
	Message string `json:"message"`
}

type exaEnvelope struct {
	Notices []string         `json:"notices,omitempty"`
	Results []map[string]any `json:"results"`
	Error   string           `json:"_ERROR,omitempty"`
}

// ExaTool is the Exa web search tool. It sends POST requests to
// https://api.exa.ai/search and returns the results with their highlights.
// The API key is node configuration only and never model-visible.
type ExaTool struct {
	helper   *HTTPHelper
	apiKey   string
	defaults exaDefaults
}

var _ ToolComponent = (*ExaTool)(nil)
var _ ComponentInputResolver = (*ExaTool)(nil)
var _ ReferenceBuilder = (*ExaTool)(nil)

// NewExaTool returns an ExaTool with no API key and the default HTTPHelper.
func NewExaTool() *ExaTool {
	return newExaTool(nil, "", exaDefaults{})
}

func newExaTool(h *HTTPHelper, apiKey string, defaults exaDefaults) *ExaTool {
	if h == nil {
		h = newExaHTTPHelper()
	}
	if defaults.SearchType == "" {
		defaults.SearchType = exaSearchTypeAuto
	}
	if defaults.TopN <= 0 {
		defaults.TopN = exaDefaultTopN
	}
	return &ExaTool{helper: h, apiKey: strings.TrimSpace(apiKey), defaults: defaults}
}

// newExaHTTPHelper returns the default helper with redirects disabled: Go
// forwards custom headers such as x-api-key to a redirect target, so a
// redirect would hand the key to whatever host the Location names.
func newExaHTTPHelper() *HTTPHelper {
	helper := NewHTTPHelper()
	helper.client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return helper
}

// Info returns the tool's metadata for the chat model.
func (e *ExaTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(exaToolName, exaToolDescription, exaArgs{})
}

// InvokableRun performs the Exa search.
//
// Recoverable errors (bad arguments, missing API key, API or network failures)
// are returned as a JSON envelope with an _ERROR field and a nil Go error, so
// the ReAct agent feeds them back to the model instead of failing the run.
func (e *ExaTool) InvokableRun(ctx context.Context, argsJSON string, _ ...tool.Option) (string, error) {
	var args exaArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return exaErrJSON(fmt.Errorf("exa: parse arguments: %w", err)), nil
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return exaJSON(exaEnvelope{Results: []map[string]any{}}), nil
	}
	if e.apiKey == "" {
		return exaErrJSON(fmt.Errorf("exa: api_key is required")), nil
	}
	if !exaKeyIsWellFormed(e.apiKey) {
		// Checked before the request is built so the key never reaches
		// net/http, which would reject it as an invalid header value.
		return exaErrJSON(fmt.Errorf("exa: api_key contains control characters")), nil
	}
	// The model's objective is forwarded unchanged; a blank one is left out.
	objective := args.Objective
	if strings.TrimSpace(objective) == "" {
		objective = ""
	}
	if utf8.RuneCountInString(objective) > exaMaxObjectiveRunes {
		return exaErrJSON(fmt.Errorf("exa: objective must be at most %d characters; shorten it and retry", exaMaxObjectiveRunes)), nil
	}
	maxResults := exaMaxResultsArg(args.MaxResults, e.defaults.TopN)
	numResults := maxResults
	if numResults == exaServerDefaultNumResults {
		numResults = 0
	}

	body, err := json.Marshal(exaRequestBody{
		Query:          query,
		Objective:      objective,
		Type:           e.defaults.SearchType,
		NumResults:     numResults,
		Contents:       exaContents{Highlights: true},
		IncludeDomains: e.defaults.IncludeDomains,
		ExcludeDomains: e.defaults.ExcludeDomains,
	})
	if err != nil {
		return exaErrJSON(fmt.Errorf("exa: could not build the search request")), nil
	}
	resp, err := e.helper.Do(ctx,
		http.MethodPost, exaEndpoint, string(body), "application/json",
		map[string]string{
			"x-api-key": e.apiKey,
			"Accept":    "application/json",
			// Identifies RAGFlow to Exa so API usage can be attributed to the
			// calling product.
			"x-exa-integration": "ragflow",
		},
	)
	if err != nil {
		return exaErrJSON(exaTransportError(err)), nil
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return exaErrJSON(exaStatusError(resp.StatusCode)), nil
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, exaMaxResponseBytes+1))
	if err != nil {
		return exaErrJSON(fmt.Errorf("exa: could not read the search response; retry")), nil
	}
	if len(raw) > exaMaxResponseBytes {
		return exaErrJSON(fmt.Errorf("exa: response body exceeds %d bytes", exaMaxResponseBytes)), nil
	}
	var decoded exaResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return exaErrJSON(fmt.Errorf("exa: upstream returned a body that is not valid JSON")), nil
	}
	results := decoded.Results
	if results == nil {
		results = []map[string]any{}
	}
	if len(results) > maxResults {
		results = results[:maxResults]
	}
	return exaJSON(exaEnvelope{Notices: exaNoticeMessages(decoded.Notices), Results: results}), nil
}

// exaNoticeMessages returns the non-blank notice messages, or nil when the
// notices field is missing or not a list of notice objects.
func exaNoticeMessages(raw json.RawMessage) []string {
	var decoded []exaNotice
	if len(raw) == 0 || json.Unmarshal(raw, &decoded) != nil {
		return nil
	}
	var messages []string
	for _, notice := range decoded {
		if message := strings.TrimSpace(notice.Message); message != "" {
			messages = append(messages, message)
		}
	}
	return messages
}

// exaStatusError turns a non-2xx response into a fixed, status-only message
// the model can act on. The error body is deliberately not read or echoed: it
// can describe the request, so it must not reach the model, the canvas, or
// logs.
func exaStatusError(status int) error {
	switch status {
	case http.StatusBadRequest:
		return fmt.Errorf("exa: upstream returned 400 (request rejected, check the query and the node's domains)")
	case http.StatusUnauthorized:
		return fmt.Errorf("exa: authentication failed (401); update the node's api_key")
	case http.StatusPaymentRequired:
		return fmt.Errorf("exa: upstream returned 402 (out of credits, add credits to the Exa account)")
	case http.StatusForbidden:
		return fmt.Errorf("exa: upstream returned 403 (the api_key may not use this search, check the key's permissions)")
	case http.StatusTooManyRequests:
		return fmt.Errorf("exa: upstream returned 429 (rate limited, retry later)")
	}
	return fmt.Errorf("exa: request failed (HTTP %d); check the API status and node settings before retrying", status)
}

// exaTransportError maps a failed HTTP round trip to a fixed message that
// never includes the endpoint or the transport error text.
func exaTransportError(err error) error {
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("exa: search canceled; run the query again to retry")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("exa: search timed out; retry")
	}
	return fmt.Errorf("exa: search request failed; check network access and retry")
}

// Reject ASCII control characters U+0000 to U+001F and U+007F.
func exaKeyIsWellFormed(key string) bool {
	for _, r := range key {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// exaMaxResultsArg returns the model's result count if it gave a usable one,
// else the node's Top N, clamped to [1, exaMaxResults].
func exaMaxResultsArg(value any, topN int) int {
	n := topN
	switch v := value.(type) {
	case float64:
		return int(min(max(v, 1), exaMaxResults))
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			n = parsed
		}
	}
	return min(max(n, 1), exaMaxResults)
}

// exaDomainsArg checks a node's domain list. The list shape is checked by
// ValidateSearchFilters and stringSliceParam before this runs. Entries are
// trimmed and blanks dropped; more than exaMaxDomainFilters entries, or an
// entry holding whitespace or control characters, is rejected. The rejected
// value is never echoed.
func exaDomainsArg(name string, entries []string) ([]string, error) {
	domains := make([]string, 0, len(entries))
	for _, entry := range entries {
		domain := strings.TrimSpace(entry)
		if domain == "" {
			continue
		}
		if strings.IndexFunc(domain, func(r rune) bool { return r <= ' ' || r == 0x7f }) >= 0 {
			return nil, fmt.Errorf("exa: %s entries must be domains without spaces", name)
		}
		domains = append(domains, domain)
	}
	if len(domains) > exaMaxDomainFilters {
		return nil, fmt.Errorf("exa: %s accepts at most %d domains", name, exaMaxDomainFilters)
	}
	if len(domains) == 0 {
		return nil, nil
	}
	return domains, nil
}

// ResolveComponentInputs applies the standalone Canvas node's Query selection.
func (e *ExaTool) ResolveComponentInputs(ctx context.Context, inputs map[string]any) (map[string]any, error) {
	return resolveSearchInputs(ctx, inputs, e.defaults.Query)
}

// ComponentSpec returns the ExaSearch Canvas surface.
func (e *ExaTool) ComponentSpec() ComponentSpec {
	return ComponentSpec{
		Inputs: map[string]string{
			"query": "The search query to run with Exa.",
		},
		Outputs: map[string]string{
			"formalized_content": "Rendered Exa references for downstream prompts.",
			"json":               "Raw Exa result list.",
		},
		InputForm: map[string]any{
			searchQueryFormKey(e.defaults.Query): map[string]any{"name": "Query", "type": "line"},
		},
	}
}

func (e *ExaTool) BuildReferences(_ context.Context, envelope map[string]any) ([]map[string]any, []map[string]any) {
	return buildExaReferences(envelope)
}

func (e *ExaTool) BuildComponentOutputs(envelope map[string]any) map[string]any {
	results := envelopeSlice(envelope, "results")
	chunks, _ := buildExaReferences(envelope)
	formalized := renderSearchReferences(chunks, exaPromptMaxTokens)
	// Lead with one "Note:" line per notice, the layout the Exa SDK search
	// tools use, so a downstream prompt reads how the results were produced.
	var notes []string
	for _, notice := range envelopeSlice(envelope, "notices") {
		if message := searchReferenceText(notice); message != "" {
			notes = append(notes, "Note: "+message)
		}
	}
	if len(notes) > 0 {
		formalized = strings.Join(notes, "\n") + "\n\n" + formalized
	}
	return map[string]any{
		"formalized_content": formalized,
		"json":               results,
	}
}

// exaResultContent joins a result's highlights, falling back to its text or
// summary when the response carries those instead. Passages are separated by
// a "..." line.
func exaResultContent(result map[string]any) string {
	passages := make([]string, 0)
	if highlights, ok := result["highlights"].([]any); ok {
		for _, highlight := range highlights {
			if passage := exaPassage(searchReferenceText(highlight)); passage != "" {
				passages = append(passages, passage)
			}
		}
	}
	if len(passages) == 0 {
		for _, field := range []string{"text", "summary"} {
			if text := exaPassage(searchReferenceText(result[field])); text != "" {
				passages = append(passages, text)
				break
			}
		}
	}
	return utility.TruncateRunes(strings.Join(passages, "\n...\n"), 10000)
}

// exaPassage tidies one passage while keeping its line breaks. Exa returns
// page content as Markdown, so a passage often starts with a heading line such
// as "# Releases". Joining its lines into one would turn the whole passage
// into that heading wherever the text is rendered as Markdown. Spaces are
// collapsed within each line, and runs of blank lines become one.
func exaPassage(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" && (len(kept) == 0 || kept[len(kept)-1] == "") {
			continue
		}
		kept = append(kept, line)
	}
	for len(kept) > 0 && kept[len(kept)-1] == "" {
		kept = kept[:len(kept)-1]
	}
	return strings.Join(kept, "\n")
}

// buildExaReferences turns each usable result into the chunk/docAgg shape the
// citation path expects. A result with no highlights is dropped rather than
// stored as a blank chunk.
func buildExaReferences(envelope map[string]any) ([]map[string]any, []map[string]any) {
	results := envelopeSlice(envelope, "results")
	chunks := make([]map[string]any, 0, len(results))
	docAggs := make([]map[string]any, 0, len(results))
	for _, item := range results {
		result, ok := item.(map[string]any)
		if !ok {
			continue
		}
		content := exaResultContent(result)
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

func exaJSON(env exaEnvelope) string {
	b, _ := json.Marshal(env)
	return string(b)
}

func exaErrJSON(err error) string {
	return exaJSON(exaEnvelope{Error: err.Error()})
}
