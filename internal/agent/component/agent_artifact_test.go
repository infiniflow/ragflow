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
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/flow/agent/react"
	"github.com/cloudwego/eino/schema"

	"ragflow/internal/agent/runtime"
	agenttool "ragflow/internal/agent/tool"
	"ragflow/internal/entity/models"
)

// artifactTool is an invokable tool that returns a JSON envelope with _ARTIFACTS.
type artifactTool struct {
	result string
}

func (t *artifactTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "artifact_tool",
		Desc: "returns artifacts",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"unused": {Type: schema.String},
		}),
	}, nil
}

func (t *artifactTool) InvokableRun(_ context.Context, _ string, _ ...tool.Option) (string, error) {
	return t.result, nil
}

// artifactModel is a scripted ToolCallingChatModel that emits one tool call
// and then a final answer.
type artifactModel struct {
	turn     int
	callID   string
	toolName string
	toolArgs string
	final    string
}

func (m *artifactModel) Generate(_ context.Context, _ []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.turn++
	if m.turn == 1 {
		return &schema.Message{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:   m.callID,
				Type: "function",
				Function: schema.FunctionCall{
					Name:      m.toolName,
					Arguments: m.toolArgs,
				},
			}},
		}, nil
	}
	return &schema.Message{Role: schema.Assistant, Content: m.final}, nil
}

func (m *artifactModel) Stream(_ context.Context, _ []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	sr, sw := schema.Pipe[*schema.Message](1)
	sw.Close()
	return sr, nil
}

