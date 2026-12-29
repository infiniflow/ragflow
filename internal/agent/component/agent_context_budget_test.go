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

package component

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/cloudwego/eino/schema"

	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/tokenizer"
)

func TestAnySearchAgentFitsActualModelRequest(t *testing.T) {
	setupAllowAnyHost(t, true)
	if err := models.InitProviderManager("../../../conf/models"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, toolName string
		streaming      bool
	}{
		{"search", "anysearch_search", false},
		{"search stream", "anysearch_search", true},
		{"extract", "anysearch_extract", false},
		{"extract stream", "anysearch_extract", true},
		{"generic", "retrieval", false},
		{"generic stream", "retrieval", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const window = 1024
			var received atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request map[string]any
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					w.WriteHeader(400)
					return
				}
				received.Store(true)
				if tc.toolName == "retrieval" {
					messages := request["messages"].([]any)
					if len(messages) != 4 {
						t.Errorf("got %d messages, want both results", len(messages))
					} else {
						large, small := messages[2].(map[string]any), messages[3].(map[string]any)
						var omitted map[string]string
						if large["tool_call_id"] != "call-1" || json.Unmarshal([]byte(fmt.Sprint(large["content"])), &omitted) != nil ||
							!strings.Contains(omitted["_ERROR"], "retrieval") || small["tool_call_id"] != "call-2" || small["content"] != "small evidence" {
							t.Errorf("expected a compact omission and intact small result, got %.300v and %v", large, small)
						}
					}
				}
				encoded, _ := json.Marshal(request["messages"])
				toolDefinitions, _ := json.Marshal(request["tools"])
				if tokenizer.NumTokensFromString(string(encoded))+tokenizer.NumTokensFromString(string(toolDefinitions))+128 > window {
					w.WriteHeader(400)
					fmt.Fprint(w, `{"error":{"message":"context length exceeded","type":"invalid_request_error"}}`)
					return
				}
				if request["stream"] == true {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"bounded\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
					return
				}
				fmt.Fprint(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"bounded"},"finish_reason":"stop"}]}`)
			}))
			defer server.Close()
			outputTokens := 128
			inner, err := buildAgentChatModel(t.Context(), AgentParam{ModelID: "small-model", Driver: "OpenAI-API-Compatible", APIKey: "synthetic", BaseURL: server.URL, MaxTokens: &outputTokens})
			if err != nil {
				t.Fatal(err)
			}
			wrapper := &roundLimitedChatModel{ToolCallingChatModel: inner, remaining: 2, contextLength: window, outputTokens: 128}
			bound, err := wrapper.WithTools([]*schema.ToolInfo{{Name: tc.toolName, Desc: strings.Repeat("Read the web. ", 20)}})
			if err != nil {
				t.Fatal(err)
			}
			wrapper = bound.(*roundLimitedChatModel)
			original := strings.Repeat("evidence ", 5000)
			input := []*schema.Message{schema.UserMessage("Find evidence"), {Role: schema.Assistant, ToolCalls: []schema.ToolCall{{ID: "call-1", Type: "function", Function: schema.FunctionCall{Name: tc.toolName, Arguments: `{}`}}}}, {Role: schema.Tool, ToolCallID: "call-1", ToolName: tc.toolName, Content: original}}
			if tc.toolName == "retrieval" {
				input[0].Content += strings.Repeat(" question", 480)
				input[1].ToolCalls = append(input[1].ToolCalls, schema.ToolCall{ID: "call-2", Type: "function", Function: schema.FunctionCall{Name: tc.toolName, Arguments: `{}`}})
				input[2].Content = strings.Repeat("📚", 1000)
				original = input[2].Content
				input = append(input, &schema.Message{Role: schema.Tool, ToolCallID: "call-2", ToolName: tc.toolName, Content: "small evidence"})
			}
			if tc.streaming {
				stream, err := wrapper.Stream(t.Context(), input)
				if err != nil {
					t.Fatal(err)
				}
				defer stream.Close()
				for {
					_, err = stream.Recv()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
				}
			} else {
				if _, err := wrapper.Generate(t.Context(), input); err != nil {
					t.Fatal(err)
				}
			}
			if !received.Load() {
				t.Fatal("no actual HTTP model request")
			}
			if input[2].Content != original {
				t.Fatal("original tool evidence was mutated")
			}
		})
	}
}

func TestAnySearchAgentBudgetPreservesImageAndEvidence(t *testing.T) {
	setupAllowAnyHost(t, true)
	if err := models.InitProviderManager("../../../conf/models"); err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 96, 96))
	_, _ = rand.New(rand.NewSource(1)).Read(img.Pix)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	uri := "data:image/png;base64," + base64.StdEncoding.EncodeToString(encoded.Bytes())
	const evidence = `{"queries":[{"results":[{"content":"small usable result"}]}]}`
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprint(streaming), func(t *testing.T) {
			var received atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Messages []struct {
						Role    string          `json:"role"`
						Content json.RawMessage `json:"content"`
					} `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				received.Store(true)
				if len(request.Messages) != 3 {
					t.Errorf("messages=%d, want user, tool call and tool result", len(request.Messages))
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				var parts []struct {
					Type     string `json:"type"`
					Text     string `json:"text"`
					ImageURL *struct {
						URL string `json:"url"`
					} `json:"image_url"`
				}
				if err := json.Unmarshal(request.Messages[0].Content, &parts); err != nil {
					t.Error(err)
				}
				if len(parts) != 2 || parts[0].Text != "Compare the image with web evidence" || parts[1].ImageURL == nil || parts[1].ImageURL.URL != uri {
					t.Error("model request lost or changed user text/image")
				}
				var result string
				if err := json.Unmarshal(request.Messages[2].Content, &result); err != nil || result != evidence {
					t.Errorf("successful AnySearch evidence changed: %s", request.Messages[2].Content)
				}
				if streaming {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"compared\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
					return
				}
				fmt.Fprint(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"compared"},"finish_reason":"stop"}]}`)
			}))
			defer server.Close()
			outputTokens := 128
			inner, err := buildAgentChatModel(t.Context(), AgentParam{ModelID: "small-model", Driver: "OpenAI-API-Compatible", APIKey: "synthetic", BaseURL: server.URL, MaxTokens: &outputTokens})
			if err != nil {
				t.Fatal(err)
			}
			wrapper := &roundLimitedChatModel{ToolCallingChatModel: inner, remaining: 2, contextLength: 1024, outputTokens: outputTokens}
			bound, err := wrapper.WithTools([]*schema.ToolInfo{{Name: "anysearch_search", Desc: "Search the web"}})
			if err != nil {
				t.Fatal(err)
			}
			wrapper = bound.(*roundLimitedChatModel)
			input := buildAgentInputMessages(t.Context(), AgentParam{UserPrompt: "Compare the image with web evidence", visualFiles: []string{uri}})
			input = append(input, &schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{ID: "call-1", Type: "function", Function: schema.FunctionCall{Name: "anysearch_search", Arguments: `{"query":"q"}`}}}}, &schema.Message{Role: schema.Tool, ToolCallID: "call-1", ToolName: "anysearch_search", Content: evidence})
			if streaming {
				stream, err := wrapper.Stream(t.Context(), input)
				if err != nil {
					t.Fatal(err)
				}
				defer stream.Close()
				for {
					_, err := stream.Recv()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
				}
			} else if _, err := wrapper.Generate(t.Context(), input); err != nil {
				t.Fatal(err)
			}
			if !received.Load() {
				t.Fatal("no actual HTTP model request")
			}
			if *input[0].UserInputMultiContent[1].Image.URL != uri || input[2].Content != evidence {
				t.Fatal("original image or tool evidence was mutated")
			}
		})
	}
}

func TestAnySearchAgentBudgetRejectsOversizedMultimodalText(t *testing.T) {
	for _, plainContent := range []string{"", "Plain content alongside multipart text"} {
		t.Run(plainContent, func(t *testing.T) {
			user := userMessageWithImages("Short first part", []string{"https://example.com/image.png"})
			user.Content = plainContent
			user.UserInputMultiContent = append(user.UserInputMultiContent, schema.MessageInputPart{Type: schema.ChatMessagePartTypeText, Text: strings.Repeat("oversized user text ", 5000)})
			model := &roundLimitedChatModel{contextLength: 1024, outputTokens: 128}
			input := []*schema.Message{&user, {Role: schema.Tool, ToolName: "anysearch_search", Content: "small usable result"}}
			if _, err := model.fitModelInput(input); err == nil {
				t.Fatal("oversized multipart user text was accepted after omitting AnySearch output")
			}
		})
	}
}

func TestAnySearchAgentBudgetPreservesOtherEvidence(t *testing.T) {
	model := &roundLimitedChatModel{contextLength: 2048, outputTokens: 256}
	input := []*schema.Message{schema.UserMessage("Find evidence"), {Role: schema.Assistant, ToolCalls: []schema.ToolCall{{ID: "large-call", Function: schema.FunctionCall{Name: "anysearch_search"}}}}, {Role: schema.Tool, ToolCallID: "large-call", Content: strings.Repeat("large ", 5000)}, {Role: schema.Tool, ToolName: "anysearch_search", ToolCallID: "small-call", Content: `{"queries":[{"results":[{"content":"small usable result"}]}]}`}}
	fitted, err := model.fitModelInput(input)
	if err != nil {
		t.Fatal(err)
	}
	if fitted[2].ToolCallID != "large-call" || !json.Valid([]byte(fitted[2].Content)) || !strings.Contains(fitted[2].Content, "_ERROR") {
		t.Fatalf("invalid replacement: %+v", fitted[2])
	}
	if fitted[3].Content != input[3].Content {
		t.Fatal("smaller independent result was lost")
	}
	model.toolSchemaTokens = 2048
	if _, err = model.fitModelInput(input); err == nil {
		t.Fatal("unfittable schema budget was accepted")
	}
}

func TestAnySearchAgentUsesTenantContextOverride(t *testing.T) {
	db := setupComponentTestDB(t)
	for _, row := range []any{
		&entity.TenantModelProvider{ID: "budget-provider", UserID: "tenant-1", TenantID: "tenant-1", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "budget-instance", ProviderID: "budget-provider", InstanceName: "default", APIKey: "synthetic", Status: "active"},
		&entity.TenantModel{ID: "0123456789abcdef0123456789abcdef", ProviderID: "budget-provider", InstanceID: "budget-instance", ModelName: "gpt-4o", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"max_tokens":2048}`},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	previous := agentRunner
	t.Cleanup(func() { agentRunner = previous })
	var contextLength int
	agentRunner = func(_ context.Context, p AgentParam) (*schema.Message, error) {
		contextLength = p.contextLength
		return schema.AssistantMessage("ok", nil), nil
	}
	component := NewAgentComponent(AgentParam{ModelID: "0123456789abcdef0123456789abcdef", UserPrompt: "Find evidence"})
	if _, err := component.Invoke(stateWithTenant("tenant-1"), db, nil); err != nil {
		t.Fatal(err)
	}
	if contextLength != 2048 {
		t.Fatalf("context length=%d, want tenant override 2048", contextLength)
	}
}

