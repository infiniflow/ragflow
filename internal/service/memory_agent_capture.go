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
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	"ragflow/internal/memoryagent"
	"ragflow/internal/permission"
)

type storedRawCapture struct {
	MemoryMessage
	VectorSize int `json:"vector_size"`
}

func memoryCaptureHash(value any) string {
	encoded, _ := json.Marshal(value)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func memoryRawSourceID(memoryID string, rawID int64) string {
	return fmt.Sprintf("%s_%d", memoryID, rawID)
}

func newMemoryRawID() (int64, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return 0, err
	}
	// Fallback only for callers without kvrocks (tests). Keep it in the 31-bit
	// range so pre-bigint Infinity tables remain writable; production uses the
	// shared kvrocks auto-increment generator.
	return int64(binary.BigEndian.Uint32(buf[:4])&0x7ffffffe) + 1, nil
}

func supportsModelIndependentRaw(docEngine engine.DocEngine) bool {
	if docEngine == nil {
		return false
	}
	switch engine.Type(docEngine) {
	case engine.EngineElasticsearch, engine.EngineOpenSearch, engine.EngineInfinity:
		return true
	}
	return false
}

func mapMemoryWriteAccessError(err error) *memoryagent.Error {
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, permission.ErrResourceNotFound) {
		return memoryagent.NotFound()
	}
	if errors.Is(err, permission.ErrUnauthenticated) {
		return memoryagent.AccessDenied("Authentication required.")
	}
	return memoryagent.AccessDenied("Write access is required.")
}

func mapMemoryReadAccessError(err error) *memoryagent.Error {
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, permission.ErrResourceNotFound) ||
		errors.Is(err, permission.ErrPermissionDenied) || errors.Is(err, permission.ErrMembershipNotFound) {
		return memoryagent.NotFound()
	}
	if errors.Is(err, permission.ErrUnauthenticated) {
		return memoryagent.AccessDenied("Authentication required.")
	}
	return memoryagent.NewError(memoryagent.ErrUnavailable, "Failed to load memory configuration.", true)
}

func captureMemoryMessage(req *memoryagent.CaptureRequest, host, userID, idempotencyKey string, op *entity.MemoryCaptureOperation) MemoryMessage {
	msg := MemoryMessage{
		Origin:    memoryagent.OriginHook,
		Host:      host,
		UserID:    userID,
		AgentID:   req.AgentID,
		SessionID: req.SessionID,
	}
	for _, t := range req.Messages {
		local, original, _ := memoryagent.NormalizeConversationAt(t.ConversationAt)
		msg.Turns = append(msg.Turns, MemoryTurn{
			UserInput:              t.UserInput,
			AgentResponse:          t.AgentResponse,
			Progress:               t.Progress,
			CreatedAt:              local,
			OriginalConversationAt: original,
			Execution:              t.Execution,
			ExecutionOmitted:       t.ExecutionOmitted,
			Attachments:            t.Attachments,
			TurnStatus:             t.TurnStatus,
		})
	}
	if op != nil {
		msg.UserID = op.UserID
		msg.AgentID = op.AgentID
		msg.SessionID = op.SessionID
		if op.ValidAt != "" {
			if local, original, err := memoryagent.NormalizeConversationAt(op.ValidAt); err == nil {
				msg.CreatedAt = local
				msg.OriginalConversationAt = original
			}
		}
	}
	if clock := msg.lastTurnAt(); clock.valid {
		msg.CreatedAt = clock.at.In(time.Local).Format(memoryTimeLayout)
		msg.OriginalConversationAt = clock.original
	}
	return msg
}

