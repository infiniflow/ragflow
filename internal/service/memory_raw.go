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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/entity"
	"ragflow/internal/permission"

	"gorm.io/gorm"
)

const (
	memoryRawInputRequestHash = "request_hash"
	memoryRawInputTurns       = "turns"
	memoryRawInputSourcePlan  = "source_plan"
)

type memoryRawChunkPlan struct {
	Index      int    `json:"index"`
	MessageID  int64  `json:"message_id,string"`
	DocumentID string `json:"document_id"`
}

type memoryRawSourcePlan struct {
	ParentMessageID        int64                `json:"parent_message_id,string"`
	ParentDocumentID       string               `json:"parent_document_id"`
	WriteTranscript        bool                 `json:"write_transcript"`
	WindowChars            int                  `json:"window_chars"`
	SplitHash              string               `json:"split_hash,omitempty"`
	ChunkCount             int                  `json:"chunk_count"`
	Chunks                 []memoryRawChunkPlan `json:"chunks"`
	ReferenceTime          string               `json:"reference_time"`
	OriginalConversationAt string               `json:"original_conversation_at,omitempty"`
	referenceAt            time.Time
}

type memoryRawWrite struct {
	Message MemoryMessage
	Plan    memoryRawSourcePlan
}

type memoryRawPlannedDocument struct {
	MessageID   int64
	DocumentID  string
	MessageType string
	Content     string
	Row         map[string]any
}

func freezeMemoryMessageReference(msg MemoryMessage) (MemoryMessage, time.Time) {
	clock := msg.lastTurnAt()
	if !clock.valid {
		if msg.anchorAt.IsZero() {
			msg.anchorAt = memoryNow()
		}
		clock = memoryConversationClock{at: msg.anchorAt, valid: true}
	}
	referenceAt := clock.at.In(time.Local)
	if !msg.anchorAt.IsZero() {
		msg.anchorAt = msg.anchorAt.In(time.Local)
	}
	return msg, referenceAt
}

func encodeMemoryTurnsForInput(turns []MemoryTurn) []map[string]any {
	encoded := make([]map[string]any, 0, len(turns))
	for _, turn := range turns {
		item := map[string]any{
			"user_input":      turn.UserInput,
			"agent_response":  turn.AgentResponse,
			"conversation_at": turn.CreatedAt,
		}
		if turn.OriginalConversationAt != "" {
			item["original_conversation_at"] = turn.OriginalConversationAt
		}
		if len(turn.Execution) > 0 {
			item["execution"] = turn.Execution
		}
		encoded = append(encoded, item)
	}
	return encoded
}

func decodeMemoryTurnsFromInput(value any) []MemoryTurn {
	var raw []map[string]any
	switch typed := value.(type) {
	case nil:
		return nil
	case []map[string]any:
		raw = typed
	case []any:
		raw = make([]map[string]any, 0, len(typed))
		for _, item := range typed {
			if turn, ok := item.(map[string]any); ok {
				raw = append(raw, turn)
			}
		}
	default:
		return nil
	}
	turns := make([]MemoryTurn, 0, len(raw))
	for _, item := range raw {
		turn := MemoryTurn{
			UserInput:              stringFromJSONMap(item, "user_input"),
			AgentResponse:          stringFromJSONMap(item, "agent_response"),
			CreatedAt:              stringFromJSONMap(item, "conversation_at"),
			OriginalConversationAt: stringFromJSONMap(item, "original_conversation_at"),
		}
		switch sections := item["execution"].(type) {
		case []MemoryExecutionSection:
			turn.Execution = sections
		case []any:
			for _, value := range sections {
				section, _ := value.(map[string]any)
				kind, _ := section["kind"].(string)
				text, _ := section["text"].(string)
				turn.Execution = append(turn.Execution, MemoryExecutionSection{Kind: kind, Text: text})
			}
			turn.Execution = normalizeMemoryTurnExecution(turn.Execution)
		}
		turns = append(turns, turn)
	}
	return turns
}

