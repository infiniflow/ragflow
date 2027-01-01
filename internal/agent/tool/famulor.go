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
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"ragflow/internal/common"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

const famulorToolName = "famulor"

const famulorToolDescription = `Famulor Voice AI (AgentOS: One AI agent. Every channel.). Reads the Famulor workspace through the Famulor Platform API v1: assistants, calls and their transcripts, campaigns, leads, phone numbers, knowledge bases, voices, conversation history, the account, and the balance. Start with operation list_operations to see every operation and its arguments.
   - Read operations are safe to call at any time.
   - Write operations (create_lead, add_campaign_leads, update_campaign_lead, create_call) change data, and create_call places a real outbound phone call. They run only when the node's "Allow write actions" setting is on, and only when the user explicitly asked for that action.`

// FamulorDefaultBaseURL is the Famulor Platform API v1.
const FamulorDefaultBaseURL = "https://app.famulor.io/api/v1"

const (
	famulorMaxResponseBytes = 2 << 20
	famulorMaxRequestBytes  = 256 << 10
	famulorDefaultLimit     = 20
	famulorMaxLimit         = 200
	famulorRedacted         = "[redacted]"
)

const (
	famulorOpListOperations     = "list_operations"
	famulorOpGetAccount         = "get_account"
	famulorOpGetBalance         = "get_balance"
	famulorOpListAssistants     = "list_assistants"
	famulorOpGetAssistant       = "get_assistant"
	famulorOpListCalls          = "list_calls"
	famulorOpGetCall            = "get_call"
	famulorOpListCampaigns      = "list_campaigns"
	famulorOpGetCampaign        = "get_campaign"
	famulorOpListCampaignLeads  = "list_campaign_leads"
	famulorOpGetCampaignLead    = "get_campaign_lead"
	famulorOpListLeads          = "list_leads"
	famulorOpListPhoneNumbers   = "list_phone_numbers"
	famulorOpGetPhoneNumber     = "get_phone_number"
	famulorOpListKnowledgeBases = "list_knowledge_bases"
	famulorOpGetKnowledgeBase   = "get_knowledge_base"
	famulorOpListVoices         = "list_voices"
	famulorOpListHistory        = "list_history"
	famulorOpCreateLead         = "create_lead"
	famulorOpAddCampaignLeads   = "add_campaign_leads"
	famulorOpUpdateCampaignLead = "update_campaign_lead"
	famulorOpCreateCall         = "create_call"
)

// famulorOperation describes one curated Famulor API v1 call. The model picks
// an operation by name; it never supplies a path or a method itself.
type famulorOperation struct {
	Name        string `json:"name"`
	Method      string `json:"method"`
	Path        string `json:"path"`
	Write       bool   `json:"write"`
	Description string `json:"description"`
	Arguments   string `json:"arguments,omitempty"`
}

