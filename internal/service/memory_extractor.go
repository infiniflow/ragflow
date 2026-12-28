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

// memory_extractor.go — async memory extraction worker.
//
// The worker covers the memory path:
//
//	handle_task (task_type == "memory")
//	handle_save_to_memory_task / save_extracted_to_memory_only / extract_by_llm
//
// queueSaveToMemoryTask persists the raw message and publishes a
// task_type="memory" TaskMessage on the NATS tasks.RAGFLOW subject. The
// Ingestor's shared consumer + worker pool dispatches it by TaskType to
// HandleSaveToMemoryTask (see internal/ingestion/service/handleAndExecute and
// executeMemoryTaskWithHeartbeat), which runs LLM extraction for the non-raw memory types
// configured on the memory and persists the extracted messages with source_id
// pointing at the raw message so listMemoryMessages can aggregate them under
// `extract`. Publishing over NATS instead of a Redis stream keeps the worker
// path isolated and removes cross-consumer contention.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/entity"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	memorypkg "ragflow/internal/memory"
	"ragflow/internal/permission"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// memoryTimeLayout is the storage format for valid_at / invalid_at: a
// server-local wall-clock string ("YYYY-MM-DD HH:MM:SS"), never UTC-shifted.
const memoryTimeLayout = "2006-01-02 15:04:05"

// NormalizeConversationAt returns the server-local storage time and preserves
// the original timestamp when the client supplied an RFC3339 offset.
func NormalizeConversationAt(value string) (local, original string, err error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "", nil
	}
	for _, layout := range []string{
		memoryTimeLayout,
		time.RFC3339Nano,
		"2006-01-02T15:04:05",
		"2006-01-02",
	} {
		parsed, parseErr := time.ParseInLocation(layout, value, time.Local)
		if parseErr != nil || !isValidMemoryTime(parsed) {
			continue
		}
		stored := parsed.In(time.Local)
		if !isValidMemoryTime(stored) {
			continue
		}
		if layout == time.RFC3339Nano {
			original = value
		}
		return stored.Format(memoryTimeLayout), original, nil
	}
	return "", "", fmt.Errorf("conversation_at %q is not a valid timestamp", value)
}

const (
	memoryTaskLeaseTTL            = 2 * time.Minute
	memoryTaskRetryInitialDelay   = 5 * time.Second
	memoryTaskRetryMaxDelay       = 5 * time.Minute
	memoryTaskFailureWriteTimeout = 5 * time.Second
	memoryTaskMaxAttempts         = 10
)

var (
	memoryTaskLeaseRenewInterval = 30 * time.Second
	memoryTaskLeaseRenewTimeout  = 10 * time.Second
)

var errPermanentMemoryTask = errors.New("memory: permanent task failure")

// errMemoryChatCall marks a failed chat model call, for example an exhausted
// quota. It is transient: the task is retried with backoff instead of being
// completed with no rows. Completing it would punch a permanent hole in the
// bank (the window is never extracted again, so its facts cannot be recalled by
// any later query), and a quota or gateway failure says nothing about the
// conversation. Embedding failures are not marked: they fail the task directly.
var errMemoryChatCall = errors.New("memory: chat model call failed")

// memoryNoExtractionProgress is the task progress message reported when
// extraction produces nothing, including after a failed model call.
const memoryNoExtractionProgress = "No memory extracted from raw message."

// classifyMemoryTaskDependencyError marks confirmed missing or unusable
// dependencies as permanent while preserving transient lookup failures.
func classifyMemoryTaskDependencyError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, errModelConfigUnavailable) {
		return fmt.Errorf("%w: %w", errPermanentMemoryTask, err)
	}
	return err
}

// memoryNow is the wall clock behind every memory timestamp. Tests pin it
// to a fixed instant in a fixed location so the server-local assertions are
// deterministic on any host, including UTC CI runners.
var memoryNow = time.Now

// MemoryTaskDisposition tells the broker consumer whether a durable memory
// task delivery can be acknowledged. An unsettled delivery is recovered by
// broker redelivery or the database reconciler.
type MemoryTaskDisposition uint8

const (
	// MemoryTaskLeaveUnsettled preserves the delivery for durable recovery.
	MemoryTaskLeaveUnsettled MemoryTaskDisposition = iota
	// MemoryTaskAcknowledge permits the consumer to settle the delivery.
	MemoryTaskAcknowledge
)

// extractedMemory is one LLM-extracted memory item ready for persistence.
//
// The row carries no grouping value: consolidation derives the merge partition
// from MessageType plus Meta.FactType when it reads the row, so a new pipeline
// adds no column and no vocabulary.
type extractedMemory struct {
	MessageID   int64  `json:"message_id"`
	MessageType string `json:"message_type"`
	// Meta is the rest of what the pipeline extracted (classification, entities,
	// evidence). It is stored in the row's generic `meta` column.
	Meta    memoryRowMeta `json:"meta,omitempty"`
	Content string        `json:"content"`
	// ValidAt is the row's as-of anchor: when the statement became true. It
	// mirrors OccurredStart and falls back to the moment the conversation said
	// the statement (mentioned_at) for a fact with no occurrence window.
	ValidAt string `json:"valid_at"`
	// InvalidAt is only ever written by the consolidation pass, when a newer
	// statement supersedes this one. Extraction leaves it empty: an event that
	// has ended is still a true statement about the past, and closing the row
	// would hide it from every as-of read.
	InvalidAt string `json:"invalid_at,omitempty"`
	// OccurredStart/OccurredEnd are the event's own window, kept apart from the
	// validity columns. "When did X happen" is answered from these, while
	// valid_at/invalid_at answer "is this still the current state". An ongoing
	// event omits OccurredEnd.
	OccurredStart string `json:"occurred_start,omitempty"`
	OccurredEnd   string `json:"occurred_end,omitempty"`
}