// buildMemoryRawTaskInput freezes the parent document, transcript split and
// reference time at acceptance. The worker later reconstructs every source
// document from this plan and fixed document ids.
func (s *MemoryMessageService) buildMemoryRawTaskInput(
	ctx context.Context, memoryID string, sourceID int64, msg MemoryMessage,
	requestHash string, writeTranscript bool, transcriptWindowChars int,
) (entity.JSONMap, memoryRawSourcePlan, error) {
	msg, referenceAt := freezeMemoryMessageReference(msg)
	rendered := renderMemoryRawContent(msg.turns())
	plan := memoryRawSourcePlan{
		ParentMessageID:  sourceID,
		ParentDocumentID: fmt.Sprintf("%s_%d", memoryID, sourceID),
		WriteTranscript:  writeTranscript,
		ReferenceTime:    referenceAt.Format(time.RFC3339Nano),
		referenceAt:      referenceAt,
	}
	if msg.OriginalConversationAt != "" {
		plan.OriginalConversationAt = msg.fallbackTime()
	}
	if writeTranscript {
		if transcriptWindowChars <= 0 {
			return nil, memoryRawSourcePlan{}, errors.New("memory: transcript window chars must be positive")
		}
		plan.WindowChars = transcriptWindowChars
		chunks := splitTranscriptChunks(rendered.Content, transcriptWindowChars)
		plan.ChunkCount = len(chunks)
		plan.SplitHash = transcriptSplitHash(chunks)
		used := map[int64]struct{}{sourceID: {}}
		for index := range chunks {
			messageID := generateUniqueMemoryMessageID(ctx, s.kvrocksClient, used)
			used[messageID] = struct{}{}
			plan.Chunks = append(plan.Chunks, memoryRawChunkPlan{
				Index:      index,
				MessageID:  messageID,
				DocumentID: fmt.Sprintf("%s_%d", memoryID, messageID),
			})
		}
	}
	input := entity.JSONMap{
		memoryRawInputRequestHash: requestHash,
		"user_id":                 msg.UserID,
		"agent_id":                msg.AgentID,
		"session_id":              msg.SessionID,
		memoryRawInputTurns:       encodeMemoryTurnsForInput(msg.turns()),
		memoryRawInputSourcePlan:  plan,
	}
	return input, plan, nil
}

