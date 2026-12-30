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
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/permission"

	"gorm.io/gorm"
)

// MemoryMessage is the message payload used to queue memory persistence:
//
//	{
//	  "user_id":        str,
//	  "agent_id":       str,
//	  "session_id":     str,
//	  "user_input":     str,
//	  "agent_response": str,
//	}
type MemoryMessage struct {
	UserID        string
	AgentID       string
	SessionID     string
	UserInput     string
	AgentResponse string
	// CreatedAt is the server-local time. OriginalConversationAt preserves a
	// supplied RFC3339 timestamp for extraction.
	CreatedAt              string
	OriginalConversationAt string
	// Turns carries a whole session in one task: every turn with its own time, so
	// extraction sees the session the way hindsight's retain batch does instead of
	// one isolated exchange at a time. When empty the single UserInput/AgentResponse
	// pair above is the batch of one.
	Turns []MemoryTurn
	// anchorAt keeps the exact reference time for a live write or a task
	// carrying a server-local timestamp without an offset.
	anchorAt time.Time
}

// MemoryTurn is one exchange inside a batched session submission. Its CreatedAt
// is the turn's own clock, which is what the extractor anchors relative dates to.
type MemoryTurn struct {
	UserInput              string
	AgentResponse          string
	CreatedAt              string
	OriginalConversationAt string
	// Execution is the optional, already sanitized execution context carried
	// into the raw row's sixth meta column. Ordinary API callers need not set it.
	Execution []MemoryExecutionSection
}

// MemoryExecutionSection carries cleaned text in the order emitted by the host.
type MemoryExecutionSection struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// turns returns the message as a list of turns, so callers that predate batching
// keep working without a second code path.
func (m MemoryMessage) turns() []MemoryTurn {
	if len(m.Turns) > 0 {
		return m.Turns
	}
	if m.UserInput == "" && m.AgentResponse == "" {
		return nil
	}
	return []MemoryTurn{{
		UserInput: m.UserInput, AgentResponse: m.AgentResponse,
		CreatedAt: m.CreatedAt, OriginalConversationAt: m.OriginalConversationAt,
	}}
}

type memoryConversationClock struct {
	at       time.Time
	original string
	valid    bool
}

func parseMemoryConversationClock(local, original string) memoryConversationClock {
	if original != "" {
		if at, err := time.Parse(time.RFC3339Nano, original); err == nil && isValidMemoryTime(at) && isValidMemoryTime(at.In(time.Local)) {
			return memoryConversationClock{at: at, original: original, valid: true}
		}
	}
	at, err := time.ParseInLocation(memoryTimeLayout, local, time.Local)
	return memoryConversationClock{at: at, valid: err == nil && isValidMemoryTime(at)}
}

func (m MemoryMessage) latestTimedTurn() memoryConversationClock {
	var last memoryConversationClock
	for _, turn := range m.Turns {
		clock := parseMemoryConversationClock(turn.CreatedAt, turn.OriginalConversationAt)
		if clock.valid && (!last.valid || clock.at.After(last.at)) {
			last = clock
		}
	}
	return last
}

// Only a batch without timed turns uses the request's explicit time.
func (m MemoryMessage) fallbackTime() string {
	if m.OriginalConversationAt == "" && m.CreatedAt == "" || m.latestTimedTurn().valid {
		return ""
	}
	if m.OriginalConversationAt != "" {
		return m.OriginalConversationAt
	}
	return m.CreatedAt
}

func (m MemoryMessage) lastTurnAt() memoryConversationClock {
	last := m.latestTimedTurn()
	if last.valid {
		return last
	}
	if m.OriginalConversationAt == "" && !m.anchorAt.IsZero() {
		return memoryConversationClock{at: m.anchorAt, valid: true}
	}
	return parseMemoryConversationClock(m.CreatedAt, m.OriginalConversationAt)
}

func toComponentTranscriptTurns(turns []MemoryTurn) []component.MemoryTranscriptTurn {
	out := make([]component.MemoryTranscriptTurn, 0, len(turns))
	for _, turn := range turns {
		out = append(out, component.MemoryTranscriptTurn{
			UserInput:              turn.UserInput,
			AgentResponse:          turn.AgentResponse,
			CreatedAt:              turn.CreatedAt,
			OriginalConversationAt: turn.OriginalConversationAt,
		})
	}
	return out
}