// A window can span multiple turns. Turn numbers are one-based within the raw
// message and identify candidates in the input window, not exact attribution.
type memoryFactSource struct {
	RawMessageID        string `json:"raw_message_id,omitempty"`
	WindowID            string `json:"window_id"`
	StartByte           int    `json:"start_byte"`
	EndByte             int    `json:"end_byte"`
	TurnNumbers         []int  `json:"turn_numbers,omitempty"`
	Evidence            string `json:"evidence,omitempty"`
	EvidenceTurnNumbers []int  `json:"evidence_turn_numbers,omitempty"`
	windowText          string
	turnSpans           []memoryTurnSpan
}

type memoryTurnSpan struct{ start, end, number int }

func memoryWindowSources(taskID, conversation string, turns []MemoryTurn, windows []string) map[string]memoryFactSource {
	spans := make([]memoryTurnSpan, 0, len(turns))
	pos := 0
	for i, turn := range turns {
		text := renderFactsTranscript([]MemoryTurn{turn})
		spans = append(spans, memoryTurnSpan{pos, pos + len(text), i + 1})
		pos += len(text) + 1
	}
	sources := make(map[string]memoryFactSource)
	cursor := 0
	for i, window := range windows {
		if cursor > len(conversation) {
			break
		}
		offset := strings.Index(conversation[cursor:], window)
		if offset < 0 {
			continue
		}
		start := cursor + offset
		end := start + len(window)
		id := fmt.Sprintf("%s#%d", taskID, i)
		source := memoryFactSource{WindowID: id, StartByte: start, EndByte: end, windowText: window}
		for _, turn := range spans {
			if turn.start < end && start < turn.end {
				source.TurnNumbers = append(source.TurnNumbers, turn.number)
				source.turnSpans = append(source.turnSpans, turn)
			}
		}
		sources[id] = source
		cursor = end
	}
	return sources
}

// memoryWindowPromptText attaches each client's timestamp to the dialogue from
// that turn in this window. The source retains its byte offsets into the raw row.
func memoryWindowPromptText(source memoryFactSource, turns []MemoryTurn) string {
	var prompt strings.Builder
	cursor := 0
	for _, span := range source.turnSpans {
		turn := turns[span.number-1]
		stored := strings.TrimSpace(turn.CreatedAt)
		if turn.OriginalConversationAt == "" || stored == "" {
			continue
		}
		start := max(span.start-source.StartByte, 0)
		end := min(span.end-source.StartByte, len(source.windowText))
		dialogueStart := span.start + len(memoryConversationTimePrefix) + len(stored) + len("\n") - source.StartByte
		prompt.WriteString(source.windowText[cursor:start])
		if dialogue := max(start, dialogueStart); dialogue < end {
			prompt.WriteString(memoryConversationTimePrefix)
			prompt.WriteString(turn.OriginalConversationAt)
			prompt.WriteByte('\n')
			prompt.WriteString(source.windowText[dialogue:end])
		}
		cursor = end
	}
	if cursor == 0 {
		return source.windowText
	}
	prompt.WriteString(source.windowText[cursor:])
	return strings.TrimSpace(prompt.String())
}

type memoryExtractionCheckpoint struct {
	MessageID     string        `json:"message_id"`
	MessageType   string        `json:"message_type"`
	Meta          memoryRowMeta `json:"meta,omitempty"`
	Content       string        `json:"content"`
	ValidAt       string        `json:"valid_at"`
	InvalidAt     string        `json:"invalid_at,omitempty"`
	OccurredStart string        `json:"occurred_start,omitempty"`
	OccurredEnd   string        `json:"occurred_end,omitempty"`
}

// HandleSaveToMemoryTask claims and resumes one durable memory task. The NATS
// delivery is only a wake-up; task input and checkpoints always come from the
// memory_task row identified by taskID.
func (s *MemoryMessageService) HandleSaveToMemoryTask(ctx context.Context, taskID, leaseOwner string) (MemoryTaskDisposition, error) {
	if s == nil {
		return MemoryTaskAcknowledge, errors.New("memory: nil MemoryMessageService")
	}
	if taskID == "" || leaseOwner == "" {
		return MemoryTaskLeaveUnsettled, errors.New("memory: task id and lease owner are required")
	}
	if s.memories == nil || s.memoryTaskDAO == nil || s.memories.db == nil {
		return MemoryTaskLeaveUnsettled, errors.New("memory: missing task storage")
	}

	claim, acquired, err := s.memoryTaskDAO.Claim(ctx, s.memories.db, taskID, leaseOwner, memoryNow(), memoryTaskLeaseTTL, memoryTaskMaxAttempts)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return s.failTaskMissingDurableState(ctx, taskID)
		}
		return MemoryTaskLeaveUnsettled, fmt.Errorf("memory: claim task %s: %w", taskID, err)
	}
	task := claim.MemoryTask
	if !acquired {
		switch task.State {
		case entity.MemoryTaskStateCompleted, entity.MemoryTaskStateFailed:
			return MemoryTaskAcknowledge, nil
		case entity.MemoryTaskStatePreparing, entity.MemoryTaskStatePending, entity.MemoryTaskStateExtracted, entity.MemoryTaskStateStored:
			return MemoryTaskLeaveUnsettled, nil
		default:
			return MemoryTaskAcknowledge, fmt.Errorf("memory: task %s has unknown state %q", taskID, task.State)
		}
	}

	if claim.FinalizeOnly {
		return s.finalizeMemoryTask(ctx, task, leaseOwner)
	}
	return s.runClaimedMemoryTask(ctx, task, leaseOwner)
}

