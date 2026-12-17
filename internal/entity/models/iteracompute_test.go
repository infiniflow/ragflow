package models

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"ragflow/internal/common"
	"testing"
)

func newIteraComputeForTest(baseURL string) *IteraComputeModel {
	return NewIteraComputeModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestIteraComputeName(t *testing.T) {
	if got := newIteraComputeForTest("http://unused").Name(); got != "iteracompute" {
		t.Errorf("Name()=%q", got)
	}
}

func TestIteraComputeFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("iteracompute", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*IteraComputeModel); !ok {
		t.Fatalf("driver type=%T, want *IteraComputeModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*IteraComputeModel); !ok {
		t.Fatal("NewInstance did not return *IteraComputeModel")
	}
}

func TestIteraComputeProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "iteracompute.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("IteraCompute")
	if provider == nil {
		t.Fatal("IteraCompute provider not found")
	}
	if _, ok := provider.ModelDriver.(*IteraComputeModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.IteraComputeModel", provider.ModelDriver)
	}
}

func TestIteraComputeChatSendsAPIKey(t *testing.T) {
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
		if body.Model != "deepseek/deepseek-v4.1-flash" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-iteracompute",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newIteraComputeForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"deepseek/deepseek-v4.1-flash",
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

func TestIteraComputeListModelsAndCheckConnection(t *testing.T) {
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
				{"id": "Auto"},
				{"id": "deepseek/deepseek-v4.1-flash"},
			},
		})
	}))
	defer srv.Close()

	model := newIteraComputeForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "Auto,deepseek/deepseek-v4.1-flash" {
		t.Errorf("models=%v", list)
	}
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

func TestIteraComputeListModelsParsesDeclaredCapabilitiesAndExcludesMediaOnly(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{
					"id":                "z-ai/glm-5.3-flash",
					"context_window":    1048576,
					"max_output_tokens": 131072,
					"model_disclosure": map[string]any{
						"request_contract": map[string]any{
							"gateway_endpoints": []string{"/v1/chat/completions", "/v1/responses", "/v1/messages"},
						},
						"model_parameters": map[string]any{
							"features": map[string]any{"vision": true, "tools": true},
						},
					},
				},
				{
					"id": "kling/kling-3.0",
					"model_disclosure": map[string]any{
						"request_contract": map[string]any{
							"gateway_endpoints": []string{"/v1/videos", "/v1/videos/{video_id}"},
						},
					},
				},
				{
					"id": "minimax/speech-2.8-hd",
					"model_disclosure": map[string]any{
						"request_contract": map[string]any{
							"gateway_endpoints": []string{"/v1/audio/speech"},
						},
					},
				},
				{
					"id": "openai/gpt-image-2.6-flare",
					"model_disclosure": map[string]any{
						"request_contract": map[string]any{
							"gateway_endpoints": []string{"/v1/images/generations"},
						},
					},
				},
				{
					"id": "qwen/qwen3.8-omni-flash-realtime",
					"model_disclosure": map[string]any{
						"request_contract": map[string]any{
							"gateway_endpoints": []string{"/v1/realtime"},
						},
					},
				},
				{
					"id":                "moonshotai/kimi-k3",
					"context_window":    1048576,
					"max_output_tokens": 1048576,
					"model_disclosure": map[string]any{
						"model_parameters": map[string]any{
							"features": map[string]any{"vision": true, "tools": false},
						},
					},
				},
			},
		})
	}))
	defer srv.Close()

	list, err := newIteraComputeForTest(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d models (%v), want 2 chat models", len(list), list)
	}
	if list[0].Name != "z-ai/glm-5.3-flash" || list[0].ModelTypesInferred {
		t.Fatalf("unexpected first model: %+v", list[0])
	}
	if len(list[0].ModelTypes) != 2 || list[0].ModelTypes[0] != modelTypeChat || list[0].ModelTypes[1] != modelTypeVision {
		t.Fatalf("z-ai/glm-5.3-flash ModelTypes=%v, want [chat vision]", list[0].ModelTypes)
	}
	if list[0].MaxOutput == nil || *list[0].MaxOutput != 131072 {
		t.Fatalf("z-ai/glm-5.3-flash MaxOutput=%v, want 131072", list[0].MaxOutput)
	}
	if list[0].Tools == nil || !*list[0].Tools {
		t.Fatalf("z-ai/glm-5.3-flash Tools=%v, want true", list[0].Tools)
	}
	if list[1].Name != "moonshotai/kimi-k3" || len(list[1].ModelTypes) != 2 || list[1].ModelTypes[1] != modelTypeVision {
		t.Fatalf("unexpected second model: %+v", list[1])
	}
	if list[1].Tools == nil || *list[1].Tools {
		t.Fatalf("moonshotai/kimi-k3 Tools=%v, want false", list[1].Tools)
	}
}