// renderTranscript renders every turn with its own timestamp, the same shape a
// single turn gets. A turn without a time keeps its text and says nothing about
// when it happened, so the extractor cannot invent a date for it.
func renderTranscript(turns []MemoryTurn) string {
	return component.RenderMemoryTranscript(toComponentTranscriptTurns(turns))
}

const (
	// memoryTranscriptMessageType is the message_type of a transcript chunk.
	// Like observation and topic it is a derived row type: not a configurable
	// pipeline, never a consolidation source, never evidence for a fact search.
	memoryTranscriptMessageType = "memory_transcript"
)

// splitTranscriptChunks cuts a rendered transcript into retrieval-sized chunks
// using the same rune/line/sentence boundaries as the MemoryMessage node.
func splitTranscriptChunks(content string, budget int) []string {
	if strings.TrimSpace(content) == "" || budget <= 0 {
		return nil
	}
	windows := component.SplitConversationWindows(content, nil, component.MemoryWindowOptions{WindowChars: budget})
	chunks := make([]string, 0, len(windows))
	for _, window := range windows {
		chunks = append(chunks, window.Text)
	}
	return chunks
}

// MemoryFailure describes one memory that failed to save.
type MemoryFailure struct {
	MemoryID string
	FailMsg  string
}

// AcceptedMemoryTask identifies the durable raw write returned to the caller.
type AcceptedMemoryTask struct {
	MemoryID string                 `json:"memory_id"`
	TaskID   string                 `json:"task_id"`
	State    entity.MemoryTaskState `json:"state"`
}
type QueueSaveResult struct {
	Tasks    []AcceptedMemoryTask
	Conflict bool
	NotFound []string
	Failed   []MemoryFailure
}

// MemoryMessageService is the Go port of
// api.db.joint_services.memory_message_service.
type MemoryMessageService struct {
	memories      *MemoryService
	taskDAO       *dao.TaskDAO
	memoryTaskDAO *dao.MemoryTaskDAO
	taskPublisher TaskPublisher
	// db is inherited from the owning MemoryService at construction so the
	// embedding failover can flip a gp- group member without touching the
	// package-level dao.DB singleton (the arch test forbids it here).
	db         *gorm.DB
	resumeTask func(context.Context, *entity.MemoryTask, string) error
	// tierResolver maps a tenant to its ingestion queue tier so memory
	// wake-ups land on the same priority lane as document ingestion for that
	// tenant. Injected (defaults to defaultTierResolver) rather than read from
	// a package global, keeping the memory module free of global state.
	tierResolver tierResolver
	// kvrocksClient mints raw-message ids via Redis auto-increment. It is
	// injected at construction (inherited from the owning MemoryService) rather
	// than read from a package global, so the memory module holds no mutable
	// package-level state and has no init-order race. A nil client falls back
	// to wall-clock ids.
	kvrocksClient *kvrocks.Client
	// memoryConfigFn resolves a memory's config (owner tenant, etc.) for the
	// reconciler. Injected (defaults to s.memories.getMemoryConfig) so the
	// reconciler can cache per-pass lookups and stay testable without a live
	// MemoryService.
	memoryConfigFn func(context.Context, string) (*CreateMemoryResponse, error)
	// consolidationChat answers the observation-induction prompt with the
	// memory's chat model. Injected so the consolidation worker can be tested
	// without a provider; the constructor wires chatForConsolidation.
	consolidationChat memoryConsolidationChat
	// triageTarget resolves the memory's decision model. Injected so tests can
	// exercise triage without a provider; a nil value falls back to
	// memoryDecisionTarget, which reads the memory's configured model.
	triageTarget func(ctx context.Context, mem *CreateMemoryResponse) (*modelTarget, error)
	// triageJudge asks the decision model about one row. Injected for the same
	// reason; a nil value falls back to judgeRow, which calls Decide.
	triageJudge func(ctx context.Context, target *modelTarget, row consolidationSourceRow, candidates []consolidationObservation) (*triageDecision, error)
	// mergeChat answers the one-pair "merge or keep" question that catches a
	// restatement the merge prompt did not tie to an existing observation. The
	// constructor wires chatForConsolidationVerify.
	mergeChat memoryConsolidationChat
	// saveMessages stores rows in the message index. Injected so tests can run
	// the consolidation worker without resolving an embedding provider; the
	// constructor wires embedAndSaveMessages.
	saveMessages func(context.Context, *CreateMemoryResponse, []map[string]any) error
}