// runClaimedMemoryTask renews the DB lease while the state machine advances.
func (s *MemoryMessageService) runClaimedMemoryTask(ctx context.Context, task *entity.MemoryTask, leaseOwner string) (MemoryTaskDisposition, error) {
	if task.LeaseExpiresAt == nil {
		return MemoryTaskLeaveUnsettled, fmt.Errorf("memory: claimed task %s has no lease expiration", task.TaskID)
	}
	runCtx, stop, renewErr := s.startMemoryLease(ctx, task, leaseOwner)
	defer stop()

	resumeTask := s.resumeMemoryTask
	if s.resumeTask != nil {
		resumeTask = s.resumeTask
	}
	if memoryTaskKind(task) == entity.MemoryTaskKindConsolidate {
		resumeTask = s.resumeConsolidationTask
	}
	err := func() (err error) {
		defer func() {
			if recovered := recover(); recovered != nil {
				err = fmt.Errorf("memory: task %s panicked: %v", task.TaskID, recovered)
			}
		}()
		return resumeTask(runCtx, task, leaseOwner)
	}()
	if err == nil {
		return MemoryTaskAcknowledge, nil
	}
	select {
	case leaseErr := <-renewErr:
		if leaseErr != nil {
			err = errors.Join(err, leaseErr)
		}
	default:
	}
	return s.persistMemoryTaskFailure(ctx, task, leaseOwner, err)
}

// persistMemoryTaskFailure records the recovery decision before allowing the
// broker delivery to be acknowledged. If the write cannot be proven, the
// delivery remains unsettled and the expired lease is recovered later.
func (s *MemoryMessageService) persistMemoryTaskFailure(ctx context.Context, task *entity.MemoryTask, leaseOwner string, runErr error) (MemoryTaskDisposition, error) {
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), memoryTaskFailureWriteTimeout)
	defer cancel()

	// The stored checkpoint can finish its SQL handoff after the final lease.
	if task.State == entity.MemoryTaskStateStored && task.AttemptCount >= memoryTaskMaxAttempts {
		return MemoryTaskLeaveUnsettled, runErr
	}
	reportedErr := runErr
	terminal := errors.Is(runErr, errPermanentMemoryTask) || task.AttemptCount >= memoryTaskMaxAttempts
	if !errors.Is(runErr, errPermanentMemoryTask) && terminal {
		reportedErr = fmt.Errorf("memory: task failed after %d attempts: %w", task.AttemptCount, runErr)
	}
	if err := s.recordMemoryFailure(persistCtx, task, leaseOwner, reportedErr.Error(), terminal); err != nil {
		action := "schedule retry"
		if terminal {
			action = "mark failed"
		}
		return MemoryTaskLeaveUnsettled, errors.Join(reportedErr, fmt.Errorf("memory: %s for task %s: %w", action, task.TaskID, err))
	}
	return MemoryTaskAcknowledge, reportedErr
}

// failTaskMissingDurableState makes an unfinished task visible as failed
// instead of silently acknowledging a delivery that cannot resume.
func (s *MemoryMessageService) failTaskMissingDurableState(ctx context.Context, taskID string) (MemoryTaskDisposition, error) {
	task, err := s.taskDAO.GetByID(ctx, s.memories.db, taskID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return MemoryTaskAcknowledge, fmt.Errorf("memory: task %s is not found", taskID)
		}
		return MemoryTaskLeaveUnsettled, fmt.Errorf("memory: load task %s after durable state lookup: %w", taskID, err)
	}
	if task.TaskType != common.TaskTypeMemory || task.Progress < 0 || task.Progress >= 1 {
		return MemoryTaskAcknowledge, fmt.Errorf("memory: task %s has no active durable execution state", taskID)
	}

	failure := fmt.Errorf("memory: task %s cannot resume because it is missing durable execution state after the server upgrade; save the message again", taskID)
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), memoryTaskFailureWriteTimeout)
	defer cancel()
	updated, updateErr := s.taskDAO.MarkActiveMemoryTaskFailed(persistCtx, s.memories.db, taskID, failure.Error())
	if updateErr != nil {
		return MemoryTaskLeaveUnsettled, errors.Join(failure, fmt.Errorf("memory: mark task failed: %w", updateErr))
	}
	if !updated {
		return MemoryTaskAcknowledge, fmt.Errorf("%w: task is no longer active", failure)
	}
	common.Warn(failure.Error())
	return MemoryTaskAcknowledge, failure
}

// memoryTaskKind reads the task's state machine. Rows written before the kind
// column existed are extraction tasks.
func memoryTaskKind(task *entity.MemoryTask) string {
	if task == nil || strings.TrimSpace(task.Kind) == "" {
		return entity.MemoryTaskKindExtract
	}
	return task.Kind
}

// memoryTaskRetryDelay applies bounded exponential backoff using the attempt
// count incremented when the task lease was claimed.
func memoryTaskRetryDelay(attemptCount int) time.Duration {
	delay := memoryTaskRetryInitialDelay
	for attempt := 1; attempt < attemptCount && delay < memoryTaskRetryMaxDelay; attempt++ {
		delay *= 2
		if delay >= memoryTaskRetryMaxDelay {
			return memoryTaskRetryMaxDelay
		}
	}
	return delay
}

type memoryLeaseKey struct{}

func memoryTaskContextError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if expiry, ok := ctx.Value(memoryLeaseKey{}).(*atomic.Int64); ok && memoryNow().UnixNano() >= expiry.Load() {
		return dao.ErrMemoryTaskLeaseLost
	}
	return nil
}

// startMemoryLease keeps both source writes and worker passes fenced.
func (s *MemoryMessageService) startMemoryLease(ctx context.Context, task *entity.MemoryTask, owner string) (context.Context, func(), <-chan error) {
	runCtx, cancel := context.WithCancel(ctx)
	expiry := &atomic.Int64{}
	expiry.Store(task.LeaseExpiresAt.UnixNano())
	runCtx = context.WithValue(runCtx, memoryLeaseKey{}, expiry)
	done := make(chan struct{})
	errCh := make(chan error, 1)
	go func() {
		defer close(done)
		s.renewMemoryTaskLease(runCtx, cancel, task.TaskID, owner, *task.LeaseExpiresAt, errCh)
	}()
	return runCtx, func() { cancel(); <-done }, errCh
}

