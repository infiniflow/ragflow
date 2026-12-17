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

// Package component — LLM unit tests.
//
// Tests use a stub ChatInvoker to avoid the network. The production path
// flows through einoChatInvoker + models.NewEinoChatModel + the real
// provider driver; here we focus on the component contract:
//   - inputs → outputs map shape
//   - json_output parsing
//   - Stream variant emits the same payload + closes
//   - error path surfaces invoker errors
//   - variable reference substitution is the canvas engine's job, not
//     this component's — we only verify the raw user_prompt is passed
//     through to the invoker.
package component

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/agent/chat"
	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/permission"
	"ragflow/internal/tokenizer"

	"github.com/cloudwego/eino/schema"
	"gorm.io/gorm"
)

// stubInvoker is a programmable ChatInvoker used by these tests.
type stubInvoker struct {
	resp          *ChatInvokeResponse
	responses     []*ChatInvokeResponse
	err           error
	captured      *ChatInvokeRequest
	capturedCalls []ChatInvokeRequest
	calls         int
}

func (s *stubInvoker) Invoke(_ context.Context, _ *gorm.DB, req ChatInvokeRequest) (*ChatInvokeResponse, error) {
	s.calls++
	cp := req
	s.captured = &cp
	s.capturedCalls = append(s.capturedCalls, cp)
	if s.err != nil {
		return nil, s.err
	}
	if len(s.responses) > 0 {
		idx := s.calls - 1
		if idx < len(s.responses) {
			return s.responses[idx], nil
		}
	}
	return s.resp, nil
}

// withStubInvoker swaps the package-level ChatInvoker for the duration of t.
func withStubInvoker(t *testing.T, s ChatInvoker) {
	t.Helper()
	prev := getDefaultChatInvoker()
	SetDefaultChatInvoker(s)
	t.Cleanup(func() { SetDefaultChatInvoker(prev) })
}

func TestLLM_Invoke_HappyPath(t *testing.T) {
	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "hello", Model: "echo-model", Stopped: true, Tokens: 7}}
	withStubInvoker(t, stub)

	c := NewLLMComponent(LLMParam{ModelID: "echo-model"})
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"user_prompt": "hi",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["content"], "hello"; got != want {
		t.Errorf("content=%v, want %v", got, want)
	}
	if got, want := out["model"], "echo-model"; got != want {
		t.Errorf("model=%v, want %v", got, want)
	}
	if got, want := out["stopped"], true; got != want {
		t.Errorf("stopped=%v, want %v", got, want)
	}
	if stub.calls != 1 {
		t.Errorf("invoker calls=%d, want 1", stub.calls)
	}
	if stub.captured == nil || stub.captured.ModelName != "echo-model" {
		t.Errorf("ModelName not propagated: %+v", stub.captured)
	}
	if len(stub.captured.Messages) != 1 || stub.captured.Messages[0].Role != schema.User || stub.captured.Messages[0].Content != "hi" {
		t.Errorf("messages not built correctly: %+v", stub.captured.Messages)
	}
}

func TestLLM_Invoke_JSONOutput(t *testing.T) {
	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: `{"k":"v"}`, Model: "echo", Stopped: true}}
	withStubInvoker(t, stub)

	c := NewLLMComponent(LLMParam{ModelID: "echo"})
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"user_prompt": "give me json",
		"json_output": true,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["content"], `{"k":"v"}`; got != want {
		t.Errorf("content=%v, want %v", got, want)
	}
	parsed, ok := out["json"].(map[string]any)
	if !ok {
		t.Fatalf("json output missing or wrong type: %T", out["json"])
	}
	if parsed["k"] != "v" {
		t.Errorf("json[k]=%v, want v", parsed["k"])
	}
}