func TestAgentContextBudgetDropsOldestHistoryTurnsFirst(t *testing.T) {
	m := roundLimitedChatModel{contextLength: 512}
	input := []*schema.Message{
		schema.SystemMessage("policy"), schema.UserMessage(strings.Repeat("old ", 700)),
		schema.AssistantMessage("old answer", nil), schema.UserMessage("recent"), schema.AssistantMessage("recent answer", nil),
		schema.UserMessage("current"), schema.AssistantMessage("", []schema.ToolCall{{ID: "now"}}),
		{Role: schema.Tool, ToolCallID: "now", Content: "fresh evidence"},
	}
	got, err := m.fitModelInput(input)
	if err != nil || len(got) != 6 || got[0] != input[0] || got[1] != input[3] || got[5] != input[7] {
		t.Fatalf("expected only the oldest turn removed, messages=%d err=%v", len(got), err)
	}
}

func TestAgentContextBudgetDropsHistoryToolCallPairsAtomically(t *testing.T) {
	m := roundLimitedChatModel{contextLength: 256}
	input := []*schema.Message{
		schema.UserMessage("old"), schema.AssistantMessage("", []schema.ToolCall{{ID: "old"}}),
		{Role: schema.Tool, ToolCallID: "old", Content: strings.Repeat("row ", 500)},
		schema.AssistantMessage("answer", nil), schema.UserMessage("current"),
	}
	got, err := m.fitModelInput(input)
	if err != nil || len(got) != 1 || got[0] != input[4] || input[0].Content != "old" {
		t.Fatalf("expected only current user, messages=%d err=%v", len(got), err)
	}
}