// renewMemoryTaskLease retries transient renewal failures while the last
// confirmed lease has time for another attempt, and cancels execution when
// ownership is lost or the lease is too close to expiry.
func (s *MemoryMessageService) renewMemoryTaskLease(ctx context.Context, cancel context.CancelFunc, taskID, leaseOwner string, leaseExpiresAt time.Time, errCh chan<- error) {
	ticker := time.NewTicker(memoryTaskLeaseRenewInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			renewCtx, renewCancel := context.WithTimeout(ctx, memoryTaskLeaseRenewTimeout)
			expiry, err := s.memoryTaskDAO.RenewLease(renewCtx, s.memories.db, taskID, leaseOwner, memoryNow, memoryTaskLeaseTTL)
			renewCancel()
			if err == nil {
				leaseExpiresAt = expiry
				if deadline, ok := ctx.Value(memoryLeaseKey{}).(*atomic.Int64); ok {
					deadline.Store(expiry.UnixNano())
				}
				continue
			}
			if !errors.Is(err, dao.ErrMemoryTaskLeaseLost) && memoryNow().Add(memoryTaskLeaseRenewInterval).Before(leaseExpiresAt) {
				common.Warn(fmt.Sprintf("memory: renew task %s lease failed, will retry", taskID), zap.Error(err))
				continue
			}
			select {
			case errCh <- fmt.Errorf("memory: renew task %s lease: %w", taskID, err):
			default:
			}
			cancel()
			return
		}
	}
}

// resumeMemoryTask advances from the last durable checkpoint through
// completion without consulting the generic task progress projection.
func (s *MemoryMessageService) resumeMemoryTask(ctx context.Context, task *entity.MemoryTask, leaseOwner string) error {
	var (
		msg         MemoryMessage
		inputLoaded bool
	)
	loadInput := func() error {
		if inputLoaded {
			return nil
		}
		var err error
		if raw, _ := task.Input["raw_source"].(bool); raw {
			msg, err = s.loadRawTaskInput(ctx, task)
		} else {
			msg, err = memoryMessageFromTaskInput(task.Input)
		}
		if err != nil {
			return fmt.Errorf("%w: decode task %s input: %v", errPermanentMemoryTask, task.TaskID, err)
		}
		inputLoaded = true
		return nil
	}

	for {
		if err := memoryTaskContextError(ctx); err != nil {
			return err
		}
		if raw, _ := task.Input["raw_source"].(bool); raw {
			if err := s.rawTaskSourceValid(ctx, task); err != nil {
				return err
			}
		}
		switch task.State {
		case entity.MemoryTaskStatePending:
			if err := loadInput(); err != nil {
				return err
			}
			prepared, _ := task.Input[memorySourcePreparationKey].(bool)
			if !prepared {
				if err := s.verifyLegacyMemorySource(ctx, task); err != nil {
					return err
				}
			}
			extraction, extractErr := s.extractMemoryTask(ctx, task, msg)
			if extractErr != nil {
				return extractErr
			}
			encoded, encodeErr := encodeMemoryExtraction(extraction)
			if encodeErr != nil {
				return fmt.Errorf("memory: encode task %s extraction: %w", task.TaskID, encodeErr)
			}
			updated, persistErr := s.memoryTaskDAO.PersistExtraction(ctx, s.memories.db, task.TaskID, leaseOwner, memoryNow, encoded)
			if persistErr != nil {
				return fmt.Errorf("memory: persist task %s extraction: %w", task.TaskID, persistErr)
			}
			if !updated {
				return fmt.Errorf("memory: task %s lost its lease before extraction checkpoint", task.TaskID)
			}
			task.Extraction = encoded
			task.State = entity.MemoryTaskStateExtracted
			_ = s.updateTaskProgress(ctx, task, 0.5, fmt.Sprintf("Extracted %d messages from raw dialogue.", len(extraction)))

		case entity.MemoryTaskStateExtracted:
			if err := loadInput(); err != nil {
				return err
			}
			// Python raises when the extraction cannot be embedded, so the
			// task fails (and retries while attempts remain) instead of
			// completing with an empty memory.
			if err := s.storeMemoryTaskExtraction(ctx, task, msg); err != nil {
				return err
			}
			updated, storeErr := s.memoryTaskDAO.MarkStored(ctx, s.memories.db, task.TaskID, leaseOwner, memoryNow)
			if storeErr != nil {
				return fmt.Errorf("memory: mark task %s stored: %w", task.TaskID, storeErr)
			}
			if !updated {
				return fmt.Errorf("memory: task %s before storage checkpoint: %w", task.TaskID, dao.ErrMemoryTaskLeaseLost)
			}
			task.State = entity.MemoryTaskStateStored
			if s.memories.effectiveIngestConfig().WriteTopics {
				mem, cfgErr := s.memories.getMemoryConfig(ctx, task.MemoryID)
				if cfgErr != nil || mem.Memory.MemoryType == dao.MemoryTypeRaw {
					continue
				}
				// The session's own order is a property no fact row carries: one
				// statement is one claim, and a question about the order the user
				// raised things cannot be answered from claims alone. Derive it
				// here, where the transcript is in hand and the order is known.
				s.storeSessionTopics(ctx, mem, msg, task)
			}

		case entity.MemoryTaskStateStored:
			return s.completeExtraction(ctx, task, leaseOwner)

		case entity.MemoryTaskStateCompleted, entity.MemoryTaskStateFailed:
			return nil
		default:
			return fmt.Errorf("%w: task %s has unknown state %q", errPermanentMemoryTask, task.TaskID, task.State)
		}
	}
}

