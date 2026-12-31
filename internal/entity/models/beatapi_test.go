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
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"ragflow/internal/common"
)

var beatAPISpec = compatibleProviderSpec{
	name: "beatapi", configFile: "beatapi.json", chatModel: "deepseek-v4.1-flash",
	construct: registerDriver(NewBeatAPIModel),
}

func TestBeatAPIProvider(t *testing.T) {
	testCompatibleProvider(t, beatAPISpec)
}

func TestBeatAPIRejectsNonPublicEndpoints(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "")
	driver := beatAPISpec.driver("https://direct.beatapi.io/v1")
	if driver.(*BeatAPIModel).baseModel.httpClient != common.GetSSRFHTTPClient() {
		t.Fatal("BeatAPI must use the cloud provider HTTP client")
	}
	for _, host := range []string{"127.0.0.1", "10.0.0.1", "::1"} {
		t.Run(host, func(t *testing.T) {
			instance := driver.NewInstance(map[string]string{"default": "http://" + net.JoinHostPort(host, "8080")})
			_, err := instance.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
			var blocked *common.NonPublicAddressError
			if !errors.As(err, &blocked) || blocked.Address != host {
				t.Fatalf("ListModels error = %v, want non-public address rejection for %s", err, host)
			}
		})
	}
}

func TestBeatAPIClaudeUsesMessages(t *testing.T) {
	withSSRFBypass(t)
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		if body["model"] != "claude-sonnet-5-5" {
			t.Errorf("model=%v", body["model"])
		}
		if body["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			for _, event := range []string{
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"pong"}}`,
				`{"type":"message_stop"}`,
			} {
				_, _ = w.Write([]byte("data: " + event + "\n\n"))
			}
			return
		}
		_, _ = w.Write([]byte(`{"type":"message","content":[{"type":"text","text":"pong"}],"stop_reason":"end_turn"}`))
	})
	defer srv.Close()
	driver := beatAPISpec.driver("https://unused.invalid/v1").NewInstance(map[string]string{"default": srv.URL + "/v1"})
	key := "test-key"
	api := &APIConfig{ApiKey: &key}
	messages := []Message{{Role: "user", Content: "ping"}}
	resp, err := driver.ChatWithMessages(t.Context(), "claude-sonnet-5-5", messages, api, nil, &common.ModelUsage{})
	if err != nil || resp == nil || resp.Answer == nil || *resp.Answer != "pong" {
		t.Fatalf("Claude response=%v, err=%v", resp, err)
	}
	var answer string
	err = driver.ChatStreamlyWithSender(t.Context(), "claude-sonnet-5-5", messages, api, nil, &common.ModelUsage{}, func(text, _ *string) error {
		if text != nil && *text != "[DONE]" {
			answer += *text
		}
		return nil
	})
	if err != nil || answer != "pong" {
		t.Fatalf("Claude stream=%q, err=%v", answer, err)
	}
}

func TestBeatAPIDiscovery(t *testing.T) {
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, beatAPISpec.configFile)
	t.Cleanup(restore)
	if err := InitProviderManager(dir); err != nil {
		t.Fatal(err)
	}
	catalog := GetProviderManager().FindProvider(beatAPIProviderName)
	if catalog == nil || len(catalog.Models) != 16 {
		t.Fatal("expected 16 bundled BeatAPI models")
	}
	for _, entry := range catalog.Models {
		if entry.Tools == nil || !entry.Tools.Support || entry.ContextLength == nil || entry.MaxOutput == nil {
			t.Errorf("missing bundled metadata for %s", entry.Name)
		}
	}
	// Reuse one driver to ensure listings follow the current credential.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer first":
			_, _ = io.WriteString(w, `{"data":[
    {"id":"claude-opus-5-6"},
    {"id":"gemini-3.8-flash-tts"},
    {"id":"video","output_modalities":["video"]}
   ]}`)
		case "Bearer second":
			_, _ = io.WriteString(w, `{"data":[
    {"id":"gpt-6.3-astra","context_window":4096,"max_tokens":512,"supports_tools":false,"supports_vision":false,"capabilities":["Tools","Vision"]},
    {"id":"new","capabilities":["工具","Vision"]},
    {"id":"other","supports_tools":true,"input_modalities":["text"]}
   ]}`)
		default:
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		}
	}))
	t.Cleanup(server.Close)
	driver := beatAPISpec.driver(server.URL)
	list := func(key string) []ListModelResponse {
		rows, err := driver.ListModels(t.Context(), &APIConfig{ApiKey: &key})
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	checkBeatAPIBundled(t, list("first"))
	checkBeatAPILive(t, list("second"))
}

func checkBeatAPIBundled(t *testing.T, rows []ListModelResponse) {
	t.Helper()
	if joinModelNames(rows, ",") != "claude-opus-5-6" {
		t.Fatalf("unexpected text inventory: %+v", rows)
	}
	m := rows[0]
	if m.ModelTypesInferred || !slices.Equal(m.ModelTypes, []string{modelTypeChat, modelTypeVision}) || m.FeaturesDeclared {
		t.Errorf("catalog vision or missing tool declaration lost: %+v", m)
	}
	if m.ContextLength == nil || *m.ContextLength != 1000000 || m.MaxOutput == nil || *m.MaxOutput != 128000 {
		t.Errorf("unexpected catalog limits: %+v", m)
	}
}

func checkBeatAPILive(t *testing.T, rows []ListModelResponse) {
	t.Helper()
	if joinModelNames(rows, ",") != "gpt-6.3-astra,new,other" {
		t.Fatalf("wrong inventory after key change: %+v", rows)
	}
	m := rows[0]
	if m.ContextLength == nil || *m.ContextLength != 4096 || m.MaxOutput == nil || *m.MaxOutput != 512 {
		t.Errorf("live limits lost: %+v", m)
	}
	for i, row := range rows {
		if !row.FeaturesDeclared || slices.Contains(row.Features, FeatureTools) != (i != 0) {
			t.Errorf("unexpected tool support: %+v", row)
		}
		if row.ModelTypesInferred || slices.Contains(row.ModelTypes, modelTypeVision) != (i == 1) {
			t.Errorf("unexpected vision support: %+v", row)
		}
	}
}

func TestBeatAPIConnectionErrors(t *testing.T) {
	withSSRFBypass(t)
	for _, tc := range []struct {
		name   string
		status int
		body   string
		key    string
	}{
		{"missing key", 200, `{"data":[]}`, ""},
		{"unauthorized", 401, "denied", "invalid"},
		{"missing data", 200, `{"object":"list"}`, testAPIKey},
		{"invalid JSON", 200, "{", testAPIKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(server.Close)
			if err := beatAPISpec.driver(server.URL).CheckConnection(t.Context(), &APIConfig{ApiKey: &tc.key}); err == nil {
				t.Errorf("%s passed the connection check", tc.name)
			}
		})
	}
}
