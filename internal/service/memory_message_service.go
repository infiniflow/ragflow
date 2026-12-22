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

// memory_message_service.go — real MemorySaver implementation.
//
// queue_save_to_memory_task has this contract:
//
//	queue_save_to_memory_task(
//	    memory_ids: list[str],
//	    message_dict: dict,
//	) -> (not_found_memory, failed_memory)
//
// Go equivalent:
//
//	type QueueSaveResult struct {
//	    NotFound []string
//	    Failed   []MemoryFailure
//	}
//
//	func (s *MemoryMessageService) queueSaveToMemoryTask(
//	    ctx context.Context,
//	    memoryIDs []string,
//	    msg MemoryMessage,
//	) (*QueueSaveResult, error)
//
// The function is the entry point the Message component calls
// after a conversation turn when `memory_save=true` is set. It
// must:
//
//  1. For each memory id: look up the Memory (via MemoryService).
//  2. Generate a raw_message_id from Redis auto-increment (namespace "memory").
//  3. Build the raw_message envelope.
//  4. Insert the UI Task and durable MemoryTask rows atomically.
//  5. Call embed_and_save on the memory + [raw_message].
//  6. Publish a task-id wake-up for the async extractor.
//  7. Return not-found + failed lists.
package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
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

// lastTurnAt compares actual instants, which can sort differently from their
// original wall-clock times. A batch without timed turns uses the request time.
func (m MemoryMessage) lastTurnAt() memoryConversationClock {
	var last memoryConversationClock
	for _, turn := range m.Turns {
		clock := parseMemoryConversationClock(turn.CreatedAt, turn.OriginalConversationAt)
		if clock.valid && (!last.valid || clock.at.After(last.at)) {
			last = clock
		}
	}
	if last.valid {
		return last
	}
	if m.OriginalConversationAt == "" && !m.anchorAt.IsZero() {
		return memoryConversationClock{at: m.anchorAt, valid: true}
	}
	return parseMemoryConversationClock(m.CreatedAt, m.OriginalConversationAt)
}

const memoryConversationTimePrefix = "Conversation time: "

// renderTranscript renders every turn with its own timestamp, the same shape a
// single turn gets. A turn without a time keeps its text and says nothing about
// when it happened, so the extractor cannot invent a date for it.
func renderTranscript(turns []MemoryTurn) string {
	lines := make([]string, 0, len(turns)*3)
	for _, turn := range turns {
		if when := strings.TrimSpace(turn.CreatedAt); when != "" {
			lines = append(lines, memoryConversationTimePrefix+when)
		}
		lines = append(lines, "User Input: "+turn.UserInput, "Agent Response: "+turn.AgentResponse)
	}
	return strings.Join(lines, "\n")
}

const (
	// memoryTranscriptMessageType is the message_type of a transcript chunk.
	// Like observation and topic it is a derived row type: not a configurable
	// pipeline, never a consolidation source, never evidence for a fact search.
	memoryTranscriptMessageType = "memory_transcript"
)

// splitTranscriptChunks cuts a rendered transcript into retrieval-sized chunks,
// at line boundaries. A chunk that ends mid-turn costs the reader the turn's
// referent; only a single line longer than a whole chunk is cut inside itself,
// and then on a rune boundary so a multi-byte character is never split.
func splitTranscriptChunks(content string, budget int) []string {
	content = strings.TrimSpace(content)
	if content == "" || budget <= 0 {
		return nil
	}
	if utf8.RuneCountInString(content) <= budget {
		return []string{content}
	}
	var chunks []string
	var builder strings.Builder
	var chunkRunes int
	for _, line := range strings.Split(content, "\n") {
		lineRunes := utf8.RuneCountInString(line)
		if chunkRunes > 0 && lineRunes >= budget-chunkRunes {
			chunks = append(chunks, builder.String())
			builder.Reset()
			chunkRunes = 0
		}
		for lineRunes > budget {
			cut := memoryRunePrefixEnd(line, budget)
			chunks = append(chunks, line[:cut])
			line = line[cut:]
			lineRunes -= budget
		}
		if chunkRunes > 0 {
			builder.WriteString("\n")
			chunkRunes++
		}
		builder.WriteString(line)
		chunkRunes += lineRunes
	}
	if builder.Len() > 0 {
		chunks = append(chunks, builder.String())
	}
	return chunks
}

