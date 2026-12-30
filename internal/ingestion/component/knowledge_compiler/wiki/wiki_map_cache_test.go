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

package wiki

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

type memoryWikiMapVersionStore struct {
	mu       sync.Mutex
	payloads map[string][]byte
	chunkIDs map[string]string
}

func (s *memoryWikiMapVersionStore) GetWikiMapVersions(_ context.Context, _, _ string, keys []string) (map[string][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string][]byte, len(keys))
	for _, key := range keys {
		if payload, ok := s.payloads[key]; ok {
			out[key] = append([]byte(nil), payload...)
		}
	}
	return out, nil
}

func (s *memoryWikiMapVersionStore) PutWikiMapVersions(_ context.Context, versions []common.WikiMapVersion) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.payloads == nil {
		s.payloads = map[string][]byte{}
	}
	if s.chunkIDs == nil {
		s.chunkIDs = map[string]string{}
	}
	for _, version := range versions {
		if _, exists := s.payloads[version.Key]; !exists {
			s.payloads[version.Key] = append([]byte(nil), version.Payload...)
			s.chunkIDs[version.Key] = version.ChunkID
		}
	}
	return nil
}

func (s *memoryWikiMapVersionStore) countChunkVersions() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for key := range s.payloads {
		if id := s.chunkIDs[key]; id != "" && !strings.Contains(id, ":") {
			n++
		}
	}
	return n
}

type countingWikiMapChat struct {
	mu    sync.Mutex
	calls int
}

type claimRequestChat struct {
	countingWikiMapChat
	requests []common.ChatRequest
}

type claimGuidanceCacheStore struct {
	memoryWikiMapVersionStore
	activeStates map[string][]byte
	activeReads  []string
}

func (s *claimGuidanceCacheStore) GetWikiMapActiveState(_ context.Context, tenantID, datasetID, key string) ([]byte, error) {
	if tenantID != "tenant-1" || datasetID != "kb-1" {
		return nil, fmt.Errorf("unexpected active-state scope: %s/%s", tenantID, datasetID)
	}
	s.activeReads = append(s.activeReads, key)
	return s.activeStates[key], nil
}

func (s *claimGuidanceCacheStore) PutWikiMapActiveState(_ context.Context, state common.WikiMapActiveState) error {
	if state.TenantID != "tenant-1" || state.DatasetID != "kb-1" || state.DocumentID != "doc-1" {
		return fmt.Errorf("unexpected active-state scope: %s/%s/%s", state.TenantID, state.DatasetID, state.DocumentID)
	}
	s.activeStates[state.Key] = append([]byte(nil), state.Payload...)
	return nil
}

func (c *claimRequestChat) Chat(ctx context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	c.requests = append(c.requests, req)
	return c.countingWikiMapChat.Chat(ctx, req)
}