func TestLLM_Invoke_SystemAndUser(t *testing.T) {
	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "ok", Model: "echo"}}
	withStubInvoker(t, stub)

	c := NewLLMComponent(LLMParam{ModelID: "echo"})
	_, err := c.Invoke(t.Context(), nil, map[string]any{
		"system_prompt": "you are helpful",
		"user_prompt":   "say hi",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got := len(stub.captured.Messages); got != 2 {
		t.Fatalf("messages=%d, want 2", got)
	}
	if stub.captured.Messages[0].Role != schema.System || stub.captured.Messages[0].Content != "you are helpful" {
		t.Errorf("system msg wrong: %+v", stub.captured.Messages[0])
	}
	if stub.captured.Messages[1].Role != schema.User || stub.captured.Messages[1].Content != "say hi" {
		t.Errorf("user msg wrong: %+v", stub.captured.Messages[1])
	}
}

func TestLLM_Stream(t *testing.T) {
	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "streamed", Model: "echo", Stopped: true}}
	withStubInvoker(t, stub)

	c := NewLLMComponent(LLMParam{ModelID: "echo"})
	ch, err := c.Stream(t.Context(), nil, map[string]any{"user_prompt": "go"})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	// Drain all chunks; the implementation emits content + done
	// over the goroutine-streaming pattern.
	var got []map[string]any
	for chunk := range ch {
		got = append(got, chunk)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 chunks (content + done), got %d", len(got))
	}
	if got[0]["content"] != "streamed" {
		t.Errorf("chunk[0].content=%v, want 'streamed'", got[0]["content"])
	}
	if got[1]["done"] != true {
		t.Errorf("chunk[1].done=%v, want true", got[1]["done"])
	}
}

func TestLLM_Invoke_MissingModelID(t *testing.T) {
	withStubInvoker(t, &stubInvoker{resp: &ChatInvokeResponse{Content: "should not be called"}})
	c := NewLLMComponent(LLMParam{}) // no model_id
	_, err := c.Invoke(t.Context(), nil, map[string]any{"user_prompt": "x"})
	if err == nil {
		t.Fatal("expected ParamError for missing model_id")
	}
	var pe *ParamError
	if !errors.As(err, &pe) {
		t.Errorf("err type=%T, want *ParamError", err)
	}
}

func TestLLM_Invoke_InvokerError(t *testing.T) {
	stub := &stubInvoker{err: errors.New("upstream blew up")}
	withStubInvoker(t, stub)
	c := NewLLMComponent(LLMParam{ModelID: "echo"})
	_, err := c.Invoke(t.Context(), nil, map[string]any{"user_prompt": "x"})
	if err == nil {
		t.Fatal("expected error to propagate")
	}
	if stub.calls != 1 {
		t.Errorf("calls=%d, want 1", stub.calls)
	}
}

func TestLLM_Registered(t *testing.T) {
	names := RegisteredNames()
	if !slices.Contains(names, "llm") {
		t.Fatalf("LLM not registered; names=%v", names)
	}
	// And a factory round-trip.
	c, err := New("LLM", map[string]any{"model_id": "echo"})
	if err != nil {
		t.Fatalf("New(LLM): %v", err)
	}
	if c.Name() != "LLM" {
		t.Errorf("Name()=%q, want LLM", c.Name())
	}
}

func TestComponentThinkingDefaults(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		base   string
		inputs map[string]any
		want   string
	}{
		{name: "missing", want: "disabled"},
		{name: "empty", inputs: map[string]any{"thinking": ""}, want: "disabled"},
		{name: "default", inputs: map[string]any{"thinking": "default"}, want: "disabled"},
		{name: "disabled", inputs: map[string]any{"thinking": "disabled"}, want: "disabled"},
		{name: "enabled", inputs: map[string]any{"thinking": "enabled"}, want: "enabled"},
		{name: "saved default", base: "default", want: "disabled"},
		{name: "saved enabled", base: "enabled", want: "enabled"},
		{name: "reset enabled to default", base: "enabled", inputs: map[string]any{"thinking": "default"}, want: "disabled"},
		{name: "reset enabled to empty", base: "enabled", inputs: map[string]any{"thinking": ""}, want: "disabled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := mergeLLMParam(LLMParam{Thinking: tc.base}, tc.inputs).Thinking; got != tc.want {
				t.Errorf("LLM thinking = %q, want %q", got, tc.want)
			}
			if got := mergeAgentParam(AgentParam{Thinking: tc.base}, tc.inputs).Thinking; got != tc.want {
				t.Errorf("Agent thinking = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLLM_ForwardsThinkingParam(t *testing.T) {
	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "ok"}}
	withStubInvoker(t, stub)
	for _, thinking := range []string{"", "default", "disabled", "enabled"} {
		t.Run(thinking, func(t *testing.T) {
			c := NewLLMComponent(LLMParam{ModelID: "stub", Thinking: thinking})
			if _, err := c.Invoke(t.Context(), nil, map[string]any{"user_prompt": "hello"}); err != nil {
				t.Fatal(err)
			}
			want := "disabled"
			if thinking == "enabled" {
				want = "enabled"
			}
			if stub.captured.Thinking != want {
				t.Fatalf("invoker thinking = %q, want %q", stub.captured.Thinking, want)
			}
		})
	}
}

