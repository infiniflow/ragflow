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
	"net/url"
	"strconv"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

const skipTheRestToolName = "skip_the_rest"

const skipTheRestToolDescription = `Skip The Rest finds online business software (booking, CRM, help desk, forms, invoicing, newsletters, e-signing, time tracking and more) and works out what it costs for a team. Every price comes with the page of the software's maker that shows it and the day it was last seen there: pass both on with the price.
   - operation "find" (default): query is what the software has to do, in plain words, with the budget if there is one. Returns up to three tools, best fit first.
   - operation "cost": query is the name of one tool. Returns what it costs for that many people and how the sum is made.
   - operation "compare": query is two to four names of tools of one kind, separated by commas.
   - Give people whenever the size of the team is known, because most prices depend on it.`

const skipTheRestPromptMaxTokens = 200000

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
	operation, err := skipTheRestOperationArg(args.Operation, s.defaults.Operation)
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
	if err := s.get(ctx, "/"+operation+"?"+params.Encode(), &raw); err != nil {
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
			tools = append(tools, skipTheRestTrimTool(entry))
		}
	}
	says := strings.Join(skipTheRestNonEmpty(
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
	return skipTheRestJSON(envelope)
}

// get calls the API and decodes its JSON answer into out. An answer other than
// 2xx carries the API's own error message, which says what to change.
func (s *SkipTheRestTool) get(ctx context.Context, path string, out any) error {
	resp, err := s.helper.Do(ctx, http.MethodGet, skipTheRestBaseURL+path, "", "",
		map[string]string{
			"Accept": "application/json",
			// Identifies RAGFlow to Skip The Rest.
			"User-Agent": "RAGFlow skip-the-rest-integration/infiniflow-ragflow",
		},
	)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr struct {
			Error string `json:"error"`
		}
		if json.NewDecoder(resp.Body).Decode(&apiErr) == nil && strings.TrimSpace(apiErr.Error) != "" {
			return fmt.Errorf("skip_the_rest: upstream returned %d: %s", resp.StatusCode, apiErr.Error)
		}
		return fmt.Errorf("skip_the_rest: upstream returned %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("skip_the_rest: decode response: %w", err)
	}
	return nil
}

// skipTheRestOperationArg normalizes a model-supplied operation. Blank means
// the node's operation; anything else must be a known value.
func skipTheRestOperationArg(value, fallback string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" {
		return fallback, nil
	}
	for _, operation := range skipTheRestOperations {
		if v == operation {
			return v, nil
		}
	}
	return "", fmt.Errorf("skip_the_rest: operation %q is not supported, it should be one of %v", value, skipTheRestOperations)
}

// skipTheRestPeopleArg returns the model's team size if it gave a usable one,
// else the node's. 0 means unknown.
func skipTheRestPeopleArg(value any, fallback int) int {
	people := 0
	switch v := value.(type) {
	case float64:
		people = int(v)
	case string:
		people, _ = strconv.Atoi(strings.TrimSpace(v))
	}
	if people < 1 || people > skipTheRestMaxPeople {
		return fallback
	}
	return people
}

func skipTheRestTrimTool(entry map[string]any) map[string]any {
	out := make(map[string]any, len(skipTheRestToolFields))
	for _, key := range skipTheRestToolFields {
		if value, ok := entry[key]; ok && value != nil {
			out[key] = value
		}
	}
	return out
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
	content := skipTheRestNonEmpty(
		searchReferenceText(envelope["says"]),
		skipTheRestLabeled("Kinds: ", skipTheRestKindsText(envelope["kinds"])),
		renderSearchReferences(chunks, skipTheRestPromptMaxTokens),
	)
	return map[string]any{
		"formalized_content": strings.Join(content, "\n"),
		"json":               envelopeSlice(envelope, "tools"),
	}
}

// buildSkipTheRestReferences makes one reference per tool, linking its page on
// skiptherest.com, which links every price to the maker's own page.
func buildSkipTheRestReferences(envelope map[string]any) ([]map[string]any, []map[string]any) {
	found := envelopeSlice(envelope, "tools")
	chunks := make([]map[string]any, 0, len(found))
	docAggs := make([]map[string]any, 0, len(found))
	for _, item := range found {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		title := searchReferenceText(entry["name"])
		page := searchReferenceText(entry["page"])
		content := skipTheRestToolText(entry)
		if title == "" || content == "" {
			continue
		}
		documentID, displayID := referenceIDs(page, content)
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
			"url":           page,
		})
		docAggs = append(docAggs, map[string]any{
			"doc_name": title,
			"doc_id":   documentID,
			"count":    1,
			"url":      page,
		})
	}
	return chunks, docAggs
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
	return strings.Join(skipTheRestNonEmpty(
		skipTheRestLabeled("Tool: ", searchReferenceText(entry["name"])),
		skipTheRestLabeled("What it is: ", searchReferenceText(entry["is"])),
		skipTheRestLabeled("Price for: ", searchReferenceText(entry["for"])),
		"Price: "+price,
		skipTheRestLabeled("Plan: ", searchReferenceText(costs["plan"])),
		skipTheRestLabeled("How the price is made up: ", searchReferenceText(costs["how"])),
		skipTheRestLabeled("Price seen at: ", source),
		skipTheRestLabeled("Other team sizes: ", skipTheRestOtherSizes(entry["with_more_or_less"])),
		skipTheRestLabeled("Fits: ", certain),
		skipTheRestLabeled("Against the first: ", searchReferenceText(entry["over_the_first"])),
		skipTheRestLabeled("Lacks: ", skipTheRestList(entry["checks_failed"])),
		skipTheRestLabeled("Take it if: ", skipTheRestList(entry["take_it_if"])),
		skipTheRestLabeled("Leave it if: ", skipTheRestList(entry["leave_it_if"])),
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

func skipTheRestLabeled(label, value string) string {
	if value == "" {
		return ""
	}
	return label + value
}

func skipTheRestNonEmpty(values ...string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// skipTheRestJSON encodes the tool's result: {"says": "...", "tools": [...]}
// or {"_ERROR": "..."}.
func skipTheRestJSON(envelope map[string]any) string {
	b, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Sprintf(`{"_ERROR":"skip_the_rest: marshal result: %s"}`, err)
	}
	return string(b)
}

func skipTheRestErrJSON(err error) string {
	return skipTheRestJSON(map[string]any{"_ERROR": err.Error()})
}
