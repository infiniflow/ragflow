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

func installRewriteChatResolver(t *testing.T, chat *rewriteChatStub) {
	t.Helper()
	kccommon.SetDepsResolver(func(context.Context, string, string, string) (kccommon.Deps, error) {
		return kccommon.Deps{
			Chat:            chat,
			ModelContextLen: 8192, ModelMaxOutput: 1024,
		}, nil
	})
	t.Cleanup(func() { kccommon.SetDepsResolver(nil) })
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

func TestRewriteMergedWikiPagesPropagatesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	chat := &rewriteChatStub{onCall: cancel, err: context.Canceled}
	installRewriteChatResolver(t, chat)
	consumer := &Consumer{}
	if _, err := consumer.mergeWikiProductsBySlug(ctx, "tenant-1", "kb-1", rewriteMergePages()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled merge error = %v, want context.Canceled", err)
	}
}
