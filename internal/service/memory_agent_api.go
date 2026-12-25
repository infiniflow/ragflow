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
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/memoryagent"
	"ragflow/internal/permission"
	"ragflow/internal/tokenizer"
)

// ResolveAccessibleAgentMemory loads a memory with read access.
func (s *MemoryService) ResolveAccessibleAgentMemory(ctx context.Context, memoryID string) (*entity.Memory, *memoryagent.Error) {
	memory, err := s.memoryWithAccess(ctx, strings.TrimSpace(memoryID), permission.OperationRead)
	if err != nil {
		return nil, mapMemoryReadAccessError(err)
	}
	if memory == nil {
		return nil, memoryagent.NotFound()
	}
	return memory, nil
}

// SearchAgentMemory serves POST /api/v1/memories/:memory_id/retrieve?view=agent
// and the MCP search tools. The target comes from the authenticated route, never a
// tool argument.
func (s *MemoryService) SearchAgentMemory(ctx context.Context, memoryID string, req *memoryagent.SearchRequest) (*memoryagent.SearchResponse, *memoryagent.Error) {
	if req != nil && strings.TrimSpace(req.Scope) == "" {
		memory, err := s.ResolveAccessibleAgentMemory(ctx, memoryID)
		if err != nil {
			return nil, err
		}
		if memoryHasFactsEnabled(memory) {
			req.Scope = memoryagent.ScopeFacts
		} else {
			req.Scope = memoryagent.ScopeRaw
		}
	} else if req != nil && req.Scope == memoryagent.ScopeFacts {
		memory, err := s.ResolveAccessibleAgentMemory(ctx, memoryID)
		if err != nil {
			return nil, err
		}
		if !memoryHasFactsEnabled(memory) {
			return nil, memoryagent.PipelineDisabled()
		}
	}
	if err := memoryagent.ValidateSearchRequest(req); err != nil {
		return nil, err
	}
	memoryID = strings.TrimSpace(memoryID)
	if memoryID == "" {
		return nil, memoryagent.NotFound()
	}
	memory, accessErr := s.ResolveAccessibleAgentMemory(ctx, memoryID)
	if accessErr != nil {
		return nil, accessErr
	}
	if req.Scope == memoryagent.ScopeRaw {
		return s.searchAgentRawMemory(ctx, memory, req)
	}
	if !memoryHasFactsEnabled(memory) {
		return nil, memoryagent.PipelineDisabled()
	}
	return s.searchAgentFactsMemory(ctx, memory, req)
}

func memoryHasFactsEnabled(memory *entity.Memory) bool {
	return memory != nil && memory.MemoryType&int64(dao.MemoryTypeFacts) != 0
}