// Include lengths so a boundary change cannot silently reassign a fixed ID.
func transcriptSplitHash(chunks []string) string {
	h := sha256.New()
	for _, chunk := range chunks {
		fmt.Fprintf(h, "%d:%s", len(chunk), chunk)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func generateUniqueMemoryMessageID(ctx context.Context, kv *kvrocks.Client, used map[int64]struct{}) int64 {
	for {
		id := generateRawMessageID(ctx, kv)
		if _, exists := used[id]; !exists && id > 0 {
			return id
		}
		if kv == nil {
			time.Sleep(time.Microsecond)
		}
	}
}

func decodeMemoryRawWrite(task *entity.MemoryTask) (*memoryRawWrite, error) {
	if task == nil {
		return nil, fmt.Errorf("%w: nil raw task", errPermanentMemoryTask)
	}
	var plan memoryRawSourcePlan
	data, err := json.Marshal(task.Input[memoryRawInputSourcePlan])
	if err != nil || json.Unmarshal(data, &plan) != nil {
		return nil, fmt.Errorf("%w: invalid source plan", errPermanentMemoryTask)
	}
	referenceAt, err := time.Parse(time.RFC3339Nano, plan.ReferenceTime)
	if err != nil {
		return nil, fmt.Errorf("%w: raw task %s has invalid reference time: %v", errPermanentMemoryTask, task.TaskID, err)
	}
	plan.referenceAt = referenceAt.In(time.Local)
	turns := decodeMemoryTurnsFromInput(task.Input[memoryRawInputTurns])
	if len(turns) == 0 {
		return nil, fmt.Errorf("%w: raw task %s has no turns", errPermanentMemoryTask, task.TaskID)
	}
	msg := MemoryMessage{
		UserID:    stringFromJSONMap(task.Input, "user_id"),
		AgentID:   stringFromJSONMap(task.Input, "agent_id"),
		SessionID: stringFromJSONMap(task.Input, "session_id"),
		Turns:     turns,
		anchorAt:  plan.referenceAt,
	}
	if msg.AgentID == "" {
		return nil, fmt.Errorf("%w: raw task %s has no agent_id", errPermanentMemoryTask, task.TaskID)
	}
	if err := plan.validate(task); err != nil {
		return nil, err
	}
	return &memoryRawWrite{Message: msg, Plan: plan}, nil
}

func (plan memoryRawSourcePlan) validate(task *entity.MemoryTask) error {
	if plan.ParentMessageID != task.SourceID || plan.ParentMessageID <= 0 {
		return fmt.Errorf("%w: raw task %s parent id does not match source", errPermanentMemoryTask, task.TaskID)
	}
	if plan.ParentDocumentID != fmt.Sprintf("%s_%d", task.MemoryID, task.SourceID) {
		return fmt.Errorf("%w: raw task %s parent document plan is inconsistent", errPermanentMemoryTask, task.TaskID)
	}
	if plan.WriteTranscript && plan.WindowChars <= 0 {
		return fmt.Errorf("%w: raw task %s has invalid transcript window", errPermanentMemoryTask, task.TaskID)
	}
	if !plan.WriteTranscript && (plan.ChunkCount != 0 || len(plan.Chunks) != 0) {
		return fmt.Errorf("%w: raw task %s plans chunks without transcript", errPermanentMemoryTask, task.TaskID)
	}
	if plan.ChunkCount != len(plan.Chunks) {
		return fmt.Errorf("%w: raw task %s chunk count does not match plan", errPermanentMemoryTask, task.TaskID)
	}
	used := map[int64]struct{}{plan.ParentMessageID: {}}
	for index, chunk := range plan.Chunks {
		if chunk.Index != index || chunk.MessageID <= 0 ||
			chunk.DocumentID != fmt.Sprintf("%s_%d", task.MemoryID, chunk.MessageID) {
			return fmt.Errorf("%w: raw task %s chunk %d plan is inconsistent", errPermanentMemoryTask, task.TaskID, index)
		}
		if _, exists := used[chunk.MessageID]; exists {
			return fmt.Errorf("%w: raw task %s uses duplicate message id %d", errPermanentMemoryTask, task.TaskID, chunk.MessageID)
		}
		used[chunk.MessageID] = struct{}{}
	}
	return nil
}

func (s *MemoryMessageService) plannedRawDocuments(
	memoryID string, write *memoryRawWrite,
) ([]memoryRawPlannedDocument, error) {
	referenceAt := write.Plan.referenceAt
	rendered := renderMemoryRawContent(write.Message.turns())
	meta, err := encodeMemoryRawMeta(rendered.Turns, referenceAt, write.Plan.OriginalConversationAt)
	if err != nil {
		return nil, fmt.Errorf("%w: encode raw turns: %v", errPermanentMemoryTask, err)
	}
	var chunks []string
	if write.Plan.WriteTranscript {
		chunks = splitTranscriptChunks(rendered.Content, write.Plan.WindowChars)
		if len(chunks) != write.Plan.ChunkCount || transcriptSplitHash(chunks) != write.Plan.SplitHash {
			return nil, fmt.Errorf("%w: raw task transcript split differs from plan (got %d chunks, expected %d)",
				errPermanentMemoryTask, len(chunks), write.Plan.ChunkCount)
		}
	}
	now := memoryReferenceTime(write.Message)
	validAt := now.Format(memoryTimeLayout)
	parent := buildRawMessageFromRendered(write.Plan.ParentMessageID, memoryID, write.Message, rendered, meta, validAt)
	documents := []memoryRawPlannedDocument{{
		MessageID:   write.Plan.ParentMessageID,
		DocumentID:  write.Plan.ParentDocumentID,
		MessageType: "raw",
		Content:     rendered.Content,
		Row:         parent,
	}}
	if write.Plan.WriteTranscript {

		for index, chunk := range chunks {
			planChunk := write.Plan.Chunks[index]
			row := map[string]any{
				"id":             planChunk.DocumentID,
				"message_id":     planChunk.MessageID,
				"message_type":   memoryTranscriptMessageType,
				"source_id":      write.Plan.ParentMessageID,
				"memory_id":      memoryID,
				"user_id":        write.Message.UserID,
				"agent_id":       write.Message.AgentID,
				"session_id":     write.Message.SessionID,
				"content":        chunk,
				"valid_at":       validAt,
				"mentioned_at":   validAt,
				"invalid_at":     nil,
				"forget_at":      nil,
				"status":         true,
				"valid_at_flt":   float64(now.Unix()),
				"invalid_at_flt": float64(memoryOpenEndEpochSeconds),
			}
			documents = append(documents, memoryRawPlannedDocument{
				MessageID:   planChunk.MessageID,
				DocumentID:  planChunk.DocumentID,
				MessageType: memoryTranscriptMessageType,
				Content:     chunk,
				Row:         row,
			})
		}
	}

	return documents, nil
}

func buildRawMessageFromRendered(rawMessageID int64, memoryID string, msg MemoryMessage, rendered memoryRenderedRaw, meta, validAt string) map[string]any {
	row := map[string]any{
		"id":             fmt.Sprintf("%s_%d", memoryID, rawMessageID),
		"message_id":     rawMessageID,
		"message_type":   "raw",
		"source_id":      0,
		"memory_id":      memoryID,
		"user_id":        msg.UserID,
		"agent_id":       msg.AgentID,
		"session_id":     msg.SessionID,
		"content":        rendered.Content,
		"valid_at":       validAt,
		"mentioned_at":   validAt,
		"invalid_at":     nil,
		"forget_at":      nil,
		"status":         true,
		"valid_at_flt":   float64(memoryReferenceTime(msg).Unix()),
		"invalid_at_flt": float64(memoryOpenEndEpochSeconds),
	}
	if meta != "" {
		row["meta"] = meta
	}
	return row
}

func (s *MemoryMessageService) resumeRawMemoryTask(ctx context.Context, task *entity.MemoryTask, leaseOwner string) error {
	write, err := decodeMemoryRawWrite(task)
	if err != nil {
		return err
	}
	if err := memoryTaskContextError(ctx); err != nil {
		return err
	}
	mem, err := s.memories.getMemoryConfig(ctx, task.MemoryID)
	if err != nil {
		return classifyMemoryTaskDependencyError(err)
	}
	ctx = permission.WithIdentity(ctx, mem.UserID, mem.TenantID)
	documents, err := s.plannedRawDocuments(task.MemoryID, write)
	if err != nil {
		return err
	}
	for _, batch := range [][]memoryRawPlannedDocument{documents[:1], documents[1:]} {
		missing, err := s.missingRawDocuments(ctx, mem.TenantID, task.MemoryID, batch)
		if err != nil {
			return err
		}
		if len(missing) == 0 {
			continue
		}
		if err := memoryTaskContextError(ctx); err != nil {
			return err
		}
		if err := s.saveMessages(ctx, mem, missing); err != nil {
			return classifyMemoryTaskDependencyError(err)
		}
		remaining, err := s.missingRawDocuments(ctx, mem.TenantID, task.MemoryID, batch)
		if err != nil {
			return err
		}
		if len(remaining) > 0 {
			return fmt.Errorf("memory raw: planned document %s is not readable after write", remaining[0]["id"])
		}
	}
	return s.handoffRawMemoryTask(ctx, task, leaseOwner)
}

func (s *MemoryMessageService) missingRawDocuments(ctx context.Context, tenantID, memoryID string, batch []memoryRawPlannedDocument) ([]map[string]any, error) {
	var missing []map[string]any
	for _, document := range batch {
		if err := memoryTaskContextError(ctx); err != nil {
			return nil, err
		}
		existing, err := s.memories.getMemoryDocument(ctx, tenantID, memoryID, document.MessageID)
		if err != nil {
			return nil, fmt.Errorf("memory raw: read planned document %s: %w", document.DocumentID, err)
		}
		if existing == nil {
			missing = append(missing, document.Row)
			continue
		}
		if err := verifyExistingRawDocument(existing, document); err != nil {
			return nil, err
		}
	}
	return missing, nil
}

func verifyExistingRawDocument(row map[string]any, expected memoryRawPlannedDocument) error {
	if memoryInt64Param(row["source_id"]) != memoryInt64Param(expected.Row["source_id"]) {
		return fmt.Errorf("%w: wrong parent for %s", errPermanentMemoryTask, expected.DocumentID)
	}
	if memoryStringParam(row["message_type"]) != expected.MessageType {
		return fmt.Errorf("%w: planned document %s type mismatch", errPermanentMemoryTask, expected.DocumentID)
	}
	if memoryStringParam(row["content"]) != expected.Content {
		return fmt.Errorf("%w: planned document %s content does not match the frozen plan", errPermanentMemoryTask, expected.DocumentID)
	}
	if !memoryDocumentVisible(row) {
		return fmt.Errorf("%w: planned document %s is disabled or forgotten", errPermanentMemoryTask, expected.DocumentID)
	}
	if expected.MessageType == "raw" {
		if _, _, err := decodeMemoryRawTurns(expected.Content, memoryRawMetaString(row["meta"])); err != nil {
			return fmt.Errorf("%w: planned raw document %s metadata is invalid: %v", errPermanentMemoryTask, expected.DocumentID, err)
		}
	} else if meta := memoryRawMetaString(row["meta"]); strings.Contains(meta, `"turns"`) {
		return fmt.Errorf("%w: planned transcript document %s must not carry turn metadata", errPermanentMemoryTask, expected.DocumentID)
	}
	return nil
}

func memoryDocumentVisible(row map[string]any) bool {
	if row == nil {
		return false
	}
	status := memoryStringParam(row["status"])
	if status != "1" && !strings.EqualFold(status, "true") {
		return false
	}
	forgetAt := row["forget_at"]
	if forgetAt == nil {
		return true
	}
	switch typed := forgetAt.(type) {
	case string:
		return strings.TrimSpace(typed) == ""
	default:
		return false
	}
}

func memoryRawMetaString(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case []byte:
		return string(typed)
	case json.RawMessage:
		return string(typed)
	default:
		data, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		return string(data)
	}
}

func memoryExtractionTaskID(rawTaskID string) string {
	sum := sha256.Sum256([]byte("memory-extract-v1|" + rawTaskID))
	return hex.EncodeToString(sum[:])[:32]
}

func (s *MemoryMessageService) handoffRawMemoryTask(ctx context.Context, task *entity.MemoryTask, owner string) error {
	return s.withOwnedMemoryWork(ctx, task, owner, func(tx *gorm.DB, memory *entity.Memory, current *entity.MemoryTask) (string, error) {
		if memory == nil {
			return "", fmt.Errorf("%w: memory %s was deleted before raw handoff", errPermanentMemoryTask, task.MemoryID)
		}
		if current.Kind != entity.MemoryTaskKindRaw || current.State != entity.MemoryTaskStatePreparing {
			return "", dao.ErrMemoryTaskLeaseLost
		}
		now := memoryNow()
		ok, err := s.memoryTaskDAO.Complete(ctx, tx, current, owner, "Raw message saved successfully.", now)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", dao.ErrMemoryTaskLeaseLost
		}
		if memory.MemoryType&dao.MemoryTypeFacts == 0 && !dao.MemoryTypeNeedsFactsBackfill(memory.MemoryType) {
			return "", nil
		}
		extractTaskID := memoryExtractionTaskID(task.TaskID)
		taskRow, memoryTask := newMemoryTaskPair(extractTaskID, task.MemoryID, task.SourceID, now)
		if err := s.memoryTaskDAO.CreateWithTask(ctx, tx, taskRow, memoryTask); err != nil {
			return "", fmt.Errorf("memory: create extraction task for raw %s: %w", task.TaskID, err)
		}
		return extractTaskID, nil
	})
}