// SaveAgentCapture persists one hook capture batch. No model call happens on
// this path: the Raw document and its durable visibility record come first,
// while embedding and Facts extraction run asynchronously.
func (s *MemoryService) SaveAgentCapture(ctx context.Context, memoryID string, req *memoryagent.CaptureRequest) (*memoryagent.CaptureReceipt, *memoryagent.Error) {
	if err := memoryagent.ValidateCaptureRequest(req); err != nil {
		return nil, err
	}
	mem, err := s.memoryWithAccess(ctx, memoryID, permission.OperationUpdate)
	if err != nil {
		return nil, mapMemoryWriteAccessError(err)
	}
	if s.docEngine == nil || s.db == nil {
		return nil, memoryagent.NewError(memoryagent.ErrUnavailable, "Memory storage is unavailable.", true)
	}
	if !supportsModelIndependentRaw(s.docEngine) {
		return nil, memoryagent.NewError(memoryagent.ErrUnavailable, "This engine does not support asynchronous raw embedding.", false)
	}
	host := memoryagent.OriginUnknown
	if strings.TrimSpace(req.Host) != "" {
		canonical, hostErr := memoryagent.NormalizeHost(req.Host)
		if hostErr != nil {
			return nil, hostErr
		}
		host = canonical
	}
	key := strings.TrimSpace(req.IdempotencyKey)
	keyed := key != ""
	if keyed {
		if err := memoryagent.ValidateOperationKey(key); err != nil {
			return nil, err
		}
	} else {
		key = common.GenerateUUID()
	}
	principal := permission.UserIDFromContext(ctx)
	if strings.TrimSpace(principal) == "" {
		return nil, memoryagent.AccessDenied("Authentication required.")
	}
	canonical := *req
	canonical.IdempotencyKey = ""
	canonical.Host = host
	if strings.TrimSpace(canonical.UserID) == "" {
		canonical.UserID = principal
	} else if strings.TrimSpace(canonical.UserID) != principal {
		return nil, memoryagent.AccessDenied("user_id must match the authenticated principal.")
	}
	redactedMessages := make([]memoryagent.Turn, len(canonical.Messages))
	for i := range canonical.Messages {
		redactedMessages[i] = memoryagent.RedactTurn(canonical.Messages[i])
	}
	canonical.Messages = redactedMessages
	payloadHash := memoryCaptureHash(canonical)
	rawID := int64(0)
	if s.kvrocksClient != nil {
		rawID = s.kvrocksClient.GenerateAutoIncrementID(ctx, "id_generator", "memory", 1, nil)
	}
	if rawID <= 0 {
		var idErr error
		rawID, idErr = newMemoryRawID()
		if idErr != nil {
			return nil, memoryagent.NewError(memoryagent.ErrUnavailable, "Failed to reserve a raw ID.", true)
		}
	}
	op := entity.MemoryCaptureOperation{
		ID:          memoryCaptureHash([]string{mem.TenantID, memoryID, principal, key}),
		MemoryID:    memoryID,
		TenantID:    mem.TenantID,
		PrincipalID: principal,
		PayloadHash: payloadHash,
		RawID:       rawID,
		UserID:      canonical.UserID,
		AgentID:     canonical.AgentID,
		SessionID:   canonical.SessionID,
		Host:        host,
		Origin:      memoryagent.OriginHook,
		State:       "reserved",
	}
	probe := captureMemoryMessage(&canonical, host, canonical.UserID, key, &op)
	if clock := probe.lastTurnAt(); clock.valid {
		op.ValidAt = clock.at.In(time.Local).Format(memoryTimeLayout)
	} else {
		op.ValidAt = memoryNow().Format(time.RFC3339Nano)
	}
	if e := checkCaptureReadBudget(op.RawID, probe); e != nil {
		return nil, e
	}
	vectorSize, sizeErr := s.resolveRawVectorSize(ctx, mem)
	if sizeErr != nil {
		return nil, memoryagent.NewError(memoryagent.ErrUnavailable, sizeErr.Error(), false)
	}
	insert := s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&op)
	if insert.Error != nil {
		return nil, memoryagent.NewError(memoryagent.ErrUnavailable, "Failed to reserve the capture operation.", true)
	}
	wasExisting := insert.RowsAffected == 0
	var taskID string
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", op.ID).Take(&op).Error; err != nil {
			return err
		}
		if op.State == "forgotten" {
			return memoryagent.NotFound()
		}
		if op.PayloadHash != payloadHash {
			return memoryagent.NewError(memoryagent.ErrIdempotency, "The operation key was already used for a different payload.", false)
		}
		msg := captureMemoryMessage(&canonical, host, canonical.UserID, key, &op)
		id, err := s.completeCaptureWrite(ctx, tx, mem, &op, &msg, vectorSize)
		if err != nil {
			return err
		}
		taskID = id
		return nil
	})
	if err != nil {
		common.Warn(fmt.Sprintf("memory: capture completion failed: %v", err))
		var ae *memoryagent.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, memoryagent.NewError(memoryagent.ErrOutcomeUnknown, "The capture outcome is unknown; verify the original operation before retrying.", keyed)
	}
	if taskID != "" {
		svc := NewMemoryMessageService(s)
		if publishErr := publishMemoryTaskWakeup(ctx, svc.taskPublisher, svc.tierResolver, mem.TenantID, taskID); publishErr != nil {
			common.Warn(fmt.Sprintf("memory: capture task wake-up failed; reconciler will retry: %v", publishErr))
		}
	}
	return &memoryagent.CaptureReceipt{
		ID:           strconv.FormatInt(op.RawID, 10),
		Type:         memoryagent.RecordTypeRaw,
		Origin:       memoryagent.OriginHook,
		Status:       "saved",
		Deduplicated: wasExisting,
	}, nil
}