func (s *MemoryService) searchAgentRawMemory(ctx context.Context, memory *entity.Memory, req *memoryagent.SearchRequest) (*memoryagent.SearchResponse, *memoryagent.Error) {
	if s.docEngine == nil {
		return nil, memoryagent.NewError(memoryagent.ErrUnavailable, "message store is not initialized", true)
	}
	query := strings.TrimSpace(req.Query)
	condition := map[string]interface{}{
		"memory_id":    []string{memory.ID},
		"message_type": []string{"raw"},
		"status":       1,
		"must_not": []interface{}{
			map[string]interface{}{"exists": "forget_at"},
		},
	}
	if req.AgentID != "" {
		condition["agent_id"] = []string{req.AgentID}
	}
	if req.SessionID != "" {
		condition["session_id"] = []string{req.SessionID}
	}
	if req.UserID != "" {
		condition["user_id"] = []string{req.UserID}
	}
	if req.Host != "" {
		condition["host"] = []string{req.Host}
	}
	search := &enginetypes.SearchRequest{
		IndexNames:   memorySearchIndexNames([]*entity.Memory{memory}, s.docEngine),
		Offset:       0,
		Limit:        req.Limit,
		SelectFields: memoryAgentRawSelectFields(s.docEngine),
		Filter:       condition,
		MatchExprs:   []interface{}{},
	}
	if query == "" {
		search.OrderBy = (&enginetypes.OrderByExpr{}).Desc("valid_at").Desc("message_id")
	} else {
		tokens := tokenizeMemoryRawQuery(query)
		if len(tokens) == 0 {
			return &memoryagent.SearchResponse{Results: []memoryagent.SearchItem{}}, nil
		}
		fetch := min(max(req.Limit*2, req.Limit+10), memoryagent.MaxLimit)
		search.Limit = fetch
		search.TrackScores = true
		search.MatchExprs = []interface{}{buildMemoryRawMatchTextExpr(tokens, query, fetch)}
	}
	result, err := s.docEngine.Search(ctx, search)
	if err != nil {
		return nil, memoryagent.NewError(memoryagent.ErrUnavailable, "Failed to search raw memory records.", true)
	}
	if result == nil || len(result.Chunks) == 0 {
		return &memoryagent.SearchResponse{Results: []memoryagent.SearchItem{}}, nil
	}
	type candidate struct {
		row      map[string]interface{}
		idNum    int64
		hasIDNum bool
		idStr    string
		validAt  time.Time
		hasValid bool
		score    float64
		hasScore bool
	}
	candidates := make([]candidate, 0, len(result.Chunks))
	for _, chunk := range result.Chunks {
		if chunk == nil || !memoryAgentRowVisible(chunk) {
			continue
		}
		if strings.ToLower(strings.TrimSpace(memoryStringParam(chunk["message_type"]))) != "raw" {
			continue
		}
		if mid := strings.TrimSpace(memoryStringParam(chunk["memory_id"])); mid != "" && mid != memory.ID {
			continue
		}
		idNum, hasIDNum := memoryAgentRowNumericID(chunk)
		if readable, err := s.rawSourceReadable(ctx, memory.ID, idNum); err != nil || !readable {
			if err != nil {
				return nil, memoryagent.NewError(memoryagent.ErrUnavailable, "Failed to check raw source visibility.", true)
			}
			continue
		}
		idStr := memoryAgentRowIDString(chunk, idNum)
		if idStr == "" {
			continue
		}
		validTime, hasValid := parseMemoryAgentTime(chunk["valid_at"])
		if !hasValid {
			validTime, hasValid = parseMemoryAgentTime(chunk["mentioned_at"])
		}
		score, hasScore := memoryAgentRowScore(chunk)
		candidates = append(candidates, candidate{row: chunk, idNum: idNum, hasIDNum: hasIDNum, idStr: idStr, validAt: validTime, hasValid: hasValid, score: score, hasScore: hasScore})
	}
	if query == "" {
		sort.SliceStable(candidates, func(i, j int) bool {
			return compareMemoryAgentTimeDesc(candidates[i].validAt, candidates[i].hasValid, candidates[i].idNum, candidates[i].hasIDNum, candidates[i].idStr,
				candidates[j].validAt, candidates[j].hasValid, candidates[j].idNum, candidates[j].hasIDNum, candidates[j].idStr)
		})
	} else {
		sort.SliceStable(candidates, func(i, j int) bool {
			if candidates[i].hasScore && candidates[j].hasScore && candidates[i].score != candidates[j].score {
				return candidates[i].score > candidates[j].score
			}
			return compareMemoryAgentTimeDesc(candidates[i].validAt, candidates[i].hasValid, candidates[i].idNum, candidates[i].hasIDNum, candidates[i].idStr,
				candidates[j].validAt, candidates[j].hasValid, candidates[j].idNum, candidates[j].hasIDNum, candidates[j].idStr)
		})
	}
	seen := make(map[string]struct{}, len(candidates))
	items := make([]memoryagent.SearchItem, 0, min(len(candidates), req.Limit))
	for _, cand := range candidates {
		if _, dup := seen[cand.idStr]; dup {
			continue
		}
		seen[cand.idStr] = struct{}{}
		content := memoryStringParam(cand.row["content"])
		preview, truncated := buildMemoryAgentPreview(content, query, req.PreviewChars)
		validAt, _ := formatMemoryAgentTimestamp(cand.row["valid_at"])
		if validAt == "" {
			validAt, _ = formatMemoryAgentTimestamp(cand.row["mentioned_at"])
		}
		items = append(items, memoryagent.SearchItem{
			ID: cand.idStr, Type: memoryagent.RecordTypeRaw,
			Origin: memoryAgentExtractOrigin(cand.row), Content: preview, ValidAt: validAt,
			InvalidAt: formatMemoryAgentNullableTimestamp(cand.row["invalid_at"]), Truncated: truncated,
		})
		if len(items) >= req.Limit {
			break
		}
	}
	return &memoryagent.SearchResponse{Results: items}, nil
}