// Cache fixtures predate the explicit chat-settings version. Their MAP rows
// must be refreshed once because generation settings are unknown. Active-state
// scoping still changes only when the saved guidance rendering changes.
func TestVersionedMapRefreshesSavedGuidance(t *testing.T) {
	for _, tc := range []struct {
		name      string
		language  string
		config    map[string]any
		oldKey    string
		oldActive string
		newActive bool
		guidance  []string
	}{
		{
			name: "canonical claim guidance", guidance: []string{"Extract audited financial claims.", "Use legal entity names."},
			config: map[string]any{"claim": map[string]any{"fields": []any{map[string]any{
				"statement": "Extract audited financial claims.", "subject": "Use legal entity names.",
			}}}},
			oldKey: "9c642c4dc3c80dca321f0d9e0bf3d73ada735e1d73e3f12a6031182b77e22aa9", newActive: true,
			oldActive: "e483b7cc26f82581f10a6a7d9b789cfd92d0718f236b0edb06a77fd090c2a6cb",
		},
		{
			name: "no claim guidance", config: map[string]any{},
			oldKey:    "e1a30f6aa9da75ae27839f4b561326cc5751c7bcb3e26c5997081ecc45ea673e",
			oldActive: "2452ff89474f54b2b0fc137cba1e958fb1c99fb84f32e2a0032c8c4d8470e933",
		},
		{
			name: "empty claim guidance", config: map[string]any{"claim": map[string]any{"fields": []any{}}},
			oldKey:    "4c3e0f2f1926ad93402083427b3c99cc57a293854f2412445f17f7b2e86ee47f",
			oldActive: "bd296f8dfc82e4ce3987c2dbcb48bdf1418506ef553333975cafdea396ce4b8d",
		},
		{
			name:      "entity type guidance",
			config:    map[string]any{"entity": map[string]any{"fields": []any{map[string]any{"type": "sensor", "description": "An installed physical sensor.", "rule": "Keep its exact commissioning identifier."}}}},
			oldKey:    "2aba3689af18d4f2826737da24e496006ff303813bb13379919c9b9f36bcd85e",
			oldActive: "bb279aa92aa9b60d4bd6e3578b7fc8474232b16c18fd501fafeb0722b014d2e0",
			newActive: true,
			guidance:  []string{"sensor", "An installed physical sensor.", "Keep its exact commissioning identifier."},
		},
		{
			name:      "relation type guidance",
			config:    map[string]any{"relation": map[string]any{"fields": []any{map[string]any{"type": "calibrates", "description": "Calibration performed on equipment.", "rule": "Direction is technician to sensor."}}}},
			oldKey:    "4ebf5eb5310d51227137f1260e5178e03cc16ef12655887b8033f362ceebfe3a",
			oldActive: "98d2ab4f5adf878341cf2f4de8f7767f111bd6524a2f5332aad0120128079c2d",
			newActive: true,
			guidance:  []string{"calibrates", "Calibration performed on equipment.", "Direction is technician to sensor."},
		},
		{
			name:      "type without optional guidance",
			config:    map[string]any{"entity": map[string]any{"fields": []any{map[string]any{"type": "sensor", "description": "", "rule": ""}}}},
			oldKey:    "9ae6c8e69518e1f5b12c817ef506167b9b204616db3a04ec8509fb7640646762",
			oldActive: "62abb1a62b7806e0604bfd28c58529ddb3ef04fce7d52289ab2f70ea78f899c5",
			newActive: true,
			guidance:  []string{"sensor"},
		},
		{
			name:      "empty type guidance",
			config:    map[string]any{"entity": map[string]any{"fields": []any{}}, "relation": map[string]any{"fields": []any{}}},
			oldKey:    "c0caf21eea57d8d8d1a3bd85d666c7d040450487aa440998bda60f84e1c50e2f",
			oldActive: "0ac014733e54da6bf33670be9bcbafd1b0f2898b65266bb6b5cb9db27b07e9ee",
			newActive: false,
			guidance:  []string{},
		},
		{
			name:      "blank type retains defaults",
			config:    map[string]any{"entity": map[string]any{"fields": []any{map[string]any{"type": "  ", "description": "ignored", "rule": "ignored"}}}},
			oldKey:    "7fb96c2e0a8534a5adf4f84647b890f612580d69f8ece3a1314ce370b56f0524",
			oldActive: "91d9b232e7b7f6e185289f7b2bc48d5857b573dd1922524256da58e3f36d7674",
			newActive: true,
			guidance:  []string{},
		},
		{
			name:      "combined claim and type guidance",
			config:    map[string]any{"entity": map[string]any{"fields": []any{map[string]any{"type": "sensor", "description": "Installed sensor", "rule": "Keep ID"}}}, "claim": map[string]any{"fields": []any{map[string]any{"statement": "Extract audited financial claims.", "subject": "Use legal entity names."}}}},
			oldKey:    "ab22dc3331a2febbbccc5a84971159d79e5835049e519cdd739377288724cea1",
			oldActive: "21fa972bf5c9c62a220644758767241c194ca88385a94041f4f5b4f40cc93550",
			newActive: true,
			guidance:  []string{"sensor", "Installed sensor", "Keep ID", "Extract audited financial claims.", "Use legal entity names."},
		},
		{
			name: "existing v1 Chinese type guidance", language: "Chinese",
			config: map[string]any{"entity": map[string]any{"fields": []any{map[string]any{"type": "sensor", "description": map[string]any{"zh": "Chinese sensor.", "en": "English sensor."}}}}},
			oldKey: "b104b7f474c8c09cf9f8095bb03176e4bd3bdd2d2959dcf16c06bdf3f27d38fc", oldActive: "4182bced78ac95cf5fe0a5913bd37aa210cd286a3c5ed42dd3c880c7b9200bdd", newActive: true,
			guidance: []string{"Chinese sensor."},
		},
		{
			name: "existing v1 zh type guidance", language: "zh",
			config: map[string]any{"entity": map[string]any{"fields": []any{map[string]any{"type": "sensor", "description": map[string]any{"zh": "Chinese sensor.", "en": "English sensor."}}}}},
			oldKey: "6405d7664430c02c4462a76c52e47b83aa762e6a2a5a2db72bd25887aba46b10", oldActive: "6c26634c23f8c1fdbaa937f3353b2b538fe248ff98c882670a44f1fb5a26aef1", newActive: false,
		},
		{
			name: "existing v1 en type guidance", language: "en",
			config: map[string]any{"entity": map[string]any{"fields": []any{map[string]any{"type": "sensor", "description": map[string]any{"zh": "Chinese sensor.", "en": "English sensor."}}}}},
			oldKey: "e18c502d1791c1a165ae7338a431b0a19da3aee241740e80397d8947329e2893", oldActive: "80f1a1d15b01bae259c0386d5d0f46395aa8722677cdeb09de6435135fc05aa2", newActive: false,
		},
		{
			name: "existing v1 custom-language type guidance", language: "custom-language",
			config: map[string]any{"entity": map[string]any{"fields": []any{map[string]any{"type": "sensor", "description": map[string]any{"zh": "Chinese sensor.", "en": "English sensor."}}}}},
			oldKey: "da72efcb958244bd99dd0a2ce33736381b687d49c390d0135aa3d9433a3a7d17", oldActive: "3beb8f2d2636be76758591d2157344a06632cc47390cb8dc57d93a52e0cee897", newActive: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			language := tc.language
			if language == "" {
				language = "English"
			}
			oldExtract := wikiExtract{Claims: []wikiClaim{{Statement: "cached without guidance", Subject: "Alpha", SourceChunkIDs: []string{"c1"}}}}
			oldPayload, err := json.Marshal(oldExtract)
			if err != nil {
				t.Fatal(err)
			}
			oldActive, err := json.Marshal(wikiMapActiveSnapshot{Chunks: map[string]wikiMapActiveChunk{"c1": {Key: tc.oldKey, Extract: oldExtract}}})
			if err != nil {
				t.Fatal(err)
			}
			store := &claimGuidanceCacheStore{
				memoryWikiMapVersionStore: memoryWikiMapVersionStore{payloads: map[string][]byte{tc.oldKey: oldPayload}},
				activeStates:              map[string][]byte{tc.oldActive: oldActive},
			}
			chat := &claimRequestChat{}
			newPipeline := func() *wikiPipeline {
				return &wikiPipeline{
					ctx: t.Context(), deps: common.Deps{Chat: chat, WikiMapVersions: store},
					param: common.Param{TemplateID: "tpl-claim", Language: language, TemplateConfig: tc.config},
					inputs: common.Inputs{
						Chunks:          []common.Chunk{{ID: "c1", Text: "Alpha exists."}},
						VariantSpecific: map[string]any{"parser_config": tc.config},
					},
					docID: "doc-1", tenantID: "tenant-1", datasetID: "kb-1", llmID: "llm-1",
				}
			}
			first := newPipeline()
			if err := first.runMap(); err != nil {
				t.Fatal(err)
			}
			if len(chat.requests) != 1 {
				t.Fatalf("MAP requests = %d, want 1; legacy cache must refresh", len(chat.requests))
			}
			if len(store.activeReads) != 1 || store.activeReads[0] != first.activeStateKey || !first.mapChanged {
				t.Fatalf("unexpected active-state read/change: keys=%v changed=%t", store.activeReads, first.mapChanged)
			}
			if (first.activeStateKey != tc.oldActive) != tc.newActive {
				t.Fatalf("active-state scope did not follow saved guidance rendering: key=%s old=%s", first.activeStateKey, tc.oldActive)
			}
			for _, guidance := range tc.guidance {
				if !strings.Contains(chat.requests[0].UserPrompt, guidance) {
					t.Errorf("refresh request missing %q", guidance)
				}
			}
			if len(first.mapExtracts) != 1 || len(first.mapExtracts[0].Claims) != 1 || first.mapExtracts[0].Claims[0].Statement != "Alpha exists" {
				t.Fatalf("MAP result did not replace old cached extraction: %#v", first.mapExtracts)
			}
			activePayload, err := json.Marshal(first.nextActiveState)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.PutWikiMapActiveState(t.Context(), common.WikiMapActiveState{
				Key: first.activeStateKey, TenantID: "tenant-1", DatasetID: "kb-1", DocumentID: "doc-1", Payload: activePayload,
			}); err != nil {
				t.Fatal(err)
			}
			second := newPipeline()
			if err := second.runMap(); err != nil {
				t.Fatal(err)
			}
			if len(chat.requests) != 1 || len(store.payloads) != 2 || second.mapChanged || second.activeStateKey != first.activeStateKey {
				t.Fatalf("repeated run did not reuse cache: requests=%d versions=%d", len(chat.requests), len(store.payloads))
			}
		})
	}
}

