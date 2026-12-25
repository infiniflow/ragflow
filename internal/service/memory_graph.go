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
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"ragflow/internal/common"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/memoryagent"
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

	// Bound how many earlier raw rows can contribute to a session window, and
	// how much silence can separate them from the current write.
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
	if err != nil || !isValidMemoryTime(parsed) {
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
// extractor runs over, preferring turn and sentence boundaries within the
// UTF-8 rune budget.
func splitMemoryWindows(conversation string, budget int) []string {
	conversation = strings.TrimSpace(conversation)
	if conversation == "" || budget <= 0 {
		return nil
	}
	var windows []string
	for remaining := conversation; remaining != ""; {
		cut := memoryWindowCut(remaining, budget)
		windows = append(windows, strings.TrimSpace(remaining[:cut]))
		remaining = strings.TrimSpace(remaining[cut:])
	}
	return windows
}

// memoryRunePrefixEnd returns the byte offset after the first budget runes.
func memoryRunePrefixEnd(text string, budget int) int {
	for offset := range text {
		if budget == 0 {
			return offset
		}
		budget--
	}
	return len(text)
}

// memoryWindowCut picks the last turn or sentence boundary at or before the
// rune budget and returns its byte offset.
func memoryWindowCut(text string, budget int) int {
	end := memoryRunePrefixEnd(text, budget)
	if end == len(text) {
		return end
	}
	window := text[:end]
	if idx := strings.LastIndex(window, "\nUser Input:"); idx > 0 {
		return idx + 1
	}
	if idx := strings.LastIndex(window, "\nAgent Response:"); idx > 0 {
		return idx + 1
	}
	if idx := strings.LastIndexAny(window, "。！？\n"); idx > 0 {
		_, width := utf8.DecodeRuneInString(window[idx:])
		return idx + width
	}
	if idx := strings.LastIndex(window, ". "); idx > 0 {
		return idx + 2
	}
	if idx := strings.LastIndex(window, " "); idx > 0 {
		return idx + 1
	}
	return end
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
			"must_not":     map[string]interface{}{"exists": "forget_at"},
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
			MessageID: memoryInt64Param(chunk["message_id"]),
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
	case common.PyFloat64:
		return float64(typed)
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

// memoryEntityActivityAt is the timestamp used when ranking entity candidates.
// Older rows use their stored validity date until a mention date is available.
func memoryEntityActivityAt(row map[string]interface{}) time.Time {
	for _, field := range []string{"mentioned_at", "valid_at"} {
		if at, err := parseMemoryTimeValue(memoryStringParam(row[field])); err == nil && isValidMemoryTime(at) {
			return at
		}
	}
	return time.Time{}
}

func memoryEntityTime(value, fallback string) string {
	at, err := parseMemoryTimeValue(value)
	if err != nil || !isValidMemoryTime(at) {
		return fallback
	}
	return at.In(time.Local).Format(memoryTimeLayout)
}

// upsertMemoryEntities merges this batch's mentions into the entity rows. An
// entity row carries the reverse index (its source message ids), which is what
// makes "which memories mention X" answerable without scanning facts.
func (s *MemoryMessageService) upsertMemoryEntities(ctx context.Context, mem *CreateMemoryResponse, msg MemoryMessage, aggregates []memoryEntityAggregate, reference time.Time) {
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
	result, err := s.memories.docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames:   indexNames,
		Limit:        len(ids),
		SelectFields: []string{"id", "content", "meta", "valid_at", "mentioned_at", "forget_at", "status"},
		Filter:       map[string]interface{}{"memory_id": []string{mem.ID}, "id": ids},
	})
	if err != nil {
		common.Warn(fmt.Sprintf("memory: could not read entity rows for %s, skipping upsert: %v", mem.ID, err))
		return
	}
	if result != nil {
		for _, chunk := range result.Chunks {
			if id := memoryStringParam(chunk["id"]); id != "" {
				existing[id] = chunk
			}
		}
	}

	mentionLimit := s.memories.effectiveGraphConfig().EntityMentionLimit
	now := reference.In(time.Local).Format(memoryTimeLayout)
	docs := make([]map[string]any, 0, len(aggregates))
	for id, aggregate := range byID {
		firstSeen := memoryEntityTime(aggregate.FirstSeen, now)
		lastSeen := memoryEntityTime(aggregate.LastSeen, firstSeen)
		mentionedAt := reference
		content := aggregate.Name
		meta := memoryRowMeta{}
		for _, alias := range aggregate.Aliases {
			meta.Aliases = appendUnique(meta.Aliases, alias)
		}
		var previousIDs []int64
		if row, ok := existing[id]; ok {
			if memoryEntityRowHidden(row) {
				continue
			}
			previous := decodeMemoryRowMeta(memoryStringParam(row["meta"]))
			previousIDs = previous.SourceMessageIDs
			previousValidAt := memoryEntityTime(memoryStringParam(row["valid_at"]), firstSeen)
			firstSeen = min(firstSeen, previousValidAt, memoryEntityTime(previous.FirstSeen, firstSeen))
			lastSeen = max(lastSeen, memoryEntityTime(previous.LastSeen, previousValidAt))
			if previousActivity := memoryEntityActivityAt(row); previousActivity.After(mentionedAt) {
				mentionedAt = previousActivity
			}
			// The row's aliases accumulate: a spelling seen once must keep
			// resolving next month, when the mention no longer accompanies it.
			for _, alias := range previous.Aliases {
				meta.Aliases = appendUnique(meta.Aliases, alias)
			}
			if stored := memoryStringParam(row["content"]); stored != "" {
				content = stored
			}
		}
		sourceIDs := mergeMessageIDs(previousIDs, aggregate.MessageIDs)
		if len(sourceIDs) > mentionLimit {
			sourceIDs = sourceIDs[len(sourceIDs)-mentionLimit:]
		}
		meta.SourceMessageIDs = sourceIDs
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
			"mentioned_at": mentionedAt.UTC().Format(time.RFC3339),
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

// memoryEntityRowHidden reports whether an existing entity row was forgotten or
// explicitly disabled so upsertMemoryEntities preserves that state instead of
// resurrecting the row.
func memoryEntityRowHidden(row map[string]any) bool {
	if strings.TrimSpace(memoryStringParam(row["forget_at"])) != "" {
		return true
	}
	rawStatus, exists := row["status"]
	if !exists || rawStatus == nil {
		return false
	}
	switch status := rawStatus.(type) {
	case bool:
		return !status
	case int:
		return status == 0
	case int32:
		return status == 0
	case int64:
		return status == 0
	case float32:
		return status == 0
	case float64:
		return status == 0
	case string:
		trimmed := strings.ToLower(strings.TrimSpace(status))
		return trimmed == "0" || trimmed == "false"
	default:
		return false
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
// Explicit link queries read the edges as memory rows.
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

type memorySessionRow struct {
	at   time.Time
	text string
	size int
}

func newestMemorySessionRows(rows []memorySessionRow) []memorySessionRow {
	slices.SortStableFunc(rows, func(a, b memorySessionRow) int { return b.at.Compare(a.at) })
	return rows[:min(len(rows), memoryWindowSessionTurn)]
}

func memorySessionRowTime(row map[string]any) (time.Time, bool) {
	stored, hasStored := memoryParseStoredTime(row["valid_at"])
	epoch := memoryFloatParam(memoryStringParam(row["valid_at_flt"]), 0)
	if epoch == 0 || math.IsNaN(epoch) || math.IsInf(epoch, 0) {
		return stored, hasStored
	}
	stamp := time.Unix(int64(epoch), 0).In(time.Local)
	if !isValidMemoryTime(stamp) {
		return stored, hasStored
	}
	if !hasStored || stamp.Format(memoryTimeLayout) == stored.In(time.Local).Format(memoryTimeLayout) {
		return stamp, true
	}
	return memorySessionPreciseTime(stored.In(time.Local), stamp), true
}

// Some stores encode the epoch as float32. Resolve the wall-clock second
// against the rounded instant, considering both sides of a clock rollback.
func memorySessionPreciseTime(wall, hint time.Time) time.Time {
	start, end := wall.ZoneBounds()
	_, wallOffset := wall.Zone()
	candidates := []time.Time{wall}
	for _, boundary := range []time.Time{start, end} {
		if boundary.IsZero() {
			continue
		}
		if boundary.Equal(start) {
			boundary = boundary.Add(-time.Nanosecond)
		}
		_, offset := boundary.Zone()
		candidates = append(candidates, wall.Add(time.Duration(wallOffset-offset)*time.Second))
	}

	nearest, distance := hint, math.Inf(1)
	wallTime := wall.Format(memoryTimeLayout)
	for _, candidate := range candidates {
		if candidate.Format(memoryTimeLayout) != wallTime || float32(candidate.Unix()) != float32(hint.Unix()) {
			continue
		}
		if gap := math.Abs(float64(candidate.Unix() - hint.Unix())); gap < distance {
			nearest, distance = candidate, gap
		}
	}
	return nearest
}

// memorySessionContext returns recent raw rows within the configured rune
// budget, oldest first. The extraction prompt treats them as read-only context.
func (s *MemoryMessageService) memorySessionContext(ctx context.Context, mem *CreateMemoryResponse, msg MemoryMessage, sourceID int64) string {
	if s == nil || s.memories == nil || s.memories.docEngine == nil || mem == nil || msg.SessionID == "" {
		return ""
	}
	remaining := s.memories.effectiveIngestConfig().EarlierContextChars
	if remaining == 0 {
		return ""
	}
	exclusions := []any{map[string]any{"exists": "forget_at"}}
	if sourceID > 0 {
		exclusions = append(exclusions, map[string]any{"message_id": []any{sourceID}})
	}
	anchor := memoryReferenceTime(msg).Truncate(time.Second)
	cutoff := anchor.Add(-memoryWindowSessionGap)
	_, anchorOffset := anchor.Zone()
	_, cutoffOffset := cutoff.Zone()
	clockRolledBack := anchorOffset < cutoffOffset
	// The backend orders valid_at by local wall time. Use a wall-time lower
	// bound when deciding whether following pages are older than the window.
	wallFloor := cutoff.UTC().Add(time.Duration(min(anchorOffset, cutoffOffset)) * time.Second).Format(memoryTimeLayout)
	filter := map[string]any{
		"memory_id":    []string{mem.ID},
		"session_id":   []string{msg.SessionID},
		"message_type": []string{"raw"},
		"status":       1,
		"must_not":     exclusions,
	}
	if memoryValidityPushdownSupported(s.memories.docEngine) {
		validity := memoryValidityFilter{from: cutoff, hasFrom: true, to: anchor, hasTo: true}
		for key, value := range validity.numericConditions(true) {
			filter[key] = value
		}
	}
	search := enginetypes.SearchRequest{
		IndexNames:   memoryRowIndexNames(mem, s.memories.docEngine),
		Limit:        memoryWindowSessionTurn,
		SelectFields: []string{"message_id", "content", "valid_at", "valid_at_flt", "raw_input_json"},
		Filter:       filter,
		OrderBy:      (&enginetypes.OrderByExpr{}).Desc("valid_at").Desc("message_id"),
	}
	const separator = "\n\n"
	rows := make([]memorySessionRow, 0, memoryWindowSessionTurn)
	collectedChars := 0
	// Page past rows the engine could not filter by time, including legacy
	// rows with a stored timestamp but no numeric companion.
pages:
	for offset := 0; ; offset += search.Limit {
		page := search
		page.Offset = offset
		result, err := s.memories.docEngine.Search(ctx, &page)
		if err != nil || result == nil {
			break
		}
		pastCutoff := false
		for _, chunk := range result.Chunks {
			stamp, ok := memorySessionRowTime(chunk)
			if !ok || stamp.After(anchor) {
				continue
			}
			if stamp.Before(cutoff) {
				wallTime := memoryStringParam(chunk["valid_at"])
				pastCutoff = pastCutoff || (len(wallTime) == len(memoryTimeLayout) && wallTime < wallFloor)
				continue
			}
			rawContent := memoryStringParam(chunk["content"])
			content := ""
			if rawInput := strings.TrimSpace(memoryStringParam(chunk["raw_input_json"])); rawInput != "" {
				var prior MemoryMessage
				if json.Unmarshal([]byte(rawInput), &prior) == nil && len(prior.turns()) > 0 {
					if prior.Origin == memoryagent.OriginHook {
						content = renderAgentFactsHistory(prior.turns())
					} else {
						content = renderFactsTranscript(prior.turns())
					}
				}
			}
			if content == "" && rawContent != "" {
				content = memoryagent.FilterRenderedTranscriptForFacts(rawContent)
			}
			if content == "" {
				continue
			}
			content = "[" + stamp.In(time.Local).Format(memoryTimeLayout) + "] " + content
			size := utf8.RuneCountInString(content)
			rows = append(rows, memorySessionRow{at: stamp, text: content, size: size})
			if !clockRolledBack {
				if len(rows) > 1 {
					collectedChars += len(separator)
				}
				collectedChars += size
				if len(rows) == memoryWindowSessionTurn || remaining-collectedChars <= len(separator) {
					break pages
				}
			}
		}
		// The repeated local hour can interleave older instants with newer
		// ones. Keep the newest candidates across all pages in the interval.
		if clockRolledBack && len(rows) > memoryWindowSessionTurn {
			rows = newestMemorySessionRows(rows)
		}
		if pastCutoff || len(result.Chunks) < search.Limit {
			break
		}
	}
	turns := make([]string, 0, len(rows))
	for _, row := range newestMemorySessionRows(rows) {
		if len(turns) > 0 {
			remaining -= len(separator)
		}
		if remaining <= 0 {
			break
		}
		if row.size > remaining {
			turns = append(turns, memoryContextTail(row.text, remaining))
			break
		}
		turns = append(turns, row.text)
		remaining -= row.size
	}
	slices.Reverse(turns)
	return strings.Join(turns, separator)
}

func memoryContextTail(text string, runes int) string {
	end := len(text)
	for range runes {
		_, size := utf8.DecodeLastRuneInString(text[:end])
		end -= size
	}
	tail := text[end:]
	if end > 0 && text[end-1] == '\n' && strings.HasPrefix(tail, "User Input:") {
		return tail
	}
	for _, boundary := range []string{"\nUser Input:", "\n"} {
		if _, rest, found := strings.Cut(tail, boundary); found {
			if aligned := strings.TrimSpace(boundary[1:] + rest); aligned != "" {
				return aligned
			}
		}
	}
	return tail
}
