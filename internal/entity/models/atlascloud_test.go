package models

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"ragflow/internal/common"
	"testing"
)

func newAtlasCloudForTest(baseURL string) *AtlasCloudModel {
	return NewAtlasCloudModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestAtlasCloudName(t *testing.T) {
	if got := newAtlasCloudForTest("http://unused").Name(); got != "atlascloud" {
		t.Errorf("Name()=%q", got)
	}
}

func TestAtlasCloudFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("Atlas Cloud", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*AtlasCloudModel); !ok {
		t.Fatalf("driver type=%T, want *AtlasCloudModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*AtlasCloudModel); !ok {
		t.Fatal("NewInstance did not return *AtlasCloudModel")
	}
}

func TestAtlasCloudProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "atlascloud.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("Atlas Cloud")
	if provider == nil {
		t.Fatal("Atlas Cloud provider not found")
	}
	if _, ok := provider.ModelDriver.(*AtlasCloudModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.AtlasCloudModel", provider.ModelDriver)
	}
}

func TestAtlasCloudChatSendsAPIKey(t *testing.T) {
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
		if body.Model != "deepseek-ai/deepseek-v4-flash" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-atlascloud",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newAtlasCloudForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"deepseek-ai/deepseek-v4-flash",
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

func TestAtlasCloudListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
			t.Errorf("Authorization=%q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "deepseek-ai/deepseek-v4-flash"},
				{"id": "moonshotai/kimi-k3"},
			},
		})
	}))
	defer srv.Close()

	model := newAtlasCloudForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "deepseek-ai/deepseek-v4-flash,moonshotai/kimi-k3" {
		t.Errorf("models=%v", list)
	}
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}
