package models

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"ragflow/internal/common"
	"strings"
	"testing"
)

func newImpactRelayForTest(baseURL string) *ImpactRelayModel {
	return NewImpactRelayModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestImpactRelayName(t *testing.T) {
	if got := newImpactRelayForTest("http://unused").Name(); got != "impact_relay" {
		t.Errorf("Name()=%q", got)
	}
}

func TestImpactRelayFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("Impact Relay", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*ImpactRelayModel); !ok {
		t.Fatalf("driver type=%T, want *ImpactRelayModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*ImpactRelayModel); !ok {
		t.Fatal("NewInstance did not return *ImpactRelayModel")
	}
}

func TestImpactRelayProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "impact-relay.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("Impact Relay")
	if provider == nil {
		t.Fatal("Impact Relay provider not found")
	}
	if _, ok := provider.ModelDriver.(*ImpactRelayModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.ImpactRelayModel", provider.ModelDriver)
	}
}

func TestImpactRelayChatSendsAPIKey(t *testing.T) {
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
		if body.Model != "gpt-6.2-sol" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-impact-relay",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newImpactRelayForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"gpt-6.2-sol",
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

// The model list must be a GET without a body: the API answers 502 when
// GET /models carries one.
func TestImpactRelayListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
			t.Errorf("Authorization=%q", got)
		}
		if body, _ := io.ReadAll(r.Body); len(body) != 0 {
			t.Errorf("request body=%q, want none", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "gpt-6.2-sol"},
				{"id": "claude-sonnet-5-5"},
			},
		})
	}))
	defer srv.Close()

	model := newImpactRelayForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "gpt-6.2-sol,claude-sonnet-5-5" {
		t.Errorf("models=%v", list)
	}
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

// Catalogued ids report the types and max output of impact-relay.json, a
// context length in the response wins, and ids the chat endpoint cannot
// serve are not listed.
func TestImpactRelayListModelsUsesCatalog(t *testing.T) {
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, "impact-relay.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "gpt-6.2-sol", "context_length": 123456},
				{"id": "beam-1-free"},
				{"id": "preset/max"},
				{"id": "some-new-model"},
				{"id": "text-embedding-v2"},
			},
		})
	}))
	defer srv.Close()

	list, err := newImpactRelayForTest(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	want := map[string]string{
		"gpt-6.2-sol":    "chat,vision",
		"beam-1-free":    "chat",
		"preset/max":     "chat,vision",
		"some-new-model": "chat",
	}
	if len(list) != len(want) {
		t.Fatalf("models=%v", list)
	}
	for _, model := range list {
		if got := strings.Join(model.ModelTypes, ","); got != want[model.Name] {
			t.Errorf("%s types=%q, want %q", model.Name, got, want[model.Name])
		}
		switch model.Name {
		case "gpt-6.2-sol":
			if model.ContextLength == nil || *model.ContextLength != 123456 {
				t.Errorf("gpt-6.2-sol context_length=%v, want 123456", model.ContextLength)
			}
			if model.MaxOutput == nil || *model.MaxOutput != 128000 {
				t.Errorf("gpt-6.2-sol max_output=%v, want 128000", model.MaxOutput)
			}
		case "beam-1-free":
			if model.ContextLength == nil || *model.ContextLength != 1048576 {
				t.Errorf("beam-1-free context_length=%v, want 1048576", model.ContextLength)
			}
		}
	}
}
