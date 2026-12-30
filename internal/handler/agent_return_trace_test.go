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

//go:build !desktop

package handler

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/entity"
)

// returnTraceRunEvents is a two-node run: Begin and Retrieval finish, the
// Retrieval node reports a 64-bit id, the Message node streams the answer.
func returnTraceRunEvents() []canvas.RunEvent {
	return []canvas.RunEvent{
		{Type: "workflow_started", MessageID: "msg-1", SessionID: "sess-1", Data: `{"inputs":{}}`},
		{Type: "node_finished", MessageID: "msg-1", SessionID: "sess-1", Data: `{"component_id":"begin","component_name":"Begin","outputs":{}}`},
		{Type: "node_finished", MessageID: "msg-1", SessionID: "sess-1", Data: `{"component_id":"retrieval","component_name":"Retrieval","outputs":{"doc_id":11099848653006015581}}`},
		{Type: "message", MessageID: "msg-1", SessionID: "sess-1", Data: `{"content":"hello"}`},
		{Type: "message_end", MessageID: "msg-1", SessionID: "sess-1", Data: `{}`},
		{Type: "workflow_finished", MessageID: "msg-1", SessionID: "sess-1", Data: `{"usage":{"total_tokens":3}}`},
		{Type: "done", Data: ""},
	}
}

func callAgentChatCompletions(t *testing.T, body string, events []canvas.RunEvent) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")
	(&AgentHandler{chatRunner: &stubChatRunner{events: events}}).AgentChatCompletions(c)
	return w
}

func nonStreamAnswerData(t *testing.T, w *httptest.ResponseRecorder) map[string]json.RawMessage {
	t.Helper()
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Event string                     `json:"event"`
			Data  map[string]json.RawMessage `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v; body %q", err, w.Body.String())
	}
	if resp.Code != 0 || resp.Data.Event != "message_end" {
		t.Fatalf("unexpected response envelope: %q", w.Body.String())
	}
	return resp.Data.Data
}

type decodedTraceItem struct {
	ComponentID string            `json:"component_id"`
	Trace       []json.RawMessage `json:"trace"`
}

// TestAgentChatCompletions_NonStreamingReturnTrace checks that return_trace=true
// adds data.trace to the aggregated answer, one {component_id, trace: [data]}
// entry per finished node in finish order, with node payload numbers intact.
func TestAgentChatCompletions_NonStreamingReturnTrace(t *testing.T) {
	w := callAgentChatCompletions(t, `{"agent_id":"a1","query":"hi","stream":false,"return_trace":true}`, returnTraceRunEvents())
	data := nonStreamAnswerData(t, w)
	raw, ok := data["trace"]
	if !ok {
		t.Fatalf("response data has no trace: %q", w.Body.String())
	}
	var trace []decodedTraceItem
	if err := json.Unmarshal(raw, &trace); err != nil {
		t.Fatalf("decode trace: %v; trace %s", err, raw)
	}
	if len(trace) != 2 || trace[0].ComponentID != "begin" || trace[1].ComponentID != "retrieval" {
		t.Fatalf("trace = %s, want entries for begin and retrieval in finish order", raw)
	}
	for i, want := range []string{`"component_id":"begin"`, `"component_id":"retrieval"`} {
		if len(trace[i].Trace) != 1 || !strings.Contains(string(trace[i].Trace[0]), want) {
			t.Errorf("trace[%d].trace = %s, want the node_finished data containing %s", i, trace[i].Trace, want)
		}
	}
	if !strings.Contains(string(raw), "11099848653006015581") {
		t.Errorf("trace lost the 64-bit id: %s", raw)
	}
	if string(data["content"]) != `"hello"` {
		t.Errorf("content = %s, want hello", data["content"])
	}
}

// TestAgentChatCompletions_NonStreamingWithoutReturnTrace checks that an omitted
// or false return_trace leaves the aggregated answer without a trace key, and
// that both responses are identical.
func TestAgentChatCompletions_NonStreamingWithoutReturnTrace(t *testing.T) {
	omitted := callAgentChatCompletions(t, `{"agent_id":"a1","query":"hi","stream":false}`, returnTraceRunEvents())
	explicit := callAgentChatCompletions(t, `{"agent_id":"a1","query":"hi","stream":false,"return_trace":false}`, returnTraceRunEvents())
	for _, w := range []*httptest.ResponseRecorder{omitted, explicit} {
		if _, ok := nonStreamAnswerData(t, w)["trace"]; ok {
			t.Errorf("response carries trace without return_trace=true: %q", w.Body.String())
		}
	}
	if omitted.Body.String() != explicit.Body.String() {
		t.Errorf("omitted and false return_trace differ:\n%s\n%s", omitted.Body.String(), explicit.Body.String())
	}
}

// TestAgentChatCompletions_NonStreamingReturnTraceWithoutNodes checks that
// return_trace=true returns an empty trace list when no node finished.
func TestAgentChatCompletions_NonStreamingReturnTraceWithoutNodes(t *testing.T) {
	events := []canvas.RunEvent{
		{Type: "message", MessageID: "msg-1", SessionID: "sess-1", Data: `{"content":"hello"}`},
		{Type: "message_end", MessageID: "msg-1", SessionID: "sess-1", Data: `{}`},
	}
	data := nonStreamAnswerData(t, callAgentChatCompletions(t, `{"agent_id":"a1","query":"hi","stream":false,"return_trace":true}`, events))
	if got := string(data["trace"]); got != "[]" {
		t.Errorf("trace = %s, want []", got)
	}
}

// TestAgentChatCompletions_NonStreamingReturnTraceAfterNodeError checks that a
// node that finished with an error is still listed in the trace with its error.
func TestAgentChatCompletions_NonStreamingReturnTraceAfterNodeError(t *testing.T) {
	events := []canvas.RunEvent{
		{Type: "node_finished", MessageID: "msg-1", SessionID: "sess-1", Data: `{"component_id":"begin","outputs":{}}`},
		{Type: "node_finished", MessageID: "msg-1", SessionID: "sess-1", Data: `{"component_id":"agent","outputs":{},"error":"tool timed out"}`},
		{Type: "error", MessageID: "msg-1", SessionID: "sess-1", Data: `{"message":"tool timed out","kind":"user"}`},
	}
	w := callAgentChatCompletions(t, `{"agent_id":"a1","query":"hi","stream":false,"return_trace":true}`, events)
	var resp struct {
		Data struct {
			Data map[string]json.RawMessage `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v; body %q", err, w.Body.String())
	}
	var trace []decodedTraceItem
	if err := json.Unmarshal(resp.Data.Data["trace"], &trace); err != nil {
		t.Fatalf("decode trace: %v; body %q", err, w.Body.String())
	}
	if len(trace) != 2 || trace[1].ComponentID != "agent" || !strings.Contains(string(trace[1].Trace[0]), `"error":"tool timed out"`) {
		t.Errorf("trace = %s, want begin and the failed agent node with its error", resp.Data.Data["trace"])
	}
}

