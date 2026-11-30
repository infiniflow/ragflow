//go:build integration

package service

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"ragflow/internal/engine"
	"ragflow/internal/engine/elasticsearch"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"
)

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
			FactType: "world", FactKind: "conversation",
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
				FactType: "world", FactKind: "event",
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
				FactType: "world", FactKind: "event",
				Entities:   []string{"Alice", "Shanghai"},
				Evidence:   "she said the move happened last week",
				Supersedes: []string{"Alice lived in Chengdu"},
				CausedBy:   []string{"Alice got a new job at Acme"},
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
	if replaced := messages.supersedeMemoryFacts(ctx, mem, items, recent, now); replaced != 1 {
		t.Fatalf("replaced rows = %d, want 1", replaced)
	}
	messages.upsertMemoryEntities(ctx, mem, msg, memoryEntitiesFromItems(items), now)
	messages.writeMemoryLinks(ctx, mem, msg, items, nil, recent, now)

	// Read everything back from the index.
	all, err := docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames: []string{index},
		Limit:      50,
		SelectFields: []string{
			"id", "message_id", "message_type", "bucket", "content",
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
		t.Logf("row kind=%-12s bucket=%-8s valid_flt=%v invalid_flt=%v content=%.42q meta=%v",
			kind, memoryStringParam(row["bucket"]), row["valid_at_flt"], row["invalid_at_flt"],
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
		linkTypes[memoryStringParam(row["bucket"])]++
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
	for key, value := range validity.numericConditions() {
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
	for key, value := range earlyValidity.numericConditions() {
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
}
