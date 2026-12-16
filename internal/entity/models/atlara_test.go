package models

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"ragflow/internal/common"
	"strings"
	"testing"
)

func newAtlaraForTest(baseURL string) *AtlaraModel {
	return NewAtlaraModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestAtlaraName(t *testing.T) {
	if got := newAtlaraForTest("http://unused").Name(); got != "atlara" {
		t.Errorf("Name()=%q", got)
	}
}

func TestAtlaraFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("atlara", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*AtlaraModel); !ok {
		t.Fatalf("driver type=%T, want *AtlaraModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*AtlaraModel); !ok {
		t.Fatal("NewInstance did not return *AtlaraModel")
	}
}

func TestAtlaraProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "atlara.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("Atlara")
	if provider == nil {
		t.Fatal("Atlara provider not found")
	}
	if _, ok := provider.ModelDriver.(*AtlaraModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.AtlaraModel", provider.ModelDriver)
	}
}

func TestAtlaraChatSendsAPIKey(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
			t.Errorf("Authorization=%q", got)
		}
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body.Model != "DeepSeek-V4.1-Flash" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-atlara",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newAtlaraForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"DeepSeek-V4.1-Flash",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &testAPIKey},
		nil,
		usage,
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if *resp.Answer != "pong" {
		t.Errorf("Answer=%q", *resp.Answer)
	}
	assertModelUsage(t, usage, 3, 5, 8)
}

// atlaraListServer serves /models with the given entries.
func atlaraListServer(t *testing.T, entries []map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method=%s", r.Method)
		}
		if r.URL.Path != "/models" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
			t.Errorf("Authorization=%q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": entries})
	}))
}

func atlaraTypesByName(list []ListModelResponse) map[string]string {
	types := make(map[string]string, len(list))
	for _, model := range list {
		types[model.Name] = strings.Join(model.ModelTypes, ",")
	}
	return types
}

func atlaraChatEntry(id string, contextLength int, inputs ...string) map[string]any {
	return map[string]any{
		"id": id, "object": "model", "owned_by": "atlara", "type": "model", "model_type": "chat",
		"capabilities":   []string{"chat", "tool_use"},
		"context_length": contextLength, "context_window": contextLength,
		"architecture": map[string]any{"input_modalities": inputs, "output_modalities": []string{"text"}},
	}
}

func TestAtlaraListModelsKeepsTypedChatModels(t *testing.T) {
	withSSRFBypass(t)
	srv := atlaraListServer(t, []map[string]any{
		atlaraChatEntry("claude-haiku-5.5", 1000000, "text", "image"),
		atlaraChatEntry("GLM-5.3", 1000000, "text"),
		atlaraChatEntry("gemini-3.1-pro-preview", 1048576, "text", "image"),
		{"id": "google/gemini-3.1-flash-image", "object": "model", "type": "model", "model_type": "image", "capabilities": []string{"image_generation"},
			"architecture": map[string]any{"input_modalities": []string{"text", "image"}, "output_modalities": []string{"image"}}},
		{"id": "whisper-1", "object": "model", "type": "model", "model_type": "transcription", "capabilities": []string{"transcription"}},
		{"id": "openai/text-embedding-3-small", "object": "model", "type": "model", "model_type": "embedding", "capabilities": []string{"embedding"}},
		{"id": "untyped-chat-vl", "object": "model", "type": "model"},
	})
	defer srv.Close()

	model := newAtlaraForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if got := joinModelNames(list, ","); got != "claude-haiku-5.5,GLM-5.3,gemini-3.1-pro-preview" {
		t.Errorf("models=%s", got)
	}
	types := atlaraTypesByName(list)
	want := map[string]string{
		"claude-haiku-5.5":       "chat,vlm",
		"GLM-5.3":                "chat",
		"gemini-3.1-pro-preview": "chat,vlm",
	}
	for name, wantTypes := range want {
		if types[name] != wantTypes {
			t.Errorf("%s types=%q, want %q", name, types[name], wantTypes)
		}
	}
	wantContext := map[string]int{"claude-haiku-5.5": 1000000, "GLM-5.3": 1000000, "gemini-3.1-pro-preview": 1048576}
	for _, m := range list {
		if m.ModelTypesInferred {
			t.Errorf("%s: ModelTypesInferred=true", m.Name)
		}
		if m.ContextLength == nil || *m.ContextLength != wantContext[m.Name] {
			t.Errorf("%s: ContextLength=%v", m.Name, m.ContextLength)
		}
	}

	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}