// extractMemoryTask executes the LLM stage and materializes retry-stable output.
func (s *MemoryMessageService) extractMemoryTask(ctx context.Context, task *entity.MemoryTask, msg MemoryMessage) ([]extractedMemory, error) {
	if s.memories == nil {
		return nil, errors.New("memory: memory service is not initialized")
	}
	mem, err := s.memories.getMemoryConfig(ctx, task.MemoryID)
	if err != nil {
		return nil, classifyMemoryTaskDependencyError(err)
	}
	// Attribute the extraction's model usage to the memory owner: the
	// scheduler context carries no identity, so without this stamp the
	// usage rows from the LLM and embedding calls below would record an
	// empty user_id and user_email.
	ctx = permission.WithIdentity(ctx, mem.Memory.UserID, mem.Memory.TenantID)
	memoryTypes := mem.MemoryType
	if len(memoryTypes) == 0 {
		memoryTypes = dao.GetMemoryTypeHuman(mem.Memory.MemoryType)
	}
	kinds := resolveMemoryCompileKinds(memoryTypes)
	if len(kinds) == 0 && dao.MemoryTypeNeedsFactsBackfill(mem.Memory.MemoryType) {
		// A row written before the pipelines were collapsed carries a notes bit
		// and no facts bit. Decoding it yields no compile kind, and returning
		// here marks the task complete with zero rows: the memory looks
		// extracted while nothing was ever written. The migration backfills
		// these rows; this keeps one working until it runs.
		common.Warn(fmt.Sprintf("memory: %s carries a legacy memory_type (%d); extracting as memory_facts",
			mem.ID, mem.Memory.MemoryType))
		kinds = append([]string(nil), MemoryCompileKinds...)
	}
	if len(kinds) == 0 {
		return []extractedMemory{}, nil
	}

	extracted, err := s.extractByLLM(ctx, mem, kinds, msg, task)
	if err != nil {
		if errors.Is(err, errMemoryChatCall) {
			// A failed model call says nothing about the conversation, and the
			// window it covered is never revisited once the task completes: the
			// rows it would have produced become permanently unreachable. Retry
			// the task with backoff instead of completing it with no rows; the
			// attempt cap turns a lasting failure into a visible task failure.
			common.Warn(fmt.Sprintf("memory: chat model call failed while extracting task %s: %v", task.TaskID, err))
		}
		return nil, err
	}
	materialized := materializeMemoryExtraction(ctx, extracted, memoryReferenceTime(msg), s.kvrocksClient)
	// Dedupe repeats before the checkpoint is persisted: one message often yields
	// the same statement twice, and a resumed task must not store it twice.
	return dedupeExtractedFacts(materialized), nil
}

// storeMemoryTaskExtraction embeds and stores a previously checkpointed result.
func (s *MemoryMessageService) storeMemoryTaskExtraction(ctx context.Context, task *entity.MemoryTask, msg MemoryMessage) error {
	extracted, err := decodeMemoryExtraction(task.Extraction)
	if err != nil {
		return fmt.Errorf("%w: decode task %s extraction: %v", errPermanentMemoryTask, task.TaskID, err)
	}
	if len(extracted) == 0 {
		return nil
	}
	if s.memories == nil {
		return errors.New("memory: memory service is not initialized")
	}
	extracted = dedupeExtractedFacts(extracted)
	if len(extracted) == 0 {
		return nil
	}
	mem, err := s.memories.getMemoryConfig(ctx, task.MemoryID)
	if err != nil {
		return classifyMemoryTaskDependencyError(err)
	}
	// Same identity stamp as extractMemoryTask: the embedding call below
	// must be attributed to the memory owner.
	ctx = permission.WithIdentity(ctx, mem.Memory.UserID, mem.Memory.TenantID)
	messages := make([]map[string]any, 0, len(extracted))
	for _, item := range extracted {
		messages = append(messages, buildExtractedMessage(task.SourceID, task.MemoryID, msg, item))
	}
	vectors, err := s.embedAndSaveMessagesWithVectors(ctx, mem, messages)
	if err != nil {
		return classifyMemoryTaskDependencyError(err)
	}
	// The networks are written after the facts they describe: the links have to
	// point at message ids that now exist. A failure here degrades recall, never
	// the extraction itself, so it is logged and not retried.
	//
	// The entity pass resolves spellings against what the memory already knows,
	// so it reads the candidate rows once for the whole batch (see
	// memory_entity_resolver.go). A resolver that cannot read them degrades to
	// the plain canonical key instead of failing the extraction.
	// Entity and link rows are stamped with the same clock as the facts they
	// describe, so an imported turn does not scatter 2024 facts across a 2026
	// graph.
	reference := memoryReferenceTime(msg)
	now := reference.Format(memoryTimeLayout)
	writeLinks := s.memories.effectiveGraphConfig().WriteLinks
	var recent []memoryRecentRow
	if writeLinks {
		recent = s.loadRecentMemoryRows(ctx, mem, factTypesOf(extracted), memoryRecentRowWindow)
	}
	resolver := s.resolveMemoryEntities(ctx, mem, entityNamesOf(extracted), now)
	s.upsertMemoryEntities(ctx, mem, msg, memoryEntitiesFromItems(extracted, resolver), reference)
	if writeLinks {
		s.writeMemoryLinks(ctx, mem, msg, extracted, vectors, recent, now)
	}
	return nil
}

