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

// atlaraListServer serves /models with the given ids and /model-catalogue
// with the given entries, or a 503 when catalogue is nil.
func atlaraListServer(t *testing.T, ids []string, catalogue []map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method=%s", r.Method)
		}
		switch r.URL.Path {
		case "/models":
			if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
				t.Errorf("Authorization=%q", got)
			}
			data := make([]map[string]any, 0, len(ids))
			for _, id := range ids {
				data = append(data, map[string]any{"id": id})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		case "/model-catalogue":
			if got := r.Header.Get("Authorization"); got != "" {
				t.Errorf("catalogue request sent Authorization=%q", got)
			}
			if catalogue == nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": catalogue})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
}

func atlaraTypesByName(list []ListModelResponse) map[string]string {
	types := make(map[string]string, len(list))
	for _, model := range list {
		types[model.Name] = strings.Join(model.ModelTypes, ",")
	}
	return types
}

func TestAtlaraListModelsUsesCatalogueCapabilities(t *testing.T) {
	withSSRFBypass(t)
	srv := atlaraListServer(t,
		[]string{
			"claude-haiku-5.5",
			"GLM-5.3",
			"google/gemini-3.1-flash-image",
			"gemini-3.1-pro-preview",
			"Claude-Opus-5",
			"whisper-1",
			"openai/text-embedding-3-small",
			"not-in-catalogue-vl",
		},
		[]map[string]any{
			{"model_id": "claude-haiku-5.5", "type": "prop", "capabilities": []string{"chat", "vision", "tool_use"}, "context_window": 1000000},
			{"model_id": "GLM-5.3", "type": "open", "capabilities": []string{"chat", "tool_use", "reasoning"}, "context_window": 1000000},
			{"model_id": "google/gemini-3.1-flash-image", "type": "image", "capabilities": []string{"image_generation"}, "context_window": nil},
			{"model_id": "gemini-3.1-pro-preview", "type": "prop", "capabilities": []string{"chat", "vision", "reasoning"}, "context_window": 1000000},
			{"model_id": "Claude-Opus-5", "type": "prop", "capabilities": []string{"chat", "vision"}, "context_window": 1000000, "deprecated": true},
			{"model_id": "whisper-1", "type": "audio", "capabilities": []string{"transcription"}},
			{"model_id": "openai/text-embedding-3-small", "type": "prop", "capabilities": []string{"embedding"}},
		},
	)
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
	for _, m := range list {
		if m.ModelTypesInferred {
			t.Errorf("%s: ModelTypesInferred=true", m.Name)
		}
		if m.ContextLength == nil || *m.ContextLength != 1000000 {
			t.Errorf("%s: ContextLength=%v", m.Name, m.ContextLength)
		}
	}

	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

func TestAtlaraListModelsWithoutCatalogueKeepsOnlyBundledModels(t *testing.T) {
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, "atlara.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	srv := atlaraListServer(t, []string{"GLM-5.3", "DeepSeek-V4.1-Flash", "google/gemini-3.1-flash-image"}, nil)
	defer srv.Close()

	list, err := newAtlaraForTest(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	types := atlaraTypesByName(list)
	if len(types) != 2 || types["GLM-5.3"] != "chat" || types["DeepSeek-V4.1-Flash"] != "chat,vlm" {
		t.Errorf("types=%v", types)
	}
}