// TestLLM_Invoke_CompositeModel_CustomContextOverride verifies the composite
// reference path of the tenant-configured override: a 2000-token extra
// max_tokens on the tenant's gpt-4o row drives trimming even though the
// catalog reports 128k.
func TestLLM_Invoke_CompositeModel_CustomContextOverride(t *testing.T) {
	db := setupComponentTestDB(t)
	pushComponentDB(t, db)

	if err := db.Create(&entity.TenantModelProvider{
		ID:           "provider-comp-1",
		UserID:       "tenant-1",
		TenantID:     "tenant-1",
		ProviderName: "OpenAI",
	}).Error; err != nil {
		t.Fatalf("create provider: %v", err)
	}
	if err := db.Create(&entity.TenantModelInstance{
		ID:           "instance-comp-1",
		ProviderID:   "provider-comp-1",
		InstanceName: "default",
		APIKey:       "test-key",
		Status:       "active",
	}).Error; err != nil {
		t.Fatalf("create instance: %v", err)
	}
	if err := db.Create(&entity.TenantModel{
		ID:         "0123456789abcdef0123456789abcdef",
		ProviderID: "provider-comp-1",
		InstanceID: "instance-comp-1",
		ModelName:  "gpt-4o",
		ModelType:  int(entity.ModelTypeChat),
		Status:     "active",
		Extra:      `{"max_tokens": 2000}`,
	}).Error; err != nil {
		t.Fatalf("create model: %v", err)
	}

	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "ok", Model: "stub"}}
	withStubInvoker(t, stub)

	bigPrompt := strings.Repeat("x ", 20000) // ~40k tokens
	c := NewLLMComponent(LLMParam{ModelID: "gpt-4o@OpenAI"})
	if _, err := c.Invoke(stateWithTenant("tenant-1"), db, map[string]any{"user_prompt": bigPrompt}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if stub.captured == nil {
		t.Fatal("invoker was not called")
	}
	var userContent string
	for _, m := range stub.captured.Messages {
		if m.Role == schema.User {
			userContent = m.Content
		}
	}
	if userContent == "" {
		t.Fatal("no user message captured")
	}
	if got := tokenizer.NumTokensFromString(userContent); got > 2000 || got < 1000 {
		t.Fatalf("user message = %d tokens; want trimmed to the custom 2000-token context window (~1940)", got)
	}
}

// TestLLM_Invoke_UUIDModel_CustomContextOverride verifies end to end that a
// tenant-configured "max_tokens" override in tenant_model.extra wins over the
// provider catalog's content_length: with an override of 2000 and a 40k-token
// prompt, the user message must be trimmed to roughly the override budget, not
// preserved under gpt-4o's 128k catalog window.
func TestLLM_Invoke_UUIDModel_CustomContextOverride(t *testing.T) {
	db := setupComponentTestDB(t)
	pushComponentDB(t, db)

	if err := db.Create(&entity.TenantModelProvider{
		ID:           "provider-uuid-2",
		UserID:       "tenant-1",
		TenantID:     "tenant-1",
		ProviderName: "OpenAI",
	}).Error; err != nil {
		t.Fatalf("create provider: %v", err)
	}
	if err := db.Create(&entity.TenantModelInstance{
		ID:           "instance-uuid-2",
		ProviderID:   "provider-uuid-2",
		InstanceName: "default",
		APIKey:       "test-key",
		Status:       "active",
	}).Error; err != nil {
		t.Fatalf("create instance: %v", err)
	}
	if err := db.Create(&entity.TenantModel{
		ID:         "0123456789abcdef0123456789abcdef",
		ProviderID: "provider-uuid-2",
		InstanceID: "instance-uuid-2",
		ModelName:  "gpt-4o",
		ModelType:  int(entity.ModelTypeChat),
		Status:     "active",
		Extra:      `{"max_tokens": 2000}`,
	}).Error; err != nil {
		t.Fatalf("create model: %v", err)
	}

	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "ok", Model: "stub"}}
	withStubInvoker(t, stub)

	bigPrompt := strings.Repeat("x ", 20000) // ~40k tokens
	c := NewLLMComponent(LLMParam{ModelID: "0123456789abcdef0123456789abcdef"})
	if _, err := c.Invoke(stateWithTenant("tenant-1"), db, map[string]any{"user_prompt": bigPrompt}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if stub.captured == nil {
		t.Fatal("invoker was not called")
	}
	var userContent string
	for _, m := range stub.captured.Messages {
		if m.Role == schema.User {
			userContent = m.Content
		}
	}
	if userContent == "" {
		t.Fatal("no user message captured")
	}
	// 97% of the 2000-token override budget; the catalog's 128k must not apply.
	if got := tokenizer.NumTokensFromString(userContent); got > 2000 || got < 1000 {
		t.Fatalf("user message = %d tokens; want trimmed to the custom 2000-token context window (~1940)", got)
	}
}

