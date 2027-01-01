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
	"strconv"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

const skipTheRestToolName = "skip_the_rest"

const skipTheRestToolDescription = `Skip The Rest finds online business software (booking, CRM, help desk, forms, invoicing, newsletters, e-signing, time tracking and more) and works out what it costs for a team. The price for the team comes with the page of the software's maker that shows it and the day it was last seen there: pass both on with the price. What other team sizes pay is there to compare and has no page of its own.
   - operation "find" (default): query is what the software has to do, in plain words, with the budget if there is one. Returns up to three tools, best fit first.
   - operation "cost": query is the name of one tool. Returns what it costs for that many people and how the sum is made.
   - operation "compare": query is two to four names of tools of one kind, separated by commas.
   - Give people whenever the size of the team is known, because most prices depend on it.`

// skipTheRestUserAgent identifies RAGFlow to Skip The Rest.
const skipTheRestUserAgent = "RAGFlow skip-the-rest-integration/infiniflow-ragflow"

// skipTheRestMaxPeople keeps a mistyped team size from reaching the API.
const skipTheRestMaxPeople = 100000

var skipTheRestOperations = []string{"find", "cost", "compare"}

// skipTheRestBaseURL is the API's base URL. Exposed as a package var so tests
// can substitute it through rewriteHostTransport.
var skipTheRestBaseURL = "https://skiptherest.com/api"

// skipTheRestToolFields are the fields of a tool handed to the model and the
// Canvas json output; the rest is about how the answer was reached.
var skipTheRestToolFields = []string{
	"name", "is", "costs", "surely_fits", "over_the_first", "checks_failed",
	"take_it_if", "leave_it_if", "with_more_or_less", "for", "page",
}

// skipTheRestArgs is the JSON shape the model sends into InvokableRun and the
// source of the model-visible schema built by BuildToolInfo. The enum tag must
// list the same values in the same order as skipTheRestOperations;
// TestSkipTheRest_Info checks that.
// people is decoded loosely: a missing, blank or non-numeric value means
// "use the node's Team size" rather than failing the run.
type skipTheRestArgs struct {
	Query     string `json:"query" doc:"For find: what the software has to do, with the budget if there is one, such as \"send invoices, under $50 a month\". For cost: the name of one tool. For compare: two to four names, separated by commas." required:"true"`
	Operation string `json:"operation,omitempty" doc:"\"find\" (default) software for a need, \"cost\" of one named tool, or \"compare\" named tools." enum:"find,cost,compare"`
	Kind      string `json:"kind,omitempty" doc:"For find, only after an answer that listed kinds: the kind of software meant, spelled as in that list."`
	People    any    `json:"people,omitempty" doc:"Number of people who will use the software. Leave it out when unknown." type:"integer"`
}

// skipTheRestDefaults holds the node-level configuration. People is 0 when the
// size of the team is not set.
type skipTheRestDefaults struct {
	Operation string
	People    int
}

// SkipTheRestTool asks the public Skip The Rest API. The API takes no key.
type SkipTheRestTool struct {
	helper   *HTTPHelper
	defaults skipTheRestDefaults
}

var _ ToolComponent = (*SkipTheRestTool)(nil)
var _ ReferenceBuilder = (*SkipTheRestTool)(nil)

// NewSkipTheRestTool returns a SkipTheRestTool with the default HTTPHelper.
func NewSkipTheRestTool() *SkipTheRestTool {
	return newSkipTheRestTool(nil, skipTheRestDefaults{})
}

func newSkipTheRestTool(h *HTTPHelper, defaults skipTheRestDefaults) *SkipTheRestTool {
	if h == nil {
		h = NewHTTPHelper()
	}
	if defaults.Operation == "" {
		defaults.Operation = "find"
	}
	return &SkipTheRestTool{helper: h, defaults: defaults}
}

// Info returns the tool's metadata for the chat model.
func (s *SkipTheRestTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(skipTheRestToolName, skipTheRestToolDescription, skipTheRestArgs{})
}

