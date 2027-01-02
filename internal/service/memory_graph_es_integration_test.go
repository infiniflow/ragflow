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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/elasticsearch"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"
	"ragflow/internal/tokenizer"
)

func queryMemoryMessageStrategy(ctx context.Context, svc *MemoryService, memories []*entity.Memory, filterDict, params map[string]interface{}, explicitTypes bool) ([]map[string]interface{}, common.ErrorCode, error) {
	topN, offset := memorySearchPageBounds(params)
	question := strings.TrimSpace(memoryStringParam(params["query"]))
	messageTypes, err := memoryMessageTypes(filterDict["message_type"])
	if err != nil {
		return nil, common.CodeArgumentError, err
	}
	validity, err := parseMemoryValidityFilter(params)
	if err != nil {
		return nil, common.CodeArgumentError, err
	}
	condition := make(map[string]interface{}, len(filterDict))
	for k, v := range filterDict {
		condition[k] = v
	}
	condition["status"] = 1
	condition["must_not"] = memoryMessageExclusions(len(messageTypes) == 0)
	if memoryValidityPushdownSupported(svc.docEngine) {
		for k, v := range validity.numericConditions(true) {
			condition[k] = v
		}
	}
	var allowedTypes map[string]struct{}
	if explicitTypes && len(messageTypes) > 0 {
		allowedTypes = memoryTypeSet(messageTypes)
	}
	return svc.searchMemoryStrategy(ctx, memories, messageTypes, condition, allowedTypes, explicitTypes, validity, question, topN, offset, params, memoryFactsSearchOptions{rerank: memoryFactsRerankOption{mode: memoryRerankSingle}})
}

