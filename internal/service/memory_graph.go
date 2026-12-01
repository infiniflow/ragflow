package service

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"time"

	"ragflow/internal/common"
	enginetypes "ragflow/internal/engine/types"
)

// The memory graph is three networks written next to the fact rows they describe:
//
//   - entities: one row per canonical name, carrying the message ids that
//     mention it (the join the graph traverses in both directions);
//   - links:    temporal / semantic / causal edges between two extracted rows;
//   - expiry:   a replacing statement stamps the replaced rows invalid at
//     ingest, so a recall on "what is true now" never has to filter it out.
//
// They are ordinary rows of the memory index — the row kind lives in
// message_type, the merge partition in fact_type — because a memory is one
// index and every engine has to answer the same queries against it. Nothing
// here adds a column: the row state rides in meta, exactly like the observation
// fields already do.
const (
	memoryEntityMessageType = "entity"
	memoryLinkMessageType   = "link"

	memoryLinkTemporal = "temporal"
	memoryLinkSemantic = "semantic"
	memoryLinkCausal   = "causal"

	// memoryEntityMentionLimit caps the reverse index an entity row carries. An
	// entity mentioned more often than this keeps its newest mentions; the row
	// is a recall aid, not an authoritative count.
	memoryEntityMentionLimit = 200
	// memoryEntityCooccurrenceLimit caps the co-mentioned neighbours stored per
	// entity row.
	memoryEntityCooccurrenceLimit = 8

	// memoryTemporalLinkWindow is the largest occurrence gap two rows may have
	// and still be linked as neighbours; memoryTemporalLinksPerRow bounds the
	// edges one row may contribute so a dense batch cannot explode the graph.
	memoryTemporalLinkWindow   = 24 * time.Hour
	memoryTemporalLinksPerRow  = 20
	memorySemanticLinkMinScore = 0.7

	// memoryOpenEndEpochSeconds is the storage form of "still valid": a numeric
	// upper bound far enough out that an as-of query can be a plain range.
	memoryOpenEndEpochSeconds = 4102444800 // 2100-01-01T00:00:00Z
	memoryOpenEndText         = "2100-01-01 00:00:00"

	// memoryWindowCharBudget is the extraction chunk budget (hindsight's
	// retain_chunk_size is 3000 characters); memoryWindowSessionTurns limits the
	// earlier turns handed to the extractor as read-only context, and
	// memoryWindowSessionGap is the silence that ends a session window.
	memoryWindowCharBudget  = 3000
	memoryWindowSessionTurn = 30
	memoryWindowSessionGap  = 30 * time.Minute
)

// memoryEpochSeconds converts a stored memory timestamp (or the open-end
// sentinel) into the numeric companion column the engines range-filter on.
func memoryEpochSeconds(value string) (float64, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	if value == memoryOpenEndText {
		return memoryOpenEndEpochSeconds, true
	}
	parsed, err := time.ParseInLocation(memoryTimeLayout, value, time.Local)
	if err != nil {
		return 0, false
	}
	return float64(parsed.Unix()), true
}

// memoryRangeSeconds turns a date-only bound into the numeric bound an engine
// compares against: a start boundary opens at 00:00:00, an end boundary covers
// the whole named day.
func memoryRangeSeconds(value string, dayEnd bool) (float64, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	if parsed, ok := normalizeMemoryTime(value); ok {
		if seconds, ok := memoryEpochSeconds(parsed); ok {
			if dayEnd && len(value) <= len("2006-01-02") {
				return seconds + 86399, true
			}
			return seconds, true
		}
	}
	return 0, false
}

// entityKey is an entity's identity: case and spacing differences are the same
// entity, which is also the uniqueness rule hindsight enforces on
// LOWER(canonical_name) per bank.
func entityKey(name string) string {
	return normalizeFactText(name)
}

// entityKeysOf normalises and de-duplicates the entity names of one row.
func entityKeysOf(names []string) []string {
	out := make([]string, 0, len(names))
	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		key := entityKey(name)
		if key == "" {
			continue
		}
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, key)
	}
	return out
}