// buildTranscriptMessages stores the conversation itself in retrieval-sized
// chunks, alongside the whole-session raw row.
//
// The raw row is the conversation at session granularity (160k+ characters), so
// it can only reach a page whole and then costs a page's entire budget. The
// chunks are what the transcript channel reads: measured on BEAM, three
// transcript rows on the page lifted summarization from 0.666 to 0.831, and
// chunk-sized rows are what makes that affordable rather than a one-off.
func buildTranscriptMessages(
	ctx context.Context, kv *kvrocks.Client, memoryID string, msg MemoryMessage, windowChars int,
) []map[string]any {
	content := renderTranscript(msg.turns())
	chunks := splitTranscriptChunks(content, windowChars)
	if len(chunks) == 0 {
		return nil
	}
	// A session that fits in one chunk still gets its row. Skipping it used to
	// look harmless — the whole-session raw row holds the same text — but the
	// two rows have different message types, and the transcript channel reads
	// only `memory_transcript`: every session shorter than the chunk size was
	// therefore invisible to it. Measured on LoComo conv-26, whose sessions run
	// 1.5-3k characters: four of nineteen sessions had no transcript row at all,
	// and they were exactly the ones a question about the early conversation
	// needed.
	now := memoryReferenceTime(msg)
	validAt := now.Format(memoryTimeLayout)
	messages := make([]map[string]any, 0, len(chunks))
	for _, chunk := range chunks {
		messages = append(messages, map[string]any{
			"message_id":     generateRawMessageID(ctx, kv),
			"message_type":   memoryTranscriptMessageType,
			"source_id":      0,
			"memory_id":      memoryID,
			"user_id":        msg.UserID,
			"agent_id":       msg.AgentID,
			"session_id":     msg.SessionID,
			"content":        chunk,
			"valid_at":       validAt,
			"mentioned_at":   validAt,
			"invalid_at":     nil,
			"forget_at":      nil,
			"status":         true,
			"valid_at_flt":   float64(now.Unix()),
			"invalid_at_flt": float64(memoryOpenEndEpochSeconds),
		})
	}
	return messages
}

// MemoryFailure describes one memory that failed to save.
type MemoryFailure struct {
	MemoryID string
	FailMsg  string
}

// QueueSaveResult is the return value. NotFound / Failed mirror
// the Python `not_found_memory` / `failed_memory` lists.
type QueueSaveResult struct {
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
	// mqEngine backs the publish path. It is injected at construction
	// (inherited from the owning MemoryService) rather than read from the
	// process-wide engine.GetMessageQueueEngine() global, so the memory
	// module's publish path carries no package-level global dependency.
	mqEngine engine.MessageQueue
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
	svc.saveMessages = svc.embedAndSaveMessages
	return svc
}

