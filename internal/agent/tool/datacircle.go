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
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

const datacircleToolName = "datacircle"

const datacircleToolDescription = `Datacircle benchmarks GTM APIs (email finders, LinkedIn profile and company data, phone finders, enrichment, web search, scraping and more) and lists every plan of each, with its price per 1,000 calls and its score out of 100. Use it to find the best or the cheapest provider for a data need.
   - Leave out api and query to list every API with its best plan.
   - Give api, an API's name or slug as that list gives them, to get its plans, best first.
   - Give query, words of a provider's or a plan's name, to find a provider's plans.
   - Sort by "score" (best first), "price" (lowest price per 1,000 first) or "provider" (A to Z).`

// datacircleMaxResults is the most plans the API returns for one call.
const datacircleMaxResults = 50

const datacirclePromptMaxTokens = 200000

var datacircleSortValues = []string{"score", "price", "provider"}

// datacircleBaseURL is the Datacircle API's base URL. Exposed as a package var
// so tests can substitute it through rewriteHostTransport.
var datacircleBaseURL = "https://api.datacircle.dev/v1"

// datacirclePlanFields are the plan fields handed to the model and the Canvas
// json output. A plan has about a hundred fields, most of them long (terms of
// use, request fields, sources), so only those that compare plans are kept.
var datacirclePlanFields = []string{
	"provider", "plan", "api", "call", "rank", "score", "perThousand", "notFoundPerThousand",
	"billing", "pay", "currency", "units", "unit", "calls", "renews", "freshness",
	"latencyMs", "perSecond", "perDay", "strengths", "pitch", "website", "pricingPage", "docs", "page",
}

// datacircleArgs is the JSON shape the model sends into InvokableRun and the
// source of the model-visible schema built by BuildToolInfo (doc, enum and
// type tags). The enum tag must list the same values in the same order as
// datacircleSortValues; TestDatacircle_Info checks that.
// max_results is decoded loosely: a missing, blank or non-numeric value means
// "use the node's Top N" rather than failing the run.
type datacircleArgs struct {
	API        string `json:"api,omitempty" doc:"The API whose plans to give, its name or slug, such as \"Employee email\" or \"email-finder\". Leave it and query out to list every API."`
	Query      string `json:"query,omitempty" doc:"Words that must all appear in the provider's or the plan's name, such as a provider's name."`
	Sort       string `json:"sort,omitempty" doc:"How to order the plans: \"score\" (default) best first, \"price\" lowest price per 1,000 first, \"provider\" A to Z." enum:"score,price,provider"`
	MaxResults any    `json:"max_results,omitempty" doc:"Number of plans to return, 1 to 50. Leave it out to use the Top N set on the node." type:"integer"`
}

// datacircleDefaults holds the node-level configuration. API is used when a
// call names no API, so a Canvas node set to one API searches only its plans.
type datacircleDefaults struct {
	API  string
	Sort string
	TopN int
}

type datacirclePlansResponse struct {
	Total int              `json:"total"`
	Plans []map[string]any `json:"plans"`
}

// DatacircleTool searches the GTM API plans Datacircle benchmarks. It GETs
// https://api.datacircle.dev/v1/apis when given no API and no words, else
// /v1/plans. The API is open and takes no key.
type DatacircleTool struct {
	helper   *HTTPHelper
	defaults datacircleDefaults
}

var _ ToolComponent = (*DatacircleTool)(nil)
var _ ReferenceBuilder = (*DatacircleTool)(nil)

// NewDatacircleTool returns a DatacircleTool with the default HTTPHelper.
func NewDatacircleTool() *DatacircleTool {
	return newDatacircleTool(nil, datacircleDefaults{})
}

// NewDatacircleToolWith returns a DatacircleTool that uses the provided
// HTTPHelper. Useful for tests that want to inject a custom transport.
func NewDatacircleToolWith(h *HTTPHelper) *DatacircleTool {
	return newDatacircleTool(h, datacircleDefaults{})
}

func newDatacircleTool(h *HTTPHelper, defaults datacircleDefaults) *DatacircleTool {
	if h == nil {
		h = NewHTTPHelper()
	}
	if defaults.Sort == "" {
		defaults.Sort = "score"
	}
	if defaults.TopN <= 0 {
		defaults.TopN = 10
	}
	return &DatacircleTool{helper: h, defaults: defaults}
}

// Info returns the tool's metadata for the chat model.
func (d *DatacircleTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(datacircleToolName, datacircleToolDescription, datacircleArgs{})
}