// memoryStableID builds the document id of a derived row. It has to be stable
// across runs so an upsert merges instead of duplicating.
func memoryStableID(prefix string, parts ...string) string {
	hash := sha1.Sum([]byte(strings.Join(parts, "\x00")))
	return prefix + "_" + hex.EncodeToString(hash[:12])
}

// memoryEntityDocID is the id of the entity row for one canonical key.
func memoryEntityDocID(memoryID, key string) string {
	return memoryStableID("entity", memoryID, key)
}

// memoryLinkDocID is the id of one directed link between two rows.
func memoryLinkDocID(memoryID, fromID, toID, linkType string) string {
	return memoryStableID("link", memoryID, fromID, toID, linkType)
}

// memoryEntityAggregate is one entity's mentions inside a batch.
type memoryEntityAggregate struct {
	Key        string
	Name       string
	MessageIDs []int64
	FirstSeen  string
	LastSeen   string
	// Aliases are the spellings this batch saw that resolved to the entity
	// without being its stored name.
	Aliases []string
}

// memoryEntitiesFromItems folds the extracted rows into one entry per entity.
// The stored name keeps the spelling of the first mention; the key is what the
// row is addressed by, and it is the resolver's answer — not the mention's own
// normalised form — so two spellings of one company land on one row.
//
// A nil resolver keeps the plain normalised key, which is the behaviour the
// memory had before resolution existed.
func memoryEntitiesFromItems(items []extractedMemory, resolver *memoryEntityResolver) []memoryEntityAggregate {
	byKey := make(map[string]*memoryEntityAggregate, len(items))
	order := make([]string, 0, len(items))
	for _, item := range items {
		for _, name := range item.Meta.Entities {
			key := resolver.key(name)
			if key == "" {
				continue
			}
			entry, exists := byKey[key]
			if !exists {
				entry = &memoryEntityAggregate{
					Key:       key,
					Name:      strings.TrimSpace(name),
					FirstSeen: item.ValidAt,
					LastSeen:  item.ValidAt,
				}
				byKey[key] = entry
				order = append(order, key)
			}
			entry.MessageIDs = append(entry.MessageIDs, item.MessageID)
			for _, alias := range resolver.aliasesFor(key) {
				entry.Aliases = appendUnique(entry.Aliases, alias)
			}
			if item.ValidAt != "" && (entry.FirstSeen == "" || item.ValidAt < entry.FirstSeen) {
				entry.FirstSeen = item.ValidAt
			}
			if item.ValidAt > entry.LastSeen {
				entry.LastSeen = item.ValidAt
			}
		}
	}
	out := make([]memoryEntityAggregate, 0, len(order))
	for _, key := range order {
		out = append(out, *byKey[key])
	}
	return out
}

// splitMemoryWindows cuts one conversation into the char-budget chunks the
// extractor runs over. The cut never lands inside a turn marker or a sentence
// when a boundary is available, mirroring hindsight's chunker (3000 characters,
// turn boundaries for conversation-shaped input).
func splitMemoryWindows(conversation string, budget int) []string {
	conversation = strings.TrimSpace(conversation)
	if conversation == "" {
		return nil
	}
	if budget <= 0 {
		budget = memoryWindowCharBudget
	}
	if len(conversation) <= budget {
		return []string{conversation}
	}
	var windows []string
	remaining := conversation
	for len(remaining) > budget {
		cut := memoryWindowCut(remaining, budget)
		head := strings.TrimSpace(remaining[:cut])
		if head != "" {
			windows = append(windows, head)
		}
		remaining = strings.TrimSpace(remaining[cut:])
	}
	if remaining != "" {
		windows = append(windows, remaining)
	}
	return windows
}

// memoryWindowCut picks the last turn or sentence boundary at or before the
// budget, falling back to the last space and finally to the budget itself.
func memoryWindowCut(text string, budget int) int {
	window := text[:budget]
	if idx := strings.LastIndex(window, "\nUser Input:"); idx > 0 {
		return idx + 1
	}
	if idx := strings.LastIndex(window, "\nAgent Response:"); idx > 0 {
		return idx + 1
	}
	if idx := strings.LastIndexAny(window, "。！？\n"); idx > 0 {
		return idx + len(string(window[idx]))
	}
	if idx := strings.LastIndex(window, ". "); idx > 0 {
		return idx + 2
	}
	if idx := strings.LastIndex(window, " "); idx > 0 {
		return idx + 1
	}
	return budget
}