func TestAgentContextBudgetTruncatesGenericToolOutputBeforeOmitting(t *testing.T) {
	m := roundLimitedChatModel{contextLength: 1024, outputTokens: 128}
	original := strings.Repeat("中文数据行 ", 1000)
	input := []*schema.Message{schema.UserMessage("query"), schema.AssistantMessage("", []schema.ToolCall{{ID: "sql", Function: schema.FunctionCall{Name: "execute_sql"}}}), {Role: schema.Tool, ToolCallID: "sql", Content: original}}
	got, err := m.fitModelInput(input)
	if err != nil {
		t.Fatal(err)
	}
	var preview struct {
		Truncated     bool `json:"_truncated"`
		Tool, Preview string
	}
	if json.Unmarshal([]byte(got[2].Content), &preview) != nil || !preview.Truncated || preview.Tool != "execute_sql" || utf8.RuneCountInString(preview.Preview) < 256 || !strings.HasPrefix(original, preview.Preview) || input[2].Content != original || got[2].ToolCallID != "sql" {
		t.Fatal("expected valid prefix preview with original evidence unchanged")
	}
	encoded, _ := json.Marshal(got)
	if tokenizer.NumTokensFromString(string(encoded)) > int(float64(m.contextLength)*0.97)-m.outputTokens {
		t.Fatal("preview exceeds budget")
	}
}