// TestLLM_Invoke_UUIDModel_ResolvesContentLength verifies the tenant-model
// UUID path of content_length resolution end to end: with a real in-memory
// DB row for gpt-4o@OpenAI, the fitting budget comes from the catalog's
// content_length (128000) rather than the 8192 fallback, so a 40k-token
// prompt survives.
func TestLLM_Invoke_UUIDModel_ResolvesContentLength(t *testing.T) {
	db := setupComponentTestDB(t)
	pushComponentDB(t, db)

	if err := db.Create(&entity.TenantModelProvider{
		ID:           "provider-uuid-1",
		UserID:       "tenant-1",
		TenantID:     "tenant-1",
		ProviderName: "OpenAI",
	}).Error; err != nil {
		t.Fatalf("create provider: %v", err)
	}
	if err := db.Create(&entity.TenantModelInstance{
		ID:           "instance-uuid-1",
		ProviderID:   "provider-uuid-1",
		InstanceName: "default",
		APIKey:       "test-key",
		Status:       "active",
	}).Error; err != nil {
		t.Fatalf("create instance: %v", err)
	}
	if err := db.Create(&entity.TenantModel{
		ID:         "0123456789abcdef0123456789abcdef",
		ProviderID: "provider-uuid-1",
		InstanceID: "instance-uuid-1",
		ModelName:  "gpt-4o",
		ModelType:  int(entity.ModelTypeChat),
		Status:     "active",
	}).Error; err != nil {
		t.Fatalf("create model: %v", err)
	}

	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "ok", Model: "stub"}}
	withStubInvoker(t, stub)

	bigPrompt := strings.Repeat("x ", 20000) // ~40k tokens
	c := NewLLMComponent(LLMParam{ModelID: "0123456789abcdef0123456789abcdef"})
	if _, err := c.Invoke(stateWithTenant("tenant-1"), db, map[string]any{"user_prompt": bigPrompt}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if stub.captured == nil {
		t.Fatal("invoker was not called")
	}
	var userContent string
	for _, m := range stub.captured.Messages {
		if m.Role == schema.User {
			userContent = m.Content
		}
	}
	if userContent == "" {
		t.Fatal("no user message captured")
	}
	if got := tokenizer.NumTokensFromString(userContent); got < 8000 {
		t.Fatalf("user message trimmed to %d tokens; UUID content_length resolution failed (want preserved under gpt-4o 128k)", got)
	}
}