func (s *MemoryService) searchAgentFactsMemory(ctx context.Context, memory *entity.Memory, req *memoryagent.SearchRequest) (*memoryagent.SearchResponse, *memoryagent.Error) {
	if !memoryHasFactsEnabled(memory) {
		return nil, memoryagent.PipelineDisabled()
	}
	query := strings.TrimSpace(req.Query)
	zero := 0
	retrieveReq := MemoryRetrieveRequest{
		Query: query, Limit: req.Limit,
		Types:                 []string{"memory_facts", memoryObservationType},
		RawAgentChars:         &zero,
		IncludeSourceSnippets: false,
		AgentID:               req.AgentID,
		SessionID:             req.SessionID,
		UserID:                req.UserID,
		Host:                  req.Host,
	}
	if req.FactOptions != nil {
		retrieveReq.SimilarityThreshold = req.FactOptions.SimilarityThreshold
		retrieveReq.KeywordsSimilarityWeight = req.FactOptions.KeywordsSimilarityWeight
	}
	rows, code, err := s.Retrieve(ctx, memory.ID, retrieveReq)
	if err != nil {
		if code == common.CodeArgumentError {
			return nil, memoryagent.InvalidArgument(err.Error())
		}
		return nil, memoryagent.NewError(memoryagent.ErrUnavailable, "Failed to search memory facts.", true)
	}
	filtered := make([]map[string]interface{}, 0, len(rows))
	for _, row := range rows {
		if row == nil || !memoryAgentRowVisible(row) {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(memoryStringParam(row["message_type"])))
		if kind != "memory_facts" && kind != memoryObservationType {
			continue
		}
		filtered = append(filtered, row)
	}
	if query == "" {
		sortMemoryAgentRowsByTimeAndIDDesc(filtered)
	} else {
		breakMemoryAgentScoreTies(filtered)
	}
	if len(filtered) > req.Limit {
		filtered = filtered[:req.Limit]
	}
	obsSources := s.resolveAgentObservationSources(ctx, memory, filtered)
	items := make([]memoryagent.SearchItem, 0, len(filtered))
	seen := make(map[string]struct{}, len(filtered))
	for _, row := range filtered {
		idNum, _ := memoryAgentRowNumericID(row)
		idStr := memoryAgentRowIDString(row, idNum)
		if idStr == "" {
			continue
		}
		if _, dup := seen[idStr]; dup {
			continue
		}
		seen[idStr] = struct{}{}
		kind := strings.ToLower(strings.TrimSpace(memoryStringParam(row["message_type"])))
		content := memoryStringParam(row["content"])
		preview, truncated := buildMemoryAgentPreview(content, query, req.PreviewChars)
		validAt, _ := formatMemoryAgentTimestamp(row["valid_at"])
		if validAt == "" {
			validAt, _ = formatMemoryAgentTimestamp(row["mentioned_at"])
		}
		item := memoryagent.SearchItem{
			ID: idStr, Content: preview, ValidAt: validAt,
			InvalidAt: formatMemoryAgentNullableTimestamp(row["invalid_at"]), Truncated: truncated,
		}
		if kind == memoryObservationType {
			item.Type = memoryagent.RecordTypeObservation
			item.Sources = obsSources[idStr]
			if item.Sources == nil {
				item.Sources = []memoryagent.ObservationSource{}
			}
		} else {
			item.Type = memoryagent.RecordTypeFact
			item.SourceIDs = memoryAgentFactSourceIDs(row)
		}
		items = append(items, item)
	}
	return &memoryagent.SearchResponse{Results: items}, nil
}

