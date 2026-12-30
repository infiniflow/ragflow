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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"
)

func seedUnifiedSearchMemory(t *testing.T, id, tenant string, memoryType int64, embdID string, rerankID *string) {
	t.Helper()
	if err := dao.DB.Create(&entity.Memory{
		ID:               id,
		Name:             id,
		TenantID:         tenant,
		MemoryType:       memoryType,
		StorageType:      "table",
		EmbdID:           embdID,
		LLMID:            "answer-model",
		RerankID:         rerankID,
		Permissions:      string(TenantPermissionMe),
		ForgettingPolicy: string(ForgettingPolicyFIFO),
	}).Error; err != nil {
		t.Fatalf("seed memory %s: %v", id, err)
	}
}

func seedUnifiedRerankModels(t *testing.T, tenantID, baseURL string, modelIDs ...string) {
	t.Helper()
	t.Setenv("ALLOW_ANY_HOST", "1")
	extra, err := json.Marshal(map[string]string{"base_url": baseURL})
	if err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Create(&entity.TenantModelProvider{
		ID: "unified-rr-provider", UserID: tenantID, TenantID: tenantID, ProviderName: "Jina",
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Create(&entity.TenantModelInstance{
		ID: "unified-rr-instance", ProviderID: "unified-rr-provider", InstanceName: "unified-rr-fixture",
		APIKey: "fixture-key", Status: "active", Extra: string(extra),
	}).Error; err != nil {
		t.Fatal(err)
	}
	for _, modelID := range modelIDs {
		if err := dao.DB.Create(&entity.TenantModel{
			ID: modelID, ModelName: modelID, ProviderID: "unified-rr-provider",
			InstanceID: "unified-rr-instance", ModelType: int(entity.ModelTypeRerank), Status: "active", Extra: "{}",
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestSearchMessagesEmptyQueryCrossModelsAndPermissions(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedUnifiedSearchMemory(t, "mem-a", "user-1", dao.MemoryTypeRaw, "embd-a", nil)
	seedUnifiedSearchMemory(t, "mem-b", "user-1", dao.MemoryTypeRaw, "embd-b", nil)
	seedUnifiedSearchMemory(t, "mem-hidden", "user-2", dao.MemoryTypeRaw, "embd-hidden", nil)
	longContent := strings.Repeat("A", 1500)
	engine := &defaultTypesSearchEngine{rows: []map[string]interface{}{
		{"id": "raw-a", "message_id": "raw-a", "message_type": "raw", "memory_id": "mem-a", "content": longContent, "valid_at": "2026-03-01 00:00:00", "status": 1},
		{"id": "raw-b", "message_id": "raw-b", "message_type": "raw", "memory_id": "mem-b", "content": "BRAW", "valid_at": "2026-03-02 00:00:00", "status": 1},
		{"id": "raw-hidden", "message_id": "raw-hidden", "message_type": "raw", "memory_id": "mem-hidden", "content": "HIDDEN", "valid_at": "2026-03-03 00:00:00", "status": 1},
	}}
	svc := NewMemoryService(dao.DB, engine, WithMemoryConfig(config.MemoryConfig{}))
	ctx := serviceTestContext(t, "user-1", "user-1")

	rows, code, err := svc.SearchMessages(ctx, MemorySearchRequest{
		MemoryIDs: []string{"mem-a", "mem-b", "mem-hidden"}, Query: "   ", Limit: 20,
	})
	if err != nil || code != common.CodeSuccess || len(rows) != 2 {
		t.Fatalf("empty query rows=%v code=%v err=%v", rows, code, err)
	}
	gotIDs := []string{memoryStringParam(rows[0]["message_id"]), memoryStringParam(rows[1]["message_id"])}
	if !slices.Equal(gotIDs, []string{"raw-b", "raw-a"}) {
		t.Fatalf("empty query order = %v, want newest valid_at first", gotIDs)
	}
	if rows[1]["content"] != longContent {
		t.Fatalf("empty query trimmed raw content to %d runes", len(memoryStringParam(rows[1]["content"])))
	}
	if len(engine.requests) == 0 {
		t.Fatal("empty query did not issue an engine search")
	}
	for _, req := range engine.requests {
		if len(req.MatchExprs) != 0 {
			t.Fatalf("empty query built match expressions: %v", req.MatchExprs)
		}
		if !slices.Equal(splitFilterValues(req.Filter["memory_id"]), []string{"mem-a", "mem-b"}) {
			t.Fatalf("empty query memory filter = %v", req.Filter["memory_id"])
		}
		if req.Filter["status"] != 1 || len(splitFilterValues(req.Filter["message_type"])) != 0 {
			t.Fatalf("empty query filter = %v", req.Filter)
		}
	}

	engine.requests = nil
	_, code, err = svc.SearchMessages(ctx, MemorySearchRequest{
		MemoryIDs: []string{"mem-a", "mem-b"}, Query: "find", Limit: 20,
	})
	if code != common.CodeArgumentError || err == nil || !strings.Contains(err.Error(), "different embedding models") {
		t.Fatalf("cross-model query code=%v err=%v", code, err)
	}
	if len(engine.requests) != 0 {
		t.Fatalf("cross-model query reached storage: %v", engine.requests)
	}

	engine.requests = nil
	rows, code, err = svc.SearchMessages(ctx, MemorySearchRequest{
		MemoryIDs: []string{"mem-a", "mem-hidden"}, Query: "find", Limit: 20,
	})
	if err != nil || code != common.CodeSuccess || len(rows) != 1 || rows[0]["memory_id"] != "mem-a" {
		t.Fatalf("inaccessible model participated: rows=%v code=%v err=%v", rows, code, err)
	}
	for _, req := range engine.requests {
		if !slices.Equal(splitFilterValues(req.Filter["memory_id"]), []string{"mem-a"}) {
			t.Fatalf("inaccessible memory reached storage filter: %v", req.Filter["memory_id"])
		}
	}

	rows, code, err = svc.SearchMessages(ctx, MemorySearchRequest{MemoryIDs: []string{"mem-hidden"}, Query: "find"})
	if err != nil || code != common.CodeSuccess || len(rows) != 0 {
		t.Fatalf("inaccessible-only query rows=%v code=%v err=%v", rows, code, err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, code, err = svc.SearchMessages(canceled, MemorySearchRequest{MemoryIDs: []string{"mem-a"}, Query: "find"})
	if code != common.CodeServerError || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled query code=%v err=%v", code, err)
	}
}

func TestSearchMessagesSharedRerankPagination(t *testing.T) {
	for _, ingest := range []config.MemoryIngestConfig{{WriteTranscript: true}, {WriteTopics: true}} {
		name := "topics"
		if ingest.WriteTranscript {
			name = "transcript"
		}
		t.Run(name, func(t *testing.T) {
			setupMemoryMessageTestDB(t)
			setupDefaultTypesEmbeddingProvider(t, "user-1")
			ref := "rr-model"
			seedUnifiedSearchMemory(t, "mem-raw", "user-1", dao.MemoryTypeRaw, "embd-1", &ref)
			seedUnifiedSearchMemory(t, "mem-facts", "user-1", dao.MemoryTypeRaw|dao.MemoryTypeFacts, "embd-1", &ref)
			// The best fact ranks below the first five candidates before reranking.
			rows := []map[string]any{{"id": "raw", "message_id": "raw", "memory_id": "mem-raw", "message_type": "raw", "content": "raw answer", "status": 1}}
			for i := 0; i < 10; i++ {
				id := fmt.Sprintf("fact-%d", i)
				rows = append(rows, map[string]any{"id": id, "message_id": id, "memory_id": "mem-facts", "message_type": "memory_facts", "content": id, "session_id": id, "status": 1})
			}
			const poolSize = 8
			cfg := config.MemoryConfig{Ingest: ingest, Retrieval: config.MemoryRetrievalConfig{RerankPoolCap: poolSize}}
			svc := NewMemoryService(dao.DB, &defaultTypesSearchEngine{rows: rows}, WithMemoryConfig(cfg))
			calls := make(chan []string, 4)
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct{ Documents []string }
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					w.WriteHeader(400)
					return
				}
				select {
				case calls <- req.Documents:
				default:
					t.Error("unexpected rerank call")
				}
				results := make([]map[string]any, len(req.Documents))
				for i, doc := range req.Documents {
					score := 0.1
					if strings.Contains(doc, "fact-4") {
						score = 0.99
					} else if strings.Contains(doc, "raw answer") {
						score = 0.9
					}
					results[i] = map[string]any{"index": i, "relevance_score": score}
				}
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]any{"results": results})
			}))
			defer provider.Close()
			seedUnifiedRerankModels(t, "user-1", provider.URL, ref)
			ctx := serviceTestContext(t, "user-1", "user-1")
			req := MemorySearchRequest{MemoryIDs: []string{"mem-raw", "mem-facts"}, Query: "find", Limit: 1, Overrides: MemorySearchOverrides{Arms: new("bm25")}}
			var pool []string
			for offset, want := range []string{"fact-4", "raw"} {
				req.Offset = offset
				got, code, err := svc.SearchMessages(ctx, req)
				if err != nil || code != common.CodeSuccess || len(got) != 1 || got[0]["message_id"] != want {
					t.Fatalf("offset %d: want %s, got %v (%v, %v)", offset, want, got, code, err)
				}
				if len(calls) != 1 {
					t.Fatalf("rerank calls = %d, want 1", len(calls))
				}
				docs := <-calls
				if len(docs) != poolSize || (pool != nil && !slices.Equal(pool, docs)) {
					t.Fatalf("unexpected rerank pool %v, previous %v", docs, pool)
				}
				pool = docs
				slices.Reverse(req.MemoryIDs)
			}
		})
	}
}

func TestSearchMessagesHeterogeneousFallbackCases(t *testing.T) {
	type fixture struct {
		name       string
		rawRef     *string
		factsRef   *string
		failRerank bool
		wantCalls  int
		seedRerank []string
	}
	ref := func(value string) *string { return &value }
	for _, tc := range []fixture{
		{name: "missing shared reranker", rawRef: ref("rr-model"), factsRef: nil, wantCalls: 0, seedRerank: []string{"rr-model"}},
		{name: "different rerankers", rawRef: ref("rr-a"), factsRef: ref("rr-b"), wantCalls: 0, seedRerank: []string{"rr-a", "rr-b"}},
		{name: "rerank failure", rawRef: ref("rr-model"), factsRef: ref("rr-model"), failRerank: true, wantCalls: 1, seedRerank: []string{"rr-model"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupMemoryMessageTestDB(t)
			seedUnifiedSearchMemory(t, "mem-raw", "user-1", dao.MemoryTypeRaw, "embd-1", tc.rawRef)
			seedUnifiedSearchMemory(t, "mem-facts", "user-1", dao.MemoryTypeRaw|dao.MemoryTypeFacts, "embd-1", tc.factsRef)
			calls := 0
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				calls++
				if tc.failRerank {
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = io.WriteString(w, "boom")
					return
				}
				body, _ := io.ReadAll(req.Body)
				var parsed struct {
					Documents []string `json:"documents"`
				}
				_ = json.Unmarshal(body, &parsed)
				results := make([]map[string]interface{}, len(parsed.Documents))
				for i := range parsed.Documents {
					results[i] = map[string]interface{}{"index": i, "relevance_score": 0.5}
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]interface{}{"results": results})
			}))
			t.Cleanup(provider.Close)
			seedUnifiedRerankModels(t, "user-1", provider.URL, tc.seedRerank...)

			rows := []map[string]interface{}{
				{"id": "raw-raw", "message_id": "raw-raw", "message_type": "raw", "memory_id": "mem-raw", "content": "raw from raw", "valid_at": "2026-03-03 00:00:00", "status": 1},
				{"id": "raw-facts", "message_id": "raw-facts", "message_type": "raw", "memory_id": "mem-facts", "content": "raw from facts", "valid_at": "2026-03-04 00:00:00", "status": 1},
				{"id": "fact-facts", "message_id": "fact-facts", "message_type": "memory_facts", "memory_id": "mem-facts", "content": "FACT_LEAK", "valid_at": "2026-03-05 00:00:00", "status": 1},
			}
			svc := NewMemoryService(dao.DB, &defaultTypesSearchEngine{rows: rows}, WithMemoryConfig(config.MemoryConfig{}))
			ctx := serviceTestContext(t, "user-1", "user-1")
			got, code, err := svc.SearchMessages(ctx, MemorySearchRequest{
				MemoryIDs: []string{"mem-raw", "mem-facts"}, Query: "find", Limit: 10,
				Overrides: MemorySearchOverrides{Arms: new("bm25")},
			})
			if err != nil || code != common.CodeSuccess {
				t.Fatalf("rows=%v code=%v err=%v", got, code, err)
			}
			if calls != tc.wantCalls {
				t.Fatalf("rerank calls=%d, want %d", calls, tc.wantCalls)
			}
			seen := make(map[string]string)
			for _, row := range got {
				kind := memoryStringParam(row["message_type"])
				if kind != "raw" {
					t.Fatalf("fallback leaked non-raw row: %v", row)
				}
				seen[memoryStringParam(row["memory_id"])] = memoryStringParam(row["message_id"])
			}
			if len(got) != 2 || seen["mem-raw"] != "raw-raw" || seen["mem-facts"] != "raw-facts" {
				t.Fatalf("fallback raw rows = %v, want both memories' raw rows without facts", got)
			}
		})
	}
}