// queueSaveToMemoryTask runs the memory-persistence flow for the
// permission-filtered memory IDs and message. See the package comment for the
// step-by-step contract. The function is synchronous — the Python
// async version awaits `embed_and_save` and Redis calls; this Go port does the
// same work synchronously from the HTTP request path.
//
// Returned QueueSaveResult has NotFound / Failed populated for
// the per-memory outcomes. The outer error is reserved for
// call-level failures (e.g. invalid input); per-memory failures
// go into Failed, mirroring the Python tuple shape.
func (s *MemoryMessageService) queueSaveToMemoryTask(ctx context.Context, memoryIDs []string, msg MemoryMessage) (*QueueSaveResult, error) {
	if len(memoryIDs) == 0 {
		return &QueueSaveResult{}, nil
	}
	if msg.AgentID == "" {
		return nil, errors.New("memory: message.AgentID is required")
	}
	if s == nil || s.memories == nil {
		return nil, errors.New("memory: nil MemoryMessageService or memory dependency")
	}
	if !msg.lastTurnAt().valid {
		msg.anchorAt = memoryNow()
	}

	ingest := s.memories.effectiveIngestConfig()
	save := s.saveMessages
	if save == nil {
		save = s.embedAndSaveMessages
	}
	res := &QueueSaveResult{}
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
		// (2) + (3) build the raw_message envelope. The Go port
		// keeps the same field set as Python:344-386 so the
		// downstream extractor can consume the row without
		// schema changes.
		rawMessageID := generateRawMessageID(ctx, s.kvrocksClient)
		rawMessage := buildRawMessage(rawMessageID, memoryID, msg)
		task, memoryTask := buildMemoryTaskRecords(rawMessageID, memoryID, msg)
		if err := s.insertMemoryTask(ctx, task, memoryTask); err != nil {
			res.Failed = append(res.Failed, MemoryFailure{
				MemoryID: memoryID,
				FailMsg:  fmt.Sprintf("task insert: %s", err.Error()),
			})
			continue
		}

		if ingest.WriteTranscript && mem.Memory.MemoryType != dao.MemoryTypeRaw {
			transcripts := buildTranscriptMessages(ctx, s.kvrocksClient, memoryID, msg, ingest.WindowChars)
			// Best-effort: a chunk store failure degrades the transcript channel,
			// never the ingestion the extraction depends on.
			if len(transcripts) > 0 {
				if err := save(ctx, mem, transcripts); err != nil {
					common.Warn(fmt.Sprintf("memory: store transcript chunks for %s failed: %v", memoryID, err))
				}
			}
		}
		if err := save(ctx, mem, []map[string]any{rawMessage}); err != nil {
			failure := fmt.Errorf("store raw memory message: %w", err)
			failed, failErr := s.memoryTaskDAO.MarkUnclaimedFailed(ctx, s.memories.db, task.ID, failure.Error())
			if failErr != nil {
				failure = errors.Join(failure, fmt.Errorf("mark memory task failed: %w", failErr))
			} else if !failed {
				failure = errors.Join(failure, errors.New("memory task was claimed before raw message storage completed"))
			}
			res.Failed = append(res.Failed, MemoryFailure{
				MemoryID: memoryID,
				FailMsg:  failure.Error(),
			})
			continue
		}

		if err = publishMemoryTaskWakeup(ctx, s.taskPublisher, s.tierResolver, mem.TenantID, task.ID); err != nil {
			common.Warn(fmt.Sprintf("memory: initial task wake-up failed; reconciler will retry: %v", err))
		}
	}
	return res, nil
}

// resolveMemoryTenant returns the owning tenant for a memory, caching the
// outcome (including a missing-memory fallback) across a single reconcile pass
// via the supplied map. A lookup failure never strands the wake-up: a missing
// or unresolvable memory resolves to an empty tenant, which the caller routes
// to the default lane, and the failure is cached for the pass so lingering
// task rows for the same memory do not re-query the store or repeat the warning
// on every task of every pass. Because the underlying DAO wraps a not-found
// result into the same error as a genuine store failure, a lookup error is
// intentionally not surfaced as a reconcile error — it is a benign fallback to
// the default lane, not an anomaly the caller must act on.
func (s *MemoryMessageService) resolveMemoryTenant(ctx context.Context, memoryID string, cache map[string]string) (string, error) {
	if tenantID, ok := cache[memoryID]; ok {
		return tenantID, nil
	}
	tenantID := ""
	if mem, memErr := s.memoryConfigFn(ctx, memoryID); memErr != nil {
		common.Warn(fmt.Sprintf("memory: reconcile could not resolve tenant for memory %s (lookup failed: %v); publishing to default lane", memoryID, memErr))
	} else if mem != nil {
		tenantID = mem.TenantID
	}
	cache[memoryID] = tenantID
	return tenantID, nil
}

// ReconcileMemoryTasks publishes wake-ups for due, unleased durable memory
// tasks. Publishing is idempotent because workers must claim the DB lease
// before executing any stage.
func (s *MemoryMessageService) ReconcileMemoryTasks(ctx context.Context, limit int) error {
	if s == nil {
		return errors.New("memory: nil MemoryMessageService")
	}
	if s.memories == nil {
		return errors.New("memory: nil memory service dependency")
	}
	if s.memoryTaskDAO == nil {
		s.memoryTaskDAO = dao.NewMemoryTaskDAO()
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
		// resolveMemoryTenant never returns a non-nil error: a missing or
		// unresolvable memory is an expected fallback to the default lane, not
		// an anomaly. The previous `if err != nil { continue }` was dead code
		// (it could never fire) and, worse, would have stranded the wake-up
		// had the seam ever errored — so it is removed outright.
		tenantID, _ := s.resolveMemoryTenant(ctx, task.MemoryID, tenantByMemory)
		if err = publishMemoryTaskWakeup(ctx, s.taskPublisher, s.tierResolver, tenantID, task.TaskID); err != nil {
			reconcileErr = errors.Join(reconcileErr, err)
		}
	}
	return reconcileErr
}