// memoryCosine is the similarity the semantic links are drawn at.
func memoryCosine(a, b []float64) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		dot += a[i] * b[i]
		normA += a[i] * a[i]
		normB += b[i] * b[i]
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

// memoryRecentRow is the projection the graph writer needs from existing rows:
// identity, text, validity and the meta the replacement and link passes read.
type memoryRecentRow struct {
	ID        string
	MessageID int64
	Type      string
	Content   string
	ValidAt   string
	InvalidAt string
	// Meta is the row's stored state. An update replaces the whole column, so
	// the writer has to merge into it instead of overwriting it: the expiry
	// stamp is one key, not the row's identity.
	Meta memoryRowMeta
}

// memoryRecentRowWindow bounds the rows the ingest-time graph passes read. It
// only has to cover the statements a new turn can plausibly link to.
const memoryRecentRowWindow = 100

// loadRecentMemoryRows reads the newest rows of one memory, which is the only
// window the ingest-time graph passes look at. The bound keeps the cost fixed.
func (s *MemoryMessageService) loadRecentMemoryRows(ctx context.Context, mem *CreateMemoryResponse, types []string, limit int) []memoryRecentRow {
	if s == nil || s.memories == nil || s.memories.docEngine == nil || mem == nil || len(types) == 0 {
		return nil
	}
	if limit <= 0 {
		limit = memoryRecentRowWindow
	}
	searchResult, err := s.memories.docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames:   memoryRowIndexNames(mem, s.memories.docEngine),
		Limit:        limit,
		SelectFields: []string{"id", "message_id", "message_type", "content", "valid_at", "invalid_at", "meta"},
		Filter: map[string]interface{}{
			"memory_id":    []string{mem.ID},
			"message_type": types,
			"status":       1,
		},
		OrderBy: (&enginetypes.OrderByExpr{}).Desc("valid_at"),
	})
	if err != nil || searchResult == nil {
		if err != nil {
			common.Warn(fmt.Sprintf("memory: could not read graph window for memory %s: %v", mem.ID, err))
		}
		return nil
	}
	rows := make([]memoryRecentRow, 0, len(searchResult.Chunks))
	for _, chunk := range searchResult.Chunks {
		rows = append(rows, memoryRecentRow{
			ID:        memoryStringParam(chunk["id"]),
			MessageID: int64(memoryNumberParam(chunk["message_id"])),
			Type:      strings.TrimSpace(memoryStringParam(chunk["message_type"])),
			Content:   memoryStringParam(chunk["content"]),
			ValidAt:   memoryStringParam(chunk["valid_at"]),
			InvalidAt: memoryStringParam(chunk["invalid_at"]),
			Meta:      decodeMemoryRowMeta(memoryStringParam(chunk["meta"])),
		})
	}
	return rows
}

// memoryNumberParam reads a number out of an engine row.
func memoryNumberParam(value any) float64 {
	switch typed := value.(type) {
	case float64:
		return typed
	case float32:
		return float64(typed)
	case int:
		return float64(typed)
	case int32:
		return float64(typed)
	case int64:
		return float64(typed)
	case string:
		var parsed float64
		if _, err := fmt.Sscanf(strings.TrimSpace(typed), "%f", &parsed); err == nil {
			return parsed
		}
	}
	return 0
}