// GetAgentMemoryMessage serves GET /api/v1/messages/:memory:message/content?view=agent
// and the MCP read tool. Source visibility is checked against the current ledger,
// not a cached projection.
func (s *MemoryService) GetAgentMemoryMessage(ctx context.Context, memoryID, rawMessageID string) (*memoryagent.Record, *memoryagent.Error) {
	memoryID = strings.TrimSpace(memoryID)
	if memoryID == "" {
		return nil, memoryagent.NotFound()
	}
	memory, accessErr := s.ResolveAccessibleAgentMemory(ctx, memoryID)
	if accessErr != nil {
		return nil, accessErr
	}
	messageID, ok := parseMemoryAgentMessageID(rawMessageID)
	if !ok {
		return nil, memoryagent.NotFound()
	}
	if s.docEngine == nil {
		return nil, memoryagent.NewError(memoryagent.ErrUnavailable, "message store is not initialized", true)
	}
	if readable, err := s.rawSourceReadable(ctx, memory.ID, messageID); err != nil {
		return nil, memoryagent.NewError(memoryagent.ErrUnavailable, "Failed to check source visibility.", true)
	} else if !readable {
		return nil, memoryagent.NotFound()
	}
	docID := fmt.Sprintf("%s_%d", memory.ID, messageID)
	res, err := s.docEngine.GetChunk(ctx, MemoryIndexName(memory.TenantID), docID, []string{memory.ID})
	if err != nil {
		if isMessageDocumentNotFound(err) {
			return nil, memoryagent.NotFound()
		}
		return nil, memoryagent.NewError(memoryagent.ErrUnavailable, "failed to load memory record", true)
	}
	row, ok := res.(map[string]interface{})
	if !ok || row == nil {
		return nil, memoryagent.NotFound()
	}
	if mid := strings.TrimSpace(memoryStringParam(row["memory_id"])); mid != "" && mid != memory.ID {
		return nil, memoryagent.NotFound()
	}
	if !memoryAgentRowVisible(row) {
		return nil, memoryagent.NotFound()
	}
	kind := strings.ToLower(strings.TrimSpace(memoryStringParam(row["message_type"])))
	idStr := memoryAgentRowIDString(row, messageID)
	content := memoryStringParam(row["content"])
	validAt, _ := formatMemoryAgentTimestamp(row["valid_at"])
	if validAt == "" {
		validAt, _ = formatMemoryAgentTimestamp(row["mentioned_at"])
	}
	invalidAt := formatMemoryAgentNullableTimestamp(row["invalid_at"])
	switch kind {
	case "raw":
		return &memoryagent.Record{ID: idStr, Type: memoryagent.RecordTypeRaw, Origin: memoryAgentExtractOrigin(row), Content: content, ValidAt: validAt, InvalidAt: invalidAt}, nil
	case "memory_facts":
		if !memoryHasFactsEnabled(memory) {
			return nil, memoryagent.PipelineDisabled()
		}
		return &memoryagent.Record{ID: idStr, Type: memoryagent.RecordTypeFact, Content: content, ValidAt: validAt, InvalidAt: invalidAt, SourceIDs: memoryAgentFactSourceIDs(row)}, nil
	case memoryObservationType:
		if !memoryHasFactsEnabled(memory) {
			return nil, memoryagent.PipelineDisabled()
		}
		sources := s.resolveAgentObservationSources(ctx, memory, []map[string]interface{}{row})
		return &memoryagent.Record{ID: idStr, Type: memoryagent.RecordTypeObservation, Content: content, ValidAt: validAt, InvalidAt: invalidAt, Sources: sources[idStr]}, nil
	default:
		return nil, memoryagent.NotFound()
	}
}

