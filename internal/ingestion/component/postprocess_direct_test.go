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

package component

import (
	"context"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/tokenizer"
)

// directTestChat captures what the chat invoker received, so the tests can
// prove tenant/model/params were resolved from the explicit request and NOT
// from a CanvasState attached to the context.
type directTestChat struct {
	contents []string
	models   []string
}

func (d *directTestChat) Chat(_ context.Context, req extractorChatRequest) (*extractorChatResponse, error) {
	d.models = append(d.models, req.ModelName)
	if len(req.Messages) > 0 {
		last := req.Messages[len(req.Messages)-1].Content
		d.contents = append(d.contents, last)
	}
	return &extractorChatResponse{Content: "direct-keyword"}, nil
}

// TestRunPostChunkDirect_ExtractorUsesExplicitParams is the adversarial test
// for B1: the Extractor must resolve its LLM target from the explicit
// TenantID/LLMID in the request, with NO CanvasState in the context. A wrong
// implementation that reads tenant from ctx (the old Invoke path) would get an
// empty tenant and never reach the chat invoker — this test would fail.
func TestRunPostChunkDirect_ExtractorUsesExplicitParams(t *testing.T) {
	chat := &directTestChat{}
	prevInvoker := defaultExtractorChatInvoker
	defaultExtractorChatInvoker = chat
	t.Cleanup(func() { defaultExtractorChatInvoker = prevInvoker })

	// Explicit resolver keyed by the tenant/model pair passed in the request;
	// no CanvasState, no DB-backed tenant lookup.
	prevOverride := extractorChatTargetResolverOverride
	extractorChatTargetResolverOverride = func(llmID string) (string, string, string, string, bool) {
		if llmID != "explicit-llm" {
			return "", "", "", "", false
		}
		return "test", "explicit-model@test", "", "", true
	}
	t.Cleanup(func() { extractorChatTargetResolverOverride = prevOverride })

	ctx := context.Background() // deliberately NO CanvasState
	chunks := []map[string]any{{"id": "c1", "text": "the chunk body"}}
	out, err := RunPostChunkDirect(ctx, PostChunkDirectRequest{
		TenantID: "tenant-explicit",
		LLMID:    "explicit-llm",
		Lang:     "English",
		ExtractorParams: map[string]any{
			"keywords": map[string]any{"top_n": 3, "enabled": true},
		},
		Chunks: chunks,
	})
	if err != nil {
		t.Fatalf("RunPostChunkDirect: %v", err)
	}
	if len(chat.models) == 0 {
		t.Fatal("chat invoker never called — Extractor did not resolve from explicit params")
	}
	if chat.models[0] != "explicit-model@test" {
		t.Fatalf("chat model = %q, want explicit-model@test", chat.models[0])
	}
	got, ok := out["chunks"].([]map[string]any)
	if !ok || len(got) != 1 {
		t.Fatalf("chunks = %T %v, want 1 chunk", out["chunks"], out["chunks"])
	}
	kwds, ok := got[0]["important_kwd"].([]string)
	if !ok || len(kwds) == 0 {
		t.Fatalf("important_kwd = %T %v, want extracted keywords", got[0]["important_kwd"], got[0]["important_kwd"])
	}
}

// TestRunPostChunkDirect_NoExtractorParam_SkipsLLM is the adversarial fixture
// for "no progress/warmup + no extractor when disabled": with no keyword/question
// config, the chat invoker must not be called at all.
func TestRunPostChunkDirect_NoExtractorParam_SkipsLLM(t *testing.T) {
	chat := &directTestChat{}
	prevInvoker := defaultExtractorChatInvoker
	defaultExtractorChatInvoker = chat
	t.Cleanup(func() { defaultExtractorChatInvoker = prevInvoker })

	_, err := RunPostChunkDirect(context.Background(), PostChunkDirectRequest{
		DB:              openDispatchModelTestDB(t),
		TenantID:        "tenant-explicit",
		LLMID:           "explicit-llm",
		Lang:            "English",
		ExtractorParams: map[string]any{}, // all extraction disabled
		Chunks:          []map[string]any{{"id": "c1", "text": "body"}},
	})
	if err != nil {
		t.Fatalf("RunPostChunkDirect: %v", err)
	}
	if len(chat.models) != 0 {
		t.Fatalf("chat called %d times with no extraction enabled", len(chat.models))
	}
}