func TestSearchMessagesRejectsInvalidArgumentsBeforeStorage(t *testing.T) {
	ref := func(value string) *string { return &value }
	f64 := func(value float64) *float64 { return &value }
	i := func(value int) *int { return &value }
	for name, req := range map[string]MemorySearchRequest{
		"negative limit":           {Limit: -1},
		"limit above cap":          {Limit: 101},
		"negative offset":          {Offset: -1},
		"negative raw_agent_chars": {RawAgentChars: i(-1)},
		"bad fusion":               {Overrides: MemorySearchOverrides{Fusion: ref("magic")}},
		"bad superseded_last":      {Overrides: MemorySearchOverrides{SupersededLast: ref("maybe")}},
		"bad arms":                 {Overrides: MemorySearchOverrides{Arms: ref("unknown")}},
		"negative quota":           {Overrides: MemorySearchOverrides{TranscriptQuota: i(-1)}},
		"ratio above one":          {Overrides: MemorySearchOverrides{ObservationQuota: f64(1.5)}},
		"ratio below zero":         {Overrides: MemorySearchOverrides{EvidenceFloor: f64(-0.1)}},
	} {
		t.Run(name, func(t *testing.T) {
			_, code, err := (&MemoryService{}).SearchMessages(t.Context(), req)
			if code != common.CodeArgumentError || err == nil {
				t.Fatalf("code=%v err=%v, want argument error", code, err)
			}
		})
	}
}