type staticWikiEmbedder struct{}

func (staticWikiEmbedder) Encode(_ context.Context, texts []string) ([][]float32, error) {
	vectors := make([][]float32, len(texts))
	for i := range texts {
		vectors[i] = []float32{1, 0}
	}
	return vectors, nil
}

func (staticWikiEmbedder) Dimensions() int { return 2 }

func (c *countingWikiMapChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	if strings.Contains(req.SystemPrompt, "knowledge compilation writer") {
		return &common.ChatResponse{Content: "# Alpha\n\nAlpha exists.\n"}, nil
	}
	return &common.ChatResponse{Content: `{
  "entities": [{"name":"Alpha","type":"thing","source_chunk_ids":["c1"]}],
  "concepts": [],
  "claims": [{"statement":"Alpha exists","subject":"Alpha","confidence":"explicit","source_chunk_ids":["c1"]}],
  "relations": [],
  "topics": ["Alpha"]
}`}, nil
}

func (c *countingWikiMapChat) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func TestRunVersionedMapPersistsCompletedBatchBeforeFailure(t *testing.T) {
	store := &memoryWikiMapVersionStore{payloads: map[string][]byte{}}
	chat := &countingWikiMapChat{}
	text := strings.Repeat("fact ", 800)
	inputs := common.Inputs{Chunks: []common.Chunk{
		{ID: "c1", Text: text},
		{ID: "c2", Text: text + "2"},
	}}
	newPipeline := func(submit common.BatchSubmitter) *wikiPipeline {
		return &wikiPipeline{
			ctx: t.Context(),
			deps: common.Deps{
				Chat:            chat,
				Tokenizer:       refineByteTokenizer{},
				BatchSubmitter:  submit,
				WikiMapVersions: store,
			},
			param:     common.Param{TemplateID: "tpl-1", Language: "English", TemplateConfig: map[string]any{"mode": "entity"}},
			inputs:    inputs,
			docID:     "doc-1",
			tenantID:  "tenant-1",
			datasetID: "kb-1",
			llmID:     "llm-1",
		}
	}
	failing := func(_ context.Context, jobs []func() error) error {
		if len(jobs) != 2 {
			return fmt.Errorf("jobs = %d, want 2 MAP batches", len(jobs))
		}
		if err := jobs[0](); err != nil {
			return err
		}
		return errors.New("API request failed with status 429")
	}
	first := newPipeline(failing)
	if err := first.runMap(); err == nil {
		t.Fatal("runMap() succeeded despite failed second batch")
	}
	if got := len(store.payloads); got != 1 {
		t.Fatalf("stored MAP versions after partial failure = %d, want 1", got)
	}
	if got := chat.callCount(); got != 1 {
		t.Fatalf("first run chat calls = %d, want 1", got)
	}

	serial := func(_ context.Context, jobs []func() error) error {
		for _, job := range jobs {
			if err := job(); err != nil {
				return err
			}
		}
		return nil
	}
	second := newPipeline(serial)
	if err := second.runMap(); err != nil {
		t.Fatalf("retry runMap() error = %v", err)
	}
	if got := chat.callCount(); got != 2 {
		t.Fatalf("retry chat calls = %d, want 2 total (only missing chunk re-requested)", got)
	}
	if got := len(store.payloads); got != 2 {
		t.Fatalf("stored MAP versions after retry = %d, want 2", got)
	}
}