// TestRunPostChunkDirect_EmptyChunks verifies the empty-input corner case:
// no model resolution, no chat, empty chunks returned.
func TestRunPostChunkDirect_EmptyChunks(t *testing.T) {
	chat := &directTestChat{}
	prevInvoker := defaultExtractorChatInvoker
	defaultExtractorChatInvoker = chat
	t.Cleanup(func() { defaultExtractorChatInvoker = prevInvoker })

	out, err := RunPostChunkDirect(context.Background(), PostChunkDirectRequest{
		TenantID: "t", LLMID: "llm", Lang: "English",
		ExtractorParams: map[string]any{"keywords": map[string]any{"enabled": true, "top_n": 3}},
		Chunks:          nil,
	})
	if err != nil {
		t.Fatalf("RunPostChunkDirect: %v", err)
	}
	if len(chat.models) != 0 {
		t.Fatalf("chat called %d times with no chunks", len(chat.models))
	}
	if got, ok := out["chunks"].([]map[string]any); !ok || len(got) != 0 {
		t.Fatalf("chunks = %T %v, want empty", out["chunks"], out["chunks"])
	}
}

// TestRunPostChunkDirect_SummaryEnablesQuestions verifies the coupled-field
// case: enabling summary+questions makes two distinct LLM calls, both using
// the explicit model — the extractor chain runs in full without Invoke.
func TestRunPostChunkDirect_SummaryEnablesQuestions(t *testing.T) {
	chat := &directTestChat{}
	prevInvoker := defaultExtractorChatInvoker
	defaultExtractorChatInvoker = chat
	t.Cleanup(func() { defaultExtractorChatInvoker = prevInvoker })

	prevOverride := extractorChatTargetResolverOverride
	extractorChatTargetResolverOverride = func(llmID string) (string, string, string, string, bool) {
		if llmID != "explicit-llm" {
			return "", "", "", "", false
		}
		return "test", "explicit-model@test", "", "", true
	}
	t.Cleanup(func() { extractorChatTargetResolverOverride = prevOverride })

	_, err := RunPostChunkDirect(context.Background(), PostChunkDirectRequest{
		TenantID: "tenant-explicit", LLMID: "explicit-llm", Lang: "English",
		ExtractorParams: map[string]any{
			"questions": map[string]any{"enabled": true, "top_n": 2},
			"summary":   map[string]any{"enabled": true},
		},
		Chunks: []map[string]any{{"id": "c1", "text": strings.Repeat("body ", 20)}},
	})
	if err != nil {
		t.Fatalf("RunPostChunkDirect: %v", err)
	}
	if len(chat.models) < 2 {
		t.Fatalf("chat calls = %d, want >=2 (questions + summary), got prompts=%v", len(chat.models), chat.contents)
	}
}