func TestSearchMessagesTypeTimeTraceAndPaging(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedUnifiedSearchMemory(t, "mem-facts", "user-1", dao.MemoryTypeRaw|dao.MemoryTypeFacts, "embd-1", nil)
	traceDir := t.TempDir()
	rows := []map[string]interface{}{
		{"id": "f-1", "message_id": "f-1", "message_type": "memory_facts", "memory_id": "mem-facts", "content": "fact one", "valid_at": "2026-02-10 00:00:00", "status": 1},
		{"id": "f-2", "message_id": "f-2", "message_type": "memory_facts", "memory_id": "mem-facts", "content": "fact two", "valid_at": "2026-02-11 00:00:00", "status": 1},
		{"id": "f-3", "message_id": "f-3", "message_type": "memory_facts", "memory_id": "mem-facts", "content": "fact three", "valid_at": "2026-02-12 00:00:00", "status": 1},
		{"id": "f-old", "message_id": "f-old", "message_type": "memory_facts", "memory_id": "mem-facts", "content": "old fact", "valid_at": "2026-01-01 00:00:00", "status": 1},
		{"id": "f-new", "message_id": "f-new", "message_type": "memory_facts", "memory_id": "mem-facts", "content": "new fact", "valid_at": "2026-04-01 00:00:00", "status": 1},
		{"id": "raw-1", "message_id": "raw-1", "message_type": "raw", "memory_id": "mem-facts", "content": "raw", "valid_at": "2026-02-11 00:00:00", "status": 1},
		{"id": "obs-1", "message_id": "obs-1", "message_type": memoryObservationType, "memory_id": "mem-facts", "content": "obs", "valid_at": "2026-02-11 00:00:00", "status": 1},
	}
	engine := &defaultTypesSearchEngine{rows: rows}
	svc := NewMemoryService(dao.DB, engine, WithMemoryConfig(config.MemoryConfig{TraceDir: traceDir}))
	ctx := serviceTestContext(t, "user-1", "user-1")

	base := MemorySearchRequest{
		MemoryIDs:     []string{"mem-facts"},
		Query:         "find",
		Types:         []string{"memory_facts"},
		Limit:         2,
		AsOf:          "2026-03-01 00:00:00",
		ValidAtFrom:   "2026-02-01 00:00:00",
		ValidAtTo:     "2026-02-28 23:59:59",
		QueryDate:     "2026-02-13",
		FactTraceID:   "trace-a2-123",
		RawAgentChars: new(0),
		Overrides:     MemorySearchOverrides{Arms: new("bm25"), Fusion: new("rrf")},
	}
	seenIDs := make(map[string]int)
	for _, offset := range []int{0, 2} {
		req := base
		req.Offset = offset
		got, code, err := svc.SearchMessages(ctx, req)
		if err != nil || code != common.CodeSuccess {
			t.Fatalf("offset=%d rows=%v code=%v err=%v", offset, got, code, err)
		}
		wantCount := 2
		if offset == 2 {
			wantCount = 1
		}
		if len(got) != wantCount {
			t.Fatalf("offset=%d got %d rows, want %d (%v)", offset, len(got), wantCount, got)
		}
		for _, row := range got {
			if row["message_type"] != "memory_facts" {
				t.Fatalf("explicit types introduced extra type: %v", row)
			}
			id := memoryStringParam(row["message_id"])
			if !slices.Contains([]string{"f-1", "f-2", "f-3"}, id) {
				t.Fatalf("row outside validity window leaked into page: %v", row)
			}
			seenIDs[id]++
		}
	}
	if len(seenIDs) != 3 {
		t.Fatalf("paginated pages did not partition the 3 valid facts: %v", seenIDs)
	}
	matches, err := filepath.Glob(filepath.Join(traceDir, "trace-a2-123-*.json"))
	if err != nil || len(matches) != 2 {
		t.Fatalf("expected two trace files in %s (one per search call), got %v (%v)", traceDir, matches, err)
	}
	for _, match := range matches {
		rawTrace, err := os.ReadFile(match)
		if err != nil || !strings.Contains(string(rawTrace), `"stages"`) {
			t.Fatalf("trace file contents invalid: %v %s", err, rawTrace)
		}
	}
}