// supersedeMemoryFacts stamps the rows a new statement replaces. The windows
// come from the model (supersedes lists the earlier statements verbatim), so
// the pass only has to match them against what the memory already holds and
// close the old row's validity interval. Doing it here keeps the as-of query a
// single range test instead of a conflict resolution per read.
//
// It runs inside the consolidation pass, not at ingest: a restatement is a
// judgement about stored knowledge, and the pass that rewrites observations is
// the only place that can make it once. The caller hands it the rows it just
// merged plus the observations it rewrote.
func (s *MemoryMessageService) supersedeMemoryFacts(ctx context.Context, mem *CreateMemoryResponse, items []extractedMemory, recent []memoryRecentRow, now string) int {
	if s == nil || s.memories == nil || s.memories.docEngine == nil || mem == nil {
		return 0
	}
	indexNames := memoryRowIndexNames(mem, s.memories.docEngine)
	byText := make(map[string]memoryRecentRow, len(recent))
	for _, row := range recent {
		if row.InvalidAt != "" && row.InvalidAt != memoryOpenEndText {
			continue
		}
		// Keyed by the statement text alone: the model quotes the statement, not
		// the type it was stored under, and a correction may legitimately arrive
		// as a different shape than the row it replaces.
		byText[normalizeFactText(row.Content)] = row
	}
	replaced := 0
	for _, item := range items {
		if len(item.Meta.Supersedes) == 0 {
			continue
		}
		for _, statement := range item.Meta.Supersedes {
			target, ok := byText[normalizeFactText(statement)]
			if !ok {
				continue
			}
			if target.ID == "" || target.MessageID == item.MessageID {
				continue
			}
			invalidAt := item.ValidAt
			if invalidAt == "" {
				invalidAt = now
			}
			replacedMeta := target.Meta
			replacedMeta.SupersededBy = fmt.Sprintf("%d", item.MessageID)
			updates := map[string]interface{}{
				"invalid_at": invalidAt,
				"meta":       encodeMemoryRowMeta(replacedMeta),
			}
			if invalidAtSeconds, ok := memoryEpochSeconds(invalidAt); ok {
				updates["invalid_at_flt"] = invalidAtSeconds
			}
			if err := s.memories.docEngine.UpdateChunks(ctx,
				map[string]interface{}{"id": target.ID}, updates, indexNames[0], mem.ID); err != nil {
				common.Warn(fmt.Sprintf("memory: could not invalidate '%s' in memory %s: %v", target.ID, mem.ID, err))
				continue
			}
			delete(byText, normalizeFactText(statement))
			replaced++
		}
	}
	if replaced > 0 {
		common.Info(fmt.Sprintf("memory: %d row(s) replaced by newer statements (memory %s)", replaced, mem.ID))
	}
	return replaced
}