// InvokableRun lists the APIs or searches the plans.
//
// Recoverable errors (bad arguments, API or network failures) are returned as
// a JSON envelope with an _ERROR field and a nil Go error, so the ReAct agent
// feeds them back to the model instead of failing the run, matching SofyaTool.
func (d *DatacircleTool) InvokableRun(ctx context.Context, argsJSON string, _ ...tool.Option) (string, error) {
	var args datacircleArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return datacircleErrJSON(fmt.Errorf("datacircle: parse arguments: %w", err)), nil
	}
	api := strings.TrimSpace(args.API)
	if api == "" {
		api = d.defaults.API
	}
	query := strings.TrimSpace(args.Query)
	if api == "" && query == "" {
		return d.listAPIs(ctx), nil
	}

	sortBy, err := validateSearchEnumArg(datacircleToolName, "sort", args.Sort, datacircleSortValues, d.defaults.Sort, true)
	if err != nil {
		return datacircleErrJSON(err), nil
	}
	params := url.Values{}
	if api != "" {
		params.Set("api", api)
	}
	if query != "" {
		params.Set("query", query)
	}
	params.Set("sort", sortBy)
	params.Set("limit", strconv.Itoa(datacircleMaxResultsArg(args.MaxResults, d.defaults.TopN)))

	var raw datacirclePlansResponse
	if err := d.get(ctx, "/plans?"+params.Encode(), &raw); err != nil {
		return datacircleErrJSON(err), nil
	}
	plans := make([]map[string]any, 0, len(raw.Plans))
	for _, plan := range raw.Plans {
		plans = append(plans, pickSearchFields(plan, datacirclePlanFields))
	}
	return datacircleJSON(map[string]any{"total": raw.Total, "plans": plans}), nil
}

func (d *DatacircleTool) listAPIs(ctx context.Context) string {
	var apis []map[string]any
	if err := d.get(ctx, "/apis", &apis); err != nil {
		return datacircleErrJSON(err)
	}
	if apis == nil {
		apis = []map[string]any{}
	}
	return datacircleJSON(map[string]any{"apis": apis})
}

// get calls the Datacircle API and decodes its JSON answer into out. An
// answer other than 2xx carries the API's own error message, which says what
// to change (an unknown api lists the names it takes).
func (d *DatacircleTool) get(ctx context.Context, path string, out any) error {
	return getSearchJSON(ctx, d.helper, datacircleToolName, datacircleBaseURL+path,
		"RAGFlow datacircle-integration/infiniflow-ragflow", out)
}

// datacircleMaxResultsArg returns the model's plan count if it gave a usable
// one, else the node's Top N, clamped to [1, 50].
func datacircleMaxResultsArg(value any, topN int) int {
	return parseClampedIntArg(value, topN, 1, datacircleMaxResults, false)
}

// ComponentSpec returns the Datacircle Canvas surface.
func (d *DatacircleTool) ComponentSpec() ComponentSpec {
	return ComponentSpec{
		Inputs: map[string]string{
			"api":   "The API whose plans to give, its name or slug. Empty, with an empty query, lists every API.",
			"query": "Words of a provider's or a plan's name.",
			"sort":  `Plan order: "score", "price" or "provider".`,
		},
		Outputs: map[string]string{
			"formalized_content": "Rendered Datacircle references for downstream prompts.",
			"json":               "The APIs or the plans found.",
		},
		InputForm: map[string]any{
			"api":   map[string]any{"name": "API", "type": "line"},
			"query": map[string]any{"name": "Query", "type": "line"},
			"sort": map[string]any{
				"name":    "Sort",
				"type":    "options",
				"value":   "score",
				"options": datacircleSortValues,
			},
		},
	}
}

func (d *DatacircleTool) BuildReferences(_ context.Context, envelope map[string]any) ([]map[string]any, []map[string]any) {
	return buildDatacircleReferences(envelope)
}

func (d *DatacircleTool) BuildComponentOutputs(envelope map[string]any) map[string]any {
	results := envelopeSlice(envelope, "plans")
	if _, listed := envelope["apis"]; listed {
		results = envelopeSlice(envelope, "apis")
	}
	chunks, _ := buildDatacircleReferences(envelope)
	return map[string]any{
		"formalized_content": renderSearchReferences(chunks, datacirclePromptMaxTokens),
		"json":               results,
	}
}