// TestRunPostChunkDirect_ResolvesModelFromDB is the adversarial fixture for the
// nil-db bug: with NO target-resolver override, the Extractor must resolve the
// tenant's chat model from the DB passed in the request. A wrong implementation
// that hardcodes nil db would fail to resolve (or panic). This proves the DB is
// threaded through the direct executor into model resolution.
func TestRunPostChunkDirect_ResolvesModelFromDB(t *testing.T) {
	// No override — resolution must go through the real DB-backed path.
	prevOverride := extractorChatTargetResolverOverride
	extractorChatTargetResolverOverride = nil
	t.Cleanup(func() { extractorChatTargetResolverOverride = prevOverride })

	chat := &directTestChat{}
	prevInvoker := defaultExtractorChatInvoker
	defaultExtractorChatInvoker = chat
	t.Cleanup(func() { defaultExtractorChatInvoker = prevInvoker })

	db := openDispatchModelTestDB(t)
	for _, row := range []interface{}{
		&entity.TenantModelProvider{ID: "provider-openai", UserID: "tenant-1", TenantID: "tenant-1", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-default", ProviderID: "provider-openai", InstanceName: "default", APIKey: `{"OPENAI_API_KEY":"sk-test"}`, Status: "active", Extra: `{}`},
		&entity.TenantModel{ID: "model-1", ProviderID: "provider-openai", InstanceID: "instance-default", ModelName: "gpt-4o", ModelType: int(entity.ModelTypeChat), Status: "active"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	_, err := RunPostChunkDirect(context.Background(), PostChunkDirectRequest{
		DB:       db,
		TenantID: "tenant-1",
		LLMID:    "model-1", // bare tenant model id -> needs DB lookup
		Lang:     "English",
		ExtractorParams: map[string]any{
			"keywords": map[string]any{"enabled": true, "top_n": 3},
		},
		Chunks: []map[string]any{{"id": "c1", "text": "chunk body"}},
	})
	if err != nil {
		t.Fatalf("RunPostChunkDirect: %v", err)
	}
	if len(chat.models) == 0 {
		t.Fatal("chat invoker never called — model was not resolved from DB")
	}
	if chat.models[0] != "gpt-4o" {
		t.Fatalf("resolved model = %q, want gpt-4o (from DB)", chat.models[0])
	}
}

// TestRunPostChunkDirect_RunsTagsPhase pins finding #2: the direct executor
// must run the SAME Extractor as the ingestion canvas, including the Tags
// phase that the hand-rolled phase list omitted. With a tag source that
// deterministically matches the chunk text, tag_feas must be produced.
func TestRunPostChunkDirect_RunsTagsPhase(t *testing.T) {
	tokenizer.SetEngineType("infinity")
	t.Cleanup(func() { tokenizer.SetEngineType("") })

	db := withFileComponentTestDB(t)
	ms := withMemoryStorage(t)
	pushExtractorTagChatStub(t, nil)
	pushExtractorTagTargetResolverStub(t)

	const (
		tenantID = "tenant-tags"
		fileID   = "tag-file-direct"
		bucket   = "kb-tags"
		location = "tags/tags.csv"
	)
	csv := []byte("\"retrieval augmented generation vector search database\",\"RAG,Search\"\n")
	loc := location
	if err := db.Create(&entity.File{
		ID: fileID, ParentID: bucket, TenantID: tenantID, CreatedBy: tenantID,
		Name: "tags.csv", Type: "doc", Location: &loc,
	}).Error; err != nil {
		t.Fatalf("seed file row: %v", err)
	}
	if err := ms.Put(t.Context(), bucket, location, csv); err != nil {
		t.Fatalf("seed storage: %v", err)
	}

	chunks := []map[string]any{{
		"id":   "c1",
		"text": "retrieval augmented generation system with vector search database",
	}}
	out, err := RunPostChunkDirect(t.Context(), PostChunkDirectRequest{
		DB:       db,
		TenantID: tenantID,
		LLMID:    "test@test",
		Lang:     "English",
		ExtractorParams: map[string]any{
			"tags": map[string]any{
				"enabled":     true,
				"top_n":       3,
				"tag_file_id": fileID,
			},
		},
		Chunks: chunks,
	})
	if err != nil {
		t.Fatalf("RunPostChunkDirect: %v", err)
	}
	got, ok := out["chunks"].([]map[string]any)
	if !ok || len(got) != 1 {
		t.Fatalf("chunks = %T %v, want 1 chunk", out["chunks"], out["chunks"])
	}
	feas, ok := got[0][common.TAG_FLD].(OrderedTagWeights)
	if !ok || len(feas) == 0 {
		t.Fatalf("tag_feas = %T %v, want the Tags phase to populate it", got[0][common.TAG_FLD], got[0][common.TAG_FLD])
	}
}