// memoryConsolidationStaleAfter is how long a pending or failed consolidation
// state may sit untouched before the reconciler queues a pass for it. It is long
// enough that a healthy queue never causes a duplicate task and short enough that
// a lost wake-up is noticed within one reconcile cycle.
const memoryConsolidationStaleAfter = 5 * time.Minute

const (
	// memoryConsolidationMaxAttempts is how many failed passes a row is worth
	// before the timer stops scheduling it. The count is cleared by a success
	// and by a promotion from extraction, so it measures one streak, not the
	// memory's whole life.
	memoryConsolidationMaxAttempts = 6
	// memoryConsolidationRetryBase is the first retry delay after a failure; it
	// doubles per attempt up to memoryConsolidationRetryMax. Without it a
	// failing row is retried every reconcile cycle forever, which is how one
	// poisoned memory kept a worker pool busy for hours.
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
	if s == nil || s.memories == nil || s.memories.db == nil {
		return errors.New("memory: nil memory service dependency")
	}
	if s.memoryTaskDAO == nil {
		s.memoryTaskDAO = dao.NewMemoryTaskDAO()
	}
	now := memoryNow()
	stale, err := dao.NewMemoryConsolidationDAO().ListStale(ctx, s.memories.db, now.Add(-memoryConsolidationStaleAfter), limit)
	if err != nil {
		return fmt.Errorf("memory: list stale consolidations: %w", err)
	}
	if len(stale) == 0 {
		return nil
	}
	queued := 0
	var reconcileErr error
	for _, state := range stale {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return errors.Join(reconcileErr, ctxErr)
		}
		if state == nil || strings.TrimSpace(state.MemoryID) == "" {
			continue
		}
		active, err := s.memoryTaskDAO.FindActiveByMemory(ctx, s.memories.db, state.MemoryID, entity.MemoryTaskKindConsolidate)
		if err != nil {
			reconcileErr = errors.Join(reconcileErr, fmt.Errorf("memory: look up active consolidation task for %s: %w", state.MemoryID, err))
			continue
		}
		if active != nil {
			// A live task owns the pass (or will, once it is claimed): the running
			// state below it is not stale, it is in progress.
			continue
		}
		// Extraction is the producer and consolidation the consumer: a pass
		// queued while another window is still being written reads a row set
		// that is about to change, folds what it finds, and is owed another
		// pass for as long as the extraction lasts. On a memory waiting for its
		// last window that is not a slow pass but an endless one, and it takes
		// the workers the extraction needs. Park it as waiting; the extraction
		// that stores the last window promotes it.
		extracting, err := s.memoryTaskDAO.HasOtherActiveByMemory(ctx, s.memories.db, state.MemoryID, entity.MemoryTaskKindExtract, "")
		if err != nil {
			reconcileErr = errors.Join(reconcileErr, fmt.Errorf("memory: look up extraction of %s: %w", state.MemoryID, err))
			continue
		}
		if extracting {
			if state.Status != entity.MemoryConsolidationWaiting {
				if markErr := dao.NewMemoryConsolidationDAO().MarkWaiting(ctx, s.memories.db, state.MemoryID, now); markErr != nil {
					reconcileErr = errors.Join(reconcileErr, fmt.Errorf("memory: park consolidation of %s: %w", state.MemoryID, markErr))
				}
			}
			continue
		}
		// A row that keeps failing is a bug or a broken memory, not a schedule
		// the timer should keep honouring: retire it and leave the reason on it.
		if state.AttemptCount >= memoryConsolidationMaxAttempts {
			if markErr := dao.NewMemoryConsolidationDAO().MarkExhausted(ctx, s.memories.db, state.MemoryID,
				fmt.Sprintf("retired after %d failed passes; last error: %s", state.AttemptCount, state.LastError), now); markErr != nil {
				reconcileErr = errors.Join(reconcileErr, fmt.Errorf("memory: retire consolidation of %s: %w", state.MemoryID, markErr))
			} else {
				common.Warn(fmt.Sprintf("memory: consolidation of %s retired after %d failed passes", state.MemoryID, state.AttemptCount))
			}
			continue
		}
		// Exponential backoff: the row's own update marks the last attempt.
		if state.UpdateTime != nil {
			// update_time is the row's write clock in millis, the same field
			// ListStale ages the row by; update_date is not maintained by every
			// writer, so it is not a reliable schedule.
			if due := time.UnixMilli(*state.UpdateTime).Add(consolidationRetryDelay(state.AttemptCount)); now.Before(due) {
				continue
			}
		}
		if queued >= memoryConsolidationQueuePerPass {
			break
		}
		// A running state with no task behind it is the crash footprint: its
		// owner completed or vanished, so nothing will ever write idle back. It is
		// recoverable exactly like a pending row, and the takeover in MarkRunning
		// is what clears the dead owner.
		if state.Status == entity.MemoryConsolidationRunning {
			common.Warn(fmt.Sprintf("memory: consolidation state of %s is running with no live task (owner %q); re-queueing the pass",
				state.MemoryID, state.OwnerTaskID))
		}
		mem, err := s.memories.getMemoryConfig(ctx, state.MemoryID)
		if err != nil {
			// A memory that no longer exists leaves an orphan state row behind
			// (the state table has no foreign key). Re-queueing it can never
			// succeed, and the reconciler would retry it every five minutes for
			// as long as the row lives, so the row is dropped instead.
			if errors.Is(err, gorm.ErrRecordNotFound) {
				if delErr := dao.NewMemoryConsolidationDAO().Delete(ctx, s.memories.db, state.MemoryID); delErr != nil {
					reconcileErr = errors.Join(reconcileErr, fmt.Errorf("memory: drop orphan consolidation state %s: %w", state.MemoryID, delErr))
				} else {
					common.Info(fmt.Sprintf("memory: dropped consolidation state of deleted memory %s", state.MemoryID))
				}
				continue
			}
			reconcileErr = errors.Join(reconcileErr, fmt.Errorf("memory: load config of %s: %w", state.MemoryID, err))
			continue
		}
		s.requestMemoryConsolidation(ctx, mem)
		queued++
	}
	if queued > 0 {
		common.Info(fmt.Sprintf("memory: reconciliation queued %d consolidation pass(es) out of %d stale state(s)", queued, len(stale)))
	}
	return reconcileErr
}