// TestLLM_ResolvesTenantModelID guards that custom-added tenant models selected
// in the agent canvas are resolved to their real provider/model name, driver,
// and credentials before the LLM call is dispatched.
func TestLLM_ResolvesTenantModelID(t *testing.T) {
	db := setupComponentTestDB(t)
	pushComponentDB(t, db)

	if err := db.Create(&entity.TenantModelProvider{
		ID:           "provider-1",
		UserID:       "tenant-1",
		TenantID:     "tenant-1",
		ProviderName: "DeepSeek",
	}).Error; err != nil {
		t.Fatalf("create provider: %v", err)
	}
	if err := db.Create(&entity.TenantModelInstance{
		ID:           "instance-1",
		ProviderID:   "provider-1",
		InstanceName: "prod-east",
		APIKey:       "instance-key",
		Status:       "active",
		Extra:        `{"base_url":"https://instance.example"}`,
	}).Error; err != nil {
		t.Fatalf("create instance: %v", err)
	}
	if err := db.Create(&entity.TenantModel{
		ID:         "3d2d824e7e5d11f1a845455b140cef90",
		ProviderID: "provider-1",
		InstanceID: "instance-1",
		ModelName:  "deepseek-chat",
		ModelType:  int(entity.ModelTypeChat),
		Status:     "active",
	}).Error; err != nil {
		t.Fatalf("create model: %v", err)
	}

	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "ok", Model: "stub"}}
	withStubInvoker(t, stub)

	c := NewLLMComponent(LLMParam{ModelID: "3d2d824e7e5d11f1a845455b140cef90"})
	_, err := c.Invoke(stateWithTenant("tenant-1"), db, map[string]any{"user_prompt": "hi"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if stub.captured == nil {
		t.Fatal("invoker not called")
	}
	if got, want := stub.captured.Driver, "DeepSeek"; got != want {
		t.Errorf("Driver=%q, want %q", got, want)
	}
	if got, want := stub.captured.ModelName, "deepseek-chat"; got != want {
		t.Errorf("ModelName=%q, want %q", got, want)
	}
	if got, want := stub.captured.APIKey, "instance-key"; got != want {
		t.Errorf("APIKey=%q, want %q", got, want)
	}
	if got, want := stub.captured.BaseURL, "https://instance.example"; got != want {
		t.Errorf("BaseURL=%q, want %q", got, want)
	}
}

// TestLLM_Invoke_MaxTokensStillOutputCapAndNotBudget pins the core semantics
// of the content_length change: the canvas max_tokens must still reach the
// invoker as the generation cap, but must NOT be the message-fitting budget.
// A small max_tokens with a 40k-token prompt would be trimmed to ~500 tokens
// under the old behavior; the prompt must survive under the content_length
// budget.
func TestLLM_Invoke_MaxTokensStillOutputCapAndNotBudget(t *testing.T) {
	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "ok", Model: "echo", Stopped: true}}
	withStubInvoker(t, stub)

	bigPrompt := strings.Repeat("x ", 20000) // ~40k tokens
	maxOut := 512
	c := NewLLMComponent(LLMParam{ModelID: "gpt-4o@openai", MaxTokens: &maxOut})
	if _, err := c.Invoke(t.Context(), nil, map[string]any{"user_prompt": bigPrompt}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if stub.captured == nil {
		t.Fatal("invoker was not called")
	}
	// Generation cap still flows to the invoker.
	if stub.captured.MaxTokens == nil || *stub.captured.MaxTokens != maxOut {
		t.Fatalf("MaxTokens = %v, want %d (generation cap must still be forwarded)", stub.captured.MaxTokens, maxOut)
	}
	// ...but is not the fitting budget: the 40k prompt must survive.
	var userContent string
	for _, m := range stub.captured.Messages {
		if m.Role == schema.User {
			userContent = m.Content
		}
	}
	if got := tokenizer.NumTokensFromString(userContent); got < 8000 {
		t.Fatalf("user message trimmed to %d tokens; max_tokens must not be the fitting budget", got)
	}
}

// TestLLM_Invoke_UnresolvableModelFallsBackTo8192 verifies the fallback: when
// content_length cannot be resolved, fitting falls back to the 8192 budget
// (matching Python's chat_mdl.max_length default) instead of panicking or
// passing the oversized prompt through.
func TestLLM_Invoke_UnresolvableModelFallsBackTo8192(t *testing.T) {
	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "ok", Model: "echo", Stopped: true}}
	withStubInvoker(t, stub)

	bigPrompt := strings.Repeat("x ", 20000) // ~40k tokens
	c := NewLLMComponent(LLMParam{ModelID: "no-such-model@no-such-provider"})
	if _, err := c.Invoke(t.Context(), nil, map[string]any{"user_prompt": bigPrompt}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if stub.captured == nil {
		t.Fatal("invoker was not called")
	}
	var userContent string
	for _, m := range stub.captured.Messages {
		if m.Role == schema.User {
			userContent = m.Content
		}
	}
	if userContent == "" {
		t.Fatal("no user message captured")
	}
	if got := tokenizer.NumTokensFromString(userContent); got >= 8000 {
		t.Fatalf("user message not trimmed under the 8192 fallback budget: %d tokens", got)
	}
}

// TestLLM_Invoke_UsesModelContentLengthBudget verifies that the message
// fitting budget in Invoke is the chat model's context window
// (content_length) resolved via modelcontext.ResolveModelContentLength - NOT the
// canvas max_tokens / the 8192 fallback. A user prompt far larger than the
// 8192 fallback (but well inside gpt-4o@openai's 128k window) must be passed
// through to the invoker untrimmed.
//
// NOTE: this test couples to the provider catalog ("gpt-4o" must carry a
// content_length well above 8000). The >=8000 threshold is robust to catalog
// bumps; if gpt-4o's content_length were ever lowered below ~8k, the test
// failing is the correct signal.
func TestLLM_Invoke_UsesModelContentLengthBudget(t *testing.T) {
	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "ok", Model: "echo", Stopped: true}}
	withStubInvoker(t, stub)

	// ~40k tokens: > 8192 (the fallback default) but << 128000 (gpt-4o).
	bigPrompt := strings.Repeat("x ", 20000)

	c := NewLLMComponent(LLMParam{ModelID: "gpt-4o@openai"})
	if _, err := c.Invoke(t.Context(), nil, map[string]any{"user_prompt": bigPrompt}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if stub.captured == nil {
		t.Fatal("invoker was not called")
	}

	var userContent string
	for _, m := range stub.captured.Messages {
		if m.Role == schema.User {
			userContent = m.Content
		}
	}
	if userContent == "" {
		t.Fatalf("no user message captured: %+v", stub.captured.Messages)
	}
	if got := tokenizer.NumTokensFromString(userContent); got < 8000 {
		t.Fatalf("user message trimmed to %d tokens; want it preserved under the gpt-4o content_length budget, got head: %.80q", got, userContent)
	}
	if !strings.Contains(userContent, bigPrompt) {
		t.Fatal("user prompt was modified by fitting despite fitting the content_length budget")
	}
}

