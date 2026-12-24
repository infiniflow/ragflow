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

package knowledge_compile

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

type rewriteChatStub struct {
	mu      sync.Mutex
	calls   int
	content string
	onCall  func()
	err     error
}

func (s *rewriteChatStub) Chat(ctx context.Context, _ kccommon.ChatRequest) (*kccommon.ChatResponse, error) {
	s.mu.Lock()
	s.calls++
	onCall := s.onCall
	content := s.content
	err := s.err
	s.mu.Unlock()
	if onCall != nil {
		onCall()
	}
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return &kccommon.ChatResponse{Content: content}, nil
}

func (s *rewriteChatStub) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func rewriteMergeFixture(t *testing.T) (*wikiMapStoreEngine, *rewriteChatStub) {
	t.Helper()
	engine := &wikiMapStoreEngine{rows: map[string]map[string]interface{}{}}
	chat := &rewriteChatStub{content: "# Rewritten\n\nMerged by cache.\n"}
	kccommon.SetDepsResolver(func(context.Context, string, string, string) (kccommon.Deps, error) {
		return kccommon.Deps{Chat: chat, ModelContextLen: 8192, ModelMaxOutput: 1024}, nil
	})
	t.Cleanup(func() { kccommon.SetDepsResolver(nil) })
	return engine, chat
}

func rewriteMergePages() []kccommon.Product {
	page := func(id, content string) kccommon.Product {
		return kccommon.Product{
			ID: id, DocID: id, Variant: kccommon.VariantWiki, Content: content,
			Meta: map[string]any{"kind": "page", "page_type": "entity", "slug": "entity/alpha", "title": "Alpha"},
		}
	}
	return []kccommon.Product{
		page("doc-1", "# One\n\nleft"),
		page("doc-2", "# Two\n\nright"),
	}
}

func TestMergeWikiProductsBySlugCachesPageRewrite(t *testing.T) {
	engine, chat := rewriteMergeFixture(t)
	consumer := &Consumer{docEngine: engine}
	merged, err := consumer.mergeWikiProductsBySlug(t.Context(), "tenant-1", "kb-1", rewriteMergePages())
	if err != nil {
		t.Fatalf("first mergeWikiProductsBySlug: %v", err)
	}
	if chat.callCount() != 1 || len(merged) != 1 || !strings.Contains(merged[0].Content, "Merged by cache") {
		t.Fatalf("first merge calls=%d content=%q", chat.callCount(), merged[0].Content)
	}
	cacheRows := 0
	for _, row := range engine.rows {
		if mapStoreString(row["type_kwd"]) == wikiRewriteResultCompileKWD {
			cacheRows++
		}
	}
	if cacheRows != 1 {
		t.Fatalf("rewrite cache rows = %d, want 1", cacheRows)
	}

	cachedConsumer := &Consumer{docEngine: engine}
	cachedChat := &rewriteChatStub{onCall: func() { t.Fatal("cached rewrite must not call the LLM again") }}
	kccommon.SetDepsResolver(func(context.Context, string, string, string) (kccommon.Deps, error) {
		return kccommon.Deps{Chat: cachedChat, ModelContextLen: 8192, ModelMaxOutput: 1024}, nil
	})
	second, err := cachedConsumer.mergeWikiProductsBySlug(t.Context(), "tenant-1", "kb-1", rewriteMergePages())
	if err != nil {
		t.Fatalf("cached mergeWikiProductsBySlug: %v", err)
	}
	if cachedChat.callCount() != 0 {
		t.Fatalf("cached merge LLM calls = %d, want 0", cachedChat.callCount())
	}
	if len(second) != 1 || second[0].Content != merged[0].Content {
		t.Fatalf("cached merge content = %q, want %q", second[0].Content, merged[0].Content)
	}
}

func TestMergeWikiProductsBySlugResumesRewriteAfterCancellation(t *testing.T) {
	engine, chat := rewriteMergeFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	chat.onCall = cancel
	chat.err = context.Canceled
	consumer := &Consumer{docEngine: engine}
	if _, err := consumer.mergeWikiProductsBySlug(ctx, "tenant-1", "kb-1", rewriteMergePages()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled merge error = %v, want context.Canceled", err)
	}
	if len(engine.inserted) != 0 {
		t.Fatalf("cancelled rewrite cached %d rows, want 0", len(engine.inserted))
	}

	retryChat := &rewriteChatStub{content: "# Rewritten\n\nAfter retry.\n"}
	kccommon.SetDepsResolver(func(context.Context, string, string, string) (kccommon.Deps, error) {
		return kccommon.Deps{Chat: retryChat, ModelContextLen: 8192, ModelMaxOutput: 1024}, nil
	})
	merged, err := (&Consumer{docEngine: engine}).mergeWikiProductsBySlug(t.Context(), "tenant-1", "kb-1", rewriteMergePages())
	if err != nil {
		t.Fatalf("retry mergeWikiProductsBySlug: %v", err)
	}
	if retryChat.callCount() != 1 || len(merged) != 1 || !strings.Contains(merged[0].Content, "After retry") {
		t.Fatalf("retry merge calls=%d content=%q", retryChat.callCount(), merged[0].Content)
	}
}
