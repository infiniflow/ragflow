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
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

type cascadeRecordingDocEngine struct {
	fakeChatDocEngine
	engineType string
	rows       map[string]map[string]any
	searches   []*enginetypes.SearchRequest
	updates    []struct {
		cond  map[string]any
		value map[string]any
	}
	dropCalls int
	delCalls  int
}

func (e *cascadeRecordingDocEngine) GetType() string {
	if e.engineType != "" {
		return e.engineType
	}
	return "elasticsearch"
}

func (e *cascadeRecordingDocEngine) GetChunk(_ context.Context, _ string, docID string, _ []string) (any, error) {
	row, ok := e.rows[docID]
	if !ok {
		return nil, enginetypes.ErrDocumentNotFound
	}
	cp := make(map[string]any, len(row))
	for k, v := range row {
		cp[k] = v
	}
	return cp, nil
}

func (e *cascadeRecordingDocEngine) Search(_ context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	e.searches = append(e.searches, req)
	var matched []map[string]any
	for _, row := range e.rows {
		if req.Filter != nil {
			if types, ok := req.Filter["message_type"].([]string); ok {
				rowType := memoryStringParam(row["message_type"])
				found := false
				for _, t := range types {
					if rowType == t {
						found = true
						break
					}
				}
				if !found {
					continue
				}
			}
			if sourceIDs, ok := req.Filter["source_id"].([]any); ok {
				rowSource := memoryMessageKey(row["source_id"])
				found := false
				for _, sid := range sourceIDs {
					if rowSource == memoryMessageKey(sid) {
						found = true
						break
					}
				}
				if !found {
					continue
				}
			}
			excluded := false
			for _, ex := range enginetypes.FilterExclusions(req.Filter["must_not"]) {
				if field, ok := ex["exists"].(string); ok {
					if strings.TrimSpace(memoryStringParam(row[field])) != "" {
						excluded = true
						break
					}
				}
				if types, ok := ex["message_type"].([]string); ok {
					rowType := memoryStringParam(row["message_type"])
					for _, t := range types {
						if rowType == t {
							excluded = true
							break
						}
					}
				}
			}
			if excluded {
				continue
			}
		}
		cp := make(map[string]any, len(row))
		for k, v := range row {
			cp[k] = v
		}
		matched = append(matched, cp)
	}
	// Deterministic order by message_id ASC.
	for i := 0; i < len(matched); i++ {
		for j := i + 1; j < len(matched); j++ {
			if memoryInt64Param(matched[i]["message_id"]) > memoryInt64Param(matched[j]["message_id"]) {
				matched[i], matched[j] = matched[j], matched[i]
			}
		}
	}
	total := int64(len(matched))
	start := req.Offset
	if start > len(matched) {
		return &enginetypes.SearchResult{Total: total}, nil
	}
	end := len(matched)
	if req.Limit > 0 && start+req.Limit < end {
		end = start + req.Limit
	}
	return &enginetypes.SearchResult{Chunks: matched[start:end], Total: total}, nil
}

func (e *cascadeRecordingDocEngine) UpdateChunks(_ context.Context, condition map[string]any, newValue map[string]any, _ string, _ string) error {
	condCopy := make(map[string]any, len(condition))
	for k, v := range condition {
		condCopy[k] = v
	}
	valCopy := make(map[string]any, len(newValue))
	for k, v := range newValue {
		valCopy[k] = v
	}
	e.updates = append(e.updates, struct {
		cond  map[string]any
		value map[string]any
	}{cond: condCopy, value: valCopy})

	var targets []string
	if id, ok := condition["id"].(string); ok {
		targets = []string{id}
	} else if ids, ok := condition["id"].([]string); ok {
		targets = ids
	}
	for _, id := range targets {
		row, ok := e.rows[id]
		if !ok {
			if len(targets) == 1 {
				return enginetypes.ErrDocumentNotFound
			}
			continue
		}
		for k, v := range newValue {
			row[k] = v
		}
	}
	return nil
}

func (e *cascadeRecordingDocEngine) DeleteChunks(_ context.Context, _ map[string]any, _ string, _ string) (int64, error) {
	e.delCalls++
	return 1, nil
}

func (e *cascadeRecordingDocEngine) DropChunkStore(_ context.Context, _ string, _ string) error {
	e.dropCalls++
	return nil
}

