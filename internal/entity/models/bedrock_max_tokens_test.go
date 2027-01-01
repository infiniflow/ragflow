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
	"net/http"
	"testing"
)

func TestBedrockChatForwardsExplicitOutputLimit(t *testing.T) {
	withSSRFBypass(t)
	const model = "amazon.nova-lite-v1:0"
	frames := encodeBedrockEventFrames(t, []struct {
		eventType   string
		messageType string
		payload     []byte
	}{
		{eventType: "contentBlockDelta", payload: []byte(`{"delta":{"text":"pong"},"contentBlockIndex":0}`)},
		{eventType: "messageStop", payload: []byte(`{"stopReason":"end_turn"}`)},
	})
	limit, zero, negative := 512, 0, -1
	for _, path := range []string{"converse", "converse-stream"} {
		t.Run(path, func(t *testing.T) {
			for _, tc := range []struct {
				name string
				cfg  *ChatConfig
				want int
			}{
				{name: "configured", cfg: &ChatConfig{MaxTokens: &limit}, want: limit},
				{name: "unset", cfg: &ChatConfig{}},
				{name: "zero", cfg: &ChatConfig{MaxTokens: &zero}},
				{name: "negative", cfg: &ChatConfig{MaxTokens: &negative}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					srv := newBedrockServer(t, http.MethodPost, "/model/"+model+"/"+path,
						func(w http.ResponseWriter, r *http.Request) {
							var wire struct {
								InferenceConfig map[string]json.RawMessage `json:"inferenceConfig"`
							}
							if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
								t.Errorf("decode Converse request: %v", err)
								w.WriteHeader(http.StatusBadRequest)
								return
							}
							got, exists := wire.InferenceConfig["maxTokens"]
							if tc.want > 0 {
								if !exists {
									t.Errorf("wire inferenceConfig.maxTokens is absent, want %d", tc.want)
								} else {
									var limit int
									if err := json.Unmarshal(got, &limit); err != nil || limit != tc.want {
										t.Errorf("wire inferenceConfig.maxTokens = %s, want integer %d", string(got), tc.want)
									}
								}
							} else if exists {
								t.Errorf("wire inferenceConfig.maxTokens = %s, want field omitted", string(got))
							}
							if path == "converse-stream" {
								w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
								_, _ = w.Write(frames)
								return
							}
							w.Header().Set("Content-Type", "application/json")
							_, _ = w.Write([]byte(`{"output":{"message":{"role":"assistant","content":[{"text":"pong"}]}},"stopReason":"end_turn"}`))
						})
					defer srv.Close()

					driver := newBedrockForTest(srv.URL)
					key := validBedrockKey()
					api := &APIConfig{ApiKey: &key}
					messages := []Message{{Role: "user", Content: "ping"}}
					if path == "converse-stream" {
						err := driver.ChatStreamlyWithSender(t.Context(), model, messages, api, tc.cfg, nil, func(_, _ *string) error { return nil })
						if err != nil {
							t.Fatalf("ConverseStream failed: %v", err)
						}
					} else if _, err := driver.ChatWithMessages(t.Context(), model, messages, api, tc.cfg, nil); err != nil {
						t.Fatalf("Converse failed: %v", err)
					}
				})
			}
		})
	}
}