func TestRunVersionedMapReusesHistoricalChunkVersion(t *testing.T) {
	store := &memoryWikiMapVersionStore{payloads: map[string][]byte{}}
	chat := &countingWikiMapChat{}
	newPipeline := func(text string) *wikiPipeline {
		return &wikiPipeline{
			ctx:       t.Context(),
			deps:      common.Deps{Chat: chat, WikiMapVersions: store},
			param:     common.Param{TemplateID: "tpl-1", Language: "English", TemplateConfig: map[string]any{"mode": "entity"}},
			inputs:    common.Inputs{Chunks: []common.Chunk{{ID: "c1", Text: text}}},
			docID:     "doc-1",
			tenantID:  "tenant-1",
			datasetID: "kb-1",
			llmID:     "llm-1",
		}
	}

	first := newPipeline("version A")
	if err := first.runMap(); err != nil {
		t.Fatalf("first runMap() error = %v", err)
	}
	if got := chat.callCount(); got != 1 {
		t.Fatalf("first MAP calls = %d, want 1", got)
	}
	if len(first.mapExtracts) != 1 || len(first.mapExtracts[0].Entities) != 1 {
		t.Fatalf("first MAP extracts = %#v", first.mapExtracts)
	}

	second := newPipeline("version B")
	if err := second.runMap(); err != nil {
		t.Fatalf("second runMap() error = %v", err)
	}
	if got := chat.callCount(); got != 2 {
		t.Fatalf("changed-content MAP calls = %d, want 2", got)
	}

	third := newPipeline("version A")
	if err := third.runMap(); err != nil {
		t.Fatalf("third runMap() error = %v", err)
	}
	if got := chat.callCount(); got != 2 {
		t.Fatalf("historical-version MAP calls = %d, want 2", got)
	}
	if len(store.payloads) != 2 {
		t.Fatalf("stored MAP versions = %d, want 2", len(store.payloads))
	}
}

