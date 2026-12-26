package models

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"ragflow/internal/common"
	"testing"
)

func newHopscotchForTest(baseURL string) *HopscotchModel {
	return NewHopscotchModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestHopscotchName(t *testing.T) {
	if got := newHopscotchForTest("http://unused").Name(); got != "hopscotch" {
		t.Errorf("Name()=%q", got)
	}
}

func TestHopscotchFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("hopscotch", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*HopscotchModel); !ok {
		t.Fatalf("driver type=%T, want *HopscotchModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*HopscotchModel); !ok {
		t.Fatal("NewInstance did not return *HopscotchModel")
	}
}

func TestHopscotchProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "hopscotch.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("Hopscotch")
	if provider == nil {
		t.Fatal("Hopscotch provider not found")
	}
	if _, ok := provider.ModelDriver.(*HopscotchModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.HopscotchModel", provider.ModelDriver)
	}
}

func TestHopscotchChatSendsAPIKey(t *testing.T) {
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
		if body.Model != "z-ai/glm-5.3" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-hopscotch",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newHopscotchForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"z-ai/glm-5.3",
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

func TestHopscotchListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
			t.Errorf("Authorization=%q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "z-ai/glm-5.3"},
				{"id": "openai/text-embedding-4"},
				{"id": "openai/gpt-tts-2"},
			},
		})
		requests++
	}))
	defer srv.Close()

	model := newHopscotchForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "z-ai/glm-5.3,z-ai/glm-5.3-flash" {
		t.Errorf("models=%v", list)
	}
	for _, entry := range list {
		if len(entry.ModelTypes) == 0 || entry.ModelTypes[0] != "chat" {
			t.Errorf("%s model_types=%v", entry.Name, entry.ModelTypes)
		}
	}
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
	if requests != 1 {
		t.Errorf("requests=%d, want CheckConnection alone to call /models", requests)
	}
}