// buildDatacircleReferences makes one reference per plan, linking the plan's
// page on datacircle.dev, or one per API, linking its best page or its sheet.
func buildDatacircleReferences(envelope map[string]any) ([]map[string]any, []map[string]any) {
	var references []searchReference
	for _, item := range envelopeSlice(envelope, "plans") {
		plan, ok := item.(map[string]any)
		if !ok {
			continue
		}
		title := strings.Join(nonEmptySearchTexts(datacircleText(plan["provider"]), datacircleText(plan["plan"])), ", ")
		if api := datacircleText(plan["api"]); api != "" {
			title += " (" + api + ")"
		}
		references = append(references, searchReference{title, datacircleText(plan["page"]), datacirclePlanText(plan)})
	}
	for _, item := range envelopeSlice(envelope, "apis") {
		api, ok := item.(map[string]any)
		if !ok {
			continue
		}
		page := datacircleText(api["bestPage"])
		if page == "" {
			page = datacircleText(api["sheetPage"])
		}
		references = append(references, searchReference{datacircleText(api["api"]), page, datacircleAPIText(api)})
	}

	references = slices.DeleteFunc(references, func(ref searchReference) bool { return ref.title == "" })
	return buildReferenceChunks(references)
}

// datacirclePlanText renders a plan as the sentences a prompt reads.
func datacirclePlanText(plan map[string]any) string {
	parts := nonEmptySearchTexts(
		labeledSearchText("API: ", datacircleText(plan["api"])),
		labeledSearchText("Provider: ", datacircleText(plan["provider"])),
		labeledSearchText("Plan: ", datacircleText(plan["plan"])),
		labeledSearchText("Call: ", datacircleText(plan["call"])),
		labeledSearchText("Rank: ", datacircleText(plan["rank"])),
		labeledSearchText("Score out of 100: ", datacircleText(plan["score"])),
		labeledSearchText("Price per 1,000 in USD: ", datacircleText(plan["perThousand"])),
		labeledSearchText("Price per 1,000 not found in USD: ", datacircleText(plan["notFoundPerThousand"])),
		labeledSearchText("Billing: ", datacircleText(plan["billing"])),
		labeledSearchText("Pay: ", datacirclePay(plan)),
		labeledSearchText("Calls: ", datacircleText(plan["calls"])),
		labeledSearchText("Renews: ", datacircleText(plan["renews"])),
		labeledSearchText("Freshness: ", datacircleText(plan["freshness"])),
		labeledSearchText("Median latency in ms: ", datacircleText(plan["latencyMs"])),
		labeledSearchText("Calls per second: ", datacircleText(plan["perSecond"])),
		labeledSearchText("Strengths: ", datacircleList(plan["strengths"])),
		labeledSearchText("Pitch: ", datacircleText(plan["pitch"])),
		labeledSearchText("Website: ", datacircleText(plan["website"])),
		labeledSearchText("Pricing page: ", datacircleText(plan["pricingPage"])),
		labeledSearchText("Docs: ", datacircleText(plan["docs"])),
	)
	return strings.Join(parts, "\n")
}

// datacircleAPIText renders an API of the list with its best plan.
func datacircleAPIText(api map[string]any) string {
	parts := nonEmptySearchTexts(
		labeledSearchText("API: ", datacircleText(api["api"])),
		labeledSearchText("Slug: ", datacircleText(api["slug"])),
		labeledSearchText("Plans: ", datacircleText(api["plans"])),
		labeledSearchText("Providers: ", datacircleText(api["providers"])),
	)
	if best, ok := api["best"].(map[string]any); ok {
		parts = append(parts, nonEmptySearchTexts(
			labeledSearchText("Best provider: ", datacircleText(best["provider"])),
			labeledSearchText("Best plan: ", datacircleText(best["plan"])),
			labeledSearchText("Best score out of 100: ", datacircleText(best["score"])),
			labeledSearchText("Best price per 1,000 in USD: ", datacircleText(best["perThousand"])),
		)...)
	}
	return strings.Join(parts, "\n")
}

// datacircleText renders a field's value; numbers keep their plain decimal
// form (300000, not 3e+05).
func datacircleText(value any) string {
	switch v := value.(type) {
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case json.Number:
		return v.String()
	}
	return searchReferenceText(value)
}

// datacirclePay renders the plan's price in its own currency, "39 USD".
func datacirclePay(plan map[string]any) string {
	pay := datacircleText(plan["pay"])
	if pay == "" {
		return ""
	}
	return strings.TrimSpace(pay + " " + datacircleText(plan["currency"]))
}

func datacircleList(value any) string {
	items, ok := value.([]any)
	if !ok {
		return datacircleText(value)
	}
	texts := make([]string, 0, len(items))
	for _, item := range items {
		if text := datacircleText(item); text != "" {
			texts = append(texts, text)
		}
	}
	return strings.Join(texts, ", ")
}

// datacircleJSON encodes the tool's result: {"apis": [...]} when it lists the
// APIs, {"total": n, "plans": [...]} when it searches the plans, or {"_ERROR": "..."}.
func datacircleJSON(env map[string]any) string {
	return marshalSearchEnvelope(datacircleToolName, env)
}

func datacircleErrJSON(err error) string {
	return datacircleJSON(map[string]any{"_ERROR": err.Error()})
}