// extractByLLM runs the built-in memory pipelines selected by the memory's
// configured types.
//
// Each pipeline is a knowledge-compilation template (memory_facts) executed by
// the compiler: this worker only supplies the
// conversation, the memory's model settings and the memory-level prompt
// customization. Adding or retuning a memory type is a template change, not a
// change here.
func (s *MemoryMessageService) extractByLLM(ctx context.Context, mem *CreateMemoryResponse, kinds []string, msg MemoryMessage, task *entity.MemoryTask) ([]extractedMemory, error) {
	// Every turn carries its own time: that is the reference for relative dates.
	// Without it the template would have to guess "yesterday" from the model's
	// clock. A batched session renders as one multi-turn transcript, so a later
	// turn can refine or contradict an earlier one inside a single extraction.
	turns := msg.turns()
	// The compiler stamps provenance with the chunk id; the task id identifies
	// the conversation, and each window adds its own index.
	taskID := task.TaskID

	// llm_id is authoritative (backfilled to a tenant_model UUID or gp- group
	// reference); the legacy tenant_llm_id column is no longer read.
	llmRef := mem.LLMID
	runCtx := permission.WithTenantID(ctx, mem.TenantID)
	_ = s.updateTaskProgress(ctx, task, 0.15, "Prepared conversation and models.")

	// The conversation is handed over as windows and each window gets its own
	// extraction call (the compile stage is told ChunksPerBatch=1). Extraction
	// volume is what decides whether a specific number, date or name survives:
	// packing eighty windows into one call makes the model summarise the
	// conversation instead of extracting it. Duplicates that per-window calls
	// produce are merged afterwards by the compile stage's LLM-judged dedup and,
	// across conversations, by consolidation.
	earlier := s.memorySessionContext(ctx, mem, msg, task.SourceID)
	var chunks []kccommon.Chunk
	var windowSources map[string]memoryFactSource
	if msg.Origin == memorypkg.OriginHook {
		chunks, windowSources = hookFactsChunks(taskID, turns, earlier, memoryScopeContext(mem))
	} else {
		conversation := renderFactsTranscript(turns)
		windows := splitMemoryWindows(conversation, s.memories.effectiveIngestConfig().WindowChars)
		if len(windows) == 0 {
			windows = []string{conversation}
		}
		windowSources = memoryWindowSources(taskID, conversation, turns, windows)
		for i := range windows {
			source := windowSources[fmt.Sprintf("%s#%d", taskID, i)]
			windows[i] = memoryWindowPromptText(source, turns)
		}
		chunks = memoryConversationChunks(taskID, windows, earlier, memoryScopeContext(mem))
	}
	clock := msg.lastTurnAt()
	if !clock.valid {
		clock.at = memoryNow()
	}
	collected := make([]extractedMemory, 0, len(kinds))
	for _, kind := range kinds {
		items, err := s.compileMemoryKind(runCtx, mem, kind, chunks, llmRef, taskID, clock, windowSources)
		if err != nil {
			// A model that cannot be resolved (deleted, no access, malformed
			// provider config) will never resolve on retry: keep it permanent.
			if errors.Is(err, errModelConfigUnavailable) {
				return nil, err
			}
			return nil, err
		}
		collected = append(collected, items...)
	}
	return collected, nil
}

// memoryEarlierContextPrelude marks text the compiler must read but not extract
// from: the earlier turns of the same session, which are how a later turn's
// "the same one" or "that approach" becomes a statement with a referent.
const memoryEarlierContextPrelude = "Earlier conversation (context only — do not extract from it):\n"

// memoryWindowHeader labels one window among several, so a batch the compiler
// packs from two windows still shows which text is contiguous.
const memoryWindowHeader = "Conversation window %d/%d:\n"

// memoryScopeHeader labels the memory's own scope. hindsight's retain request
// carries the same line ahead of the chunk ("Context: ..."), and it is what lets
// the extractor read "the app" as the bank's subject instead of leaving the
// reference in the statement for a reader who no longer has the conversation.
const memoryScopeHeader = "Context: "

// memoryConversationChunks cuts a conversation into the chunks the compiler
// batches over: one per window, each cut at a turn or sentence boundary, with
// the session's earlier turns attached to the first as read-only context and the
// memory's scope carried on every window (hindsight's per-request `Context:`
// line).
func memoryConversationChunks(sourceID string, windows []string, earlier, scope string) []kccommon.Chunk {
	earlier = strings.TrimSpace(earlier)
	chunks := make([]kccommon.Chunk, 0, len(windows))
	for i, window := range windows {
		if window == "" && len(windows) > 1 {
			continue
		}
		if len(chunks) == 0 && earlier != "" {
			window = memoryEarlierContextPrelude + earlier + "\n\n" + window
		}
		if len(windows) > 1 {
			window = fmt.Sprintf(memoryWindowHeader, i+1, len(windows)) + window
		}
		if scope != "" {
			window = memoryScopeHeader + scope + "\n\n" + window
		}
		chunks = append(chunks, kccommon.Chunk{
			ID:   fmt.Sprintf("%s#%d", sourceID, i),
			Text: window,
		})
	}
	return chunks
}

func materializeMemoryExtraction(ctx context.Context, extracted []extractedMemory, reference time.Time, kv *kvrocks.Client) []extractedMemory {
	anchor := reference.Format(memoryTimeLayout)
	materialized := make([]extractedMemory, len(extracted))
	for i, item := range extracted {
		item.MessageID = generateRawMessageID(ctx, kv)
		item.ValidAt = formatMemoryTime(item.ValidAt, reference)
		// A fact cannot start being true after the turn that states it, but the
		// extractor resolves bare dates ("March 29") against its own calendar and
		// answers with the current year. Clamping to the turn keeps the stored
		// timeline ordered by conversation instead of by extraction day, which is
		// what the reading side compares when it has to pick the latest version.
		if parsed, err := time.ParseInLocation(memoryTimeLayout, item.ValidAt, time.Local); err == nil && parsed.After(reference) {
			item.ValidAt = anchor
		}
		// A future occurrence still belongs to the event's own timeline.
		item.OccurredStart, _ = normalizeMemoryTime(item.OccurredStart)
		// An ended event keeps its end; a missing one stays missing (the event is
		// still going on) and is not replaced by the extraction clock.
		item.OccurredEnd, _ = normalizeMemoryTime(item.OccurredEnd)
		// An invalid_at the model made up normalizes to "", which persists as
		// nil and leaves the memory valid (Python stores nothing via
		// fallback=""). Falling back to reference here would instead expire the
		// memory at extraction time. valid_at keeps its reference fallback above.
		item.InvalidAt, _ = normalizeMemoryTime(item.InvalidAt)
		materialized[i] = item
	}
	return materialized
}

