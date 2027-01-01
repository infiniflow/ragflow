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

//go:build e2e

package handler

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/service"
	"ragflow/internal/tokenizer"
)

// Exercise the external consumers of chat completions with a live provider.
// Authentication and history use the same isolated database as the channel tests.
func TestNativeChatHTTP(t *testing.T) {
	base, model, key := os.Getenv("OPENAI_BASE_URL"), os.Getenv("OPENAI_MODEL"), os.Getenv("OPENAI_API_KEY")
	if base == "" || model == "" || key == "" {
		t.Skip("requires a chat completions model")
	}
	engine, _ := setupChannelCompletionAPI(t)
	if err := tokenizer.InitCL100KEncoder(); err != nil {
		t.Fatal(err)
	}
	if err := models.InitProviderManager(filepath.Join("..", "..", "conf", "models")); err != nil {
		t.Fatal(err)
	}
	extra, err := json.Marshal(map[string]string{"base_url": base})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&entity.TenantModelProvider{ID: "provider", UserID: "user-1", TenantID: "user-1", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "instance", ProviderID: "provider", InstanceName: "default", APIKey: common.EncryptedString(key), Status: "active", Extra: string(extra)},
		&entity.TenantModel{ID: "model", ProviderID: "provider", InstanceID: "instance", ModelName: model, ModelType: int(entity.ModelTypeChat), Status: "active"},
		&entity.Chat{ID: "chat", UserID: "user-1", TenantID: "user-1", Name: new("Orchid"), Status: new("1"), LLMID: "model", LLMSetting: entity.JSONMap{}, PromptConfig: entity.JSONMap{"prologue": "Welcome"}, KBIDs: entity.JSONSlice{}},
		&entity.ChatSession{ID: "session", DialogID: "chat", UserID: new("user-1"), Source: entity.ChatSessionSourceNormal},
		&entity.APIToken{TenantID: "user-1", UserID: new("user-1"), Token: "bot-key", Beta: new("share-key"), DialogID: new("chat")},
	} {
		if err := dao.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := dao.DB.Model(&entity.ChatChannel{}).Where("id = ?", "channel").Updates(map[string]any{"agent_id": nil, "chat_id": "chat"}).Error; err != nil {
		t.Fatal(err)
	}
	engine.POST("/api/v1/openai/:chat_id/chat/completions", NewOpenAIChatHandler(service.NewOpenAIChatService()).OpenAIChatCompletions)
	engine.GET("/api/v1/chats/:chat_id", NewChatHandler(service.NewChatService(), nil).GetChat)
	engine.GET("/api/v1/chats/:chat_id/sessions/:session_id/turns", NewChatSessionHandler(service.NewChatSessionService(), nil).GetChatTurn)
	api := httptest.NewServer(engine)
	defer api.Close()
	bots := gin.New()
	bots.Use(NewAuthHandler().BetaAuthMiddleware())
	bots.POST("/api/v1/chatbots/:dialog_id/completions", NewBotHandler(service.NewBotService(nil)).ChatbotCompletion)
	share := httptest.NewServer(bots)
	defer share.Close()
	client := http.Client{Timeout: 2 * time.Minute}
	request := func(t *testing.T, url, key string, payload map[string]any) []byte {
		t.Helper()
		method := http.MethodPost
		var body bytes.Buffer
		if payload == nil {
			method = http.MethodGet
		} else if err := json.NewEncoder(&body).Encode(payload); err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, url, &body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%s status=%d err=%v", req.URL.Path, resp.StatusCode, err)
		}
		return raw
	}
	const question = "Reply with exactly ORCHID."
	const completion = "/api/v1/chat/completions"
	t.Run("multiple_models", func(t *testing.T) {
		var before, after int64
		if err := dao.DB.Model(&entity.ChatTurn{}).Count(&before).Error; err != nil {
			t.Fatal(err)
		}
		for _, word := range []string{"ORCHID", "TULIP"} {
			payload := map[string]any{
				"chat_id": "chat", "llm_id": "model", "store_history_messages": false,
				"messages": []any{map[string]any{"role": "user", "content": "Reply with exactly " + word + "."}},
			}
			raw := request(t, api.URL+completion, "first-key", payload)
			var answer string
			for _, line := range bytes.Split(raw, []byte("\n")) {
				data, ok := bytes.CutPrefix(line, []byte("data:"))
				if !ok {
					continue
				}
				var frame struct {
					Code int
					Data struct {
						Final  bool
						Answer string
						TurnID string `json:"turn_id"`
					}
				}
				if err := json.Unmarshal(data, &frame); err != nil {
					continue
				}
				if frame.Code != 0 || frame.Data.TurnID != "" {
					t.Fatal("unexpected comparison frame", frame.Code)
				}
				if frame.Data.Final {
					answer = frame.Data.Answer
				}
			}
			if !strings.Contains(answer, word) {
				t.Fatal("missing comparison answer")
			}
		}
		if err := dao.DB.Model(&entity.ChatTurn{}).Count(&after).Error; err != nil || before != after {
			t.Fatal("comparison persisted a conversation", err)
		}
	})
	t.Run("sdk", func(t *testing.T) {
		var detail struct {
			Data struct {
				Version string `json:"config_version"`
			}
		}
		if err := json.Unmarshal(request(t, api.URL+"/api/v1/chats/chat", "first-key", nil), &detail); err != nil || len(detail.Data.Version) != 64 {
			t.Fatal("missing chat version", err)
		}
		payload := map[string]any{
			"chat_id": "chat", "session_id": "session", "messages": []any{map[string]any{"role": "user", "content": question}},
			"stream": false, "reasoning": 5, "turn_view_version": 1, "config_version": detail.Data.Version, "client_message_id": "first",
		}
		var result struct {
			Data struct {
				Answer, Phase   string
				Saved, Released bool
				TurnID          string `json:"turn_id"`
			}
		}
		if err := json.Unmarshal(request(t, api.URL+completion, "first-key", payload), &result); err != nil || !strings.Contains(result.Data.Answer, "ORCHID") || !result.Data.Saved || !result.Data.Released || result.Data.Phase != "completed" || result.Data.TurnID == "" {
			t.Fatal("failed nonstreaming completion", result.Data.Phase, err)
		}
		t.Setenv("RAGFLOW_CHAT_DISABLED", "user-1:*")
		lookup := request(t, api.URL+"/api/v1/chats/chat/sessions/session/turns?client_message_id=first", "first-key", nil)
		if !bytes.Contains(lookup, []byte(result.Data.TurnID)) {
			t.Fatal("creation receipt unavailable after rollback")
		}
		payload["client_message_id"], payload["reasoning"] = "second", 0
		raw := request(t, api.URL+completion, "first-key", payload)
		if bytes.Contains(raw, []byte(`"turn_view"`)) || !bytes.Contains(raw, []byte("ORCHID")) {
			t.Fatal("plain chat unavailable after rollback")
		}
	})
	t.Run("openai", func(t *testing.T) {
		raw := request(t, api.URL+"/api/v1/openai/chat/chat/completions", "first-key", map[string]any{"model": "model", "messages": []any{map[string]any{"role": "user", "content": question}}, "stream": false})
		var result struct {
			Choices []struct{ Message struct{ Content string } }
		}
		if err := json.Unmarshal(raw, &result); err != nil || len(result.Choices) != 1 || !strings.Contains(result.Choices[0].Message.Content, "ORCHID") {
			t.Fatal("missing OpenAI answer", err)
		}
	})
	t.Run("channel", func(t *testing.T) {
		msg := service.ChatChannelIncomingMessage{AccountID: "channel", ChatID: "external", Text: question}
		answer, err := service.NewChatChannelRESTClient(api.URL).HandleIncomingMessage(t.Context(), msg, nil)
		if err != nil || !strings.Contains(answer, "ORCHID") {
			t.Fatal("missing channel answer", err)
		}
	})
	for name, key := range map[string]string{"share": "share-key", "embed": "first-key"} {
		t.Run(name, func(t *testing.T) {
			url := share.URL + "/api/v1/chatbots/chat/completions"
			var sessionID string
			for _, prompt := range []string{"", question} {
				raw := request(t, url, key, map[string]any{"session_id": sessionID, "question": prompt})
				var text strings.Builder
				for _, line := range strings.Split(string(raw), "\n") {
					if !strings.HasPrefix(line, "data:") {
						continue
					}
					var frame struct {
						Code int
						Data struct {
							Answer    string
							SessionID string `json:"session_id"`
						}
					}
					if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data:")), &frame); err != nil {
						continue
					}
					if frame.Code != int(common.CodeSuccess) || frame.Data.SessionID == "" || sessionID != "" && sessionID != frame.Data.SessionID {
						t.Fatal("unexpected chatbot frame")
					}
					sessionID = frame.Data.SessionID
					text.WriteString(frame.Data.Answer)
				}
				if sessionID == "" || prompt == "" && text.String() != "Welcome" || prompt != "" && !strings.Contains(text.String(), "ORCHID") {
					t.Fatal("missing chatbot greeting or answer")
				}
			}
		})
	}
}