func (m *artifactModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func TestAgent_ReActAgent_CollectsArtifactsFromCodeExecTool(t *testing.T) {
	toolResult, err := json.Marshal(map[string]any{
		"tool_called": true,
		"message":     "CodeExec executed",
		"_ARTIFACTS": []map[string]any{
			{
				"name": "agent_artifact_bug_demo.png",
				"url":  "/api/v1/documents/artifact/1ae8d553478544628bb8be267d502371.png",
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal tool result: %v", err)
	}

	opt, future := react.WithMessageFuture()
	agent, err := react.NewAgent(t.Context(), &react.AgentConfig{
		ToolCallingModel: &artifactModel{
			callID:   "call_1",
			toolName: "artifact_tool",
			toolArgs: `{"unused":"x"}`,
			final:    "The image has been generated.",
		},
		ToolsConfig: compose.ToolsNodeConfig{
			Tools: []tool.BaseTool{&artifactTool{result: string(toolResult)}},
		},
		MaxStep: 3,
	})
	if err != nil {
		t.Fatalf("react.NewAgent: %v", err)
	}

	_, err = agent.Generate(t.Context(), []*schema.Message{
		schema.UserMessage("generate a test image"),
	}, opt)
	if err != nil {
		t.Fatalf("agent.Generate: %v", err)
	}

	// Drain the future so collectArtifactsFromToolCalls can iterate synchronously.
	msgs := drainFutureMessages(t, future)
	if len(msgs) == 0 {
		t.Fatal("MessageFuture produced no messages")
	}

	// Re-create the same sequence in a context and call the collector.
	fakeFuture := newSliceFuture(msgs)
	ctx := setArtifactCollector(t.Context(), fakeFuture)
	got := collectArtifactsFromToolCalls(ctx, nil)

	if len(got) != 1 {
		t.Fatalf("collected %d artifacts, want 1", len(got))
	}
	if got[0].Name != "agent_artifact_bug_demo.png" {
		t.Errorf("name=%q, want agent_artifact_bug_demo.png", got[0].Name)
	}
	if got[0].URL == "" {
		t.Error("artifact URL is empty")
	}

	md := formatArtifactMarkdown(got, "done")
	want := "![agent_artifact_bug_demo.png](/api/v1/documents/artifact/1ae8d553478544628bb8be267d502371.png)"
	if !strings.Contains(md, want) {
		t.Errorf("markdown=%q, want substring %q", md, want)
	}
}

func TestExtractArtifactsFromToolMessageAcceptsSandboxContent(t *testing.T) {
	msg := &schema.Message{Role: schema.Tool, Content: `{"_ARTIFACTS":[{"name":"chart.png","mime_type":"image/png","url":"/api/v1/documents/artifact/abc.png"},{"name":"inline.png","mime_type":"image/png","content_b64":"aW1hZ2U="}]}`}
	got := extractArtifactsFromToolMessage(msg)
	if len(got) != 1 || got[0].URL != "/api/v1/documents/artifact/abc.png" || got[0].MIMEType != "image/png" {
		t.Fatalf("got %#v, want hosted artifact only", got)
	}
}

func TestArtifactCollectorPreparedByInvokeReceivesRunnerFuture(t *testing.T) {
	ctx := prepareArtifactCollector(t.Context())
	ctx = setArtifactCollector(ctx, newSliceFuture(nil))
	if getArtifactCollector(ctx) == nil {
		t.Fatal("runner future was not visible to Agent.Invoke")
	}
	recordArtifactsFromToolMessage(ctx, &schema.Message{Role: schema.Tool, Content: `{"_ARTIFACTS":[{"name":"chart.png","mime_type":"image/png","content_b64":"aW1hZ2U="}]}`})
	got := collectArtifactsFromToolCalls(ctx, nil)
	if len(got) != 0 {
		t.Fatalf("got %#v, want no artifacts without a hosted URL", got)
	}
}

func TestAgentNestedArtifacts(t *testing.T) {
	setupAllowAnyHost(t, true)
	if err := models.InitProviderManager("../../../conf/models"); err != nil {
		t.Fatal(err)
	}
	previous := getDefaultChatInvoker()
	SetDefaultChatInvoker(nil)
	t.Cleanup(func() { SetDefaultChatInvoker(previous) })
	sandbox := agenttool.GetSandboxClient()
	agenttool.SetSandboxClient(fakeSandboxClient(func(_ context.Context, req agenttool.SandboxRequest) (*agenttool.SandboxResponse, error) {
		file := req.Script + ".png"
		return &agenttool.SandboxResponse{Metadata: map[string]any{
			"artifacts": []map[string]any{{"name": file, "url": "/" + file}},
		}}, nil
	}))
	t.Cleanup(func() { agenttool.SetSandboxClient(sandbox) })

	// Exercise Eino's graph callbacks, which route tool results to a MessageFuture.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveArtifactModel(t, w, r)
	}))
	defer server.Close()
	param := func(name string) AgentParam {
		return AgentParam{ModelID: name, Driver: "OpenAI-API-Compatible", APIKey: "stub", BaseURL: server.URL,
			UserPrompt: "task", MaxRounds: 5, Tools: []string{"code_exec"}}
	}
	parent := param("parent")
	parent.SubAgents = []SubAgentTool{{Name: "child", Param: param("child")}, {Name: "empty", Param: param("empty")}}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var live strings.Builder
	ctx = runtime.WithAgentMessageEmitter(ctx, func(s, _ string) { live.WriteString(s) })
	out, err := NewAgentComponent(parent).Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The parent stream and the child can publish in either order.
	const a, b = "\n\n![A.png](/A.png)", "\n\n![B.png](/B.png)"
	if got := live.String(); got != out["content"] || (got != "parent"+a+b && got != "parent"+b+a) {
		t.Errorf("recorded %q, streamed %q, want parent with A and B once each", out["content"], got)
	}
	artifacts, _ := out["artifacts"].([]artifactEntry)
	urls := make(map[string]int)
	for _, artifact := range artifacts {
		urls[artifact.URL]++
	}
	if len(artifacts) != 2 || urls["/A.png"] != 1 || urls["/B.png"] != 1 {
		t.Errorf("parent artifacts: %#v", artifacts)
	}
}

func serveArtifactModel(t *testing.T, w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model    string
		Stream   bool
		Messages []struct{ Role, Content string }
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var results []string
	for _, m := range req.Messages {
		if m.Role == "tool" {
			results = append(results, m.Content)
		}
	}
	var name, args string
	switch req.Model {
	case "parent":
		switch len(results) {
		case 0:
			name, args = "execute_code", `{"language":"python","code":"A"}`
		case 1:
			name, args = "child", `{"user_prompt":"draw"}`
		case 2:
			name, args = "empty", `{"user_prompt":"report"}`
		default:
			if results[1] != "child\n\n![B.png](/B.png)" || results[2] != "empty" {
				t.Errorf("unexpected tool results: %q", results)
			}
		}
	case "child":
		if len(results) == 0 {
			name, args = "execute_code", `{"language":"python","code":"B"}`
		}
	}
	message := map[string]any{"role": "assistant", "content": req.Model}
	reason := "stop"
	if name != "" {
		call := map[string]any{"index": 0, "id": req.Model + name, "type": "function", "function": schema.FunctionCall{Name: name, Arguments: args}}
		message = map[string]any{"role": "assistant", "tool_calls": []any{call}}
		reason = "tool_calls"
	}
	if req.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		delta, _ := json.Marshal(message)
		fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":%q}]}\n\ndata: [DONE]\n\n", delta, reason)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": message, "finish_reason": reason}}})
}