func (s *MemoryService) resolveAgentObservationSources(ctx context.Context, memory *entity.Memory, rows []map[string]interface{}) map[string][]memoryagent.ObservationSource {
	out := make(map[string][]memoryagent.ObservationSource)
	for _, row := range rows {
		if strings.ToLower(strings.TrimSpace(memoryStringParam(row["message_type"]))) != memoryObservationType {
			continue
		}
		idNum, _ := memoryAgentRowNumericID(row)
		idStr := memoryAgentRowIDString(row, idNum)
		if idStr == "" {
			continue
		}
		stored := row
		if decodeMemoryRowMeta(row["meta"]).empty() {
			if full, ok := s.fetchMemoryRowByMessageID(ctx, memory, idNum); ok {
				stored = full
			}
		}
		meta := decodeMemoryRowMeta(stored["meta"])
		sources := make([]memoryagent.ObservationSource, 0, len(meta.SourceMessageIDs))
		for _, sourceID := range meta.SourceMessageIDs {
			factRow, ok := s.fetchMemoryRowByMessageID(ctx, memory, sourceID)
			if !ok {
				sources = append(sources, memoryagent.ObservationSource{FactID: strconv.FormatInt(sourceID, 10)})
				continue
			}
			factID := memoryAgentRowIDString(factRow, sourceID)
			source := memoryagent.ObservationSource{FactID: factID}
			if rawIDs := memoryAgentFactSourceIDs(factRow); len(rawIDs) > 0 {
				source.RawID = rawIDs[0]
			}
			if rawID, err := strconv.ParseInt(source.RawID, 10, 64); err == nil && rawID > 0 {
				if readable, err := s.rawSourceReadable(ctx, memory.ID, rawID); err == nil && !readable {
					source.RawID = ""
				}
			}
			source.InvalidAt = formatMemoryAgentNullableTimestamp(factRow["invalid_at"])
			sources = append(sources, source)
		}
		out[idStr] = sources
	}
	return out
}

func (s *MemoryService) fetchMemoryRowByMessageID(ctx context.Context, memory *entity.Memory, messageID int64) (map[string]interface{}, bool) {
	if s.docEngine == nil || memory == nil || messageID <= 0 {
		return nil, false
	}
	docID := fmt.Sprintf("%s_%d", memory.ID, messageID)
	res, err := s.docEngine.GetChunk(ctx, MemoryIndexName(memory.TenantID), docID, []string{memory.ID})
	if err != nil || res == nil {
		return nil, false
	}
	row, ok := res.(map[string]interface{})
	return row, ok
}

