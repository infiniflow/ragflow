//go:build manual

package models

import (
	"os"
	"strings"
	"testing"
	"time"
)

func gnaniLive(t *testing.T) (ModelDriver, *APIConfig) {
	t.Helper()
	key := os.Getenv("GNANI_API_KEY")
	if key == "" {
		t.Skip("set GNANI_API_KEY")
	}
	return gnaniCatalogDriver(t), &APIConfig{ApiKey: &key}
}

func TestGnaniLiveEvon(t *testing.T) {
	m, c := gnaniLive(t)
	off := false
	cfg := &ChatConfig{Thinking: &off}
	msg := []Message{{Role: "user", Content: "Reply with the single word hello."}}
	resp, err := m.ChatWithMessages(t.Context(), "evon-v3.5", msg, c, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Answer == nil || strings.TrimSpace(*resp.Answer) == "" || resp.Usage == nil || resp.Usage.TotalTokens == 0 {
		t.Fatalf("empty answer or missing usage")
	}
	// Leave a second between live calls on rate-limited accounts.
	time.Sleep(time.Second)
	cfg.UsageResult = nil
	var answer strings.Builder
	err = m.ChatStreamlyWithSender(t.Context(), "evon-v3.5", msg, c, cfg, nil, func(s, _ *string) error {
		if s != nil && *s != "[DONE]" {
			answer.WriteString(*s)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if answer.Len() == 0 || cfg.UsageResult == nil || cfg.UsageResult.TotalTokens == 0 {
		t.Fatal("missing streamed answer or usage")
	}
	time.Sleep(time.Second)
	cfg.Tools = []map[string]any{{"type": "function", "function": map[string]any{"name": "get_weather", "description": "Get the weather for a city", "parameters": map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}, "required": []string{"city"}}}}}
	cfg.ToolChoiceValue = map[string]any{"type": "function", "function": map[string]string{"name": "get_weather"}}
	resp, err = m.ChatWithMessages(t.Context(), "evon-v3.5", []Message{{Role: "user", Content: "Use get_weather for Delhi."}}, c, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.ToolCalls) == 0 {
		t.Fatal("missing tool call")
	}
}