// InvokableRun finds, prices or compares software.
//
// Recoverable errors (bad arguments, API or network failures) are returned as
// a JSON envelope with an _ERROR field and a nil Go error, so the ReAct agent
// feeds them back to the model instead of failing the run, matching
// DatacircleTool.
func (s *SkipTheRestTool) InvokableRun(ctx context.Context, argsJSON string, _ ...tool.Option) (string, error) {
	var args skipTheRestArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return skipTheRestErrJSON(fmt.Errorf("skip_the_rest: parse arguments: %w", err)), nil
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return skipTheRestErrJSON(fmt.Errorf("skip_the_rest: query is required")), nil
	}
	operation, err := validateSearchEnumArg(skipTheRestToolName, "operation", args.Operation, skipTheRestOperations, s.defaults.Operation, true)
	if err != nil {
		return skipTheRestErrJSON(err), nil
	}

	params := url.Values{}
	switch operation {
	case "cost":
		params.Set("tool", query)
	case "compare":
		params.Set("tools", query)
	default:
		params.Set("words", query)
		if kind := strings.TrimSpace(args.Kind); kind != "" {
			params.Set("kind", kind)
		}
	}
	if people := skipTheRestPeopleArg(args.People, s.defaults.People); people > 0 {
		params.Set("people", strconv.Itoa(people))
	}

	var raw map[string]any
	requestURL := skipTheRestBaseURL + "/" + operation + "?" + params.Encode()
	if err := getSearchJSON(ctx, s.helper, skipTheRestToolName, requestURL, skipTheRestUserAgent, &raw); err != nil {
		return skipTheRestErrJSON(err), nil
	}
	return skipTheRestEnvelope(operation, raw), nil
}

// skipTheRestEnvelope brings the three answers to one shape: "says" sums the
// answer up in words, "tools" holds the tools it is about.
func skipTheRestEnvelope(operation string, raw map[string]any) string {
	var found []any
	switch operation {
	case "cost":
		// An answer without a name is no tool; it must not become an empty one.
		if searchReferenceText(raw["name"]) != "" {
			found = []any{raw}
		}
	case "compare":
		found = envelopeSlice(raw, "tools")
	default:
		found = envelopeSlice(raw, "first")
	}
	tools := make([]map[string]any, 0, len(found))
	for _, item := range found {
		if entry, ok := item.(map[string]any); ok {
			picked := pickSearchFields(entry, skipTheRestToolFields)
			// A comparison names the team size once, for all its tools.
			if size := searchReferenceText(raw["for"]); size != "" && picked["for"] == nil {
				picked["for"] = size
			}
			tools = append(tools, picked)
		}
	}
	says := strings.Join(nonEmptySearchTexts(
		searchReferenceText(raw["says"]), searchReferenceText(raw["answer"]),
	), " ")
	if says == "" && len(tools) == 0 {
		return skipTheRestErrJSON(fmt.Errorf("skip_the_rest: the answer of the API holds no tools"))
	}
	envelope := map[string]any{"tools": tools}
	if says != "" {
		envelope["says"] = says
	}
	if others := skipTheRestNames(raw["others_that_fit"]); len(others) > 0 {
		envelope["also_fit"] = others
	}
	if kinds := skipTheRestKinds(raw["kinds"]); len(kinds) > 0 {
		envelope["kinds"] = kinds
	}
	return marshalSearchEnvelope(skipTheRestToolName, envelope)
}

// skipTheRestPeopleArg returns the model's team size if it gave a usable one,
// else the node's. 0 means unknown.
func skipTheRestPeopleArg(value any, fallback int) int {
	people := parseClampedIntArg(value, 0, 0, skipTheRestMaxPeople+1, false)
	if people == 0 || people > skipTheRestMaxPeople {
		return fallback
	}
	return people
}

// ComponentSpec returns the Skip The Rest Canvas surface.
func (s *SkipTheRestTool) ComponentSpec() ComponentSpec {
	return ComponentSpec{
		Inputs: map[string]string{
			"query":     "A need in plain words, the name of one tool, or two to four names separated by commas.",
			"operation": `What to do with the query: "find", "cost" or "compare".`,
			"people":    "Number of people who will use the software.",
		},
		Outputs: map[string]string{
			"formalized_content": "Rendered Skip The Rest references for downstream prompts.",
			"json":               "The tools found, each with its price and the page that shows it.",
		},
		InputForm: map[string]any{
			"query": map[string]any{"name": "Query", "type": "line"},
			"operation": map[string]any{
				"name":    "Operation",
				"type":    "options",
				"value":   "find",
				"options": skipTheRestOperations,
			},
			"people": map[string]any{"name": "Team size", "type": "number"},
		},
	}
}

func (s *SkipTheRestTool) BuildReferences(_ context.Context, envelope map[string]any) ([]map[string]any, []map[string]any) {
	return buildSkipTheRestReferences(envelope)
}

// BuildComponentOutputs puts the sentence that sums the answer up in front of
// the references. When the need was not understood it stands alone, with the
// kinds of software it asks to choose from.
func (s *SkipTheRestTool) BuildComponentOutputs(envelope map[string]any) map[string]any {
	chunks, _ := buildSkipTheRestReferences(envelope)
	content := nonEmptySearchTexts(
		searchReferenceText(envelope["says"]),
		labeledSearchText("Kinds: ", skipTheRestKindsText(envelope["kinds"])),
		renderSearchReferences(chunks, searchPromptMaxTokens),
	)
	return map[string]any{
		"formalized_content": strings.Join(content, "\n"),
		"json":               envelopeSlice(envelope, "tools"),
	}
}