func memoryAgentFactSourceIDs(row map[string]interface{}) []string {
	if row == nil {
		return nil
	}
	if sources, ok := row["sources"].([]memoryFactSource); ok {
		var out []string
		seen := map[string]bool{}
		for _, source := range sources {
			if source.RawMessageID == "" || seen[source.RawMessageID] {
				continue
			}
			seen[source.RawMessageID] = true
			out = append(out, source.RawMessageID)
		}
		if len(out) > 0 {
			return out
		}
	}
	if sources, ok := row["sources"].([]any); ok {
		var out []string
		seen := map[string]bool{}
		for _, item := range sources {
			if m, ok := item.(map[string]any); ok {
				if rawID := memoryStringParam(m["raw_message_id"]); rawID != "" && !seen[rawID] {
					seen[rawID] = true
					out = append(out, rawID)
				}
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if id := strings.TrimSpace(memoryStringParam(row["source_id"])); id != "" && id != "0" {
		return []string{id}
	}
	meta := decodeMemoryRowMeta(row["meta"])
	var out []string
	seen := map[string]bool{}
	for _, source := range meta.Sources {
		if source.RawMessageID != "" && !seen[source.RawMessageID] {
			seen[source.RawMessageID] = true
			out = append(out, source.RawMessageID)
		}
	}
	return out
}

func memoryAgentRawSelectFields(docEngine engine.DocEngine) []string {
	fields := []string{
		"message_id", "message_type", "source_id", "memory_id",
		"valid_at", "mentioned_at", "invalid_at", "forget_at", "status", "content",
	}
	switch engine.Type(docEngine) {
	case engine.EngineInfinity:
		return append(fields, "origin_kwd", "host_kwd")
	default:
		return append(fields, "origin", "host")
	}
}

func tokenizeMemoryRawQuery(query string) []string {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return nil
	}
	var text string
	tokenized, err := tokenizer.Tokenize(trimmed)
	if err != nil {
		text = strings.ToLower(strings.Join(strings.Fields(trimmed), " "))
	} else if fine, fineErr := tokenizer.FineGrainedTokenize(tokenized); fineErr == nil {
		text = fine
	} else {
		text = tokenized
	}
	fields := strings.Fields(strings.ToLower(text))
	seen := map[string]bool{}
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		if field == "" || seen[field] {
			continue
		}
		seen[field] = true
		out = append(out, field)
	}
	return out
}

func buildMemoryRawMatchTextExpr(tokens []string, originalQuery string, topN int) *enginetypes.MatchTextExpr {
	quoted := make([]string, 0, len(tokens))
	for _, token := range tokens {
		escaped := strings.ReplaceAll(token, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `"`, `\"`)
		quoted = append(quoted, `"`+escaped+`"`)
	}
	return &enginetypes.MatchTextExpr{
		Fields:       []string{"content"},
		MatchingText: strings.Join(quoted, " OR "),
		TopN:         topN,
		ExtraOptions: map[string]interface{}{"original_query": originalQuery},
	}
}

func memoryAgentExtractOrigin(row map[string]interface{}) string {
	if row == nil {
		return memoryagent.OriginUnknown
	}
	for _, key := range []string{"origin", "origin_kwd"} {
		if value, ok := row[key]; ok {
			origin := strings.ToLower(strings.TrimSpace(memoryStringParam(value)))
			switch origin {
			case memoryagent.OriginHook:
				return origin
			case "agent":
				return origin
			}
		}
	}
	return memoryagent.OriginUnknown
}

func parseMemoryAgentMessageID(raw string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func memoryAgentRowNumericID(row map[string]interface{}) (int64, bool) {
	for _, key := range []string{"message_id", "id"} {
		value, ok := row[key]
		if !ok || value == nil {
			continue
		}
		switch typed := value.(type) {
		case int64:
			if typed > 0 {
				return typed, true
			}
		case int:
			if typed > 0 {
				return int64(typed), true
			}
		case float64:
			if typed > 0 {
				return int64(typed), true
			}
		case string:
			if id, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64); err == nil && id > 0 {
				return id, true
			}
		default:
			if s := strings.TrimSpace(memoryStringParam(value)); s != "" {
				if id, err := strconv.ParseInt(s, 10, 64); err == nil && id > 0 {
					return id, true
				}
			}
		}
	}
	return 0, false
}

func memoryAgentRowIDString(row map[string]interface{}, fallback int64) string {
	if idNum, ok := memoryAgentRowNumericID(row); ok {
		return strconv.FormatInt(idNum, 10)
	}
	if fallback > 0 {
		return strconv.FormatInt(fallback, 10)
	}
	return strings.TrimSpace(memoryStringParam(row["id"]))
}

func memoryAgentRowScore(row map[string]interface{}) (float64, bool) {
	for _, key := range []string{"_score", "score", "similarity"} {
		switch v := row[key].(type) {
		case float64:
			return v, true
		case float32:
			return float64(v), true
		case int:
			return float64(v), true
		case int64:
			return float64(v), true
		}
	}
	return 0, false
}

func parseMemoryAgentTime(value interface{}) (time.Time, bool) {
	switch typed := value.(type) {
	case time.Time:
		return typed, true
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return time.Time{}, false
		}
		if parsed, err := time.ParseInLocation("2006-01-02 15:04:05", trimmed, time.Local); err == nil {
			return parsed, true
		}
		if parsed, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
			return parsed, true
		}
		if parsed, err := time.ParseInLocation("2006-01-02", trimmed, time.Local); err == nil {
			return parsed, true
		}
	case json.Number:
		if n, err := typed.Int64(); err == nil {
			return time.Unix(n, 0), true
		}
	}
	return time.Time{}, false
}

