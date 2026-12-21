//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"
)

// ---- mocks ----

type fakeRetriever struct {
	result *RetrievalTestResponse
	err    error
}

func (r *fakeRetriever) RetrievalTest(ctx context.Context, req *RetrievalTestRequest) (*RetrievalTestResponse, error) {
	if r.err != nil {
		return nil, r.err
	}
	return r.result, nil
}

type fakeStreamLLM struct {
	chunks []string
	err    error
}

func (f *fakeStreamLLM) ChatStream(ctx context.Context, messages []modelModule.Message, config *modelModule.ChatConfig) (<-chan string, <-chan error, error) {
	if f.err != nil {
		return nil, nil, f.err
	}
	ch := make(chan string, len(f.chunks)+1)
	for _, c := range f.chunks {
		ch <- c
	}
	close(ch)
	errCh := make(chan error, 1)
	close(errCh)
	return ch, errCh, nil
}

// capturingStreamLLM records the ChatConfig actually handed to the LLM.
type capturingStreamLLM struct {
	fakeStreamLLM
	gotConfig *modelModule.ChatConfig
}

func (c *capturingStreamLLM) ChatStream(ctx context.Context, messages []modelModule.Message, config *modelModule.ChatConfig) (<-chan string, <-chan error, error) {
	c.gotConfig = config
	return c.fakeStreamLLM.ChatStream(ctx, messages, config)
}

// asyncErrStreamLLM returns answer deltas, then reports an async driver error.
type asyncErrStreamLLM struct {
	fakeStreamLLM
}

func (a *asyncErrStreamLLM) ChatStream(ctx context.Context, messages []modelModule.Message, config *modelModule.ChatConfig) (<-chan string, <-chan error, error) {
	ch := make(chan string, 1)
	ch <- "partial"
	close(ch)
	errCh := make(chan error, 1)
	errCh <- fmt.Errorf("API request failed with status 400: invalid temperature")
	close(errCh)
	return ch, errCh, nil
}

// ---- AskService tests ----

func collect(deltas <-chan AskDelta) []AskDelta {
	var out []AskDelta
	for d := range deltas {
		out = append(out, d)
	}
	return out
}

func TestAskService_RetrievalError(t *testing.T) {
	ret := &fakeRetriever{err: fmt.Errorf("engine down")}
	llm := &fakeStreamLLM{chunks: []string{"answer"}}
	svc := NewAskService(ret, nil, 0, 0)
	deltas := collect(svc.Stream(t.Context(), llm, "test", []string{"kb1"}))
	if len(deltas) < 1 || deltas[0].Kind != AskDeltaError {
		t.Fatalf("expected error delta, got %+v", deltas)
	}
}

func TestAskService_EmptyResult(t *testing.T) {
	ret := &fakeRetriever{result: &RetrievalTestResponse{Chunks: []map[string]interface{}{}}}
	llm := &fakeStreamLLM{chunks: []string{"answer"}}
	svc := NewAskService(ret, nil, 0, 0)
	deltas := collect(svc.Stream(t.Context(), llm, "test", []string{"kb1"}))
	if len(deltas) < 1 || !strings.Contains(deltas[0].Value, "no relevant information") {
		t.Fatalf("expected 'no relevant information', got %+v", deltas)
	}
}

func TestAskService_StreamingFlow(t *testing.T) {
	ret := &fakeRetriever{result: &RetrievalTestResponse{
		Chunks: []map[string]interface{}{
			{"id": "c1", "content_with_weight": "test chunk", "docnm_kwd": "Doc", "kb_id": "kb1", "doc_id": "d1"},
		},
		DocAggs: []map[string]interface{}{{"doc_id": "d1", "count": 1}},
	}}
	llm := &fakeStreamLLM{chunks: []string{"Hello", " world"}}
	svc := NewAskService(ret, nil, 0, 0)
	deltas := collect(svc.Stream(t.Context(), llm, "test", []string{"kb1"}))

	var hasAnswer, hasFinal bool
	for _, d := range deltas {
		if d.Kind == AskDeltaAnswer {
			hasAnswer = true
		}
		if d.Kind == AskDeltaFinal {
			hasFinal = true
			if d.Refs == nil {
				t.Error("Final delta should have Refs")
			}
		}
	}
	if !hasAnswer || !hasFinal {
		t.Errorf("expected answer+final deltas, got %+v", deltas)
	}
}

