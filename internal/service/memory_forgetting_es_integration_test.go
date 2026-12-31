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

//go:build integration

package service

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/elasticsearch"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"
)

func refreshESMemoryIndex(t *testing.T, hosts, username, password, index string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, hosts+"/"+index+"/_refresh", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth(username, password)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("refresh ES index %s: %v", index, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		t.Fatalf("refresh ES index %s status = %d", index, resp.StatusCode)
	}
}

func TestMemoryForgettingAndVisibilityAgainstRealES(t *testing.T) {
	if os.Getenv("ES_TEST") != "1" {
		t.Skip("requires ES_TEST=1 and a real Elasticsearch service")
	}
	hosts := os.Getenv("ES_HOST")
	if hosts == "" {
		hosts = "http://localhost:1200"
	}
	username := os.Getenv("ES_USERNAME")
	if username == "" {
		username = "elastic"
	}
	password := os.Getenv("ES_PASSWORD")
	if password == "" {
		password = "infini_rag_flow"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	setupMemoryMessageTestDB(t)

	tenant := fmt.Sprintf("forget%d", time.Now().UnixNano())
	memoryID := "mem-forget-es"
	if err := dao.DB.Create(&entity.Memory{
		ID: memoryID, Name: "forget-es", TenantID: tenant, UserID: tenant,
		MemoryType: dao.MemoryTypeRaw | dao.MemoryTypeFacts, StorageType: "table",
		EmbdID: "embd", LLMID: "llm", Permissions: "me", MemorySize: MemorySizeLimit,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := dao.NewMemoryConsolidationDAO().Save(ctx, dao.DB, &entity.MemoryConsolidation{
		MemoryID: memoryID, Status: entity.MemoryConsolidationIdle,
	}, memoryNow()); err != nil {
		t.Fatal(err)
	}
	authCtx := serviceTestContext(t, tenant, tenant)

	esEngine, err := elasticsearch.NewEngine(ctx, config.ElasticsearchConfig{
		Hosts: hosts, Username: username, Password: password,
	})
	if err != nil {
		t.Fatalf("connect elasticsearch: %v", err)
	}
	var docEngine engine.DocEngine = esEngine
	index := MemoryIndexName(tenant)
	if err := docEngine.CreateChunkStore(ctx, index, memoryID, 8, "", ""); err != nil {
		t.Fatalf("create memory index: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cleanupCancel()
		_ = docEngine.DropChunkStore(cleanupCtx, index, memoryID)
	})

	msg := MemoryMessage{
		UserID: tenant, AgentID: "agent-1", SessionID: "sess-forget-1",
		UserInput: "I moved to Kyoto", AgentResponse: "Noted, Kyoto.",
	}
	raw := buildRawMessage(1001, memoryID, msg)
	raw["doc_id"] = memoryID
	raw["id"] = fmt.Sprintf("%s_1001", memoryID)

	fact := buildExtractedMessage(1001, memoryID, msg, extractedMemory{
		MessageID:   1002,
		MessageType: "memory_facts",
		Content:     "User moved to Kyoto",
		Meta: memoryRowMeta{
			FactType: "world",
			Sources:  []memoryFactSource{{RawMessageID: "1001", WindowID: "t#0"}, {RawMessageID: "1001", WindowID: "t#1"}},
		},
	})
	fact["doc_id"] = memoryID
	fact["id"] = fmt.Sprintf("%s_1002", memoryID)

	topic := buildExtractedMessage(1001, memoryID, msg, extractedMemory{
		MessageID:   1003,
		MessageType: memoryTopicsMessageType,
		Content:     "Move to Kyoto",
		Meta:        memoryRowMeta{FactType: "world", TopicSeq: 1},
	})
	topic["doc_id"] = memoryID
	topic["id"] = fmt.Sprintf("%s_1003", memoryID)

	transcripts := testTranscriptMessages(t, 1001, memoryID, msg, config.DefaultMemoryIngestConfig().TranscriptWindowChars)
	if len(transcripts) != 1 || transcripts[0]["source_id"] != int64(1001) {
		t.Fatalf("transcripts = %+v, want 1 row with source_id 1001", transcripts)
	}
	transcripts[0]["message_id"] = int64(1004)
	transcripts[0]["doc_id"] = memoryID
	transcripts[0]["id"] = fmt.Sprintf("%s_1004", memoryID)

	legacyTranscript := testTranscriptMessages(t, 0, memoryID, msg, config.DefaultMemoryIngestConfig().TranscriptWindowChars)[0]
	legacyTranscript["message_id"] = int64(1005)
	legacyTranscript["doc_id"] = memoryID
	legacyTranscript["id"] = fmt.Sprintf("%s_1005", memoryID)

	nowStr := memoryNow().Format(memoryTimeLayout)
	obsActive := map[string]any{
		"id": fmt.Sprintf("%s_1006", memoryID), "doc_id": memoryID, "message_id": int64(1006),
		"message_type": memoryObservationType, "source_id": int64(1001), "memory_id": memoryID,
		"content": "Active obs", "valid_at": nowStr, "invalid_at": nil, "status": true,
	}
	obsInvalid := map[string]any{
		"id": fmt.Sprintf("%s_1007", memoryID), "doc_id": memoryID, "message_id": int64(1007),
		"message_type": memoryObservationType, "source_id": int64(1001), "memory_id": memoryID,
		"content": "Invalid obs", "valid_at": nowStr, "invalid_at": nowStr, "status": true,
	}
	obsForgotten := map[string]any{
		"id": fmt.Sprintf("%s_1008", memoryID), "doc_id": memoryID, "message_id": int64(1008),
		"message_type": memoryObservationType, "source_id": int64(1001), "memory_id": memoryID,
		"content": "Forgotten obs", "valid_at": nowStr, "invalid_at": nil, "forget_at": nowStr, "status": true,
	}
	entActiveID := memoryEntityDocID(memoryID, "kyoto")
	entForgottenID := memoryEntityDocID(memoryID, "osaka")
	entDisabledID := memoryEntityDocID(memoryID, "nara")
	entActive := map[string]any{
		"id": entActiveID, "doc_id": memoryID, "message_id": int64(1009),
		"message_type": memoryEntityMessageType, "source_id": int64(1001), "memory_id": memoryID,
		"content": "Kyoto", "valid_at": nowStr, "status": true,
		"meta": encodeMemoryRowMeta(memoryRowMeta{SourceMessageIDs: []int64{1002}, Aliases: []string{"OldKyoto"}}),
	}
	entForgotten := map[string]any{
		"id": entForgottenID, "doc_id": memoryID, "message_id": int64(1010),
		"message_type": memoryEntityMessageType, "source_id": int64(1001), "memory_id": memoryID,
		"content": "Osaka", "valid_at": nowStr, "forget_at": nowStr, "status": true,
	}
	entDisabled := map[string]any{
		"id": entDisabledID, "doc_id": memoryID, "message_id": int64(1011),
		"message_type": memoryEntityMessageType, "source_id": int64(1001), "memory_id": memoryID,
		"content": "Nara", "valid_at": nowStr, "status": false,
	}
	linkRow := map[string]any{
		"id": fmt.Sprintf("%s_1012", memoryID), "doc_id": memoryID, "message_id": int64(1012),
		"message_type": memoryLinkMessageType, "source_id": int64(1001), "memory_id": memoryID,
		"content": "link", "valid_at": nowStr, "status": true,
	}
	failActive := map[string]any{
		"id": fmt.Sprintf("%s_1013", memoryID), "doc_id": memoryID, "message_id": int64(1013),
		"message_type": "memory_facts", "source_id": int64(9999), "memory_id": memoryID,
		"content": "active failed fact", "valid_at": nowStr, "status": true, "consolidation_failed_at": nowStr,
	}
	failDisabled := map[string]any{
		"id": fmt.Sprintf("%s_1014", memoryID), "doc_id": memoryID, "message_id": int64(1014),
		"message_type": "memory_facts", "source_id": int64(9999), "memory_id": memoryID,
		"content": "disabled failed fact", "valid_at": nowStr, "status": false, "consolidation_failed_at": nowStr,
	}
	failForgotten := map[string]any{
		"id": fmt.Sprintf("%s_1015", memoryID), "doc_id": memoryID, "message_id": int64(1015),
		"message_type": "memory_facts", "source_id": int64(9999), "memory_id": memoryID,
		"content": "forgotten failed fact", "valid_at": nowStr, "status": true, "forget_at": nowStr, "consolidation_failed_at": nowStr,
	}

	docs := []map[string]any{
		raw, fact, topic, transcripts[0], legacyTranscript,
		obsActive, obsInvalid, obsForgotten,
		entActive, entForgotten, entDisabled, linkRow,
		failActive, failDisabled, failForgotten,
	}
	if _, err := docEngine.InsertChunks(ctx, docs, index, memoryID, ""); err != nil {
		t.Fatalf("insert test docs: %v", err)
	}
	refreshESMemoryIndex(t, hosts, username, password, index)

	svc := NewMemoryService(dao.DB, docEngine)
	msgSvc := NewMemoryMessageService(svc)
	memEntity, err := dao.NewMemoryDAO().GetByID(ctx, dao.DB, memoryID)
	if err != nil {
		t.Fatal(err)
	}

	// Q10: listMemoryMessages extract[] excludes memory_transcript while keeping memory_facts and memory_topics.
	listed, err := svc.listMemoryMessages(ctx, memEntity, nil, "sess-forget-1", 1, 10)
	if err != nil {
		t.Fatalf("listMemoryMessages: %v", err)
	}
	rawList := listed["message_list"].([]map[string]any)
	if len(rawList) != 1 {
		t.Fatalf("rawList = %d, want 1", len(rawList))
	}
	var extractTypes []string
	for _, ex := range rawList[0]["extract"].([]map[string]any) {
		extractTypes = append(extractTypes, memoryStringParam(ex["message_type"]))
	}
	if slices.Contains(extractTypes, memoryTranscriptMessageType) ||
		!slices.Contains(extractTypes, "memory_facts") ||
		!slices.Contains(extractTypes, memoryTopicsMessageType) {
		t.Fatalf("raw.extract types = %v, want facts+topics without transcript", extractTypes)
	}

	// B6a: GetMessages excludes disabled, forgotten, topics, transcript, entity, link.
	recent, code, err := svc.GetMessages(authCtx, []string{memoryID}, "", "", 50)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("GetMessages = (%v, %v)", code, err)
	}
	for _, row := range recent {
		mt := memoryStringParam(row["message_type"])
		if mt == memoryTopicsMessageType || mt == memoryTranscriptMessageType || mt == memoryEntityMessageType || mt == memoryLinkMessageType {
			t.Fatalf("GetRecentMessages leaked derived row %+v", row)
		}
		if memoryEntityRowHidden(row) {
			t.Fatalf("GetMessages leaked hidden row %+v", row)
		}
	}

	// B4: listMemoryObservations excludes forget_at and invalid_at; countConsolidationFailures excludes status=0 and forget_at.
	obs, err := svc.listMemoryObservations(ctx, memEntity, 50)
	if err != nil {
		t.Fatalf("listMemoryObservations: %v", err)
	}
	if len(obs) != 1 || memoryStringParam(obs[0]["content"]) != "Active obs" {
		t.Fatalf("observations = %+v, want only Active obs", obs)
	}
	failedCount, err := svc.countConsolidationFailures(ctx, memEntity)
	if err != nil || failedCount != 1 {
		t.Fatalf("countConsolidationFailures = (%d, %v), want (1, nil)", failedCount, err)
	}

	// Q4: upsertMemoryEntities does not resurrect forgotten or disabled entities, still updates active entity.
	msgSvc.upsertMemoryEntities(ctx, &CreateMemoryResponse{Memory: *memEntity}, msg, []memoryEntityAggregate{
		{Key: "kyoto", Name: "Kyoto", FirstSeen: nowStr, LastSeen: nowStr, MessageIDs: []int64{2001}, Aliases: []string{"KyotoCity"}},
		{Key: "osaka", Name: "Osaka", FirstSeen: nowStr, LastSeen: nowStr, MessageIDs: []int64{2001}},
		{Key: "nara", Name: "Nara", FirstSeen: nowStr, LastSeen: nowStr, MessageIDs: []int64{2001}},
	}, memoryNow())
	refreshESMemoryIndex(t, hosts, username, password, index)

	readDoc := func(id string) map[string]any {
		t.Helper()
		res, err := docEngine.Search(ctx, &enginetypes.SearchRequest{
			IndexNames: []string{index}, Limit: 1,
			SelectFields: []string{"id", "status", "forget_at", "forget_at_flt", "meta"},
			Filter:       map[string]any{"memory_id": []string{memoryID}, "id": []string{id}},
		})
		if err != nil || res == nil || len(res.Chunks) != 1 {
			t.Fatalf("readDoc(%s) = (%+v, %v)", id, res, err)
		}
		return res.Chunks[0]
	}
	if gotMeta := decodeMemoryRowMeta(readDoc(entActiveID)["meta"]); !slices.Equal(gotMeta.SourceMessageIDs, []int64{1002, 2001}) || !slices.Equal(gotMeta.Aliases, []string{"KyotoCity", "OldKyoto"}) {
		t.Fatalf("active entity meta = %+v", gotMeta)
	}
	if doc := readDoc(entForgottenID); memoryStringParam(doc["forget_at"]) == "" {
		t.Fatalf("forgotten entity resurrected: %+v", doc)
	}
	if doc := readDoc(entDisabledID); !memoryEntityRowHidden(doc) {
		t.Fatalf("disabled entity resurrected: %+v", doc)
	}

	// Q1 disable cascade.
	if ok, err := svc.UpdateMessageStatus(authCtx, memoryID, 1001, false); err != nil || !ok {
		t.Fatalf("UpdateMessageStatus(false) = (%v, %v)", ok, err)
	}
	refreshESMemoryIndex(t, hosts, username, password, index)
	for _, id := range []string{"1001", "1002", "1003", "1004"} {
		doc := readDoc(fmt.Sprintf("%s_%s", memoryID, id))
		if !memoryEntityRowHidden(doc) {
			t.Fatalf("doc %s expected disabled, got %+v", id, doc)
		}
	}
	for _, id := range []string{"1005", "1006", "1009", "1012"} {
		targetID := fmt.Sprintf("%s_%s", memoryID, id)
		if id == "1009" {
			targetID = entActiveID
		}
		doc := readDoc(targetID)
		if memoryEntityRowHidden(doc) {
			t.Fatalf("doc %s unexpectedly disabled: %+v", targetID, doc)
		}
	}

	// Q2 re-enable restores target only.
	if ok, err := svc.UpdateMessageStatus(authCtx, memoryID, 1001, true); err != nil || !ok {
		t.Fatalf("UpdateMessageStatus(true) = (%v, %v)", ok, err)
	}
	refreshESMemoryIndex(t, hosts, username, password, index)
	if doc := readDoc(fmt.Sprintf("%s_1001", memoryID)); memoryEntityRowHidden(doc) {
		t.Fatalf("raw doc not re-enabled: %+v", doc)
	}
	for _, id := range []string{"1002", "1003", "1004"} {
		doc := readDoc(fmt.Sprintf("%s_%s", memoryID, id))
		if !memoryEntityRowHidden(doc) {
			t.Fatalf("derived doc %s unexpectedly reverse-enabled: %+v", id, doc)
		}
	}

	// Q1 forget cascade.
	if err := svc.ForgetMessage(authCtx, memoryID, 1001); err != nil {
		t.Fatalf("ForgetMessage error = %v", err)
	}
	refreshESMemoryIndex(t, hosts, username, password, index)
	for _, id := range []string{"1001", "1002", "1003", "1004"} {
		doc := readDoc(fmt.Sprintf("%s_%s", memoryID, id))
		if memoryStringParam(doc["forget_at"]) == "" || doc["forget_at_flt"] == nil {
			t.Fatalf("doc %s not forgotten (forget_at/forget_at_flt): %+v", id, doc)
		}
	}
	for _, id := range []string{"1005", "1006", entActiveID, "1012"} {
		targetID := id
		if id != entActiveID {
			targetID = fmt.Sprintf("%s_%s", memoryID, id)
		}
		doc := readDoc(targetID)
		if memoryStringParam(doc["forget_at"]) != "" {
			t.Fatalf("doc %s unexpectedly forgotten: %+v", targetID, doc)
		}
	}
}
