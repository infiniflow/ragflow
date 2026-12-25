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

package structure

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

type testMapStore struct {
	mu     sync.Mutex
	values map[string]string
}

func (s *testMapStore) Get(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.values[key], nil
}
func (s *testMapStore) Set(_ context.Context, key, value string, _ time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[key] = value
	return true
}

type failSecondWindowChat struct {
	inner *graphChat
	fail  bool
}

func (c *failSecondWindowChat) Chat(ctx context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	if c.fail && strings.Contains(req.UserPrompt, "Beta related to Gamma") {
		return nil, errors.New("injected interruption")
	}
	return c.inner.Chat(ctx, req)
}

func TestMemoryMapCheckpointRestoresBeforeOrderedDedup(t *testing.T) {
	store := &testMapStore{values: map[string]string{}}
	chat := &failSecondWindowChat{inner: &graphChat{}, fail: true}
	deps := common.Deps{Chat: chat, Embed: hashEmbedder{dim: 16}, TenantID: "t1", DatasetID: "d1", MapCheckpoints: store}
	param := testParam()
	param.ChunksPerBatch = 1
	inputs := common.Inputs{DocID: "doc1", Chunks: []common.Chunk{{ID: "c1", Text: "Alpha is a Beta."}, {ID: "c2", Text: "Beta related to Gamma."}}, VariantSpecific: map[string]any{"parser_config": graphParserConfig()}}
	if _, err := Run(context.Background(), deps, param, inputs); err == nil {
		t.Fatal("expected interrupted second batch")
	}
	if len(store.values) != 1 {
		t.Fatalf("saved batches = %d; want 1", len(store.values))
	}
	firstWindowNodeCalls := chat.inner.nodeCalls
	chat.fail = false
	restored, err := Run(context.Background(), deps, param, inputs)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if chat.inner.nodeCalls != firstWindowNodeCalls+1 {
		t.Fatalf("expected one new node extraction, got %d", chat.inner.nodeCalls-firstWindowNodeCalls)
	}
	plainDeps := common.Deps{Chat: &graphChat{}, Embed: hashEmbedder{dim: 16}, TenantID: "t1", DatasetID: "d1"}
	plain, err := Run(context.Background(), plainDeps, param, inputs)
	if err != nil {
		t.Fatalf("uninterrupted: %v", err)
	}
	if !reflect.DeepEqual(restored.Products, plain.Products) || restored.DuplicatesDropped != plain.DuplicatesDropped {
		t.Fatal("resumed products differ from uninterrupted ordered dedup")
	}
	deps.MapCheckpointAttempt = 1
	before := chat.inner.nodeCalls
	if _, err := Run(context.Background(), deps, param, inputs); err != nil {
		t.Fatalf("fresh empty-result retry: %v", err)
	}
	if chat.inner.nodeCalls != before+2 {
		t.Fatalf("empty-result retry reused cached batches: got %d node calls", chat.inner.nodeCalls-before)
	}
}

func TestMemoryMapCheckpointFingerprintInvalidatesChangedInputs(t *testing.T) {
	store := &testMapStore{values: map[string]string{}}
	deps := common.Deps{TenantID: "tenant", DatasetID: "memory", MapCheckpoints: store, ModelContextLen: 8192}
	cfg := CompileConfig{LLMID: "model-a", DocID: "task-a", ParserConfig: map[string]any{"instruction": "original"}}
	key := func(d common.Deps, c CompileConfig, prompt, text string) string {
		t.Helper()
		k, err := memoryBatchCheckpointKey(d, c, prompt, "edge", "strict", text, []string{"window-1"})
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	original := key(deps, cfg, "prompt", "window")
	if original != key(deps, cfg, "prompt", "window") {
		t.Fatal("same inputs produced different keys")
	}
	changedModel := cfg
	changedModel.LLMID = "model-b"
	changedDoc := cfg
	changedDoc.DocID = "task-b"
	changedAttempt := deps
	changedAttempt.MapCheckpointAttempt = 1
	for _, candidate := range []string{key(deps, changedModel, "prompt", "window"), key(deps, changedDoc, "prompt", "window"), key(changedAttempt, cfg, "prompt", "window"), key(deps, cfg, "new prompt", "window"), key(deps, cfg, "prompt", "new window")} {
		if candidate == original {
			t.Fatal("changed input reused the original checkpoint")
		}
	}
}