func newMemoryTaskPair(taskID, memoryID string, sourceID int64, now time.Time) (*entity.Task, *entity.MemoryTask) {
	progressMsg := ""
	digest := fmt.Sprintf("%d", sourceID)
	task := &entity.Task{
		ID:          taskID,
		DocID:       memoryID,
		TaskType:    common.TaskTypeMemory,
		Progress:    0,
		ProgressMsg: &progressMsg,
		BeginAt:     &now,
		Digest:      &digest,
	}
	memoryTask := &entity.MemoryTask{
		TaskID:    taskID,
		MemoryID:  memoryID,
		Kind:      entity.MemoryTaskKindExtract,
		SourceID:  sourceID,
		Input:     entity.JSONMap{"memory_id": memoryID, "source_id": sourceID},
		State:     entity.MemoryTaskStatePending,
		LastError: "",
	}
	return task, memoryTask
}

// readRawMemoryMessage reads a parent raw row by exact source id and restores
// the batch for Facts. The raw module owns storage fields and turn decoding;
// Facts never reads the temporary raw task input.
func (s *MemoryService) readRawMemoryMessage(ctx context.Context, tenantID, memoryID string, sourceID int64) (MemoryMessage, error) {
	row, err := s.getMemoryDocument(ctx, tenantID, memoryID, sourceID)
	if err != nil {
		return MemoryMessage{}, err
	}
	if row == nil {
		return MemoryMessage{}, fmt.Errorf("%w: raw source %d for memory %s is missing", errPermanentMemoryTask, sourceID, memoryID)
	}
	if rawType := memoryStringParam(row["message_type"]); rawType != "raw" {
		return MemoryMessage{}, fmt.Errorf("%w: source %d for memory %s is %q, not raw", errPermanentMemoryTask, sourceID, memoryID, rawType)
	}
	if !memoryDocumentVisible(row) {
		return MemoryMessage{}, fmt.Errorf("%w: raw source %d for memory %s is disabled or forgotten", errPermanentMemoryTask, sourceID, memoryID)
	}
	if source := row["source_id"]; source != nil {
		if value := memoryInt64Param(source); value != 0 {
			return MemoryMessage{}, fmt.Errorf("%w: raw source %d for memory %s has source_id %d", errPermanentMemoryTask, sourceID, memoryID, value)
		}
	}
	content := memoryStringParam(row["content"])
	turns, reference, err := decodeMemoryRawTurns(content, memoryRawMetaString(row["meta"]))
	if err != nil {
		return MemoryMessage{}, fmt.Errorf("%w: raw source %d for memory %s: %w", errPermanentMemoryTask, sourceID, memoryID, err)
	}
	msg := MemoryMessage{
		UserID:    memoryStringParam(row["user_id"]),
		AgentID:   memoryStringParam(row["agent_id"]),
		SessionID: memoryStringParam(row["session_id"]),
		Turns:     turns,
	}
	if msg.AgentID == "" {
		return MemoryMessage{}, fmt.Errorf("%w: raw source %d for memory %s has no agent_id", errPermanentMemoryTask, sourceID, memoryID)
	}
	if clock := msg.lastTurnAt(); clock.valid {
		msg.CreatedAt = clock.at.In(time.Local).Format(memoryTimeLayout)
		msg.OriginalConversationAt = clock.original
	} else {
		msg.anchorAt = reference.at.In(time.Local)
		msg.OriginalConversationAt = reference.original
	}
	return msg, nil
}
