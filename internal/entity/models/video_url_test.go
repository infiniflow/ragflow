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

package models

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/cloudwego/eino/schema"
)

func TestSupportsVideoURL(t *testing.T) {
	if !SupportsVideoURL(NewVllmModel(map[string]string{"default": "http://localhost"}, URLSuffix{})) {
		t.Fatal("vLLM must support video_url")
	}
	if !SupportsVideoURL(NewOpenAIAPICompatibleModel(map[string]string{"default": "http://localhost"}, URLSuffix{})) {
		t.Fatal("OpenAI-API-Compatible must support video_url")
	}
	if SupportsVideoURL(NewGoogleModel(map[string]string{"default": "http://localhost"}, URLSuffix{})) {
		t.Fatal("Gemini must not opt into video_url")
	}
	if SupportsVideoURL(nil) {
		t.Fatal("nil driver must not support video_url")
	}
}

func TestToInternalMessagesConvertsVideoParts(t *testing.T) {
	uri := "https://example.com/clip.mp4"
	b64 := "dmlkZW8="
	for _, tc := range []struct {
		name  string
		video *schema.MessageInputVideo
		want  string
	}{
		{
			name:  "direct URL",
			video: &schema.MessageInputVideo{MessagePartCommon: schema.MessagePartCommon{URL: &uri}},
			want:  uri,
		},
		{
			name: "base64 with MIME",
			video: &schema.MessageInputVideo{MessagePartCommon: schema.MessagePartCommon{
				Base64Data: &b64,
				MIMEType:   "video/webm",
			}},
			want: "data:video/webm;base64," + b64,
		},
		{
			name:  "base64 default MIME",
			video: &schema.MessageInputVideo{MessagePartCommon: schema.MessagePartCommon{Base64Data: &b64}},
			want:  "data:video/mp4;base64," + b64,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			internal := toInternalMessages([]*schema.Message{{
				Role: schema.User,
				UserInputMultiContent: []schema.MessageInputPart{{
					Type:  schema.ChatMessagePartTypeVideoURL,
					Video: tc.video,
				}},
			}})
			if len(internal) != 1 {
				t.Fatalf("len(internal) = %d, want 1", len(internal))
			}
			blocks, ok := internal[0].Content.([]interface{})
			if !ok || len(blocks) != 1 {
				t.Fatalf("Content = %#v, want one content block", internal[0].Content)
			}
			block, ok := blocks[0].(map[string]interface{})
			if !ok || block["type"] != "video_url" {
				t.Fatalf("block = %#v, want video_url", blocks[0])
			}
			videoURL, ok := block["video_url"].(map[string]interface{})
			if !ok || videoURL["url"] != tc.want {
				t.Fatalf("video_url = %#v, want url %q", block["video_url"], tc.want)
			}
		})
	}
}

func TestOpenAIAPICompatibleSendsVideoURLBlockUnchanged(t *testing.T) {
	withSSRFBypass(t)
	uri := "data:video/mp4;base64,dmlkZW8="
	bodies := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" {
			t.Errorf("request = %s %s, want POST /chat/completions", r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		bodies <- body
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()

	apiKey := "test-key"
	driver := NewOpenAIAPICompatibleModel(
		map[string]string{"default": srv.URL},
		URLSuffix{Chat: "chat/completions"},
	)
	messages := []Message{{
		Role: "user",
		Content: []interface{}{
			map[string]any{"type": "video_url", "video_url": map[string]any{"url": uri}},
			map[string]any{"type": "text", "text": "describe the video"},
		},
	}}
	resp, err := driver.ChatWithMessages(t.Context(), "video-model", messages, &APIConfig{ApiKey: &apiKey}, &ChatConfig{}, nil)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if resp.Answer == nil || *resp.Answer != "ok" {
		t.Fatalf("Answer = %v, want ok", resp.Answer)
	}

	body := <-bodies
	rawMessages, ok := body["messages"].([]interface{})
	if !ok || len(rawMessages) != 1 {
		t.Fatalf("messages = %#v, want one message", body["messages"])
	}
	message, ok := rawMessages[0].(map[string]interface{})
	if !ok || message["role"] != "user" {
		t.Fatalf("message = %#v, want user message", rawMessages[0])
	}
	wantContent := []interface{}{
		map[string]interface{}{"type": "video_url", "video_url": map[string]interface{}{"url": uri}},
		map[string]interface{}{"type": "text", "text": "describe the video"},
	}
	if !reflect.DeepEqual(message["content"], wantContent) {
		t.Fatalf("content = %#v, want %#v", message["content"], wantContent)
	}
}