func checkArtifactChild(t *testing.T, ctx context.Context, name, want string) {
	t.Helper()
	child := &subAgentTool{spec: SubAgentTool{Name: name, Param: AgentParam{ModelID: name, UserPrompt: "task"}}}
	got, err := child.InvokableRun(ctx, "{}")
	if err != nil || got != want {
		t.Errorf("%s returned %q, %v, want %q", name, got, err, want)
	}
}

func TestAgentParallelChildArtifacts(t *testing.T) {
	ctx := prepareArtifactCollector(t.Context())
	withAgentRunner(t, func(ctx context.Context, p AgentParam) (*schema.Message, error) {
		result := fmt.Sprintf(`{"_ARTIFACTS":[{"name":"%[1]s.png","url":"/%[1]s.png"},{"name":"shared.png","url":"/shared.png"}]}`, p.ModelID)
		recordArtifactsFromToolMessage(ctx, schema.ToolMessage(result, p.ModelID))
		return schema.AssistantMessage("done", nil), nil
	})
	var wg sync.WaitGroup
	for _, name := range []string{"left", "right"} {
		wg.Go(func() {
			want := fmt.Sprintf("done\n\n![%[1]s.png](/%[1]s.png)\n\n![shared.png](/shared.png)", name)
			checkArtifactChild(t, ctx, name, want)
		})
	}
	wg.Wait()
	urls := make(map[string]int)
	for _, a := range collectArtifactsFromToolCalls(ctx, nil) {
		urls[a.URL]++
	}
	if len(urls) != 3 || urls["/left.png"] != 1 || urls["/right.png"] != 1 || urls["/shared.png"] != 1 {
		t.Errorf("parent artifact counts: %v", urls)
	}
}

func drainFutureMessages(t *testing.T, future react.MessageFuture) []*schema.Message {
	t.Helper()
	var out []*schema.Message
	iter := future.GetMessages()
	for {
		msg, ok, err := iter.Next()
		if err != nil {
			t.Fatalf("MessageFuture.Next: %v", err)
		}
		if !ok {
			break
		}
		out = append(out, msg)
	}
	return out
}

// sliceFuture is a react.MessageFuture backed by a slice.
type sliceFuture struct {
	iter *react.Iterator[*schema.Message]
}

func newSliceFuture(messages []*schema.Message) *sliceFuture {
	// Re-run a real react agent whose model returns the supplied messages as
	// tool-call / tool-response / final-answer sequence. This gives us a real
	// react.Iterator populated by eino's own callback plumbing.
	opt, future := react.WithMessageFuture()

	// Extract any tool name referenced by the replayed messages so the agent's
	// tool node can dispatch it.
	toolName := "passthrough"
	for _, m := range messages {
		for _, tc := range m.ToolCalls {
			if tc.Function.Name != "" {
				toolName = tc.Function.Name
			}
		}
	}

	model := &replayModel{messages: messages}
	agent, err := react.NewAgent(context.Background(), &react.AgentConfig{
		ToolCallingModel: model,
		ToolsConfig: compose.ToolsNodeConfig{
			Tools: []tool.BaseTool{&passthroughTool{name: toolName}},
		},
		MaxStep: len(messages) + 1,
	})
	if err != nil {
		panic(err)
	}
	_, err = agent.Generate(context.Background(), []*schema.Message{
		schema.UserMessage("replay"),
	}, opt)
	if err != nil {
		panic(err)
	}
	return &sliceFuture{iter: future.GetMessages()}
}

func (f *sliceFuture) GetMessages() *react.Iterator[*schema.Message] {
	return f.iter
}

func (f *sliceFuture) GetMessageStreams() *react.Iterator[*schema.StreamReader[*schema.Message]] {
	return nil
}

// replayModel replays a scripted sequence of messages on successive Generate calls.
type replayModel struct {
	messages []*schema.Message
	pos      int
}

func (m *replayModel) Generate(_ context.Context, _ []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	if m.pos >= len(m.messages) {
		return &schema.Message{Role: schema.Assistant, Content: "done"}, nil
	}
	msg := m.messages[m.pos]
	m.pos++
	return msg, nil
}

func (m *replayModel) Stream(_ context.Context, _ []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	sr, sw := schema.Pipe[*schema.Message](1)
	sw.Close()
	return sr, nil
}