// requestConsolidationAfterExtraction decides whether this store finished the
// row set, and either queues the pass (last window) or parks it (more windows
// still extracting).
func (s *MemoryMessageService) requestConsolidationAfterExtraction(ctx context.Context, mem *CreateMemoryResponse, task *entity.MemoryTask) {
	if mem == nil || task == nil {
		return
	}
	pending, err := s.memoryTaskDAO.HasOtherActiveByMemory(ctx, s.memories.db, task.MemoryID, entity.MemoryTaskKindExtract, task.TaskID)
	if err != nil {
		common.Warn(fmt.Sprintf("memory: look up remaining extraction for %s failed, queueing the pass: %v", task.MemoryID, err))
		s.requestMemoryConsolidation(ctx, mem)
		return
	}
	if pending {
		if err := dao.NewMemoryConsolidationDAO().MarkWaiting(ctx, s.memories.db, task.MemoryID, memoryNow()); err != nil {
			common.Warn(fmt.Sprintf("memory: park consolidation of %s failed: %v", task.MemoryID, err))
		}
		return
	}
	s.requestMemoryConsolidation(ctx, mem)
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

// buildRawMessage constructs the raw_message envelope that gets
// passed to embed_and_save (and persisted in the message table
// for the async extractor to read). Only logical message fields
// are set here, mirroring Python queue_save_to_memory_task; the
// doc engine maps them to storage fields at insert time
// (Elasticsearch tokenizes content before write, Infinity
// tokenizes on save).
func buildRawMessage(
	rawMessageID int64,
	memoryID string,
	msg MemoryMessage,
) map[string]any {
	// A batched session keeps every turn's own timestamp in the stored content,
	// so the raw row stays readable and a re-extraction anchors the same way the
	// first pass did.
	content := renderTranscript(msg.turns())
	// valid_at is stamped as server-local wall clock, not UTC. A turn that says
	// when it happened keeps its own time so imported history lands in the right
	// window; only a live turn falls back to the moment it was written. A batch
	// is anchored to its newest turn.
	now := memoryReferenceTime(msg)
	validAt := now.Format(memoryTimeLayout)
	return map[string]any{
		"message_id":   rawMessageID,
		"message_type": "raw",
		"source_id":    0,
		"memory_id":    memoryID,
		"user_id":      msg.UserID,
		"agent_id":     msg.AgentID,
		"session_id":   msg.SessionID,
		"content":      content,
		"valid_at":     validAt,
		// A raw turn is mentioned and valid at the same instant, so the reading
		// side can treat every row uniformly.
		"mentioned_at": validAt,
		"invalid_at":   nil,
		"forget_at":    nil,
		"status":       true,
		// A raw turn is valid from the moment it happened and never expires, so
		// the windowing pass can find it by time like any other row.
		"valid_at_flt":   float64(now.Unix()),
		"invalid_at_flt": float64(memoryOpenEndEpochSeconds),
	}
}

// buildMemoryTaskRecords constructs the UI projection and authoritative
// execution record that are inserted atomically before publishing a wake-up.
func buildMemoryTaskRecords(rawMessageID int64, memoryID string, msg MemoryMessage) (*entity.Task, *entity.MemoryTask) {
	taskID := newUUIDString()
	progressMsg := ""
	digest := fmt.Sprintf("%d", rawMessageID)
	beginAt := time.Now()
	task := &entity.Task{
		ID:          taskID,
		DocID:       memoryID,
		TaskType:    common.TaskTypeMemory,
		Progress:    0,
		ProgressMsg: &progressMsg,
		BeginAt:     &beginAt,
		Digest:      &digest,
	}
	clock := msg.lastTurnAt()
	if !clock.valid {
		clock.at = memoryNow()
	}
	input := entity.JSONMap{
		"user_id":        msg.UserID,
		"agent_id":       msg.AgentID,
		"session_id":     msg.SessionID,
		"user_input":     msg.UserInput,
		"agent_response": msg.AgentResponse,
		// The extraction worker resolves relative dates against this value.
		// A turn that says when it happened must carry that time through,
		// otherwise an imported 2024 turn is extracted against today's clock
		// and every "March 29" comes back as the current year.
		"conversation_at": clock.at.In(time.Local).Format(memoryTimeLayout),
	}
	if clock.original != "" {
		input["original_conversation_at"] = clock.original
	} else {
		input["conversation_at_unix"] = clock.at.Unix()
	}
	// A session batch travels with the task: the worker extracts the turns as one
	// conversation, which is what lets a later turn refine an earlier one instead
	// of producing two unrelated facts.
	// Any turn list travels as `turns`, including a one-element messages array:
	// for that payload shape the top-level user_input / agent_response are
	// empty, so requiring more than one turn dropped the only turn the caller
	// sent and extraction saw an empty conversation.
	if turns := msg.turns(); len(turns) > 0 {
		encoded := make([]map[string]any, 0, len(turns))
		for _, turn := range turns {
			turnInput := map[string]any{
				"user_input":      turn.UserInput,
				"agent_response":  turn.AgentResponse,
				"conversation_at": turn.CreatedAt,
			}
			if turn.OriginalConversationAt != "" {
				turnInput["original_conversation_at"] = turn.OriginalConversationAt
			}
			encoded = append(encoded, turnInput)
		}
		input["turns"] = encoded
	}
	memoryTask := &entity.MemoryTask{
		TaskID:    taskID,
		MemoryID:  memoryID,
		SourceID:  rawMessageID,
		Input:     input,
		State:     entity.MemoryTaskStatePending,
		LastError: "",
	}
	return task, memoryTask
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
	if err := s.memories.docEngine.CreateChunkStore(ctx, indexName, mem.ID, vectorDim, "", ""); err != nil {
		return nil, fmt.Errorf("create message index: %w", err)
	}
	docs := make([]map[string]interface{}, len(messages))
	for i, message := range messages {
		docs[i] = mapStringAny(message)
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
	if s.memoryTaskDAO == nil {
		s.memoryTaskDAO = dao.NewMemoryTaskDAO()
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
