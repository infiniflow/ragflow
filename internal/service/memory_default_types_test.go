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
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"
)

type defaultTypesSearchEngine struct {
	fakeChatDocEngine
	requests []*enginetypes.SearchRequest
	rows     []map[string]interface{}
}

func (e *defaultTypesSearchEngine) Search(_ context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	e.requests = append(e.requests, req)
	matched := make([]map[string]interface{}, 0, len(e.rows))
	for _, row := range e.rows {
		if !defaultTypesRowMatches(row, req.Filter) {
			continue
		}
		matched = append(matched, maps.Clone(row))
	}
	sort.SliceStable(matched, func(i, j int) bool {
		left, right := memoryStringParam(matched[i]["valid_at"]), memoryStringParam(matched[j]["valid_at"])
		if left != right {
			return left > right
		}
		return memoryStringParam(matched[i]["message_id"]) > memoryStringParam(matched[j]["message_id"])
	})
	offset := req.Offset
	if offset < 0 {
		offset = 0
	}
	if offset >= len(matched) {
		matched = matched[:0]
	} else if offset > 0 {
		matched = matched[offset:]
	}
	if req.Limit > 0 && len(matched) > req.Limit {
		matched = matched[:req.Limit]
	}
	return &enginetypes.SearchResult{Chunks: matched, Total: int64(len(matched))}, nil
}

func defaultTypesRowMatches(row map[string]interface{}, filter map[string]interface{}) bool {
	types := splitFilterValues(filter["message_type"])
	if len(types) > 0 && !slices.Contains(types, memoryStringParam(row["message_type"])) {
		return false
	}
	if ids := splitFilterValues(filter["memory_id"]); len(ids) > 0 && !slices.Contains(ids, memoryStringParam(row["memory_id"])) {
		return false
	}
	for _, key := range []string{"agent_id", "session_id", "user_id"} {
		if value := memoryStringParam(filter[key]); value != "" && memoryStringParam(row[key]) != value {
			return false
		}
	}
	exclusions, _ := filter["must_not"].([]interface{})
	for _, raw := range exclusions {
		exclusion, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		if _, exists := exclusion["exists"]; exists {
			continue
		}
		if excluded := splitFilterValues(exclusion["message_type"]); slices.Contains(excluded, memoryStringParam(row["message_type"])) {
			return false
		}
	}
	return true
}