func (m *replayModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

// passthroughTool echoes its input as a tool result.
type passthroughTool struct {
	name  string
	calls atomic.Int32
}

func (t *passthroughTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: t.name,
		Desc: "echoes arguments",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"unused": {Type: schema.String},
		}),
	}, nil
}

func (t *passthroughTool) InvokableRun(_ context.Context, argumentsInJSON string, _ ...tool.Option) (string, error) {
	t.calls.Add(1)
	return argumentsInJSON, nil
}

// TestAgent_StreamedArtifactMarkdownIsEmittedLive verifies Python parity for
// the streaming path: when the LLM already streamed its answer (so
// AgentMessageEventsEmitted is true), the tool-artifact markdown appended to
// the recorded content must ALSO be emitted as a trailing live delta.
// Python's stream_output_with_tools_async yields "\n\n" + artifact_md after
// the LLM stream; without this the chat shows the model text but never the
// artifact image (the frontend only ever receives what is emitted live).
func TestAgent_StreamedArtifactMarkdownIsEmittedLive(t *testing.T) {
	var emitted strings.Builder
	ctx := runtime.WithAgentMessageEmitter(t.Context(), func(content, _ string) {
		emitted.WriteString(content)
	})

	const artifactURL = "/api/v1/documents/artifact/8e6a1d70-f69c-4e78-b188-c04df906e34e.png"
	const wantMD = "![sales_axes.png](" + artifactURL + ")"

	withAgentRunner(t, func(runCtx context.Context, _ AgentParam) (*schema.Message, error) {
		// Seed the artifact collector (invokeNow prepares it before the runner).
		if collector, ok := runCtx.Value(artifactCollectorKey{}).(*artifactCollector); ok {
			collector.artifacts = []artifactEntry{{
				Name:     "sales_axes.png",
				URL:      artifactURL,
				MIMEType: "image/png",
			}}
		}
		// Simulate the LLM having streamed its answer without embedding the
		// artifact URL, then return the final assistant message.
		runtime.EmitAgentMessage(runCtx, "The chart is ready.", "")
		return &schema.Message{Role: schema.Assistant, Content: "The chart is ready."}, nil
	})

	c := NewAgentComponent(AgentParam{ModelID: "stub", MaxRounds: 1})
	out, err := c.Invoke(ctx, nil, map[string]any{"user_prompt": "draw a chart"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}

	if got := emitted.String(); !strings.Contains(got, wantMD) {
		t.Errorf("live-emitted content = %q, want it to contain %q", got, wantMD)
	}
	if content, ok := out["content"].(string); !ok || !strings.Contains(content, wantMD) {
		t.Errorf("recorded content = %v, want it to contain %q", out["content"], wantMD)
	}
}

// TestAgent_UnstreamedArtifactMarkdownNotDoubleEmitted guards the non-streamed
// path: when no delta was emitted live, the whole content+artifactMD is emitted
// once and the recorded content matches, with no duplicate artifact link.
func TestAgent_UnstreamedArtifactMarkdownRecorded(t *testing.T) {
	var emitted strings.Builder
	ctx := runtime.WithAgentMessageEmitter(t.Context(), func(content, _ string) {
		emitted.WriteString(content)
	})

	const artifactURL = "/api/v1/documents/artifact/9946035d-975d-450a-82e5-ff028ede857d.png"
	const wantMD = "![simple_plot.png](" + artifactURL + ")"

	withAgentRunner(t, func(runCtx context.Context, _ AgentParam) (*schema.Message, error) {
		if collector, ok := runCtx.Value(artifactCollectorKey{}).(*artifactCollector); ok {
			collector.artifacts = []artifactEntry{{
				Name:     "simple_plot.png",
				URL:      artifactURL,
				MIMEType: "image/png",
			}}
		}
		// No EmitAgentMessage here: nothing was streamed, so the whole answer
		// is emitted at once by invokeNow.
		return &schema.Message{Role: schema.Assistant, Content: "done"}, nil
	})

	c := NewAgentComponent(AgentParam{ModelID: "stub", MaxRounds: 1})
	out, err := c.Invoke(ctx, nil, map[string]any{"user_prompt": "run"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}

	got := emitted.String()
	if got != "done\n\n"+wantMD {
		t.Errorf("live-emitted content = %q, want %q", got, "done\n\n"+wantMD)
	}
	if content, ok := out["content"].(string); !ok || content != "done\n\n"+wantMD {
		t.Errorf("recorded content = %v, want %q", out["content"], "done\n\n"+wantMD)
	}
}