var famulorOperations = []famulorOperation{
	{Name: famulorOpListOperations, Method: "", Path: "", Description: "List the operations this tool supports, with their arguments. Does not call the API."},
	{Name: famulorOpGetAccount, Method: http.MethodGet, Path: "/me", Description: "Get the current credential, workspace, and plan."},
	{Name: famulorOpGetBalance, Method: http.MethodGet, Path: "/balance", Description: "Get the workspace balance (minutes and credits)."},
	{Name: famulorOpListAssistants, Method: http.MethodGet, Path: "/assistants", Description: "List voice assistants.", Arguments: "limit, offset"},
	{Name: famulorOpGetAssistant, Method: http.MethodGet, Path: "/assistants/{id}", Description: "Get one assistant.", Arguments: "id"},
	{Name: famulorOpListCalls, Method: http.MethodGet, Path: "/calls", Description: "List calls with status, direction, and summary.", Arguments: "assistant_id, campaign_id, status, direction, search, limit, offset"},
	{Name: famulorOpGetCall, Method: http.MethodGet, Path: "/calls/{id}", Description: "Get one call, including its transcript, summary, and extracted data.", Arguments: "id"},
	{Name: famulorOpListCampaigns, Method: http.MethodGet, Path: "/campaigns", Description: "List campaigns.", Arguments: "status, limit, offset"},
	{Name: famulorOpGetCampaign, Method: http.MethodGet, Path: "/campaigns/{id}", Description: "Get one campaign.", Arguments: "id"},
	{Name: famulorOpListCampaignLeads, Method: http.MethodGet, Path: "/campaigns/{id}/leads", Description: "List the leads of one campaign.", Arguments: "id (campaign), status, limit, offset"},
	{Name: famulorOpGetCampaignLead, Method: http.MethodGet, Path: "/campaigns/{id}/leads/{lead_id}", Description: "Get one lead of a campaign.", Arguments: "id (campaign), lead_id"},
	{Name: famulorOpListLeads, Method: http.MethodGet, Path: "/leads", Description: "List Audience contacts (leads).", Arguments: "search, campaign_id, limit, offset"},
	{Name: famulorOpListPhoneNumbers, Method: http.MethodGet, Path: "/phone-numbers", Description: "List phone numbers.", Arguments: "assistant_id, status, limit, offset"},
	{Name: famulorOpGetPhoneNumber, Method: http.MethodGet, Path: "/phone-numbers/{id}", Description: "Get one phone number.", Arguments: "id"},
	{Name: famulorOpListKnowledgeBases, Method: http.MethodGet, Path: "/knowledge-bases", Description: "List knowledge bases.", Arguments: "limit, offset"},
	{Name: famulorOpGetKnowledgeBase, Method: http.MethodGet, Path: "/knowledge-bases/{id}", Description: "Get one knowledge base.", Arguments: "id"},
	{Name: famulorOpListVoices, Method: http.MethodGet, Path: "/voices", Description: "List available voices.", Arguments: "search, limit, offset"},
	{Name: famulorOpListHistory, Method: http.MethodGet, Path: "/history", Description: "List conversation history across channels.", Arguments: "search, limit, offset"},
	{Name: famulorOpCreateLead, Method: http.MethodPost, Path: "/leads", Write: true, Description: "Create an Audience contact. Needs phone or email.", Arguments: "phone, email, name, tags, custom_fields"},
	{Name: famulorOpAddCampaignLeads, Method: http.MethodPost, Path: "/campaigns/{id}/leads", Write: true, Description: "Add leads to a campaign. Does not start the campaign.", Arguments: "id (campaign), leads (JSON array) or phone/email/name"},
	{Name: famulorOpUpdateCampaignLead, Method: http.MethodPatch, Path: "/campaigns/{id}/leads/{lead_id}", Write: true, Description: "Update one lead of a campaign.", Arguments: "id (campaign), lead_id, phone, email, name, tags, custom_fields"},
	{Name: famulorOpCreateCall, Method: http.MethodPost, Path: "/calls", Write: true, Description: "Place a real outbound phone call from an assistant to a number.", Arguments: "assistant_id, to_number, phone_number_id, lead, variables"},
}

var famulorOperationNames = func() []string {
	names := make([]string, 0, len(famulorOperations))
	for _, op := range famulorOperations {
		names = append(names, op.Name)
	}
	return names
}()

// famulorCanvasOperationNames are the operations the standalone Canvas node
// offers. The lead writes need payload fields (phone, email, name, tags,
// custom_fields, leads) that the node form does not collect, so they are only
// available to the Agent tool, where the model supplies them.
var famulorCanvasOperationNames = slices.DeleteFunc(slices.Clone(famulorOperationNames), func(name string) bool {
	return name == famulorOpCreateLead || name == famulorOpAddCampaignLeads || name == famulorOpUpdateCampaignLead
})

var famulorIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)

