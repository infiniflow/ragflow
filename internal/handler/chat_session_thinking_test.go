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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
)

type thinkingPreferenceCase struct {
	model, thinking, effort string
	reject                  bool
}

func TestChatSessionHandlerThinkingPreferences(t *testing.T) {
	engine := setupModelChatCompletionAPI(t)
	fixture, baseURL := newChatModelRequestFixture(t)
	for _, provider := range []string{"MiniMax", "Protoface"} {
		seedChatModelProvider(t, provider, baseURL)
	}
	for _, model := range []struct{ id, provider, name string }{
		{"minimax-m4", "MiniMax", "MiniMax-M4"},
		{"minimax-flash", "MiniMax", "MiniMax-M3.1-Flash"},
		{"protoface", "Protoface", "deepseek/deepseek-v4.1-flash-1214"},
	} {
		seedChatModelDialog(t, model.id, model.provider, model.name)
	}
	for _, tc := range []thinkingPreferenceCase{
		{model: "minimax-m4", thinking: "default", effort: "medium"},
		{model: "minimax-m4", thinking: "disabled", reject: true},
		{model: "minimax-flash", thinking: "default", effort: "medium"},
		{model: "minimax-flash", thinking: "disabled", reject: true},
		{model: "protoface", thinking: "default", effort: "medium"},
		{model: "protoface", thinking: "disabled", effort: "none"},
		{model: "protoface", thinking: "enabled", effort: "medium"},
	} {
		t.Run(tc.model+"/"+tc.thinking, func(t *testing.T) {
			assertThinkingPreference(t, engine, fixture, tc)
		})
	}
}

func assertThinkingPreference(t *testing.T, engine *gin.Engine, fixture *chatModelRequestFixture, tc thinkingPreferenceCase) {
	t.Helper()
	payload := fmt.Sprintf(`{"chat_id":%q,"messages":[{"role":"user","content":"hello"}],"store_history_messages":false,"stream":false,"thinking":%q}`, tc.model+"-chat", tc.thinking)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/chat/completions", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer first-key")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, req)
	var response struct {
		Code int `json:"code"`
		Data struct {
			Answer string `json:"answer"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	captured := fixture.takeRequests()
	if tc.reject {
		if !strings.Contains(response.Data.Answer, "requires adaptive thinking") || len(captured) != 0 {
			t.Fatalf("explicit off: response=%s requests=%d", recorder.Body.String(), len(captured))
		}
		return
	}
	if response.Code != int(common.CodeSuccess) || response.Data.Answer != "pong" || len(captured) != 1 {
		t.Fatalf("completion response=%s requests=%d", recorder.Body.String(), len(captured))
	}
	if got := captured[0]["reasoning_effort"]; got != tc.effort {
		t.Errorf("reasoning_effort=%v, want %s", got, tc.effort)
	}
	if tc.model != "protoface" {
		thinking, _ := captured[0]["thinking"].(map[string]any)
		if thinking["type"] != "adaptive" {
			t.Errorf("thinking=%v, want adaptive", thinking)
		}
	}
}

func TestThinkingConfigValue(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  any
		ok    bool
	}{
		{value: "enabled", want: true, ok: true},
		{value: "disabled", want: false, ok: true},
		{value: "default", want: "default", ok: true},
		{value: ""},
		{value: "unknown"},
	} {
		t.Run(tc.value, func(t *testing.T) {
			if got, ok := thinkingConfigValue(tc.value); got != tc.want || ok != tc.ok {
				t.Errorf("thinkingConfigValue(%q)=(%v, %t), want (%v, %t)", tc.value, got, ok, tc.want, tc.ok)
			}
		})
	}
}
