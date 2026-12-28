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

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	memorypkg "ragflow/internal/memory"
	"ragflow/internal/permission"
	"ragflow/internal/tokenizer"
)

// ResolveAccessibleMemory loads a memory with read access.
func (s *MemoryService) ResolveAccessibleMemory(ctx context.Context, memoryID string) (*entity.Memory, *memorypkg.Error) {
	memory, err := s.memoryWithAccess(ctx, strings.TrimSpace(memoryID), permission.OperationRead)
	if err != nil {
		return nil, mapMemoryReadAccessError(err)
	}
	if memory == nil {
		return nil, memorypkg.NotFound()
	}
	return memory, nil
}

// SearchMemoryRecords backs the MCP search tools and internal record search. The
// target comes from the authenticated route, never a tool argument.
func (s *MemoryService) SearchMemoryRecords(ctx context.Context, memoryID string, req *memorypkg.SearchRequest) (*memorypkg.SearchResponse, *memorypkg.Error) {
	if err := memorypkg.ValidateSearchRequest(req); err != nil {
		return nil, err
	}
	memoryID = strings.TrimSpace(memoryID)
	if memoryID == "" {
		return nil, memorypkg.NotFound()
	}
	memory, accessErr := s.ResolveAccessibleMemory(ctx, memoryID)
	if accessErr != nil {
		return nil, accessErr
	}
	types := append([]string(nil), req.Types...)
	if len(types) == 0 {
		if memoryHasFactsEnabled(memory) {
			types = []string{memorypkg.MessageTypeFacts, memorypkg.MessageTypeObservation}
		} else {
			types = []string{memorypkg.MessageTypeRaw}
		}
	}
	requestedTypes, err := memoryMessageTypes(types)
	if err != nil {
		return nil, memorypkg.InvalidArgument(err.Error())
	}
	if memoryTypesRequireFacts(requestedTypes) && !memoryHasFactsEnabled(memory) {
		return nil, memorypkg.PipelineDisabled()
	}
	if len(requestedTypes) == 1 && requestedTypes[0] == memorypkg.MessageTypeRaw {
		return s.searchRawMemoryRecords(ctx, memory, req)
	}
	return s.searchFactMemoryRecords(ctx, memory, req, requestedTypes)
}

func memoryHasFactsEnabled(memory *entity.Memory) bool {
	return memory != nil && memory.MemoryType&int64(dao.MemoryTypeFacts) != 0
}

func memoryTypesRequireFacts(types []string) bool {
	for _, name := range types {
		if name == memorypkg.MessageTypeFacts || name == memorypkg.MessageTypeObservation {
			return true
		}
	}
	return false
}

// memoryTypesRequestAgentFacts identifies the fixed Facts search pair used by
// the CLI and MCP tools. Ordinary retrieval requests with other explicit type
// combinations keep their existing behavior.
func memoryTypesRequestAgentFacts(types []string) bool {
	hasFacts, hasObservation := false, false
	for _, name := range types {
		switch name {
		case memorypkg.MessageTypeFacts:
			hasFacts = true
		case memorypkg.MessageTypeObservation:
			hasObservation = true
		}
	}
	return len(types) == 2 && hasFacts && hasObservation
}