func formatMemoryAgentTimestamp(value interface{}) (string, bool) {
	t, ok := parseMemoryAgentTime(value)
	if !ok {
		if s := strings.TrimSpace(memoryStringParam(value)); s != "" {
			return s, true
		}
		return "", false
	}
	return t.Format("2006-01-02 15:04:05"), true
}

func formatMemoryAgentNullableTimestamp(value interface{}) *string {
	if s, ok := formatMemoryAgentTimestamp(value); ok && strings.TrimSpace(s) != "" {
		return &s
	}
	return nil
}

func compareMemoryAgentTimeDesc(aTime time.Time, aHas bool, aID int64, aHasID bool, aStr string,
	bTime time.Time, bHas bool, bID int64, bHasID bool, bStr string) bool {
	if aHas != bHas {
		return aHas
	}
	if aHas && !aTime.Equal(bTime) {
		return aTime.After(bTime)
	}
	if aHasID != bHasID {
		return aHasID
	}
	if aHasID && aID != bID {
		return aID > bID
	}
	return aStr > bStr
}

func sortMemoryAgentRowsByTimeAndIDDesc(rows []map[string]interface{}) {
	sort.SliceStable(rows, func(i, j int) bool {
		ai, aiOK := parseMemoryAgentTime(rows[i]["valid_at"])
		if !aiOK {
			ai, aiOK = parseMemoryAgentTime(rows[i]["mentioned_at"])
		}
		bi, biOK := parseMemoryAgentTime(rows[j]["valid_at"])
		if !biOK {
			bi, biOK = parseMemoryAgentTime(rows[j]["mentioned_at"])
		}
		aID, aHasID := memoryAgentRowNumericID(rows[i])
		bID, bHasID := memoryAgentRowNumericID(rows[j])
		return compareMemoryAgentTimeDesc(ai, aiOK, aID, aHasID, "", bi, biOK, bID, bHasID, "")
	})
}

func breakMemoryAgentScoreTies(rows []map[string]interface{}) {
	sort.SliceStable(rows, func(i, j int) bool {
		ai, aOK := memoryAgentRowScore(rows[i])
		bi, bOK := memoryAgentRowScore(rows[j])
		if aOK && bOK && ai != bi {
			return ai > bi
		}
		aiTime, aHas := parseMemoryAgentTime(rows[i]["valid_at"])
		biTime, bHas := parseMemoryAgentTime(rows[j]["valid_at"])
		aID, aHasID := memoryAgentRowNumericID(rows[i])
		bID, bHasID := memoryAgentRowNumericID(rows[j])
		return compareMemoryAgentTimeDesc(aiTime, aHas, aID, aHasID, "", biTime, bHas, bID, bHasID, "")
	})
}

func buildMemoryAgentPreview(content, query string, maxRunes int) (string, bool) {
	if maxRunes <= 0 {
		maxRunes = memoryagent.DefaultPreviewChars
	}
	runes := []rune(content)
	if len(runes) <= maxRunes {
		return content, false
	}
	query = strings.TrimSpace(query)
	start := 0
	if query != "" {
		lower := strings.ToLower(string(runes))
		if idx := strings.Index(lower, strings.ToLower(query)); idx >= 0 {
			runeIdx := utf8.RuneCountInString(lower[:idx])
			start = max(0, runeIdx-maxRunes/4)
		}
	}
	if start+maxRunes > len(runes) {
		start = max(0, len(runes)-maxRunes)
	}
	preview := string(runes[start : start+maxRunes])
	if start > 0 {
		preview = "…" + preview
	}
	if start+maxRunes < len(runes) {
		preview += "…"
	}
	return preview, true
}