func TestSearchMessagesCommonBaseRawEvenWithoutRawBit(t *testing.T) {
	setupMemoryMessageTestDB(t)
	// A Facts-enabled memory may carry only the facts bit in MemoryType even though
	// raw rows are physically written for it.
	seedUnifiedSearchMemory(t, "mem-raw", "user-1", dao.MemoryTypeRaw, "embd-1", nil)
	seedUnifiedSearchMemory(t, "mem-facts-flag", "user-1", dao.MemoryTypeFacts, "embd-1", nil)
	rows := []map[string]interface{}{
		{"id": "raw-a", "message_id": "raw-a", "message_type": "raw", "memory_id": "mem-raw", "content": "raw a", "valid_at": "2026-03-01 00:00:00", "status": 1},
		{"id": "raw-b", "message_id": "raw-b", "message_type": "raw", "memory_id": "mem-facts-flag", "content": "raw b", "valid_at": "2026-03-02 00:00:00", "status": 1},
		{"id": "fact-b", "message_id": "fact-b", "message_type": "memory_facts", "memory_id": "mem-facts-flag", "content": "fact b", "valid_at": "2026-03-03 00:00:00", "status": 1},
	}
	svc := NewMemoryService(dao.DB, &defaultTypesSearchEngine{rows: rows}, WithMemoryConfig(config.MemoryConfig{}))
	got, code, err := svc.SearchMessages(serviceTestContext(t, "user-1", "user-1"), MemorySearchRequest{
		MemoryIDs: []string{"mem-raw", "mem-facts-flag"}, Query: "find", Limit: 20,
		Overrides: MemorySearchOverrides{Arms: new("bm25")},
	})
	if err != nil || code != common.CodeSuccess || len(got) != 2 {
		t.Fatalf("rows=%v code=%v err=%v", got, code, err)
	}
	seen := map[string]bool{}
	for _, row := range got {
		if row["message_type"] != "raw" {
			t.Fatalf("non-raw row returned from common base fallback: %v", row)
		}
		seen[memoryStringParam(row["memory_id"])] = true
	}
	if !seen["mem-raw"] || !seen["mem-facts-flag"] {
		t.Fatalf("expected raw hits from both libraries, got %v", got)
	}
}