func TestAgentContextBudgetHandlesMultipartToolOutput(t *testing.T) {
	setupAllowAnyHost(t, true)
	if err := models.InitProviderManager("../../../conf/models"); err != nil {
		t.Fatal(err)
	}
	const uri = "https://example.com/image.png"
	for _, tc := range []struct {
		window int
		marker string
	}{{180, "_ERROR"}, {1600, "_truncated"}} {
		t.Run(tc.marker, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Messages []struct {
						Role    string
						Content json.RawMessage
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 3 {
					t.Errorf("invalid messages: %v", err)
					w.WriteHeader(400)
					return
				}
				var parts []struct {
					Type, Text string
					Image      struct{ URL string } `json:"image_url"`
				}
				if err := json.Unmarshal(request.Messages[2].Content, &parts); err != nil || len(parts) != 2 || parts[0].Image.URL != uri || parts[1].Type != "text" || !json.Valid([]byte(parts[1].Text)) || !strings.Contains(parts[1].Text, tc.marker) {
					t.Errorf("missing image or %s on wire: %.200s", tc.marker, request.Messages[2].Content)
				}
				fmt.Fprint(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
			}))
			defer server.Close()
			inner, err := buildAgentChatModel(t.Context(), AgentParam{ModelID: "small-model", Driver: "OpenAI-API-Compatible", APIKey: "synthetic", BaseURL: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			m := roundLimitedChatModel{ToolCallingChatModel: inner, remaining: 1, contextLength: tc.window}
			original := strings.Repeat("📚", 1000)
			tool := userMessageWithImages(original, []string{uri})
			tool.Role, tool.ToolName, tool.ToolCallID = schema.Tool, "crawler", "id"
			input := []*schema.Message{schema.UserMessage("query"), schema.AssistantMessage("", []schema.ToolCall{{ID: "id", Type: "function", Function: schema.FunctionCall{Name: "crawler", Arguments: `{}`}}}), &tool}
			if _, err = m.Generate(t.Context(), input); err != nil {
				t.Fatal(err)
			}
			if len(tool.UserInputMultiContent) != 2 || tool.UserInputMultiContent[0].Text != original || *tool.UserInputMultiContent[1].Image.URL != uri {
				t.Fatal("mutated tool payload")
			}
		})
	}
}

func TestAgentContextBudgetErrorsWhenUnfittableAfterTrimming(t *testing.T) {
	m := roundLimitedChatModel{contextLength: 128}
	for _, input := range [][]*schema.Message{{schema.UserMessage(strings.Repeat("huge ", 300))}, {schema.UserMessage(strings.Repeat("question ", 80))}} {
		if _, err := m.fitModelInput(m.roundInput(input)); err == nil || !strings.Contains(err.Error(), "context") {
			t.Fatal("expected context error including final instruction")
		}
	}
}