// famulorArgs is the JSON shape the model sends into InvokableRun and the
// source of the model-visible schema. The API key is node configuration and
// is not part of it. Object-like arguments are declared as text, because some
// model providers reject an object argument that lists no properties; an
// object or array is accepted all the same.
type famulorArgs struct {
	Operation     string          `json:"operation,omitempty" enum:"list_operations,get_account,get_balance,list_assistants,get_assistant,list_calls,get_call,list_campaigns,get_campaign,list_campaign_leads,get_campaign_lead,list_leads,list_phone_numbers,get_phone_number,list_knowledge_bases,get_knowledge_base,list_voices,list_history,create_lead,add_campaign_leads,update_campaign_lead,create_call" doc:"Operation to run. Defaults to list_operations. Operations from create_lead onward are writes and need Allow write actions on the node."`
	ID            string          `json:"id,omitempty" doc:"Resource id for get_* operations; the campaign id for the campaign lead operations."`
	LeadID        string          `json:"lead_id,omitempty" doc:"Campaign lead id for get_campaign_lead and update_campaign_lead."`
	AssistantID   string          `json:"assistant_id,omitempty" doc:"Assistant id: required for create_call; optional filter for list_calls and list_phone_numbers."`
	CampaignID    string          `json:"campaign_id,omitempty" doc:"Campaign id filter for list_calls and list_leads."`
	Status        string          `json:"status,omitempty" doc:"Status filter for list_calls, list_campaigns, list_campaign_leads, and list_phone_numbers."`
	Direction     string          `json:"direction,omitempty" doc:"Direction filter for list_calls: inbound, outbound, or web." enum:"inbound,outbound,web"`
	Search        string          `json:"search,omitempty" doc:"Free-text search for list_calls, list_leads, list_voices, and list_history."`
	Limit         json.RawMessage `json:"limit,omitempty" doc:"Maximum items to return, 1 to 200. Defaults to the node's Top N (20)." type:"integer"`
	TopN          json.RawMessage `json:"top_n,omitempty" doc:"Alias for limit, used by the Canvas debug form." type:"integer" schema:"-"`
	Offset        json.RawMessage `json:"offset,omitempty" doc:"Items to skip for pagination. Defaults to 0." type:"integer"`
	Phone         string          `json:"phone,omitempty" doc:"Lead phone number in E.164 format, for the lead write operations."`
	Email         string          `json:"email,omitempty" doc:"Lead email address, for the lead write operations."`
	Name          string          `json:"name,omitempty" doc:"Lead name, for the lead write operations."`
	Tags          json.RawMessage `json:"tags,omitempty" doc:"Lead tags as a JSON array of strings, or comma-separated text." type:"string"`
	CustomFields  json.RawMessage `json:"custom_fields,omitempty" doc:"Lead custom fields as the text of a JSON object." type:"string"`
	Leads         json.RawMessage `json:"leads,omitempty" doc:"For add_campaign_leads: the text of a JSON array of lead objects, each with phone, and optionally name, email, and variables." type:"string"`
	ToNumber      string          `json:"to_number,omitempty" doc:"Destination phone number in E.164 format for create_call, e.g. +4930123456."`
	PhoneNumberID string          `json:"phone_number_id,omitempty" doc:"Optional caller ID (one of your phone numbers) for create_call."`
	Lead          json.RawMessage `json:"lead,omitempty" doc:"Optional contact context for create_call, as the text of a JSON object." type:"string"`
	Variables     json.RawMessage `json:"variables,omitempty" doc:"Optional call variables for create_call, as the text of a JSON object." type:"string"`
}

// famulorDefaults holds the node settings. Operation, Limit, and
// AllowWriteActions are node defaults; the id-like fields and search prefill
// the matching model argument when the model leaves it blank.
type famulorDefaults struct {
	Operation         string
	Limit             int
	AllowWriteActions bool
	ID                string
	LeadID            string
	AssistantID       string
	ToNumber          string
	Search            string
}

// apply fills blank model arguments from the node settings.
func (d famulorDefaults) apply(args *famulorArgs) {
	for _, pair := range []struct {
		target   *string
		fallback string
	}{
		{&args.ID, d.ID},
		{&args.LeadID, d.LeadID},
		{&args.AssistantID, d.AssistantID},
		{&args.ToNumber, d.ToNumber},
		{&args.Search, d.Search},
	} {
		if strings.TrimSpace(*pair.target) == "" {
			*pair.target = strings.TrimSpace(pair.fallback)
		}
	}
}

