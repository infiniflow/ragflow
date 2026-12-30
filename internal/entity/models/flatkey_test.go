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

package models

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/common"
)

var flatkeySpec = compatibleProviderSpec{
	name:       "flatkey",
	configFile: "flatkey.json",
	chatModel:  "MiniMax-M4",
	construct: func(baseURL map[string]string, urlSuffix URLSuffix) ModelDriver {
		return NewFlatkeyModel(baseURL, urlSuffix)
	},
}

func TestFlatkeyProvider(t *testing.T) {
	testCompatibleProvider(t, flatkeySpec)
}

// flatkeyReasoningCase is a chat call and the reasoning fields it must send.
type flatkeyReasoningCase struct {
	name     string
	model    string
	cfg      *ChatConfig
	messages []Message // one user message when empty
	want     map[string]any
}

// What a model gets: nothing, thinking.type, or a reasoning_effort.
var (
	flatkeyDefault     = map[string]any{}
	flatkeyThinkingOff = map[string]any{"thinking": map[string]any{"type": "disabled"}}
	flatkeyEffortNone  = map[string]any{"reasoning_effort": "none"}
	flatkeyEffortLow   = map[string]any{"reasoning_effort": "low"}
	flatkeyEffortHigh  = map[string]any{"reasoning_effort": "high"}
	flatkeyEffortMax   = map[string]any{"reasoning_effort": "max"}
)

// testFlatkeyReasoning checks the reasoning fields of each call, with and
// without streaming. The vLLM chat template field must never be among them.
func testFlatkeyReasoning(t *testing.T, cases []flatkeyReasoningCase) {
	for _, tc := range cases {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s stream %t", tc.name, stream), func(t *testing.T) {
				gateway := newCompatibleGateway(t)
				body := gateway.sentChatBody(t, flatkeySpec.driver(gateway.URL), tc.model, tc.cfg, stream, tc.messages...)
				sent := map[string]any{}
				for _, field := range []string{"thinking", "reasoning_effort", "chat_template_kwargs"} {
					if value, ok := body[field]; ok {
						sent[field] = value
					}
				}
				if body["model"] != tc.model || !reflect.DeepEqual(sent, tc.want) {
					t.Errorf("%v got %v, want %v", body["model"], sent, tc.want)
				}
			})
		}
	}
}

// Each model gets its thinking switch and effort in the field it accepts. A
// model without a known switch gets no such field.
func TestFlatkeyReasoning(t *testing.T) {
	off := &ChatConfig{Thinking: ptr(false)}
	on := func(effort string) *ChatConfig { return &ChatConfig{Thinking: ptr(true), Effort: &effort} }
	testFlatkeyReasoning(t, []flatkeyReasoningCase{
		{"DeepSeek off", "deepseek-v4-1-flash-1214", off, nil, flatkeyThinkingOff},
		{"DeepSeek off wins over effort", "deepseek-v4-pro", &ChatConfig{Thinking: ptr(false), Effort: ptr("high")}, nil, flatkeyThinkingOff},
		{"DeepSeek effort none", "deepseek-v4-flash", &ChatConfig{Effort: ptr("none")}, nil, flatkeyThinkingOff},
		{"DeepSeek on", "deepseek-v4-1-flash", &ChatConfig{Thinking: ptr(true)}, nil, flatkeyDefault},
		{"DeepSeek on with effort", "deepseek-v4-pro", on("max"), nil, flatkeyEffortMax},
		{"Kimi K3 off", "kimi-k3", off, nil, flatkeyEffortNone},
		{"Kimi K3 medium", "kimi-k3", on("medium"), nil, flatkeyEffortHigh},
		{"GLM 5.4 off", "glm-5.4", off, nil, flatkeyEffortLow},
		{"GLM 5.4 max", "GLM-5.4", on(" Max "), nil, flatkeyEffortMax},
		{"MiniMax M4 off", "MiniMax-M4", off, nil, flatkeyEffortLow},
		{"MiniMax M4 max", "MiniMax-M4", on("max"), nil, flatkeyEffortHigh},
		{"Gemini 4 off", "gemini-4-hydrogen", off, nil, flatkeyEffortLow},
		{"Gemini 4 default effort", "gemini-4-hydrogen", on("default"), nil, flatkeyDefault},
		{"Kimi K3.1 Pro has no known switch", "kimi-k3.1-pro", off, nil, flatkeyDefault},
		{"Qwen has no known switch", "qwen3.8-flash", &ChatConfig{Thinking: ptr(false), Effort: ptr("low")}, nil, flatkeyDefault},
		{"unknown model", "some-new-model", off, nil, flatkeyDefault},
		{"no config", "deepseek-v4-1-flash-1214", nil, nil, flatkeyDefault},
	})
}