func TestAskService_EmptyLLMStreamReturnsError(t *testing.T) {
	ret := &fakeRetriever{result: &RetrievalTestResponse{
		Chunks: []map[string]interface{}{
			{"id": "c1", "content_with_weight": "test chunk", "docnm_kwd": "Doc", "kb_id": "kb1", "doc_id": "d1"},
		},
	}}
	llm := &fakeStreamLLM{}
	svc := NewAskService(ret, nil, 0, 0)
	deltas := collect(svc.Stream(t.Context(), llm, "test", []string{"kb1"}))

	if len(deltas) != 1 || deltas[0].Kind != AskDeltaError || !strings.Contains(deltas[0].Value, "LLM call failed") {
		t.Fatalf("expected LLM error delta, got %+v", deltas)
	}
}

func TestAskService_ThinkTags(t *testing.T) {
	ret := &fakeRetriever{result: &RetrievalTestResponse{
		Chunks: []map[string]interface{}{
			{"id": "c1", "content_with_weight": "chunk", "docnm_kwd": "Doc", "kb_id": "kb1", "doc_id": "d1"},
		},
		DocAggs: []map[string]interface{}{},
	}}
	llm := &fakeStreamLLM{chunks: []string{"<think>", "reasoning...", "</think>", "visible answer"}}
	svc := NewAskService(ret, nil, 0, 0)
	deltas := collect(svc.Stream(t.Context(), llm, "test", []string{"kb1"}))

	var hasMarker bool
	for _, d := range deltas {
		if d.Kind == AskDeltaMarker {
			hasMarker = true
		}
	}
	if !hasMarker {
		t.Error("expected think markers")
	}
}

func TestAskService_LLMError(t *testing.T) {
	ret := &fakeRetriever{result: &RetrievalTestResponse{
		Chunks: []map[string]interface{}{
			{"id": "c1", "content_with_weight": "chunk"},
		},
	}}
	llm := &fakeStreamLLM{err: fmt.Errorf("model offline")}
	svc := NewAskService(ret, nil, 0, 0)
	deltas := collect(svc.Stream(t.Context(), llm, "test", []string{"kb1"}))
	if len(deltas) < 1 || deltas[0].Kind != AskDeltaError {
		t.Fatalf("expected error delta, got %+v", deltas)
	}
}

func TestAskService_TemperatureFromLLMSetting(t *testing.T) {
	ret := &fakeRetriever{result: &RetrievalTestResponse{
		Chunks: []map[string]interface{}{
			{"id": "c1", "content_with_weight": "chunk", "docnm_kwd": "Doc", "kb_id": "kb1", "doc_id": "d1"},
		},
		DocAggs: []map[string]interface{}{},
	}}
	llm := &capturingStreamLLM{fakeStreamLLM: fakeStreamLLM{chunks: []string{"answer"}}}
	svc := NewAskService(ret, nil, 0, 0)

	opts := BuildAskStreamOptions("s1", map[string]interface{}{
		"llm_setting": map[string]interface{}{
			"temperature":         0.6,
			"temperature_enabled": true,
		},
	})
	deltas := collect(svc.StreamWithOptions(t.Context(), llm, "test", []string{"kb1"}, opts))

	var hasFinal bool
	for _, d := range deltas {
		if d.Kind == AskDeltaFinal {
			hasFinal = true
		}
	}
	if !hasFinal {
		t.Fatalf("expected final delta, got %+v", deltas)
	}
	if llm.gotConfig == nil || llm.gotConfig.Temperature == nil || *llm.gotConfig.Temperature != 0.6 {
		t.Errorf("expected configured temperature 0.6, got %+v", llm.gotConfig)
	}
}