func TestRunWithVersionedMapStoreStillBuildsDocumentPages(t *testing.T) {
	store := &memoryWikiMapVersionStore{payloads: map[string][]byte{}}
	chat := &countingWikiMapChat{}
	deps := common.Deps{
		ModelContextLen: common.DefaultLLMContextLength,
		TenantID:        "tenant-1", DatasetID: "kb-1",
		Chat: chat, Embed: staticWikiEmbedder{}, WikiMapVersions: store,
	}
	param := common.Param{}.Defaults()
	param.TemplateID = "tpl-1"
	param.LLMID = "llm-1"
	param.Language = "English"
	param.TemplateConfig = map[string]any{"mode": "entity"}
	inputs := common.Inputs{
		DocID: "doc-1", Chunks: []common.Chunk{{ID: "c1", Text: "Alpha exists."}},
	}
	pipeline := &wikiPipeline{
		ctx: t.Context(), deps: deps, param: param, inputs: inputs,
		docID: "doc-1", tenantID: "tenant-1", datasetID: "kb-1", llmID: "llm-1",
	}
	if err := pipeline.run(); err != nil {
		t.Fatalf("pipeline.run() error = %v", err)
	}
	if len(pipeline.pages) == 0 {
		t.Fatalf("pipeline produced no pages: map=%d entities=%d plan=%d", len(pipeline.mapExtracts), len(pipeline.reduced.Entities), len(pipeline.plan.Pages))
	}
	out, err := Run(t.Context(), deps, param, inputs)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got := store.countChunkVersions(); got != 1 {
		t.Fatalf("stored MAP versions = %d, want 1", got)
	}
	if len(out.Products) == 0 {
		t.Fatal("Run() returned no document Wiki pages")
	}
	for _, product := range out.Products {
		if kind, _ := product.Meta["kind"].(string); kind != "page" && kind != "section" {
			t.Fatalf("Run() returned intermediate product kind %q", kind)
		}
		if len(product.Vector) == 0 {
			t.Fatalf("Wiki product %s has no embedding", product.ID)
		}
	}
}

