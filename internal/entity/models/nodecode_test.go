package models

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"ragflow/internal/common"
	"slices"
	"testing"
)

func newNodecodeForTest(baseURL string) *NodecodeModel {
	return NewNodecodeModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestNodecodeName(t *testing.T) {
	if got := newNodecodeForTest("http://unused").Name(); got != "nodecode" {
		t.Errorf("Name()=%q", got)
	}
}

func TestNodecodeFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("nodecode", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*NodecodeModel); !ok {
		t.Fatalf("driver type=%T, want *NodecodeModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*NodecodeModel); !ok {
		t.Fatal("NewInstance did not return *NodecodeModel")
	}
}

func TestNodecodeProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "nodecode.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("Nodecode")
	if provider == nil {
		t.Fatal("Nodecode provider not found")
	}
	if _, ok := provider.ModelDriver.(*NodecodeModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.NodecodeModel", provider.ModelDriver)
	}
}

func TestNodecodeChatSendsAPIKey(t *testing.T) {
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
		if body.Model != "nodecode-cyber-v1" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-nodecode",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newNodecodeForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"nodecode-cyber-v1",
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

func TestNodecodeListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, "nodecode.json")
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
				{"id": "nodecode-cyber-v1", "object": "model", "kind": "chat"},
				{"id": "nodecode/unknown-chat-model"},
			},
		})
	}))
	defer srv.Close()

	model := newNodecodeForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "nodecode-cyber-v1,nodecode/unknown-chat-model" {
		t.Errorf("models=%v", list)
	}

	// Verify catalog metadata (context_length, max_output, vision) is preserved
	// when the upstream listing only returns model IDs.
	wantMeta := []struct {
		name      string
		ctxLen    int
		maxOutput int
		types     []string
		inferred  bool
	}{
		{"nodecode-cyber-v1", 1048576, 131072, []string{modelTypeChat, modelTypeVision}, false},
		{"nodecode/unknown-chat-model", 0, 0, []string{modelTypeChat}, true},
	}
	for i, want := range wantMeta {
		got := list[i]
		if want.ctxLen > 0 {
			if got.ContextLength == nil || *got.ContextLength != want.ctxLen {
				t.Errorf("%s ContextLength=%v, want %d", want.name, got.ContextLength, want.ctxLen)
			}
		} else if got.ContextLength != nil {
			t.Errorf("%s ContextLength=%v, want nil", want.name, *got.ContextLength)
		}
		if want.maxOutput > 0 {
			if got.MaxOutput == nil || *got.MaxOutput != want.maxOutput {
				t.Errorf("%s MaxOutput=%v, want %d", want.name, got.MaxOutput, want.maxOutput)
			}
		} else if got.MaxOutput != nil {
			t.Errorf("%s MaxOutput=%v, want nil", want.name, *got.MaxOutput)
		}
		if got.ModelTypesInferred != want.inferred {
			t.Errorf("%s ModelTypesInferred=%v, want %v", want.name, got.ModelTypesInferred, want.inferred)
		}
		if !slices.Equal(got.ModelTypes, want.types) {
			t.Errorf("%s ModelTypes=%v, want %v", want.name, got.ModelTypes, want.types)
		}
	}

	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

func TestNodecodeListModelsReadsLiveMetadata(t *testing.T) {
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, "nodecode.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []map[string]any{
				{
					"id":                "nodecode-cyber-v1",
					"kind":              "chat",
					"context_length":    1048576,
					"max_output_tokens": 131072,
				},
				{
					"id":   "nodecode-image-v1",
					"kind": "image",
				},
				{
					"id":                "nodecode/future-vision-model",
					"context_window":    262144,
					"max_tokens":        32768,
					"input_modalities":  []string{"text", "image"},
					"output_modalities": []string{"text"},
				},
				{
					"id":               "nodecode/text-only-model",
					"context_length":   65536,
					"supports_vision":  false,
					"input_modalities": []string{"text"},
				},
			},
		})
	}))
	defer srv.Close()

	list, err := newNodecodeForTest(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}

	wantMeta := []struct {
		name      string
		ctxLen    int
		maxOutput int
		types     []string
	}{
		{"nodecode-cyber-v1", 1048576, 131072, []string{modelTypeChat, modelTypeVision}},
		{"nodecode/future-vision-model", 262144, 32768, []string{modelTypeChat, modelTypeVision}},
		{"nodecode/text-only-model", 65536, 0, []string{modelTypeChat}},
	}
	if len(list) != len(wantMeta) {
		t.Fatalf("len(list)=%d, want %d (%v)", len(list), len(wantMeta), list)
	}
	for i, want := range wantMeta {
		got := list[i]
		if got.Name != want.name {
			t.Errorf("[%d] Name=%q, want %q", i, got.Name, want.name)
		}
		if got.ContextLength == nil || *got.ContextLength != want.ctxLen {
			t.Errorf("%s ContextLength=%v, want %d", want.name, got.ContextLength, want.ctxLen)
		}
		if want.maxOutput > 0 {
			if got.MaxOutput == nil || *got.MaxOutput != want.maxOutput {
				t.Errorf("%s MaxOutput=%v, want %d", want.name, got.MaxOutput, want.maxOutput)
			}
		} else if got.MaxOutput != nil {
			t.Errorf("%s MaxOutput=%v, want nil", want.name, *got.MaxOutput)
		}
		if got.ModelTypesInferred {
			t.Errorf("%s ModelTypesInferred=true, want false", want.name)
		}
		if !slices.Equal(got.ModelTypes, want.types) {
			t.Errorf("%s ModelTypes=%v, want %v", want.name, got.ModelTypes, want.types)
		}
	}
}

func TestNodecodeListModelsRejectsMalformedOrErrorResponse(t *testing.T) {
	withSSRFBypass(t)

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer errSrv.Close()
	if err := newNodecodeForTest(errSrv.URL).CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected error for HTTP 401 response")
	}

	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list"}`))
	}))
	defer badSrv.Close()
	if _, err := newNodecodeForTest(badSrv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected error for missing data array")
	}
}