// upsertMemoryEntities merges this batch's mentions into the entity rows. An
// entity row carries the reverse index (its source message ids), which is what
// makes "which memories mention X" answerable without scanning facts.
func (s *MemoryMessageService) upsertMemoryEntities(ctx context.Context, mem *CreateMemoryResponse, msg MemoryMessage, aggregates []memoryEntityAggregate, now string) {
	if s == nil || s.memories == nil || s.memories.docEngine == nil || mem == nil || len(aggregates) == 0 {
		return
	}
	indexNames := memoryRowIndexNames(mem, s.memories.docEngine)
	if len(indexNames) == 0 {
		return
	}
	indexName := indexNames[0]
	ids := make([]string, 0, len(aggregates))
	byID := make(map[string]memoryEntityAggregate, len(aggregates))
	for _, aggregate := range aggregates {
		id := memoryEntityDocID(mem.ID, aggregate.Key)
		ids = append(ids, id)
		byID[id] = aggregate
	}

	existing := make(map[string]map[string]any, len(ids))
	if result, err := s.memories.docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames:   indexNames,
		Limit:        len(ids),
		SelectFields: []string{"id", "content", "meta"},
		Filter:       map[string]interface{}{"memory_id": []string{mem.ID}, "id": ids},
	}); err == nil && result != nil {
		for _, chunk := range result.Chunks {
			if id := memoryStringParam(chunk["id"]); id != "" {
				existing[id] = chunk
			}
		}
	}

	docs := make([]map[string]any, 0, len(aggregates))
	for id, aggregate := range byID {
		sourceIDs := make([]int64, 0, len(aggregate.MessageIDs))
		seen := make(map[int64]struct{}, len(aggregate.MessageIDs))
		for _, messageID := range aggregate.MessageIDs {
			if _, duplicate := seen[messageID]; duplicate {
				continue
			}
			seen[messageID] = struct{}{}
			sourceIDs = append(sourceIDs, messageID)
		}
		meta := memoryRowMeta{SourceMessageIDs: sourceIDs}
		firstSeen, lastSeen := aggregate.FirstSeen, aggregate.LastSeen
		content := aggregate.Name
		for _, alias := range aggregate.Aliases {
			meta.Aliases = appendUnique(meta.Aliases, alias)
		}
		if row, ok := existing[id]; ok {
			previous := decodeMemoryRowMeta(memoryStringParam(row["meta"]))
			sourceIDs = append(previous.SourceMessageIDs, sourceIDs...)
			if len(sourceIDs) > memoryEntityMentionLimit {
				sourceIDs = sourceIDs[len(sourceIDs)-memoryEntityMentionLimit:]
			}
			meta.SourceMessageIDs = sourceIDs
			// The row's aliases accumulate: a spelling seen once must keep
			// resolving next month, when the mention no longer accompanies it.
			for _, alias := range previous.Aliases {
				meta.Aliases = appendUnique(meta.Aliases, alias)
			}
			if stored := memoryStringParam(row["content"]); stored != "" {
				content = stored
			}
		}
		if firstSeen == "" {
			firstSeen = now
		}
		if lastSeen == "" {
			lastSeen = now
		}
		meta.FirstSeen = firstSeen
		meta.LastSeen = lastSeen
		doc := map[string]any{
			"id": id,
			// doc_id is what the ES insert path requires to write a document;
			// the extraction path stamps it in embedAndSaveMessages.
			"doc_id":       mem.ID,
			"message_id":   memoryStableMessageID(id),
			"message_type": memoryEntityMessageType,
			"memory_id":    mem.ID,
			"user_id":      msg.UserID,
			"agent_id":     msg.AgentID,
			"session_id":   msg.SessionID,
			"content":      content,
			"valid_at":     firstSeen,
			"invalid_at":   nil,
			"forget_at":    nil,
			"status":       true,
			"meta":         encodeMemoryRowMeta(meta),
		}
		if seconds, ok := memoryEpochSeconds(firstSeen); ok {
			doc["valid_at_flt"] = seconds
		}
		doc["invalid_at_flt"] = float64(memoryOpenEndEpochSeconds)
		docs = append(docs, doc)
	}
	if len(docs) == 0 {
		return
	}
	if _, err := s.memories.docEngine.InsertChunks(ctx, docs, indexName, mem.ID, ""); err != nil {
		common.Warn(fmt.Sprintf("memory: could not write %d entity row(s) for memory %s: %v", len(docs), mem.ID, err))
	}
}

// memoryStableMessageID derives the numeric message id of a derived row from
// its document id, so re-running the pass overwrites the same row instead of
// appending a twin.
func memoryStableMessageID(docID string) int64 {
	var value int64
	for i := 0; i < len(docID) && i < 15; i++ {
		value = value*31 + int64(docID[i])
	}
	if value < 0 {
		value = -value
	}
	return value
}