func (s *MemoryService) searchRawMemoryRecords(ctx context.Context, memory *entity.Memory, req *memorypkg.SearchRequest) (*memorypkg.SearchResponse, *memorypkg.Error) {
	if s.docEngine == nil {
		return nil, memorypkg.NewError(memorypkg.ErrUnavailable, "message store is not initialized", true)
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
		SelectFields: memoryRawRecordSelectFields(s.docEngine),
		Filter:       condition,
		MatchExprs:   []interface{}{},
	}
	if query == "" {
		search.OrderBy = (&enginetypes.OrderByExpr{}).Desc("valid_at").Desc("message_id")
	} else {
		tokens := tokenizeMemoryRawQuery(query)
		if len(tokens) == 0 {
			return &memorypkg.SearchResponse{Results: []memorypkg.SearchItem{}}, nil
		}
		fetch := min(max(req.Limit*2, req.Limit+10), memorypkg.MaxLimit)
		search.Limit = fetch
		search.TrackScores = true
		search.MatchExprs = []interface{}{buildMemoryRawMatchTextExpr(tokens, query, fetch)}
	}
	result, err := s.searchVisibleMemoryPage(ctx, memory.ID, search, memoryValidityFilter{}, 0, search.Limit)
	if err != nil {
		return nil, memorypkg.NewError(memorypkg.ErrUnavailable, "Failed to search raw memory records.", true)
	}
	if result == nil || len(result.Chunks) == 0 {
		return &memorypkg.SearchResponse{Results: []memorypkg.SearchItem{}}, nil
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
		if chunk == nil || !memoryRecordVisible(chunk) {
			continue
		}
		if strings.ToLower(strings.TrimSpace(memoryStringParam(chunk["message_type"]))) != "raw" {
			continue
		}
		if mid := strings.TrimSpace(memoryStringParam(chunk["memory_id"])); mid != "" && mid != memory.ID {
			continue
		}
		idNum, hasIDNum := memoryRecordNumericID(chunk)
		idStr := memoryRecordIDString(chunk, idNum)
		if idStr == "" {
			continue
		}
		validTime, hasValid := parseMemoryRecordTime(chunk["valid_at"])
		if !hasValid {
			validTime, hasValid = parseMemoryRecordTime(chunk["mentioned_at"])
		}
		score, hasScore := memoryRecordScore(chunk)
		candidates = append(candidates, candidate{row: chunk, idNum: idNum, hasIDNum: hasIDNum, idStr: idStr, validAt: validTime, hasValid: hasValid, score: score, hasScore: hasScore})
	}
	if query == "" {
		sort.SliceStable(candidates, func(i, j int) bool {
			return compareMemoryRecordTimeDesc(candidates[i].validAt, candidates[i].hasValid, candidates[i].idNum, candidates[i].hasIDNum, candidates[i].idStr,
				candidates[j].validAt, candidates[j].hasValid, candidates[j].idNum, candidates[j].hasIDNum, candidates[j].idStr)
		})
	} else {
		sort.SliceStable(candidates, func(i, j int) bool {
			if candidates[i].hasScore && candidates[j].hasScore && candidates[i].score != candidates[j].score {
				return candidates[i].score > candidates[j].score
			}
			return compareMemoryRecordTimeDesc(candidates[i].validAt, candidates[i].hasValid, candidates[i].idNum, candidates[i].hasIDNum, candidates[i].idStr,
				candidates[j].validAt, candidates[j].hasValid, candidates[j].idNum, candidates[j].hasIDNum, candidates[j].idStr)
		})
	}
	seen := make(map[string]struct{}, len(candidates))
	items := make([]memorypkg.SearchItem, 0, min(len(candidates), req.Limit))
	for _, cand := range candidates {
		if _, dup := seen[cand.idStr]; dup {
			continue
		}
		seen[cand.idStr] = struct{}{}
		content := memoryStringParam(cand.row["content"])
		preview, truncated := memorypkg.PreviewContent(content, query, req.PreviewChars)
		validAt, _ := formatMemoryRecordTimestamp(cand.row["valid_at"])
		if validAt == "" {
			validAt, _ = formatMemoryRecordTimestamp(cand.row["mentioned_at"])
		}
		items = append(items, memorypkg.SearchItem{
			ID: cand.idStr, Type: memorypkg.RecordTypeRaw,
			Origin: memoryRecordOrigin(cand.row), Content: preview, ValidAt: validAt,
			InvalidAt: formatMemoryNullableRecordTimestamp(cand.row["invalid_at"]), Truncated: truncated,
		})
		if len(items) >= req.Limit {
			break
		}
	}
	return &memorypkg.SearchResponse{Results: items}, nil
}

