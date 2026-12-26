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

package canvas

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"ragflow/internal/agent/component"
	"ragflow/internal/common"
	"ragflow/internal/entity/models"
)

const (
	deepResearchTemplatePath = "../templates/deep_research.json"
	deepResearchLeadID       = "Agent:NewPumasLick"
	deepResearchSourceID     = "1d97399b0bf370d3"
)

// loadDeepResearchLeadParams reads the shipped Deep research template and
// returns the lead Agent's two parameter copies: the DSL component params the
// runtime builds the Agent from, and the graph node form the editor renders.
func loadDeepResearchLeadParams(t *testing.T) (dslParams, graphForm map[string]any) {
	t.Helper()
	raw, err := os.ReadFile(deepResearchTemplatePath)
	if err != nil {
		t.Fatalf("read %s: %v", deepResearchTemplatePath, err)
	}
	var template map[string]any
	if err := json.Unmarshal(raw, &template); err != nil {
		t.Fatalf("decode %s: %v", deepResearchTemplatePath, err)
	}
	dsl, ok := template["dsl"].(map[string]any)
	if !ok {
		t.Fatal("deep research template has no dsl object")
	}
	components, ok := dsl["components"].(map[string]any)
	if !ok {
		t.Fatal("deep research template has no dsl.components object")
	}
	rawLead, ok := components[deepResearchLeadID].(map[string]any)
	if !ok {
		t.Fatalf("deep research template has no component %q", deepResearchLeadID)
	}
	obj, ok := rawLead["obj"].(map[string]any)
	if !ok {
		t.Fatalf("component %q has no obj", deepResearchLeadID)
	}
	dslParams, ok = obj["params"].(map[string]any)
	if !ok {
		t.Fatalf("component %q has no obj.params", deepResearchLeadID)
	}

	graph, ok := dsl["graph"].(map[string]any)
	if !ok {
		t.Fatal("deep research template has no dsl.graph object")
	}
	nodes, ok := graph["nodes"].([]any)
	if !ok {
		t.Fatal("deep research template has no dsl.graph.nodes list")
	}
	for _, rawNode := range nodes {
		node, ok := rawNode.(map[string]any)
		if !ok || node["id"] != deepResearchLeadID {
			continue
		}
		data, ok := node["data"].(map[string]any)
		if !ok {
			t.Fatalf("graph node %q has no data object", deepResearchLeadID)
		}
		graphForm, ok = data["form"].(map[string]any)
		if !ok {
			t.Fatalf("graph node %q has no data.form object", deepResearchLeadID)
		}
		break
	}
	if graphForm == nil {
		t.Fatalf("deep research template has no graph node %q", deepResearchLeadID)
	}
	return dslParams, graphForm
}

// TestDeepResearchTemplateParamCopiesEnableCite pins cite: true on both copies
// of the lead Agent's params. The runtime reads dsl.components while the
// editor renders dsl.graph.nodes[].data.form; both must opt into citation
// grounding so importing the template keeps them in sync.
func TestDeepResearchTemplateParamCopiesEnableCite(t *testing.T) {
	dslParams, graphForm := loadDeepResearchLeadParams(t)
	for _, copy := range []struct {
		name   string
		params map[string]any
	}{
		{"dsl.components[" + deepResearchLeadID + "].obj.params", dslParams},
		{"dsl.graph node " + deepResearchLeadID + " data.form", graphForm},
	} {
		cite, ok := copy.params["cite"].(bool)
		if !ok || !cite {
			t.Errorf("%s: cite = %v (bool=%v), want true", copy.name, copy.params["cite"], ok)
		}
	}
}

// TestDeepResearchTemplateEnablesCitationGrounding loads the shipped Deep
// research template's lead Agent params into the production AgentComponent
// and runs them against a scripted chat endpoint. The recorded source chunk
// stands in for what the template's TavilySearch tool records in canvas state;
// with cite enabled on the template, the post-stream grounding call must run
// and keep its [ID:...] marker.
func TestDeepResearchTemplateEnablesCitationGrounding(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	if err := models.InitProviderManager("../../../conf/models"); err != nil {
		t.Fatalf("models.InitProviderManager: %v", err)
	}
	previousInvoker := component.GetDefaultChatInvokerForTest()
	component.SetDefaultChatInvoker(nil)
	t.Cleanup(func() { component.SetDefaultChatInvoker(previousInvoker) })

	leadParams, _ := loadDeepResearchLeadParams(t)

	var leadCalls, groundingCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Stream   bool `json:"stream"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode chat request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		system := ""
		if len(request.Messages) > 0 {
			system = request.Messages[0].Content
		}
		answer := "REPORT"
		switch {
		case strings.Contains(system, "agent for adding correct citations"):
			groundingCalls.Add(1)
			if !strings.Contains(system, "ID: "+deepResearchSourceID) {
				t.Errorf("grounding prompt does not list recorded source %q", deepResearchSourceID)
			}
			answer = "REPORT [ID:" + deepResearchSourceID + "]"
		case strings.HasPrefix(system, "You are a Strategy Research Director"):
			leadCalls.Add(1)
		default:
			t.Errorf("unexpected chat request system prompt: %.120q", system)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if request.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			chunk, err := json.Marshal(map[string]any{
				"choices": []any{map[string]any{
					"index":         0,
					"delta":         map[string]any{"role": "assistant", "content": answer},
					"finish_reason": "stop",
				}},
			})
			if err != nil {
				t.Errorf("marshal stream chunk: %v", err)
				return
			}
			fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", chunk)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{
				"index":         0,
				"message":       map[string]any{"role": "assistant", "content": answer},
				"finish_reason": "stop",
			}},
		})
	}))
	defer server.Close()

	// Point the copied template params at the scripted local endpoint.
	leadParams["llm_id"] = "stub-model"
	leadParams["driver"] = "OpenAI-API-Compatible"
	leadParams["api_key"] = "synthetic"
	leadParams["base_url"] = server.URL

	comp, err := component.New("Agent", leadParams)
	if err != nil {
		t.Fatalf("component.New(Agent): %v", err)
	}
	state := NewCanvasState("deep-research-cite", "deep-research-task")
	state.Sys["query"] = "How is AI transforming healthcare?"
	state.SetRetrievalChunks([]map[string]any{{
		"id":            deepResearchSourceID,
		"content":       "AI adoption in healthcare is accelerating.",
		"document_name": "AI in healthcare",
	}})
	out, err := comp.Invoke(withState(t.Context(), state), nil, map[string]any{})
	if err != nil {
		t.Fatalf("Agent.Invoke: %v", err)
	}

	wantContent := "REPORT [ID:" + deepResearchSourceID + "]"
	if got := out["content"]; got != wantContent {
		t.Errorf("content = %q, want %q", got, wantContent)
	}
	if got := out["grounding_status"]; got != "applied" {
		t.Errorf("grounding_status = %v, want applied", got)
	}
	if got := leadCalls.Load(); got != 1 {
		t.Errorf("lead chat calls = %d, want 1", got)
	}
	if got := groundingCalls.Load(); got != 1 {
		t.Errorf("citation grounding calls = %d, want 1", got)
	}
}