// memoryReferenceTime is the clock a turn's facts are anchored to: the turn's
// own time when the client supplied one (imported history), otherwise the
// moment extraction runs (a live turn).
func memoryReferenceTime(msg MemoryMessage) time.Time {
	if clock := msg.lastTurnAt(); clock.valid {
		return clock.at.In(time.Local)
	}
	return memoryNow()
}

// encodeMemoryExtraction converts typed extraction output to the JSON column type.
func encodeMemoryExtraction(extracted []extractedMemory) (entity.JSONSlice, error) {
	checkpoint := make([]memoryExtractionCheckpoint, len(extracted))
	for i, item := range extracted {
		checkpoint[i] = memoryExtractionCheckpoint{
			MessageID:     strconv.FormatInt(item.MessageID, 10),
			MessageType:   item.MessageType,
			Meta:          item.Meta,
			Content:       item.Content,
			ValidAt:       item.ValidAt,
			InvalidAt:     item.InvalidAt,
			OccurredStart: item.OccurredStart,
			OccurredEnd:   item.OccurredEnd,
		}
	}
	data, err := json.Marshal(checkpoint)
	if err != nil {
		return nil, err
	}
	var encoded entity.JSONSlice
	if err = json.Unmarshal(data, &encoded); err != nil {
		return nil, err
	}
	return encoded, nil
}

// decodeMemoryExtraction restores typed extraction output from its checkpoint.
func decodeMemoryExtraction(encoded entity.JSONSlice) ([]extractedMemory, error) {
	data, err := json.Marshal(encoded)
	if err != nil {
		return nil, err
	}
	var checkpoint []memoryExtractionCheckpoint
	if err = json.Unmarshal(data, &checkpoint); err != nil {
		return nil, err
	}
	extracted := make([]extractedMemory, len(checkpoint))
	for i, item := range checkpoint {
		messageID, parseErr := strconv.ParseInt(item.MessageID, 10, 64)
		if parseErr != nil {
			return nil, fmt.Errorf("parse message id %q: %w", item.MessageID, parseErr)
		}
		extracted[i] = extractedMemory{
			MessageID:     messageID,
			MessageType:   item.MessageType,
			Meta:          item.Meta,
			Content:       item.Content,
			ValidAt:       item.ValidAt,
			InvalidAt:     item.InvalidAt,
			OccurredStart: item.OccurredStart,
			OccurredEnd:   item.OccurredEnd,
		}
	}
	return extracted, nil
}

// memoryMessageFromTaskInput reads the dialogue persisted with the durable task.
func memoryMessageFromTaskInput(input entity.JSONMap) (MemoryMessage, error) {
	msg := MemoryMessage{
		UserID:                 stringFromJSONMap(input, "user_id"),
		AgentID:                stringFromJSONMap(input, "agent_id"),
		SessionID:              stringFromJSONMap(input, "session_id"),
		UserInput:              stringFromJSONMap(input, "user_input"),
		AgentResponse:          stringFromJSONMap(input, "agent_response"),
		CreatedAt:              stringFromJSONMap(input, "conversation_at"),
		OriginalConversationAt: stringFromJSONMap(input, "original_conversation_at"),
		Turns:                  turnsFromTaskInput(input["turns"]),
		Origin:                 stringFromJSONMap(input, "origin"),
		Host:                   stringFromJSONMap(input, "host"),
	}
	if msg.AgentID == "" {
		return MemoryMessage{}, errors.New("agent_id is required")
	}
	if epoch := memoryInt64Param(input["conversation_at_unix"]); epoch != 0 {
		msg.anchorAt = time.Unix(epoch, 0).In(time.Local)
	}
	if clock := msg.lastTurnAt(); clock.valid {
		msg.CreatedAt = clock.at.In(time.Local).Format(memoryTimeLayout)
		msg.OriginalConversationAt = clock.original
	}
	return msg, nil
}

// turnsFromTaskInput decodes the optional session batch carried by a task. The
// value arrives either as the decoded JSON form ([]any of map[string]any) or as
// the typed form a test builds, so both are accepted.
func turnsFromTaskInput(value any) []MemoryTurn {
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
	for _, turn := range raw {
		mt := MemoryTurn{
			UserInput:              stringFromJSONMap(turn, "user_input"),
			AgentResponse:          stringFromJSONMap(turn, "agent_response"),
			CreatedAt:              stringFromJSONMap(turn, "conversation_at"),
			OriginalConversationAt: stringFromJSONMap(turn, "original_conversation_at"),
			TurnStatus:             stringFromJSONMap(turn, "turn_status"),
		}
		if rawProgress, ok := turn["progress"]; ok && rawProgress != nil {
			if encoded, err := json.Marshal(rawProgress); err == nil {
				_ = json.Unmarshal(encoded, &mt.Progress)
			}
		}
		if rawExec, ok := turn["execution"]; ok && rawExec != nil {
			if encoded, err := json.Marshal(rawExec); err == nil {
				_ = json.Unmarshal(encoded, &mt.Execution)
			}
		}
		if omitted, ok := turn["execution_omitted"]; ok && omitted != nil {
			mt.ExecutionOmitted = int(memoryFloatParam(omitted, 0))
		}
		if rawAtt, ok := turn["attachments"]; ok && rawAtt != nil {
			if encoded, err := json.Marshal(rawAtt); err == nil {
				_ = json.Unmarshal(encoded, &mt.Attachments)
			}
		}
		turns = append(turns, mt)
	}
	return turns
}

// stringFromJSONMap returns the named string value or an empty string.
func stringFromJSONMap(values entity.JSONMap, key string) string {
	value, _ := values[key].(string)
	return value
}