func (s *MemoryService) searchFactMemoryRecords(ctx context.Context, memory *entity.Memory, req *memorypkg.SearchRequest, types []string) (*memorypkg.SearchResponse, *memorypkg.Error) {
	if !memoryHasFactsEnabled(memory) {
		return nil, memorypkg.PipelineDisabled()
	}
	query := strings.TrimSpace(req.Query)
	zero := 0
	retrieveReq := MemoryRetrieveRequest{
		Query: query, Limit: req.Limit,
		Types:                    types,
		RawAgentChars:            &zero,
		IncludeSourceSnippets:    false,
		AgentID:                  req.AgentID,
		SessionID:                req.SessionID,
		UserID:                   req.UserID,
		Host:                     req.Host,
		SimilarityThreshold:      req.SimilarityThreshold,
		KeywordsSimilarityWeight: req.KeywordsSimilarityWeight,
	}
	rows, code, err := s.Retrieve(ctx, memory.ID, retrieveReq)
	if err != nil {
		if code == common.CodeArgumentError {
			return nil, memorypkg.InvalidArgument(err.Error())
		}
		if code == common.CodeConflict {
			return nil, memorypkg.PipelineDisabled()
		}
		return nil, memorypkg.NewError(memorypkg.ErrUnavailable, "Failed to search memory facts.", true)
	}
	filtered := make([]map[string]interface{}, 0, len(rows))
	for _, row := range rows {
		if row == nil || !memoryRecordVisible(row) {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(memoryStringParam(row["message_type"])))
		if kind != "memory_facts" && kind != memoryObservationType {
			continue
		}
		filtered = append(filtered, row)
	}
	if query == "" {
		sortMemoryRecordRowsByTimeAndIDDesc(filtered)
	} else {
		breakMemoryRecordScoreTies(filtered)
	}
	if len(filtered) > req.Limit {
		filtered = filtered[:req.Limit]
	}
	obsSources := s.resolveMemoryObservationSources(ctx, memory, filtered)
	items := make([]memorypkg.SearchItem, 0, len(filtered))
	seen := make(map[string]struct{}, len(filtered))
	for _, row := range filtered {
		idNum, _ := memoryRecordNumericID(row)
		idStr := memoryRecordIDString(row, idNum)
		if idStr == "" {
			continue
		}
		if _, dup := seen[idStr]; dup {
			continue
		}
		seen[idStr] = struct{}{}
		kind := strings.ToLower(strings.TrimSpace(memoryStringParam(row["message_type"])))
		content := memoryStringParam(row["content"])
		preview, truncated := memorypkg.PreviewContent(content, query, req.PreviewChars)
		validAt, _ := formatMemoryRecordTimestamp(row["valid_at"])
		if validAt == "" {
			validAt, _ = formatMemoryRecordTimestamp(row["mentioned_at"])
		}
		item := memorypkg.SearchItem{
			ID: idStr, Content: preview, ValidAt: validAt,
			InvalidAt: formatMemoryNullableRecordTimestamp(row["invalid_at"]), Truncated: truncated,
		}
		if kind == memoryObservationType {
			item.Type = memorypkg.RecordTypeObservation
			item.Sources = obsSources[idStr]
			if item.Sources == nil {
				item.Sources = []memorypkg.ObservationSource{}
			}
		} else {
			item.Type = memorypkg.RecordTypeFact
			item.SourceIDs = memoryFactSourceIDs(row)
		}
		items = append(items, item)
	}
	return &memorypkg.SearchResponse{Results: items}, nil
}