// TestCleanFormattedAnswer pins cleanFormattedAnswer's pipeline: think-block
// strip (common.StripThinkTrailing) first, then JSON-fence prefix/suffix.
func TestCleanFormattedAnswer(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain", in: "plain answer", want: "plain answer"},
		{name: "think prefix", in: "<think>reasoning</think>{\"a\":1}", want: "{\"a\":1}"},
		{name: "mid-text think", in: "note<think>reasoning</think>{\"a\":1}", want: "{\"a\":1}"},
		{name: "json fence", in: "```json\n{\"a\":1}\n```", want: "\n{\"a\":1}\n"},
		{name: "think then fence", in: "<think>reasoning</think>```json\n{\"a\":1}\n```", want: "\n{\"a\":1}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cleanFormattedAnswer(tt.in); got != tt.want {
				t.Errorf("cleanFormattedAnswer(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// streamingStubDriver is a ModelDriver whose only real behaviour is the stream
// the resolved invoker must forward. Everything else is inherited from
// models.DummyModel ("not implemented"), which the test never calls.
type streamingStubDriver struct {
	models.DummyModel
	capturedUsage *common.ModelUsage
}

func (d *streamingStubDriver) ChatWithMessages(_ context.Context, _ string, _ []models.Message, _ *models.APIConfig, _ *models.ChatConfig, usage *common.ModelUsage) (*models.ChatResponse, error) {
	d.capturedUsage = usage
	ans := "the answer"
	return &models.ChatResponse{Answer: &ans}, nil
}

func (d *streamingStubDriver) ChatStreamlyWithSender(_ context.Context, _ string, _ []models.Message, _ *models.APIConfig, _ *models.ChatConfig, usage *common.ModelUsage, sender func(*string, *string) error) error {
	d.capturedUsage = usage
	think, answer := "thinking…", "the answer"
	if err := sender(nil, &think); err != nil {
		return err
	}
	return sender(&answer, nil)
}

// TestResolvedModelInvokerStreams pins the seam the harness asserts:
// harness.InvokerSessionModel.StreamComplete type-asserts chat.StreamingInvoker
// (harness/action_session.go:1504), so a resolved invoker without Stream
// silently downgraded every agentic answer to the one-shot call — the log line
// "chat invoker *component.resolvedModelInvoker does not support streaming" —
// and the client received the whole answer in one piece.
func TestResolvedModelInvokerStreams(t *testing.T) {
	modelName := "stub-model"
	invoker := NewResolvedInvoker(models.NewChatModel(&streamingStubDriver{}, &modelName, &models.APIConfig{}))
	streamer, ok := invoker.(chat.StreamingInvoker)
	if !ok {
		t.Fatalf("resolved invoker %T must implement chat.StreamingInvoker", invoker)
	}

	var answer, think strings.Builder
	resp, err := streamer.Stream(t.Context(), nil, chat.Request{
		Messages: []schema.Message{{Role: schema.User, Content: "q"}},
	}, func(delta string, isThink bool) error {
		if isThink {
			think.WriteString(delta)
			return nil
		}
		answer.WriteString(delta)
		return nil
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	// Reasoning rides the think channel, content the answer channel — the caller
	// frames each separately, so a mixed-up flag would put reasoning in the answer.
	if think.String() != "thinking…" {
		t.Errorf("think deltas = %q, want the reasoning piece", think.String())
	}
	if answer.String() != "the answer" {
		t.Errorf("answer deltas = %q, want the content piece", answer.String())
	}
	// The assembled reply matches what Invoke would have returned.
	if resp.Content != "the answer" || resp.Thinking != "thinking…" {
		t.Errorf("assembled reply = (%q, %q), want (the answer, thinking…)", resp.Content, resp.Thinking)
	}
}

func TestEinoChatInvoker_Stream_Attribution(t *testing.T) {
	origDriver := newChatModelDriver
	mockDriver := &streamingStubDriver{}
	newChatModelDriver = func(driver, override string) (models.ModelDriver, error) {
		return mockDriver, nil
	}
	t.Cleanup(func() { newChatModelDriver = origDriver })

	inv := &einoChatInvoker{}
	modelInfo := &models.ModelInfo{
		Name:          "gpt-4o",
		ProviderName:  "openai",
		InstanceID:    "inst-stream-saved",
		TenantID:      "tenant-stream-owner",
		IsSavedConfig: true,
	}

	ctx := permission.WithIdentity(t.Context(), "user-caller-1", "tenant-caller-1")
	req := ChatInvokeRequest{
		Driver:    "openai",
		ModelName: "gpt-4o",
		ModelInfo: modelInfo,
		Messages:  []schema.Message{{Role: schema.User, Content: "stream question"}},
	}

	_, err := inv.Stream(ctx, nil, req, func(delta string, isThink bool) error { return nil })
	if err != nil {
		t.Fatalf("Stream failed: %v", err)
	}

	if mockDriver.capturedUsage == nil {
		t.Fatal("driver received nil ModelUsage during streaming")
	}
	u := mockDriver.capturedUsage
	if u.TenantID != "tenant-stream-owner" {
		t.Errorf("got TenantID %q, want %q (must use saved model config tenant, not caller context)", u.TenantID, "tenant-stream-owner")
	}
	if u.InstanceID != "inst-stream-saved" {
		t.Errorf("got InstanceID %q, want %q", u.InstanceID, "inst-stream-saved")
	}
	if u.ProviderName != "openai" {
		t.Errorf("got ProviderName %q, want %q", u.ProviderName, "openai")
	}
	if !u.IsSavedConfig {
		t.Errorf("got IsSavedConfig false, want true")
	}
	if u.UserID != "user-caller-1" {
		t.Errorf("got UserID %q, want %q (actual caller)", u.UserID, "user-caller-1")
	}
}

func TestResolvedModelInvoker_Stream_Attribution(t *testing.T) {
	driver := &streamingStubDriver{}
	modelName := "claude-3-5-sonnet"
	modelInfo := &models.ModelInfo{
		Name:          modelName,
		ProviderName:  "anthropic",
		InstanceID:    "inst-resolved-stream",
		TenantID:      "tenant-resolved-owner",
		IsSavedConfig: true,
	}
	cm := models.NewChatModelWithInfo(driver, &modelName, &models.APIConfig{}, modelInfo, "")
	invoker := NewResolvedInvoker(cm)
	streamer := invoker.(chat.StreamingInvoker)

	ctx := permission.WithIdentity(t.Context(), "user-caller-2", "tenant-caller-2")
	req := ChatInvokeRequest{
		ModelName: modelName,
		Messages:  []schema.Message{{Role: schema.User, Content: "stream question"}},
	}

	_, err := streamer.Stream(ctx, nil, req, func(delta string, isThink bool) error { return nil })
	if err != nil {
		t.Fatalf("Stream failed: %v", err)
	}

	if driver.capturedUsage == nil {
		t.Fatal("driver received nil ModelUsage during streaming")
	}
	u := driver.capturedUsage
	if u.TenantID != "tenant-resolved-owner" {
		t.Errorf("got TenantID %q, want %q", u.TenantID, "tenant-resolved-owner")
	}
	if u.InstanceID != "inst-resolved-stream" {
		t.Errorf("got InstanceID %q, want %q", u.InstanceID, "inst-resolved-stream")
	}
	if u.ProviderName != "anthropic" {
		t.Errorf("got ProviderName %q, want %q", u.ProviderName, "anthropic")
	}
	if !u.IsSavedConfig {
		t.Errorf("got IsSavedConfig false, want true")
	}
	if u.UserID != "user-caller-2" {
		t.Errorf("got UserID %q, want %q", u.UserID, "user-caller-2")
	}
}

func TestResolvedModelInvoker_KeepsPinnedAttribution(t *testing.T) {
	driver := &streamingStubDriver{}
	modelName := "claude-3-5-sonnet"
	pinnedInfo := &models.ModelInfo{
		Name:          modelName,
		ProviderName:  "anthropic",
		InstanceID:    "inst-pinned",
		TenantID:      "tenant-pinned-owner",
		IsSavedConfig: true,
	}
	cm := models.NewChatModelWithInfo(driver, &modelName, &models.APIConfig{}, pinnedInfo, "")
	invoker := NewResolvedInvoker(cm)

	ctx := permission.WithIdentity(t.Context(), "user-caller", "tenant-caller")
	spoofedInfo := &models.ModelInfo{
		Name:          modelName,
		ProviderName:  "openai",
		InstanceID:    "inst-spoofed",
		TenantID:      "tenant-spoofed-owner",
		IsSavedConfig: true,
	}
	req := ChatInvokeRequest{
		ModelName: modelName,
		ModelInfo: spoofedInfo,
		Messages:  []schema.Message{{Role: schema.User, Content: "test"}},
	}

	_, err := invoker.Invoke(ctx, nil, req)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	if driver.capturedUsage == nil {
		t.Fatal("driver received nil ModelUsage")
	}
	u := driver.capturedUsage
	if u.TenantID != "tenant-pinned-owner" {
		t.Errorf("got TenantID %q, want pinned %q", u.TenantID, "tenant-pinned-owner")
	}
	if u.InstanceID != "inst-pinned" {
		t.Errorf("got InstanceID %q, want pinned %q", u.InstanceID, "inst-pinned")
	}
	if u.ProviderName != "anthropic" {
		t.Errorf("got ProviderName %q, want pinned %q", u.ProviderName, "anthropic")
	}
}

func TestLLM_Invoke_StructuredOutputRetry_PreservesModelInfo(t *testing.T) {
	db := setupComponentTestDB(t)
	pushComponentDB(t, db)

	if err := db.Create(&entity.TenantModelProvider{
		ID:           "provider-struct",
		UserID:       "tenant-struct",
		TenantID:     "tenant-struct",
		ProviderName: "DeepSeek",
	}).Error; err != nil {
		t.Fatalf("create provider: %v", err)
	}
	if err := db.Create(&entity.TenantModelInstance{
		ID:           "instance-struct",
		ProviderID:   "provider-struct",
		InstanceName: "prod",
		APIKey:       "inst-key",
		Status:       "active",
	}).Error; err != nil {
		t.Fatalf("create instance: %v", err)
	}
	modelID := "4d2d824e7e5d11f1a845455b140cef91"
	if err := db.Create(&entity.TenantModel{
		ID:         modelID,
		ProviderID: "provider-struct",
		InstanceID: "instance-struct",
		ModelName:  "deepseek-chat",
		ModelType:  int(entity.ModelTypeChat),
		Status:     "active",
	}).Error; err != nil {
		t.Fatalf("create model: %v", err)
	}

	stub := &stubInvoker{
		responses: []*ChatInvokeResponse{
			{Content: "not json", Model: "deepseek-chat", Stopped: true},
			{Content: `{"summary": "valid json"}`, Model: "deepseek-chat", Stopped: true},
		},
	}
	withStubInvoker(t, stub)

	c := NewLLMComponent(LLMParam{ModelID: modelID})
	out, err := c.Invoke(stateWithTenant("tenant-struct"), db, map[string]any{
		"user_prompt":      "please summarize",
		"output_structure": map[string]any{"summary": "string"},
	})
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	if len(stub.capturedCalls) != 2 {
		t.Fatalf("expected 2 invoker calls (initial + retry), got %d", len(stub.capturedCalls))
	}
	// Verify first call received resolved ModelInfo
	firstInfo := stub.capturedCalls[0].ModelInfo
	if firstInfo == nil {
		t.Fatal("first call missing ModelInfo")
	}
	if firstInfo.InstanceID != "instance-struct" || firstInfo.TenantID != "tenant-struct" {
		t.Errorf("first call ModelInfo = %+v, want instance-struct/tenant-struct", firstInfo)
	}
	// Verify second call (retry) ALSO preserved ModelInfo
	retryInfo := stub.capturedCalls[1].ModelInfo
	if retryInfo == nil {
		t.Fatal("retry call missing ModelInfo; attribution dropped during structured output retry")
	}
	if retryInfo.InstanceID != "instance-struct" || retryInfo.TenantID != "tenant-struct" {
		t.Errorf("retry call ModelInfo = %+v, want instance-struct/tenant-struct", retryInfo)
	}
	structured, ok := out["structured"].(map[string]any)
	if !ok {
		t.Fatalf("expected structured output in out: %+v", out)
	}
	if structured["summary"] != "valid json" {
		t.Errorf("structured[summary] = %v, want 'valid json'", structured["summary"])
	}
}