func parseAgentCompletionSSEFrames(t *testing.T, body string) []map[string]json.RawMessage {
	t.Helper()
	var frames []map[string]json.RawMessage
	for _, line := range strings.Split(body, "\n") {
		payload, ok := strings.CutPrefix(line, "data:")
		if !ok || strings.TrimSpace(payload) == "[DONE]" {
			continue
		}
		var frame map[string]json.RawMessage
		if err := json.Unmarshal([]byte(payload), &frame); err != nil {
			t.Fatalf("decode SSE frame %q: %v", payload, err)
		}
		frames = append(frames, frame)
	}
	return frames
}

// TestAgentChatCompletions_StreamReturnTrace checks that with stream=true and
// return_trace=true each node_finished event carries data.trace with the nodes
// finished so far, and that other events carry no trace.
func TestAgentChatCompletions_StreamReturnTrace(t *testing.T) {
	w := callAgentChatCompletions(t, `{"agent_id":"a1","query":"hi","stream":true,"return_trace":true}`, returnTraceRunEvents())
	finished := 0
	for _, frame := range parseAgentCompletionSSEFrames(t, w.Body.String()) {
		var data map[string]json.RawMessage
		if raw, ok := frame["data"]; ok {
			_ = json.Unmarshal(raw, &data)
		}
		if string(frame["event"]) != `"node_finished"` {
			if _, ok := data["trace"]; ok {
				t.Errorf("event %s carries trace, want trace only on node_finished: %s", frame["event"], frame["data"])
			}
			continue
		}
		finished++
		var trace []decodedTraceItem
		if err := json.Unmarshal(data["trace"], &trace); err != nil {
			t.Fatalf("node_finished %d has no decodable data.trace: %v; data %s", finished, err, frame["data"])
		}
		if len(trace) != finished {
			t.Errorf("node_finished %d trace has %d entries, want %d", finished, len(trace), finished)
		}
	}
	if finished != 2 {
		t.Fatalf("saw %d node_finished events, want 2; body %q", finished, w.Body.String())
	}
	if !strings.HasSuffix(w.Body.String(), "data:[DONE]\n\n") {
		t.Errorf("stream should end with [DONE], got %q", w.Body.String())
	}
}

// TestAgentChatCompletions_StreamWithoutReturnTrace checks that streaming
// without return_trace=true leaves node_finished events without data.trace.
func TestAgentChatCompletions_StreamWithoutReturnTrace(t *testing.T) {
	for _, body := range []string{
		`{"agent_id":"a1","query":"hi","stream":true}`,
		`{"agent_id":"a1","query":"hi","stream":true,"return_trace":false}`,
	} {
		w := callAgentChatCompletions(t, body, returnTraceRunEvents())
		for _, frame := range parseAgentCompletionSSEFrames(t, w.Body.String()) {
			var data map[string]json.RawMessage
			if raw, ok := frame["data"]; ok {
				_ = json.Unmarshal(raw, &data)
			}
			if _, ok := data["trace"]; ok {
				t.Errorf("request %s: event %s carries trace: %s", body, frame["event"], frame["data"])
			}
		}
	}
}