// GetMemoryRecord backs the MCP read tool. Source visibility is checked against
// the current ledger, not a cached projection.
func (s *MemoryService) GetMemoryRecord(ctx context.Context, memoryID, rawMessageID string) (*memorypkg.Record, *memorypkg.Error) {
	memoryID = strings.TrimSpace(memoryID)
	if memoryID == "" {
		return nil, memorypkg.NotFound()
	}
	memory, accessErr := s.ResolveAccessibleMemory(ctx, memoryID)
	if accessErr != nil {
		return nil, accessErr
	}
	messageID, ok := parseMemoryRecordID(rawMessageID)
	if !ok {
		return nil, memorypkg.NotFound()
	}
	if s.docEngine == nil {
		return nil, memorypkg.NewError(memorypkg.ErrUnavailable, "message store is not initialized", true)
	}
	if readable, err := s.rawSourceReadable(ctx, memory.ID, messageID); err != nil {
		return nil, memorypkg.NewError(memorypkg.ErrUnavailable, "Failed to check source visibility.", true)
	} else if !readable {
		return nil, memorypkg.NotFound()
	}
	docID := fmt.Sprintf("%s_%d", memory.ID, messageID)
	res, err := s.docEngine.GetChunk(ctx, MemoryIndexName(memory.TenantID), docID, []string{memory.ID})
	if err != nil {
		if isMessageDocumentNotFound(err) {
			return nil, memorypkg.NotFound()
		}
		return nil, memorypkg.NewError(memorypkg.ErrUnavailable, "failed to load memory record", true)
	}
	row, ok := res.(map[string]interface{})
	if !ok || row == nil {
		return nil, memorypkg.NotFound()
	}
	if mid := strings.TrimSpace(memoryStringParam(row["memory_id"])); mid != "" && mid != memory.ID {
		return nil, memorypkg.NotFound()
	}
	if !memoryRecordVisible(row) {
		return nil, memorypkg.NotFound()
	}
	kind := strings.ToLower(strings.TrimSpace(memoryStringParam(row["message_type"])))
	idStr := memoryRecordIDString(row, messageID)
	content := memoryStringParam(row["content"])
	validAt, _ := formatMemoryRecordTimestamp(row["valid_at"])
	if validAt == "" {
		validAt, _ = formatMemoryRecordTimestamp(row["mentioned_at"])
	}
	invalidAt := formatMemoryNullableRecordTimestamp(row["invalid_at"])
	switch kind {
	case "raw":
		return &memorypkg.Record{ID: idStr, Type: memorypkg.RecordTypeRaw, Origin: memoryRecordOrigin(row), Content: content, ValidAt: validAt, InvalidAt: invalidAt}, nil
	case "memory_facts":
		if !memoryHasFactsEnabled(memory) {
			return nil, memorypkg.PipelineDisabled()
		}
		return &memorypkg.Record{ID: idStr, Type: memorypkg.RecordTypeFact, Content: content, ValidAt: validAt, InvalidAt: invalidAt, SourceIDs: memoryFactSourceIDs(row)}, nil
	case memoryObservationType:
		if !memoryHasFactsEnabled(memory) {
			return nil, memorypkg.PipelineDisabled()
		}
		sources := s.resolveMemoryObservationSources(ctx, memory, []map[string]interface{}{row})
		return &memorypkg.Record{ID: idStr, Type: memorypkg.RecordTypeObservation, Content: content, ValidAt: validAt, InvalidAt: invalidAt, Sources: sources[idStr]}, nil
	default:
		return nil, memorypkg.NotFound()
	}
}

