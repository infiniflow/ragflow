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
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/entity/models"
)

// webSearchSpecialistParams returns the two copies of the Web Search
// Specialist's params in the shipped Deep research template: the one the
// runtime executes and the one the editor renders and saves back.
func webSearchSpecialistParams(t *testing.T) map[string]map[string]any {
	t.Helper()
	raw, err := os.ReadFile("../templates/deep_research.json")
	if err != nil {
		t.Fatal(err)
	}
	var template struct {
		DSL struct {
			Components map[string]struct {
				Obj struct {
					Params struct {
						Tools []struct {
							Name   string         `json:"name"`
							Params map[string]any `json:"params"`
						} `json:"tools"`
					} `json:"params"`
				} `json:"obj"`
			} `json:"components"`
			Graph struct {
				Nodes []struct {
					Data struct {
						Name string         `json:"name"`
						Form map[string]any `json:"form"`
					} `json:"data"`
				} `json:"nodes"`
			} `json:"graph"`
		} `json:"dsl"`
	}
	if err := json.Unmarshal(raw, &template); err != nil {
		t.Fatal(err)
	}

	const specialist = "Web Search Specialist"
	copies := make(map[string]map[string]any, 2)
	for _, component := range template.DSL.Components {
		for _, tool := range component.Obj.Params.Tools {
			if tool.Name == specialist {
				copies["runtime"] = tool.Params
			}
		}
	}
	for _, node := range template.DSL.Graph.Nodes {
		if node.Data.Name == specialist {
			copies["editor"] = node.Data.Form
		}
	}
	if len(copies) != 2 {
		t.Fatalf("found %d copies of the %s, want runtime and editor", len(copies), specialist)
	}
	return copies
}

// The specialist's prompt asks for several rounds of searching. A model that
// issues one search per turn must be able to refine it after reading results.
func TestDeepResearchTemplateAllowsFollowUpSearches(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	// Without a key the tool reports an error instead of calling Tavily, which
	// is enough here: the round budget does not depend on the search result.
	t.Setenv("TAVILY_API_KEY", "")
	if err := models.InitProviderManager("../../../conf/models"); err != nil {
		t.Fatal(err)
	}

	for name, params := range webSearchSpecialistParams(t) {
		t.Run(name, func(t *testing.T) {
			searches := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Stream     bool  `json:"stream"`
					Tools      []any `json:"tools"`
					ToolChoice any   `json:"tool_choice"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Errorf("decode chat request: %v", err)
				}
				message, finish := map[string]any{"role": "assistant", "content": "RESEARCH_URLS"}, "stop"
				if len(request.Tools) > 0 && request.ToolChoice != "none" {
					searches++
					finish = "tool_calls"
					message = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{
						"index": 0, "id": fmt.Sprintf("call_%d", searches), "type": "function",
						"function": map[string]any{"name": "tavily_search", "arguments": `{"query":"AI in healthcare"}`},
					}}}
				}
				if !request.Stream {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": finish}}})
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				chunk, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": message, "finish_reason": finish}}})
				_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", chunk)
			}))
			defer server.Close()

			params["llm_id"] = "stub"
			params["driver"] = "OpenAI-API-Compatible"
			params["api_key"] = "synthetic"
			params["base_url"] = server.URL
			agent, err := New("Agent", params)
			if err != nil {
				t.Fatalf("New(Agent): %v", err)
			}
			state := runtime.NewCanvasState("run-deep-research", "task-deep-research")
			state.Sys["query"] = "How is AI transforming healthcare?"
			out, err := agent.Invoke(runtime.WithState(t.Context(), state), nil, map[string]any{})
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if searches < 2 {
				t.Errorf("specialist ran %d search round(s), want follow-up searches", searches)
			}
			if out["content"] != "RESEARCH_URLS" {
				t.Errorf("content = %q, want the final URL list", out["content"])
			}
		})
	}
}

// The specialist only picks links; Content Deep Reader extracts the pages. Raw
// content would put every result's full page text into the specialist's context.
func TestDeepResearchTemplateSearchesWithoutPageText(t *testing.T) {
	for name, params := range webSearchSpecialistParams(t) {
		t.Run(name, func(t *testing.T) {
			tools, _ := params["tools"].([]any)
			if len(tools) != 1 {
				t.Fatalf("specialist has %d tools, want TavilySearch only", len(tools))
			}
			search, _ := tools[0].(map[string]any)
			searchParams, _ := search["params"].(map[string]any)
			if search["component_name"] != "TavilySearch" || searchParams["include_raw_content"] != false {
				t.Errorf("%v include_raw_content = %v, want false", search["component_name"], searchParams["include_raw_content"])
			}
		})
	}
}