func TestSplitWikiExtractByChunkDropsUnknownProvenance(t *testing.T) {
	parts := splitWikiExtractByChunk(wikiExtract{
		Entities: []wikiEntity{
			{Name: "Alpha", SourceChunkIDs: []string{"c1", "unknown"}},
			{Name: "Ghost", SourceChunkIDs: []string{"unknown"}},
		},
		Claims: []wikiClaim{{Statement: "shared", Subject: "Alpha"}},
		Topics: []wikiTopic{
			{Path: "Knowledge/Alpha", SourceChunkIDs: []string{"c1"}},
			{Path: "Knowledge/Shared"},
		},
	}, []common.Chunk{{ID: "c1"}, {ID: "c2"}})

	if got := len(parts["c1"].Entities); got != 1 {
		t.Fatalf("c1 entities = %d, want 1", got)
	}
	if got := len(parts["c2"].Entities); got != 0 {
		t.Fatalf("c2 entities = %d, want 0", got)
	}
	if got := len(parts["c1"].Claims); got != 1 {
		t.Fatalf("c1 claims = %d, want source-less claim fallback", got)
	}
	if got := len(parts["c2"].Claims); got != 1 {
		t.Fatalf("c2 claims = %d, want source-less claim fallback", got)
	}
	if got := len(parts["c1"].Topics); got != 2 {
		t.Fatalf("c1 topics = %d, want cited and source-less topics", got)
	}
	if got := len(parts["c2"].Topics); got != 1 || parts["c2"].Topics[0].Path != "Knowledge/Shared" {
		t.Fatalf("c2 topics = %#v, want only source-less fallback", parts["c2"].Topics)
	}
}

func TestWikiMapFingerprintPreservesGlobalLanguage(t *testing.T) {
	config := map[string]any{
		"global_rules": map[string]any{"Chinese": "Global display-name rules.", "zh": "Global code rules."},
		"entity": map[string]any{"fields": []any{map[string]any{
			"type": "sensor", "description": map[string]any{"zh": "Chinese sensor.", "en": "English sensor."},
		}}},
	}
	fingerprints := make(map[string]string)
	for _, language := range []string{"Chinese", "zh"} {
		pipeline := &wikiPipeline{param: common.Param{TemplateID: "tpl-1", Language: language, TemplateConfig: config}}
		fingerprint, err := pipeline.wikiMapTemplateFingerprint()
		if err != nil {
			t.Fatal(err)
		}
		fingerprints[language] = fingerprint
	}
	if fingerprints["Chinese"] == fingerprints["zh"] {
		t.Fatal("distinct global rules share a MAP cache identity")
	}
}

func TestVersionedMapRespectsChatSettings(t *testing.T) {
	store := &memoryWikiMapVersionStore{payloads: map[string][]byte{}}
	chat := &claimRequestChat{}
	zero, positive := 0.0, 0.5
	yes, no := true, false
	maxTokens := 2048
	for _, tc := range []struct {
		name      string
		settings  common.ChatSettings
		wantCalls int
	}{
		{"defaults", common.ChatSettings{}, 1},
		{"default reuse", common.ChatSettings{}, 1},
		{"temperature zero", common.ChatSettings{Temperature: &zero}, 2},
		{"temperature positive", common.ChatSettings{Temperature: &positive}, 3},
		{"temperature zero reuse", common.ChatSettings{Temperature: &zero}, 3},
		{"top p", common.ChatSettings{TopP: &positive}, 4},
		{"presence penalty", common.ChatSettings{PresencePenalty: &positive}, 5},
		{"frequency penalty", common.ChatSettings{FrequencyPenalty: &positive}, 6},
		{"max tokens", common.ChatSettings{MaxTokens: &maxTokens}, 7},
		{"thinking on", common.ChatSettings{Thinking: &yes, ThinkingSet: true}, 8},
		{"thinking off", common.ChatSettings{Thinking: &no, ThinkingSet: true}, 9},
		{"thinking explicitly default", common.ChatSettings{ThinkingSet: true}, 10},
		{"ignored thinking", common.ChatSettings{Thinking: &yes}, 10},
		{"original defaults reuse", common.ChatSettings{}, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pipeline := &wikiPipeline{
				ctx:    t.Context(),
				deps:   common.Deps{Chat: common.WithChatSettings(chat, tc.settings), WikiMapVersions: store},
				param:  common.Param{TemplateID: "tpl-1", Language: "English", TemplateConfig: map[string]any{"mode": "entity"}, ChatSettings: tc.settings},
				inputs: common.Inputs{Chunks: []common.Chunk{{ID: "c1", Text: "Alpha exists."}}},
				docID:  "doc-1", tenantID: "tenant-1", datasetID: "kb-1", llmID: "llm-1",
			}
			if err := pipeline.runMap(); err != nil {
				t.Fatal(err)
			}
			if got := chat.callCount(); got != tc.wantCalls {
				t.Fatalf("MAP calls = %d, want %d", got, tc.wantCalls)
			}
			if len(pipeline.mapExtracts) != 1 || len(pipeline.mapExtracts[0].Entities) != 1 {
				t.Fatalf("unexpected MAP extracts: %#v", pipeline.mapExtracts)
			}
		})
	}
}