func checkCaptureReadBudget(rawID int64, msg MemoryMessage) *memoryagent.Error {
	record := memoryagent.Record{
		ID: strconv.FormatInt(rawID, 10), Type: memoryagent.RecordTypeRaw,
		Origin: memoryagent.OriginHook, Content: renderTranscript(msg.turns()), ValidAt: msg.CreatedAt,
	}
	b, _ := json.Marshal(record)
	httpBody, _ := json.Marshal(map[string]any{"code": 0, "message": "success", "data": record})
	mcpBody, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": strings.Repeat("9", 128), "result": map[string]any{"structuredContent": json.RawMessage(b), "content": []map[string]any{{"type": "text", "text": string(b)}}}})
	if e := memoryagent.CheckResponseSize(httpBody, 0); e != nil {
		return e
	}
	return memoryagent.CheckResponseSize(mcpBody, 0)
}

func (s *MemoryService) completeCaptureWrite(ctx context.Context, tx *gorm.DB, mem *entity.Memory, op *entity.MemoryCaptureOperation, msg *MemoryMessage, vectorSize int) (string, error) {
	var locked entity.Memory
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", mem.ID).Take(&locked).Error; err != nil {
		return "", err
	}
	sourceID := memoryRawSourceID(mem.ID, op.RawID)
	var source entity.MemoryRawSource
	lookupErr := tx.Where("id = ?", sourceID).Take(&source).Error
	if lookupErr != nil && !errors.Is(lookupErr, gorm.ErrRecordNotFound) {
		return "", lookupErr
	}
	if lookupErr == nil && (source.Forgotten || !source.Visible) {
		return "", memoryagent.NotFound()
	}
	row, getErr := s.docEngine.GetChunk(ctx, MemoryIndexName(mem.TenantID), sourceID, []string{mem.ID})
	if getErr != nil && !isMessageDocumentNotFound(getErr) {
		return "", getErr
	}
	missing := getErr != nil || row == nil || isMessageDocumentNotFound(getErr)
	if missing {
		if op.State == "saved" {
			return "", memoryagent.NotFound()
		}
		if msg == nil {
			return "", gorm.ErrRecordNotFound
		}
		if vectorSize <= 0 {
			return "", gorm.ErrRecordNotFound
		}
		doc := buildCapturedRawMessage(op.RawID, mem.ID, *msg, vectorSize)
		doc["raw_input_json"] = string(mustJSON(storedRawCapture{MemoryMessage: *msg, VectorSize: vectorSize}))
		if err := s.docEngine.CreateChunkStore(ctx, MemoryIndexName(mem.TenantID), mem.ID, vectorSize, "", ""); err != nil {
			return "", err
		}
		if _, err := s.docEngine.InsertChunks(ctx, []map[string]any{doc}, MemoryIndexName(mem.TenantID), mem.ID, ""); err != nil {
			return "", err
		}
		row, getErr = s.docEngine.GetChunk(ctx, MemoryIndexName(mem.TenantID), sourceID, []string{mem.ID})
		if getErr != nil {
			return "", getErr
		}
	}
	doc, ok := row.(map[string]any)
	if !ok || doc == nil || memoryAgentRowVisible(doc) == false {
		return "", memoryagent.NotFound()
	}
	if memoryStringParam(doc["memory_id"]) != "" && memoryStringParam(doc["memory_id"]) != mem.ID {
		return "", memoryagent.NotFound()
	}
	if msg == nil {
		var stored storedRawCapture
		if err := json.Unmarshal([]byte(memoryStringParam(doc["raw_input_json"])), &stored); err != nil {
			return "", fmt.Errorf("%w: decode stored raw input: %v", errPermanentMemoryTask, err)
		}
		msg = &stored.MemoryMessage
	}
	if op.State == "saved" {
		return "", nil
	}
	var taskID string
	if errors.Is(lookupErr, gorm.ErrRecordNotFound) {
		source = entity.MemoryRawSource{
			ID: sourceID, MemoryID: mem.ID, RawID: op.RawID, Version: 1,
			Visible: true, Forgotten: false, VectorReady: false,
			Host: op.Host, UserID: op.UserID, AgentID: op.AgentID, SessionID: op.SessionID,
		}
		if err := tx.Create(&source).Error; err != nil {
			return "", err
		}
		if len(resolveMemoryCompileKinds(getMemoryTypes(&locked))) > 0 {
			task, memoryTask := buildMemoryTaskRecords(op.RawID, mem.ID, *msg)
			memoryTask.State = entity.MemoryTaskStatePending
			memoryTask.LeaseOwner = ""
			memoryTask.LeaseExpiresAt = nil
			memoryTask.Input[memorySourcePreparationKey] = false
			memoryTask.Input["raw_source"] = true
			memoryTask.Input["source_version"] = 1
			memoryTask.Input["origin"] = memoryagent.OriginHook
			memoryTask.Input["host"] = op.Host
			if err := tx.Create(task).Error; err != nil {
				return "", err
			}
			if err := tx.Create(memoryTask).Error; err != nil {
				return "", err
			}
			taskID = memoryTask.TaskID
		}
	}
	if err := tx.Model(&entity.MemoryCaptureOperation{}).Where("id = ?", op.ID).Updates(map[string]any{"state": "saved", "next_check_at": nil}).Error; err != nil {
		return "", err
	}
	return taskID, nil
}

