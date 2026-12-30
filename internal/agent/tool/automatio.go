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
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

const (
	automatioProvider   = "automatio"
	automatioToolName   = "automatio_search"
	automatioEndpoint   = "https://automatio.ai/api/v1/tools/web_search"
	automatioMaxResults = 10
	automatioTimeout    = 60 * time.Second

	automatioToolDescription = `Automatio searches the web and returns ranked results with titles, URLs, short previews and, when known, a date. The previews are not the text of the pages. Use a focused query of the most important terms.`
)

var (
	automatioStatusErrors = map[int]string{
		http.StatusBadRequest:      "request rejected (400); check the query, country and language",
		http.StatusUnauthorized:    "authentication failed (401); update the node's api_key",
		http.StatusPaymentRequired: "out of credits (402); add credits or raise the key's spending limit at automatio.ai",
		http.StatusForbidden:       "access denied (403); allow data tools for this API key",
		http.StatusTooManyRequests: "rate limited (429); retry later",
	}
	automatioContentKeys = []string{"description"}
	automatioURLKeys     = []string{"url"}
)

type automatioArgs struct {
	Query      string `json:"query" doc:"The keywords to search the web for with Automatio. The most important words/terms (and synonyms) from the original request." required:"true"`
	MaxResults any    `json:"max_results,omitempty" doc:"Number of results to return, 1 to 10. Leave it out to use the Top N set on the node." type:"integer"`
}

type automatioDefaults struct {
	Country  string
	Language string
	TopN     int
	Query    string
}

type automatioRequest struct {
	Query    string `json:"query"`
	Country  string `json:"country,omitempty"`
	Language string `json:"language,omitempty"`
}

type automatioResponse struct {
	Success bool `json:"success"`
	Data    *struct {
		Results []automatioResult `json:"results"`
	} `json:"data"`
}

type automatioResult struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Description string `json:"description"`
	Date        string `json:"date"`
}

// AutomatioTool searches the web through the Automatio REST API.
type AutomatioTool struct {
	helper   *HTTPHelper
	apiKey   string
	defaults automatioDefaults
}

var (
	_ ToolComponent          = (*AutomatioTool)(nil)
	_ ReferenceBuilder       = (*AutomatioTool)(nil)
	_ ComponentInputResolver = (*AutomatioTool)(nil)
)

func NewAutomatioTool() *AutomatioTool {
	return newAutomatioTool(nil, "", automatioDefaults{})
}

func newAutomatioTool(h *HTTPHelper, apiKey string, defaults automatioDefaults) *AutomatioTool {
	ownHelper := h == nil
	h, apiKey, _, defaults.TopN = initSearchToolBase(h, true, apiKey, "", "", defaults.TopN, automatioMaxResults)
	if ownHelper {
		// A search can outlast the helper's 30 second default.
		h.client.Timeout = automatioTimeout
	}
	return &AutomatioTool{helper: h, apiKey: apiKey, defaults: defaults}
}

func (a *AutomatioTool) ResolveComponentInputs(ctx context.Context, inputs map[string]any) (map[string]any, error) {
	return resolveSearchInputs(ctx, inputs, a.defaults.Query)
}

func (a *AutomatioTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(automatioToolName, automatioToolDescription, automatioArgs{})
}

func (a *AutomatioTool) InvokableRun(ctx context.Context, argsJSON string, _ ...tool.Option) (string, error) {
	var args automatioArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return marshalSearchError(fmt.Errorf("automatio: parse arguments: %w", err)), nil
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return marshalSearchResults([]map[string]any{}), nil
	}
	if a.apiKey == "" {
		return marshalSearchError(fmt.Errorf("automatio: api_key is required")), nil
	}
	maxResults := parseClampedIntArg(args.MaxResults, a.defaults.TopN, 1, automatioMaxResults, false)
	results, err := a.fetchResults(ctx, query, maxResults)
	if err != nil {
		return marshalSearchError(err), nil
	}
	return marshalSearchResults(results), nil
}

func (a *AutomatioTool) fetchResults(ctx context.Context, query string, maxResults int) ([]map[string]any, error) {
	body, err := json.Marshal(automatioRequest{Query: query, Country: a.defaults.Country, Language: a.defaults.Language})
	if err != nil {
		return nil, fmt.Errorf("automatio: encode request: %w", err)
	}
	// Each search is billed; HTTPHelper does not retry a POST.
	resp, err := a.helper.Do(ctx, http.MethodPost, automatioEndpoint, string(body), "application/json", map[string]string{
		"Authorization": "Bearer " + a.apiKey,
		"Accept":        "application/json",
	})
	if err != nil {
		return nil, formatSearchTransportError(automatioProvider, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, formatSearchStatusError(automatioProvider, resp.StatusCode, automatioStatusErrors, "%s: request failed (HTTP %d); retry later")
	}
	raw, err := readBoundedBody(resp.Body, searchMaxResponseBytes, automatioProvider, "could not read the search response; retry")
	if err != nil {
		return nil, err
	}
	var decoded automatioResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("automatio: decode response: %w", err)
	}
	if !decoded.Success || decoded.Data == nil {
		return nil, fmt.Errorf("automatio: the search did not succeed; retry later")
	}
	results := make([]map[string]any, 0, min(len(decoded.Data.Results), maxResults))
	for _, item := range decoded.Data.Results {
		if len(results) == maxResults {
			break
		}
		if item.URL == "" {
			continue
		}
		result := map[string]any{"title": item.Title, "url": item.URL, "description": item.Description}
		if item.Date != "" {
			result["date"] = item.Date
		}
		results = append(results, result)
	}
	return results, nil
}

func (a *AutomatioTool) ComponentSpec() ComponentSpec {
	return buildSearchToolComponentSpec(searchSpecConfig{
		Provider:     "Automatio",
		QueryFormKey: searchQueryFormKey(a.defaults.Query),
		JSONDesc:     "Automatio search result list.",
	})
}

func (a *AutomatioTool) BuildReferences(_ context.Context, envelope map[string]any) ([]map[string]any, []map[string]any) {
	return buildSearchReferenceChunks(envelope, automatioContentKeys, automatioURLKeys)
}

func (a *AutomatioTool) BuildComponentOutputs(envelope map[string]any) map[string]any {
	return buildSearchComponentOutputs(envelope, automatioContentKeys, automatioURLKeys, searchPromptMaxTokens)
}