type famulorEnvelope struct {
	Operation string          `json:"operation,omitempty"`
	Status    int             `json:"status,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
	Meta      json.RawMessage `json:"meta,omitempty"`
	Error     string          `json:"_ERROR,omitempty"`
}

var _ ToolComponent = (*FamulorTool)(nil)

// FamulorTool calls curated Famulor Platform API v1 operations. The API key
// is node configuration only and never model-visible.
type FamulorTool struct {
	helper   *HTTPHelper
	apiKey   string
	baseURL  string
	defaults famulorDefaults
}

func newFamulorTool(helper *HTTPHelper, apiKey string, defaults famulorDefaults) *FamulorTool {
	if helper == nil {
		helper = newNoRedirectHTTPHelper()
	}
	if defaults.Limit <= 0 {
		defaults.Limit = famulorDefaultLimit
	}
	return &FamulorTool{
		helper:   helper,
		apiKey:   strings.TrimSpace(apiKey),
		baseURL:  FamulorDefaultBaseURL,
		defaults: defaults,
	}
}

// Info returns the tool's metadata for the chat model.
func (f *FamulorTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return BuildToolInfo(famulorToolName, famulorToolDescription, famulorArgs{})
}

// ComponentSpec returns the Famulor Canvas surface.
func (f *FamulorTool) ComponentSpec() ComponentSpec {
	spec := BuildComponentSpec(famulorArgs{})
	spec.PreserveJSONNumbers = true
	spec.Outputs = map[string]string{
		"formalized_content": "Famulor result as JSON text for downstream prompts.",
		"json":               "Famulor result object.",
	}
	spec.InputForm = map[string]any{
		"operation":           map[string]any{"name": "Operation", "type": "options", "value": famulorOpListOperations, "options": famulorCanvasOperationNames},
		"id":                  map[string]any{"name": "ID", "type": "line"},
		"lead_id":             map[string]any{"name": "Lead ID", "type": "line"},
		"assistant_id":        map[string]any{"name": "Assistant ID", "type": "line"},
		"to_number":           map[string]any{"name": "To number", "type": "line"},
		"search":              map[string]any{"name": "Search", "type": "line"},
		"top_n":               map[string]any{"name": "Top N", "type": "number", "value": famulorDefaultLimit},
		"allow_write_actions": map[string]any{"name": "Allow write actions", "type": "switch", "value": false},
	}
	return spec
}

// BuildComponentOutputs converts the tool envelope into Canvas outputs.
// API failures stay visible as formalized_content instead of failing the node.
func (f *FamulorTool) BuildComponentOutputs(envelope map[string]any) map[string]any {
	return componentJSONOutputs(envelope, envelope)
}

// InvokableRun runs one Famulor operation.
func (f *FamulorTool) InvokableRun(ctx context.Context, argsJSON string, _ ...tool.Option) (string, error) {
	args, err := parseFamulorArgs(argsJSON)
	if err != nil {
		return famulorErrJSON("", err), nil
	}
	operation := strings.ToLower(strings.TrimSpace(args.Operation))
	if operation == "" {
		operation = f.defaults.Operation
	}
	if operation == "" {
		operation = famulorOpListOperations
	}
	index := slices.Index(famulorOperationNames, operation)
	if index < 0 {
		return famulorErrJSON(operation, fmt.Errorf("famulor: operation must be one of %s", strings.Join(famulorOperationNames, ", "))), nil
	}
	op := famulorOperations[index]
	if operation == famulorOpListOperations {
		catalog, _ := json.Marshal(map[string]any{
			"operations":          famulorOperations,
			"write_actions_allow": f.defaults.AllowWriteActions,
		})
		return famulorJSON(famulorEnvelope{Operation: operation, Data: catalog}), nil
	}
	if op.Write && !f.defaults.AllowWriteActions {
		return famulorErrJSON(operation, fmt.Errorf("famulor: %s is a write operation and write actions are disabled on this node; a person must turn on Allow write actions", operation)), nil
	}
	if f.apiKey == "" {
		return famulorErrJSON(operation, errors.New("famulor: API key is missing; set the node's api_key")), nil
	}

	f.defaults.apply(&args)
	req, err := buildFamulorRequest(op, args, f.defaults.Limit)
	if err != nil {
		return famulorErrJSON(operation, err), nil
	}
	status, raw, err := f.doFamulor(ctx, op, req)
	if err != nil {
		return famulorJSON(famulorEnvelope{Operation: operation, Status: status, Error: famulorOutcomeError(op, status, err).Error()}), nil
	}
	raw = f.redact(raw)
	if status < 200 || status >= 300 {
		err := famulorStatusError(status, raw)
		if status >= 500 || status == http.StatusRequestTimeout {
			err = famulorOutcomeError(op, status, err)
		}
		return famulorJSON(famulorEnvelope{Operation: operation, Status: status, Error: err.Error()}), nil
	}
	return f.envelope(operation, status, raw), nil
}

func parseFamulorArgs(argsJSON string) (famulorArgs, error) {
	var args famulorArgs
	if strings.TrimSpace(argsJSON) == "" {
		return args, nil
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return args, fmt.Errorf("famulor: parse arguments: %w", err)
	}
	return args, nil
}

func famulorID(name, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("famulor: %s is required for this operation", name)
	}
	if !famulorIDPattern.MatchString(value) {
		return "", fmt.Errorf("famulor: %s is not a valid id", name)
	}
	return url.PathEscape(value), nil
}

// famulorLooseInt reads an integer that a model may send as a number or as
// text. Blank, null, and unparsable values mean "not set".
func famulorLooseInt(raw json.RawMessage) (int, bool) {
	text := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if text == "" || text == "null" {
		return 0, false
	}
	if n, err := strconv.Atoi(text); err == nil {
		return n, true
	}
	if fl, err := strconv.ParseFloat(text, 64); err == nil && fl == float64(int(fl)) {
		return int(fl), true
	}
	return 0, false
}

func famulorLimit(args famulorArgs, fallback int) int {
	limit, ok := famulorLooseInt(args.Limit)
	if !ok {
		limit, ok = famulorLooseInt(args.TopN)
	}
	if !ok || limit <= 0 {
		limit = fallback
	}
	if limit <= 0 {
		limit = famulorDefaultLimit
	}
	return min(limit, famulorMaxLimit)
}

// famulorDecode decodes one JSON value and keeps numbers as json.Number, so
// large integers in custom fields or variables are not rounded through float64.
func famulorDecode(raw []byte) (any, error) {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("famulor: trailing data after JSON value")
	}
	return value, nil
}

// famulorJSONValue decodes an argument that may be JSON text or JSON itself.
func famulorJSONValue(name string, raw json.RawMessage) (any, bool, error) {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return nil, false, nil
	}
	value, err := famulorDecode(raw)
	if err != nil {
		return nil, false, fmt.Errorf("famulor: %s must be valid JSON", name)
	}
	if text, ok := value.(string); ok {
		text = strings.TrimSpace(text)
		if text == "" {
			return nil, false, nil
		}
		inner, err := famulorDecode([]byte(text))
		if err != nil {
			return text, true, nil
		}
		return inner, true, nil
	}
	return value, true, nil
}

func famulorObject(name string, raw json.RawMessage) (map[string]any, bool, error) {
	value, ok, err := famulorJSONValue(name, raw)
	if err != nil || !ok {
		return nil, false, err
	}
	object, isObject := value.(map[string]any)
	if !isObject {
		return nil, false, fmt.Errorf("famulor: %s must be a JSON object", name)
	}
	return object, true, nil
}

func famulorTags(raw json.RawMessage) ([]string, bool, error) {
	var value any
	if text := strings.TrimSpace(string(raw)); text != "" && text != "null" {
		var decodeErr error
		value, decodeErr = famulorDecode(raw)
		if decodeErr != nil {
			return nil, false, errors.New("famulor: tags must be valid JSON")
		}
	}
	if text, isText := value.(string); isText {
		text = strings.TrimSpace(text)
		value = text
		if strings.HasPrefix(text, "[") {
			var decodeErr error
			value, decodeErr = famulorDecode([]byte(text))
			if decodeErr != nil {
				return nil, false, errors.New("famulor: tags must be a JSON array of strings")
			}
		}
	}
	if value == nil {
		return nil, false, nil
	}
	switch v := value.(type) {
	case string:
		var tags []string
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				tags = append(tags, part)
			}
		}
		return tags, len(tags) > 0, nil
	case []any:
		tags := make([]string, 0, len(v))
		for _, item := range v {
			text, ok := item.(string)
			if !ok {
				return nil, false, errors.New("famulor: tags must be strings")
			}
			tags = append(tags, text)
		}
		return tags, true, nil
	default:
		return nil, false, errors.New("famulor: tags must be a JSON array of strings")
	}
}

func famulorLeadFields(args famulorArgs) (map[string]any, error) {
	fields := map[string]any{}
	if v := strings.TrimSpace(args.Phone); v != "" {
		fields["phone"] = v
	}
	if v := strings.TrimSpace(args.Email); v != "" {
		fields["email"] = v
	}
	if v := strings.TrimSpace(args.Name); v != "" {
		fields["name"] = v
	}
	if tags, ok, err := famulorTags(args.Tags); err != nil {
		return nil, err
	} else if ok {
		fields["tags"] = tags
	}
	if custom, ok, err := famulorObject("custom_fields", args.CustomFields); err != nil {
		return nil, err
	} else if ok {
		fields["custom_fields"] = custom
	}
	return fields, nil
}

// famulorRequest is the path, query, and body of one curated API call.
type famulorRequest struct {
	path  string
	query url.Values
	body  []byte
}

// famulorBuilder maps one operation's arguments to its request.
type famulorBuilder func(op famulorOperation, args famulorArgs, defaultLimit int) (famulorRequest, error)

// famulorFilter copies one optional argument into the query string.
type famulorFilter struct {
	key   string
	value func(famulorArgs) string
}

var (
	famulorFilterAssistant = famulorFilter{"assistant_id", func(a famulorArgs) string { return a.AssistantID }}
	famulorFilterCampaign  = famulorFilter{"campaign_id", func(a famulorArgs) string { return a.CampaignID }}
	famulorFilterStatus    = famulorFilter{"status", func(a famulorArgs) string { return a.Status }}
	famulorFilterDirection = famulorFilter{"direction", func(a famulorArgs) string { return strings.ToLower(a.Direction) }}
	famulorFilterSearch    = famulorFilter{"search", func(a famulorArgs) string { return a.Search }}
	famulorFilterQuery     = famulorFilter{"q", func(a famulorArgs) string { return a.Search }}
)

// famulorBuilders is the request table. Only the curated paths in
// famulorOperations are ever requested.
var famulorBuilders = map[string]famulorBuilder{
	famulorOpGetAccount:         famulorPlain,
	famulorOpGetBalance:         famulorPlain,
	famulorOpListAssistants:     famulorList(),
	famulorOpListKnowledgeBases: famulorList(),
	famulorOpListCalls:          famulorList(famulorFilterAssistant, famulorFilterCampaign, famulorFilterStatus, famulorFilterDirection, famulorFilterQuery),
	famulorOpListCampaigns:      famulorList(famulorFilterStatus),
	famulorOpListLeads:          famulorList(famulorFilterSearch, famulorFilterCampaign),
	famulorOpListPhoneNumbers:   famulorList(famulorFilterAssistant, famulorFilterStatus),
	famulorOpListVoices:         famulorList(famulorFilterSearch),
	famulorOpListHistory:        famulorList(famulorFilterSearch),
	famulorOpGetAssistant:       famulorGetByID,
	famulorOpGetCall:            famulorGetByID,
	famulorOpGetCampaign:        famulorGetByID,
	famulorOpGetPhoneNumber:     famulorGetByID,
	famulorOpGetKnowledgeBase:   famulorGetByID,
	famulorOpListCampaignLeads:  famulorListByID(famulorFilterStatus),
	famulorOpGetCampaignLead:    famulorGetCampaignLead,
	famulorOpCreateLead:         famulorBuildCreateLead,
	famulorOpAddCampaignLeads:   famulorBuildAddCampaignLeads,
	famulorOpUpdateCampaignLead: famulorBuildUpdateCampaignLead,
	famulorOpCreateCall:         famulorBuildCreateCall,
}

// buildFamulorRequest looks up the operation's builder and runs it.
func buildFamulorRequest(op famulorOperation, args famulorArgs, defaultLimit int) (famulorRequest, error) {
	build, ok := famulorBuilders[op.Name]
	if !ok {
		return famulorRequest{}, fmt.Errorf("famulor: unsupported operation %q", op.Name)
	}
	return build(op, args, defaultLimit)
}

func famulorPlain(op famulorOperation, _ famulorArgs, _ int) (famulorRequest, error) {
	return famulorRequest{path: op.Path, query: url.Values{}}, nil
}

// famulorPage returns the limit and offset query of a list call.
func famulorPage(args famulorArgs, defaultLimit int, filters []famulorFilter) url.Values {
	query := url.Values{}
	query.Set("limit", strconv.Itoa(famulorLimit(args, defaultLimit)))
	if offset, ok := famulorLooseInt(args.Offset); ok && offset > 0 {
		query.Set("offset", strconv.Itoa(offset))
	}
	for _, filter := range filters {
		if value := strings.TrimSpace(filter.value(args)); value != "" {
			query.Set(filter.key, value)
		}
	}
	return query
}

func famulorList(filters ...famulorFilter) famulorBuilder {
	return func(op famulorOperation, args famulorArgs, defaultLimit int) (famulorRequest, error) {
		return famulorRequest{path: op.Path, query: famulorPage(args, defaultLimit, filters)}, nil
	}
}

func famulorListByID(filters ...famulorFilter) famulorBuilder {
	return func(op famulorOperation, args famulorArgs, defaultLimit int) (famulorRequest, error) {
		path, err := famulorIDPath(op.Path, args)
		if err != nil {
			return famulorRequest{}, err
		}
		return famulorRequest{path: path, query: famulorPage(args, defaultLimit, filters)}, nil
	}
}

func famulorGetByID(op famulorOperation, args famulorArgs, _ int) (famulorRequest, error) {
	path, err := famulorIDPath(op.Path, args)
	return famulorRequest{path: path, query: url.Values{}}, err
}

func famulorGetCampaignLead(op famulorOperation, args famulorArgs, _ int) (famulorRequest, error) {
	path, err := famulorCampaignLeadPath(op.Path, args)
	return famulorRequest{path: path, query: url.Values{}}, err
}

func famulorBuildCreateLead(op famulorOperation, args famulorArgs, _ int) (famulorRequest, error) {
	fields, err := famulorLeadFields(args)
	if err != nil {
		return famulorRequest{}, err
	}
	_, hasPhone := fields["phone"]
	_, hasEmail := fields["email"]
	if !hasPhone && !hasEmail {
		return famulorRequest{}, errors.New("famulor: create_lead needs phone or email")
	}
	return famulorWithBody(op.Path, fields)
}

func famulorBuildAddCampaignLeads(op famulorOperation, args famulorArgs, _ int) (famulorRequest, error) {
	path, err := famulorIDPath(op.Path, args)
	if err != nil {
		return famulorRequest{}, err
	}
	leads, ok, err := famulorJSONValue("leads", args.Leads)
	if err != nil {
		return famulorRequest{}, err
	}
	if ok {
		list, isList := leads.([]any)
		if !isList || len(list) == 0 {
			return famulorRequest{}, errors.New("famulor: leads must be a non-empty JSON array")
		}
		return famulorWithBody(path, list)
	}
	fields, err := famulorLeadFields(args)
	if err != nil {
		return famulorRequest{}, err
	}
	if _, hasPhone := fields["phone"]; !hasPhone {
		return famulorRequest{}, errors.New("famulor: add_campaign_leads needs leads or phone")
	}
	return famulorWithBody(path, fields)
}

func famulorBuildUpdateCampaignLead(op famulorOperation, args famulorArgs, _ int) (famulorRequest, error) {
	path, err := famulorCampaignLeadPath(op.Path, args)
	if err != nil {
		return famulorRequest{}, err
	}
	fields, err := famulorLeadFields(args)
	if err != nil {
		return famulorRequest{}, err
	}
	if len(fields) == 0 {
		return famulorRequest{}, errors.New("famulor: update_campaign_lead needs at least one of phone, email, name, tags, custom_fields")
	}
	return famulorWithBody(path, fields)
}

func famulorBuildCreateCall(op famulorOperation, args famulorArgs, _ int) (famulorRequest, error) {
	payload := map[string]any{}
	for _, required := range []struct{ key, value string }{
		{"assistant_id", args.AssistantID},
		{"to_number", args.ToNumber},
	} {
		value := strings.TrimSpace(required.value)
		if value == "" {
			return famulorRequest{}, fmt.Errorf("famulor: %s is required for create_call", required.key)
		}
		payload[required.key] = value
	}
	if _, err := famulorID("assistant_id", args.AssistantID); err != nil {
		return famulorRequest{}, err
	}
	if v := strings.TrimSpace(args.PhoneNumberID); v != "" {
		if _, err := famulorID("phone_number_id", v); err != nil {
			return famulorRequest{}, err
		}
		payload["phone_number_id"] = v
	}
	if err := famulorSetObjects(payload, map[string]json.RawMessage{"lead": args.Lead, "variables": args.Variables}); err != nil {
		return famulorRequest{}, err
	}
	return famulorWithBody(op.Path, payload)
}

// famulorSetObjects copies each optional JSON object argument into payload.
func famulorSetObjects(payload map[string]any, objects map[string]json.RawMessage) error {
	for name, raw := range objects {
		object, ok, err := famulorObject(name, raw)
		if err != nil {
			return err
		}
		if ok {
			payload[name] = object
		}
	}
	return nil
}

// famulorWithBody encodes a request body within the size limit.
func famulorWithBody(path string, payload any) (famulorRequest, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return famulorRequest{}, fmt.Errorf("famulor: encode request: %w", err)
	}
	if len(body) > famulorMaxRequestBytes {
		return famulorRequest{}, errors.New("famulor: request body too large")
	}
	return famulorRequest{path: path, query: url.Values{}, body: body}, nil
}

func famulorIDPath(template string, args famulorArgs) (string, error) {
	id, err := famulorID("id", args.ID)
	if err != nil {
		return "", err
	}
	return strings.Replace(template, "{id}", id, 1), nil
}

func famulorCampaignLeadPath(template string, args famulorArgs) (string, error) {
	path, err := famulorIDPath(template, args)
	if err != nil {
		return "", err
	}
	leadID, err := famulorID("lead_id", args.LeadID)
	if err != nil {
		return "", err
	}
	return strings.Replace(path, "{lead_id}", leadID, 1), nil
}

func (f *FamulorTool) doFamulor(ctx context.Context, op famulorOperation, req famulorRequest) (int, []byte, error) {
	endpoint := strings.TrimRight(f.baseURL, "/") + req.path
	if len(req.query) > 0 {
		endpoint += "?" + req.query.Encode()
	}
	headers := map[string]string{
		"Accept":        "application/json",
		"Authorization": "Bearer " + f.apiKey,
		"User-Agent":    "ragflow-famulor/0.1.0",
	}
	resp, err := f.helper.Do(ctx, op.Method, endpoint, string(req.body), "application/json", headers)
	if err != nil {
		var statusErr *httpHelperStatusError
		if errors.As(err, &statusErr) {
			return statusErr.status, nil, famulorStatusError(statusErr.status, nil)
		}
		var timeout net.Error
		switch {
		case errors.Is(err, context.Canceled):
			return 0, nil, errors.New("famulor: the call was canceled")
		case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
			return 0, nil, errors.New("famulor: the Famulor API gave no answer in time")
		default:
			return 0, nil, errors.New("famulor: could not reach the Famulor API; check network access")
		}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, famulorMaxResponseBytes+1))
	if err != nil {
		return resp.StatusCode, nil, errors.New("famulor: read response failed")
	}
	if len(raw) > famulorMaxResponseBytes {
		return resp.StatusCode, nil, errors.New("famulor: response too large")
	}
	return resp.StatusCode, raw, nil
}

// famulorOutcomeError keeps retry advice to reads. A write whose response is
// incomplete or uncertain may already have been applied (a lead created, a
// call placed), so the model must check with a read operation first.
func famulorOutcomeError(op famulorOperation, status int, err error) error {
	message := err.Error()
	if status != 0 && !strings.Contains(message, fmt.Sprintf("HTTP %d", status)) {
		message += fmt.Sprintf(" (HTTP %d)", status)
	}
	if op.Write {
		return fmt.Errorf("%s; %s may already have been applied, so do not repeat it. Check the result with a read operation first", message, op.Name)
	}
	if strings.Contains(message, "gave no answer in time") {
		return errors.New(message + "; retry")
	}
	return errors.New(message)
}

func famulorStatusError(status int, raw []byte) error {
	detail := famulorErrorDetail(raw)
	var message string
	switch {
	case status == http.StatusUnauthorized:
		message = "authentication failed (401); update the node's api_key"
	case status == http.StatusForbidden:
		message = "the API key is not allowed to do this (403)"
	case status == http.StatusNotFound:
		message = "not found (404); check the id"
	case status == http.StatusPaymentRequired:
		message = "insufficient balance (402)"
	case status == http.StatusTooManyRequests:
		message = "rate limited (429); retry later"
	case status >= 300 && status < 400:
		message = fmt.Sprintf("unexpected redirect (HTTP %d), which is not followed", status)
	default:
		message = fmt.Sprintf("HTTP %d", status)
	}
	if detail != "" {
		message += ": " + detail
	}
	return errors.New("famulor: " + message)
}

// famulorErrorDetail extracts a short message from a Famulor error body.
func famulorErrorDetail(raw []byte) string {
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return ""
	}
	detail := ""
	for _, key := range []string{"message", "error", "detail"} {
		if nested, ok := body[key].(map[string]any); ok {
			detail, _ = nested["message"].(string)
		} else {
			detail, _ = body[key].(string)
		}
		if detail != "" {
			break
		}
	}
	if short := common.TruncateRunes(detail, 300); short != detail {
		return short + "..."
	}
	return detail
}

var famulorJSONString = regexp.MustCompile(`"([^"\\]|\\.)*"`)