func TestForgetAndUpdateStatusCascadeDirectlyLinkedRowsOnly(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	pinned := time.Date(2026, 12, 23, 9, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	pinMemoryNow(t, pinned)
	ctx := serviceTestContext(t, "user-1", "user-1")

	rows := map[string]map[string]any{
		"mem-owned_100": {"id": "mem-owned_100", "message_id": int64(100), "message_type": "raw", "source_id": int64(0), "status": 1},
		"mem-owned_101": {
			"id": "mem-owned_101", "message_id": int64(101), "message_type": "memory_facts", "source_id": int64(100), "status": 1,
			"meta": encodeMemoryRowMeta(memoryRowMeta{Sources: []memoryFactSource{{RawMessageID: "100", WindowID: "t#0"}, {RawMessageID: "100", WindowID: "t#1"}}}),
		},
		"mem-owned_102": {"id": "mem-owned_102", "message_id": int64(102), "message_type": memoryTopicsMessageType, "source_id": int64(100), "status": 1},
		"mem-owned_103": {"id": "mem-owned_103", "message_id": int64(103), "message_type": memoryTranscriptMessageType, "source_id": int64(100), "status": 1},
		"mem-owned_104": {"id": "mem-owned_104", "message_id": int64(104), "message_type": memoryTranscriptMessageType, "source_id": int64(0), "status": 1},
		"mem-owned_105": {"id": "mem-owned_105", "message_id": int64(105), "message_type": memoryObservationType, "source_id": int64(100), "status": 1},
		"mem-owned_106": {"id": "mem-owned_106", "message_id": int64(106), "message_type": memoryEntityMessageType, "source_id": int64(100), "status": 1},
		"mem-owned_107": {"id": "mem-owned_107", "message_id": int64(107), "message_type": memoryLinkMessageType, "source_id": int64(100), "status": 1},
		"mem-owned_108": {"id": "mem-owned_108", "message_id": int64(108), "message_type": "memory_facts", "source_id": int64(100), "status": 1, "forget_at": "2026-01-01 00:00:00"},
	}
	store := &cascadeRecordingDocEngine{rows: rows}
	svc := NewMemoryService(dao.DB, store)

	// Disable raw -> cascades status=0 to facts, topics, transcript(source_id=100).
	if ok, err := svc.UpdateMessageStatus(ctx, "mem-owned", 100, false); err != nil || !ok {
		t.Fatalf("disable raw = (%v, %v), want (true, nil)", ok, err)
	}
	for _, id := range []string{"mem-owned_100", "mem-owned_101", "mem-owned_102", "mem-owned_103"} {
		if rows[id]["status"] != 0 {
			t.Fatalf("%s status = %v, want 0", id, rows[id]["status"])
		}
	}
	for _, id := range []string{"mem-owned_104", "mem-owned_105", "mem-owned_106", "mem-owned_107"} {
		if rows[id]["status"] != 1 {
			t.Fatalf("%s status = %v, want untouched 1", id, rows[id]["status"])
		}
	}

	// Re-enable raw -> only restores target row itself, no reverse cascade.
	if ok, err := svc.UpdateMessageStatus(ctx, "mem-owned", 100, true); err != nil || !ok {
		t.Fatalf("enable raw = (%v, %v), want (true, nil)", ok, err)
	}
	if rows["mem-owned_100"]["status"] != 1 {
		t.Fatalf("raw status = %v, want 1", rows["mem-owned_100"]["status"])
	}
	for _, id := range []string{"mem-owned_101", "mem-owned_102", "mem-owned_103"} {
		if rows[id]["status"] != 0 {
			t.Fatalf("%s status = %v, want still 0 (no reverse cascade)", id, rows[id]["status"])
		}
	}

	// Forget raw -> cascades forget_at/forget_at_flt to facts, topics, transcript(source_id=100);
	// leaves already-forgotten timestamp, legacy source_id=0 transcript, observation, entity, link untouched.
	if err := svc.ForgetMessage(ctx, "mem-owned", 100); err != nil {
		t.Fatalf("ForgetMessage error = %v", err)
	}
	wantForget := "2026-12-23 09:00:00"
	for _, id := range []string{"mem-owned_100", "mem-owned_101", "mem-owned_102", "mem-owned_103"} {
		if rows[id]["forget_at"] != wantForget || rows[id]["forget_at_flt"] != pinned.UnixMilli() {
			t.Fatalf("%s forget fields = (%v, %v), want (%s, %d)", id, rows[id]["forget_at"], rows[id]["forget_at_flt"], wantForget, pinned.UnixMilli())
		}
	}
	if rows["mem-owned_108"]["forget_at"] != "2026-01-01 00:00:00" {
		t.Fatalf("already-forgotten fact timestamp overwritten: %v", rows["mem-owned_108"]["forget_at"])
	}
	for _, id := range []string{"mem-owned_104", "mem-owned_105", "mem-owned_106", "mem-owned_107"} {
		if _, set := rows[id]["forget_at"]; set {
			t.Fatalf("%s unexpectedly forgotten: %v", id, rows[id]["forget_at"])
		}
	}

	// Disabling a non-raw fact must not trigger a cascade search.
	beforeSearches := len(store.searches)
	if ok, err := svc.UpdateMessageStatus(ctx, "mem-owned", 101, false); err != nil || !ok {
		t.Fatalf("disable fact = (%v, %v)", ok, err)
	}
	if len(store.searches) != beforeSearches {
		t.Fatalf("disabling a fact issued %d cascade searches, want 0", len(store.searches)-beforeSearches)
	}
}

func TestCascadeDerivedMessageUpdatePaginatesOverBatchLimit(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	ctx := serviceTestContext(t, "user-1", "user-1")

	rows := map[string]map[string]any{
		"mem-owned_500": {"id": "mem-owned_500", "message_id": int64(500), "message_type": "raw", "source_id": int64(0), "status": 1},
	}
	const totalChildren = 260
	for i := 1; i <= totalChildren; i++ {
		id := fmt.Sprintf("mem-owned_%d", 500+i)
		rows[id] = map[string]any{"id": id, "message_id": int64(500 + i), "message_type": "memory_facts", "source_id": int64(500), "status": 1}
	}
	store := &cascadeRecordingDocEngine{rows: rows}
	svc := NewMemoryService(dao.DB, store)
	if err := svc.ForgetMessage(ctx, "mem-owned", 500); err != nil {
		t.Fatalf("ForgetMessage paginated error = %v", err)
	}
	if len(store.searches) != 2 {
		t.Fatalf("cascade searches = %d, want 2 pages for %d children", len(store.searches), totalChildren)
	}
	for i := 1; i <= totalChildren; i++ {
		id := fmt.Sprintf("mem-owned_%d", 500+i)
		if memoryStringParam(rows[id]["forget_at"]) == "" {
			t.Fatalf("child %s was not forgotten across pagination boundary", id)
		}
	}
}

func TestUpsertMemoryEntitiesSkipsForgottenAndDisabledRows(t *testing.T) {
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", TenantID: "tenant-1"}}
	const earlier = "2026-01-01 00:00:00"
	const recent = "2026-12-23 10:00:00"
	old := []map[string]any{
		{"id": memoryEntityDocID(mem.ID, "forgotten"), "content": "Forgotten", "forget_at": earlier, "status": true},
		{"id": memoryEntityDocID(mem.ID, "disabled-bool"), "content": "DisabledBool", "status": false},
		{"id": memoryEntityDocID(mem.ID, "disabled-int"), "content": "DisabledInt", "status": 0},
		{"id": memoryEntityDocID(mem.ID, "disabled-str"), "content": "DisabledStr", "status": "0"},
		{"id": memoryEntityDocID(mem.ID, "active"), "content": "Active", "status": true, "valid_at": earlier,
			"meta": encodeMemoryRowMeta(memoryRowMeta{SourceMessageIDs: []int64{1}, Aliases: []string{"old-alias"}})},
	}
	backend := &memoryGraphDocEngine{lookupRows: old}
	svc := NewMemoryMessageService(NewMemoryService(nil, backend))
	svc.upsertMemoryEntities(t.Context(), mem, MemoryMessage{}, []memoryEntityAggregate{
		{Key: "forgotten", Name: "Forgotten", FirstSeen: recent, LastSeen: recent, MessageIDs: []int64{2}},
		{Key: "disabled-bool", Name: "DisabledBool", FirstSeen: recent, LastSeen: recent, MessageIDs: []int64{2}},
		{Key: "disabled-int", Name: "DisabledInt", FirstSeen: recent, LastSeen: recent, MessageIDs: []int64{2}},
		{Key: "disabled-str", Name: "DisabledStr", FirstSeen: recent, LastSeen: recent, MessageIDs: []int64{2}},
		{Key: "active", Name: "Active", FirstSeen: recent, LastSeen: recent, MessageIDs: []int64{2}, Aliases: []string{"new-alias"}},
	}, memoryGraphTestTime(t, recent))

	if len(backend.searches) != 1 {
		t.Fatalf("expected 1 lookup search, got %d", len(backend.searches))
	}
	for _, wantField := range []string{"forget_at", "status"} {
		found := false
		for _, f := range backend.searches[0].SelectFields {
			if f == wantField {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("entity lookup SelectFields = %v, missing %s", backend.searches[0].SelectFields, wantField)
		}
	}
	if len(backend.inserted) != 1 || backend.inserted[0]["content"] != "Active" {
		t.Fatalf("inserted = %v, want only Active entity", backend.inserted)
	}
	meta := decodeMemoryRowMeta(backend.inserted[0]["meta"])
	if !reflect.DeepEqual(meta.SourceMessageIDs, []int64{1, 2}) || !reflect.DeepEqual(meta.Aliases, []string{"new-alias", "old-alias"}) {
		t.Fatalf("active entity meta = %+v, want merged IDs and aliases", meta)
	}
}

func TestConsolidationFailureCountAndObservationListFilters(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	if err := dao.NewMemoryConsolidationDAO().Save(t.Context(), dao.DB, &entity.MemoryConsolidation{
		MemoryID: "mem-owned", Status: entity.MemoryConsolidationIdle,
	}, memoryNow()); err != nil {
		t.Fatal(err)
	}
	store := &cascadeRecordingDocEngine{rows: map[string]map[string]any{}}
	svc := NewMemoryService(dao.DB, store)
	mem := &entity.Memory{ID: "mem-owned", TenantID: "user-1"}

	if _, err := svc.countConsolidationFailures(t.Context(), mem); err != nil {
		t.Fatalf("countConsolidationFailures: %v", err)
	}
	if _, err := svc.listMemoryObservations(t.Context(), mem, 10); err != nil {
		t.Fatalf("listMemoryObservations: %v", err)
	}
	if len(store.searches) != 2 {
		t.Fatalf("searches = %d, want 2", len(store.searches))
	}

	failFilter := store.searches[0].Filter
	if failFilter["status"] != 1 {
		t.Fatalf("countConsolidationFailures status filter = %v, want 1", failFilter["status"])
	}
	if ex := enginetypes.FilterExclusions(failFilter["must_not"]); len(ex) != 1 || ex[0]["exists"] != "forget_at" {
		t.Fatalf("countConsolidationFailures must_not = %#v, want [exists: forget_at]", failFilter["must_not"])
	}

	obsFilter := store.searches[1].Filter
	if obsFilter["status"] != 1 {
		t.Fatalf("listMemoryObservations status filter = %v, want 1", obsFilter["status"])
	}
	obsEx := enginetypes.FilterExclusions(obsFilter["must_not"])
	var hasForget, hasInvalid bool
	for _, clause := range obsEx {
		if clause["exists"] == "forget_at" {
			hasForget = true
		}
		if clause["exists"] == "invalid_at" {
			hasInvalid = true
		}
	}
	if !hasForget || !hasInvalid {
		t.Fatalf("listMemoryObservations must_not = %#v, want both forget_at and invalid_at exclusions", obsFilter["must_not"])
	}
}

func TestGetRecentMessagesAndListMemoryMessagesExclusions(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	ctx := serviceTestContext(t, "user-1", "user-1")

	rows := map[string]map[string]any{
		"mem-owned_1": {"id": "mem-owned_1", "message_id": int64(1), "message_type": "raw", "source_id": int64(0), "status": 1, "valid_at": "2026-12-01 00:00:00"},
		"mem-owned_2": {"id": "mem-owned_2", "message_id": int64(2), "message_type": "memory_facts", "source_id": int64(1), "status": 1, "valid_at": "2026-12-01 00:01:00"},
		"mem-owned_3": {"id": "mem-owned_3", "message_id": int64(3), "message_type": memoryTopicsMessageType, "source_id": int64(1), "status": 1, "valid_at": "2026-12-01 00:02:00"},
		"mem-owned_4": {"id": "mem-owned_4", "message_id": int64(4), "message_type": memoryTranscriptMessageType, "source_id": int64(1), "status": 1, "valid_at": "2026-12-01 00:03:00"},
		"mem-owned_5": {"id": "mem-owned_5", "message_id": int64(5), "message_type": memoryEntityMessageType, "source_id": int64(1), "status": 1, "valid_at": "2026-12-01 00:04:00"},
		"mem-owned_6": {"id": "mem-owned_6", "message_id": int64(6), "message_type": memoryLinkMessageType, "source_id": int64(1), "status": 1, "valid_at": "2026-12-01 00:05:00"},
	}
	store := &cascadeRecordingDocEngine{rows: rows}
	svc := NewMemoryService(dao.DB, store)

	if _, code, err := svc.GetMessages(ctx, []string{"mem-owned"}, "", "", 10); err != nil || code != common.CodeSuccess {
		t.Fatalf("GetMessages = (%v, %v)", code, err)
	}
	recentReq := store.searches[0]
	if recentReq.Filter["status"] != 1 {
		t.Fatalf("GetRecentMessages status filter = %v, want 1", recentReq.Filter["status"])
	}
	if !reflect.DeepEqual(recentReq.Filter["must_not"], memoryMessageExclusions(true)) {
		t.Fatalf("GetRecentMessages must_not = %#v, want %#v", recentReq.Filter["must_not"], memoryMessageExclusions(true))
	}

	mem, err := dao.NewMemoryDAO().GetByID(ctx, dao.DB, "mem-owned")
	if err != nil {
		t.Fatal(err)
	}
	store.searches = nil
	listed, err := svc.listMemoryMessages(ctx, mem, nil, "sess", 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(store.searches) != 2 {
		t.Fatalf("listMemoryMessages searches = %d, want 2", len(store.searches))
	}
	if store.searches[0].Filter["session_id_contains"] != "sess" {
		t.Fatalf("rawReq session_id_contains = %v, want sess", store.searches[0].Filter["session_id_contains"])
	}
	extractReq := store.searches[1]
	if extractReq.Limit != 512 {
		t.Fatalf("extractReq Limit = %d, want 512", extractReq.Limit)
	}
	extractEx := enginetypes.FilterExclusions(extractReq.Filter["must_not"])
	if len(extractEx) != 1 || !reflect.DeepEqual(extractEx[0]["message_type"], []string{memoryTranscriptMessageType}) {
		t.Fatalf("extractReq must_not = %#v, want exclude memory_transcript only", extractReq.Filter["must_not"])
	}
	rawList := listed["message_list"].([]map[string]any)
	extracts := rawList[0]["extract"].([]map[string]any)
	gotTypes := make(map[string]bool, len(extracts))
	for _, ex := range extracts {
		gotTypes[memoryStringParam(ex["message_type"])] = true
	}
	if gotTypes[memoryTranscriptMessageType] || !gotTypes["memory_facts"] || !gotTypes[memoryTopicsMessageType] {
		t.Fatalf("raw.extract types = %v, want facts and topics without transcript", gotTypes)
	}
}

func TestUpdateMemoryModelConfigSyncAndClear(t *testing.T) {
	const (
		tenantID   = "sync-tenant"
		providerID = "sync-provider"
		instanceID = "sync-instance"
		llm1Ref    = "chat-1@default@OpenAI"
		llm2Ref    = "chat-2@default@OpenAI"
		embd1Ref   = "embd-1@default@OpenAI"
		embd2Ref   = "embd-2@default@OpenAI"
		dec1Ref    = "dec-1@default@OpenAI"
		dec2Ref    = "dec-2@default@OpenAI"
		rr1Ref     = "rr-1@default@OpenAI"
		rr2Ref     = "rr-2@default@OpenAI"
		builtinRef = "BAAI/bge-small-en-v1.5@Local@Builtin"
	)

	seed := func(t *testing.T) (*MemoryService, context.Context) {
		t.Helper()
		setupMemoryMessageTestDB(t)
		if err := dao.DB.Create(&entity.TenantModelProvider{ID: providerID, UserID: tenantID, ProviderName: "OpenAI", TenantID: tenantID}).Error; err != nil {
			t.Fatal(err)
		}
		if err := dao.DB.Create(&entity.TenantModelInstance{ID: instanceID, InstanceName: "default", ProviderID: providerID, APIKey: "k", Status: "active"}).Error; err != nil {
			t.Fatal(err)
		}
		for _, m := range []struct {
			id, name string
			typ      entity.ModelType
		}{
			{"llm-1", "chat-1", entity.ModelTypeChat},
			{"llm-2", "chat-2", entity.ModelTypeChat},
			{"embd-1", "embd-1", entity.ModelTypeEmbedding},
			{"embd-2", "embd-2", entity.ModelTypeEmbedding},
			{"dec-1", "dec-1", entity.ModelTypeDecision},
			{"dec-2", "dec-2", entity.ModelTypeDecision},
			{"rr-1", "rr-1", entity.ModelTypeRerank},
			{"rr-2", "rr-2", entity.ModelTypeRerank},
		} {
			if err := dao.DB.Create(&entity.TenantModel{
				ID: m.id, ModelName: m.name, ProviderID: providerID, InstanceID: instanceID,
				ModelType: int(m.typ), Status: "active",
			}).Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := dao.DB.Create(&entity.Memory{
			ID: "mem-sync", Name: "sync", TenantID: tenantID, UserID: tenantID,
			MemoryType: dao.MemoryTypeRaw, StorageType: "table", Permissions: "me", MemorySize: MemorySizeLimit,
			LLMID: "llm-1", TenantLLMID: ptrString("llm-1"),
			EmbdID: "embd-1", TenantEmbdID: ptrString("embd-1"),
			DecisionID: ptrString(dec1Ref), TenantDecisionID: ptrString("dec-1"),
			RerankID: ptrString(rr1Ref), TenantRerankID: ptrString("rr-1"),
		}).Error; err != nil {
			t.Fatal(err)
		}
		ctx := serviceTestContext(t, tenantID, tenantID)
		return NewMemoryService(dao.DB, &cascadeRecordingDocEngine{rows: map[string]map[string]any{}}), ctx
	}

	assertPtr := func(t *testing.T, name string, got, want *string) {
		t.Helper()
		if (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Fatalf("%s = %v, want %v", name, got, want)
		}
	}

	cases := []struct {
		name        string
		req         UpdateMemoryRequest
		wantErr     bool
		wantLLM     string
		wantTLLM    *string
		wantEmbd    string
		wantTEmbd   *string
		wantDec     *string
		wantTDec    *string
		wantRerank  *string
		wantTRerank *string
	}{
		{
			name:        "update llm_id syncs tenant_llm_id",
			req:         UpdateMemoryRequest{LLMID: ptrString(llm2Ref)},
			wantLLM:     "llm-2",
			wantTLLM:    ptrString("llm-2"),
			wantEmbd:    "embd-1",
			wantTEmbd:   ptrString("embd-1"),
			wantDec:     ptrString(dec1Ref),
			wantTDec:    ptrString("dec-1"),
			wantRerank:  ptrString(rr1Ref),
			wantTRerank: ptrString("rr-1"),
		},
		{
			name:        "update llm_id to unresolved clears old tenant_llm_id",
			req:         UpdateMemoryRequest{LLMID: ptrString("custom-unresolved@default@Other")},
			wantLLM:     "custom-unresolved@default@Other",
			wantTLLM:    nil,
			wantEmbd:    "embd-1",
			wantTEmbd:   ptrString("embd-1"),
			wantDec:     ptrString(dec1Ref),
			wantTDec:    ptrString("dec-1"),
			wantRerank:  ptrString(rr1Ref),
			wantTRerank: ptrString("rr-1"),
		},
		{
			name:        "update embd_id to builtin clears old tenant_embd_id",
			req:         UpdateMemoryRequest{EmbdID: ptrString(builtinRef)},
			wantLLM:     "llm-1",
			wantTLLM:    ptrString("llm-1"),
			wantEmbd:    builtinRef,
			wantTEmbd:   nil,
			wantDec:     ptrString(dec1Ref),
			wantTDec:    ptrString("dec-1"),
			wantRerank:  ptrString(rr1Ref),
			wantTRerank: ptrString("rr-1"),
		},
		{
			name:        "gp- group ref kept and clears old tenant_llm_id",
			req:         UpdateMemoryRequest{LLMID: ptrString("gp-11111111111111111111111111111111"), TenantLLMID: ptrString("llm-1")},
			wantLLM:     "gp-11111111111111111111111111111111",
			wantTLLM:    nil,
			wantEmbd:    "embd-1",
			wantTEmbd:   ptrString("embd-1"),
			wantDec:     ptrString(dec1Ref),
			wantTDec:    ptrString("dec-1"),
			wantRerank:  ptrString(rr1Ref),
			wantTRerank: ptrString("rr-1"),
		},
		{
			name:        "gp- decision group ref kept and clears old tenant_decision_id",
			req:         UpdateMemoryRequest{DecisionID: ptrString("gp-22222222222222222222222222222222"), TenantDecisionID: ptrString("dec-1")},
			wantLLM:     "llm-1",
			wantTLLM:    ptrString("llm-1"),
			wantEmbd:    "embd-1",
			wantTEmbd:   ptrString("embd-1"),
			wantDec:     ptrString("gp-22222222222222222222222222222222"),
			wantTDec:    nil,
			wantRerank:  ptrString(rr1Ref),
			wantTRerank: ptrString("rr-1"),
		},
		{
			name:        "legal paired round-trip for all four models",
			req:         UpdateMemoryRequest{LLMID: ptrString(llm2Ref), TenantLLMID: ptrString("llm-2"), EmbdID: ptrString(embd2Ref), TenantEmbdID: ptrString("embd-2"), DecisionID: ptrString(dec2Ref), TenantDecisionID: ptrString("dec-2"), RerankID: ptrString(rr2Ref), TenantRerankID: ptrString("rr-2")},
			wantLLM:     "llm-2",
			wantTLLM:    ptrString("llm-2"),
			wantEmbd:    "embd-2",
			wantTEmbd:   ptrString("embd-2"),
			wantDec:     ptrString(dec2Ref),
			wantTDec:    ptrString("dec-2"),
			wantRerank:  ptrString(rr2Ref),
			wantTRerank: ptrString("rr-2"),
		},
		{
			name:    "conflicting llm pair rejected",
			req:     UpdateMemoryRequest{LLMID: ptrString(llm2Ref), TenantLLMID: ptrString("llm-1")},
			wantErr: true,
		},
		{
			name:    "conflicting unresolvable llm pair rejected",
			req:     UpdateMemoryRequest{LLMID: ptrString("missing@default@OpenAI"), TenantLLMID: ptrString("llm-1")},
			wantErr: true,
		},
		{
			name:    "conflicting builtin embd pair rejected",
			req:     UpdateMemoryRequest{EmbdID: ptrString(builtinRef), TenantEmbdID: ptrString("embd-1")},
			wantErr: true,
		},
		{
			name:    "conflicting decision pair rejected",
			req:     UpdateMemoryRequest{DecisionID: ptrString(dec2Ref), TenantDecisionID: ptrString("dec-1")},
			wantErr: true,
		},
		{
			name:    "conflicting rerank pair rejected",
			req:     UpdateMemoryRequest{RerankID: ptrString(rr2Ref), TenantRerankID: ptrString("rr-1")},
			wantErr: true,
		},
		{
			name:        "clear decision_id clears both columns even with stale tenant_decision_id",
			req:         UpdateMemoryRequest{DecisionID: ptrString(""), TenantDecisionID: ptrString("dec-1")},
			wantLLM:     "llm-1",
			wantTLLM:    ptrString("llm-1"),
			wantEmbd:    "embd-1",
			wantTEmbd:   ptrString("embd-1"),
			wantDec:     nil,
			wantTDec:    nil,
			wantRerank:  ptrString(rr1Ref),
			wantTRerank: ptrString("rr-1"),
		},
		{
			name:        "clear tenant_decision_id alone clears both columns",
			req:         UpdateMemoryRequest{TenantDecisionID: ptrString("")},
			wantLLM:     "llm-1",
			wantTLLM:    ptrString("llm-1"),
			wantEmbd:    "embd-1",
			wantTEmbd:   ptrString("embd-1"),
			wantDec:     nil,
			wantTDec:    nil,
			wantRerank:  ptrString(rr1Ref),
			wantTRerank: ptrString("rr-1"),
		},
		{
			name:        "clear rerank_id clears both columns",
			req:         UpdateMemoryRequest{RerankID: ptrString("")},
			wantLLM:     "llm-1",
			wantTLLM:    ptrString("llm-1"),
			wantEmbd:    "embd-1",
			wantTEmbd:   ptrString("embd-1"),
			wantDec:     ptrString(dec1Ref),
			wantTDec:    ptrString("dec-1"),
			wantRerank:  nil,
			wantTRerank: nil,
		},
		{
			name:        "clear tenant_rerank_id alone clears both columns",
			req:         UpdateMemoryRequest{TenantRerankID: ptrString("")},
			wantLLM:     "llm-1",
			wantTLLM:    ptrString("llm-1"),
			wantEmbd:    "embd-1",
			wantTEmbd:   ptrString("embd-1"),
			wantDec:     ptrString(dec1Ref),
			wantTDec:    ptrString("dec-1"),
			wantRerank:  nil,
			wantTRerank: nil,
		},
		{
			name:        "tenant_decision_id alone validates and syncs decision_id",
			req:         UpdateMemoryRequest{TenantDecisionID: ptrString("dec-2")},
			wantLLM:     "llm-1",
			wantTLLM:    ptrString("llm-1"),
			wantEmbd:    "embd-1",
			wantTEmbd:   ptrString("embd-1"),
			wantDec:     ptrString("dec-2"),
			wantTDec:    ptrString("dec-2"),
			wantRerank:  ptrString(rr1Ref),
			wantTRerank: ptrString("rr-1"),
		},
		{
			name:    "invalid tenant_decision_id alone rejected",
			req:     UpdateMemoryRequest{TenantDecisionID: ptrString("no-such-dec")},
			wantErr: true,
		},
		{
			name:        "tenant_rerank_id alone validates and syncs rerank_id",
			req:         UpdateMemoryRequest{TenantRerankID: ptrString("rr-2")},
			wantLLM:     "llm-1",
			wantTLLM:    ptrString("llm-1"),
			wantEmbd:    "embd-1",
			wantTEmbd:   ptrString("embd-1"),
			wantDec:     ptrString(dec1Ref),
			wantTDec:    ptrString("dec-1"),
			wantRerank:  ptrString("rr-2"),
			wantTRerank: ptrString("rr-2"),
		},
		{
			name:    "invalid tenant_rerank_id alone rejected",
			req:     UpdateMemoryRequest{TenantRerankID: ptrString("no-such-rr")},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, ctx := seed(t)
			_, err := svc.UpdateMemory(ctx, "mem-sync", &tc.req)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("UpdateMemory error = %v", err)
			}
			stored, err := dao.NewMemoryDAO().GetByID(ctx, dao.DB, "mem-sync")
			if err != nil {
				t.Fatal(err)
			}
			if stored.LLMID != tc.wantLLM {
				t.Fatalf("LLMID = %q, want %q", stored.LLMID, tc.wantLLM)
			}
			assertPtr(t, "TenantLLMID", stored.TenantLLMID, tc.wantTLLM)
			if stored.EmbdID != tc.wantEmbd {
				t.Fatalf("EmbdID = %q, want %q", stored.EmbdID, tc.wantEmbd)
			}
			assertPtr(t, "TenantEmbdID", stored.TenantEmbdID, tc.wantTEmbd)
			assertPtr(t, "DecisionID", stored.DecisionID, tc.wantDec)
			assertPtr(t, "TenantDecisionID", stored.TenantDecisionID, tc.wantTDec)
			assertPtr(t, "RerankID", stored.RerankID, tc.wantRerank)
			assertPtr(t, "TenantRerankID", stored.TenantRerankID, tc.wantTRerank)
		})
	}
}

func TestMemoryRuntimeModelRefPrecedence(t *testing.T) {
	t.Run("decision and rerank refs prefer primary over stale tenant id", func(t *testing.T) {
		cases := []struct {
			name        string
			mem         *entity.Memory
			wantDec     string
			wantRerank  string
			wantEnabled bool
		}{
			{"primary wins over stale tenant", &entity.Memory{DecisionID: ptrString("dec-new"), TenantDecisionID: ptrString("dec-old"), RerankID: ptrString("rr-new"), TenantRerankID: ptrString("rr-old")}, "dec-new", "rr-new", true},
			{"fallback when primary empty", &entity.Memory{DecisionID: ptrString(" "), TenantDecisionID: ptrString("dec-old"), RerankID: ptrString(""), TenantRerankID: ptrString("rr-old")}, "dec-old", "rr-old", true},
			{"both cleared", &entity.Memory{}, "", "", false},
			{"group ref wins over stale tenant", &entity.Memory{DecisionID: ptrString("gp-22222222222222222222222222222222"), TenantDecisionID: ptrString("dec-old"), RerankID: ptrString("gp-33333333333333333333333333333333"), TenantRerankID: ptrString("rr-old")}, "gp-22222222222222222222222222222222", "gp-33333333333333333333333333333333", true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := memoryDecisionRef(tc.mem); got != tc.wantDec {
					t.Fatalf("memoryDecisionRef = %q, want %q", got, tc.wantDec)
				}
				if got := modelReferenceOf(&CreateMemoryResponse{Memory: *tc.mem}); got != tc.wantDec {
					t.Fatalf("modelReferenceOf = %q, want %q", got, tc.wantDec)
				}
				if got := memoryRerankRef(tc.mem); got != tc.wantRerank {
					t.Fatalf("memoryRerankRef = %q, want %q", got, tc.wantRerank)
				}
				if got := memoryRerankEnabled(tc.mem); got != tc.wantEnabled {
					t.Fatalf("memoryRerankEnabled = %v, want %v", got, tc.wantEnabled)
				}
			})
		}
	})

	t.Run("chat, answer, and triage target prefer primary model id", func(t *testing.T) {
		setupMemoryMessageTestDB(t)
		var mu sync.Mutex
		var requestedModels []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Model string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			requestedModels = append(requestedModels, body.Model)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"{\"answer\":\"ok\"}"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
		}))
		defer server.Close()

		const tenantID = "prec-tenant"
		extra, _ := json.Marshal(map[string]any{"base_url": server.URL})
		if err := dao.DB.Create(&entity.TenantModelProvider{ID: "p", UserID: tenantID, ProviderName: "OpenAI-API-Compatible", TenantID: tenantID}).Error; err != nil {
			t.Fatal(err)
		}
		if err := dao.DB.Create(&entity.TenantModelInstance{ID: "i", InstanceName: "default", ProviderID: "p", APIKey: "k", Status: "active", Extra: string(extra)}).Error; err != nil {
			t.Fatal(err)
		}
		for _, m := range []struct {
			id, name string
			typ      entity.ModelType
		}{
			{"llm-primary", "primary-chat", entity.ModelTypeChat},
			{"llm-fallback", "fallback-chat", entity.ModelTypeChat},
			{"dec-primary", "primary-dec", entity.ModelTypeDecision},
			{"dec-fallback", "fallback-dec", entity.ModelTypeDecision},
		} {
			if err := dao.DB.Create(&entity.TenantModel{ID: m.id, ModelName: m.name, ProviderID: "p", InstanceID: "i", ModelType: int(m.typ), Status: "active"}).Error; err != nil {
				t.Fatal(err)
			}
		}

		ctx := permission.WithIdentity(t.Context(), tenantID, tenantID)
		svc := NewMemoryService(dao.DB, &cascadeRecordingDocEngine{rows: map[string]map[string]any{}})
		msgSvc := NewMemoryMessageService(svc)

		for _, tc := range []struct {
			name        string
			llmID       string
			tenantLLM   *string
			decID       *string
			tenantDec   *string
			wantChat    string
			wantDecName string
		}{
			{"primary wins over stale tenant", "llm-primary", ptrString("llm-fallback"), ptrString("dec-primary"), ptrString("dec-fallback"), "primary-chat", "primary-dec"},
			{"fallback when primary empty", " ", ptrString("llm-fallback"), ptrString(""), ptrString("dec-fallback"), "fallback-chat", "fallback-dec"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				mem := &CreateMemoryResponse{Memory: entity.Memory{
					ID: "mem-prec", TenantID: tenantID, UserID: tenantID,
					LLMID: tc.llmID, TenantLLMID: tc.tenantLLM,
					DecisionID: tc.decID, TenantDecisionID: tc.tenantDec,
				}}
				mu.Lock()
				requestedModels = nil
				mu.Unlock()
				if _, err := msgSvc.chatWithMemoryModel(ctx, mem, mem.LLMID, mem.TenantLLMID, "sys", "usr"); err != nil {
					t.Fatalf("chatWithMemoryModel error = %v", err)
				}
				if _, _, err := svc.answerWithChatModel(ctx, &mem.Memory, "", "q?", "2026-12-23", "ctx"); err != nil {
					t.Fatalf("answerWithChatModel error = %v", err)
				}
				mu.Lock()
				got := append([]string(nil), requestedModels...)
				mu.Unlock()
				if !reflect.DeepEqual(got, []string{tc.wantChat, tc.wantChat}) {
					t.Fatalf("requested chat models = %v, want [%s %s]", got, tc.wantChat, tc.wantChat)
				}
				target, err := msgSvc.memoryDecisionTarget(ctx, mem)
				if err != nil || target == nil || target.ModelName != tc.wantDecName {
					t.Fatalf("memoryDecisionTarget = (%+v, %v), want %q", target, err, tc.wantDecName)
				}
			})
		}

		// Cleared decision model returns nil target (never falls back).
		cleared := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-cleared", TenantID: tenantID}}
		if target, err := msgSvc.memoryDecisionTarget(ctx, cleared); err != nil || target != nil {
			t.Fatalf("cleared memoryDecisionTarget = (%+v, %v), want (nil, nil)", target, err)
		}
	})
}