func TestRoundLimitedChatModelMergesExhaustedPromptIntoLeadingSystem(t *testing.T) {
	m := roundLimitedChatModel{}
	user := schema.UserMessage("question")
	system := schema.SystemMessage("policy")
	for _, input := range [][]*schema.Message{{user}, {system, user}} {
		got := m.roundInput(input)
		if len(got) != 2 || got[0].Role != schema.System || !strings.Contains(got[0].Content, "budget is exhausted") || got[1] != user || system.Content != "policy" || (len(input) == 2 && !strings.HasPrefix(got[0].Content, "policy\n\n")) {
			t.Error("expected one leading system message and unchanged input")
		}
	}
}

func TestAgentContextBudgetLargeMaxTokens(t *testing.T) {
	setupAllowAnyHost(t, true)
	if err := models.InitProviderManager("../../../conf/models"); err != nil {
		t.Fatal(err)
	}
	for _, window := range []int{0, 8192} {
		t.Run(fmt.Sprint(window), func(t *testing.T) {
			limit, want := 8192, 4096
			if window == 0 {
				limit, want = 16384, 16384
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					MaxTokens int `json:"max_tokens"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.MaxTokens != want {
					t.Errorf("sent max_tokens=%d, want %d, err=%v", request.MaxTokens, want, err)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			p := AgentParam{ModelID: "local", Driver: "OpenAI-API-Compatible", APIKey: "synthetic", BaseURL: server.URL, UserPrompt: "Hello", MaxRounds: 1, MaxTokens: &limit, contextLength: window}
			msg, err := runEinoReActAgent(t.Context(), p)
			if err != nil || msg.Content != "ok" {
				t.Fatalf("short request rejected: %v", err)
			}
		})
	}
}

func TestAgentContextBudgetStopsGroupFailover(t *testing.T) {
	db := setupComponentTestDB(t)
	for _, schemaTokens := range []int{0, 256} {
		limiter := &roundLimitedChatModel{remaining: 1, contextLength: 128, toolSchemaTokens: schemaTokens}
		group := &groupFailoverChatModel{inner: limiter, currentID: "member", group: agentModelGroup{db: db, tenantID: "tenant", modelRef: "gp-0123456789abcdef0123456789abcdef"}}
		input := []*schema.Message{schema.UserMessage(strings.Repeat("huge ", 300))}
		_, want := limiter.fitModelInput(input)
		if want == nil || failoverCanRetry(fmt.Errorf("wrapped: %w", want)) {
			t.Fatal("local budget failure must not retire a member")
		}
		_, err := group.Generate(t.Context(), input)
		if err == nil || err.Error() != want.Error() {
			t.Errorf("Generate attempted failover: %v", err)
		}
		stream, err := group.Stream(t.Context(), input)
		if err != nil {
			t.Fatal(err)
		}
		_, err = stream.Recv()
		stream.Close()
		if err == nil || err.Error() != want.Error() {
			t.Errorf("Stream attempted failover: %v", err)
		}
	}
	if !failoverCanRetry(io.ErrUnexpectedEOF) {
		t.Error("transport failures should still retry")
	}
}

func TestAgentContextBudgetDropsOnlyPrologue(t *testing.T) {
	input := []*schema.Message{schema.SystemMessage("policy"), schema.AssistantMessage(strings.Repeat("welcome ", 500), nil), schema.UserMessage("first"), schema.AssistantMessage("answer", nil), schema.UserMessage("current")}
	m := roundLimitedChatModel{contextLength: 256}
	got, err := m.fitModelInput(input)
	if err != nil || len(got) != 4 || got[0] != input[0] || got[1] != input[2] || got[2] != input[3] || got[3] != input[4] {
		t.Fatalf("lost first complete turn: %d messages, %v", len(got), err)
	}
}

func TestAgentContextBudgetPreviewSearchBound(t *testing.T) {
	text := strings.Repeat("<>&\"\n", 200000)
	calls := 0
	preview := searchToolPreview(text, func(prefix string) string {
		calls++
		encoded, _ := json.Marshal(prefix)
		if len(encoded) > 500000 {
			return ""
		}
		return prefix
	})
	if calls > 20 || !strings.HasPrefix(text, preview) || len(preview) < 256 {
		t.Fatalf("preview length=%d after %d checks", len(preview), calls)
	}
	encoded, _ := json.Marshal(text[:len(preview)+1])
	if len(encoded) <= 500000 {
		t.Fatal("a longer prefix fits")
	}
}

func TestAgentContextBudgetAnonymousTool(t *testing.T) {
	m := roundLimitedChatModel{contextLength: 180}
	got, err := m.fitModelInput([]*schema.Message{schema.UserMessage("query"), {Role: schema.Tool, Content: strings.Repeat("📚", 1000)}})
	if err != nil || !strings.Contains(got[1].Content, "Tool output omitted because") {
		t.Fatalf("bad anonymous tool omission: %v %v", got, err)
	}
}

func TestAgentContextBudgetRefreshesMemberWindow(t *testing.T) {
	db := setupComponentTestDB(t)
	if err := models.InitProviderManager("../../../conf/models"); err != nil {
		t.Fatal(err)
	}
	p := AgentParam{Driver: "OpenAI-API-Compatible", ModelID: "local", APIKey: "synthetic"}
	for i, window := range []int{32768, 2048} {
		p.memberModelID = fmt.Sprintf("%032d", i+1)
		row := entity.TenantModel{ID: p.memberModelID, ProviderID: "provider", InstanceID: "instance", ModelName: fmt.Sprintf("model-%d", i), ModelType: int(entity.ModelTypeChat), Status: "active", Extra: fmt.Sprintf(`{"max_tokens":%d}`, window)}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		p.resolveContextLength(t.Context(), db, "tenant", "gp-0123456789abcdef0123456789abcdef")
		m, err := buildRoundLimitedModel(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		if m.contextLength != window || m.outputTokens != min(1024, window/4) {
			t.Fatalf("member window=%d reserve=%d", m.contextLength, m.outputTokens)
		}
	}
}

func TestAgentContextBudgetCountsOnlyTransmittedReasoning(t *testing.T) {
	if err := models.InitProviderManager("../../../conf/models"); err != nil {
		t.Fatal(err)
	}
	trace := strings.Repeat(" reasoning", 4000)
	call := schema.AssistantMessage("", []schema.ToolCall{{ID: "id", Function: schema.FunctionCall{Name: "lookup", Arguments: "{}"}}})
	call.ReasoningContent = trace
	input := []*schema.Message{schema.UserMessage("question"), call, {Role: schema.Tool, ToolCallID: "id", Content: "answer"}}
	for _, tc := range []struct {
		driver, name string
		replay       bool
	}{
		{"OpenAI-API-Compatible", "MiniMax-M3", false},
		{"MiniMax", "MiniMax-M3", true},
		{"MiniMax", "MiniMax-M2", false},
	} {
		t.Run(tc.driver+"/"+tc.name, func(t *testing.T) {
			limit := 4096
			m, err := buildRoundLimitedModel(t.Context(), AgentParam{Driver: tc.driver, ModelID: tc.name, APIKey: "synthetic", BaseURL: "https://example.com", contextLength: 8192, MaxTokens: &limit})
			if err != nil {
				t.Fatal(err)
			}
			got, err := m.fitModelInput(input)
			if tc.replay {
				if err == nil {
					t.Fatal("replayed reasoning did not consume budget")
				}
			} else if err != nil || got[1] != call || got[2] != input[2] {
				t.Fatalf("unsent reasoning displaced evidence: %v", err)
			}
			if call.ReasoningContent != trace {
				t.Fatal("original reasoning changed")
			}
		})
	}
}

type budgetMarshalCounter int

func (c *budgetMarshalCounter) MarshalJSON() ([]byte, error) {
	(*c)++
	return []byte("0"), nil
}

func TestAgentContextBudgetAvoidsRescanningUnchangedMessages(t *testing.T) {
	var scans budgetMarshalCounter
	user := schema.UserMessage("compare")
	user.Extra = map[string]any{"counter": &scans}
	input := []*schema.Message{user}
	for i := 0; i < 16; i++ {
		input = append(input, &schema.Message{Role: schema.Tool, ToolName: "lookup", ToolCallID: fmt.Sprint(i), Content: strings.Repeat(" result", 2000)})
	}
	m := roundLimitedChatModel{contextLength: 1600}
	got, err := m.fitModelInput(input)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("unchanged user message encoded %d times", scans)
	if scans == 0 || scans > 4 {
		t.Errorf("unchanged user message encoded %d times", scans)
	}
	encoded, _ := json.Marshal(got)
	if tokenizer.NumTokensFromString(string(encoded)) > 1552 || len(got) != len(input) {
		t.Fatal("invalid fitted request")
	}
}