// DeepSeek V4 and Kimi K3 want the reasoning of earlier assistant turns back
// once tools are in use. Where one turn lacks it, as after a round of the tool
// loop, they answer without thinking. Other requests keep their settings.
func TestFlatkeyMissingReasoning(t *testing.T) {
	tools := []map[string]any{{"type": "function", "function": map[string]any{"name": "weather"}}}
	agent := &ChatConfig{Thinking: ptr(true), Effort: ptr("high"), Tools: tools}
	question := Message{Role: "user", Content: "What is the weather in Lisbon?"}
	answer := Message{Role: "assistant", Content: "18 degrees."}
	toolRound := func(reasoning string) []Message {
		return []Message{
			question,
			{Role: "assistant", ReasoningContent: reasoning, ToolCalls: []map[string]any{{"id": "call_1", "type": "function"}}},
			{Role: "tool", Content: "18 degrees", ToolCallID: "call_1"},
		}
	}
	complete, missing := toolRound("I need the weather tool."), toolRound("")
	secondRound := slices.Concat(complete, missing)
	testFlatkeyReasoning(t, []flatkeyReasoningCase{
		{"DeepSeek with the reasoning", "deepseek-v4-1-flash-1214", agent, complete, flatkeyEffortHigh},
		{"DeepSeek after a tool round", "deepseek-v4-1-flash-1214", agent, missing, flatkeyThinkingOff},
		{"DeepSeek after a second tool round", "deepseek-v4-1-flash-1214", agent, secondRound, flatkeyThinkingOff},
		{"DeepSeek final round without tools", "deepseek-v4-pro", &ChatConfig{}, slices.Concat(missing, []Message{question}), flatkeyThinkingOff},
		{"DeepSeek without a config", "deepseek-v4-flash", nil, missing, flatkeyThinkingOff},
		{"DeepSeek offers tools after a plain answer", "deepseek-v4-1-flash", &ChatConfig{Tools: tools}, []Message{question, answer, question}, flatkeyThinkingOff},
		{"DeepSeek offers tools on the first turn", "deepseek-v4-1-flash", &ChatConfig{Tools: tools}, nil, flatkeyDefault},
		{"DeepSeek chat without tools", "deepseek-v4-1-flash", &ChatConfig{Effort: ptr("high")}, []Message{question, answer, question}, flatkeyEffortHigh},
		{"Kimi K3 after a tool round", "kimi-k3", agent, missing, flatkeyEffortNone},
		{"Kimi K3 after a second tool round", "kimi-k3", agent, secondRound, flatkeyEffortNone},
		{"GLM 5.4 after a tool round", "glm-5.4", agent, missing, flatkeyEffortHigh},
	})
}

// The reasoning of an earlier assistant turn goes back with that turn only.
func TestFlatkeyReplaysReasoning(t *testing.T) {
	gateway := newCompatibleGateway(t)
	body := gateway.sentChatBody(t, flatkeySpec.driver(gateway.URL), "deepseek-v4-1-flash-1214", nil, false,
		Message{Role: "user", Content: "What is the weather in Lisbon?"},
		Message{Role: "assistant", ReasoningContent: "I need the weather tool.", ToolCalls: []map[string]any{{"id": "call_1", "type": "function"}}},
		Message{Role: "tool", Content: "18 degrees", ToolCallID: "call_1"},
		Message{Role: "assistant", Content: "It is 18 degrees."},
	)
	messages, _ := body["messages"].([]any)
	replayed := make([]any, len(messages))
	for i, message := range messages {
		fields, _ := message.(map[string]any)
		replayed[i] = fields["reasoning_content"]
	}
	if want := []any{nil, "I need the weather tool.", nil, nil}; !reflect.DeepEqual(replayed, want) {
		t.Errorf("reasoning_content=%v, want %v", replayed, want)
	}
}