// NewMemoryMessageService constructs a service bound to the
// supplied MemoryService. Caller is expected to register this as
// the default MemorySaver in the Message component via
// `component.SetMemorySaver(...)` at boot.
//
// The kvrocks client used to mint raw-message ids is inherited from the
// supplied MemoryService (which receives it via WithMemoryKvrocks at the
// composition root), so the memory module carries no package-level global.
// When the MemoryService has no client bound, ids fall back to wall-clock
// values — acceptable for local/test paths.
func NewMemoryMessageService(memories *MemoryService) *MemoryMessageService {
	var mq engine.MessageQueue
	var kv *kvrocks.Client
	if memories != nil {
		mq = memories.mqEngine
		kv = memories.kvrocksClient
	}
	var db *gorm.DB
	if memories != nil {
		db = memories.db
	}
	svc := &MemoryMessageService{
		memories:      memories,
		db:            db,
		taskDAO:       dao.NewTaskDAO(),
		memoryTaskDAO: dao.NewMemoryTaskDAO(),
		taskPublisher: NewMessageQueueTaskPublisherWithEngine(mq),
		tierResolver:  defaultTierResolver,
		kvrocksClient: kv,
		memoryConfigFn: func(ctx context.Context, memoryID string) (*CreateMemoryResponse, error) {
			if memories == nil {
				return nil, errors.New("memory: nil MemoryService")
			}
			return memories.getMemoryConfig(ctx, memoryID)
		},
	}
	svc.consolidationChat = svc.chatForConsolidation
	svc.mergeChat = svc.chatForConsolidationVerify
	svc.saveMessages = svc.embedAndSaveMessages
	return svc
}

func (s *MemoryMessageService) queueSaveToMemoryTask(ctx context.Context, memoryIDs []string, msg MemoryMessage, key string) (*QueueSaveResult, error) {
	if len(memoryIDs) == 0 {
		return &QueueSaveResult{}, nil
	}
	if msg.AgentID == "" {
		return nil, errors.New("memory: message.AgentID is required")
	}
	if s == nil || s.memories == nil {
		return nil, errors.New("memory: nil MemoryMessageService or memory dependency")
	}
	if key == "" {
		key = newUUIDString()
	}
	turns := append([]MemoryTurn(nil), msg.turns()...)
	for i := range turns {
		turns[i].Execution = normalizeMemoryTurnExecution(turns[i].Execution)
	}
	msg.Turns = turns
	fields := []any{msg.UserID, msg.AgentID, msg.SessionID, turns}
	if fallback := msg.fallbackTime(); fallback != "" {
		fields = append(fields, fallback)
	}
	payload, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(payload))
	res := &QueueSaveResult{Tasks: make([]AcceptedMemoryTask, 0, len(memoryIDs))}
	for _, memoryID := range memoryIDs {
		// (1) Look up the memory (no access control — trusted internal queue processing).
		mem, err := s.memories.getMemoryConfig(ctx, memoryID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				res.NotFound = append(res.NotFound, memoryID)
			} else {
				res.Failed = append(res.Failed, MemoryFailure{
					MemoryID: memoryID,
					FailMsg:  err.Error(),
				})
			}
			continue
		}
		record, created, err := s.acceptRawTask(ctx, mem, msg, key, hash)
		if err != nil {
			res.Failed = append(res.Failed, MemoryFailure{MemoryID: memoryID, FailMsg: err.Error()})
			continue
		}
		if record.Kind != entity.MemoryTaskKindRaw || record.MemoryID != memoryID || record.Input["request_hash"] != hash {
			res.Conflict = true
			res.Failed = append(res.Failed, MemoryFailure{MemoryID: memoryID, FailMsg: "Idempotency-Key conflict"})
			continue
		}
		res.Tasks = append(res.Tasks, AcceptedMemoryTask{memoryID, record.TaskID, record.State})
		if !created {
			continue
		}
		if err = publishMemoryTaskWakeup(ctx, s.taskPublisher, s.tierResolver, mem.TenantID, record.TaskID); err != nil {
			common.Warn(fmt.Sprintf("memory: initial task wake-up failed; reconciler will retry: %v", err))
		}
	}
	return res, nil
}