// writeMemoryLinks writes the temporal, semantic and causal edges of one batch.
// The links are rows (not columns) because they are read on demand by graph
// expansion, never filtered together with the facts.
func (s *MemoryMessageService) writeMemoryLinks(ctx context.Context, mem *CreateMemoryResponse, msg MemoryMessage, items []extractedMemory, vectors [][]float64, recent []memoryRecentRow, now string) {
	if s == nil || s.memories == nil || s.memories.docEngine == nil || mem == nil || len(items) < 2 {
		return
	}
	indexName := MemoryIndexName(mem.TenantID)
	type link struct {
		Type   string
		From   int64
		To     int64
		Weight float64
	}
	links := make([]link, 0, len(items))
	perRow := make(map[int64]int, len(items))

	byText := make(map[string]int64, len(items))
	for _, item := range items {
		byText[normalizeFactText(item.Content)] = item.MessageID
	}
	for _, item := range items {
		for _, cause := range item.Meta.CausedBy {
			source, ok := byText[normalizeFactText(cause)]
			if !ok || source == item.MessageID {
				continue
			}
			links = append(links, link{Type: memoryLinkCausal, From: source, To: item.MessageID, Weight: 1})
		}
	}

	// Temporal neighbours: occurrence windows that are close together inside the
	// batch, and against the newest stored rows so a continuing thread links to
	// what came before it.
	temporalCandidates := make([]memoryRecentRow, 0, len(items)+len(recent))
	for _, row := range recent {
		temporalCandidates = append(temporalCandidates, row)
	}
	for i := range items {
		from := items[i]
		fromSeconds, ok := memoryEpochSeconds(from.ValidAt)
		if !ok {
			continue
		}
		for j := i + 1; j < len(items); j++ {
			to := items[j]
			toSeconds, ok := memoryEpochSeconds(to.ValidAt)
			if !ok {
				continue
			}
			if gap := math.Abs(fromSeconds - toSeconds); gap <= memoryTemporalLinkWindow.Seconds() &&
				perRow[from.MessageID] < memoryTemporalLinksPerRow {
				links = append(links, link{
					Type:   memoryLinkTemporal,
					From:   from.MessageID,
					To:     to.MessageID,
					Weight: math.Max(0.3, 1-gap/memoryTemporalLinkWindow.Seconds()),
				})
				perRow[from.MessageID]++
			}
		}
	}
	batchIDs := make(map[int64]struct{}, len(items))
	for _, item := range items {
		batchIDs[item.MessageID] = struct{}{}
	}
	for _, row := range recent {
		if _, inBatch := batchIDs[row.MessageID]; inBatch {
			continue
		}
		rowSeconds, ok := memoryEpochSeconds(row.ValidAt)
		if !ok {
			continue
		}
		for i := range items {
			fromSeconds, ok := memoryEpochSeconds(items[i].ValidAt)
			if !ok {
				continue
			}
			if gap := math.Abs(fromSeconds - rowSeconds); gap <= memoryTemporalLinkWindow.Seconds() &&
				perRow[items[i].MessageID] < memoryTemporalLinksPerRow {
				links = append(links, link{
					Type:   memoryLinkTemporal,
					From:   items[i].MessageID,
					To:     row.MessageID,
					Weight: math.Max(0.3, 1-gap/memoryTemporalLinkWindow.Seconds()),
				})
				perRow[items[i].MessageID]++
			}
		}
	}

	// Semantic neighbours inside the batch, from the embeddings the insert path
	// already computed.
	if len(vectors) == len(items) {
		for i := range items {
			for j := i + 1; j < len(items); j++ {
				if score := memoryCosine(vectors[i], vectors[j]); score >= memorySemanticLinkMinScore {
					links = append(links, link{Type: memoryLinkSemantic, From: items[i].MessageID, To: items[j].MessageID, Weight: score})
				}
			}
		}
	}
	if len(links) == 0 {
		return
	}

	docs := make([]map[string]any, 0, len(links))
	seen := make(map[string]struct{}, len(links))
	for _, edge := range links {
		id := memoryLinkDocID(mem.ID, fmt.Sprintf("%d", edge.From), fmt.Sprintf("%d", edge.To), edge.Type)
		if _, duplicate := seen[id]; duplicate {
			continue
		}
		seen[id] = struct{}{}
		meta := memoryRowMeta{
			When:       now,
			LinkFrom:   edge.From,
			LinkTo:     edge.To,
			LinkType:   edge.Type,
			LinkWeight: edge.Weight,
		}
		doc := map[string]any{
			"id":           id,
			"doc_id":       mem.ID,
			"message_id":   memoryStableMessageID(id),
			"message_type": memoryLinkMessageType,
			"memory_id":    mem.ID,
			"user_id":      msg.UserID,
			"agent_id":     msg.AgentID,
			"session_id":   msg.SessionID,
			"content":      fmt.Sprintf("%d -[%s]-> %d", edge.From, edge.Type, edge.To),
			"valid_at":     now,
			"invalid_at":   nil,
			"forget_at":    nil,
			"status":       true,
			"meta":         encodeMemoryRowMeta(meta),
		}
		if seconds, ok := memoryEpochSeconds(now); ok {
			doc["valid_at_flt"] = seconds
		}
		doc["invalid_at_flt"] = float64(memoryOpenEndEpochSeconds)
		_ = edge.Weight
		docs = append(docs, doc)
	}
	if _, err := s.memories.docEngine.InsertChunks(ctx, docs, indexName, mem.ID, ""); err != nil {
		common.Warn(fmt.Sprintf("memory: could not write %d link row(s) for memory %s: %v", len(docs), mem.ID, err))
	}
}