// do_sample and an empty stop list are not sent. The other settings are.
func TestFlatkeySettings(t *testing.T) {
	gateway := newCompatibleGateway(t)
	driver := flatkeySpec.driver(gateway.URL)

	body := gateway.sentChatBody(t, driver, "glm-5.3", &ChatConfig{DoSample: ptr(true), Temperature: ptr(0.2), MaxTokens: ptr(512), Stop: &[]string{}}, false)
	delete(body, "messages")
	if want := map[string]any{"model": "glm-5.3", "stream": false, "temperature": 0.2, "max_tokens": 512.0}; !reflect.DeepEqual(body, want) {
		t.Errorf("settings=%v, want %v", body, want)
	}

	body = gateway.sentChatBody(t, driver, "glm-5.3", &ChatConfig{Stop: &[]string{"END"}}, false)
	if !reflect.DeepEqual(body["stop"], []any{"END"}) {
		t.Errorf("stop=%v, want [END]", body["stop"])
	}
}

// flatkeyGateway is a fake Flatkey that gives every request the same answer.
// It checks the headers of each request and keeps its path and payload.
type flatkeyGateway struct {
	driver   ModelDriver // the shipped provider, bound to this gateway
	requests []string
	payload  map[string]any
}

func newFlatkeyGateway(t *testing.T, answer string) *flatkeyGateway {
	t.Helper()
	withSSRFBypass(t)
	saved := GetProviderManager()
	t.Cleanup(func() { setProviderManager(saved) })
	dir, restore := setupProviderTestDir(t, flatkeySpec.configFile)
	t.Cleanup(restore)
	if err := InitProviderManager(dir); err != nil {
		t.Fatal(err)
	}

	gateway := &flatkeyGateway{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertAttributedRequest(t, r, "User-Agent", "RAGFlow")
		gateway.requests = append(gateway.requests, r.Method+" "+r.URL.Path)
		if r.Method == http.MethodPost {
			if err := json.NewDecoder(r.Body).Decode(&gateway.payload); err != nil {
				t.Errorf("decode payload: %v", err)
			}
		}
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(server.Close)
	gateway.driver = GetProviderManager().FindProvider(flatkeyProviderName).ModelDriver.NewInstance(map[string]string{"default": server.URL})
	return gateway
}

// The list keeps text models only. Catalogued models take their types and
// output limit from the catalogue, other models get name-inferred types, and
// a Jev model outside the catalogue is still a decision model.
func TestFlatkeyListModels(t *testing.T) {
	gateway := newFlatkeyGateway(t, `{"object":"list","data":[
		{"id":"glm-5.4","object":"model","type":"text","context_length":1000000},
		{"id":"deepseek-v4-pro","object":"model","type":"text"},
		{"id":"typesafe/jev-1.13","object":"model","type":"text"},
		{"id":"typesafe/jev-9","object":"model","type":"text"},
		{"id":"some-new-model","object":"model","type":"text","context_length":200000},
		{"id":"untyped-model","object":"model"},
		{"id":"seedream-5-0","object":"model","type":"image"},
		{"id":"seedance-2.0","object":"model","type":"video"},
		{"id":"some-voice","object":"model","type":"audio"},
		{"id":"  ","object":"model","type":"text"}
	]}`)
	list, err := gateway.driver.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatal(err)
	}

	chat, vision, decision := []string{modelTypeChat}, []string{modelTypeChat, modelTypeVision}, []string{modelTypeDecision}
	want := []ListModelResponse{
		{Name: "glm-5.4", ModelTypes: vision, ContextLength: ptr(1000000), MaxOutput: ptr(128000)},
		{Name: "deepseek-v4-pro", ModelTypes: chat, ContextLength: ptr(1048576), MaxOutput: ptr(393216)},
		{Name: "typesafe/jev-1.13", ModelTypes: decision, ContextLength: ptr(64000)},
		{Name: "typesafe/jev-9", ModelTypes: decision, ModelTypesInferred: true},
		{Name: "some-new-model", ModelTypes: chat, ModelTypesInferred: true, ContextLength: ptr(200000)},
		{Name: "untyped-model", ModelTypes: chat, ModelTypesInferred: true},
	}
	if got, names := joinModelNames(list, ","), joinModelNames(want, ","); got != names {
		t.Fatalf("models=%s, want %s", got, names)
	}
	for i, model := range list {
		if !reflect.DeepEqual(model, want[i]) {
			fields, _ := json.Marshal(model)
			t.Errorf("%s: %s inferred=%t", model.Name, fields, model.ModelTypesInferred)
		}
	}
}