func TestGetMemoryConfigInternalReturnsCanonicalIDs(t *testing.T) {
	setupMemoryMessageTestDB(t)
	const (
		tenantID   = "cfg-tenant"
		providerID = "cfg-provider"
		instanceID = "cfg-instance"
		llmRowID   = "cfg-llm-row"
		embdRowID  = "cfg-embd-row"
		llmDisplay = "gpt-4o@default@OpenAI"
		embdDisp   = "text-embed@default@OpenAI"
	)
	if err := dao.DB.Create(&entity.TenantModelProvider{ID: providerID, UserID: tenantID, ProviderName: "OpenAI", TenantID: tenantID}).Error; err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Create(&entity.TenantModelInstance{ID: instanceID, InstanceName: "default", ProviderID: providerID, APIKey: "k", Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Create(&entity.TenantModel{ID: llmRowID, ModelName: "gpt-4o", ProviderID: providerID, InstanceID: instanceID, ModelType: int(entity.ModelTypeChat), Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Create(&entity.TenantModel{ID: embdRowID, ModelName: "text-embed", ProviderID: providerID, InstanceID: instanceID, ModelType: int(entity.ModelTypeEmbedding), Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Create(&entity.Memory{
		ID: "mem-cfg", Name: "cfg", TenantID: tenantID, UserID: tenantID,
		MemoryType: dao.MemoryTypeRaw, StorageType: "table", Permissions: "me", MemorySize: MemorySizeLimit,
		LLMID: llmRowID, EmbdID: embdRowID,
	}).Error; err != nil {
		t.Fatal(err)
	}
	ctx := serviceTestContext(t, tenantID, tenantID)
	svc := NewMemoryService(dao.DB, &cascadeRecordingDocEngine{rows: map[string]map[string]any{}})

	internalCfg, err := svc.getMemoryConfig(ctx, "mem-cfg")
	if err != nil {
		t.Fatalf("getMemoryConfig: %v", err)
	}
	if internalCfg.LLMID != llmRowID || internalCfg.EmbdID != embdRowID {
		t.Fatalf("internal getMemoryConfig = (%q, %q), want canonical (%q, %q)", internalCfg.LLMID, internalCfg.EmbdID, llmRowID, embdRowID)
	}
	externalCfg, err := svc.GetMemoryConfig(ctx, "mem-cfg")
	if err != nil {
		t.Fatalf("GetMemoryConfig: %v", err)
	}
	if externalCfg.LLMID != llmDisplay || externalCfg.EmbdID != embdDisp {
		t.Fatalf("external GetMemoryConfig = (%q, %q), want display (%q, %q)", externalCfg.LLMID, externalCfg.EmbdID, llmDisplay, embdDisp)
	}
	listResp, err := svc.ListMemories(ctx, nil, nil, "", "", 1, 10, "", 0)
	if err != nil || len(listResp.MemoryList) != 1 {
		t.Fatalf("ListMemories = (%+v, %v)", listResp, err)
	}
	if listResp.MemoryList[0]["llm_id"] != llmDisplay || listResp.MemoryList[0]["embd_id"] != embdDisp {
		t.Fatalf("ListMemories models = (%v, %v), want (%q, %q)", listResp.MemoryList[0]["llm_id"], listResp.MemoryList[0]["embd_id"], llmDisplay, embdDisp)
	}
}

func TestDeleteMemoryCleansTasksAndConsolidation(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	ctx := serviceTestContext(t, "user-1", "user-1")
	oldTime := memoryNow().Add(-time.Hour)
	oldMS := oldTime.UnixMilli()

	// Seed due memory_task, stale memory_consolidation, matching UI task, and unrelated non-memory task.
	for _, tk := range []*entity.Task{
		{ID: "ui-mem", DocID: "mem-owned", TaskType: common.TaskTypeMemory},
		{ID: "ui-other", DocID: "mem-owned", TaskType: "standard"},
		{ID: "ui-keep", DocID: "mem-other", TaskType: common.TaskTypeMemory},
	} {
		if err := dao.DB.Create(tk).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := dao.DB.Create(&entity.MemoryTask{
		TaskID: "ui-mem", MemoryID: "mem-owned", Kind: entity.MemoryTaskKindExtract,
		SourceID: 1, Input: entity.JSONMap{}, State: entity.MemoryTaskStatePending, CreateTime: &oldMS,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Create(&entity.MemoryConsolidation{
		MemoryID: "mem-owned", Status: entity.MemoryConsolidationPending, UpdateTime: &oldMS, UpdateDate: &oldTime,
	}).Error; err != nil {
		t.Fatal(err)
	}

	store := &cascadeRecordingDocEngine{rows: map[string]map[string]any{}}
	svc := NewMemoryService(dao.DB, store)
	if err := svc.DeleteMemory(ctx, "mem-owned"); err != nil {
		t.Fatalf("DeleteMemory error = %v", err)
	}
	if store.delCalls != 1 {
		t.Fatalf("docEngine.DeleteChunks calls = %d, want 1", store.delCalls)
	}

	var memTaskCount, consCount int64
	dao.DB.Model(&entity.MemoryTask{}).Where("memory_id = ?", "mem-owned").Count(&memTaskCount)
	dao.DB.Model(&entity.MemoryConsolidation{}).Where("memory_id = ?", "mem-owned").Count(&consCount)
	if memTaskCount != 0 || consCount != 0 {
		t.Fatalf("leftover rows: memory_task=%d consolidation=%d, want 0/0", memTaskCount, consCount)
	}
	var uiTasks []entity.Task
	dao.DB.Order("id ASC").Find(&uiTasks)
	if len(uiTasks) != 2 || uiTasks[0].ID != "ui-keep" || uiTasks[1].ID != "ui-other" {
		t.Fatalf("remaining UI tasks = %+v, want ui-keep and ui-other", uiTasks)
	}

	pub := &recordingTaskPublisher{}
	msgSvc := NewMemoryMessageService(svc)
	msgSvc.taskPublisher = pub
	msgSvc.tierResolver = (&fakeTierResolver{tier: common.TierDefault}).resolve
	if err := msgSvc.ReconcileMemoryTasks(ctx, 100); err != nil {
		t.Fatalf("ReconcileMemoryTasks error = %v", err)
	}
	if err := msgSvc.ReconcileMemoryConsolidations(ctx, 100); err != nil {
		t.Fatalf("ReconcileMemoryConsolidations error = %v", err)
	}
	if len(pub.messages) != 0 {
		t.Fatalf("reconcilers published orphan wakeups after DeleteMemory: %+v", pub.messages)
	}
}
