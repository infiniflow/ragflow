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
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/flow/agent/react"
	"github.com/cloudwego/eino/schema"
	"ragflow/internal/entity/models"
)

func TestLunaAgentThinking(t *testing.T) {
	setupAllowAnyHost(t, true)
	if err := models.InitProviderManager("../../../conf/models"); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var b map[string]any
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Error(err)
			return
		}
		if r.URL.Path != "/v1/chat/completions" || b["model"] != "gpt-6-luna" || b["tools"] == nil || b["reasoning_effort"] != "none" || b["max_completion_tokens"] != float64(128) || b["max_tokens"] != nil {
			t.Errorf("unexpected request: %v", b)
		}
		raw, _ := json.Marshal(b["messages"])
		if b["stream"] == true {
			if !strings.Contains(string(raw), `"role":"tool"`) || !strings.Contains(string(raw), `"tool_call_id":"id1"`) || !strings.Contains(string(raw), "echo42") {
				t.Errorf("missing tool result: %s", raw)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		} else {
			w.Header().Set("Content-Type", "application/json")
			if strings.Contains(string(raw), "use lookup") {
				io.WriteString(w, `{"choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"id1","type":"function","function":{"name":"lookup","arguments":"{\"unused\":\"echo42\"}"}}]}}]}`)
			} else {
				io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
			}
		}
	}))
	defer srv.Close()
	for _, tc := range []struct {
		saved, override string
		allow           bool
	}{
		{"", "", false}, {"default", "", false}, {"disabled", "default", false}, {"enabled", "", false}, {"disabled", "", true}, {"enabled", "disabled", true},
	} {
		params := map[string]any{"llm_id": "gpt-6-luna@OpenAI", "api_key": "test", "base_url": srv.URL + "/v1", "max_tokens": 128}
		if tc.saved != "" {
			params["thinking"] = tc.saved
		}
		inputs := map[string]any{}
		if tc.override != "" {
			inputs["thinking"] = tc.override
		}
		p := mergeAgentParam(agentParamFromMap(params), inputs)
		var err error
		p.ModelID, p.Driver, p.APIKey, p.BaseURL, p.memberModelID, err = resolveChatModelRef(t.Context(), nil, p.ModelID, p.Driver, p.APIKey, p.BaseURL)
		if err != nil {
			t.Fatal(err)
		}
		chat, err := buildAgentChatModel(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		mdl := &roundLimitedChatModel{ToolCallingChatModel: chat, remaining: 4, maxRetries: 2, initialDelay: time.Millisecond}
		tool := &passthroughTool{name: "lookup"}
		info, err := tool.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		bound, err := mdl.WithTools([]*schema.ToolInfo{info})
		if err != nil {
			t.Fatal(err)
		}
		messages := []*schema.Message{schema.UserMessage("hi")}
		before := requests.Load()
		reply, err := bound.Generate(t.Context(), messages)
		if tc.allow {
			if err != nil || reply.Content != "ok" {
				t.Fatalf("%+v Generate: %v", tc, err)
			}
		} else if !models.IsRequestRejected(err) || failoverCanRetry(err) || strings.Contains(err.Error(), "failed after") {
			t.Fatalf("%+v Generate: %v", tc, err)
		}
		a, err := react.NewAgent(t.Context(), &react.AgentConfig{ToolCallingModel: mdl, ToolsConfig: compose.ToolsNodeConfig{Tools: []einotool.BaseTool{tool}}, StreamToolCallChecker: scanAllStreamForToolCall, MaxStep: 3})
		if err != nil {
			t.Fatal(err)
		}
		stream, err := a.Stream(t.Context(), []*schema.Message{schema.UserMessage("use lookup")})
		var answer string
		if err == nil {
			for {
				msg, e := stream.Recv()
				if e != nil {
					if !errors.Is(e, io.EOF) {
						err = e
					}
					break
				}
				if msg != nil {
					answer += msg.Content
				}
			}
			stream.Close()
		}
		if tc.allow {
			if err != nil || answer != "ok" || requests.Load() != before+3 || tool.calls.Load() != 1 {
				t.Fatalf("%+v Stream: %q %v requests=%d", tc, answer, err, requests.Load()-before)
			}
		} else if err == nil || !strings.Contains(err.Error(), "Disabled") || strings.Contains(err.Error(), "failed after") || requests.Load() != before || tool.calls.Load() != 0 {
			t.Fatalf("%+v Stream: %v requests=%d", tc, err, requests.Load()-before)
		}
	}
}