func TestAskService_DisablesThinkingForSummary(t *testing.T) {
	ret := &fakeRetriever{result: &RetrievalTestResponse{
		Chunks: []map[string]interface{}{{"id": "c1", "content_with_weight": "chunk", "docnm_kwd": "Doc", "kb_id": "kb1", "doc_id": "d1"}},
	}}
	llm := &capturingStreamLLM{fakeStreamLLM: fakeStreamLLM{chunks: []string{"answer"}}}
	collect(NewAskService(ret, nil, 0, 0).Stream(t.Context(), llm, "test", []string{"kb1"}))
	if llm.gotConfig == nil || llm.gotConfig.Thinking == nil || *llm.gotConfig.Thinking {
		t.Fatalf("summary must explicitly disable thinking, got %+v", llm.gotConfig)
	}
}

func TestAskService_TemperatureDisabledUsesDefault(t *testing.T) {
	ret := &fakeRetriever{result: &RetrievalTestResponse{
		Chunks: []map[string]interface{}{
			{"id": "c1", "content_with_weight": "chunk", "docnm_kwd": "Doc", "kb_id": "kb1", "doc_id": "d1"},
		},
		DocAggs: []map[string]interface{}{},
	}}
	llm := &capturingStreamLLM{fakeStreamLLM: fakeStreamLLM{chunks: []string{"answer"}}}
	svc := NewAskService(ret, nil, 0, 0)

	opts := BuildAskStreamOptions("s1", map[string]interface{}{
		"llm_setting": map[string]interface{}{
			"temperature":         0.6,
			"temperature_enabled": false,
		},
	})
	deltas := collect(svc.StreamWithOptions(t.Context(), llm, "test", []string{"kb1"}, opts))

	var hasFinal bool
	for _, d := range deltas {
		if d.Kind == AskDeltaFinal {
			hasFinal = true
		}
	}
	if !hasFinal {
		t.Fatalf("expected final delta, got %+v", deltas)
	}
	if llm.gotConfig == nil || llm.gotConfig.Temperature == nil || *llm.gotConfig.Temperature != 0.1 {
		t.Errorf("expected default temperature 0.1 when disabled, got %+v", llm.gotConfig)
	}
}

func TestAskService_TemperatureMissingUsesLLMSettingDefaults(t *testing.T) {
	ret := &fakeRetriever{result: &RetrievalTestResponse{
		Chunks: []map[string]interface{}{
			{"id": "c1", "content_with_weight": "chunk", "docnm_kwd": "Doc", "kb_id": "kb1", "doc_id": "d1"},
		},
		DocAggs: []map[string]interface{}{},
	}}
	llm := &capturingStreamLLM{fakeStreamLLM: fakeStreamLLM{chunks: []string{"answer"}}}
	svc := NewAskService(ret, nil, 0, 0)

	// Flag enabled but value absent (and a completely absent flag) must
	// substitute the Python LLM_SETTING_DEFAULTS, matching resolve_llm_setting.
	opts := BuildAskStreamOptions("s1", map[string]interface{}{
		"llm_setting": map[string]interface{}{
			"temperature_enabled": true,
		},
	})
	collect(svc.StreamWithOptions(t.Context(), llm, "test", []string{"kb1"}, opts))

	if llm.gotConfig == nil || llm.gotConfig.Temperature == nil || *llm.gotConfig.Temperature != DefaultAskTemperature {
		t.Errorf("expected LLM_SETTING_DEFAULTS temperature %v, got %+v", DefaultAskTemperature, llm.gotConfig)
	}
	if llm.gotConfig.TopP == nil || *llm.gotConfig.TopP != DefaultAskTopP {
		t.Errorf("expected LLM_SETTING_DEFAULTS top_p %v, got %+v", DefaultAskTopP, llm.gotConfig)
	}
}