func (s *MemoryService) resolveMemoryObservationSources(ctx context.Context, memory *entity.Memory, rows []map[string]interface{}) map[string][]memorypkg.ObservationSource {
	out := make(map[string][]memorypkg.ObservationSource)
	refs := make(map[int64][]*memorypkg.ObservationSource)
	for _, row := range rows {
		if strings.ToLower(strings.TrimSpace(memoryStringParam(row["message_type"]))) != memoryObservationType {
			continue
		}
		idNum, _ := memoryRecordNumericID(row)
		idStr := memoryRecordIDString(row, idNum)
		if idStr == "" {
			continue
		}
		if resolved, ok := row["sources"].([]memorypkg.ObservationSource); ok {
			out[idStr] = resolved
			continue
		}
		stored := row
		if decodeMemoryRowMeta(row["meta"]).empty() {
			if full, ok := s.fetchMemoryRowByMessageID(ctx, memory, idNum); ok {
				stored = full
			}
		}
		meta := decodeMemoryRowMeta(stored["meta"])
		sources := make([]memorypkg.ObservationSource, 0, len(meta.SourceMessageIDs))
		for _, sourceID := range meta.SourceMessageIDs {
			factRow, ok := s.fetchMemoryRowByMessageID(ctx, memory, sourceID)
			if !ok {
				sources = append(sources, memorypkg.ObservationSource{FactID: strconv.FormatInt(sourceID, 10)})
				continue
			}
			factID := memoryRecordIDString(factRow, sourceID)
			source := memorypkg.ObservationSource{FactID: factID}
			if rawIDs := memoryFactSourceIDs(factRow); len(rawIDs) > 0 {
				source.RawID = rawIDs[0]
			}
			source.InvalidAt = formatMemoryNullableRecordTimestamp(factRow["invalid_at"])
			sources = append(sources, source)
		}
		out[idStr] = sources
		for i := range sources {
			if rawID, err := strconv.ParseInt(sources[i].RawID, 10, 64); err == nil && rawID > 0 {
				refs[rawID] = append(refs[rawID], &sources[i])
			}
		}
	}
	ids := make([]int64, 0, len(refs))
	for id := range refs {
		ids = append(ids, id)
	}
	hidden, err := s.hiddenRawSources(ctx, memory.ID, ids)
	for id, links := range refs {
		if err != nil || hidden[id] {
			for _, link := range links {
				link.RawID = ""
			}
		}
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

func memoryFactSourceIDs(row map[string]interface{}) []string {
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

func memoryRawRecordSelectFields(docEngine engine.DocEngine) []string {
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

func memoryRecordOrigin(row map[string]interface{}) string {
	if row == nil {
		return memorypkg.OriginUnknown
	}
	for _, key := range []string{"origin", "origin_kwd"} {
		if value, ok := row[key]; ok {
			origin := strings.ToLower(strings.TrimSpace(memoryStringParam(value)))
			switch origin {
			case memorypkg.OriginHook:
				return origin
			case "agent":
				return origin
			}
		}
	}
	return memorypkg.OriginUnknown
}

func parseMemoryRecordID(raw string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func memoryRecordNumericID(row map[string]interface{}) (int64, bool) {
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

func memoryRecordIDString(row map[string]interface{}, fallback int64) string {
	if idNum, ok := memoryRecordNumericID(row); ok {
		return strconv.FormatInt(idNum, 10)
	}
	if fallback > 0 {
		return strconv.FormatInt(fallback, 10)
	}
	return strings.TrimSpace(memoryStringParam(row["id"]))
}

func memoryRecordScore(row map[string]interface{}) (float64, bool) {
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

func parseMemoryRecordTime(value interface{}) (time.Time, bool) {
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

func formatMemoryRecordTimestamp(value interface{}) (string, bool) {
	t, ok := parseMemoryRecordTime(value)
	if !ok {
		if s := strings.TrimSpace(memoryStringParam(value)); s != "" {
			return s, true
		}
		return "", false
	}
	return t.Format("2006-01-02 15:04:05"), true
}

func formatMemoryNullableRecordTimestamp(value interface{}) *string {
	if s, ok := formatMemoryRecordTimestamp(value); ok && strings.TrimSpace(s) != "" {
		return &s
	}
	return nil
}

func compareMemoryRecordTimeDesc(aTime time.Time, aHas bool, aID int64, aHasID bool, aStr string,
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

func sortMemoryRecordRowsByTimeAndIDDesc(rows []map[string]interface{}) {
	sort.SliceStable(rows, func(i, j int) bool {
		ai, aiOK := parseMemoryRecordTime(rows[i]["valid_at"])
		if !aiOK {
			ai, aiOK = parseMemoryRecordTime(rows[i]["mentioned_at"])
		}
		bi, biOK := parseMemoryRecordTime(rows[j]["valid_at"])
		if !biOK {
			bi, biOK = parseMemoryRecordTime(rows[j]["mentioned_at"])
		}
		aID, aHasID := memoryRecordNumericID(rows[i])
		bID, bHasID := memoryRecordNumericID(rows[j])
		return compareMemoryRecordTimeDesc(ai, aiOK, aID, aHasID, "", bi, biOK, bID, bHasID, "")
	})
}

func breakMemoryRecordScoreTies(rows []map[string]interface{}) {
	sort.SliceStable(rows, func(i, j int) bool {
		ai, aOK := memoryRecordScore(rows[i])
		bi, bOK := memoryRecordScore(rows[j])
		if aOK && bOK && ai != bi {
			return ai > bi
		}
		aiTime, aHas := parseMemoryRecordTime(rows[i]["valid_at"])
		biTime, bHas := parseMemoryRecordTime(rows[j]["valid_at"])
		aID, aHasID := memoryRecordNumericID(rows[i])
		bID, bHasID := memoryRecordNumericID(rows[j])
		return compareMemoryRecordTimeDesc(aiTime, aHas, aID, aHasID, "", biTime, bHas, bID, bHasID, "")
	})
}
