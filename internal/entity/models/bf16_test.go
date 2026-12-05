package models

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"ragflow/internal/common"
	"slices"
	"testing"
)

func newBF16ForTest(baseURL string) *BF16Model {
	return NewBF16Model(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestBF16Name(t *testing.T) {
	if got := newBF16ForTest("http://unused").Name(); got != "bf16" {
		t.Errorf("Name()=%q", got)
	}
}

func TestBF16Factory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("bf16", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*BF16Model); !ok {
		t.Fatalf("driver type=%T, want *BF16Model", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*BF16Model); !ok {
		t.Fatal("NewInstance did not return *BF16Model")
	}
}

func TestBF16ProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "bf16.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("BF16")
	if provider == nil {
		t.Fatal("BF16 provider not found")
	}
	if _, ok := provider.ModelDriver.(*BF16Model); !ok {
		t.Fatalf("ModelDriver=%T, want *models.BF16Model", provider.ModelDriver)
	}
}

func TestBF16ChatSendsAPIKey(t *testing.T) {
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
		if body.Model != "deepseek/deepseek-v4.1-flash-uncensored" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-bf16",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newBF16ForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"deepseek/deepseek-v4.1-flash-uncensored",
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

func TestBF16ListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, "bf16.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
			t.Errorf("Authorization=%q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "deepseek/deepseek-v4.1-flash-uncensored"},
				{"id": "qwen/qwen4-35b-a3b-uncensored"},
				{"id": "zai-org/glm-5.3-uncensored"},
			},
		})
	}))
	defer srv.Close()

	model := newBF16ForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "deepseek/deepseek-v4.1-flash-uncensored,qwen/qwen4-35b-a3b-uncensored,zai-org/glm-5.3-uncensored" {
		t.Errorf("models=%v", list)
	}

	// Verify catalog metadata (context_length, max_output, vision) is preserved
	// instead of falling back to name-based inference.
	wantMeta := []struct {
		name      string
		ctxLen    int
		maxOutput int
		types     []string
	}{
		{"deepseek/deepseek-v4.1-flash-uncensored", 1048576, 130000, []string{"chat", "vlm"}},
		{"qwen/qwen4-35b-a3b-uncensored", 1048576, 131072, []string{"chat", "vlm"}},
		{"zai-org/glm-5.3-uncensored", 1048576, 131072, []string{"chat"}},
	}
	for i, want := range wantMeta {
		got := list[i]
		if got.ContextLength == nil || *got.ContextLength != want.ctxLen {
			t.Errorf("%s ContextLength=%v, want %d", want.name, got.ContextLength, want.ctxLen)
		}
		if got.MaxOutput == nil || *got.MaxOutput != want.maxOutput {
			t.Errorf("%s MaxOutput=%v, want %d", want.name, got.MaxOutput, want.maxOutput)
		}
		if got.ModelTypesInferred {
			t.Errorf("%s ModelTypesInferred=true, want false", want.name)
		}
		if !slices.Equal(got.ModelTypes, want.types) {
			t.Errorf("%s ModelTypes=%v, want %v", want.name, got.ModelTypes, want.types)
		}
	}

	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}
