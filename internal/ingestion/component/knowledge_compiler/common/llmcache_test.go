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

package common

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"ragflow/internal/ingestion/llmcache"
)

type llmCacheChatStub struct {
	mu       sync.Mutex
	calls    int
	requests []ChatRequest
	reply    func(ChatRequest) (string, error)
}

func (s *llmCacheChatStub) Chat(_ context.Context, req ChatRequest) (*ChatResponse, error) {
	s.mu.Lock()
	s.calls++
	s.requests = append(s.requests, req)
	s.mu.Unlock()
	if s.reply != nil {
		content, err := s.reply(req)
		if err != nil {
			return nil, err
		}
		return &ChatResponse{Content: content}, nil
	}
	return &ChatResponse{Content: "reply:" + req.UserPrompt}, nil
}

func (s *llmCacheChatStub) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func newTestLLMCache(t *testing.T) *llmcache.Cache {
	t.Helper()
	cache := llmcache.New(llmcache.NewMemoryBackend(), llmcache.WithTTL(time.Hour))
	if cache == nil {
		t.Fatal("llmcache.New returned nil")
	}
	return cache
}

func TestWithLLMCacheReplaysRawResponse(t *testing.T) {
	cache := newTestLLMCache(t)
	stub := &llmCacheChatStub{}
	invoker := WithLLMCache(stub, cache, LLMCacheScope{TenantID: "t1", ModelIdentity: "m1"})
	req := ChatRequest{LLMID: "llm-1", SystemPrompt: "sys", UserPrompt: "user"}
	first, err := invoker.Chat(t.Context(), req)
	if err != nil || first.Content != "reply:user" || stub.callCount() != 1 {
		t.Fatalf("first = (%v, %v) calls=%d", first, err, stub.callCount())
	}
	second, err := invoker.Chat(t.Context(), req)
	if err != nil || second.Content != first.Content || stub.callCount() != 1 {
		t.Fatalf("second = (%v, %v) calls=%d", second, err, stub.callCount())
	}
}

func TestWithLLMCacheSkipsInvalidJSONAndErrorReplies(t *testing.T) {
	cache := newTestLLMCache(t)
	calls := 0
	stub := &llmCacheChatStub{reply: func(ChatRequest) (string, error) {
		calls++
		switch calls {
		case 1:
			return "not json", nil
		case 2:
			return "**ERROR**", nil
		default:
			return `{"ok":true}`, nil
		}
	}}
	invoker := WithLLMCache(stub, cache, LLMCacheScope{TenantID: "t1", ModelIdentity: "m1"})
	req := ChatRequest{LLMID: "llm-1", SystemPrompt: "sys", UserPrompt: "json", JSONMode: true}
	for i := 0; i < 2; i++ {
		resp, err := invoker.Chat(t.Context(), req)
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if resp.Content == "" {
			t.Fatalf("call %d returned empty content", i)
		}
	}
	if calls != 2 {
		t.Fatalf("uncacheable responses were cached; calls=%d want 2", calls)
	}
	resp, err := invoker.Chat(t.Context(), req)
	if err != nil || resp.Content != `{"ok":true}` || calls != 3 {
		t.Fatalf("valid response = (%v, %v) calls=%d", resp, err, calls)
	}
	if resp, err := invoker.Chat(t.Context(), req); err != nil || resp.Content != `{"ok":true}` || calls != 3 {
		t.Fatalf("cached response = (%v, %v) calls=%d", resp, err, calls)
	}
}

func TestWithLLMCacheGenJSONOrArrayCachesArray(t *testing.T) {
	cache := newTestLLMCache(t)
	stub := &llmCacheChatStub{reply: func(ChatRequest) (string, error) {
		return `[{"id":"1"}]`, nil
	}}
	invoker := WithLLMCache(stub, cache, LLMCacheScope{TenantID: "t1", ModelIdentity: "m1"})
	req := ChatRequest{LLMID: "llm-1", SystemPrompt: "sys", UserPrompt: "array"}
	first, err := GenJSONOrArray(t.Context(), invoker, req)
	if err != nil || len(first["items"].([]any)) != 1 || stub.callCount() != 1 {
		t.Fatalf("first GenJSONOrArray = (%v, %v) calls=%d", first, err, stub.callCount())
	}
	second, err := GenJSONOrArray(t.Context(), invoker, req)
	if err != nil || stub.callCount() != 1 || len(second["items"].([]any)) != 1 {
		t.Fatalf("second GenJSONOrArray = (%v, %v) calls=%d", second, err, stub.callCount())
	}
}

func TestWithLLMCacheResumesCompletedPromptSequence(t *testing.T) {
	cache := newTestLLMCache(t)
	stub := &llmCacheChatStub{}
	scope := LLMCacheScope{TenantID: "t1", ModelIdentity: "m1"}
	first := WithLLMCache(stub, cache, scope)
	reqs := []ChatRequest{
		{LLMID: "llm-1", SystemPrompt: "sys", UserPrompt: "round-1"},
		{LLMID: "llm-1", SystemPrompt: "sys", UserPrompt: "round-2"},
	}
	for _, req := range reqs {
		if _, err := first.Chat(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}
	if stub.callCount() != 2 {
		t.Fatalf("first sequence calls = %d, want 2", stub.callCount())
	}
	replay := WithLLMCache(stub, cache, scope)
	for _, req := range reqs {
		if _, err := replay.Chat(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}
	if stub.callCount() != 2 {
		t.Fatalf("replayed sequence called LLM again; calls=%d want 2", stub.callCount())
	}
	temp := 0.9
	changed := ChatRequest{LLMID: "llm-1", SystemPrompt: "sys", UserPrompt: "round-1", Temperature: &temp}
	if _, err := replay.Chat(t.Context(), changed); err != nil {
		t.Fatal(err)
	}
	if stub.callCount() != 3 {
		t.Fatalf("changed settings reused old response; calls=%d want 3", stub.callCount())
	}
}

func TestWithLLMCacheChatSettingsParticipateInKey(t *testing.T) {
	cache := newTestLLMCache(t)
	stub := &llmCacheChatStub{}
	scope := LLMCacheScope{TenantID: "t1", ModelIdentity: "m1"}
	req := ChatRequest{LLMID: "llm-1", SystemPrompt: "sys", UserPrompt: "same"}
	t1, t2 := 0.1, 0.7
	for _, temp := range []*float64{&t1, &t2} {
		invoker := WithChatSettings(WithLLMCache(stub, cache, scope), ChatSettings{Temperature: temp})
		if _, err := invoker.Chat(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}
	if stub.callCount() != 2 {
		t.Fatalf("temperature overrides shared cache key; calls=%d want 2", stub.callCount())
	}
}

func TestWithLLMCacheDoesNotCacheErrors(t *testing.T) {
	cache := newTestLLMCache(t)
	stub := &llmCacheChatStub{reply: func(ChatRequest) (string, error) {
		return "", errors.New("provider down")
	}}
	invoker := WithLLMCache(stub, cache, LLMCacheScope{TenantID: "t1", ModelIdentity: "m1"})
	req := ChatRequest{LLMID: "llm-1", SystemPrompt: "sys", UserPrompt: "fail"}
	for i := 0; i < 2; i++ {
		if _, err := invoker.Chat(t.Context(), req); err == nil {
			t.Fatal("expected error")
		}
	}
	if stub.callCount() != 2 {
		t.Fatalf("failed call was cached; calls=%d want 2", stub.callCount())
	}
}