// memorySessionContext returns the earlier turns of the same session that fall
// inside the window the current turn closes: at most memoryWindowSessionTurn
// turns, no gap larger than memoryWindowSessionGap, oldest first. It is
// context only — the extractor is told to read it, never to extract from it, so
// the same turn is not remembered twice.
func (s *MemoryMessageService) memorySessionContext(ctx context.Context, mem *CreateMemoryResponse, msg MemoryMessage) string {
	if s == nil || s.memories == nil || s.memories.docEngine == nil || mem == nil || msg.SessionID == "" {
		return ""
	}
	current := fmt.Sprintf("User Input: %s\nAgent Response: %s", msg.UserInput, msg.AgentResponse)
	result, err := s.memories.docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames:   memoryRowIndexNames(mem, s.memories.docEngine),
		Limit:        memoryWindowSessionTurn + 1,
		SelectFields: []string{"content", "valid_at"},
		Filter: map[string]interface{}{
			"memory_id":    []string{mem.ID},
			"session_id":   []string{msg.SessionID},
			"message_type": []string{"raw"},
			"status":       1,
		},
		OrderBy: (&enginetypes.OrderByExpr{}).Desc("message_id"),
	})
	if err != nil || result == nil {
		return ""
	}
	anchor := memoryNow()
	if parsed, ok := normalizeMemoryTime(msg.CreatedAt); ok {
		if value, err := time.ParseInLocation(memoryTimeLayout, parsed, time.Local); err == nil {
			anchor = value
		}
	}
	turns := make([]string, 0, len(result.Chunks))
	for _, chunk := range result.Chunks {
		content := memoryStringParam(chunk["content"])
		if content == "" || content == current {
			continue
		}
		stamp := memoryStringParam(chunk["valid_at"])
		if parsed, ok := normalizeMemoryTime(stamp); ok {
			if value, err := time.ParseInLocation(memoryTimeLayout, parsed, time.Local); err == nil {
				if anchor.Sub(value) > memoryWindowSessionGap {
					break
				}
				content = "[" + parsed + "] " + content
			}
		}
		turns = append(turns, content)
	}
	if len(turns) == 0 {
		return ""
	}
	for i, j := 0, len(turns)-1; i < j; i, j = i+1, j-1 {
		turns[i], turns[j] = turns[j], turns[i]
	}
	return strings.Join(turns, "\n\n")
}

// memoryRelatedMessageIDs answers "what else mentions these entities" from the
// entity rows' reverse index. The result is bounded and de-duplicated so a
// popular entity cannot flood a recall.
func (s *MemoryMessageService) memoryRelatedMessageIDs(ctx context.Context, mem *CreateMemoryResponse, keys []string, limit int) []int64 {
	if s == nil || s.memories == nil || s.memories.docEngine == nil || mem == nil || len(keys) == 0 {
		return nil
	}
	if limit <= 0 {
		limit = 20
	}
	ids := make([]string, 0, len(keys))
	for _, key := range keys {
		ids = append(ids, memoryEntityDocID(mem.ID, key))
	}
	result, err := s.memories.docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames:   memoryRowIndexNames(mem, s.memories.docEngine),
		Limit:        len(ids),
		SelectFields: []string{"id", "meta"},
		Filter:       map[string]interface{}{"memory_id": []string{mem.ID}, "id": ids},
	})
	if err != nil || result == nil {
		return nil
	}
	out := make([]int64, 0, limit)
	seen := make(map[int64]struct{}, limit)
	for _, chunk := range result.Chunks {
		meta := decodeMemoryRowMeta(memoryStringParam(chunk["meta"]))
		for _, messageID := range meta.SourceMessageIDs {
			if _, duplicate := seen[messageID]; duplicate {
				continue
			}
			seen[messageID] = struct{}{}
			out = append(out, messageID)
			if len(out) >= limit {
				return out
			}
		}
	}
	return out
}
