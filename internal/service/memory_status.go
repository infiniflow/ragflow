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
	{"memory_facts", "facts"},
	{memoryTranscriptMessageType, "transcript"},
	{memoryTopicsMessageType, "topics"},
	{memoryObservationType, "observations"},
}

// memoryStatusUnsettled lists the consolidation states that mean the row set is
// still moving. "exhausted" is included on purpose: a retired memory is finished
// with its schedule, not with its rows, and a caller waiting for a stable row
// set must not treat it as done.
var memoryStatusUnsettled = map[entity.MemoryConsolidationStatus]bool{
	entity.MemoryConsolidationPending:   true,
	entity.MemoryConsolidationRunning:   true,
	entity.MemoryConsolidationWaiting:   true,
	entity.MemoryConsolidationExhausted: true,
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
	for _, family := range memoryStatusRows {
		count, err := s.countMemoryRowsByType(ctx, memory, family.messageType)
		if err != nil {
			return nil, err
		}
		rows[family.label] = count
	}
	tasks := s.memoryTaskProgress(ctx, memory)
	consolidation := s.consolidationView(ctx, memory)
	state := entity.MemoryConsolidationStatus(memoryStringParam(consolidation["status"]))
	outstanding := int64(0)
	if value, ok := tasks["outstanding"].(int64); ok {
		outstanding = value
	}
	// A memory that was just created has no task row yet and no rows: counting
	// only the counters calls that settled while the write is still on its way
	// in. Something has to have been observed — a row of any family, or an
	// outstanding task — before "nothing left to do" means done.
	hasRows := false
	for _, count := range rows {
		if value, ok := count.(int64); ok && value > 0 {
			hasRows = true
			break
		}
	}
	started := hasRows || outstanding > 0
	settled := started && outstanding == 0 && !memoryStatusUnsettled[state]
	return map[string]interface{}{
		"memory_id":     memory.ID,
		"rows":          rows,
		"tasks":         tasks,
		"consolidation": consolidation,
		"settled":       settled,
	}, nil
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
		},
		MatchExprs: []interface{}{},
	}
	result, err := s.docEngine.Search(ctx, request)
	if err != nil {
		return 0, err
	}
	return result.Total, nil
}