// A decision goes to the System One endpoint of the shipped configuration.
func TestFlatkeyDecide(t *testing.T) {
	gateway := newFlatkeyGateway(t, `{"model":"typesafe/jev-1.13","answers":{
		"topic":{"type":"choice","choice":"billing","confidence":0.94,"probabilities":{"billing":0.97,"technical":0.03}}
	},"usage":{"input_tokens":210,"output_tokens":24}}`)
	usage, model := &common.ModelUsage{}, "typesafe/jev-1.13"
	result, err := gateway.driver.Decide(t.Context(), &model, &DecideRequest{
		State: map[string]string{"ticket": "I was charged twice."},
		Questions: map[string]Question{
			"topic": Choice{Instructions: "What is the ticket about?", Criteria: map[string]string{"billing": "Charges and refunds", "technical": "Something does not work"}},
		},
	}, &APIConfig{ApiKey: &testAPIKey}, usage)
	if err != nil {
		t.Fatal(err)
	}
	if label, _ := result.Answers["topic"].ChosenLabel(); label != "billing" {
		t.Errorf("topic=%+v", result.Answers["topic"])
	}
	if usage.InputTokens != 210 || usage.OutputTokens != 24 {
		t.Errorf("usage=(%d,%d), want (210,24)", usage.InputTokens, usage.OutputTokens)
	}
	if !slices.Equal(gateway.requests, []string{"POST /systemone"}) || gateway.payload["model"] != model {
		t.Errorf("requests=%v model=%v", gateway.requests, gateway.payload["model"])
	}
	if want := map[string]any{"ticket": "I was charged twice."}; !reflect.DeepEqual(gateway.payload["state"], want) {
		t.Errorf("state=%v, want %v", gateway.payload["state"], want)
	}
}

// Without an API key every call fails before a request is sent. With one it
// reaches the gateway, which checks the key and the User-Agent.
func TestFlatkeyRequiresAPIKey(t *testing.T) {
	blank, decisionModel := "  ", "typesafe/jev-1.13"
	prompt := []Message{{Role: "user", Content: "ping"}}
	decision := &DecideRequest{State: "ping", Questions: map[string]Question{"greeting": Noul{Instructions: "Is this a greeting?"}}}
	calls := map[string]func(ModelDriver, *APIConfig) error{
		"chat": func(driver ModelDriver, apiConfig *APIConfig) error {
			_, err := driver.ChatWithMessages(t.Context(), "glm-5.4", prompt, apiConfig, nil, nil)
			return err
		},
		"stream": func(driver ModelDriver, apiConfig *APIConfig) error {
			return driver.ChatStreamlyWithSender(t.Context(), "glm-5.4", prompt, apiConfig, nil, nil, func(*string, *string) error { return nil })
		},
		"list": func(driver ModelDriver, apiConfig *APIConfig) error {
			_, err := driver.ListModels(t.Context(), apiConfig)
			return err
		},
		"connection": func(driver ModelDriver, apiConfig *APIConfig) error {
			return driver.CheckConnection(t.Context(), apiConfig)
		},
		"decision": func(driver ModelDriver, apiConfig *APIConfig) error {
			_, err := driver.Decide(t.Context(), &decisionModel, decision, apiConfig, nil)
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			gateway := newFlatkeyGateway(t, `{}`)
			for _, apiConfig := range []*APIConfig{nil, {}, {ApiKey: &blank}} {
				if err := call(gateway.driver, apiConfig); err == nil || !strings.Contains(err.Error(), "api key is required") {
					t.Errorf("err=%v, want api key is required", err)
				}
			}
			if len(gateway.requests) != 0 {
				t.Errorf("sent without an API key: %v", gateway.requests)
			}
			_ = call(gateway.driver, &APIConfig{ApiKey: &testAPIKey})
			if len(gateway.requests) != 1 {
				t.Errorf("requests=%v, want one", gateway.requests)
			}
		})
	}
}