func (s *MemoryMessageService) acceptRawTask(ctx context.Context, mem *CreateMemoryResponse, msg MemoryMessage, key, hash string) (*entity.MemoryTask, bool, error) {
	memoryID := mem.ID
	ingest := s.memories.effectiveIngestConfig()
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{"memory-write-v1", permission.TenantIDFromContext(ctx), permission.UserIDFromContext(ctx), key, memoryID}, "|"))))[:32]
	lookup := func() (*entity.MemoryTask, error) { return s.memoryTaskDAO.GetByID(ctx, s.db, id) }
	record, err := lookup()
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return record, false, err
	}
	source := generateRawMessageID(ctx, s.kvrocksClient)
	projection, record := newMemoryTaskPair(id, memoryID, source, memoryNow())
	record.Kind, record.State = entity.MemoryTaskKindRaw, entity.MemoryTaskStatePreparing
	record.Input, _, err = s.buildMemoryRawTaskInput(ctx, memoryID, source, msg, hash, ingest.WriteTranscript && mem.Memory.MemoryType != dao.MemoryTypeRaw, ingest.TranscriptWindowChars)
	if err != nil {
		return nil, false, err
	}
	err = s.insertMemoryTask(ctx, projection, record)
	if dao.IsDuplicateKeyErr(err) {
		record, err = lookup()
		return record, false, err
	}
	return record, err == nil, err
}

// resolveMemoryTenant caches both tenant IDs and the default-lane fallback
// for one scan. A failed lookup must not strand an already runnable task.
func (s *MemoryMessageService) resolveMemoryTenant(ctx context.Context, memoryID string, cache map[string]string) string {
	if tenantID, ok := cache[memoryID]; ok {
		return tenantID
	}
	tenantID := ""
	if mem, memErr := s.memoryConfigFn(ctx, memoryID); memErr != nil {
		common.Warn(fmt.Sprintf("memory: reconcile could not resolve tenant for memory %s (lookup failed: %v); publishing to default lane", memoryID, memErr))
	} else if mem != nil {
		tenantID = mem.TenantID
	}
	cache[memoryID] = tenantID
	return tenantID
}

// ReconcileMemoryTasks publishes wake-ups for due, unleased durable memory
// tasks. Publishing is idempotent because workers must claim the DB lease
// before executing any stage.
func (s *MemoryMessageService) ReconcileMemoryTasks(ctx context.Context, limit int) error {
	if s == nil {
		return errors.New("memory: nil MemoryMessageService")
	}
	if s.memories == nil || s.memoryTaskDAO == nil {
		return errors.New("memory: nil memory service dependency")
	}
	if s.taskPublisher == nil {
		return errors.New("memory task publisher is not initialized")
	}

	tasks, err := s.memoryTaskDAO.ListDue(ctx, s.memories.db, memoryNow(), limit)
	if err != nil {
		return fmt.Errorf("memory: list due tasks: %w", err)
	}
	var reconcileErr error
	// Per-pass cache so repeated tasks for the same memory look the config up
	// once, not once per task.
	tenantByMemory := make(map[string]string)
	for _, task := range tasks {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return errors.Join(reconcileErr, ctxErr)
		}
		tenantID := s.resolveMemoryTenant(ctx, task.MemoryID, tenantByMemory)
		if err = publishMemoryTaskWakeup(ctx, s.taskPublisher, s.tierResolver, tenantID, task.TaskID); err != nil {
			reconcileErr = errors.Join(reconcileErr, err)
		}
	}
	return reconcileErr
}

// Only stale states without a durable task need compensation. Lost
// notifications for existing tasks are handled by the faster task scan.
const memoryConsolidationStaleAfter = 5 * time.Minute

const (
	// Back off legacy orphan states. Active tasks use memoryTaskRetryDelay.
	memoryConsolidationRetryBase = 30 * time.Second
	memoryConsolidationRetryMax  = 30 * time.Minute
	// memoryConsolidationQueuePerPass bounds how many passes one reconcile
	// cycle may queue, so a backlog drains steadily instead of in a burst that
	// takes the whole worker pool away from extraction.
	memoryConsolidationQueuePerPass = 4
)

// consolidationRetryDelay is the backoff before attempt+1.
func consolidationRetryDelay(attempts int) time.Duration {
	if attempts <= 0 {
		return 0
	}
	delay := memoryConsolidationRetryBase
	for i := 1; i < attempts; i++ {
		delay *= 2
		if delay >= memoryConsolidationRetryMax {
			return memoryConsolidationRetryMax
		}
	}
	if delay > memoryConsolidationRetryMax {
		return memoryConsolidationRetryMax
	}
	return delay
}

