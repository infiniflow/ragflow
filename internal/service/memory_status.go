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
	"errors"

	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

// memoryStatusRows are the row families the status view counts, in the order a
// reader expects them. One ordered slice carries both the stored message type
// and the wire label: two parallel lists is how a new family ends up counted
// under the previous one's name.
var memoryStatusRows = []struct {
	messageType string
	label       string
}{
	{"raw", "raw"},
	{"memory_facts", "facts"},
	{memoryTranscriptMessageType, "transcript"},
	{memoryTopicsMessageType, "topics"},
	{memoryObservationType, "observations"},
}

// GetMemoryStatus reports whether a memory has finished ingesting.
//
// It exists because settling a memory used to require fetching the whole memory
// view (messages, observations, consolidation, tasks) every five seconds and
// inferring "done" from a row-count fingerprint. That inference is wrong twice:
// an unclaimed extraction task leaves an empty memory that looks settled, and a
// finished extraction still has a consolidation pass ahead of it. The counter
// view answers the question directly, and "settled" is the server's own verdict
// so two clients cannot disagree about it.
func (s *MemoryService) GetMemoryStatus(ctx context.Context, memoryID string) (map[string]interface{}, error) {
	memory, err := s.memoryWithAccess(ctx, memoryID, permission.OperationRead)
	if err != nil {
		return nil, err
	}
	rows := make(map[string]interface{}, len(memoryStatusRows))
	hasOutput := false
	for _, family := range memoryStatusRows {
		count, err := s.countMemoryRowsByType(ctx, memory, family.messageType)
		if err != nil {
			return nil, err
		}
		rows[family.label] = count
		// Transcript chunks can survive a failed raw write.
		if family.messageType != memoryTranscriptMessageType && family.messageType != "raw" && count > 0 {
			hasOutput = true
		}
	}
	tasks := dao.NewMemoryTaskDAO()
	outstanding, err := tasks.CountOutstanding(ctx, s.db, memory.ID)
	if err != nil {
		return nil, err
	}
	consolidation, err := s.readConsolidation(ctx, memory)
	if err != nil {
		return nil, err
	}
	settled := outstanding == 0 && consolidation["status"] == string(entity.MemoryConsolidationIdle)
	if settled && !hasOutput {
		settled, err = s.hasCompletedMemorySource(ctx, memory, tasks)
		if err != nil {
			return nil, err
		}
	}
	return map[string]interface{}{
		"memory_id":     memory.ID,
		"rows":          rows,
		"tasks":         map[string]any{"outstanding": outstanding},
		"consolidation": consolidation,
		"settled":       settled,
	}, nil
}

// hasCompletedMemorySource reports whether any extraction task completed for
// this memory, so a memory whose completed sources were all forgotten or
// disabled still settles instead of staying settled=false forever.
func (s *MemoryService) hasCompletedMemorySource(ctx context.Context, memory *entity.Memory, tasks *dao.MemoryTaskDAO) (bool, error) {
	if memory.MemoryType == dao.MemoryTypeRaw {
		sources, err := tasks.CompletedSourcePage(ctx, s.db, memory.ID, entity.MemoryTaskKindRaw, 0, 1)
		if err != nil || len(sources) > 0 {
			return len(sources) > 0, err
		}
	}
	// Raw-only writes also completed extraction tasks before ingestion was split.
	sources, err := tasks.CompletedSourcePage(ctx, s.db, memory.ID, entity.MemoryTaskKindExtract, 0, 1)
	if err != nil {
		return false, err
	}
	return len(sources) > 0, nil
}

// countMemoryRowsByType counts the live rows of one message type.
func (s *MemoryService) countMemoryRowsByType(ctx context.Context, memory *entity.Memory, messageType string) (int64, error) {
	if s == nil || s.docEngine == nil {
		return 0, errors.New("message store is not initialized")
	}
	if memory == nil {
		return 0, errors.New("memory is required")
	}
	request := &types.SearchRequest{
		IndexNames:   memorySearchIndexNames([]*entity.Memory{memory}, s.docEngine),
		Limit:        1,
		SelectFields: []string{"id"},
		Filter: map[string]interface{}{
			"memory_id":    []string{memory.ID},
			"message_type": []string{messageType},
			"status":       1,
			"must_not":     []any{map[string]any{"exists": "forget_at"}},
		},
		MatchExprs: []interface{}{},
	}
	result, err := s.docEngine.Search(ctx, request)
	if err != nil {
		return 0, err
	}
	if result == nil {
		return 0, errors.New("memory: missing row count")
	}
	return result.Total, nil
}
