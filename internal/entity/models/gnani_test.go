package models

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func gnaniCatalogDriver(t *testing.T) ModelDriver {
	t.Helper()
	previous := GetProviderManager()
	t.Cleanup(func() { setProviderManager(previous) })
	dir, restore := setupProviderTestDir(t, "gnani.json")
	t.Cleanup(restore)
	if err := InitProviderManager(dir); err != nil {
		t.Fatal(err)
	}
	p := GetProviderManager().FindProvider("Gnani AI")
	if p == nil || p.ModelDriver == nil {
		t.Fatal("missing Gnani driver")
	}
	return p.ModelDriver
}

func TestGnaniEvon(t *testing.T) {
	withSSRFBypass(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("X-API-Key-ID") != testAPIKey {
			t.Error("incorrect endpoint or authentication")
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["model"] != "evon-v3.5" || body["enable_thinking"] != false || body["do_sample"] != nil {
			t.Errorf("unexpected payload: %v", body)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}],"usage":{"total_tokens":5,"prompt_tokens":4,"completion_tokens":1}}`))
	}))
	defer server.Close()
	driver := gnaniCatalogDriver(t).NewInstance(map[string]string{"default": server.URL})
	off := false
	res, err := driver.ChatWithMessages(t.Context(), "evon-v3.5", []Message{{Role: "user", Content: "hello"}}, &APIConfig{ApiKey: &testAPIKey}, &ChatConfig{Thinking: &off, DoSample: &off}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Answer == nil || *res.Answer != "ok" {
		t.Fatalf("response: %+v", res)
	}
}

func TestGnaniEvonStreamToolCall(t *testing.T) {
	withSSRFBypass(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["stream"] != true || body["tools"] == nil || body["tool_choice"] != "auto" {
			t.Errorf("wrong tool request: %v", body)
		}
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"id1","type":"function","function":{"name":"lookup","arguments":"{}"}}]},"finish_reason":"stop"}]}

data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}

data: [DONE]

`))
	}))
	defer server.Close()
	m := gnaniCatalogDriver(t).NewInstance(map[string]string{"default": server.URL})
	cfg := &ChatConfig{Tools: []map[string]any{{"type": "function", "function": map[string]any{"name": "lookup"}}}}
	if err := m.ChatStreamlyWithSender(t.Context(), "evon-v3.5", []Message{{Role: "user", Content: "Look this up."}}, &APIConfig{ApiKey: &testAPIKey}, cfg, nil, func(*string, *string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if cfg.ToolCallsResult == nil || len(*cfg.ToolCallsResult) != 1 || cfg.UsageResult == nil || cfg.UsageResult.TotalTokens != 5 {
		t.Fatal("missing tool call or usage")
	}
}

func TestGnaniEvonReasoningAfterLastToolRound(t *testing.T) {
	withSSRFBypass(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Tools []any }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if len(body.Tools) > 0 {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"id":"id1","type":"function","function":{"name":"lookup","arguments":"{}"}}]}}],"usage":{"prompt_tokens":2,"completion_tokens":1,"total_tokens":3}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"length","message":{"reasoning":"partial"}}],"usage":{"prompt_tokens":4,"completion_tokens":1,"total_tokens":5}}`))
	}))
	defer server.Close()
	name := "evon-v3.5"
	driver := gnaniCatalogDriver(t).NewInstance(map[string]string{"default": server.URL})
	model := NewChatModel(driver, &name, &APIConfig{ApiKey: &testAPIKey})
	model.ToolConfig = &ToolConfig{Tools: `[{"type":"function","function":{"name":"lookup"}}]`, ToolCallSession: &stubSession{}, MaxRounds: 1, MaxRetries: 1}
	answer, tokens, err := model.ChatWithTools(t.Context(), "", []Message{{Role: "user", Content: "Look it up."}}, &ChatConfig{})
	if err != nil || answer != "<think>partial</think>" || tokens != 11 {
		t.Fatalf("answer = %q, tokens = %d, err = %v", answer, tokens, err)
	}
}