// ReconcileMemoryConsolidations re-queues consolidation for memories whose state
// row has been waiting: no extraction asked for a pass (or the ask was lost), and
// no durable task is active. It is the counterpart of ReconcileMemoryTasks: that
// one republishes due task wake-ups, this one notices rows that never got a task.
func (s *MemoryMessageService) ReconcileMemoryConsolidations(ctx context.Context, limit int) error {
	if s == nil || s.memories == nil || s.memories.db == nil || s.memoryTaskDAO == nil {
		return errors.New("memory: nil memory service dependency")
	}
	now := memoryNow()
	stale, err := dao.NewMemoryConsolidationDAO().ListStale(ctx, s.memories.db, now.Add(-memoryConsolidationStaleAfter), limit)
	if err != nil {
		return fmt.Errorf("memory: list stale consolidations: %w", err)
	}
	if len(stale) == 0 {
		return nil
	}
	queued, attempts := 0, 0
	var reconcileErr error
	for _, state := range stale {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return errors.Join(reconcileErr, ctxErr)
		}
		if attempts >= memoryConsolidationQueuePerPass {
			break
		}
		if state == nil || state.MemoryID == "" {
			continue
		}
		created, err := s.recoverConsolidation(ctx, state.MemoryID, consolidationRecovery)
		if err != nil {
			attempts++
			reconcileErr = errors.Join(reconcileErr, fmt.Errorf("memory: recover consolidation %s: %w", state.MemoryID, err))
		} else if created {
			attempts++
			queued++
		}
	}
	if queued > 0 {
		common.Info(fmt.Sprintf("memory: reconciliation queued %d consolidation pass(es) out of %d stale state(s)", queued, len(stale)))
	}
	return reconcileErr
}

// generateRawMessageID returns the Redis auto-increment id used by the Python
// side (`REDIS_CONN.generate_auto_increment_id(namespace="memory")`). When kv
// is nil it falls back to a wall-clock id, so callers that do not configure a
// kvrocks client (local/test paths) still produce a unique-enough id. The
// client is passed in explicitly rather than read from a package global, which
// keeps the memory module free of mutable package-level state and its init race.
func generateRawMessageID(ctx context.Context, kv *kvrocks.Client) int64 {
	if kv != nil {
		if id := kv.GenerateAutoIncrementID(ctx, "id_generator", "memory", 1, nil); id > 0 {
			return id
		}
	}
	return time.Now().UnixNano()
}

// embedAndSaveMessages embeds every message's content with the memory's
// embedding model and inserts the batch into the memory's chunk store,
// creating the index on first use.
func (s *MemoryMessageService) embedAndSaveMessages(ctx context.Context, mem *CreateMemoryResponse, messages []map[string]any) error {
	_, err := s.embedAndSaveMessagesWithVectors(ctx, mem, messages)
	return err
}