func buildCapturedRawMessage(rawID int64, memoryID string, msg MemoryMessage, vectorSize int) map[string]any {
	clock := msg.lastTurnAt()
	anchor := memoryNow()
	if clock.valid {
		anchor = clock.at
	}
	validAt := msg.CreatedAt
	if validAt == "" {
		validAt = anchor.Format(memoryTimeLayout)
	}
	return map[string]any{
		"id":             fmt.Sprintf("%s_%d", memoryID, rawID),
		"doc_id":         memoryID,
		"host":           msg.Host,
		"message_id":     rawID,
		"message_type":   "raw",
		"origin":         memoryagent.OriginHook,
		"source_id":      0,
		"memory_id":      memoryID,
		"user_id":        msg.UserID,
		"agent_id":       msg.AgentID,
		"session_id":     msg.SessionID,
		"content":        renderTranscript(msg.turns()),
		"valid_at":       validAt,
		"mentioned_at":   validAt,
		"invalid_at":     nil,
		"forget_at":      nil,
		"status":         true,
		"valid_at_flt":   float64(anchor.Unix()),
		"invalid_at_flt": float64(memoryOpenEndEpochSeconds),
	}
}

func mustJSON(value any) []byte {
	encoded, _ := json.Marshal(value)
	return encoded
}

func getMemoryTypes(mem *entity.Memory) []string { return dao.GetMemoryTypeHuman(mem.MemoryType) }

// ReconcileRawWrites completes capture reservations whose Raw document is
// already durable. It never reconstructs missing text from an operation record.
func (s *MemoryService) ReconcileRawWrites(ctx context.Context, limit int) error {
	if s == nil || s.db == nil || s.docEngine == nil {
		return nil
	}
	if !s.db.Migrator().HasTable(&entity.MemoryCaptureOperation{}) {
		return nil
	}
	var ops []entity.MemoryCaptureOperation
	if err := s.db.WithContext(ctx).
		Where("state = ? AND (next_check_at IS NULL OR next_check_at <= ?)", "reserved", memoryNow()).
		Order("CASE WHEN next_check_at IS NULL THEN 0 ELSE 1 END, next_check_at, id").Limit(limit).Find(&ops).Error; err != nil {
		return err
	}
	var allErr error
	for _, op := range ops {
		err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", op.ID).Take(&op).Error; err != nil {
				return err
			}
			if op.State != "reserved" {
				return nil
			}
			var mem entity.Memory
			if err := tx.Where("id = ?", op.MemoryID).Take(&mem).Error; err != nil {
				return err
			}
			_, err := s.completeCaptureWrite(ctx, tx, &mem, &op, nil, 0)
			return err
		})
		if err == nil {
			continue
		}
		if ctx.Err() != nil {
			return errors.Join(allErr, ctx.Err())
		}
		retry := memoryNow().Add(30 * time.Second)
		updateErr := s.db.WithContext(ctx).Model(&entity.MemoryCaptureOperation{}).
			Where("id = ? AND state = ?", op.ID, "reserved").Update("next_check_at", retry).Error
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			allErr = errors.Join(allErr, err)
		}
		allErr = errors.Join(allErr, updateErr)
	}
	return allErr
}