func TestBuildAskStreamOptionsCrossLanguagesPolicy(t *testing.T) {
	cfg := map[string]interface{}{
		"cross_languages": []interface{}{" English ", "German"},
	}

	t.Run("with search id keeps search id and omits saved cross_languages override", func(t *testing.T) {
		opts := BuildAskStreamOptions("search-1", cfg)
		if opts.SearchID != "search-1" {
			t.Fatalf("SearchID = %q, want %q", opts.SearchID, "search-1")
		}
		if len(opts.CrossLanguages) != 0 {
			t.Fatalf("CrossLanguages = %v, want empty when SearchID is set", opts.CrossLanguages)
		}
	})

	t.Run("without search id preserves inline cross_languages", func(t *testing.T) {
		opts := BuildAskStreamOptions("", cfg)
		if opts.SearchID != "" {
			t.Fatalf("SearchID = %q, want empty", opts.SearchID)
		}
		if len(opts.CrossLanguages) != 2 || opts.CrossLanguages[0] != "English" || opts.CrossLanguages[1] != "German" {
			t.Fatalf("CrossLanguages = %v, want [English German]", opts.CrossLanguages)
		}
	})

	t.Run("explicit caller CrossLanguages still flows through AskService to RetrievalTest", func(t *testing.T) {
		var captured *RetrievalTestRequest
		ret := &capturingRetriever{
			fn: func(ctx context.Context, req *RetrievalTestRequest) (*RetrievalTestResponse, error) {
				captured = req
				return &RetrievalTestResponse{
					Chunks: []map[string]interface{}{{"id": "c1", "content_with_weight": "chunk", "docnm_kwd": "Doc", "kb_id": "kb1", "doc_id": "d1"}},
				}, nil
			},
		}
		llm := &fakeStreamLLM{chunks: []string{"answer"}}
		svc := NewAskService(ret, nil, 0, 0)
		opts := BuildAskStreamOptions("search-1", cfg)
		opts.CrossLanguages = []string{"French"}
		collect(svc.StreamWithOptions(t.Context(), llm, "test", []string{"kb1"}, opts))
		if captured == nil {
			t.Fatal("RetrievalTest was not called")
		}
		if captured.SearchID == nil || *captured.SearchID != "search-1" {
			t.Fatalf("SearchID = %v, want search-1", captured.SearchID)
		}
		if len(captured.CrossLanguages) != 1 || captured.CrossLanguages[0] != "French" {
			t.Fatalf("CrossLanguages = %v, want [French]", captured.CrossLanguages)
		}
	})
}

type capturingRetriever struct {
	fn func(ctx context.Context, req *RetrievalTestRequest) (*RetrievalTestResponse, error)
}

func (r *capturingRetriever) RetrievalTest(ctx context.Context, req *RetrievalTestRequest) (*RetrievalTestResponse, error) {
	return r.fn(ctx, req)
}

func TestClassifyModelCallErrorDoesNotExposeBody(t *testing.T) {
	reason, code := ClassifyModelCallError(fmt.Errorf("wrapped: %w", &modelModule.APIStatusError{
		Status: 400,
		Body:   `{"error":"SECRET_PROMPT_ECHO"}`,
	}))
	if reason != "provider_http_error" || code != 400 {
		t.Fatalf("got (%q, %d), want (%q, 400)", reason, code, "provider_http_error")
	}
	reason, code = ClassifyModelCallError(context.DeadlineExceeded)
	if reason != "timeout" || code != 0 {
		t.Fatalf("got (%q, %d), want (%q, 0)", reason, code, "timeout")
	}
	reason, code = ClassifyModelCallError(ErrNoDefaultModel)
	if reason != "default_model_unconfigured" || code != 0 {
		t.Fatalf("got (%q, %d), want (%q, 0)", reason, code, "default_model_unconfigured")
	}
	reason, code = ClassifyModelCallError(fmt.Errorf("upstream error: SECRET_BODY"))
	if reason != "model_call_failed" || code != 0 {
		t.Fatalf("got (%q, %d), want (%q, 0)", reason, code, "model_call_failed")
	}
}