// redact removes the API key if a response echoes it, both literally and as
// JSON-escaped text in string values or object keys. Other JSON text, such as
// large numbers, stays unchanged.
func (f *FamulorTool) redact(raw []byte) []byte {
	if f.apiKey == "" {
		return raw
	}
	raw = []byte(strings.ReplaceAll(string(raw), f.apiKey, famulorRedacted))
	if !strings.Contains(string(raw), `\`) || !json.Valid(raw) {
		return raw
	}
	return famulorJSONString.ReplaceAllFunc(raw, func(token []byte) []byte {
		var decoded string
		if json.Unmarshal(token, &decoded) != nil || !strings.Contains(decoded, f.apiKey) {
			return token
		}
		encoded, _ := json.Marshal(strings.ReplaceAll(decoded, f.apiKey, famulorRedacted))
		return encoded
	})
}

// envelope splits a Famulor {data, meta} body into the tool envelope and
// keeps any other JSON body as data.
func (f *FamulorTool) envelope(operation string, status int, raw []byte) string {
	env := famulorEnvelope{Operation: operation, Status: status}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err == nil {
		if data, ok := body["data"]; ok {
			env.Data = data
			env.Meta = body["meta"]
			if len(body) > 2 || (len(body) == 2 && env.Meta == nil) {
				env.Data = json.RawMessage(raw)
				env.Meta = nil
			}
		} else {
			env.Data = json.RawMessage(raw)
		}
	} else if json.Valid(raw) {
		env.Data = json.RawMessage(raw)
	} else {
		encoded, _ := json.Marshal(string(raw))
		env.Data = encoded
	}
	return famulorJSON(env)
}

func famulorJSON(env famulorEnvelope) string {
	b, _ := json.Marshal(env)
	return string(b)
}

func famulorErrJSON(operation string, err error) string {
	message := err.Error()
	return famulorJSON(famulorEnvelope{Operation: operation, Error: message})
}