// transitionRawSource makes withdrawal authoritative before changing the
// search projection and advances the current source visibility/version.
func (s *MemoryService) transitionRawSource(ctx context.Context, mem *entity.Memory, rawID int64, visible, forgotten bool) error {
	if s == nil || s.db == nil {
		return nil
	}
	if !s.db.Migrator().HasTable(&entity.MemoryRawSource{}) {
		return nil
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if forgotten {
			if err := tx.Model(&entity.MemoryCaptureOperation{}).Where("memory_id = ? AND raw_id = ?", mem.ID, rawID).Update("state", "forgotten").Error; err != nil {
				return err
			}
		}
		var locked entity.Memory
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", mem.ID).Take(&locked).Error; err != nil {
			return err
		}
		var source entity.MemoryRawSource
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", memoryRawSourceID(mem.ID, rawID)).Take(&source).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if source.Forgotten {
			if visible {
				return fmt.Errorf("raw source is forgotten")
			}
			return nil
		}
		if source.Visible == visible && !forgotten {
			return nil
		}
		source.Visible = visible
		source.Forgotten = forgotten
		source.Version++
		return tx.Save(&source).Error
	})
}

func (s *MemoryService) rawSourceReadable(ctx context.Context, memoryID string, rawID int64) (bool, error) {
	if s == nil || s.db == nil || !s.db.Migrator().HasTable(&entity.MemoryRawSource{}) {
		return true, nil
	}
	var source entity.MemoryRawSource
	err := s.db.WithContext(ctx).Where("id = ?", memoryRawSourceID(memoryID, rawID)).Take(&source).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return source.Visible && !source.Forgotten, nil
}

func (s *MemoryMessageService) rawTaskSourceValid(ctx context.Context, task *entity.MemoryTask) error {
	raw, _ := task.Input["raw_source"].(bool)
	if !raw {
		return nil
	}
	if s == nil || s.memories == nil || s.memories.db == nil || !s.memories.db.Migrator().HasTable(&entity.MemoryRawSource{}) {
		return fmt.Errorf("%w: raw source ledger is unavailable", errPermanentMemoryTask)
	}
	var source entity.MemoryRawSource
	err := s.memories.db.WithContext(ctx).Where("id = ?", memoryRawSourceID(task.MemoryID, task.SourceID)).Take(&source).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("%w: raw source %d not found", errPermanentMemoryTask, task.SourceID)
	}
	if err != nil {
		return err
	}
	version := int64(memoryFloatParam(task.Input["source_version"], 0))
	if source.Forgotten || !source.Visible || version <= 0 || source.Version != version {
		return fmt.Errorf("%w: Raw source is withdrawn or superseded", errPermanentMemoryTask)
	}
	return nil
}

func (s *MemoryMessageService) loadRawTaskInput(ctx context.Context, task *entity.MemoryTask) (MemoryMessage, error) {
	if err := s.rawTaskSourceValid(ctx, task); err != nil {
		return MemoryMessage{}, err
	}
	var mem entity.Memory
	if err := s.memories.db.WithContext(ctx).Where("id = ?", task.MemoryID).Take(&mem).Error; err != nil {
		return MemoryMessage{}, err
	}
	row, err := s.memories.docEngine.GetChunk(ctx, MemoryIndexName(mem.TenantID), memoryRawSourceID(mem.ID, task.SourceID), []string{mem.ID})
	if err != nil {
		if isMessageDocumentNotFound(err) {
			return MemoryMessage{}, fmt.Errorf("%w: Raw source not found", errPermanentMemoryTask)
		}
		return MemoryMessage{}, err
	}
	doc, ok := row.(map[string]any)
	if !ok || !memoryAgentRowVisible(doc) {
		return MemoryMessage{}, fmt.Errorf("%w: Raw source not found", errPermanentMemoryTask)
	}
	var stored storedRawCapture
	if err := json.Unmarshal([]byte(memoryStringParam(doc["raw_input_json"])), &stored); err != nil {
		return MemoryMessage{}, fmt.Errorf("%w: decode Raw source: %v", errPermanentMemoryTask, err)
	}
	msg := stored.MemoryMessage
	msg.Origin = memoryagent.OriginHook
	return msg, nil
}

// memoryAgentRowVisible reports whether a stored memory row is active and not
// forgotten/disabled.
func memoryAgentRowVisible(row map[string]any) bool {
	if row == nil {
		return false
	}
	if row["forget_at"] != nil {
		if s := strings.TrimSpace(memoryStringParam(row["forget_at"])); s != "" {
			return false
		}
	}
	status := row["status"]
	switch v := status.(type) {
	case bool:
		return v
	case string:
		return v == "1" || strings.EqualFold(v, "true")
	default:
		return memoryFloatParam(status, 0) != 0
	}
}