// TestMemoryGraphWriteSideAgainstRealES proves the write side end to end on a
// real Elasticsearch: the rows a memory ingest produces are read back from the
// index and compared with what hindsight's ingestion model stores (entity rows
// with a reverse mention index, link rows, closed validity intervals, numeric
// time companions, evidence).
//
// Requires ES_TEST=1 and a reachable Elasticsearch (ES_HOST/ES_USERNAME/
// ES_PASSWORD, defaults below point at the dev instance).
func TestMemoryGraphWriteSideAgainstRealES(t *testing.T) {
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

	esEngine, err := elasticsearch.NewEngine(ctx, config.ElasticsearchConfig{
		Hosts: hosts, Username: username, Password: password,
	})
	if err != nil {
		t.Fatalf("connect elasticsearch: %v", err)
	}
	var docEngine engine.DocEngine = esEngine

	tenant := fmt.Sprintf("verify%d", time.Now().UnixNano())
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", TenantID: tenant}}
	messages := &MemoryMessageService{memories: &MemoryService{docEngine: docEngine}}
	index := MemoryIndexName(tenant)
	if err := docEngine.CreateChunkStore(ctx, index, mem.ID, 8, "", ""); err != nil {
		t.Fatalf("create memory index: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cleanupCancel()
		_ = docEngine.DropChunkStore(cleanupCtx, index, mem.ID)
		t.Logf("dropped temporary index %s", index)
	})

	msg := MemoryMessage{UserID: "u-1", AgentID: "a-1", SessionID: "s-1"}

	// A previously stored fact the new extraction replaces.
	oldItem := extractedMemory{
		MessageID:   1,
		MessageType: "memory_facts",
		Content:     "Alice lived in Chengdu",
		ValidAt:     "2026-11-01 08:00:00",
		Meta: memoryRowMeta{
			FactType: "world",
			Entities: []string{"Alice", "Chengdu"},
			Evidence: "she mentioned her apartment in Chengdu",
		},
	}
	oldRow := buildExtractedMessage(0, mem.ID, msg, oldItem)
	// The production insert path stamps doc_id right before the write.
	oldRow["doc_id"] = mem.ID
	if _, err := docEngine.InsertChunks(ctx, []map[string]interface{}{oldRow}, index, mem.ID, ""); err != nil {
		t.Fatalf("insert existing fact: %v", err)
	}

	// The extraction: one caused fact, one replacing fact.
	items := []extractedMemory{
		{
			MessageID:   2,
			MessageType: "memory_facts",
			Content:     "Alice got a new job at Acme",
			ValidAt:     "2026-11-29 09:00:00",
			Meta: memoryRowMeta{
				FactType: "world",
				Entities: []string{"Alice", "Acme"},
				Evidence: "she starts at Acme on Monday",
			},
		},
		{
			MessageID:   3,
			MessageType: "memory_facts",
			Content:     "Alice moved to Shanghai",
			ValidAt:     "2026-11-30 09:00:00",
			Meta: memoryRowMeta{
				FactType: "world",
				Entities: []string{"Alice", "Shanghai"},
				Evidence: "she said the move happened last week",
				CausedBy: []string{"Alice got a new job at Acme"},
			},
		},
	}
	rows := make([]map[string]interface{}, 0, len(items))
	for _, item := range items {
		row := buildExtractedMessage(0, mem.ID, msg, item)
		row["doc_id"] = mem.ID
		rows = append(rows, row)
	}
	if _, err := docEngine.InsertChunks(ctx, rows, index, mem.ID, ""); err != nil {
		t.Fatalf("insert extracted facts: %v", err)
	}

	// Elasticsearch refreshes on its own interval; the production read paths run
	// seconds later, so the check waits for visibility rather than forcing it.
	time.Sleep(1500 * time.Millisecond)

	now := "2026-11-30 10:00:00"
	recent := messages.loadRecentMemoryRows(ctx, mem, []string{"memory_facts"}, 50)
	if len(recent) != 3 {
		t.Fatalf("recent rows = %d, want 3", len(recent))
	}
	// The merge pass owns the supersede judgement: extraction sees one chunk and
	// cannot know what the bank already holds, so the row behind the replaced
	// value (message 1) is closed here against the row that replaced it (3).
	messages.invalidateSupersededRows(ctx, mem, index, []int64{1}, 3, "2026-11-30 09:00:00")
	messages.upsertMemoryEntities(ctx, mem, msg, memoryEntitiesFromItems(items, nil), memoryGraphTestTime(t, now))
	messages.writeMemoryLinks(ctx, mem, msg, items, nil, recent, now)

	// Read everything back from the index.
	all, err := docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames: []string{index},
		Limit:      50,
		SelectFields: []string{
			"id", "message_id", "message_type", "fact_type", "content",
			"valid_at", "invalid_at", "valid_at_flt", "invalid_at_flt", "meta",
		},
		Filter:  map[string]interface{}{"memory_id": []string{mem.ID}, "status": 1},
		OrderBy: (&enginetypes.OrderByExpr{}).Desc("valid_at"),
	})
	if err != nil {
		t.Fatalf("read back rows: %v", err)
	}
	byKind := map[string][]map[string]interface{}{}
	for _, row := range all.Chunks {
		kind := memoryStringParam(row["message_type"])
		byKind[kind] = append(byKind[kind], row)
		t.Logf("row kind=%-12s fact_type=%-8s valid_flt=%v invalid_flt=%v content=%.42q meta=%v",
			kind, memoryStringParam(row["fact_type"]), row["valid_at_flt"], row["invalid_at_flt"],
			memoryStringParam(row["content"]), memoryStringParam(row["meta"]))
	}

	// 1. Facts: 3 rows (1 replaced + 2 new), each with numeric companions.
	if got := len(byKind["memory_facts"]); got != 3 {
		t.Fatalf("fact rows = %d, want 3", got)
	}
	var replacedRow, newRow map[string]interface{}
	for _, row := range byKind["memory_facts"] {
		switch memoryStringParam(row["content"]) {
		case "Alice lived in Chengdu":
			replacedRow = row
		case "Alice moved to Shanghai":
			newRow = row
		}
	}
	if replacedRow == nil || newRow == nil {
		t.Fatalf("missing rows after read-back: %+v", byKind["memory_facts"])
	}
	if memoryStringParam(replacedRow["invalid_at"]) != "2026-11-30 09:00:00" {
		t.Fatalf("replaced invalid_at = %q", memoryStringParam(replacedRow["invalid_at"]))
	}
	if end, _ := memoryEpochSeconds("2026-11-30 09:00:00"); replacedRow["invalid_at_flt"] != end {
		t.Fatalf("replaced invalid_at_flt = %v, want %v", replacedRow["invalid_at_flt"], end)
	}
	replacedMeta := decodeMemoryRowMeta(memoryStringParam(replacedRow["meta"]))
	if replacedMeta.SupersededBy != "3" {
		t.Fatalf("replaced meta.superseded_by = %q", replacedMeta.SupersededBy)
	}
	if replacedMeta.FactType != "world" || len(replacedMeta.Entities) != 2 || replacedMeta.Evidence == "" {
		t.Fatalf("the expiry overwrote the replaced row's state: %+v", replacedMeta)
	}
	if newRow["invalid_at_flt"] != float64(memoryOpenEndEpochSeconds) {
		t.Fatalf("open row invalid_at_flt = %v", newRow["invalid_at_flt"])
	}
	if start, _ := memoryEpochSeconds("2026-11-30 09:00:00"); newRow["valid_at_flt"] != start {
		t.Fatalf("new row valid_at_flt = %v, want %v", newRow["valid_at_flt"], start)
	}

	// 2. Entities: one row per canonical name, with the reverse mention index.
	if got := len(byKind[memoryEntityMessageType]); got != 3 {
		t.Fatalf("entity rows = %d, want 3 (Alice/Acme/Shanghai)", got)
	}
	entityMentions := map[string][]int64{}
	for _, row := range byKind[memoryEntityMessageType] {
		meta := decodeMemoryRowMeta(memoryStringParam(row["meta"]))
		entityMentions[memoryStringParam(row["content"])] = meta.SourceMessageIDs
	}
	if got := entityMentions["Alice"]; len(got) != 2 {
		t.Fatalf("alice mentions = %v, want [2 3]", got)
	}
	if got := entityMentions["Shanghai"]; len(got) != 1 || got[0] != 3 {
		t.Fatalf("shanghai mentions = %v, want [3]", got)
	}
	if got := entityMentions["Acme"]; len(got) != 1 || got[0] != 2 {
		t.Fatalf("acme mentions = %v, want [2]", got)
	}

	// 3. Links: causal from caused_by, temporal from the occurrence window.
	linkTypes := map[string]int{}
	for _, row := range byKind[memoryLinkMessageType] {
		linkTypes[decodeMemoryRowMeta(memoryStringParam(row["meta"])).LinkType]++
	}
	if linkTypes[memoryLinkCausal] == 0 {
		t.Fatalf("no causal link written: %v", linkTypes)
	}
	if linkTypes[memoryLinkTemporal] == 0 {
		t.Fatalf("no temporal link written: %v", linkTypes)
	}

	// 4. Native time index: the range is answered by the index, not by Go.
	asOf, err := time.ParseInLocation(memoryTimeLayout, "2026-11-30 12:00:00", time.Local)
	if err != nil {
		t.Fatalf("parse as_of: %v", err)
	}
	validity := memoryValidityFilter{asOf: asOf, hasAsOf: true}
	filter := map[string]interface{}{
		"memory_id":    []string{mem.ID},
		"message_type": []string{"memory_facts"},
		"status":       1,
	}
	for key, value := range validity.numericConditions(true) {
		filter[key] = value
	}
	live, err := docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames:   []string{index},
		Limit:        50,
		SelectFields: []string{"content", "valid_at_flt", "invalid_at_flt"},
		Filter:       filter,
	})
	if err != nil {
		t.Fatalf("as-of search: %v", err)
	}
	for _, row := range live.Chunks {
		if memoryStringParam(row["content"]) == "Alice lived in Chengdu" {
			t.Fatalf("the replaced fact is still live at as_of: %v", row)
		}
	}
	if len(live.Chunks) != 2 {
		t.Fatalf("as-of rows = %d, want 2 (Chengdu closed)", len(live.Chunks))
	}

	// A cut-off before every fact must come back empty, which only holds if the
	// engine really applied the range.
	early, err := time.ParseInLocation(memoryTimeLayout, "2026-10-01 00:00:00", time.Local)
	if err != nil {
		t.Fatalf("parse early: %v", err)
	}
	earlyFilter := map[string]interface{}{}
	earlyValidity := memoryValidityFilter{asOf: early, hasAsOf: true}
	for key, value := range earlyValidity.numericConditions(true) {
		earlyFilter[key] = value
	}
	earlyFilter["memory_id"] = []string{mem.ID}
	earlyFilter["message_type"] = []string{"memory_facts"}
	earlyFilter["status"] = 1
	none, err := docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames: []string{index}, Limit: 50,
		SelectFields: []string{"content"}, Filter: earlyFilter,
	})
	if err != nil {
		t.Fatalf("early as-of search: %v", err)
	}
	if len(none.Chunks) != 0 {
		contents := make([]string, 0, len(none.Chunks))
		for _, row := range none.Chunks {
			contents = append(contents, memoryStringParam(row["content"]))
		}
		t.Fatalf("as_of before every fact returned %v", contents)
	}
	t.Logf("verified against %s: %d facts (1 closed), %d entities, %d links (causal=%d temporal=%d), as_of rows=%d, early as_of rows=0",
		index, len(byKind["memory_facts"]), len(byKind[memoryEntityMessageType]), len(byKind[memoryLinkMessageType]), linkTypes[memoryLinkCausal], linkTypes[memoryLinkTemporal], len(live.Chunks))

	insertSessionRows := func(t *testing.T, session string, rows []map[string]any) {
		t.Helper()
		for _, row := range rows {
			row["id"] = fmt.Sprintf("%s_%v", mem.ID, row["message_id"])
			row["doc_id"] = mem.ID
		}
		if _, err := docEngine.InsertChunks(ctx, rows, index, mem.ID, ""); err != nil {
			t.Fatalf("insert raw session rows: %v", err)
		}
		// Wait until all fixtures are visible before querying the session.
		deadline := time.Now().Add(10 * time.Second)
		for {
			result, err := docEngine.Search(ctx, &enginetypes.SearchRequest{
				IndexNames: []string{index}, Limit: len(rows) + 1, SelectFields: []string{"content"},
				Filter: map[string]any{"memory_id": []string{mem.ID}, "session_id": []string{session}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Chunks) == len(rows) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("expected %d visible raw rows, got %d", len(rows), len(result.Chunks))
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	t.Run("session context excludes current and forgotten raw rows", func(t *testing.T) {
		for _, batch := range []bool{false, true} {
			name := "timestamped single turn"
			if batch {
				name = "timestamped batch with legacy future rows"
			}
			t.Run(name, func(t *testing.T) {
				session := fmt.Sprintf("history-batch-%t", batch)
				current := MemoryMessage{
					AgentID: "a-1", SessionID: session,
					UserInput: "current write", AgentResponse: "current answer",
					CreatedAt: "2026-03-01 10:00:00",
				}
				if batch {
					current.Turns = []MemoryTurn{
						{UserInput: "current first turn", AgentResponse: "current first answer", CreatedAt: "2026-03-01 09:58:00"},
						{UserInput: "current last turn", AgentResponse: "current last answer", CreatedAt: "2026-03-01 10:00:00"},
					}
				}
				// Adjacent IDs above 2^53 must stay distinct in the ES filter.
				sourceID := int64(9007199254740993)
				if batch {
					sourceID += 100
				}
				kept := buildRawMessage(sourceID-1, mem.ID, MemoryMessage{
					AgentID: "a-1", SessionID: session, UserInput: "仍然有效。", AgentResponse: "保留。",
					CreatedAt: "2026-03-01 09:56:00",
				})
				forgotten := buildRawMessage(sourceID-2, mem.ID, MemoryMessage{
					AgentID: "a-1", SessionID: session, UserInput: "forgotten text", AgentResponse: "forgotten answer",
					CreatedAt: "2026-03-01 09:55:00",
				})
				forgotten["forget_at"] = "2026-03-01 09:59:30"
				raw := buildRawMessage(sourceID, mem.ID, current)
				// Give older dialogue a newer ID, as in an out-of-order import.
				earlier := buildRawMessage(sourceID+1, mem.ID, MemoryMessage{
					AgentID: "a-1", SessionID: session, UserInput: "更早写的。", AgentResponse: "也保留。",
					CreatedAt: "2026-03-01 09:54:00",
				})
				delete(earlier, "valid_at_flt") // older rows may lack the numeric companion
				stale := buildRawMessage(sourceID+2, mem.ID, MemoryMessage{
					AgentID: "a-1", SessionID: session, UserInput: "outside the window", AgentResponse: "stale",
					CreatedAt: "2026-03-01 08:00:00",
				})
				rows := []map[string]any{raw, kept, forgotten, earlier, stale}
				for i := range memoryWindowSessionTurn + 1 {
					future := buildRawMessage(sourceID+10+int64(i), mem.ID, MemoryMessage{
						AgentID: "a-1", SessionID: session, UserInput: "future dialogue", AgentResponse: "next day",
						CreatedAt: "2026-03-02 10:00:00",
					})
					if batch {
						delete(future, "valid_at_flt")
					}
					rows = append(rows, future)
				}
				insertSessionRows(t, session, rows)
				want := "[2026-03-01 09:54:00] " + earlier["content"].(string) + "\n\n[2026-03-01 09:56:00] " + kept["content"].(string)
				if got := messages.memorySessionContext(ctx, mem, current, sourceID); got != want {
					t.Fatalf("earlier context = %q, want retained rows in time order %q", got, want)
				}
			})
		}
	})
	t.Run("session context during DST rollback", func(t *testing.T) {
		location, err := time.LoadLocation("America/New_York")
		if err != nil {
			t.Fatal(err)
		}
		oldLocal := time.Local
		time.Local = location
		t.Cleanup(func() { time.Local = oldLocal })
		for _, tc := range []struct {
			session, anchor, first, second string
			keepFirst                      bool
		}{
			{"after-rollback", "2026-11-01T01:35:00-05:00", "2026-11-01T01:25:00-04:00", "2026-11-01T01:25:00-05:00", false},
			{"across-rollback", "2026-11-01T01:15:00-05:00", "2026-11-01T01:57:00-04:00", "2026-11-01T01:10:00-05:00", true},
		} {
			t.Run(tc.session, func(t *testing.T) {
				at := func(clock, text string) MemoryMessage {
					t.Helper()
					local, original, err := NormalizeConversationAt(clock)
					if err != nil {
						t.Fatal(err)
					}
					return MemoryMessage{
						AgentID: "a-1", SessionID: tc.session, UserInput: text, AgentResponse: "received",
						CreatedAt: local, OriginalConversationAt: original,
					}
				}
				id := int64(10000)
				if tc.keepFirst {
					id += 10
				}
				first := buildRawMessage(id-2, mem.ID, at(tc.first, "first turn"))
				second := buildRawMessage(id-1, mem.ID, at(tc.second, "second turn"))
				current := at(tc.anchor, "current turn")
				insertSessionRows(t, tc.session, []map[string]any{first, second, buildRawMessage(id, mem.ID, current)})

				rowText := func(row map[string]any) string {
					return "[" + row["valid_at"].(string) + "] " + row["content"].(string)
				}
				want := rowText(second)
				if tc.keepFirst {
					want = rowText(first) + "\n\n" + want
				}
				if got := messages.memorySessionContext(ctx, mem, current, id); got != want {
					t.Fatalf("context during clock rollback = %q, want %q", got, want)
				}
			})
		}
	})
}

// TestMemoryFourArmRecallAgainstRealES proves the recall path against a real
// engine: the bm25, graph and temporal arms must all reach the same facts,
// the graph arm's numeric message_id scope must match, and an unavailable
// semantic arm (no embedding model here) must not fail the query.
//
// Requires ES_TEST=1 and a reachable Elasticsearch.
func TestMemoryFourArmRecallAgainstRealES(t *testing.T) {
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

	esEngine, err := elasticsearch.NewEngine(ctx, config.ElasticsearchConfig{
		Hosts: hosts, Username: username, Password: password,
	})
	if err != nil {
		t.Fatalf("connect elasticsearch: %v", err)
	}
	var docEngine engine.DocEngine = esEngine

	tenant := fmt.Sprintf("recall%d", time.Now().UnixNano())
	mem := entity.Memory{ID: "mem-1", TenantID: tenant}
	index := MemoryIndexName(tenant)
	if err := docEngine.CreateChunkStore(ctx, index, mem.ID, 8, "", ""); err != nil {
		t.Fatalf("create memory index: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cleanupCancel()
		_ = docEngine.DropChunkStore(cleanupCtx, index, mem.ID)
	})

	msg := MemoryMessage{UserID: "u-1", AgentID: "a-1", SessionID: "s-1", CreatedAt: "2026-11-29 09:00:00"}
	facts := []extractedMemory{
		{
			MessageID: 2, MessageType: "memory_facts",
			Content: "Alice Zhang leads infrastructure at Acme | since March 2026 | Berlin | Alice Zhang | a promotion [Acme, Alice Zhang]",
			ValidAt: "2026-03-01 00:00:00",
			Meta:    memoryRowMeta{FactType: "world", Entities: []string{"Alice Zhang", "Acme"}, EntityKeys: []string{"alice zhang", "acme"}},
		},
		{
			MessageID: 3, MessageType: "memory_facts",
			Content: "Alice Zhang moved to Lisbon | 2026-11-30 | Lisbon | Alice Zhang | a relocation [Alice Zhang, Lisbon]",
			ValidAt: "2026-11-30 00:00:00",
			Meta:    memoryRowMeta{FactType: "world", Entities: []string{"Alice Zhang", "Lisbon"}, EntityKeys: []string{"alice zhang", "lisbon"}},
		},
	}
	rows := make([]map[string]interface{}, 0, len(facts)+1)
	for _, item := range facts {
		row := buildExtractedMessage(0, mem.ID, msg, item)
		row["doc_id"] = mem.ID
		rows = append(rows, row)
	}
	entityID := memoryEntityDocID(mem.ID, entityKey("Alice Zhang"))
	entityRow := map[string]any{
		"id":             entityID,
		"doc_id":         mem.ID,
		"message_id":     memoryStableMessageID(entityID),
		"message_type":   memoryEntityMessageType,
		"memory_id":      mem.ID,
		"user_id":        "u-1",
		"agent_id":       "a-1",
		"session_id":     "s-1",
		"content":        "Alice Zhang",
		"valid_at":       "2026-03-01 00:00:00",
		"invalid_at":     nil,
		"forget_at":      nil,
		"status":         true,
		"invalid_at_flt": float64(memoryOpenEndEpochSeconds),
		"meta":           encodeMemoryRowMeta(memoryRowMeta{SourceMessageIDs: []int64{2, 3}, Aliases: []string{"A. Zhang"}}),
	}
	if seconds, ok := memoryEpochSeconds("2026-03-01 00:00:00"); ok {
		entityRow["valid_at_flt"] = seconds
	}
	rows = append(rows, entityRow)
	if _, err := docEngine.InsertChunks(ctx, rows, index, mem.ID, ""); err != nil {
		t.Fatalf("insert rows: %v", err)
	}
	time.Sleep(1500 * time.Millisecond)

	service := &MemoryService{docEngine: docEngine}
	memories := []*entity.Memory{&mem}
	condition := map[string]interface{}{
		"memory_id":    []string{mem.ID},
		"message_type": []string{"memory_facts"},
		"status":       1,
	}
	condition["must_not"] = memoryMessageExclusions(true)

	recalled, code, err := service.searchFactsWithArms(
		ctx, memories, condition, nil, memoryValidityFilter{},
		"Where does Alice Zhang work now?", 10, 0,
		map[string]interface{}{"arms": "bm25,graph,temporal"},
	)
	if err != nil || code != 0 {
		t.Fatalf("four-arm recall = %v, code %v", err, code)
	}
	byID := make(map[string]map[string]interface{}, len(recalled))
	for _, row := range recalled {
		byID[memoryStringParam(row["message_id"])] = row
		t.Logf("recalled message_id=%v type=%v retrieval=%v score=%v",
			row["message_id"], row["message_type"], row["retrieval"], row["score"])
	}
	if len(byID["2"]) == 0 || len(byID["3"]) == 0 {
		t.Fatalf("the graph arm did not reach both facts: %v", byID)
	}
	arms, _ := byID["3"]["retrieval"].(string)
	if !strings.Contains(arms, "graph") {
		t.Fatalf("fact 3 was not reached through the graph: %v", arms)
	}
	if !strings.Contains(arms, "temporal") {
		t.Fatalf("fact 3 was not reached through the temporal arm: %v", arms)
	}
}

func TestMemoryAnswerContextAgainstRealES(t *testing.T) {
	if os.Getenv("ES_TEST") != "1" {
		t.Skip("requires ES_TEST=1 and a real Elasticsearch service")
	}
	hosts, username, password := os.Getenv("ES_HOST"), os.Getenv("ES_USERNAME"), os.Getenv("ES_PASSWORD")
	if hosts == "" {
		hosts = "http://localhost:1200"
	}
	if username == "" {
		username = "elastic"
	}
	if password == "" {
		password = "infini_rag_flow"
	}
	setupMemoryMessageTestDB(t)
	tenant := fmt.Sprintf("answer%d", time.Now().UnixNano())
	prompts := setupMemoryAnswerChatProvider(t, tenant)
	ctx, cancel := context.WithTimeout(serviceTestContext(t, tenant, tenant), time.Minute)
	defer cancel()
	backend, err := elasticsearch.NewEngine(ctx, config.ElasticsearchConfig{
		Hosts: hosts, Username: username, Password: password,
	})
	if err != nil {
		t.Fatal(err)
	}

	description := "Delivery plans and meeting notes."
	extractionPrompt := PromptAssembler{}.AssembleSystemPrompt(DefaultMemoryTypes())
	mem := &entity.Memory{
		ID: "mem-answer", Name: "Answer integration", TenantID: tenant, UserID: tenant, MemoryType: dao.MemoryTypeFacts,
		EmbdID: "embedding-unused-by-bm25", LLMID: "answer-model", Description: &description, SystemPrompt: &extractionPrompt,
	}
	if err := dao.DB.Create(mem).Error; err != nil {
		t.Fatal(err)
	}
	index := MemoryIndexName(tenant)
	if err := backend.CreateChunkStore(ctx, index, mem.ID, 8, "", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		if err := backend.DropChunkStore(cleanupCtx, index, mem.ID); err != nil {
			t.Errorf("drop test memory index: %v", err)
		}
	})

	const validAt = "2026-03-05 10:00:00"
	const shortFact = "Aurora will ship from Berlin."
	const prefix = "开场内容。"
	const excerpt = "计划在柏林交付🚀。"
	const rawText = prefix + excerpt + "Aurora 尾注。"
	const rawID int64 = 1700000000000000001
	const factID int64 = 1700000000000000002
	const legacyFactID int64 = 1700000000000000003
	longFact := strings.Repeat("Chronicle records 交付计划. ", 80)
	sourceScope := MemoryMessage{AgentID: "agent-1", SessionID: "session-1", UserID: "user-1"}
	row := func(sourceID int64, scope MemoryMessage, item extractedMemory) map[string]interface{} {
		document := buildExtractedMessage(sourceID, mem.ID, scope, item)
		document["doc_id"] = mem.ID
		return document
	}
	documents := []map[string]interface{}{
		row(rawID, sourceScope, extractedMemory{
			MessageID: factID, MessageType: "memory_facts", Content: shortFact, ValidAt: validAt,
			Meta: memoryRowMeta{Sources: []memoryFactSource{{WindowID: "window-1", StartByte: len(prefix), EndByte: len(prefix + excerpt)}}},
		}),
		row(rawID, sourceScope, extractedMemory{
			MessageID: legacyFactID, MessageType: "memory_facts", Content: "Legacyanchor has a stored source ID.", ValidAt: validAt,
		}),
		row(0, sourceScope, extractedMemory{MessageID: rawID, MessageType: "raw", Content: rawText, ValidAt: validAt}),
		row(0, sourceScope, extractedMemory{MessageID: 103, MessageType: memoryObservationType, Content: "Aurora observation.", ValidAt: validAt}),
		row(0, sourceScope, extractedMemory{MessageID: 20, MessageType: "memory_facts", Content: longFact, ValidAt: validAt}),
	}
	for i, decoy := range []struct {
		scope            MemoryMessage
		validAt, invalid string
	}{
		{MemoryMessage{AgentID: "other", SessionID: "session-1", UserID: "user-1"}, validAt, ""},
		{MemoryMessage{AgentID: "agent-1", SessionID: "other", UserID: "user-1"}, validAt, ""},
		{MemoryMessage{AgentID: "agent-1", SessionID: "session-1", UserID: "other"}, validAt, ""},
		{sourceScope, "2026-02-28 10:00:00", ""},
		{sourceScope, "2026-03-18 10:00:00", ""},
		{sourceScope, validAt, "2026-03-17 10:00:00"},
	} {
		documents = append(documents, row(0, decoy.scope, extractedMemory{
			MessageID: int64(30 + i), MessageType: "memory_facts",
			Content: fmt.Sprintf("Aurora excluded match %d.", i), ValidAt: decoy.validAt, InvalidAt: decoy.invalid,
		}))
	}
	if _, err := backend.InsertChunks(ctx, documents, index, mem.ID, ""); err != nil {
		t.Fatal(err)
	}

	var rawLookups []string
	rawDocID := fmt.Sprintf("%s_%d", mem.ID, rawID)
	store := memoryAnswerChunkEngine{DocEngine: backend, getChunk: func(ctx context.Context, index, id string, datasets []string) (interface{}, error) {
		rawLookups = append(rawLookups, id)
		return backend.GetChunk(ctx, index, id, datasets)
	}}
	const capTokens = 96
	svc := NewMemoryService(dao.DB, store, WithMemoryConfig(config.MemoryConfig{Answer: config.MemoryAnswerConfig{MaxContextTokens: capTokens}}))
	req := AnswerMemoryRequest{
		Question: "aurora", QueryDate: "2026-03-21", Arms: "bm25", Types: []string{"memory_facts"},
		AgentID: "agent-1", SessionID: "session-1", UserID: "user-1",
		AsOf: "2026-03-20 00:00:00", ValidAtFrom: "2026-03-01 00:00:00", ValidAtTo: "2026-03-15 23:59:59",
	}
	for _, include := range []bool{false, true} {
		req.IncludeSourceSnippets = include
		got, err := svc.AnswerMemory(ctx, mem.ID, &req)
		if err != nil || got.Answer != "Fixture answer" || got.ContextTruncated || len(got.BasedOn) != 1 {
			t.Fatalf("include=%v: answer=%+v err=%v", include, got, err)
		}
		ref := got.BasedOn[0]
		system, user := readMemoryAnswerPrompt(t, prompts)
		if ref.MessageID != fmt.Sprint(factID) || ref.Text != shortFact || ref.MessageType != "memory_facts" || ref.SourceID != fmt.Sprint(rawID) ||
			system != memoryAnswerSystemPrompt+"\n\nMemory description:\n"+description ||
			!strings.HasPrefix(user, "Question date: 2026-03-21\n\nMemory rows:\n[1] "+shortFact) ||
			!strings.HasSuffix(user, "\n\nQuestion: aurora") || strings.Contains(user, "[2]") {
			t.Fatalf("include=%v: incorrect reference or prompt: ref=%+v system=%q user=%q", include, ref, system, user)
		}
		if include {
			if ref.SourceSnippet != excerpt || !strings.Contains(user, "\nSource excerpt: "+excerpt+"\n") ||
				!slices.Equal(rawLookups, []string{rawDocID}) || strings.Contains(user, prefix) || strings.Contains(user, "尾注") {
				t.Fatalf("expected exact raw range: snippet=%q lookups=%v user=%q", ref.SourceSnippet, rawLookups, user)
			}
		} else if ref.SourceSnippet != "" || len(rawLookups) != 0 || strings.Contains(user, "Source excerpt:") {
			t.Fatalf("source lookup was enabled by default: snippet=%q lookups=%v user=%q", ref.SourceSnippet, rawLookups, user)
		}
	}

	req.Question = "legacyanchor"
	legacy, err := svc.AnswerMemory(ctx, mem.ID, &req)
	if err != nil || len(legacy.BasedOn) != 1 || legacy.ContextTruncated {
		t.Fatalf("legacy source_id lookup: answer=%+v err=%v", legacy, err)
	}
	ref := legacy.BasedOn[0]
	_, legacyPrompt := readMemoryAnswerPrompt(t, prompts)
	if ref.MessageID != fmt.Sprint(legacyFactID) || ref.SourceID != fmt.Sprint(rawID) || len(ref.Sources) != 0 ||
		ref.SourceSnippet != rawText || !slices.Equal(rawLookups, []string{rawDocID, rawDocID}) ||
		!strings.Contains(legacyPrompt, "\nSource excerpt: "+rawText+"\n") {
		t.Fatalf("legacy ID precision lost: reference=%+v lookups=%v prompt=%q", ref, rawLookups, legacyPrompt)
	}

	req.Question = "chronicle"
	req.MaxTokens = 50000
	req.IncludeSourceSnippets = false
	got, err := svc.AnswerMemory(ctx, mem.ID, &req)
	if err != nil || !got.ContextTruncated || len(got.BasedOn) != 1 || got.BasedOn[0].MessageID != "20" {
		t.Fatalf("overlong real ES fact was not retained: answer=%+v err=%v", got, err)
	}
	_, user := readMemoryAnswerPrompt(t, prompts)
	_, contextAndQuestion, _ := strings.Cut(user, "Memory rows:\n")
	rendered, _, _ := strings.Cut(contextAndQuestion, "\n\nQuestion: ")
	if gotText := got.BasedOn[0].Text; gotText == "" || gotText == longFact || !strings.HasPrefix(longFact, gotText) ||
		!strings.HasPrefix(rendered, "[1] "+gotText) || tokenizer.NumTokensFromString(rendered) > capTokens {
		t.Fatalf("rendered context after clamping to %d tokens: %q", capTokens, rendered)
	}
}

func TestMemoryTimeFiltersAgainstRealES(t *testing.T) {
	if os.Getenv("ES_TEST") != "1" {
		t.Skip("requires ES_TEST=1 and a real Elasticsearch service")
	}
	hosts, username, password := os.Getenv("ES_HOST"), os.Getenv("ES_USERNAME"), os.Getenv("ES_PASSWORD")
	if hosts == "" {
		hosts = "http://localhost:1200"
	}
	if username == "" {
		username = "elastic"
	}
	if password == "" {
		password = "infini_rag_flow"
	}

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	backend, err := elasticsearch.NewEngine(ctx, config.ElasticsearchConfig{
		Hosts: hosts, Username: username, Password: password,
	})
	if err != nil {
		t.Fatal(err)
	}
	mem := &entity.Memory{ID: "mem-1", TenantID: fmt.Sprintf("memorytime%d", time.Now().UnixNano())}
	index := MemoryIndexName(mem.TenantID)
	if err := backend.CreateChunkStore(ctx, index, mem.ID, 8, "", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		if err := backend.DropChunkStore(cleanupCtx, index, mem.ID); err != nil {
			t.Errorf("drop temporary index: %v", err)
		}
	})

	row := func(id int64, start, end string) map[string]interface{} {
		document := buildExtractedMessage(0, mem.ID, MemoryMessage{SessionID: "time-test"}, extractedMemory{
			MessageID: id, MessageType: "memory_facts", Content: fmt.Sprintf("memory evidence %d", id),
			ValidAt: start, InvalidAt: end,
		})
		document["doc_id"] = mem.ID
		return document
	}
	legacy := row(4, "2026-02-01 00:00:01", "")
	delete(legacy, "valid_at_flt")
	documents := []map[string]interface{}{
		row(1, "2026-02-01 00:00:00", ""),
		row(2, "2026-02-28 23:59:59", ""),
		row(3, "2026-02-02 00:00:00", "2026-02-15 00:00:00"),
		legacy,
		row(5, "1969-12-30 00:00:00", ""),
		row(6, memoryOpenEndText, ""),
	}
	for i := range config.DefaultMemoryArmCandidateCap + 5 {
		documents = append(documents, row(int64(10+i), "2026-03-01 00:00:00", ""))
	}
	if _, err := backend.InsertChunks(ctx, documents, index, mem.ID, ""); err != nil {
		t.Fatal(err)
	}

	svc := &MemoryService{docEngine: backend}
	recall := func(t *testing.T, params map[string]interface{}, want ...string) {
		t.Helper()
		rows, code, err := queryMemoryMessageStrategy(ctx, svc, []*entity.Memory{mem}, map[string]interface{}{
			"message_type": []string{"memory_facts"},
		}, params, true)
		if err != nil || code != 0 {
			t.Fatalf("recall returned code %v, error %v", code, err)
		}
		var ids []string
		for _, row := range rows {
			ids = append(ids, memoryStringParam(row["message_id"]))
		}
		slices.Sort(ids)
		if !slices.Equal(ids, want) {
			t.Fatalf("returned IDs %v, want %v", ids, want)
		}
	}

	t.Run("relative window is applied before the cap", func(t *testing.T) {
		recall(t, map[string]interface{}{
			"query": "上个月修了什么？", "query_date": "2026-03-15", "fusion": "rrf", "arms": "temporal", "top_n": 10,
		}, "1", "2", "3", "4")
	})
	t.Run("relative window composes with explicit as-of", func(t *testing.T) {
		recall(t, map[string]interface{}{
			"query": "上个月修了什么？", "query_date": "2026-03-15", "fusion": "rrf", "arms": "temporal",
			"as_of": "2026-02-15 00:00:00", "top_n": 10,
		}, "1", "4")
	})
	t.Run("upper bound keeps old and pre-epoch rows", func(t *testing.T) {
		recall(t, map[string]interface{}{"valid_at_to": "2026-02-01 00:00:01", "top_n": 10}, "1", "4", "5")
	})
	t.Run("late as-of keeps open ends", func(t *testing.T) {
		recall(t, map[string]interface{}{
			"as_of": "2101-01-01T00:00:00Z", "valid_at_to": "2026-02-28 23:59:59", "top_n": 10,
		}, "1", "2", "4", "5")
	})
	t.Run("a real local start can have the sentinel spelling", func(t *testing.T) {
		recall(t, map[string]interface{}{
			"valid_at_from": memoryOpenEndText, "valid_at_to": memoryOpenEndText, "top_n": 10,
		}, "6")
	})
	t.Run("relative cutoff keeps a real start encoded as sentinel", func(t *testing.T) {
		localStart, err := time.ParseInLocation(memoryTimeLayout, memoryOpenEndText, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		recall(t, map[string]interface{}{
			"query": "What happened today?", "query_date": localStart.UTC().Format(time.RFC3339),
			"fusion": "rrf", "arms": "temporal", "top_n": 10,
		}, "6")
	})
}

// TestMemoryArmAblationAgainstRealES measures what each recall arm contributes.
// It cannot report accuracy (that needs an answering model), so it reports the
// part that accuracy hides: which rows each arm alone can reach, and whether the
// fused page still holds all of them. Run it with ES_TEST=1 to reproduce the
// numbers quoted in the retrieval design notes.
func TestMemoryArmAblationAgainstRealES(t *testing.T) {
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

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	esEngine, err := elasticsearch.NewEngine(ctx, config.ElasticsearchConfig{
		Hosts: hosts, Username: username, Password: password,
	})
	if err != nil {
		t.Fatalf("connect elasticsearch: %v", err)
	}
	var docEngine engine.DocEngine = esEngine

	tenant := fmt.Sprintf("ablate%d", time.Now().UnixNano())
	mem := entity.Memory{ID: "mem-1", TenantID: tenant}
	index := MemoryIndexName(tenant)
	if err := docEngine.CreateChunkStore(ctx, index, mem.ID, 8, "", ""); err != nil {
		t.Fatalf("create memory index: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cleanupCancel()
		_ = docEngine.DropChunkStore(cleanupCtx, index, mem.ID)
	})

	msg := MemoryMessage{UserID: "u-1", AgentID: "a-1", SessionID: "s-1", CreatedAt: "2026-11-29 09:00:00"}
	facts := []extractedMemory{
		{
			MessageID: 2, MessageType: "memory_facts",
			Content: "Alice Zhang leads the infrastructure team | March 2026 | Berlin | Alice Zhang",
			ValidAt: "2026-03-01 00:00:00",
			Meta:    memoryRowMeta{FactType: "world", EntityKeys: []string{"alice zhang"}},
		},
		{
			// Deliberately worded so that neither "Alice Zhang" nor "work"
			// appears: only the entity link can reach this row.
			MessageID: 3, MessageType: "memory_facts",
			Content: "The infrastructure team reports to her | March 2026 | Berlin",
			ValidAt: "2026-03-02 00:00:00",
			Meta:    memoryRowMeta{FactType: "world", EntityKeys: []string{"alice zhang"}},
		},
		{
			// Only the time filter can reach this row: the question names no
			// token its text contains.
			MessageID: 4, MessageType: "memory_facts",
			Content: "A relocation took place | Europe",
			ValidAt: "2026-10-05 00:00:00",
			Meta:    memoryRowMeta{FactType: "world"},
		},
	}
	rows := make([]map[string]interface{}, 0, len(facts)+1)
	for _, item := range facts {
		row := buildExtractedMessage(0, mem.ID, msg, item)
		row["doc_id"] = mem.ID
		rows = append(rows, row)
	}
	entityID := memoryEntityDocID(mem.ID, entityKey("Alice Zhang"))
	entityRow := map[string]any{
		"id":             entityID,
		"doc_id":         mem.ID,
		"message_id":     memoryStableMessageID(entityID),
		"message_type":   memoryEntityMessageType,
		"memory_id":      mem.ID,
		"user_id":        "u-1",
		"agent_id":       "a-1",
		"session_id":     "s-1",
		"content":        "Alice Zhang",
		"valid_at":       "2026-03-01 00:00:00",
		"invalid_at":     nil,
		"forget_at":      nil,
		"status":         true,
		"invalid_at_flt": float64(memoryOpenEndEpochSeconds),
		"meta":           encodeMemoryRowMeta(memoryRowMeta{SourceMessageIDs: []int64{2, 3}}),
	}
	if seconds, ok := memoryEpochSeconds("2026-03-01 00:00:00"); ok {
		entityRow["valid_at_flt"] = seconds
	}
	rows = append(rows, entityRow)
	if _, err := docEngine.InsertChunks(ctx, rows, index, mem.ID, ""); err != nil {
		t.Fatalf("insert rows: %v", err)
	}
	time.Sleep(1500 * time.Millisecond)

	service := &MemoryService{docEngine: docEngine}
	memories := []*entity.Memory{&mem}
	condition := map[string]interface{}{
		"memory_id":    []string{mem.ID},
		"message_type": []string{"memory_facts"},
		"status":       1,
	}
	condition["must_not"] = memoryMessageExclusions(true)

	recall := func(arms, boosts, question string) []string {
		params := map[string]interface{}{"arms": arms, "query_date": "2026-11-29 09:00:00"}
		if boosts != "" {
			params["boosts"] = boosts
		}
		out, code, err := service.searchFactsWithArms(
			ctx, memories, condition, nil, memoryValidityFilter{}, question, 10, 0, params,
		)
		if err != nil || code != 0 {
			t.Fatalf("arms=%s question=%q: %v, code %v", arms, question, err, code)
		}
		ids := make([]string, 0, len(out))
		for _, row := range out {
			ids = append(ids, memoryStringParam(row["message_id"]))
			t.Logf("  arms=%-28s boosts=%-8s q=%-45q -> id=%v tags=%v score=%v",
				arms, boosts, question, row["message_id"], row["retrieval"], row["score"])
		}
		return ids
	}

	work := "Where does Alice Zhang work?"
	october := "What happened around early October 2026?"

	bm25Only := recall("bm25", "", work)
	graphOnly := recall("graph", "", work)
	temporalOnly := recall("temporal", "", october)
	fused := recall("bm25,graph,temporal", "", work)
	withWindow := recall("temporal", "", october)
	withoutBoosts := recall("temporal", "none", october)

	if !containsID(bm25Only, "2") || containsID(bm25Only, "3") {
		t.Fatalf("bm25-only should reach 2 but not 3: %v", bm25Only)
	}
	if !containsID(graphOnly, "3") {
		t.Fatalf("graph-only should reach the pronoun-wording fact 3: %v", graphOnly)
	}
	if containsID(graphOnly, "4") {
		t.Fatalf("graph-only should not reach the unlinked October fact: %v", graphOnly)
	}
	if !containsID(temporalOnly, "4") {
		t.Fatalf("temporal-only should reach the October fact 4: %v", temporalOnly)
	}
	if !containsID(fused, "2") || !containsID(fused, "3") {
		t.Fatalf("the fused page must keep both worded and linked facts: %v", fused)
	}
	if len(withWindow) == 0 || len(withoutBoosts) == 0 || withWindow[0] != withoutBoosts[0] {
		t.Logf("window boost did not change the top row: with=%v without=%v", withWindow, withoutBoosts)
	}
}

func containsID(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

// TestMemoryRetrievalAgainstRealES checks type routing, stable cross-date
// pagination, and candidate limits against Elasticsearch. It also verifies
// that default recall omits supplemental rows and only visible overview
// rows receive raw leads when overview_quota is set.
func TestMemoryRetrievalAgainstRealES(t *testing.T) {
	if os.Getenv("ES_TEST") != "1" {
		t.Skip("requires ES_TEST=1 and a real Elasticsearch service")
	}
	hosts, username, password := os.Getenv("ES_HOST"), os.Getenv("ES_USERNAME"), os.Getenv("ES_PASSWORD")
	if hosts == "" {
		hosts = "http://localhost:1200"
	}
	if username == "" {
		username = "elastic"
	}
	if password == "" {
		password = "infini_rag_flow"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	esEngine, err := elasticsearch.NewEngine(ctx, config.ElasticsearchConfig{
		Hosts: hosts, Username: username, Password: password,
	})
	if err != nil {
		t.Fatalf("connect elasticsearch: %v", err)
	}
	setupMemoryMessageTestDB(t)
	t.Setenv("ALLOW_ANY_HOST", "1")
	embServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.Copy(io.Discard, req.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2,0.3,0.4,0.5,0.6,0.7,0.8]}],"model":"embd-es","usage":{"prompt_tokens":1,"total_tokens":1}}`)
	}))
	t.Cleanup(embServer.Close)
	embExtra, err := json.Marshal(map[string]string{"base_url": embServer.URL})
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []interface{}{
		&entity.TenantModelProvider{ID: "es-emb-provider", UserID: "u-1", TenantID: "retrieval-tenant", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "es-emb-instance", ProviderID: "es-emb-provider", InstanceName: "es-emb", APIKey: "fixture-key", Status: "active", Extra: string(embExtra)},
		&entity.TenantModel{ID: "embd-es", ModelName: "embd-es", ProviderID: "es-emb-provider", InstanceID: "es-emb-instance", ModelType: int(entity.ModelTypeEmbedding), Status: "active", Extra: "{}"},
	} {
		if err := dao.DB.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}

	mem := &entity.Memory{ID: "mem-1", TenantID: fmt.Sprintf("retrieval%d", time.Now().UnixNano()), EmbdID: "embd-es"}
	// Match embedding provider ownership to mem.TenantID for model resolution.
	if err := dao.DB.Model(&entity.TenantModelProvider{}).Where("id = ?", "es-emb-provider").
		Updates(map[string]interface{}{"user_id": mem.TenantID, "tenant_id": mem.TenantID}).Error; err != nil {
		t.Fatal(err)
	}
	ctx = serviceTestContext(t, mem.TenantID, mem.TenantID)
	index := MemoryIndexName(mem.TenantID)
	if err := esEngine.CreateChunkStore(ctx, index, mem.ID, 8, "", ""); err != nil {
		t.Fatalf("create memory index: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cleanupCancel()
		_ = esEngine.DropChunkStore(cleanupCtx, index, mem.ID)
	})

	insert := func(id int64, msgType, session, validAt, content string, meta memoryRowMeta) {
		doc := buildExtractedMessage(0, mem.ID, MemoryMessage{UserID: "u-1", AgentID: "a-1", SessionID: session}, extractedMemory{
			MessageID: id, MessageType: msgType, Content: content, ValidAt: validAt, Meta: meta,
		})
		doc["doc_id"] = mem.ID
		if _, err := esEngine.InsertChunks(ctx, []map[string]interface{}{doc}, index, mem.ID, ""); err != nil {
			t.Fatalf("insert %d: %v", id, err)
		}
	}

	// Seven facts A..G: A..F share 2026-03-01, G is on 2026-02-01.
	// Term frequency gives A (7x) > B (6x) > ... > G (1x) under BM25.
	for i, ch := range []string{"A", "B", "C", "D", "E", "F", "G"} {
		validAt := "2026-03-01 00:00:00"
		if ch == "G" {
			validAt = "2026-02-01 00:00:00"
		}
		repeats := 7 - i
		content := "alpha " + strings.Repeat("zephyr ", repeats) + "marker-" + ch
		insert(int64(i+1), "memory_facts", "s1", validAt, content, memoryRowMeta{FactType: "world"})
	}
	insert(101, memoryObservationType, "s1", "2026-03-01 00:00:00", "alpha zephyr observation note", memoryRowMeta{FactType: "world"})
	insert(201, "raw", "s1", "2026-03-01 00:00:00", "alpha zephyr raw lead opening s1", memoryRowMeta{})
	insert(202, "raw", "s2", "2026-03-02 00:00:00", "alpha zephyr raw lead opening s2", memoryRowMeta{})
	insert(301, memoryTopicsMessageType, "s1", "2026-03-01 00:00:00", "topic headline s1", memoryRowMeta{TopicSeq: 0})
	insert(302, memoryTopicsMessageType, "s2", "2026-03-02 00:00:00", "topic headline s2", memoryRowMeta{TopicSeq: 0})
	insert(401, memoryTranscriptMessageType, "s1", "2026-03-01 00:00:00", "alpha zephyr transcript chunk", memoryRowMeta{})
	insert(501, memoryEntityMessageType, "s1", "2026-03-01 00:00:00", "Alpha Entity", memoryRowMeta{SourceMessageIDs: []int64{1}})
	insert(601, memoryLinkMessageType, "s1", "2026-03-01 00:00:00", "alpha link", memoryRowMeta{LinkType: memoryLinkTemporal})
	time.Sleep(1500 * time.Millisecond)

	svc := NewMemoryService(nil, esEngine)

	t.Run("blank search browses visible messages by date", func(t *testing.T) {
		seedUnifiedSearchMemory(t, mem.ID, mem.TenantID, dao.MemoryTypeFacts, mem.EmbdID, nil)
		search := NewMemoryService(dao.DB, esEngine)
		rows, code, err := search.SearchMessages(ctx, MemorySearchRequest{
			MemoryIDs: []string{mem.ID}, Query: "  ", UserID: "u-1",
		})
		if err != nil || code != common.CodeSuccess || len(rows) != 10 {
			t.Fatalf("browse: got %d messages, code=%v err=%v", len(rows), code, err)
		}
		if fmt.Sprint(rows[0]["message_id"]) != "202" {
			t.Fatalf("expected newest raw message first, got %v", rows[0])
		}
		for _, row := range rows {
			switch row["message_type"] {
			case "raw", "memory_facts", memoryObservationType:
			default:
				t.Fatalf("unexpected derived message: %v", row)
			}
		}
	})

	t.Run("default omits supplemental rows", func(t *testing.T) {
		rows, code, err := queryMemoryMessageStrategy(ctx, svc, []*entity.Memory{mem}, map[string]interface{}{
			"message_type": []string{"memory_facts", memoryObservationType},
		}, map[string]interface{}{
			"query": "alpha zephyr", "fusion": "rrf", "arms": "bm25", "top_n": 10,
		}, false)
		if err != nil || code != 0 || len(rows) == 0 {
			t.Fatalf("default recall: len=%d code=%v err=%v", len(rows), code, err)
		}
		for _, row := range rows {
			mt := memoryStringParam(row["message_type"])
			if mt != "memory_facts" && mt != memoryObservationType {
				t.Fatalf("unexpected supplemental row type %q in default recall", mt)
			}
		}
	})

	t.Run("explicit types whitelist and routing", func(t *testing.T) {
		for _, tc := range []struct {
			types       []string
			wantRRF     bool
			allowedOnly map[string]bool
		}{
			{[]string{"memory_facts"}, true, map[string]bool{"memory_facts": true}},
			{[]string{"raw"}, true, map[string]bool{"raw": true}},
			{[]string{"memory_facts", "raw"}, true, map[string]bool{"memory_facts": true, "raw": true}},
			{[]string{"memory_facts", memoryTopicsMessageType}, false, map[string]bool{"memory_facts": true, memoryTopicsMessageType: true}},
			{[]string{memoryTranscriptMessageType}, false, map[string]bool{memoryTranscriptMessageType: true}},
			{[]string{memoryEntityMessageType}, false, map[string]bool{memoryEntityMessageType: true}},
			{[]string{memoryLinkMessageType}, false, map[string]bool{memoryLinkMessageType: true}},
		} {
			rows, code, err := queryMemoryMessageStrategy(ctx, svc, []*entity.Memory{mem}, map[string]interface{}{
				"message_type": tc.types,
			}, map[string]interface{}{
				"query": "alpha zephyr", "fusion": "rrf", "arms": "bm25", "top_n": 10,
			}, true)
			if err != nil || code != 0 || len(rows) == 0 {
				t.Fatalf("types=%v: len=%d code=%v err=%v", tc.types, len(rows), code, err)
			}
			for _, row := range rows {
				mt := memoryStringParam(row["message_type"])
				if !tc.allowedOnly[mt] {
					t.Fatalf("types=%v leaked row type %q", tc.types, mt)
				}
				_, hasRetrieval := row["retrieval"]
				if tc.wantRRF && !hasRetrieval {
					t.Fatalf("types=%v expected RRF retrieval metadata, got %v", tc.types, row)
				}
				if !tc.wantRRF && hasRetrieval {
					t.Fatalf("types=%v expected engine path without retrieval metadata, got %v", tc.types, row)
				}
			}
		}
	})

	t.Run("cross-date pagination is stable", func(t *testing.T) {
		var collected []string
		for _, offset := range []int{0, 6, 2, 4, 8} {
			rows, code, err := queryMemoryMessageStrategy(ctx, svc, []*entity.Memory{mem}, map[string]interface{}{
				"message_type": []string{"memory_facts"},
			}, map[string]interface{}{
				"query": "alpha zephyr", "fusion": "rrf", "arms": "bm25", "top_n": 2, "offset": offset,
			}, true)
			if err != nil || code != 0 {
				t.Fatalf("offset=%d: code=%v err=%v", offset, code, err)
			}
			if offset == 8 && len(rows) != 0 {
				t.Fatalf("offset=8 expected empty page, got %d rows", len(rows))
			}
			if offset == 6 && len(rows) != 1 {
				t.Fatalf("offset=6 expected 1 row, got %d rows", len(rows))
			}
			for _, row := range rows {
				collected = append(collected, memoryStringParam(row["message_id"]))
			}
		}
		slices.Sort(collected)
		want := []string{"1", "2", "3", "4", "5", "6", "7"}
		if !slices.Equal(collected, want) {
			t.Fatalf("paginated IDs = %v, want each of %v once", collected, want)
		}
	})

	t.Run("on-demand overview attaches raw leads lazily", func(t *testing.T) {
		page0, code, err := queryMemoryMessageStrategy(ctx, svc, []*entity.Memory{mem}, map[string]interface{}{
			"message_type": []string{"memory_facts"},
		}, map[string]interface{}{
			"query": "alpha zephyr", "fusion": "rrf", "arms": "bm25", "top_n": 2, "offset": 0, "overview_quota": 2,
		}, false)
		if err != nil || code != 0 || len(page0) != 2 {
			t.Fatalf("page0: len=%d code=%v err=%v", len(page0), code, err)
		}
		for _, row := range page0 {
			if memoryStringParam(row["message_type"]) != memoryTopicsMessageType ||
				!strings.Contains(memoryStringParam(row["content"]), "raw lead opening") {
				t.Fatalf("overview row missing lazy raw excerpt: %v", row)
			}
		}
		page1, code, err := queryMemoryMessageStrategy(ctx, svc, []*entity.Memory{mem}, map[string]interface{}{
			"message_type": []string{"memory_facts"},
		}, map[string]interface{}{
			"query": "alpha zephyr", "fusion": "rrf", "arms": "bm25", "top_n": 2, "offset": 2, "overview_quota": 2,
		}, false)
		if err != nil || code != 0 || len(page1) != 2 {
			t.Fatalf("page1: len=%d code=%v err=%v", len(page1), code, err)
		}
		for _, row := range page1 {
			if memoryStringParam(row["message_type"]) != "memory_facts" {
				t.Fatalf("page1 expected facts after overview offset, got %v", row)
			}
		}
	})

	t.Run("configured hard caps bound results", func(t *testing.T) {
		capped := NewMemoryService(nil, esEngine, WithMemoryConfig(config.MemoryConfig{Retrieval: config.MemoryRetrievalConfig{
			ArmCandidateCap: 2, FusionPoolCap: 3, RerankPoolCap: 3,
		}}))
		rows, code, err := queryMemoryMessageStrategy(ctx, capped, []*entity.Memory{mem}, map[string]interface{}{
			"message_type": []string{"memory_facts"},
		}, map[string]interface{}{
			"query": "alpha zephyr", "fusion": "rrf", "arms": "bm25", "top_n": 10,
		}, true)
		if err != nil || code != 0 {
			t.Fatalf("capped recall: code=%v err=%v", code, err)
		}
		if len(rows) != 2 {
			t.Fatalf("capped recall len=%d, want 2 (arm_candidate_cap)", len(rows))
		}
	})
}

type observedMemoryGraphStore struct {
	engine.DocEngine
	searches []*enginetypes.SearchRequest
}

func (e *observedMemoryGraphStore) Search(ctx context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	e.searches = append(e.searches, req)
	return e.DocEngine.Search(ctx, req)
}

func TestMemoryGraphDeploymentAgainstRealES(t *testing.T) {
	if os.Getenv("ES_TEST") != "1" {
		t.Skip("requires ES_TEST=1 and a real Elasticsearch service")
	}
	host, username, password := os.Getenv("ES_HOST"), os.Getenv("ES_USERNAME"), os.Getenv("ES_PASSWORD")
	if host == "" {
		host = "http://localhost:1200"
	}
	if username == "" {
		username = "elastic"
	}
	if password == "" {
		password = "infini_rag_flow"
	}
	tenant := fmt.Sprintf("graphdeploy%d", time.Now().UnixNano())
	mem, extraction, msg := setupMemoryGraphExtractionFixture(t, tenant)
	ctx, cancel := context.WithTimeout(serviceTestContext(t, tenant, tenant), 90*time.Second)
	defer cancel()
	es, err := elasticsearch.NewEngine(ctx, config.ElasticsearchConfig{
		Hosts: host, Username: username, Password: password,
	})
	if err != nil {
		t.Fatal(err)
	}
	index := MemoryIndexName(tenant)
	// Simulate a pre-upgrade index whose dynamic mapping guessed text. The
	// ordinary store creation path fills in the rest of the memory envelope.
	legacyMapping := `{"mappings":{"properties":{"mentioned_at":{"type":"text","fields":{"keyword":{"type":"keyword"}}}}}}`
	firstHost := strings.TrimSpace(strings.Split(host, ",")[0])
	create, err := http.NewRequestWithContext(ctx, http.MethodPut, strings.TrimRight(firstHost, "/")+"/"+index, strings.NewReader(legacyMapping))
	if err != nil {
		t.Fatal(err)
	}
	create.SetBasicAuth(username, password)
	create.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(create)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil || res.StatusCode >= http.StatusBadRequest {
		t.Fatalf("create legacy memory mapping: %s (%v): %s", res.Status, err, body)
	}
	t.Cleanup(func() {
		cleanup, finish := context.WithTimeout(context.Background(), 15*time.Second)
		defer finish()
		if err := es.DropChunkStore(cleanup, index, mem.ID); err != nil {
			t.Errorf("drop test memory index: %v", err)
		}
	})
	if err := es.CreateChunkStore(ctx, index, mem.ID, 8, "", ""); err != nil {
		t.Fatal(err)
	}

	const lower int64 = 9007199254740995
	const upper int64 = 9007199254740996
	const forgottenFact int64 = 97
	const historicalLink int64 = 98
	const factTime = "2026-12-22 08:00:00"
	const forgottenAt = "2026-12-22 11:00:00"
	doc := func(id int64, kind, content, validAt string) map[string]interface{} {
		return map[string]interface{}{
			"id": fmt.Sprintf("%s_%d", mem.ID, id), "doc_id": mem.ID, "memory_id": mem.ID,
			"message_id": id, "message_type": kind, "content": content, "valid_at": validAt, "status": true,
		}
	}
	legacy := doc(61, memoryEntityMessageType, "Legacy entity", "2025-01-01 00:00:00")
	active := doc(62, memoryEntityMessageType, "Recently mentioned entity", "2020-01-01 00:00:00")
	active["mentioned_at"] = "2026-11-01T06:05:00Z"
	earlier := doc(64, memoryEntityMessageType, "Mentioned before the clock rolled back", "2020-01-01 00:00:00")
	earlier["mentioned_at"] = "2026-11-01T05:50:00Z"
	forgottenEntity := doc(63, memoryEntityMessageType, "Forgotten entity", "2020-01-01 00:00:00")
	forgottenEntity["mentioned_at"], forgottenEntity["forget_at"] = "2026-12-22T11:00:00Z", forgottenAt
	forgotten := doc(forgottenFact, "memory_facts", "Forgotten fact", factTime)
	forgotten["forget_at"] = forgottenAt

	group := mergeGroupKey("memory_facts", memoryFactTypeWorld)
	observation := doc(71, memoryObservationType, "Older visible observation", "2020-01-01 00:00:00")
	observation["meta"] = encodeMemoryRowMeta(memoryRowMeta{MergeGroup: group})
	observation["q_8_vec"] = []float64{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.79}
	forgottenObservation := doc(72, memoryObservationType, "Forgotten nearest observation", factTime)
	forgottenObservation["meta"] = observation["meta"]
	forgottenObservation["forget_at"] = forgottenAt
	forgottenObservation["q_8_vec"] = []float64{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8}
	newestObservation := doc(73, memoryObservationType, "Recent observation closest to the query", factTime)
	newestObservation["meta"] = observation["meta"]
	newestObservation["q_8_vec"] = forgottenObservation["q_8_vec"]

	rows := []map[string]interface{}{
		legacy, active, earlier, forgottenEntity,
		doc(lower, "memory_facts", "Earlier lower ID", factTime),
		doc(upper, "memory_facts", "Earlier upper ID", factTime),
		forgotten, doc(historicalLink, memoryLinkMessageType, "Historical link", factTime),
		legacyGraphTopicFixture(doc(upper, memoryTopicsMessageType, "Second topic", factTime), mem.ID),
		// Topic rows have distinct document IDs even when they reuse test message IDs.
		legacyGraphTopicFixture(doc(lower, memoryTopicsMessageType, "First topic", factTime), mem.ID),
		observation, forgottenObservation, newestObservation,
	}
	for i := 1; i < memoryConsolidationRecallExtra; i++ {
		row := doc(1000+int64(i), memoryObservationType, fmt.Sprintf("Eligible older observation %d", i), "2021-01-01 00:00:00")
		row["meta"] = observation["meta"]
		row["q_8_vec"] = []float64{0.2, 0.1, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8}
		rows = append(rows, row)
	}
	if _, err := es.InsertChunks(ctx, rows, index, mem.ID, ""); err != nil {
		t.Fatal(err)
	}

	store := &observedMemoryGraphStore{DocEngine: es}
	graphConfig := config.MemoryGraphConfig{EntityCandidateScan: 1}
	consolidationConfig := config.MemoryConsolidationConfig{ObservationScan: 2, ObservationLimit: 1}
	svc := NewMemoryService(dao.DB, store, WithMemoryConfig(config.MemoryConfig{Graph: graphConfig, Consolidation: consolidationConfig}))
	messages := NewMemoryMessageService(svc)
	memoryResponse := &CreateMemoryResponse{Memory: *mem}
	candidates := messages.loadMemoryEntityCandidates(ctx, memoryResponse)
	if len(candidates) != 1 || candidates[0].Name != active["content"] {
		t.Fatalf("legacy-mapped entity candidates = %+v", candidates)
	}
	if len(store.searches) != 2 || store.searches[0].Limit != 1 || store.searches[1].Limit != 1 {
		t.Fatalf("expected two bounded entity queries, got %+v", store.searches)
	}
	recent := messages.loadRecentMemoryRows(ctx, memoryResponse, []string{"memory_facts"}, 10)
	seen := map[int64]bool{}
	for _, row := range recent {
		seen[row.MessageID] = true
	}
	if len(recent) != 2 || !seen[lower] || !seen[upper] {
		t.Fatalf("recent rows = %+v, want only both unforgotten 64-bit IDs", recent)
	}

	t.Run("supplemental recall skips forgotten and already selected observations", func(t *testing.T) {
		observations, err := svc.loadObservations(ctx, memoryResponse, group)
		if err != nil || len(observations) != 1 || observations[0].Text != newestObservation["content"] {
			t.Fatalf("recent observations = %+v, %v", observations, err)
		}
		row := consolidationSourceRow{MergeGroup: group, Content: "Relevant source fact"}
		triage, err := messages.recallTriageCandidates(ctx, memoryResponse, row)
		if err != nil {
			t.Fatal(err)
		}
		if len(triage) != triageCandidateLimit || triage[0].Text != newestObservation["content"] {
			t.Fatalf("triage candidates = %+v, want the nearest visible observations, capped at %d", triage, triageCandidateLimit)
		}
		augmented, err := messages.augmentObservationsWithRecall(ctx, memoryResponse, group, []consolidationSourceRow{row}, observations)
		if err != nil {
			t.Fatal(err)
		}
		if len(augmented) != 1+memoryConsolidationRecallExtra || augmented[1].Text != observation["content"] {
			t.Fatalf("augmented observations = %+v, want all %d additional candidates", augmented, memoryConsolidationRecallExtra)
		}
		seen := map[string]bool{}
		for _, item := range augmented {
			if seen[item.ID] || item.ID == forgottenObservation["id"] {
				t.Fatalf("unexpected or repeated observation in recall: %+v", item)
			}
			seen[item.ID] = true
		}
	})

	t.Run("topic ordering preserves adjacent 64-bit IDs", func(t *testing.T) {
		rows, err := svc.searchMemoryTopics(ctx, []*entity.Memory{mem}, map[string]interface{}{"memory_id": []string{mem.ID}}, 2)
		if err != nil || len(rows) != 2 || memoryInt64Param(rows[0]["message_id"]) != lower || memoryInt64Param(rows[1]["message_id"]) != upper {
			t.Fatalf("topics = %v, %v, want both IDs in order", rows, err)
		}
	})

	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("write_links_%t", enabled), func(t *testing.T) {
			store.searches = nil
			graphConfig.WriteLinks = enabled
			current := NewMemoryService(dao.DB, store, WithMemoryConfig(config.MemoryConfig{Graph: graphConfig}))
			worker := NewMemoryMessageService(current)
			if err := worker.storeMemoryTaskExtraction(ctx, extraction, msg); err != nil {
				t.Fatal(err)
			}
			searches := memoryGraphRecentSearchCount(store.searches)
			if !enabled && searches != 0 || enabled && searches != 1 {
				t.Fatalf("recent queries = %d with write_links=%t", searches, enabled)
			}
			entityResult, err := es.Search(ctx, &enginetypes.SearchRequest{IndexNames: []string{index}, Filter: map[string]interface{}{
				"id": []string{memoryEntityDocID(mem.ID, "aurora")},
			}})
			if err != nil || entityResult == nil || len(entityResult.Chunks) != 1 ||
				!slices.Equal(decodeMemoryRowMeta(entityResult.Chunks[0]["meta"]).SourceMessageIDs, []int64{51, 52}) {
				t.Fatalf("entity with unique sources not stored: %+v, %v", entityResult, err)
			}
			links, code, err := queryMemoryMessageStrategy(ctx, current, []*entity.Memory{mem},
				map[string]interface{}{"memory_id": []string{mem.ID}, "message_type": []string{memoryLinkMessageType}},
				map[string]interface{}{"top_n": 30}, true)
			if err != nil {
				t.Fatalf("explicit link query failed with code %v: %v", code, err)
			}
			if !enabled && (len(links) != 1 || memoryInt64Param(links[0]["message_id"]) != historicalLink) {
				t.Fatalf("expected only the historical link when disabled, got %+v", links)
			}
			if enabled {
				edgeRows, err := es.Search(ctx, &enginetypes.SearchRequest{IndexNames: []string{index}, Limit: 30,
					Filter: map[string]interface{}{"memory_id": []string{mem.ID}, "message_type": []string{memoryLinkMessageType}}})
				if err != nil {
					t.Fatal(err)
				}
				endpoints := map[int64]bool{}
				for _, edge := range edgeRows.Chunks {
					meta := decodeMemoryRowMeta(edge["meta"])
					endpoints[meta.LinkFrom], endpoints[meta.LinkTo] = true, true
				}
				if len(links) <= 1 || !endpoints[lower] || !endpoints[upper] || endpoints[forgottenFact] {
					t.Fatalf("new edges did not preserve the intended recent IDs: %v", endpoints)
				}
			}
		})
	}
}

func legacyGraphTopicFixture(row map[string]interface{}, memoryID string) map[string]interface{} {
	row["id"] = fmt.Sprintf("%s_topic_%v", memoryID, row["message_id"])
	return row
}