// embedAndSaveMessagesWithVectors also returns the vectors it wrote, so the
// graph writer can draw a batch's semantic links without a second embedding
// call — the vectors are exactly what the rows were indexed with.
func (s *MemoryMessageService) embedAndSaveMessagesWithVectors(ctx context.Context, mem *CreateMemoryResponse, messages []map[string]any) ([][]float64, error) {
	if mem == nil {
		return nil, errors.New("memory not found")
	}
	if s == nil || s.memories == nil || s.memories.docEngine == nil {
		return nil, errors.New("message store is not initialized")
	}
	if len(messages) == 0 {
		return nil, nil
	}

	contents := make([]string, len(messages))
	for i, message := range messages {
		contents[i], _ = message["content"].(string)
	}
	// Group failover: a gp- reference whose member fails the embedding call
	// flips inactive and retries on the next member; a request-level
	// rejection (4xx without 408/429) fails identically on every member and
	// does not flip.
	var embeddings []models.EmbeddingData
	err := dao.InvokeWithGroupFailover(ctx, s.db, mem.TenantID, entity.ModelTypeEmbedding, mem.EmbdID,
		func(ctx context.Context) (*models.EmbeddingModel, error) {
			return NewModelFactory().NewEmbeddingModel(permission.WithTenantID(ctx, mem.TenantID), mem.EmbdID)
		}, nil,
		func(ctx context.Context, embeddingModel *models.EmbeddingModel) error {
			if err := memoryTaskContextError(ctx); err != nil {
				return err
			}
			// Embed inside the model's window: memory contents are caller-supplied and
			// unbounded, and the provider answers 400/20015 instead of truncating them.
			embeds, invErr := embeddingModel.Embed(ctx, models.EmbedRequest{Texts: contents}, &models.EmbeddingConfig{Dimension: 0}, nil)
			if invErr != nil {
				return fmt.Errorf("embed model: %w", invErr)
			}
			if len(embeds) != len(messages) {
				return fmt.Errorf("embedding response count %d does not match message count %d", len(embeds), len(messages))
			}
			embeddings = embeds
			return nil
		}, func(m *models.EmbeddingModel) string { return m.ModelID }, AuxChatFailoverCanRetry)
	if err != nil {
		return nil, err
	}

	vectorDim := 0
	for i, message := range messages {
		vector := embeddings[i].Embedding
		if len(vector) == 0 {
			return nil, errors.New("embedding response is empty")
		}
		vectorDim = len(vector)
		message[common.VectorColumnName(len(vector))] = vector
		if id, ok := message["id"].(string); !ok || id == "" {
			message["id"] = fmt.Sprintf("%s_%v", message["memory_id"], message["message_id"])
		}
		message["doc_id"] = message["memory_id"]
	}

	indexName := MemoryIndexName(mem.TenantID)
	// Always run the create path: on an existing store it reconciles the vector
	// column and the observation columns, which is how a memory created before
	// observation consolidation gains them.
	if err := memoryTaskContextError(ctx); err != nil {
		return nil, err
	}
	if err := s.memories.docEngine.CreateChunkStore(ctx, indexName, mem.ID, vectorDim, "", ""); err != nil {
		return nil, fmt.Errorf("create message index: %w", err)
	}
	docs := make([]map[string]interface{}, len(messages))
	for i, message := range messages {
		docs[i] = mapStringAny(message)
	}
	if err := memoryTaskContextError(ctx); err != nil {
		return nil, err
	}
	if _, err := s.memories.docEngine.InsertChunks(ctx, docs, indexName, mem.ID, ""); err != nil {
		return nil, fmt.Errorf("insert message into memory: %w", err)
	}

	vectors := make([][]float64, len(embeddings))
	for i := range embeddings {
		vectors[i] = embeddings[i].Embedding
	}
	return vectors, nil
}

// insertMemoryTask persists both task records atomically.
func (s *MemoryMessageService) insertMemoryTask(ctx context.Context, task *entity.Task, memoryTask *entity.MemoryTask) error {
	if s == nil {
		return errors.New("nil MemoryMessageService")
	}
	return s.memoryTaskDAO.CreateWithTask(ctx, s.memories.db, task, memoryTask)
}

// newUUIDString is a thin wrapper so we can swap in a real UUID
// generator later without changing call sites. Avoids an
// import-cycle with internal/uuid at the package boundary.
func newUUIDString() string {
	return common.GenerateUUID()
}

// publishMemoryTaskWakeup publishes only the durable task identity, routed to
// the tenant's ingestion tier so memory wake-ups share the same priority lanes
// as that tenant's document ingestion. Workers load all execution input and
// checkpoints from memory_task.
func publishMemoryTaskWakeup(ctx context.Context, publisher TaskPublisher, resolver tierResolver, tenantID, taskID string) error {
	if publisher == nil {
		return errors.New("memory task publisher is not initialized")
	}
	if resolver == nil {
		resolver = defaultTierResolver
	}
	tier, err := resolver(ctx, tenantID)
	if err != nil {
		// A tier resolution failure must not strand a memory task: fall back to
		// the default lane so the reconciler can still retry it. A transient
		// outage never downgrades a tenant's priority — it only risks briefly
		// elevating a lower-priority wake-up to the default lane.
		common.Warn(fmt.Sprintf("memory: tier resolution for tenant %s failed (%v); using default lane", tenantID, err))
		tier = common.DefaultTier()
	}
	subject, err := common.SubjectForTier(tier)
	if err != nil {
		common.Warn(fmt.Sprintf("memory: invalid tier %q for tenant %s; using default subject", tier, tenantID))
		subject = common.DefaultTierSubject()
	}
	taskMessage := common.TaskMessage{
		TaskID:   taskID,
		TaskType: common.TaskTypeMemory,
	}
	if err := publisher.PublishTaskMessage(subject, taskMessage); err != nil {
		return fmt.Errorf("publish memory task %s: %w", taskID, err)
	}
	return nil
}

func mapStringAny(in map[string]any) map[string]interface{} {
	out := make(map[string]interface{}, len(in))
	maps.Copy(out, in)
	return out
}