func TestTranslateSearchQuestionMissingSearchTenantDoesNotUseDatasetDefault(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	var datasetDefaultCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		datasetDefaultCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"Translated"}}]}`)
	}))
	defer srv.Close()

	status := string(entity.StatusValid)
	for _, row := range []any{
		&entity.UserTenant{ID: "ut-ds", UserID: "ds-team", TenantID: "ds-team", Role: "owner", InvitedBy: "ds-team", LLMID: "ds-default", Status: &status},
		&entity.TenantModelProvider{ID: "ds-prov", UserID: "ds-team", TenantID: "ds-team", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "ds-inst", ProviderID: "ds-prov", InstanceName: "local", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, srv.URL)},
		&entity.TenantModel{ID: "ds-default", ProviderID: "ds-prov", InstanceID: "ds-inst", ModelName: "ds-model", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx := permission.WithIdentity(t.Context(), "ds-team", "ds-team")

	// Confirm the dataset default model actually works when there is no Search App ID.
	if got := TranslateSearchQuestion(ctx, "original", []string{"English"}, "ds-team", "", "", nil); got != "Translated" {
		t.Fatalf("without searchID got %q, want Translated", got)
	}
	if got := datasetDefaultCalls.Load(); got != 1 {
		t.Fatalf("dataset default calls without searchID = %d, want 1", got)
	}

	// With a Search App ID present and an empty searchTenantID, translation must
	// refuse to fall back to the dataset tenant's default model.
	datasetDefaultCalls.Store(0)
	if got := TranslateSearchQuestion(ctx, "original", []string{"English"}, "ds-team", "search-app-1", "", map[string]any{"chat_id": "some-model"}); got != "original" {
		t.Fatalf("with searchID and empty searchTenantID got %q, want original", got)
	}
	if got := datasetDefaultCalls.Load(); got != 0 {
		t.Errorf("dataset default calls with missing search tenant = %d, want 0", got)
	}
	const original = "  Original question?\n第二行 "
	for _, id := range []any{"missing-model", nil, 42, "gp-0123456789abcdef0123456789abcdef"} {
		got := TranslateSearchQuestion(ctx, original, []string{"English"}, "ds-team", "search-app-1", "ds-team", map[string]any{"chat_id": id})
		if got != original || datasetDefaultCalls.Load() != 0 {
			t.Errorf("chat_id=%v: question=%q, default calls=%d", id, got, datasetDefaultCalls.Load())
		}
	}
	if got := TranslateSearchQuestion(ctx, original, []string{"English"}, "ds-team", "search-app-1", "ds-team", nil); got != "Translated" {
		t.Errorf("absent chat_id: got %q, want tenant default translation", got)
	}
}

func TestExtractChunkVectors_Empty(t *testing.T) {
	if got := ExtractChunkVectors(nil); got != nil {
		t.Errorf("expected nil for nil input, got %v", got)
	}
	if got := ExtractChunkVectors([]map[string]interface{}{}); len(got) != 0 {
		t.Errorf("expected empty for empty input, got %v", got)
	}
}

func TestExtractChunkVectors_Float64Slice(t *testing.T) {
	chunks := []map[string]interface{}{
		{"vector": []float64{1.0, 2.0, 3.0}},
		{"vector": []float64{0.0, 0.0, 0.0}},
	}
	result := ExtractChunkVectors(chunks)
	if len(result) != 2 {
		t.Fatalf("expected 2, got %d", len(result))
	}
	if len(result[0]) != 3 || result[0][0] != 1.0 {
		t.Errorf("first vector should be [1,2,3]: %v", result[0])
	}
	if result[1] != nil {
		t.Errorf("zero vector should be nil: %v", result[1])
	}
}

func TestExtractChunkVectors_InterfaceSlice(t *testing.T) {
	chunks := []map[string]interface{}{
		{"vector": []interface{}{float64(4.0), float64(5.0)}},
	}
	result := ExtractChunkVectors(chunks)
	if len(result) != 1 || len(result[0]) != 2 || result[0][1] != 5.0 {
		t.Errorf("expected [4,5]: %v", result)
	}
}

func TestExtractChunkVectors_MissingField(t *testing.T) {
	chunks := []map[string]interface{}{{"id": "c1"}}
	result := ExtractChunkVectors(chunks)
	if len(result) != 1 || result[0] != nil {
		t.Errorf("missing vector field should give nil entry, got %v", result)
	}
}

func TestToFloat64Slice_Types(t *testing.T) {
	if got := toFloat64Slice(nil); got != nil {
		t.Error("nil should return nil")
	}
	if got := toFloat64Slice([]float64{1.0, 2.0}); len(got) != 2 || got[1] != 2.0 {
		t.Error("[]float64 should be copied")
	}
	if got := toFloat64Slice([]interface{}{float64(3.0)}); len(got) != 1 || got[0] != 3.0 {
		t.Error("[]interface{} containing float64 should work")
	}
	if got := toFloat64Slice("string"); got != nil {
		t.Error("unknown type should return nil")
	}
}

func TestToFloat64Slice_Independence(t *testing.T) {
	orig := []float64{1.0, 2.0, 3.0}
	result := toFloat64Slice(orig)
	result[0] = 999.0
	if orig[0] != 1.0 {
		t.Error("returned slice should be independent copy")
	}
}

func TestAskService_ContextCancel(t *testing.T) {
	ret := &fakeRetriever{result: &RetrievalTestResponse{
		Chunks: []map[string]interface{}{
			{"id": "c1", "content_with_weight": "chunk", "docnm_kwd": "Doc", "kb_id": "kb1", "doc_id": "d1"},
		},
	}}
	llm := &fakeStreamLLM{chunks: []string{"<think>", "reasoning...", "</think>", "visible answer"}}
	svc := NewAskService(ret, nil, 0, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately
	deltas := collect(svc.Stream(ctx, llm, "test", []string{"kb1"}))
	// Should get no deltas (or very few) since context is cancelled.
	_ = deltas
}

func TestAskService_AsyncLLMErrorSurfaces(t *testing.T) {
	ret := &fakeRetriever{result: &RetrievalTestResponse{
		Chunks: []map[string]interface{}{
			{"id": "c1", "content_with_weight": "chunk", "docnm_kwd": "Doc", "kb_id": "kb1", "doc_id": "d1"},
		},
		DocAggs: []map[string]interface{}{},
	}}
	llm := &asyncErrStreamLLM{fakeStreamLLM: fakeStreamLLM{chunks: []string{"partial"}}}
	svc := NewAskService(ret, nil, 0, 0)
	deltas := collect(svc.Stream(t.Context(), llm, "test", []string{"kb1"}))

	var errDelta *AskDelta
	for i := range deltas {
		if deltas[i].Kind == AskDeltaError {
			errDelta = &deltas[i]
			break
		}
	}
	if errDelta == nil {
		t.Fatalf("expected error delta, got %+v", deltas)
	}
	if !strings.Contains(errDelta.Value, "invalid temperature") {
		t.Errorf("expected real driver error surfaced, got %q", errDelta.Value)
	}
}

func TestAskService_LLMErrorValueIsRealError(t *testing.T) {
	ret := &fakeRetriever{result: &RetrievalTestResponse{
		Chunks: []map[string]interface{}{
			{"id": "c1", "content_with_weight": "chunk"},
		},
	}}
	llm := &fakeStreamLLM{err: fmt.Errorf("provider name missing in model name: gpt-4o")}
	svc := NewAskService(ret, nil, 0, 0)
	deltas := collect(svc.Stream(t.Context(), llm, "test", []string{"kb1"}))
	if len(deltas) < 1 || deltas[0].Kind != AskDeltaError {
		t.Fatalf("expected error delta, got %+v", deltas)
	}
	if !strings.Contains(deltas[0].Value, "provider name missing in model name") {
		t.Errorf("expected real sync error surfaced, got %q", deltas[0].Value)
	}
}

func TestToFloat64Slice(t *testing.T) {
	tests := []struct {
		name   string
		v      interface{}
		want   []float64
		wantOk bool
	}{
		{"valid", []interface{}{1.0, 2.5, 3.0}, []float64{1.0, 2.5, 3.0}, true},
		{"empty", []interface{}{}, []float64{}, true},
		{"wrong type", "not a slice", nil, false},
		{"non-float element", []interface{}{1.0, "x"}, nil, false},
		{"nil", nil, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toFloat64Slice(tt.v)
			if (got != nil) != tt.wantOk {
				t.Errorf("toFloat64Slice() ok = %v, want %v", got != nil, tt.wantOk)
				return
			}
			if len(got) != len(tt.want) {
				t.Errorf("toFloat64Slice() len = %d, want %d", len(got), len(tt.want))
				return
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("toFloat64Slice()[%d] = %v, want %v", i, got[i], tt.want[i])
				}
			}
		})
	}
}