// The same document and model can switch extraction settings between dirty
// recompilations. The active state must describe the last committed run, not
// the historical cache entry selected by the current settings.
func TestVersionedMapChatSettingsRestoreCurrentPages(t *testing.T) {
	store := &claimGuidanceCacheStore{activeStates: map[string][]byte{}}
	chat := &settingsSwitchWikiChat{}
	tempA, tempB := 0.0, 0.5
	keep := entityPageSlug("Alpha", "thing")
	remove := entityPageSlug("Beta", "thing")
	run := func(temp *float64) common.Outputs {
		t.Helper()
		param := common.Param{}.Defaults()
		param.TemplateID = "tpl-1"
		param.LLMID = "llm-1"
		param.Language = "English"
		param.TemplateConfig = map[string]any{"mode": "entity"}
		param.ChatSettings.Temperature = temp
		out, err := Run(t.Context(), common.Deps{
			TenantID: "tenant-1", DatasetID: "kb-1", ModelContextLen: common.DefaultLLMContextLength,
			Chat:  common.WithChatSettings(chat, param.ChatSettings),
			Embed: settingsSwitchWikiEmbedder{}, WikiMapVersions: store,
		}, param, common.Inputs{
			DocID:           "doc-1",
			Chunks:          []common.Chunk{{ID: "c1", Text: "Alpha and Beta source."}},
			VariantSpecific: map[string]any{"wiki_incremental": true},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(out.WikiActiveStates) != 1 {
			t.Fatalf("active states = %d, want one", len(out.WikiActiveStates))
		}
		// The real backing store installs the pending state on successful
		// commit; this in-memory store reproduces that boundary.
		if err := store.PutWikiMapActiveState(t.Context(), out.WikiActiveStates[0]); err != nil {
			t.Fatal(err)
		}
		return out
	}
	assertPage := func(out common.Outputs, slug, marker string) {
		t.Helper()
		for _, product := range out.Products {
			if product.Meta["kind"] == "page" && product.Meta["slug"] == slug && strings.Contains(product.Content, marker) {
				return
			}
		}
		t.Fatalf("expected regenerated page %q with %q, got %d products", slug, marker, len(out.Products))
	}
	first := run(&tempA)
	assertPage(first, keep, "revision A")
	second := run(&tempB)
	assertPage(second, keep, "revision B")
	assertPage(second, remove, "revision B")
	third := run(&tempA)
	if chat.mapCalls != 2 {
		t.Errorf("A→B→A MAP calls = %d, want 2 (reuse historical A extraction)", chat.mapCalls)
	}
	assertPage(third, keep, "revision A")
	if !slices.Contains(third.AffectedPageSlugs, keep) || !slices.Contains(third.AffectedPageSlugs, remove) || !slices.Contains(third.RemovedPageSlugs, remove) {
		t.Errorf("switch back must replace Alpha and remove Beta: affected=%v removed=%v", third.AffectedPageSlugs, third.RemovedPageSlugs)
	}
	if first.WikiActiveStates[0].Key != second.WikiActiveStates[0].Key || first.WikiActiveStates[0].Key != third.WikiActiveStates[0].Key || len(store.activeStates) != 1 {
		t.Errorf("settings must share current active state, found %d snapshots", len(store.activeStates))
	}
	fourth := run(&tempA)
	if chat.mapCalls != 2 || len(fourth.Products) != 0 || len(fourth.AffectedPageSlugs) != 0 {
		t.Errorf("unchanged A should be no-op: calls=%d products=%d affected=%v", chat.mapCalls, len(fourth.Products), fourth.AffectedPageSlugs)
	}
}

type settingsSwitchWikiEmbedder struct{}

func (settingsSwitchWikiEmbedder) Encode(_ context.Context, texts []string) ([][]float32, error) {
	vectors := make([][]float32, len(texts))
	for i, text := range texts {
		vectors[i] = []float32{1, 0}
		if strings.Contains(text, "Beta revision B") {
			vectors[i] = []float32{0, 1}
		}
	}
	return vectors, nil
}

func (settingsSwitchWikiEmbedder) Dimensions() int { return 2 }

type settingsSwitchWikiChat struct {
	mu       sync.Mutex
	mapCalls int
}

func (c *settingsSwitchWikiChat) Chat(_ context.Context, req common.ChatRequest) (*common.ChatResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	isB := req.Temperature != nil && *req.Temperature > 0
	if strings.Contains(req.SystemPrompt, "knowledge compilation writer") {
		content := "# Details\n\nrevision A.\n"
		if isB {
			content = "# Details\n\nAlpha revision B.\n"
			if strings.Contains(req.UserPrompt, "- Title: Beta\n") {
				content = "# Details\n\nBeta revision B.\n"
			}
		}
		return &common.ChatResponse{Content: content}, nil
	}
	c.mapCalls++
	content := `{"entities":[{"name":"Alpha","type":"thing","source_chunk_ids":["c1"]}],"claims":[{"statement":"revision A","subject":"Alpha","source_chunk_ids":["c1"]}]}`
	if isB {
		content = `{"entities":[{"name":"Alpha","type":"thing","source_chunk_ids":["c1"]},{"name":"Beta","type":"thing","source_chunk_ids":["c1"]}],"claims":[{"statement":"revision B","subject":"Alpha","source_chunk_ids":["c1"]},{"statement":"Beta revision B","subject":"Beta","source_chunk_ids":["c1"]}]}`
	}
	return &common.ChatResponse{Content: content}, nil
}

func TestVersionedMapRejectsLegacyModelFingerprint(t *testing.T) {
	store := &memoryWikiMapVersionStore{payloads: map[string][]byte{}}
	chat := &countingWikiMapChat{}
	newPipeline := func() *wikiPipeline {
		return &wikiPipeline{
			ctx: t.Context(), deps: common.Deps{Chat: chat, WikiMapVersions: store},
			param:  common.Param{TemplateID: "tpl-1", Language: "English", TemplateConfig: map[string]any{"mode": "entity"}},
			inputs: common.Inputs{Chunks: []common.Chunk{{ID: "c1", Text: "Alpha exists."}}},
			docID:  "doc-1", tenantID: "tenant-1", datasetID: "kb-1", llmID: "llm-1",
		}
	}
	first := newPipeline()
	fingerprint, err := first.wikiMapTemplateFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	legacyKey := wikiMapHash(strings.Join([]string{
		first.tenantID, first.datasetID, first.docID, "c1", wikiMapHash("Alpha exists."),
		fingerprint, wikiMapHash(first.llmID),
	}, "\x00"))
	// No record of the generation settings was stored by the old schema.
	store.payloads[legacyKey], err = json.Marshal(wikiExtract{Claims: []wikiClaim{{Statement: "legacy unknown settings", Subject: "Alpha", SourceChunkIDs: []string{"c1"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := first.runMap(); err != nil {
		t.Fatal(err)
	}
	if chat.callCount() != 1 || len(first.mapExtracts) != 1 || len(first.mapExtracts[0].Claims) != 1 || first.mapExtracts[0].Claims[0].Statement != "Alpha exists" {
		t.Fatalf("legacy result reused: calls=%d extracts=%#v", chat.callCount(), first.mapExtracts)
	}
	second := newPipeline()
	if err := second.runMap(); err != nil {
		t.Fatal(err)
	}
	if chat.callCount() != 1 {
		t.Fatalf("new default-setting version not reused: calls=%d", chat.callCount())
	}
}
