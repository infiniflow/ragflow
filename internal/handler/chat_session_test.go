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

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service"

	"github.com/gin-gonic/gin"
)

func TestChatSessionHandlerUpdateMessageFeedback_RejectsEmptyBody(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/api/v1/chats/chat-1/sessions/session-1/messages/msg-1/feedback", nil)
	ctx.Params = gin.Params{
		{Key: "chat_id", Value: "chat-1"},
		{Key: "session_id", Value: "session-1"},
		{Key: "msg_id", Value: "msg-1"},
	}
	ctx.Set("user", &entity.User{ID: "user-1"})

	handler := NewChatSessionHandler(service.NewChatSessionService(), nil)
	handler.UpdateMessageFeedback(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d", recorder.Code)
	}

	var body map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response body: %v", err)
	}
	if got := body["code"]; got != float64(common.CodeArgumentError) {
		t.Fatalf("code=%v", got)
	}
	if got := body["message"]; got != "Request body cannot be empty" {
		t.Fatalf("message=%v", got)
	}
}

func TestChatSessionHandlerUpdateMessageFeedback_RejectsEmptyJSONObject(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/api/v1/chats/chat-1/sessions/session-1/messages/msg-1/feedback", strings.NewReader(`{}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Params = gin.Params{
		{Key: "chat_id", Value: "chat-1"},
		{Key: "session_id", Value: "session-1"},
		{Key: "msg_id", Value: "msg-1"},
	}
	ctx.Set("user", &entity.User{ID: "user-1"})

	handler := NewChatSessionHandler(service.NewChatSessionService(), nil)
	handler.UpdateMessageFeedback(ctx)

	var body map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response body: %v", err)
	}
	if got := body["code"]; got != float64(common.CodeArgumentError) {
		t.Fatalf("code=%v", got)
	}
	if got := body["message"]; got != "Request body cannot be empty" {
		t.Fatalf("message=%v", got)
	}
}

func TestChatSessionHandlerChatCompletionsPromptQueryAndTemplate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		query, body string
		wantPrompt  *bool
		wantArgs    map[string]any
	}{
		{"", `{"include_prompt":"custom"}`, nil, map[string]any{"include_prompt": "custom"}},
		{"", `{"include_prompt":false}`, nil, map[string]any{"include_prompt": false}},
		{"?include_prompt=false", `{"include_prompt":"custom","repetition_penalty":1.25}`, new(false), map[string]any{"include_prompt": "custom"}},
		{"?include_prompt=true", `{"include_prompt":false}`, new(true), map[string]any{"include_prompt": false}},
		{"?include_prompt=false", `{"question":"hi"}`, new(false), map[string]any{}},
	} {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/chat/completions"+tc.query, strings.NewReader(tc.body))
		var req ChatCompletionsRequest
		kwargs, err := req.bind(ctx)
		if err != nil {
			t.Errorf("%s %s: %v", tc.query, tc.body, err)
			continue
		}
		if !reflect.DeepEqual(req.IncludePrompt, tc.wantPrompt) {
			t.Errorf("%s %s: incorrect response option", tc.query, tc.body)
		}
		if !reflect.DeepEqual(kwargs, tc.wantArgs) {
			t.Errorf("%s %s: got template arguments %v, want %v", tc.query, tc.body, kwargs, tc.wantArgs)
		}
	}
}

func TestChatSessionHandlerChatCompletionsRejectsInvalidIncludePrompt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, value := range []string{"", "invalid", "null"} {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/chat/completions?include_prompt="+value, strings.NewReader(`{"question":"hi"}`))
		ctx.Request.Header.Set("Content-Type", "application/json")
		handler := NewChatSessionHandler(service.NewChatSessionService(), nil)
		handler.ChatCompletions(ctx)
		var body map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || body["code"] != float64(common.CodeBadRequest) || body["message"] != "include_prompt must be a boolean" {
			t.Fatalf("include_prompt=%s: expected a JSON bad request before streaming, got %s", value, recorder.Body)
		}
	}
}

func TestChatSessionHandlerChatCompletionsRejectsNonPositiveMaxTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, value := range []string{"true", `"false"`, "null", "0", "{}"} {
		t.Run("store_history_messages="+value, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/chat/completions", strings.NewReader(`{"store_history_messages":`+value+`,"messages":[{"role":"user","content":"hi"}]}`))
			ctx.Request.Header.Set("Content-Type", "application/json")
			ctx.Set("user", &entity.User{ID: "user-1"})
			handler := NewChatSessionHandler(service.NewChatSessionService(), nil)
			handler.ChatCompletions(ctx)
			var body map[string]interface{}
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response body: %v", err)
			}
			if body["code"] != float64(common.CodeBadRequest) || body["message"] != "`store_history_messages` only supports false." {
				t.Fatalf("unexpected response: %#v", body)
			}
		})
	}

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/chat/completions", strings.NewReader(`{
		"messages":[{"role":"user","content":"hi"}],
		"max_tokens":0
	}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("user", &entity.User{ID: "user-1"})

	handler := NewChatSessionHandler(service.NewChatSessionService(), nil)
	handler.ChatCompletions(ctx)

	var body map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response body: %v", err)
	}
	if got := body["code"]; got != float64(common.CodeBadRequest) {
		t.Fatalf("code=%v", got)
	}
	if got := body["message"]; got != "`max_tokens` must be greater than 0." {
		t.Fatalf("message=%v", got)
	}
}

func TestChatSessionHandlerChatCompletionsRejectsNonPositiveRepetitionPenalty(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, value := range []string{"0", "-1.2"} {
		t.Run(value, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/chat/completions", strings.NewReader(`{"repetition_penalty":`+value+`}`))
			ctx.Request.Header.Set("Content-Type", "application/json")
			(&ChatSessionHandler{}).ChatCompletions(ctx)

			var body map[string]any
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response body: %v", err)
			}
			if body["code"] != float64(common.CodeBadRequest) || body["message"] != "`repetition_penalty` must be greater than 0." {
				t.Fatalf("unexpected response: %#v", body)
			}
		})
	}
}

func TestChatSessionHandlerChatCompletionsRejectsNonStringUserContent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/chat/completions", strings.NewReader(`{"stream":false,"store_history_messages":false,"messages":[{"role":"user","content":{"type":"text","text":"probe"}}]}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("user", &entity.User{ID: "user-1"})
	ctx.Request = ctx.Request.WithContext(permission.WithIdentity(ctx.Request.Context(), "user-1", ""))

	handler := NewChatSessionHandler(service.NewChatSessionService(), nil)
	handler.ChatCompletions(ctx)

	var body map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response body: %v", err)
	}
	if got := body["code"]; got != float64(common.CodeArgumentError) {
		t.Fatalf("code=%v, want %d", got, common.CodeArgumentError)
	}
	if got, _ := body["message"].(string); got != "messages[].content must be a string or an array of content parts." {
		t.Fatalf("message=%q, want non-string content validation error", got)
	}
}