// buildSkipTheRestReferences makes one reference per tool, linking its page on
// skiptherest.com, which links every price to the maker's own page.
func buildSkipTheRestReferences(envelope map[string]any) ([]map[string]any, []map[string]any) {
	var references []searchReference
	for _, item := range envelopeSlice(envelope, "tools") {
		if entry, ok := item.(map[string]any); ok && searchReferenceText(entry["name"]) != "" {
			references = append(references, searchReference{
				title:   searchReferenceText(entry["name"]),
				url:     searchReferenceText(entry["page"]),
				content: skipTheRestToolText(entry),
			})
		}
	}
	return buildReferenceChunks(references)
}

// skipTheRestToolText renders a tool as the lines a prompt reads.
func skipTheRestToolText(entry map[string]any) string {
	costs, _ := entry["costs"].(map[string]any)
	source := ""
	if seen := envelopeSlice(costs, "seen_at"); len(seen) > 0 {
		if first, ok := seen[0].(map[string]any); ok {
			source = searchReferenceText(first["page"])
			if day := searchReferenceText(first["seen"]); source != "" && day != "" {
				source += " (seen " + day + ")"
			}
		}
	}
	price := searchReferenceText(costs["says"])
	if price == "" {
		price = "not found"
	}
	certain := ""
	if fits, ok := entry["surely_fits"].(bool); ok && !fits {
		certain = "not certain, a fact about it was not found"
	}
	return strings.Join(nonEmptySearchTexts(
		labeledSearchText("Tool: ", searchReferenceText(entry["name"])),
		labeledSearchText("What it is: ", searchReferenceText(entry["is"])),
		labeledSearchText("Price for: ", searchReferenceText(entry["for"])),
		"Price: "+price,
		labeledSearchText("Plan: ", searchReferenceText(costs["plan"])),
		labeledSearchText("How the price is made up: ", searchReferenceText(costs["how"])),
		labeledSearchText("Price seen at: ", source),
		labeledSearchText("Other team sizes: ", skipTheRestOtherSizes(entry["with_more_or_less"])),
		labeledSearchText("Fits: ", certain),
		labeledSearchText("Against the first: ", searchReferenceText(entry["over_the_first"])),
		labeledSearchText("Lacks: ", skipTheRestList(entry["checks_failed"])),
		labeledSearchText("Take it if: ", skipTheRestList(entry["take_it_if"])),
		labeledSearchText("Leave it if: ", skipTheRestList(entry["leave_it_if"])),
	), "\n")
}

// skipTheRestOtherSizes renders what the same tool costs with more or fewer
// people, "1 person: free; 20 people: $240 a month".
func skipTheRestOtherSizes(value any) string {
	items, _ := value.([]any)
	texts := make([]string, 0, len(items))
	for _, item := range items {
		if entry, ok := item.(map[string]any); ok {
			size, costs := searchReferenceText(entry["for"]), searchReferenceText(entry["costs"])
			if size != "" && costs != "" {
				texts = append(texts, size+": "+costs)
			}
		}
	}
	return strings.Join(texts, "; ")
}

func skipTheRestNames(value any) []string {
	items, _ := value.([]any)
	names := make([]string, 0, len(items))
	for _, item := range items {
		if entry, ok := item.(map[string]any); ok {
			if name := searchReferenceText(entry["name"]); name != "" {
				names = append(names, name)
			}
		}
	}
	return names
}

// skipTheRestKinds keeps what is needed to choose a kind of software: the
// value to ask again with and its name.
func skipTheRestKinds(value any) []map[string]any {
	items, _ := value.([]any)
	kinds := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if entry, ok := item.(map[string]any); ok {
			if kind := searchReferenceText(entry["kind"]); kind != "" {
				kinds = append(kinds, map[string]any{"kind": kind, "name": searchReferenceText(entry["name"])})
			}
		}
	}
	return kinds
}

// skipTheRestKindsText renders the kinds as "small-crm (CRM for small teams)".
func skipTheRestKindsText(value any) string {
	items, _ := value.([]any)
	texts := make([]string, 0, len(items))
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		text := searchReferenceText(entry["kind"])
		if name := searchReferenceText(entry["name"]); text != "" && name != "" {
			text += " (" + name + ")"
		}
		if text != "" {
			texts = append(texts, text)
		}
	}
	return strings.Join(texts, "; ")
}

func skipTheRestList(value any) string {
	items, _ := value.([]any)
	texts := make([]string, 0, len(items))
	for _, item := range items {
		if text := searchReferenceText(item); text != "" {
			texts = append(texts, text)
		}
	}
	return strings.Join(texts, "; ")
}

func skipTheRestErrJSON(err error) string {
	return marshalSearchEnvelope(skipTheRestToolName, map[string]any{"_ERROR": err.Error()})
}
