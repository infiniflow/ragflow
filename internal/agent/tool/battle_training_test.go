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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"
)

func battleTrainingStub(t *testing.T) (*BattleTrainingTool, *[]string) {
	t.Helper()
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.RequestURI())
		if r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected Authorization header sent to public API")
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/ladder":
			_, _ = w.Write([]byte(`{"entries":[
				{"rank":1,"bot":"alpha","score":2107,"rating":2157,"wins":10,"losses":2,"draws":3,"games":15,"secret":"drop"},
				{"rank":2,"bot":"beta","score":2000,"rating":2050,"wins":8,"losses":4,"draws":3,"games":15}
			]}`))
		case r.URL.Path == "/api/bots/alpha":
			_, _ = w.Write([]byte(`{"name":"alpha","handle":"a","theater":"armor","theaters":{"armor":{"rank":1}},"versions":[{"id":"v1"},{"id":"v2"}]}`))
		case r.URL.Path == "/api/matches":
			_, _ = w.Write([]byte(`{"matches":[{"id":"m1","ladder":"public","status":"done","winner":0,"score":[3,1],"watch_url":"https://battle.training/watch?match=m1","a":{"bot":"alpha","rating_before":2100,"rating_after":2110},"b":{"bot":"beta"}}]}`))
		case r.URL.Path == "/api/live":
			_, _ = w.Write([]byte(`{"live":[{"id":"m2","ladder":"air","status":"running","a":{"bot":"alpha"},"b":{"bot":"beta"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	tool := NewBattleTrainingTool()
	tool.baseURL = server.URL
	return tool, &paths
}

func TestBattleTraining_RegisteredTool(t *testing.T) {
	tools, err := BuildAll([]string{"BattleTraining"}, nil)
	if err != nil {
		t.Fatalf("BuildAll: %v", err)
	}
	invokable, ok := tools[0].(einotool.InvokableTool)
	if !ok {
		t.Fatalf("registered tool %T is not invokable", tools[0])
	}
	info, err := invokable.Info(t.Context())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if info.Name != "battle_training" {
		t.Errorf("name = %q, want battle_training", info.Name)
	}
	schema, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		t.Fatalf("ToJSONSchema: %v", err)
	}
	for _, name := range []string{"api_key", "secret_key", "token"} {
		if _, ok := schema.Properties.Get(name); ok {
			t.Errorf("schema exposes credential parameter %q", name)
		}
	}
}

func TestBattleTraining_Operations(t *testing.T) {
	tool, paths := battleTrainingStub(t)
	cases := []struct {
		name string
		args string
		want string
	}{
		{"ladder default", `{}`, `"bot":"alpha"`},
		{"ladder limit", `{"operation":"ladder","limit":1}`, `"ladder":[{"bot":"alpha"`},
		{"bot", `{"operation":"bot","bot_name":"alpha"}`, `"versions":2`},
		{"matches", `{"operation":"matches","limit":5,"bot_name":"alpha"}`, `"id":"m1"`},
		{"matches top_n alias", `{"operation":"matches","top_n":7}`, `"id":"m1"`},
		{"matches limit wins", `{"operation":"matches","limit":5,"top_n":7}`, `"id":"m1"`},
		{"live", `{"operation":"live"}`, `"status":"running"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := tool.InvokableRun(t.Context(), tc.args)
			if err != nil {
				t.Fatalf("InvokableRun: %v (%s)", err, out)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("output %s does not contain %s", out, tc.want)
			}
			if tc.name == "ladder limit" {
				var env struct {
					Items struct {
						Ladder []any `json:"ladder"`
						Total  int   `json:"total"`
					} `json:"items"`
				}
				if err := json.Unmarshal([]byte(out), &env); err != nil || len(env.Items.Ladder) != 1 || env.Items.Total != 2 {
					t.Errorf("ladder limit: len=%d total=%d err=%v, want 1/2", len(env.Items.Ladder), env.Items.Total, err)
				}
			}
			if strings.Contains(out, "secret") {
				t.Errorf("output leaked untrimmed field: %s", out)
			}
		})
	}
	wantPaths := []string{"/api/ladder", "/api/ladder", "/api/bots/alpha", "/api/matches?bot=alpha&limit=5", "/api/matches?limit=7", "/api/matches?limit=5", "/api/live"}
	if strings.Join(*paths, ",") != strings.Join(wantPaths, ",") {
		t.Errorf("paths = %v, want %v", *paths, wantPaths)
	}
}

func TestBattleTraining_RejectsBadInput(t *testing.T) {
	tool, _ := battleTrainingStub(t)
	for _, args := range []string{
		`{not json`,
		`{"operation":"delete"}`,
		`{"operation":"bot"}`,
	} {
		out, err := tool.InvokableRun(t.Context(), args)
		if err != nil {
			t.Errorf("args %s: model-visible error must be nil Go error, got %v", args, err)
		}
		var envelope battleTrainingEnvelope
		if decodeErr := json.Unmarshal([]byte(out), &envelope); decodeErr != nil || envelope.Error == "" {
			t.Errorf("args %s: output %s is not an error envelope", args, out)
		}
	}
}

func TestBattleTraining_NotFound(t *testing.T) {
	tool, _ := battleTrainingStub(t)
	out, err := tool.InvokableRun(t.Context(), `{"operation":"bot","bot_name":"missing"}`)
	if err != nil || !strings.Contains(out, "404") {
		t.Fatalf("err=%v output=%s, want nil error + 404 envelope", err, out)
	}
}

func TestBuildBattleTrainingRequest_ClampsLimit(t *testing.T) {
	endpoint, operation, limit, err := buildBattleTrainingRequest(
		"https://api.battle.training",
		battleTrainingParams{Operation: "matches", Limit: 5000},
	)
	if err != nil {
		t.Fatalf("buildBattleTrainingRequest: %v", err)
	}
	if operation != "matches" || limit != battleTrainingMaxLimit ||
		!strings.Contains(endpoint, "limit=100") {
		t.Errorf("endpoint=%s operation=%s limit=%d", endpoint, operation, limit)
	}
}

func TestBattleTraining_CanvasAdapter(t *testing.T) {
	tool := NewBattleTrainingTool()
	spec := tool.ComponentSpec()
	for _, k := range []string{"operation", "bot_name", "limit"} {
		if _, ok := spec.Inputs[k]; !ok {
			t.Errorf("spec missing input %s", k)
		}
	}
	for _, k := range []string{"formalized_content", "json"} {
		if _, ok := spec.Outputs[k]; !ok {
			t.Errorf("spec missing output %s", k)
		}
	}
	out := tool.BuildComponentOutputs(map[string]any{
		"operation": "ladder",
		"items":     map[string]any{"ladder": []any{}, "total": 0},
	})
	if out["formalized_content"] == "" || out["json"] == nil {
		t.Errorf("outputs=%v", out)
	}
	errOut := tool.BuildComponentOutputs(map[string]any{
		"_ERROR": "battle_training: not found (404). Check the bot name.",
	})
	if !strings.Contains(errOut["formalized_content"].(string), "404") {
		t.Errorf("err outputs=%v", errOut)
	}
}