func setupDefaultTypesEmbeddingProvider(t *testing.T, tenantID string) {
	t.Helper()
	t.Setenv("ALLOW_ANY_HOST", "1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.Copy(io.Discard, req.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2,0.3,0.4]}],"model":"embd-1","usage":{"prompt_tokens":1,"total_tokens":1}}`)
	}))
	t.Cleanup(server.Close)
	extra, err := json.Marshal(map[string]string{"base_url": server.URL})
	if err != nil {
		t.Fatal(err)
	}
	providerID := "default-types-emb-provider"
	var existing entity.TenantModelProvider
	if err := dao.DB.Where("provider_name = ? AND tenant_id = ? AND user_id = ?", "OpenAI-API-Compatible", tenantID, tenantID).
		Limit(1).Find(&existing).Error; err != nil {
		t.Fatal(err)
	}
	if existing.ID != "" {
		providerID = existing.ID
	} else if err := dao.DB.Create(&entity.TenantModelProvider{
		ID: providerID, UserID: tenantID, TenantID: tenantID, ProviderName: "OpenAI-API-Compatible",
	}).Error; err != nil {
		t.Fatal(err)
	}
	for _, record := range []interface{}{
		&entity.TenantModelInstance{ID: "default-types-emb-instance", ProviderID: providerID, InstanceName: "default-types-emb-fixture", APIKey: "fixture-key", Status: "active", Extra: string(extra)},
		&entity.TenantModel{ID: "embd-1", ModelName: "embd-1", ProviderID: providerID, InstanceID: "default-types-emb-instance", ModelType: int(entity.ModelTypeEmbedding), Status: "active", Extra: "{}"},
	} {
		if err := dao.DB.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func seedDefaultTypesMemory(t *testing.T, id string, memoryType int64) {
	t.Helper()
	if err := dao.DB.Create(&entity.Memory{
		ID:               id,
		Name:             id,
		TenantID:         "user-1",
		MemoryType:       memoryType,
		StorageType:      "table",
		EmbdID:           "embd-1",
		LLMID:            "answer-model",
		Permissions:      string(TenantPermissionMe),
		ForgettingPolicy: string(ForgettingPolicyFIFO),
	}).Error; err != nil {
		t.Fatalf("seed memory %s: %v", id, err)
	}
}

func defaultTypesRow(id, messageType, content, validAt string, extra map[string]interface{}) map[string]interface{} {
	row := memoryTestRow(id, content, validAt, nil, map[string]interface{}{
		"message_type": messageType,
		"memory_id":    "mem-raw",
		"user_id":      "user-1",
		"agent_id":     "agent-1",
		"session_id":   "session-1",
	})
	for key, value := range extra {
		row[key] = value
	}
	return row
}

func defaultTypesRowTypes(rows []map[string]interface{}) []string {
	types := make([]string, 0, len(rows))
	for _, row := range rows {
		types = append(types, memoryStringParam(row["message_type"]))
	}
	sort.Strings(types)
	return types
}

func assertDefaultTypesRequests(t *testing.T, requests []*enginetypes.SearchRequest, want []string) {
	t.Helper()
	checked := 0
	for _, req := range requests {
		types := splitFilterValues(req.Filter["message_type"])
		if slices.Equal(types, []string{memoryEntityMessageType}) {
			continue
		}
		checked++
		if !slices.Equal(types, want) {
			t.Fatalf("search message_type = %v, want %v", types, want)
		}
	}
	if checked == 0 {
		t.Fatal("no recall request recorded")
	}
}

func TestRetrieveRawOnlyDefaultScopeFollowsIngestSwitches(t *testing.T) {
	allRows := []map[string]interface{}{
		defaultTypesRow("raw-1", "raw", "raw content", "2026-03-01 00:00:00", nil),
		defaultTypesRow("tx-1", memoryTranscriptMessageType, "transcript content", "2026-03-02 00:00:00", nil),
		defaultTypesRow("topic-1", memoryTopicsMessageType, "topic content", "2026-03-03 00:00:00", nil),
	}
	for _, tc := range []struct {
		name       string
		cfg        config.MemoryIngestConfig
		fixture    []string
		wantTypes  []string
		wantResult []string
	}{
		{
			name:       "both off searches raw only",
			cfg:        config.DefaultMemoryIngestConfig(),
			fixture:    []string{"raw", memoryTranscriptMessageType, memoryTopicsMessageType},
			wantTypes:  []string{"raw"},
			wantResult: []string{"raw"},
		},
		{
			name:       "transcript only without topics rows",
			cfg:        config.MemoryIngestConfig{WriteTranscript: true},
			fixture:    []string{"raw", memoryTranscriptMessageType},
			wantTypes:  []string{"raw", memoryTranscriptMessageType},
			wantResult: []string{"raw", memoryTranscriptMessageType},
		},
		{
			name:       "topics only without transcript rows",
			cfg:        config.MemoryIngestConfig{WriteTopics: true},
			fixture:    []string{"raw", memoryTopicsMessageType},
			wantTypes:  []string{"raw", memoryTopicsMessageType},
			wantResult: []string{"raw", memoryTopicsMessageType},
		},
		{
			name:       "both on searches all three",
			cfg:        config.MemoryIngestConfig{WriteTranscript: true, WriteTopics: true},
			fixture:    []string{"raw", memoryTranscriptMessageType, memoryTopicsMessageType},
			wantTypes:  []string{"raw", memoryTranscriptMessageType, memoryTopicsMessageType},
			wantResult: []string{"raw", memoryTranscriptMessageType, memoryTopicsMessageType},
		},
		{
			name:       "missing derived rows still return raw",
			cfg:        config.MemoryIngestConfig{WriteTranscript: true, WriteTopics: true},
			fixture:    []string{"raw"},
			wantTypes:  []string{"raw", memoryTranscriptMessageType, memoryTopicsMessageType},
			wantResult: []string{"raw"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupMemoryMessageTestDB(t)
			seedDefaultTypesMemory(t, "mem-raw", int64(dao.MemoryTypeRaw))
			setupDefaultTypesEmbeddingProvider(t, "user-1")
			fixture := make([]map[string]interface{}, 0, len(tc.fixture))
			for _, messageType := range tc.fixture {
				for _, row := range allRows {
					if row["message_type"] == messageType {
						fixture = append(fixture, row)
					}
				}
			}
			engine := &defaultTypesSearchEngine{rows: fixture}
			svc := NewMemoryService(dao.DB, engine, WithMemoryConfig(config.MemoryConfig{Ingest: tc.cfg}))
			rows, code, err := retrieveMemorySearch(svc, serviceTestContext(t, "user-1", "user-1"), "mem-raw", MemorySearchRequest{
				Query: "Where is the deployment?",
				Limit: 10,
			})
			if err != nil || code != common.CodeSuccess {
				t.Fatalf("Retrieve() code=%v err=%v", code, err)
			}
			wantResult := slices.Clone(tc.wantResult)
			sort.Strings(wantResult)
			if got := defaultTypesRowTypes(rows); !slices.Equal(got, wantResult) {
				t.Fatalf("returned message types = %v, want %v", got, wantResult)
			}
			assertDefaultTypesRequests(t, engine.requests, tc.wantTypes)
		})
	}
}

func TestRetrieveFactsDefaultTypesAndExplicitTypes(t *testing.T) {
	t.Run("facts default keeps facts observations and quota channels", func(t *testing.T) {
		setupMemoryMessageTestDB(t)
		seedDefaultTypesMemory(t, "mem-facts", int64(dao.MemoryTypeRaw|dao.MemoryTypeFacts))
		setupDefaultTypesEmbeddingProvider(t, "user-1")
		rows := []map[string]interface{}{
			defaultTypesRow("fact-1", "memory_facts", "fact one", "2026-03-01 00:00:00", nil),
			defaultTypesRow("fact-2", "memory_facts", "fact two", "2026-03-01 01:00:00", nil),
			defaultTypesRow("obs-1", memoryObservationType, "observation one", "2026-03-02 00:00:00", nil),
			defaultTypesRow("raw-1", "raw", "raw content", "2026-03-03 00:00:00", nil),
			defaultTypesRow("tx-1", memoryTranscriptMessageType, "transcript content", "2026-03-04 00:00:00", nil),
			defaultTypesRow("topic-1", memoryTopicsMessageType, "topic content", "2026-03-05 00:00:00", nil),
		}
		for _, row := range rows {
			row["memory_id"] = "mem-facts"
		}
		engine := &defaultTypesSearchEngine{rows: rows}
		svc := NewMemoryService(dao.DB, engine, WithMemoryConfig(config.MemoryConfig{
			Ingest: config.MemoryIngestConfig{WriteTranscript: true, WriteTopics: true},
		}))
		got, code, err := retrieveMemorySearch(svc, serviceTestContext(t, "user-1", "user-1"), "mem-facts", MemorySearchRequest{
			Query: "Where is Alice?",
			Limit: 10,
		})
		if err != nil || code != common.CodeSuccess {
			t.Fatalf("Retrieve() code=%v err=%v", code, err)
		}
		wantResult := []string{"memory_facts", "memory_facts", memoryObservationType}
		if gotTypes := defaultTypesRowTypes(got); !slices.Equal(gotTypes, wantResult) {
			t.Fatalf("returned message types = %v, want %v", gotTypes, wantResult)
		}
		assertDefaultTypesRequests(t, engine.requests, []string{"memory_facts", memoryObservationType})
	})

	t.Run("facts default still honors explicit supplemental quotas", func(t *testing.T) {
		setupMemoryMessageTestDB(t)
		seedDefaultTypesMemory(t, "mem-facts", int64(dao.MemoryTypeRaw|dao.MemoryTypeFacts))
		setupDefaultTypesEmbeddingProvider(t, "user-1")
		rows := []map[string]interface{}{
			defaultTypesRow("fact-1", "memory_facts", "fact one", "2026-03-01 00:00:00", nil),
			defaultTypesRow("fact-2", "memory_facts", "fact two", "2026-03-01 01:00:00", nil),
			defaultTypesRow("fact-3", "memory_facts", "fact three", "2026-03-01 02:00:00", nil),
			defaultTypesRow("fact-4", "memory_facts", "fact four", "2026-03-01 03:00:00", nil),
			defaultTypesRow("topic-1", memoryTopicsMessageType, "topic one", "2026-03-02 00:00:00", nil),
			defaultTypesRow("tx-1", memoryTranscriptMessageType, "transcript one", "2026-03-03 00:00:00", nil),
			defaultTypesRow("tx-2", memoryTranscriptMessageType, "transcript two", "2026-03-03 01:00:00", nil),
		}
		for _, row := range rows {
			row["memory_id"] = "mem-facts"
		}
		engine := &defaultTypesSearchEngine{rows: rows}
		svc := NewMemoryService(dao.DB, engine, WithMemoryConfig(config.MemoryConfig{}))
		got, code, err := retrieveMemorySearch(svc, serviceTestContext(t, "user-1", "user-1"), "mem-facts", MemorySearchRequest{
			Query: "Where is Alice?",
			Limit: 8,
			Overrides: MemorySearchOverrides{
				Arms:            new("bm25"),
				TranscriptQuota: new(2),
			},
		})
		if err != nil || code != common.CodeSuccess {
			t.Fatalf("Retrieve() code=%v err=%v", code, err)
		}
		transcripts, facts := 0, 0
		for _, row := range got {
			switch memoryStringParam(row["message_type"]) {
			case memoryTranscriptMessageType:
				transcripts++
			case "memory_facts":
				facts++
			}
		}
		if transcripts != 2 || facts != 4 {
			t.Fatalf("returned transcripts=%d facts=%d, want 2/4 (rows=%v)", transcripts, facts, defaultTypesRowTypes(got))
		}
		sawTopics, sawTranscript := false, false
		for _, req := range engine.requests {
			types := splitFilterValues(req.Filter["message_type"])
			if len(types) == 1 && types[0] == memoryTopicsMessageType {
				sawTopics = true
			}
			if len(types) == 1 && types[0] == memoryTranscriptMessageType {
				sawTranscript = true
			}
		}
		if !sawTopics || !sawTranscript {
			t.Fatalf("supplemental reads topics=%v transcript=%v, want both", sawTopics, sawTranscript)
		}
	})

	t.Run("explicit types win in both memories and validation unchanged", func(t *testing.T) {
		setupMemoryMessageTestDB(t)
		seedDefaultTypesMemory(t, "mem-raw", int64(dao.MemoryTypeRaw))
		seedDefaultTypesMemory(t, "mem-facts", int64(dao.MemoryTypeRaw|dao.MemoryTypeFacts))
		setupDefaultTypesEmbeddingProvider(t, "user-1")
		engine := &defaultTypesSearchEngine{rows: []map[string]interface{}{
			defaultTypesRow("raw-raw", "raw", "raw row", "2026-03-01 00:00:00", map[string]interface{}{"memory_id": "mem-raw"}),
			defaultTypesRow("facts-raw", "memory_facts", "fact row", "2026-03-01 00:00:00", map[string]interface{}{"memory_id": "mem-raw"}),
			defaultTypesRow("raw-facts", "raw", "raw row", "2026-03-01 00:00:00", map[string]interface{}{"memory_id": "mem-facts"}),
			defaultTypesRow("facts-facts", "memory_facts", "fact row", "2026-03-01 00:00:00", map[string]interface{}{"memory_id": "mem-facts"}),
		}}
		svc := NewMemoryService(dao.DB, engine, WithMemoryConfig(config.MemoryConfig{}))
		ctx := serviceTestContext(t, "user-1", "user-1")

		rows, code, err := retrieveMemorySearch(svc, ctx, "mem-raw", MemorySearchRequest{Query: "Where is Alice?", Types: []string{"memory_facts"}})
		if err != nil || code != common.CodeSuccess || len(rows) != 1 || memoryStringParam(rows[0]["message_id"]) != "facts-raw" {
			t.Fatalf("raw-only explicit types rows=%v code=%v err=%v", rows, code, err)
		}
		assertDefaultTypesRequests(t, engine.requests, []string{"memory_facts"})

		engine.requests = nil
		rows, code, err = retrieveMemorySearch(svc, ctx, "mem-facts", MemorySearchRequest{Query: "Where is Alice?", Types: []string{"raw"}})
		if err != nil || code != common.CodeSuccess || len(rows) != 1 || memoryStringParam(rows[0]["message_id"]) != "raw-facts" {
			t.Fatalf("facts explicit types rows=%v code=%v err=%v", rows, code, err)
		}
		assertDefaultTypesRequests(t, engine.requests, []string{"raw"})

		if _, code, err := retrieveMemorySearch(svc, ctx, "mem-raw", MemorySearchRequest{Types: []string{"unknown"}}); err == nil || code != common.CodeArgumentError {
			t.Fatalf("unknown type code=%v err=%v, want argument error", code, err)
		}
		if _, code, err := retrieveMemorySearch(svc, ctx, "mem-raw", MemorySearchRequest{
			Types:     []string{"memory_facts"},
			Overrides: MemorySearchOverrides{TopicQuota: new(1)},
		}); err == nil || code != common.CodeArgumentError || !strings.Contains(err.Error(), "topic_quota requires memory_topics in types") {
			t.Fatalf("quota conflict code=%v err=%v, want original validation error", code, err)
		}
	})
}

func TestAnswerAndRetrieveShareRawOnlyDefaultScope(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedDefaultTypesMemory(t, "mem-raw", int64(dao.MemoryTypeRaw))
	prompts := setupMemoryAnswerChatProvider(t, "user-1")
	setupDefaultTypesEmbeddingProvider(t, "user-1")
	longContent := strings.Repeat("好", 3000)
	engine := &defaultTypesSearchEngine{rows: []map[string]interface{}{
		defaultTypesRow("raw-3", "raw", longContent, "2026-03-03 00:00:00", nil),
		defaultTypesRow("raw-2", "raw", "short two", "2026-03-02 00:00:00", nil),
		defaultTypesRow("raw-1", "raw", "short one", "2026-03-01 00:00:00", nil),
		defaultTypesRow("tx-1", memoryTranscriptMessageType, "transcript content", "2026-03-04 00:00:00", nil),
	}}
	svc := NewMemoryService(dao.DB, engine, WithMemoryConfig(config.MemoryConfig{}))
	ctx := serviceTestContext(t, "user-1", "user-1")
	scope := func(req *enginetypes.SearchRequest) bool {
		if req.Filter["agent_id"] != "agent-1" || req.Filter["session_id"] != "session-1" || req.Filter["user_id"] != "user-1" {
			return false
		}
		return true
	}
	assertRawOnlyRequests := func(requests []*enginetypes.SearchRequest) {
		t.Helper()
		checked := 0
		for _, req := range requests {
			types := splitFilterValues(req.Filter["message_type"])
			if slices.Equal(types, []string{memoryEntityMessageType}) {
				continue
			}
			checked++
			if !slices.Equal(types, []string{"raw"}) || !scope(req) {
				t.Fatalf("raw-only recall filter = %v, scope filter = %v", types, req.Filter)
			}
		}
		if checked == 0 {
			t.Fatal("no raw-only recall request recorded")
		}
	}

	rows, code, err := retrieveMemorySearch(svc, ctx, "mem-raw", MemorySearchRequest{
		Query:     "Where is Alice?",
		Limit:     2,
		AgentID:   "agent-1",
		SessionID: "session-1",
		UserID:    "user-1",
	})
	if err != nil || code != common.CodeSuccess || len(rows) != 2 {
		t.Fatalf("Retrieve() rows=%v code=%v err=%v", rows, code, err)
	}
	if memoryStringParam(rows[0]["message_id"]) != "raw-3" || memoryStringParam(rows[1]["message_id"]) != "raw-2" {
		t.Fatalf("Retrieve() ids = %s,%s, want raw-3,raw-2", rows[0]["message_id"], rows[1]["message_id"])
	}
	trimmed := memoryStringParam(rows[0]["content"])
	if trimmed == longContent || !strings.Contains(trimmed, "... [omitted") || utf8.RuneCountInString(trimmed) > 1300 {
		t.Fatalf("Retrieve() raw content not trimmed to default bound: %d runes", utf8.RuneCountInString(trimmed))
	}
	assertRawOnlyRequests(engine.requests)

	page, code, err := retrieveMemorySearch(svc, ctx, "mem-raw", MemorySearchRequest{
		Query:     "Where is Alice?",
		Limit:     1,
		Offset:    1,
		AgentID:   "agent-1",
		SessionID: "session-1",
		UserID:    "user-1",
	})
	if err != nil || code != common.CodeSuccess || len(page) != 1 || memoryStringParam(page[0]["message_id"]) != "raw-2" {
		t.Fatalf("paged Retrieve() rows=%v code=%v err=%v, want raw-2", page, code, err)
	}

	retrieveRequests := len(engine.requests)
	answer, err := svc.AnswerMemory(ctx, "mem-raw", &AnswerMemoryRequest{
		Question:  "Where is Alice?",
		TopN:      2,
		AgentID:   "agent-1",
		SessionID: "session-1",
		UserID:    "user-1",
		LLMID:     "answer-model",
	})
	if err != nil {
		t.Fatalf("AnswerMemory: %v", err)
	}
	if len(answer.BasedOn) != len(rows) {
		t.Fatalf("AnswerMemory based_on = %d rows, want %d", len(answer.BasedOn), len(rows))
	}
	for i, ref := range answer.BasedOn {
		if ref.MessageID != memoryStringParam(rows[i]["message_id"]) || ref.MessageType != "raw" {
			t.Fatalf("based_on[%d] = %+v, want raw row %s", i, ref, rows[i]["message_id"])
		}
		if ref.MessageID == "raw-3" && (ref.Text == longContent || !strings.Contains(ref.Text, "... [omitted") || utf8.RuneCountInString(ref.Text) >= utf8.RuneCountInString(trimmed)) {
			t.Fatalf("AnswerMemory raw text not compacted relative to Retrieve: %d runes", utf8.RuneCountInString(ref.Text))
		}
		if ref.MessageID == "raw-2" && ref.Text != "short two" {
			t.Fatalf("AnswerMemory short raw text = %q, want short two", ref.Text)
		}
	}
	assertRawOnlyRequests(engine.requests[retrieveRequests:])
	readMemoryAnswerPrompt(t, prompts)

	engine.requests = nil
	searchRows, code, err := svc.SearchMessages(ctx, MemorySearchRequest{
		MemoryIDs:                []string{"mem-raw"},
		AgentID:                  "agent-1",
		SessionID:                "session-1",
		UserID:                   "user-1",
		Query:                    "Where is Alice?",
		Limit:                    5,
		SimilarityThreshold:      new(0.2),
		KeywordsSimilarityWeight: new(0.7),
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("SearchMessages() code=%v err=%v", code, err)
	}
	foundTrimmedRaw := false
	for _, row := range searchRows {
		if memoryStringParam(row["message_type"]) != "raw" {
			t.Fatalf("SearchMessages() returned hidden derived type %q", row["message_type"])
		}
		if memoryStringParam(row["message_id"]) == "raw-3" {
			foundTrimmedRaw = true
			if content := memoryStringParam(row["content"]); content == longContent || !strings.Contains(content, "... [omitted") || utf8.RuneCountInString(content) > 1300 {
				t.Fatalf("SearchMessages() non-empty query did not trim raw to the default bound: %d runes", utf8.RuneCountInString(content))
			}
		}
	}
	if !foundTrimmedRaw {
		t.Fatalf("SearchMessages() rows = %v, missing raw-3", searchRows)
	}
	for _, req := range engine.requests {
		types := splitFilterValues(req.Filter["message_type"])
		if slices.Equal(types, []string{memoryEntityMessageType}) {
			continue
		}
		if !slices.Equal(types, []string{"raw"}) {
			t.Fatalf("SearchMessages() automatic policy sent message_type = %v, want [raw]", types)
		}
		if !scope(req) {
			t.Fatalf("SearchMessages() lost scope filter: %v", req.Filter)
		}
	}

	engine.requests = nil
	fullRows, code, err := svc.SearchMessages(ctx, MemorySearchRequest{
		MemoryIDs:     []string{"mem-raw"},
		AgentID:       "agent-1",
		SessionID:     "session-1",
		UserID:        "user-1",
		Query:         "Where is Alice?",
		Limit:         5,
		RawAgentChars: new(0),
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("SearchMessages(raw_agent_chars=0) code=%v err=%v", code, err)
	}
	foundFullRaw := false
	for _, row := range fullRows {
		if memoryStringParam(row["message_id"]) == "raw-3" {
			foundFullRaw = true
			if memoryStringParam(row["content"]) != longContent {
				t.Fatalf("explicit raw_agent_chars=0 did not return full raw: %d runes", utf8.RuneCountInString(memoryStringParam(row["content"])))
			}
		}
	}
	if !foundFullRaw {
		t.Fatalf("SearchMessages(raw_agent_chars=0) rows = %v, missing raw-3", fullRows)
	}

	engine.requests = nil
	browseRows, code, err := svc.SearchMessages(ctx, MemorySearchRequest{
		MemoryIDs: []string{"mem-raw"},
		AgentID:   "agent-1",
		SessionID: "session-1",
		UserID:    "user-1",
		Query:     "   ",
		Limit:     5,
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("SearchMessages(empty query) code=%v err=%v", code, err)
	}
	foundBrowseFullRaw := false
	for _, row := range browseRows {
		if memoryStringParam(row["message_id"]) == "raw-3" {
			foundBrowseFullRaw = true
			if memoryStringParam(row["content"]) != longContent {
				t.Fatalf("empty query changed the raw content contract: %d runes", utf8.RuneCountInString(memoryStringParam(row["content"])))
			}
		}
	}
	if !foundBrowseFullRaw {
		t.Fatalf("SearchMessages(empty query) rows = %v, missing raw-3", browseRows)
	}
	for _, req := range engine.requests {
		types := splitFilterValues(req.Filter["message_type"])
		if slices.Equal(types, []string{memoryEntityMessageType}) {
			continue
		}
		if len(types) != 0 {
			t.Fatalf("empty query without types sent message_type = %v", types)
		}
		if len(req.MatchExprs) != 0 {
			t.Fatalf("empty query built match expressions: %v", req.MatchExprs)
		}
		if !scope(req) {
			t.Fatalf("empty query lost scope filter: %v", req.Filter)
		}
	}
}
