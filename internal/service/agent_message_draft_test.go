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

package service

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

func messageDraftDSL(params map[string]any) entity.JSONMap {
	return entity.JSONMap{"graph": map[string]any{"nodes": []any{map[string]any{"id": "begin"}, map[string]any{"id": "message"}}, "edges": []any{}}, "components": map[string]any{
		"begin":   map[string]any{"obj": map[string]any{"component_name": "Begin", "params": map[string]any{}}, "downstream": []any{"message"}},
		"message": map[string]any{"obj": map[string]any{"component_name": "Message", "params": params}, "upstream": []any{"begin"}},
	}, "path": []any{}}
}

func TestMessageDraftRoundTripAndExecution(t *testing.T) {
	setupAgentSessionServiceTest(t)
	tests := []struct {
		name   string
		params map[string]any
		valid  bool
	}{
		{"missing", map[string]any{}, false},
		{"empty text", map[string]any{"text": ""}, false},
		{"blank text", map[string]any{"text": " \t"}, false},
		{"empty string", map[string]any{"content": ""}, false},
		{"null", map[string]any{"content": nil}, false},
		{"empty array", map[string]any{"content": []any{}}, false},
		{"empty rows", map[string]any{"content": []any{"", " "}}, false},
		{"partial", map[string]any{"content": []any{"hello", ""}}, false},
		{"valid", map[string]any{"content": []any{"hello", "world"}}, true},
		{"valid text", map[string]any{"text": "hello"}, true},
	}
	svc := NewAgentService()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			title := "Message " + tt.name
			ctx := serviceTestContext(t, "user-1", "user-1")
			row, code, err := svc.CreateAgent(ctx, &CreateAgentRequest{Title: &title, DSL: messageDraftDSL(tt.params)})
			if err != nil || code != common.CodeSuccess {
				t.Fatalf("create: code=%v err=%v", code, err)
			}
			for range 2 {
				if err := svc.UpdateAgent(ctx, row.ID, map[string]any{"dsl": messageDraftDSL(tt.params)}); err != nil {
					t.Fatalf("save: %v", err)
				}
				saved, err := svc.GetAgent(ctx, row.ID)
				if err != nil {
					t.Fatal(err)
				}
				got := saved.DSL["components"].(map[string]any)["message"].(map[string]any)["obj"].(map[string]any)["params"]
				if !reflect.DeepEqual(got, tt.params) {
					t.Fatalf("params=%#v want %#v", got, tt.params)
				}
				versions, err := dao.NewUserCanvasVersionDAO().ListByCanvasID(t.Context(), dao.DB, row.ID)
				// v5.2 §5.1: every manual Save mints a new version row, so repeated
				// saves of identical DSL accumulate versions rather than reusing one.
				// We only assert that at least one version exists and carries the
				// latest DSL; the exact count is owned by the versioning design.
				if err != nil || len(versions) < 1 {
					t.Fatalf("versions=%v err=%v", len(versions), err)
				}
				if !reflect.DeepEqual(versions[0].DSL["components"].(map[string]any)["message"].(map[string]any)["obj"].(map[string]any)["params"], tt.params) {
					t.Fatal("draft version changed params")
				}
			}
			c, err := canvas.DecodeFromDSL(messageDraftDSL(tt.params))
			if err != nil {
				t.Fatal(err)
			}
			compiled, err := canvas.Compile(t.Context(), c)
			if !tt.valid {
				_, runErr := svc.buildRunFunc(row.ID, nil, messageDraftDSL(tt.params))(t.Context(), map[string]any{"user_id": "user-1"})
				_, userFacing := errors.AsType[*runtime.UserFacingError](runErr)
				if !userFacing || !strings.Contains(runErr.Error(), "content does not support empty") {
					t.Fatalf("run must return clear validation error: %v", runErr)
				}
				if err == nil || !strings.Contains(err.Error(), "content does not support empty") {
					t.Fatalf("compile error=%v", err)
				}
				if err := svc.UpdateAgent(ctx, row.ID, map[string]any{"dsl": messageDraftDSL(tt.params), "release": true}); err == nil || !strings.Contains(err.Error(), "content does not support empty") {
					t.Fatalf("release validation error = %v, want incomplete Message error", err)
				}
				if _, err := svc.PublishAgent(ctx, row.ID, &PublishAgentRequest{DSL: messageDraftDSL(tt.params)}); err == nil || !strings.Contains(err.Error(), "content does not support empty") {
					t.Fatalf("publish validation error = %v, want incomplete Message error", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			state := canvas.NewCanvasState("message-test", "message-test")
			if _, err := compiled.Workflow.Invoke(canvas.WithState(t.Context(), state), map[string]any{}); err != nil {
				t.Fatalf("invoke: %v", err)
			}
			want := "hello"
			if tt.name == "valid" {
				want = "helloworld"
			}
			if got, err := state.GetVar("message@content"); err != nil || got != want {
				t.Fatalf("content = %#v err=%v, want %q", got, err, want)
			}
		})
	}
}