// buildExtractedMessage builds the persisted envelope for one materialized
// memory item. Field set matches buildRawMessage except message_type and
// source_id, which listMemoryMessages uses to aggregate extracts.
func buildExtractedMessage(sourceID int64, memoryID string, msg MemoryMessage, item extractedMemory) map[string]any {
	for i := range item.Meta.Sources {
		item.Meta.Sources[i].RawMessageID = strconv.FormatInt(sourceID, 10)
	}
	var storedInvalidAt any
	if item.InvalidAt != "" {
		storedInvalidAt = item.InvalidAt
	}
	mentionedAt := memoryReferenceTime(msg).Format(memoryTimeLayout)
	// valid_at is when the statement happened (occurred_start for a fact),
	// mentioned_at is when the conversation said it. A statement with no
	// occurrence window (a conversation fact, a note) is valid from the moment it
	// was said: falling back to mentioned_at keeps the time arm and the as-of
	// filter from skipping every such row, because a row with no valid_at at all
	// matches neither a range nor a recency comparison.
	validAt := strings.TrimSpace(item.ValidAt)
	if validAt == "" {
		// A fact with no separate validity anchor takes the event's own start: the
		// row became true when it happened, not when the conversation said it.
		validAt = strings.TrimSpace(item.OccurredStart)
	}
	if validAt == "" {
		validAt = mentionedAt
	}
	message := map[string]any{
		"id":           fmt.Sprintf("%s_%d", memoryID, item.MessageID),
		"message_id":   item.MessageID,
		"message_type": item.MessageType,
		// fact_type is the classification half of the consolidation merge
		// partition. It is written once here instead of being re-derived from
		// meta on every pass, so a pass can select one partition server-side.
		"fact_type":    memoryFactTypeOf(item),
		"source_id":    sourceID,
		"memory_id":    memoryID,
		"user_id":      msg.UserID,
		"agent_id":     msg.AgentID,
		"session_id":   msg.SessionID,
		"host":         msg.Host,
		"content":      item.Content,
		"valid_at":     validAt,
		"mentioned_at": mentionedAt,
		"invalid_at":   storedInvalidAt,
		"forget_at":    nil,
		"status":       true,
	}
	// The numeric companions are what the engines range-filter on: an as-of or
	// window query is a comparison on these two, not a parse of the display
	// strings. A row without an end is open-ended, so its end is the far-future
	// sentinel and a half-open query stays a plain range.
	if seconds, ok := memoryEpochSeconds(validAt); ok {
		message["valid_at_flt"] = seconds
	}
	if item.InvalidAt != "" {
		if seconds, ok := memoryEpochSeconds(item.InvalidAt); ok {
			message["invalid_at_flt"] = seconds
		}
	} else {
		message["invalid_at_flt"] = float64(memoryOpenEndEpochSeconds)
	}
	// The occurrence window is stored apart from the validity columns: it answers
	// "when did this happen" (and an ended event is still a true statement about
	// the past), while valid_at/invalid_at answer "is this still the current
	// state". Both keep a numeric companion so a window question is a range.
	if item.OccurredStart != "" {
		message["occurred_start"] = item.OccurredStart
		if seconds, ok := memoryEpochSeconds(item.OccurredStart); ok {
			message["occurred_start_flt"] = seconds
		}
	}
	if item.OccurredEnd != "" {
		message["occurred_end"] = item.OccurredEnd
		if seconds, ok := memoryEpochSeconds(item.OccurredEnd); ok {
			message["occurred_end_flt"] = seconds
		}
	}
	if !item.Meta.empty() {
		message["meta"] = encodeMemoryRowMeta(item.Meta)
	}
	return message
}

// parseMemoryExtraction ports memory.utils.msg_util.get_json_result_from_llm_response
// plus the per-type flattening in extract_by_llm. Only the configured
// extract types are collected; unparseable responses yield an empty list.

// formatMemoryTime normalizes an LLM-supplied timestamp (ISO 8601 or
// already-formatted) into memoryTimeLayout. The parsed timestamp keeps its
// own wall clock (no zone conversion). Unparseable or empty input falls
// back to the supplied time formatted in its own location (server-local
// when callers pass time.Now()).
func formatMemoryTime(value string, fallback time.Time) string {
	if normalized, ok := normalizeMemoryTime(value); ok {
		return normalized
	}
	return fallback.Format(memoryTimeLayout)
}

// isValidMemoryTime rejects years outside [1, 9999] that ES's yyyy format rejects.
func isValidMemoryTime(t time.Time) bool {
	y := t.Year()
	return y >= 1 && y <= 9999
}

// normalizeMemoryTime parses an explicit LLM-supplied timestamp without a
// runtime fallback. Its result is suitable for a stable document fingerprint.
func normalizeMemoryTime(value string) (string, bool) {
	v := strings.TrimSpace(value)
	if v == "" {
		return "", false
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
		// zone-less layouts are wall clock in the server zone the stored value
		// uses; RFC3339 carries an instant and is converted to that zone.
		parsed, err := time.ParseInLocation(layout, v, time.Local)
		if err != nil {
			continue
		}
		if !isValidMemoryTime(parsed) {
			return "", false
		}
		return parsed.In(time.Local).Format(memoryTimeLayout), true
	}
	return "", false
}

// updateTaskProgress stamps and persists the UI progress projection. Durable
// execution decisions never read this value.
func (s *MemoryMessageService) updateTaskProgress(ctx context.Context, task *entity.MemoryTask, progress float64, msg string) error {
	if s == nil || s.memoryTaskDAO == nil || task == nil || task.TaskID == "" || task.LeaseOwner == "" {
		return errors.New("memory: missing task or lease")
	}
	now := memoryNow()
	stamped := now.Format(memoryTimeLayout) + " " + msg
	if err := s.memoryTaskDAO.UpdateProgress(ctx, s.memories.db, task.TaskID, task.LeaseOwner, memoryNow, progress, stamped); err != nil {
		common.Warn("memory: update task progress failed", zap.Error(err))
		return err
	}
	return nil
}
