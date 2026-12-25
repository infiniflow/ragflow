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

// memory_consolidation.go — the observation induction layer.
//
// Extraction stores one row per statement of one conversation. Consolidation is
// the second pass that reads every stored row a memory has not merged yet and
// turns it into an observation: a restatement adds evidence to the observation
// that already says it (proof count = its source ids), a changed value rewrites
// the sentence and keeps the old one as history, a new subject creates a new
// observation, a knowledge that no longer holds is invalidated, and chatter is
// dropped. Every source row is stamped with consolidated_at (and, in its meta,
// the observation it landed in) so a retry only reads the rows that are still
// unconsolidated.
//
// The pass has three model exchanges (see memory_consolidation_prompt.go):
// screening (optional, the memory's decision model), merging (the action set),
// and a one-pair verify that decides whether a near-duplicate statement joins an
// existing observation or stands on its own.
//
// Storage is scheme-neutral: a row carries a pass stamp and a JSON meta. The
// merge partition is derived from the row's fact_type and message_type, both of
// which are columns, so a pass selects one partition instead of filtering every
// row in Go.
//
// The partition answers "who is this knowledge about" times "is it a set of
// steps": world|assistant from the extraction template, and procedure from
// message_type. Events are not a partition of their own: an event is a statement
// with an occurrence window (occurred_start/occurred_end), which is also how
// hindsight models it.
//
// Scheduling is a durable memory task of kind "consolidate": the per-memory
// memory_consolidation row records pending work, its owner and the last result.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/permission"

	"gorm.io/gorm"
)

const (
	// memoryConsolidationCandidateTopN bounds the near-duplicate candidates one
	// created observation is compared against one pair at a time.
	memoryConsolidationCandidateTopN = 3
	// memoryConsolidationRecallExtra is how many observations the batch's own
	// similarity search may add on top of the recent window. A long conversation
	// pushes an older subject out of the window; without this extra budget the
	// model creates a second observation for it instead of updating the first.
	memoryConsolidationRecallExtra = 15
	// memoryConsolidationProbeRows bounds how many of the batch's newest rows make
	// up the probe text used to recall those observations.
	memoryConsolidationProbeRows = 6
	// memoryConsolidationCandidateSimilarity is the cosine floor a candidate must
	// clear before the verify exchange is worth a model call.
	memoryConsolidationCandidateSimilarity = 0.90
	// memoryConsolidationTriageSimilarity is the floor triage uses instead. The
	// 0.90 gate above answers "is this close enough to be the same sentence", a
	// question only an LLM can settle; triage answers the same question itself
	// and is cheap, so it must see the paraphrases a merge gate would discard.
	// Measured on BEAM: at 0.90 the judge found a restatement in 4 of 20 rows
	// while recall handed it zero candidates, so the route never fired.
	memoryConsolidationTriageSimilarity = 0.75
	// memoryConsolidationHistoryLimit bounds the previous wording an observation
	// keeps after rewrites.
	memoryConsolidationHistoryLimit = 20
	// memoryObservationType is the message_type consolidation writes. It is a
	// derived row type, not a memory pipeline: a memory is never configured to
	// "extract observations".
	memoryObservationType = "observation"
	// memoryConsolidationFailedAtLayout is the display format of the failure
	// mark, matching every other memory timestamp.
	memoryConsolidationFailedAtLayout = memoryTimeLayout
)

// The merge partitions consolidation keeps apart. One pass merges one group, and
// an observation inherits the group of the rows it merges, so an experience is
// never rewritten as a world fact.
const (
	// memoryFactTypeWorld is knowledge about the world: what is or was true.
	memoryFactTypeWorld = "world"
	// memoryFactTypeExperience is knowledge about the agent itself: what it did,
	// decided or saw. The stored value is hindsight's "experience"; the
	// extraction template still classifies those rows as "assistant", and
	// memoryFactTypeOf maps the two.
	memoryFactTypeExperience = "experience"
	// memoryFactTypeAssistant is the extraction template's name for an
	// experience. It is read (never written) so rows extracted before the rename
	// keep their partition.
	memoryFactTypeAssistant = "assistant"
	// memoryFactTypeObservation marks rows consolidation produced.
	memoryFactTypeObservation = "observation"
	// mergeShapeStatement is one sentence of knowledge.
	mergeShapeStatement = "statement"
	// mergeShapeProcedure is a repeatable way of doing something: multi-line
	// ordered steps, which never merge with a one-line statement.
	mergeShapeProcedure = "procedure"
)

// The actions a consolidation reply may carry.
const (
	consolidationActionCreate = "create"
	consolidationActionUpdate = "update"
	consolidationActionMerge  = "merge"
	consolidationActionDelete = "delete"
	consolidationActionSkip   = "skip"
)

// mergeGroupKey is the consolidation partition of a stored row: the knowledge is
// only merged with rows of the same group.
//
// fact_type is the extraction template's classification (notes rows state world
// truth, so an empty value means world). procedure comes from message_type
// because a procedure's shape is not something the model classifies — it is
// which template produced the row.
func mergeGroupKey(messageType, factType string) string {
	kind := normalizeMemoryFactType(factType)
	if strings.EqualFold(strings.TrimSpace(messageType), "procedural") {
		return kind + ":" + mergeShapeProcedure
	}
	return kind + ":" + mergeShapeStatement
}

// normalizeMemoryFactType maps a stored or extracted classification onto the two
// partition values. "assistant" is the extraction template's older spelling of
// an experience, so both spellings land in the same partition and a rename can
// never split one facet across two passes.
func normalizeMemoryFactType(factType string) string {
	switch strings.ToLower(strings.TrimSpace(factType)) {
	case memoryFactTypeExperience, memoryFactTypeAssistant:
		return memoryFactTypeExperience
	default:
		return memoryFactTypeWorld
	}
}

// memoryFactTypeOf is the classification written for one extracted row.
func memoryFactTypeOf(item extractedMemory) string {
	return normalizeMemoryFactType(item.Meta.FactType)
}

// memoryConsolidationChat calls a model with one system and one user message. It
// is a field so tests can answer without a provider.
type memoryConsolidationChat func(ctx context.Context, mem *CreateMemoryResponse, systemPrompt, userPrompt string) (string, error)

// consolidationSourceRow is one stored fact/note waiting to be merged.
type consolidationSourceRow struct {
	ID          string
	MessageID   int64
	MessageType string
	UserID      string
	AgentID     string
	SessionID   string
	Host        string
	// MergeGroup is the row's consolidation partition, derived from its message
	// type and fact_type when it is read. One pass merges one group only, so a
	// world fact is never rewritten into an experience.
	MergeGroup string
	Content    string
	// ValidAt is when the statement happened; MentionedAt is when the
	// conversation said it. A merged observation inherits the newest mention of
	// anything it was built from, which is what orders it against its sources.
	ValidAt     string
	MentionedAt string
	InvalidAt   string
	// Meta is the row's own state as stored before this pass. Stamping a merged
	// row adds the observation id to it; the fact's classification and entities
	// must survive, because nothing else keeps them.
	Meta memoryRowMeta
}

// memoryRowMeta is the per-row state the memory pipelines and the consolidation pass
// keep on a row. It is stored as JSON in the generic `meta` column, so a new
// memory pipeline adds keys here instead of a column. The values the engine must
// filter on are columns (consolidated_at, consolidation_failed_at).
type memoryRowMeta struct {
	// Sources identify the extraction windows that produced this fact. Turns
	// are window-level candidates, not a claim of exact sentence attribution.
	Sources []memoryFactSource `json:"sources,omitempty"`
	// ObservationID is set on a source row merged into an observation.
	ObservationID string `json:"observation_id,omitempty"`
	// ObservationKey is an observation's stable identity.
	ObservationKey string `json:"observation_key,omitempty"`
	// MergeGroup is set on an observation: the partition of the rows it merges.
	// Source rows do not carry it, since theirs is derived from the row itself.
	MergeGroup string `json:"merge_group,omitempty"`
	// SourceMessageIDs is an observation's evidence.
	SourceMessageIDs []int64 `json:"source_ids,omitempty"`
	// History keeps the previous wording of an observation, newest last, so a
	// rewritten value can be read back instead of being lost.
	History []string `json:"history,omitempty"`
	// TopicSeq is a topic row's 1-based position in its session's sequence. The
	// row order already carries it; the field is what makes the position readable
	// without relying on how the store happens to sort ties.
	TopicSeq int `json:"topic_seq,omitempty"`

	// Context is the memory's own scope as the row was written (its description).
	// hindsight stores a per-fact `context` for the same reason: a statement that
	// says "the app" is only readable if the reader knows which app the bank is
	// about. Empty when the memory carries no description.
	Context string `json:"context,omitempty"`
	// FactType is the extraction template's classification (world | assistant).
	// It is the merge axis, so it survives every rewrite.
	FactType string `json:"fact_type,omitempty"`
	// FactKind is the template's second axis (event | conversation). The
	// extractor already uses it to decide whether a missing window may be
	// inferred; storing it keeps that decision readable at recall time, where
	// "this row is an event with no date" and "this row is a preference" are
	// otherwise indistinguishable.
	FactKind string `json:"fact_kind,omitempty"`
	// Entities are the entity mentions the row was extracted with. The canonical
	// keys derived from them live in EntityKeys for the entity network to join on.
	Entities []string `json:"entities,omitempty"`

	// Evidence is the source wording the pipeline quoted behind the statement.
	// Without it a recalled row can only be trusted, not checked: the statement
	// is the model's sentence, the evidence is what the conversation said.
	Evidence string `json:"evidence,omitempty"`
	// EntityKeys are the canonical keys of the entities the row mentions. The
	// entity rows carry the reverse direction (their source message ids), which
	// is the join the entity network traverses; keys live in meta because a
	// memory index has no array column.
	EntityKeys []string `json:"entity_keys,omitempty"`
	// SupersededBy is the message id of the row that replaced this one.
	SupersededBy string `json:"superseded_by,omitempty"`
	// CausedBy lists the statements from the same extraction that caused this
	// one; the causal links are derived from it.
	CausedBy []string `json:"caused_by,omitempty"`
	// TimeSource records where occurred_start came from: the model's own field
	// ("model"), the row's stated wording ("stated"), or a relative phrase
	// resolved against the turn ("relative"). Empty when the row has no window.
	TimeSource string `json:"time_source,omitempty"`

	// FirstSeen and LastSeen bound an entity row's mention interval.
	FirstSeen string `json:"first_seen,omitempty"`
	LastSeen  string `json:"last_seen,omitempty"`
	// When is when a link row was written.
	When string `json:"when,omitempty"`
	// Aliases are the other spellings of an entity row's name ("ACME Inc." for
	// "Acme"). They are what makes resolution stable: the resolver compares a
	// mention against the name and its aliases, so the third spelling of a
	// company joins the row the first two built.
	Aliases []string `json:"aliases,omitempty"`

	// The endpoint of a link row (memory_links carries the same four values as
	// its own columns; here they ride in meta because the index has none).
	LinkFrom   int64   `json:"link_from,omitempty"`
	LinkTo     int64   `json:"link_to,omitempty"`
	LinkType   string  `json:"link_type,omitempty"`
	LinkWeight float64 `json:"link_weight,omitempty"`
}

// empty reports whether the row carries no state worth storing.
func (m memoryRowMeta) empty() bool {
	return m.ObservationID == "" && m.ObservationKey == "" && m.MergeGroup == "" &&
		len(m.SourceMessageIDs) == 0 && len(m.Sources) == 0 && len(m.History) == 0 && m.FactType == "" &&
		m.FactKind == "" && m.Context == "" && len(m.Entities) == 0 && m.Evidence == "" &&
		len(m.EntityKeys) == 0 && m.SupersededBy == "" &&
		len(m.CausedBy) == 0 && m.FirstSeen == "" && m.LastSeen == "" && len(m.Aliases) == 0 &&
		m.TimeSource == "" &&
		m.When == "" && m.LinkFrom == 0 && m.LinkTo == 0 && m.LinkType == "" && m.LinkWeight == 0 &&
		m.TopicSeq == 0
}

// encodeMemoryRowMeta renders a row's state for the `meta` column. An
// unencodable meta loses the state, not the row: the caller still writes the
// stamp and the content.
func encodeMemoryRowMeta(meta memoryRowMeta) string {
	encoded, err := json.Marshal(meta)
	if err != nil {
		return ""
	}
	return string(encoded)
}

// decodeMemoryRowMeta reads a row's state. An empty, malformed or non-string
// value reads as "no state".
func decodeMemoryRowMeta(value any) memoryRowMeta {
	var raw string
	switch typed := value.(type) {
	case string:
		raw = typed
	case []byte:
		raw = string(typed)
	default:
		return memoryRowMeta{}
	}
	if strings.TrimSpace(raw) == "" {
		return memoryRowMeta{}
	}
	var meta memoryRowMeta
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		return memoryRowMeta{}
	}
	return meta
}

// observationMeta is the state of an observation row: its stable key, the
// partition it belongs to, the messages that support it and the wording it
// replaced.
func observationMeta(key, mergeGroup string, sourceMessageIDs []int64, history []string) memoryRowMeta {
	return memoryRowMeta{
		ObservationKey:   key,
		MergeGroup:       mergeGroup,
		SourceMessageIDs: sourceMessageIDs,
		History:          history,
	}
}

// consolidationObservation is one observation the memory already holds.
type consolidationObservation struct {
	ID               string
	MergeGroup       string
	Key              string
	Text             string
	ValidAt          string
	ProofCount       int
	SourceMessageIDs []int64
	History          []string
	// Context is the memory scope the observation was written under. A rewrite
	// re-encodes the whole meta row, so it has to carry this through or every
	// merge would drop the scope the observation was readable by.
	Context string
}

// consolidationAction is one instruction the merge model returned, resolved
// against the rows and observations it was shown.
type consolidationAction struct {
	Action              string
	TargetObservationID string
	// Key is the identity of a created observation, already normalised.
	Key              string
	Text             string
	SourceMessageIDs []int64
	Reason           string
}

// resumeConsolidationTask runs the consolidation state machine. It has one
// working state: a claimed pending task merges everything still unconsolidated
// and then completes.
func (s *MemoryMessageService) resumeConsolidationTask(ctx context.Context, task *entity.MemoryTask, leaseOwner string) error {
	switch task.State {
	case entity.MemoryTaskStateCompleted, entity.MemoryTaskStateFailed:
		return nil
	case entity.MemoryTaskStatePending:
		return s.consolidateMemory(ctx, task, leaseOwner)
	default:
		return fmt.Errorf("%w: consolidation task %s has state %q", errPermanentMemoryTask, task.TaskID, task.State)
	}
}

// consolidateMemory is one consolidation pass.
func (s *MemoryMessageService) consolidateMemory(ctx context.Context, task *entity.MemoryTask, leaseOwner string) error {
	var acquired bool
	var requestAtStart string
	err := s.withOwnedMemoryWork(ctx, task, leaseOwner, func(tx *gorm.DB, memory *entity.Memory, current *entity.MemoryTask) (string, error) {
		if memory == nil {
			return "", gorm.ErrRecordNotFound
		}
		states := dao.NewMemoryConsolidationDAO()
		state, err := states.Get(ctx, tx, task.MemoryID)
		if err != nil {
			return "", err
		}
		active, err := s.activeConsolidation(ctx, tx, task.MemoryID, state)
		if err != nil {
			return "", err
		}
		if active != nil && active.TaskID == task.TaskID && !legacyConsolidationDuplicate(state, task, task.AttemptCount) {
			acquired, err = states.MarkRunning(ctx, tx, task.MemoryID, task.TaskID, task.AttemptCount, memoryNow())
			if err != nil {
				return "", err
			}
			if acquired {
				requestAtStart = memoryStringParam(current.Input[consolidationRequestKey])
				return "", nil
			}
		}

		// Deliveries left over from older versions can name a second
		// task for the same work. Only the durable owner can retry it.
		ok, err := s.memoryTaskDAO.Complete(ctx, tx, task, leaseOwner, "Consolidation already scheduled or finished.", memoryNow())
		if err != nil {
			return "", err
		}
		if !ok {
			return "", dao.ErrMemoryTaskLeaseLost
		}
		return "", nil
	})
	if err != nil {
		return classifyMemoryTaskDependencyError(fmt.Errorf("memory: claim consolidation state for %s: %w", task.MemoryID, err))
	}
	if !acquired {
		return nil
	}

	mem, err := s.memories.getMemoryConfig(ctx, task.MemoryID)
	if err != nil {
		return classifyMemoryTaskDependencyError(err)
	}
	ctx = permission.WithIdentity(ctx, mem.Memory.UserID, mem.Memory.TenantID)
	ctx = permission.WithTenantID(ctx, mem.TenantID)
	rows, err := s.memories.loadUnconsolidatedRows(ctx, mem)
	if err != nil {
		return fmt.Errorf("memory: load rows for consolidation: %w", err)
	}
	if len(rows) == 0 {
		return s.finishConsolidation(ctx, task, leaseOwner, "Nothing to consolidate.", false, requestAtStart)
	}
	applied, failed, err := s.consolidateBatch(ctx, mem, rows, memoryNow())
	if err != nil {
		return fmt.Errorf("memory: consolidate rows of %s: %w", mem.ID, err)
	}
	common.Info(fmt.Sprintf("memory: consolidation pass merged %d row(s) into %d observation action(s), %d row(s) could not be merged (memory %s)",
		len(rows), applied, failed, mem.ID))
	more, err := s.memories.hasUnconsolidatedRows(ctx, mem)
	if err != nil {
		return fmt.Errorf("memory: check remaining rows: %w", err)
	}
	msg := fmt.Sprintf("Consolidated %d row(s) into %d observation action(s).", len(rows), applied)
	return s.finishConsolidation(ctx, task, leaseOwner, msg, more, requestAtStart)
}

// consolidateBatch triages one batch, then merges it. Triage is the optional
// first exchange: rows it calls chatter are stamped and never reach the merge
// prompt, and rows it calls restatements attach to the observation they repeat,
// which is what keeps small talk and duplicates out of the merge context.
func (s *MemoryMessageService) consolidateBatch(ctx context.Context, mem *CreateMemoryResponse, rows []consolidationSourceRow, now time.Time) (applied, failed int, err error) {
	kept, handled, triageErr := s.triageConsolidationRows(ctx, mem, rows, now)
	if triageErr != nil {
		return 0, 0, triageErr
	}
	if handled > 0 {
		common.Info(fmt.Sprintf("memory: consolidation triage resolved %d row(s) out of %d without the merge model (memory %s)", handled, len(rows), mem.ID))
	}
	if len(kept) == 0 {
		return handled, 0, nil
	}
	applied, failed, err = s.consolidateRows(ctx, mem, kept, now)
	return applied + handled, failed, err
}

// consolidateRows sends the loaded facts in bounded model exchanges.
func (s *MemoryMessageService) consolidateRows(ctx context.Context, mem *CreateMemoryResponse, rows []consolidationSourceRow, now time.Time) (applied, failed int, err error) {
	batchSize := s.memories.effectiveConsolidationConfig().MergeBatchSize
	for start := 0; start < len(rows); start += batchSize {
		end := start + batchSize
		if end > len(rows) {
			end = len(rows)
		}
		batchApplied, batchFailed, batchErr := s.consolidateMergeExchange(ctx, mem, rows[start:end], now)
		applied += batchApplied
		failed += batchFailed
		if batchErr != nil {
			// Rows of later batches stay unconsolidated: the caller's queue picks
			// them up, so a store failure does not lose the work already applied.
			return applied, failed, batchErr
		}
	}
	return applied, failed, nil
}

// consolidateMergeExchange runs one merge exchange over one batch of one group.
// Only malformed replies split the batch. A call failure leaves its rows
// unstamped for the next task attempt.
func (s *MemoryMessageService) consolidateMergeExchange(ctx context.Context, mem *CreateMemoryResponse, rows []consolidationSourceRow, now time.Time) (applied, failed int, err error) {
	if len(rows) == 0 {
		return 0, 0, nil
	}
	if err := memoryTaskContextError(ctx); err != nil {
		return 0, 0, err
	}
	group := rows[0].MergeGroup
	observations, err := s.memories.loadObservations(ctx, mem, group)
	if err != nil {
		return 0, 0, fmt.Errorf("load observations: %w", err)
	}
	// The recent window alone loses the older observation a new row restates:
	// a long conversation pushes the subject out of the newest 60, the model
	// creates a second observation for it, and the two never merge. Recalling the
	// observations nearest to this batch keeps the cross-session link reachable.
	observations, err = s.augmentObservationsWithRecall(ctx, mem, group, rows, observations)
	if err != nil {
		return 0, 0, err
	}

	systemPrompt, userPrompt := buildConsolidationPrompt(mem, rows, observations)
	if err := memoryTaskContextError(ctx); err != nil {
		return 0, 0, err
	}
	reply, chatErr := s.consolidationChat(ctx, mem, systemPrompt, userPrompt)
	if err := memoryTaskContextError(ctx); err != nil {
		return 0, 0, err
	}
	if chatErr != nil {
		// Splitting a batch cannot fix a failed provider call. Leave all
		// unstamped rows for the durable task's retry.
		if models.IsRequestRejected(chatErr) {
			return 0, 0, fmt.Errorf("%w: %w", errPermanentMemoryTask, chatErr)
		}
		return 0, 0, classifyMemoryTaskDependencyError(chatErr)
	}
	actions, chatErr := parseConsolidationResponse(reply, rows, observations)
	if chatErr != nil {
		if len(rows) == 1 {
			if markErr := s.markConsolidationFailure(ctx, mem, rows, now, chatErr); markErr != nil {
				return 0, 1, markErr
			}
			common.Warn(fmt.Sprintf("memory: consolidation could not merge a row of %s and marked it: %v", mem.ID, chatErr))
			return 0, 1, nil
		}
		common.Warn(fmt.Sprintf("memory: consolidation retrying %d row(s) of %s in halves: %v", len(rows), mem.ID, chatErr))
		mid := len(rows) / 2
		leftApplied, leftFailed, leftErr := s.consolidateMergeExchange(ctx, mem, rows[:mid], now)
		if leftErr != nil {
			return leftApplied, leftFailed, leftErr
		}
		rightApplied, rightFailed, rightErr := s.consolidateMergeExchange(ctx, mem, rows[mid:], now)
		return leftApplied + rightApplied, leftFailed + rightFailed, rightErr
	}

	applied, err = s.applyConsolidation(ctx, mem, rows, observations, actions, now)
	return applied, 0, err
}

// loadUnconsolidatedRows reads the oldest fact/note rows a memory has not merged
// yet. Observations themselves are excluded: they are the output of this pass,
// never its input.
func (s *MemoryService) loadUnconsolidatedRows(ctx context.Context, mem *CreateMemoryResponse) ([]consolidationSourceRow, error) {
	if s == nil || s.docEngine == nil {
		return nil, errors.New("message store is not initialized")
	}
	req := &enginetypes.SearchRequest{
		IndexNames: memoryRowIndexNames(mem, s.docEngine),
		Limit:      s.effectiveConsolidationConfig().BatchSize,
		SelectFields: []string{
			"id", "message_id", "message_type", "fact_type", "content",
			"valid_at", "mentioned_at", "invalid_at", "meta", "consolidation_failed_at",
			"user_id", "agent_id", "session_id", "host",
		},
		Filter: map[string]interface{}{
			"memory_id":    []string{mem.ID},
			"message_type": consolidationSourceTypes(),
			"status":       1,
			// Each exclusion is independent: already-merged rows, rows a pass
			// gave up on (they would otherwise fill the batch window and starve
			// every later row), and forgotten rows (consolidating one would
			// resurrect its statement as an observation).
			"must_not": []interface{}{
				map[string]interface{}{"exists": "consolidated_at"},
				map[string]interface{}{"exists": "consolidation_failed_at"},
				map[string]interface{}{"exists": "forget_at"},
			},
		},
		MatchExprs: []interface{}{},
		OrderBy:    (&enginetypes.OrderByExpr{}).Asc("message_id"),
	}
	result, err := s.docEngine.Search(ctx, req)
	if err != nil {
		return nil, err
	}
	if result == nil || len(result.Chunks) == 0 {
		return nil, nil
	}
	rows := make([]consolidationSourceRow, 0, len(result.Chunks))
	for _, chunk := range result.Chunks {
		meta := decodeMemoryRowMeta(chunk["meta"])
		row := consolidationSourceRow{
			ID:          memoryStringParam(chunk["id"]),
			MessageType: memoryStringParam(chunk["message_type"]),
			Content:     memoryStringParam(chunk["content"]),
			ValidAt:     memoryStringParam(chunk["valid_at"]),
			MentionedAt: memoryStringParam(chunk["mentioned_at"]),
			InvalidAt:   memoryStringParam(chunk["invalid_at"]),
			MessageID:   memoryInt64Param(chunk["message_id"]),
			UserID:      memoryStringParam(chunk["user_id"]),
			AgentID:     memoryStringParam(chunk["agent_id"]),
			SessionID:   memoryStringParam(chunk["session_id"]),
			Host:        memoryStringParam(chunk["host"]),
			Meta:        meta,
		}
		if row.MessageID == 0 {
			row.MessageID = messageIDFromDocID(row.ID)
		}
		if row.ID == "" || row.MessageID == 0 || strings.TrimSpace(row.Content) == "" {
			continue
		}
		// A row a pass could not merge stays out of every batch until an
		// operator resets it, so one bad row cannot burn the whole retry budget.
		if memoryRowFailed(chunk) {
			continue
		}
		// fact_type is a column; rows written before it existed fall back to the
		// classification they carry in meta.
		factType := memoryStringParam(chunk["fact_type"])
		if strings.TrimSpace(factType) == "" {
			factType = meta.FactType
		}
		row.MergeGroup = mergeGroupKey(row.MessageType, factType)
		rows = append(rows, row)
	}
	// Merge one group per pass. A batch that mixed world facts with experiences
	// would let the model write "I deployed it" into the same observation as
	// "the service runs v2", which is exactly the merge hindsight keeps apart.
	// Rows of the other groups stay unconsolidated and are picked up by the next
	// pass, which the queue already schedules.
	return firstMergeGroupBatch(rows), nil
}

// memoryRowFailed reports whether a row carries the consolidation failure mark.
// The column is the mark: the same field is what the pass filters on (`exists`
// to count, `must_not exists` to reset), so there is no second copy to drift.
func memoryRowFailed(chunk map[string]interface{}) bool {
	return strings.TrimSpace(memoryStringParam(chunk["consolidation_failed_at"])) != ""
}

// firstMergeGroupBatch keeps the rows that share the first row's merge group. The
// remaining rows are left unconsolidated on purpose: the caller's queue picks
// them up in the next pass.
func firstMergeGroupBatch(rows []consolidationSourceRow) []consolidationSourceRow {
	if len(rows) == 0 {
		return nil
	}
	group := rows[0].MergeGroup
	batch := make([]consolidationSourceRow, 0, len(rows))
	for _, row := range rows {
		if row.MergeGroup == group {
			batch = append(batch, row)
		}
	}
	return batch
}

// hasUnconsolidatedRows reports whether the pass left rows behind, so the
// caller can queue the next batch instead of reporting the memory as idle.
//
// Rows marked consolidation_failed_at do not count: they are skipped by every
// pass until an operator resets them, so reporting them as work would queue a
// task that can never make progress.
func (s *MemoryService) hasUnconsolidatedRows(ctx context.Context, mem *CreateMemoryResponse) (bool, error) {
	if s == nil || s.docEngine == nil {
		return false, errors.New("message store is not initialized")
	}
	req := &enginetypes.SearchRequest{
		IndexNames:   memoryRowIndexNames(mem, s.docEngine),
		Limit:        s.effectiveConsolidationConfig().BatchSize,
		SelectFields: []string{"id", "consolidation_failed_at"},
		Filter: map[string]interface{}{
			"memory_id":    []string{mem.ID},
			"message_type": consolidationSourceTypes(),
			"status":       1,
			"must_not": []interface{}{
				map[string]interface{}{"exists": "consolidated_at"},
				map[string]interface{}{"exists": "consolidation_failed_at"},
				map[string]interface{}{"exists": "forget_at"},
			},
		},
		MatchExprs: []interface{}{},
		OrderBy:    (&enginetypes.OrderByExpr{}).Asc("message_id"),
	}
	result, err := s.docEngine.Search(ctx, req)
	if err != nil {
		return false, err
	}
	if result == nil {
		return false, errors.New("memory: missing consolidation row result")
	}
	for _, chunk := range result.Chunks {
		if !memoryRowFailed(chunk) {
			return true, nil
		}
	}
	return false, nil
}

// loadObservations reads the observations of one merge group the model may
// rewrite. The group is what keeps the partitions apart: a world-fact batch
// never sees an experience observation, so it cannot restate or rewrite one.
// memoryObservationInvalidated reports whether a stored row carries an
// invalid_at mark that removes it from the current observation set.
func memoryObservationInvalidated(row map[string]interface{}) bool {
	invalidAt := strings.TrimSpace(memoryStringParam(row["invalid_at"]))
	return invalidAt != "" && invalidAt != memoryOpenEndText
}

func (s *MemoryService) loadObservations(ctx context.Context, mem *CreateMemoryResponse, group string) ([]consolidationObservation, error) {
	if s == nil || s.docEngine == nil {
		return nil, errors.New("message store is not initialized")
	}
	cfg := s.effectiveConsolidationConfig()
	req := &enginetypes.SearchRequest{
		IndexNames:   memoryRowIndexNames(mem, s.docEngine),
		Limit:        cfg.ObservationScan,
		SelectFields: []string{"id", "valid_at", "invalid_at", "meta", "content"},
		Filter: map[string]interface{}{
			"memory_id":    []string{mem.ID},
			"message_type": []string{memoryObservationType},
			"status":       1,
			// A forgotten or invalidated observation is gone: it must not be
			// offered as a merge target nor rewritten back into the page.
			"must_not": []interface{}{
				map[string]interface{}{"exists": "forget_at"},
				map[string]interface{}{"exists": "invalid_at"},
			},
		},
		MatchExprs: []interface{}{},
		OrderBy:    (&enginetypes.OrderByExpr{}).Desc("valid_at").Desc("message_id"),
	}
	result, err := s.docEngine.Search(ctx, req)
	if err != nil {
		return nil, err
	}
	if result == nil || len(result.Chunks) == 0 {
		return nil, nil
	}
	observations := make([]consolidationObservation, 0, min(len(result.Chunks), cfg.ObservationLimit))
	for _, chunk := range result.Chunks {
		if memoryObservationInvalidated(chunk) {
			continue
		}
		meta := decodeMemoryRowMeta(chunk["meta"])
		if meta.MergeGroup != group {
			continue
		}
		observation := consolidationObservation{
			ID:               memoryStringParam(chunk["id"]),
			MergeGroup:       meta.MergeGroup,
			Key:              meta.ObservationKey,
			Text:             memoryStringParam(chunk["content"]),
			ValidAt:          memoryStringParam(chunk["valid_at"]),
			ProofCount:       len(meta.SourceMessageIDs),
			SourceMessageIDs: meta.SourceMessageIDs,
			History:          meta.History,
			Context:          meta.Context,
		}
		if observation.ID == "" || strings.TrimSpace(observation.Text) == "" {
			continue
		}
		if observation.Key == "" {
			observation.Key = observationKeyFromText(observation.Text)
		}
		observations = append(observations, observation)
		if len(observations) >= cfg.ObservationLimit {
			break
		}
	}
	return observations, nil
}

// augmentObservationsWithRecall adds the observations nearest to this batch to
// the recent window, so a row that extends an older subject can still reach it.
// One embedding call per batch; a memory without an embedding model keeps the
// recent window unchanged.
func (s *MemoryMessageService) augmentObservationsWithRecall(ctx context.Context, mem *CreateMemoryResponse, group string, rows []consolidationSourceRow, observations []consolidationObservation) ([]consolidationObservation, error) {
	if s == nil || len(rows) == 0 {
		return observations, nil
	}
	seen := make(map[string]struct{}, len(observations))
	recentIDs := make([]string, 0, len(observations))
	out := make([]consolidationObservation, 0, len(observations))
	for _, observation := range observations {
		seen[observation.ID] = struct{}{}
		recentIDs = append(recentIDs, observation.ID)
		out = append(out, observation)
	}
	probe := consolidationProbeText(rows)
	if probe == "" {
		return out, nil
	}
	candidates, err := s.recallObservationCandidates(ctx, mem, group, probe, memoryConsolidationCandidateSimilarity, memoryConsolidationRecallExtra, recentIDs)
	if err != nil {
		return nil, err
	}
	for _, candidate := range candidates {
		if _, duplicate := seen[candidate.ID]; duplicate {
			continue
		}
		seen[candidate.ID] = struct{}{}
		out = append(out, candidate)
	}
	return out, nil
}

// consolidationProbeText is the batch's searchable gist: the newest rows, capped
// so one long batch does not push the embedding past its window.
func consolidationProbeText(rows []consolidationSourceRow) string {
	parts := make([]string, 0, len(rows))
	for index := len(rows) - 1; index >= 0 && len(parts) < memoryConsolidationProbeRows; index-- {
		content := strings.TrimSpace(rows[index].Content)
		if content == "" {
			continue
		}
		parts = append(parts, content)
	}
	return strings.Join(parts, " | ")
}

// recallObservationCandidates finds the observations a statement may restate.
// It is a vector search over the memory's observations, filtered to one merge
// group; a memory without an embedding model simply has no candidates, and the
// statement becomes a new observation.
func (s *MemoryMessageService) recallObservationCandidates(ctx context.Context, mem *CreateMemoryResponse, group, statement string, similarity float64, limit int, excludedIDs []string) ([]consolidationObservation, error) {
	if s == nil || s.memories == nil || s.memories.docEngine == nil || mem == nil || strings.TrimSpace(statement) == "" {
		return nil, nil
	}
	denseExpr, err := s.memories.memoryMessageDenseExpr(ctx, statement, &mem.Memory,
		limit, similarity)
	if err != nil {
		if isTemporaryConsolidationProviderError(err) {
			return nil, err
		}
		if leaseErr := memoryTaskContextError(ctx); leaseErr != nil {
			return nil, leaseErr
		}
		common.Warn(fmt.Sprintf("memory: could not embed a statement for candidate recall in %s: %v", mem.ID, err))
		return nil, nil
	}
	// Exclude recent observations before selecting the nearest candidates so
	// they cannot use up the supplemental recall budget.
	exclusions := []map[string]interface{}{
		{"exists": "forget_at"},
		{"exists": "invalid_at"},
	}
	if len(excludedIDs) != 0 {
		exclusions = append(exclusions, map[string]interface{}{"id": excludedIDs})
	}
	result, err := s.memories.docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames:   memoryRowIndexNames(mem, s.memories.docEngine),
		Limit:        limit * 4,
		SelectFields: []string{"id", "valid_at", "invalid_at", "meta", "content"},
		Filter: map[string]interface{}{
			"memory_id":    []string{mem.ID},
			"message_type": []string{memoryObservationType},
			"status":       1,
			"must_not":     exclusions,
		},
		MatchExprs: []interface{}{denseExpr},
	})
	if err != nil {
		common.Warn(fmt.Sprintf("memory: candidate recall failed for %s, writing a new observation: %v", mem.ID, err))
		return nil, nil
	}
	if result == nil || len(result.Chunks) == 0 {
		return nil, nil
	}
	candidates := make([]consolidationObservation, 0, limit)
	for _, chunk := range result.Chunks {
		if memoryObservationInvalidated(chunk) {
			continue
		}
		meta := decodeMemoryRowMeta(chunk["meta"])
		if meta.MergeGroup != group {
			continue
		}
		text := memoryStringParam(chunk["content"])
		if text == "" {
			continue
		}
		candidates = append(candidates, consolidationObservation{
			ID:               memoryStringParam(chunk["id"]),
			MergeGroup:       meta.MergeGroup,
			Key:              meta.ObservationKey,
			Text:             text,
			ValidAt:          memoryStringParam(chunk["valid_at"]),
			ProofCount:       len(meta.SourceMessageIDs),
			SourceMessageIDs: meta.SourceMessageIDs,
			History:          meta.History,
			Context:          meta.Context,
		})
		if len(candidates) >= limit {
			break
		}
	}
	return candidates, nil
}

// verifyMerge returns the first accepted observation. A temporary model
// failure leaves the source eligible for the durable task's next attempt.
func (s *MemoryMessageService) verifyMerge(ctx context.Context, mem *CreateMemoryResponse, statement string, candidates []consolidationObservation) (*consolidationObservation, error) {
	if s.mergeChat == nil {
		return nil, nil
	}
	for i := range candidates {
		if err := memoryTaskContextError(ctx); err != nil {
			return nil, err
		}
		systemPrompt, userPrompt := buildMergeDecisionPrompt(statement, candidates[i])
		reply, err := s.mergeChat(ctx, mem, systemPrompt, userPrompt)
		if leaseErr := memoryTaskContextError(ctx); leaseErr != nil {
			return nil, leaseErr
		}
		if memoryChatTransient(err) {
			return nil, err
		}
		if err != nil {
			common.Warn(fmt.Sprintf("memory: merge verification unavailable in %s: %v", mem.ID, err))
			return nil, nil
		}
		if parseMergeDecision(reply) {
			return &candidates[i], nil
		}
	}
	return nil, nil
}

// normalizeObservationHistory keeps the history deduplicated and bounded by the
// same rule the written meta uses, so a batch's in-memory state matches storage.
func normalizeObservationHistory(history []string) []string {
	history = stripDuplicates(history)
	if len(history) > memoryConsolidationHistoryLimit {
		history = history[len(history)-memoryConsolidationHistoryLimit:]
	}
	return history
}

// observationAfterRewrite mirrors one successful observation write into the
// batch's current state for later actions that address the same observation.
func observationAfterRewrite(target consolidationObservation, text string, sourceMessages []int64, history []string) consolidationObservation {
	target.Text = text
	target.SourceMessageIDs = sourceMessages
	target.ProofCount = len(sourceMessages)
	target.History = normalizeObservationHistory(history)
	return target
}

// refineConsolidationCandidates replaces freshly recalled observation snapshots
// with the batch's latest state and drops observations deleted earlier in the
// same batch, so verifyMerge judges the current statement rather than a stale
// stored copy.
func refineConsolidationCandidates(candidates []consolidationObservation, observationByID map[string]consolidationObservation, deletedIDs map[string]struct{}) []consolidationObservation {
	if len(candidates) == 0 {
		return candidates
	}
	refined := make([]consolidationObservation, 0, len(candidates))
	for _, candidate := range candidates {
		if _, deleted := deletedIDs[candidate.ID]; deleted {
			continue
		}
		if latest, ok := observationByID[candidate.ID]; ok {
			candidate = latest
		}
		refined = append(refined, candidate)
	}
	return refined
}

// applyConsolidation writes one batch's actions and stamps the rows they were
// built from. Both halves are idempotent: an action addresses an observation by
// id, and a row's consolidated_at is written once.
func (s *MemoryMessageService) applyConsolidation(ctx context.Context, mem *CreateMemoryResponse, rows []consolidationSourceRow, observations []consolidationObservation, actions []consolidationAction, now time.Time) (int, error) {
	if s == nil || s.memories == nil || s.memories.docEngine == nil || mem == nil {
		return 0, errors.New("memory: message store is not initialized")
	}
	indexNames := memoryRowIndexNames(mem, s.memories.docEngine)
	if len(indexNames) == 0 {
		return 0, errors.New("memory: no index for the memory's rows")
	}
	indexName := indexNames[0]
	stamp := now.Format(memoryTimeLayout)

	rowByDocID := make(map[string]consolidationSourceRow, len(rows))
	for _, row := range rows {
		rowByDocID[row.ID] = row
	}
	// Observation state is keyed by ID; keys point at that same state so an
	// action by id and an action by key see each other's writes in this batch.
	observationByID := make(map[string]consolidationObservation, len(observations))
	observationIDByKey := make(map[string]string, len(observations))
	for _, observation := range observations {
		observationByID[observation.ID] = observation
		if key := normalizeObservationKey(observation.Key); key != "" {
			observationIDByKey[key] = observation.ID
		}
	}
	deletedObservationIDs := make(map[string]struct{})
	resolveTarget := func(target string) (consolidationObservation, bool) {
		target = strings.TrimSpace(target)
		if target == "" {
			return consolidationObservation{}, false
		}
		if observation, ok := observationByID[target]; ok {
			return observation, true
		}
		id, ok := observationIDByKey[normalizeObservationKey(target)]
		if !ok {
			return consolidationObservation{}, false
		}
		if _, deleted := deletedObservationIDs[id]; deleted {
			return consolidationObservation{}, false
		}
		observation, ok := observationByID[id]
		return observation, ok
	}
	rememberObservation := func(observation consolidationObservation) {
		observationByID[observation.ID] = observation
		if key := normalizeObservationKey(observation.Key); key != "" {
			observationIDByKey[key] = observation.ID
		}
	}
	group := rows[0].MergeGroup
	batchContext := consolidationRowsContext(rows)

	assigned := make(map[string]string, len(rows)) // source doc id -> observation doc id
	skipped := make(map[string]struct{})           // rows an explicit skip/delete action disposed of
	applied := 0
	var verificationErr error
applyActions:
	for _, action := range actions {
		if err := memoryTaskContextError(ctx); err != nil {
			return applied, err
		}
		sourceDocIDs, sourceMessages := resolveActionRows(action.SourceMessageIDs, rowByDocID)
		switch action.Action {
		case consolidationActionCreate:
			text := strings.TrimSpace(action.Text)
			if text == "" || len(sourceDocIDs) == 0 {
				continue
			}
			// A statement the model treated as new may still be a near-duplicate
			// of an observation it did not choose as a target. One pair at a time
			// is cheap enough to ask, and it is the only stage that can catch a
			// restatement worded differently.
			candidates, err := s.recallObservationCandidates(ctx, mem, group, text, memoryConsolidationCandidateSimilarity, memoryConsolidationCandidateTopN, nil)
			if err != nil {
				if leaseErr := memoryTaskContextError(ctx); leaseErr != nil {
					return applied, leaseErr
				}
				verificationErr = err
				break applyActions
			}
			candidates = refineConsolidationCandidates(candidates, observationByID, deletedObservationIDs)
			target, err := s.verifyMerge(ctx, mem, text, candidates)
			if leaseErr := memoryTaskContextError(ctx); leaseErr != nil {
				return applied, leaseErr
			}
			if err != nil {
				verificationErr = err
				break applyActions
			}
			if target != nil {
				mergedTarget := *target
				if latest, ok := observationByID[mergedTarget.ID]; ok {
					mergedTarget = latest
				}
				if mergedTarget.Context == "" {
					// An observation written before rows carried a scope inherits
					// the batch's on its next rewrite.
					mergedTarget.Context = batchContext
				}
				merged := mergeMessageIDs(mergedTarget.SourceMessageIDs, sourceMessages)
				// A restatement adds evidence and leaves both the wording and
				// history alone: appending the unchanged current text to history
				// would only duplicate it.
				if err := s.rewriteObservation(ctx, mem, indexName, mergedTarget, mergedTarget.Text,
					merged, mergedTarget.History, latestSourceMentionedAt(sourceDocIDs, rowByDocID, stamp), stamp); err != nil {
					return applied, err
				}
				rememberObservation(observationAfterRewrite(mergedTarget, mergedTarget.Text, merged, mergedTarget.History))
				for _, docID := range sourceDocIDs {
					assigned[docID] = mergedTarget.ID
				}
				applied++
				continue
			}
			key := normalizeObservationKey(action.Key)
			if key == "" {
				key = observationKeyFromText(text)
			}
			attribution := commonSourceAttribution(sourceDocIDs, rowByDocID)
			docID, err := s.insertObservation(ctx, mem, group, key, text, sourceMessages,
				latestSourceValidAt(sourceDocIDs, rowByDocID, stamp),
				latestSourceMentionedAt(sourceDocIDs, rowByDocID, stamp), batchContext, stamp, attribution)
			if err != nil {
				return applied, err
			}
			for _, sourceDocID := range sourceDocIDs {
				assigned[sourceDocID] = docID
			}
			applied++

		case consolidationActionUpdate:
			target, ok := resolveTarget(action.TargetObservationID)
			if !ok || len(sourceDocIDs) == 0 {
				continue
			}
			if target.Context == "" {
				target.Context = batchContext
			}
			text := strings.TrimSpace(action.Text)
			if text == "" {
				text = target.Text
			}
			replaced := text != target.Text
			history := target.History
			if replaced {
				history = appendSlices(target.History, target.Text)
			}
			merged := mergeMessageIDs(target.SourceMessageIDs, sourceMessages)
			if err := s.rewriteObservation(ctx, mem, indexName, target, text, merged, history,
				latestSourceMentionedAt(sourceDocIDs, rowByDocID, stamp), stamp); err != nil {
				return applied, err
			}
			if replaced {
				// The value the observation used to state no longer holds, so the
				// rows that supported it are closed here. This is the supersede
				// judgement, and it belongs to this pass: extraction sees one chunk
				// and cannot know which stored value it replaces, while the merge
				// model sees both the observation and the rows that arrived.
				supersededBy := int64(0)
				if len(sourceMessages) > 0 {
					supersededBy = sourceMessages[0]
				}
				closedMeta := s.invalidateSupersededRows(ctx, mem, indexName,
					messageIDsWithout(target.SourceMessageIDs, sourceMessages), supersededBy, stamp)
				// Keep the metadata written to a batch row here so the final
				// stamp does not overwrite SupersededBy with the row's stale
				// pre-pass meta.
				for docID, meta := range closedMeta {
					if row, ok := rowByDocID[docID]; ok {
						row.Meta = meta
						rowByDocID[docID] = row
					}
				}
			}
			rememberObservation(observationAfterRewrite(target, text, merged, history))
			for _, docID := range sourceDocIDs {
				assigned[docID] = target.ID
			}
			applied++

		case consolidationActionMerge:
			target, ok := resolveTarget(action.TargetObservationID)
			if !ok || len(sourceDocIDs) == 0 {
				continue
			}
			if target.Context == "" {
				target.Context = batchContext
			}
			// A restatement adds evidence and leaves the sentence alone: the
			// wording already says it, and rewriting it would only churn.
			merged := mergeMessageIDs(target.SourceMessageIDs, sourceMessages)
			if err := s.rewriteObservation(ctx, mem, indexName, target, target.Text, merged, target.History,
				latestSourceMentionedAt(sourceDocIDs, rowByDocID, stamp), stamp); err != nil {
				return applied, err
			}
			rememberObservation(observationAfterRewrite(target, target.Text, merged, target.History))
			for _, docID := range sourceDocIDs {
				assigned[docID] = target.ID
			}
			applied++

		case consolidationActionDelete:
			target, ok := resolveTarget(action.TargetObservationID)
			if !ok {
				continue
			}
			if err := s.invalidateObservation(ctx, mem, indexName, target, stamp); err != nil {
				return applied, err
			}
			delete(observationByID, target.ID)
			if key := normalizeObservationKey(target.Key); key != "" && observationIDByKey[key] == target.ID {
				delete(observationIDByKey, key)
			}
			deletedObservationIDs[target.ID] = struct{}{}
			// The delete's own source rows are consumed by the invalidation:
			// stamp them below so they do not enter the next consolidation pass.
			for _, docID := range sourceDocIDs {
				skipped[docID] = struct{}{}
			}
			applied++

		case consolidationActionSkip:
			// Nothing to write: these rows are stamped consolidated below.
			for _, docID := range sourceDocIDs {
				skipped[docID] = struct{}{}
			}
		}
	}

	if err := s.stampObservationRows(ctx, mem, indexName, rowByDocID, assigned, stamp); err != nil {
		return applied, err
	}
	// Only rows an explicit skip action disposed of are stamped. A row the reply
	// never mentioned is a partial reply, not a decision: stamping it here would
	// drop its statement from consolidation forever. Leaving it unconsolidated
	// means the next pass reads it again.
	skippedRows := make([]consolidationSourceRow, 0, len(skipped))
	for _, row := range rows {
		if _, ok := skipped[row.ID]; ok {
			skippedRows = append(skippedRows, row)
		}
	}
	if err := s.markRowsConsolidated(ctx, mem, skippedRows, now); err != nil {
		return applied, err
	}

	return applied, verificationErr
}

// resolveActionRows turns the model's message ids into the batch's doc ids. Ids
// outside the batch are dropped, so a hallucinated id cannot invent evidence.
func resolveActionRows(messageIDs []int64, rowByDocID map[string]consolidationSourceRow) ([]string, []int64) {
	if len(messageIDs) == 0 {
		return nil, nil
	}
	docIDs := make([]string, 0, len(messageIDs))
	resolved := make([]int64, 0, len(messageIDs))
	seen := make(map[int64]struct{}, len(messageIDs))
	for _, messageID := range messageIDs {
		if _, duplicate := seen[messageID]; duplicate {
			continue
		}
		seen[messageID] = struct{}{}
		for docID, row := range rowByDocID {
			if row.MessageID != messageID {
				continue
			}
			docIDs = append(docIDs, docID)
			resolved = append(resolved, messageID)
			break
		}
	}
	return docIDs, resolved
}

// latestSourceValidAt is when the merged statement became true: the newest of
// the rows it was built from. Stamping an observation with the consolidation
// clock instead would label a 2024 turn's statement as today's news and win
// every "latest version" comparison on the read side.
func latestSourceValidAt(sourceDocIDs []string, rowByDocID map[string]consolidationSourceRow, fallback string) string {
	latest := ""
	for _, docID := range sourceDocIDs {
		row, ok := rowByDocID[docID]
		if !ok {
			continue
		}
		if row.ValidAt > latest {
			latest = row.ValidAt
		}
	}
	if latest == "" {
		return fallback
	}
	return latest
}

// latestSourceMentionedAt is when the merged statement was last stated aloud,
// which is what orders an observation against the rows it replaced. Rows written
// before the column existed have none, so the merge is the fallback.
func latestSourceMentionedAt(sourceDocIDs []string, rowByDocID map[string]consolidationSourceRow, fallback string) string {
	latest := ""
	for _, docID := range sourceDocIDs {
		row, ok := rowByDocID[docID]
		if !ok || row.MentionedAt == "" {
			continue
		}
		if row.MentionedAt > latest {
			latest = row.MentionedAt
		}
	}
	if latest == "" {
		return fallback
	}
	return latest
}

// consolidationRowsContext is the memory scope the batch's rows were written
// under. Rows of one memory share it, so the first non-empty value speaks for
// the batch, and an observation built from them inherits it.
func consolidationRowsContext(rows []consolidationSourceRow) string {
	for _, row := range rows {
		if context := strings.TrimSpace(row.Meta.Context); context != "" {
			return context
		}
	}
	return ""
}

type sourceAttribution struct {
	UserID    string
	AgentID   string
	SessionID string
	Host      string
}

// commonSourceAttribution inherits attribution only when every source row
// agrees, so a host/agent/session filter keeps observations whose evidence is
// entirely in scope and never invents a match for mixed-scope observations.
func commonSourceAttribution(ids []string, rows map[string]consolidationSourceRow) sourceAttribution {
	var out sourceAttribution
	first := true
	for _, id := range ids {
		row, ok := rows[id]
		if !ok {
			return sourceAttribution{}
		}
		current := sourceAttribution{UserID: strings.TrimSpace(row.UserID), AgentID: strings.TrimSpace(row.AgentID), SessionID: strings.TrimSpace(row.SessionID), Host: strings.TrimSpace(row.Host)}
		if first {
			out = current
			first = false
			continue
		}
		if current.UserID != out.UserID {
			out.UserID = ""
		}
		if current.AgentID != out.AgentID {
			out.AgentID = ""
		}
		if current.SessionID != out.SessionID {
			out.SessionID = ""
		}
		if current.Host != out.Host {
			out.Host = ""
		}
	}
	return out
}

// insertObservation writes a new observation row.
func (s *MemoryMessageService) insertObservation(ctx context.Context, mem *CreateMemoryResponse, group, key, text string, sourceMessages []int64, validAt, mentionedAt, context, stamp string, attribution sourceAttribution) (string, error) {
	messageID := generateRawMessageID(ctx, s.kvrocksClient)
	docID := fmt.Sprintf("%s_%d", mem.ID, messageID)
	meta := observationMeta(key, group, sourceMessages, nil)
	meta.Context = context
	message := map[string]any{
		"id":           docID,
		"message_id":   messageID,
		"message_type": memoryObservationType,
		"fact_type":    memoryFactTypeObservation,
		"source_id":    0,
		"memory_id":    mem.ID,
		"user_id":      firstNonEmptyString(attribution.UserID, mem.Memory.UserID),
		"agent_id":     attribution.AgentID,
		"session_id":   attribution.SessionID,
		"host":         attribution.Host,
		"content":      text,
		"valid_at":     validAt,
		"mentioned_at": mentionedAt,
		"invalid_at":   nil,
		// forget_at is deliberately absent: a fresh observation must not carry a
		// tombstone column at all, and writing it (even as nil) turned a
		// forgotten row's mark into something the writer could clear.
		"status":          true,
		"meta":            encodeMemoryRowMeta(meta),
		"consolidated_at": stamp,
	}
	// The observation is a fact row, so it carries the same numeric companions
	// the extractor writes. Without them an as_of / window pushdown cannot see
	// the row at all: the range is over the companion column, not over valid_at.
	if seconds, ok := memoryEpochSeconds(validAt); ok {
		message["valid_at_flt"] = seconds
	}
	message["invalid_at_flt"] = float64(memoryOpenEndEpochSeconds)
	if err := s.saveMessageRows(ctx, mem, []map[string]any{message}); err != nil {
		return "", fmt.Errorf("insert observation %s: %w", key, err)
	}
	return docID, nil
}

// rewriteObservation stores the current wording and evidence of an observation.
func (s *MemoryMessageService) rewriteObservation(ctx context.Context, mem *CreateMemoryResponse, indexName string, target consolidationObservation, text string, sourceMessages []int64, history []string, mentionedAt, stamp string) error {
	history = normalizeObservationHistory(history)
	meta := observationMeta(target.Key, target.MergeGroup, sourceMessages, history)
	meta.Context = target.Context
	updates := map[string]interface{}{
		"content":         text,
		"mentioned_at":    mentionedAt,
		"meta":            encodeMemoryRowMeta(meta),
		"consolidated_at": stamp,
	}
	if err := s.updateConsolidationRows(ctx,
		map[string]interface{}{"id": target.ID}, updates, indexName, mem.ID); err != nil {
		return fmt.Errorf("update observation %s: %w", target.ID, err)
	}
	return nil
}

// invalidateObservation closes an observation the model deleted: it stops being
// read as current, and the row that replaced it (if any) is recorded in meta.
func (s *MemoryMessageService) invalidateObservation(ctx context.Context, mem *CreateMemoryResponse, indexName string, target consolidationObservation, stamp string) error {
	meta := observationMeta(target.Key, target.MergeGroup, target.SourceMessageIDs, target.History)
	meta.Context = target.Context
	meta.SupersededBy = consolidationActionDelete
	updates := map[string]interface{}{
		"invalid_at": stamp,
		"meta":       encodeMemoryRowMeta(meta),
	}
	if seconds, ok := memoryEpochSeconds(stamp); ok {
		updates["invalid_at_flt"] = seconds
	}
	if err := s.updateConsolidationRows(ctx,
		map[string]interface{}{"id": target.ID}, updates, indexName, mem.ID); err != nil {
		return fmt.Errorf("invalidate observation %s: %w", target.ID, err)
	}
	return nil
}

// stampObservationRows writes the observation each merged row landed in. The
// stamp adds the observation id to the row's own state instead of replacing it:
// the fact's classification, occurrence window and entities live nowhere else.
// Rows of one observation differ, so it groups by the encoded state and writes
// one update per distinct value.
func (s *MemoryMessageService) stampObservationRows(ctx context.Context, mem *CreateMemoryResponse, indexName string, rowByDocID map[string]consolidationSourceRow, assigned map[string]string, stamp string) error {
	byObservation := make(map[string][]string, len(assigned))
	for docID, observationID := range assigned {
		byObservation[observationID] = append(byObservation[observationID], docID)
	}
	for observationID, ids := range byObservation {
		byMeta := make(map[string][]string, len(ids))
		for _, docID := range ids {
			row, ok := rowByDocID[docID]
			if !ok {
				continue
			}
			meta := row.Meta
			meta.ObservationID = observationID
			byMeta[encodeMemoryRowMeta(meta)] = append(byMeta[encodeMemoryRowMeta(meta)], docID)
		}
		for encoded, groupIDs := range byMeta {
			if err := s.updateConsolidationRows(ctx,
				map[string]interface{}{"id": groupIDs},
				map[string]interface{}{
					"consolidated_at": stamp,
					"meta":            encoded,
				}, indexName, mem.ID); err != nil {
				return fmt.Errorf("stamp consolidated rows: %w", err)
			}
		}
	}
	return nil
}

// invalidateSupersededRows closes the rows that supported a value an update
// replaced, so an as-of read stops returning the old state.
//
// The merge pass is the only place that can make this judgement: extraction sees
// one chunk and cannot know what the bank already holds, while the merge model
// sees the observation it is rewriting and the rows that arrived. The rows are
// selected by the message ids the observation recorded as its sources, which is
// exact — no verbatim quoting and no text matching.
func (s *MemoryMessageService) invalidateSupersededRows(ctx context.Context, mem *CreateMemoryResponse, indexName string, messageIDs []int64, supersededBy int64, stamp string) map[string]memoryRowMeta {
	if len(messageIDs) == 0 || s == nil || s.memories == nil || s.memories.docEngine == nil || mem == nil {
		return nil
	}
	scope := memoryScopeWithMessageIDs(map[string]interface{}{"memory_id": []string{mem.ID}}, messageIDs)
	searchResult, err := s.memories.docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames:   []string{indexName},
		Limit:        len(messageIDs),
		SelectFields: []string{"id", "message_id", "valid_at", "invalid_at", "meta"},
		Filter:       scope,
	})
	if err != nil || searchResult == nil {
		if err != nil {
			common.Warn(fmt.Sprintf("memory: could not read the rows superseded in memory %s: %v", mem.ID, err))
		}
		return nil
	}
	closed := 0
	updatedMetas := make(map[string]memoryRowMeta)
	for _, chunk := range searchResult.Chunks {
		docID := memoryStringParam(chunk["id"])
		if docID == "" {
			continue
		}
		if memoryObservationInvalidated(chunk) {
			continue
		}
		meta := decodeMemoryRowMeta(memoryStringParam(chunk["meta"]))
		meta.SupersededBy = fmt.Sprintf("%d", supersededBy)
		updates := map[string]interface{}{
			"invalid_at": stamp,
			"meta":       encodeMemoryRowMeta(meta),
		}
		if invalidAtSeconds, ok := memoryEpochSeconds(stamp); ok {
			updates["invalid_at_flt"] = invalidAtSeconds
		}
		if updateErr := s.updateConsolidationRows(ctx,
			map[string]interface{}{"id": docID}, updates, indexName, mem.ID); updateErr != nil {
			if memoryTaskContextError(ctx) != nil {
				return updatedMetas
			}
			common.Warn(fmt.Sprintf("memory: could not close the superseded row '%s' in memory %s: %v", docID, mem.ID, updateErr))
			continue
		}
		updatedMetas[docID] = meta
		closed++
	}
	if closed > 0 {
		common.Info(fmt.Sprintf("memory: %d row(s) closed by a merge update (memory %s)", closed, mem.ID))
	}
	return updatedMetas
}

// messageIDsWithout returns the ids in base that are not in remove, which is how
// an update tells the rows behind the old value from the rows that just arrived.
func messageIDsWithout(base, remove []int64) []int64 {
	if len(base) == 0 {
		return nil
	}
	drop := make(map[int64]struct{}, len(remove))
	for _, id := range remove {
		drop[id] = struct{}{}
	}
	out := make([]int64, 0, len(base))
	for _, id := range base {
		if _, removed := drop[id]; removed {
			continue
		}
		out = append(out, id)
	}
	return out
}

// markConsolidationFailure records the rows a single-row retry could not merge.
// The mark is one column: it is what the read path skips on, what the failed-row
// count filters with `exists`, and what the reset clears. meta and the numeric
// companion are deliberately not written, so the flag has a single owner.
func (s *MemoryMessageService) markConsolidationFailure(ctx context.Context, mem *CreateMemoryResponse, rows []consolidationSourceRow, now time.Time, cause error) error {
	if s == nil || s.memories == nil || s.memories.docEngine == nil || len(rows) == 0 {
		return nil
	}
	indexNames := memoryRowIndexNames(mem, s.memories.docEngine)
	if len(indexNames) == 0 {
		return errors.New("memory: no index for the memory's rows")
	}
	stamp := now.Format(memoryConsolidationFailedAtLayout)
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	if err := s.updateConsolidationRows(ctx,
		map[string]interface{}{"id": ids},
		map[string]interface{}{"consolidation_failed_at": stamp},
		indexNames[0], mem.ID); err != nil {
		return fmt.Errorf("mark consolidation failure: %w", err)
	}
	if cause != nil {
		common.Warn(fmt.Sprintf("memory: %d row(s) of %s marked consolidation_failed_at: %v", len(rows), mem.ID, cause))
	}
	return nil
}

// saveMessageRows stores rows through the injected writer (production:
// embedAndSaveMessages).
func (s *MemoryMessageService) saveMessageRows(ctx context.Context, mem *CreateMemoryResponse, messages []map[string]any) error {
	if err := memoryTaskContextError(ctx); err != nil {
		return err
	}
	if s.saveMessages != nil {
		return s.saveMessages(ctx, mem, messages)
	}
	return s.embedAndSaveMessages(ctx, mem, messages)
}

// markRowsConsolidated stamps rows the model considered but did not place in an
// observation (chatter or an omission), so they are not re-sent every pass.
func (s *MemoryMessageService) markRowsConsolidated(ctx context.Context, mem *CreateMemoryResponse, rows []consolidationSourceRow, now time.Time) error {
	if len(rows) == 0 {
		return nil
	}
	indexNames := memoryRowIndexNames(mem, s.memories.docEngine)
	if len(indexNames) == 0 {
		return errors.New("memory: no index for the memory's rows")
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	if err := s.updateConsolidationRows(ctx,
		map[string]interface{}{"id": ids},
		map[string]interface{}{
			"consolidated_at": now.Format(memoryTimeLayout),
		}, indexNames[0], mem.ID); err != nil {
		return fmt.Errorf("stamp consolidated rows: %w", err)
	}
	return nil
}

// updateConsolidationRows checks the lease before each independent write.
func (s *MemoryMessageService) updateConsolidationRows(ctx context.Context, filter, update map[string]any, indexName, memoryID string) error {
	if err := memoryTaskContextError(ctx); err != nil {
		return err
	}
	return s.memories.docEngine.UpdateChunks(ctx, filter, update, indexName, memoryID)
}

// consolidationSourceTypes are the stored row types consolidation merges: the
// extraction pipelines, never observations or raw conversations. memory_notes
// stays in the list so rows a memory stored before that pipeline merged into
// memory_facts are still folded into observations.
func consolidationSourceTypes() []string {
	return []string{"memory_notes", "memory_facts"}
}

// parseConsolidationResponse turns the model reply into actions, resolving each
// against the rows and observations that were shown. Unknown row ids and unknown
// target ids are dropped, so a hallucinated id cannot invent or overwrite
// evidence.
func parseConsolidationResponse(reply string, rows []consolidationSourceRow, observations []consolidationObservation) ([]consolidationAction, error) {
	payload := extractJSONObject(reply)
	if payload == "" {
		return nil, errors.New("reply contains no JSON object")
	}
	var wire struct {
		Actions []struct {
			Action              string `json:"action"`
			TargetObservationID string `json:"target_observation_id"`
			Key                 string `json:"key"`
			Text                string `json:"text"`
			SourceIDs           []any  `json:"source_message_ids"`
			Reason              string `json:"reason"`
		} `json:"actions"`
	}
	decoder := json.NewDecoder(strings.NewReader(payload))
	decoder.UseNumber()
	if err := decoder.Decode(&wire); err != nil {
		return nil, fmt.Errorf("decode reply: %w", err)
	}

	knownRows := make(map[int64]struct{}, len(rows))
	for _, row := range rows {
		knownRows[row.MessageID] = struct{}{}
	}
	observationIDs := make(map[string]struct{}, len(observations))
	observationKeys := make(map[string]struct{}, len(observations))
	for _, observation := range observations {
		observationIDs[observation.ID] = struct{}{}
		observationKeys[normalizeObservationKey(observation.Key)] = struct{}{}
	}

	actions := make([]consolidationAction, 0, len(wire.Actions))
	actionIndex := make(map[string]int, len(wire.Actions))
	for _, item := range wire.Actions {
		action := consolidationAction{
			Action:              strings.ToLower(strings.TrimSpace(item.Action)),
			TargetObservationID: strings.TrimSpace(item.TargetObservationID),
			Key:                 normalizeObservationKey(item.Key),
			Text:                strings.TrimSpace(item.Text),
			Reason:              strings.TrimSpace(item.Reason),
		}
		sourceIDs := make([]int64, 0, len(item.SourceIDs))
		seen := make(map[int64]struct{}, len(item.SourceIDs))
		for _, raw := range item.SourceIDs {
			id := anyInt64(raw)
			if _, ok := knownRows[id]; !ok {
				continue
			}
			if _, duplicate := seen[id]; duplicate {
				continue
			}
			seen[id] = struct{}{}
			sourceIDs = append(sourceIDs, id)
		}
		action.SourceMessageIDs = sourceIDs
		switch action.Action {
		case consolidationActionCreate:
			if action.Text == "" || len(sourceIDs) == 0 {
				continue
			}
			if action.Key == "" {
				action.Key = observationKeyFromText(action.Text)
			}
		case consolidationActionUpdate:
			if action.Text == "" || len(sourceIDs) == 0 || !knownObservation(action.TargetObservationID, observationIDs, observationKeys) {
				continue
			}
		case consolidationActionMerge:
			if len(sourceIDs) == 0 || !knownObservation(action.TargetObservationID, observationIDs, observationKeys) {
				continue
			}
			action.Text = ""
		case consolidationActionDelete:
			if !knownObservation(action.TargetObservationID, observationIDs, observationKeys) {
				continue
			}
			action.Text = ""
		case consolidationActionSkip:
			if len(sourceIDs) == 0 {
				continue
			}
			action.Text = ""
		default:
			continue
		}
		// The reply mentioned the same outcome twice: fold the evidence into the
		// first action instead of writing a duplicate row.
		key := action.Action + "\x00" + action.TargetObservationID + "\x00" + action.Key
		if at, ok := actionIndex[key]; ok {
			actions[at].SourceMessageIDs = mergeMessageIDs(actions[at].SourceMessageIDs, action.SourceMessageIDs)
			if actions[at].Text == "" {
				actions[at].Text = action.Text
			}
			continue
		}
		actionIndex[key] = len(actions)
		actions = append(actions, action)
	}
	if len(actions) == 0 {
		return nil, errNothingToMerge
	}
	return actions, nil
}

// knownObservation reports whether an action's target is one of the observations
// the model was shown, by id or by the key it quoted.
func knownObservation(target string, ids map[string]struct{}, keys map[string]struct{}) bool {
	if target == "" {
		return false
	}
	if _, ok := ids[target]; ok {
		return true
	}
	_, ok := keys[normalizeObservationKey(target)]
	return ok
}

// normalizeObservationKey canonicalises a model-provided key into its stored identity.
func normalizeObservationKey(key string) string {
	key = strings.ToLower(strings.TrimSpace(key))
	key = strings.NewReplacer("_", "-", " ", "-", "/", "-").Replace(key)
	var builder strings.Builder
	for _, r := range key {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '.':
			builder.WriteRune(r)
		}
	}
	return strings.Trim(builder.String(), "-.")
}

// observationKeyFromText derives a stable key when the model omitted one.
func observationKeyFromText(text string) string {
	hasher := fnv.New32a()
	_, _ = hasher.Write([]byte(normalizeFactText(text)))
	return fmt.Sprintf("obs-%08x", hasher.Sum32())
}

// mergeMessageIDs unions two id lists, keeping first-seen order.
func mergeMessageIDs(existing, incoming []int64) []int64 {
	seen := make(map[int64]struct{}, len(existing)+len(incoming))
	merged := make([]int64, 0, len(existing)+len(incoming))
	for _, list := range [][]int64{existing, incoming} {
		for _, id := range list {
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			merged = append(merged, id)
		}
	}
	return merged
}

// appendSlices returns a copy of list with value appended, so a rewrite never
// writes through the slice it read.
func appendSlices(list []string, value string) []string {
	out := make([]string, 0, len(list)+1)
	out = append(out, list...)
	return append(out, value)
}

// stripDuplicates removes repeated and empty entries while keeping order. It is
// how an observation's history stays a list of distinct wordings.
func stripDuplicates(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, duplicate := seen[value]; duplicate {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

// oneLine collapses whitespace so one row cannot break the prompt's list shape.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// extractJSONObject returns the first JSON object in a model reply, tolerating
// code fences and surrounding prose.
// stripReasoningBlocks removes the reasoning a thinking model may wrap around
// its answer. The merge prompt asks for one JSON object, but a model that always
// thinks (MiniMax-M3.1-Flash rejects the disabled flag) emits its reasoning in a
// `think` block first, and that reasoning can contain braces of its own — taking
// the first `{` to the last `}` would then splice reasoning into the payload.
// An unterminated block means the reply was cut off inside the reasoning, so
// there is nothing trustworthy after it.
func stripReasoningBlocks(reply string) string {
	for {
		lower := strings.ToLower(reply)
		start := strings.Index(lower, "<think")
		if start < 0 {
			return reply
		}
		end := strings.Index(lower[start:], "</think>")
		if end < 0 {
			return reply[:start]
		}
		reply = reply[:start] + reply[start+end+len("</think>"):]
	}
}

func extractJSONObject(reply string) string {
	reply = stripReasoningBlocks(reply)
	start := strings.Index(reply, "{")
	end := strings.LastIndex(reply, "}")
	if start < 0 || end <= start {
		return ""
	}
	return reply[start : end+1]
}

// anyInt64 reads an id from JSON, which may arrive as a number or a string.
func anyInt64(value any) int64 {
	switch typed := value.(type) {
	case float64:
		return int64(typed)
	case int64:
		return typed
	case int:
		return int64(typed)
	case json.Number:
		parsed, err := typed.Int64()
		if err != nil {
			return 0
		}
		return parsed
	case string:
		var parsed int64
		if _, err := fmt.Sscanf(typed, "%d", &parsed); err != nil {
			return 0
		}
		return parsed
	}
	return 0
}

// messageIDFromDocID recovers the message id from the row id, which is built as
// "<memory_id>_<message_id>". A store that returns numeric message ids will have
// set the field already; this is the fallback.
func messageIDFromDocID(docID string) int64 {
	at := strings.LastIndex(docID, "_")
	if at < 0 || at == len(docID)-1 {
		return 0
	}
	var parsed int64
	if _, err := fmt.Sscanf(docID[at+1:], "%d", &parsed); err != nil {
		return 0
	}
	return parsed
}

// memoryInt64Param reads an int64 out of a stored engine value.
func memoryInt64Param(value interface{}) int64 {
	switch typed := value.(type) {
	case int64:
		return typed
	case int:
		return int64(typed)
	case int32:
		return int64(typed)
	case float64:
		return int64(typed)
	case json.Number:
		parsed, err := typed.Int64()
		if err == nil {
			return parsed
		}
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		if err == nil {
			return parsed
		}
	}
	return 0
}

// chatForConsolidation is the production chat invoker for the merge exchange:
// the memory's own chat model, through the model factory and the provider-group
// failover.
func (s *MemoryMessageService) chatForConsolidation(ctx context.Context, mem *CreateMemoryResponse, systemPrompt, userPrompt string) (string, error) {
	return s.chatWithMemoryModel(ctx, mem, mem.LLMID, mem.TenantLLMID, systemPrompt, userPrompt)
}

// chatForConsolidationVerify is the production chat invoker for the pair
// verification. It always uses the memory's chat model: choosing a merge means
// choosing the wording to keep, which is generation, and the decision model
// cannot generate. The decision model's role in a pass is triage, where the
// answer is a label.
func (s *MemoryMessageService) chatForConsolidationVerify(ctx context.Context, mem *CreateMemoryResponse, systemPrompt, userPrompt string) (string, error) {
	return s.chatForConsolidation(ctx, mem, systemPrompt, userPrompt)
}

// chatWithMemoryModel runs one json-mode exchange against the model the memory
// configured, preferring the authoritative LLMID and falling back to
// TenantLLMID only when LLMID is empty.
func (s *MemoryMessageService) chatWithMemoryModel(ctx context.Context, mem *CreateMemoryResponse, llmID string, tenantLLMID *string, systemPrompt, userPrompt string) (string, error) {
	if mem == nil {
		return "", errors.New("memory: nil memory config")
	}
	llmRef := strings.TrimSpace(llmID)
	if llmRef == "" && tenantLLMID != nil {
		llmRef = strings.TrimSpace(*tenantLLMID)
	}
	if llmRef == "" {
		return "", fmt.Errorf("%w: memory %s has no chat model", errModelConfigUnavailable, mem.ID)
	}
	messages := []models.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userPrompt},
	}
	jsonMode := true
	temperature := 0.0
	// Consolidation is a structured merge, not a reasoning task: thinking only
	// buys latency and wraps the payload in a block the parser must strip. Models
	// that always think ignore this, which is why extractJSONObject strips too.
	noThinking := false
	config := &models.ChatConfig{JSONMode: &jsonMode, Temperature: &temperature, Thinking: &noThinking}
	answer := ""
	var err error
	for attempt := 0; attempt < memoryChatAttempts; attempt++ {
		if err := memoryTaskContextError(ctx); err != nil {
			return "", err
		}
		answer = ""
		err = dao.InvokeWithGroupFailover(ctx, s.memories.db, mem.TenantID, entity.ModelTypeChat, llmRef,
			func(ctx context.Context) (*models.ChatModel, error) {
				return NewModelFactory().NewChatModel(permission.WithTenantID(ctx, mem.TenantID), llmRef)
			}, nil,
			func(ctx context.Context, chatModel *models.ChatModel) error {
				if err := memoryTaskContextError(ctx); err != nil {
					return err
				}
				resp, callErr := chatModel.ChatWithMessages(ctx, messages, config, nil)
				if callErr != nil {
					if memoryChatMalformedResponse(callErr) {
						// An HTTP success with malformed content is input
						// for the merge parser and its split path.
						return nil
					}
					return callErr
				}
				if resp == nil {
					return fmt.Errorf("%w: consolidation response is missing", errMemoryChatCall)
				}
				if resp.Answer != nil {
					answer = *resp.Answer
				}
				return nil
			}, func(m *models.ChatModel) string { return m.ModelID },
			AuxChatFailoverCanRetry)
		if err == nil {
			return answer, nil
		}
		// A single-model reference has no group to fail over to, so a rate limit
		// or a timeout surfaces here. Those rows would otherwise be stamped as
		// failed and skipped by every later pass, which is how a backfill ends up
		// half consolidated.
		if attempt+1 == memoryChatAttempts || !memoryChatTransient(err) {
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Duration(2<<attempt) * time.Second):
		}
	}
	return "", err
}

// The shared model driver reports invalid successful replies separately from
// transport/status errors. Keep that distinction local to Memory.
func memoryChatMalformedResponse(err error) bool {
	var syntax *json.SyntaxError
	var shape *json.UnmarshalTypeError
	if errors.As(err, &syntax) || errors.As(err, &shape) {
		return true
	}
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		if cause.Error() == "no choices in response" {
			return true
		}
	}
	return false
}

// memoryChatAttempts bounds the retries of one consolidation exchange.
const memoryChatAttempts = 3

// memoryChatTransient reports whether an exchange is worth repeating: a missing
// model never resolves, and a rejected request is the caller's fault, not the
// provider's throughput.
func memoryChatTransient(err error) bool {
	if err == nil || errors.Is(err, errModelConfigUnavailable) || errors.Is(err, gorm.ErrRecordNotFound) ||
		errors.Is(err, dao.ErrMemoryTaskLeaseLost) || errors.Is(err, context.Canceled) {
		return false
	}
	return !models.IsRequestRejected(err)
}

// The optional decision model still falls back to merge when it is absent or
// unsupported. Recognized temporary provider errors stop the pass.
func isTemporaryConsolidationProviderError(err error) bool {
	isTemporaryStatus := func(status int) bool {
		return status == http.StatusTooManyRequests || status == http.StatusRequestTimeout || status >= http.StatusInternalServerError
	}
	var status *models.APIStatusError
	if errors.As(err, &status) {
		return isTemporaryStatus(status.Status)
	}
	// The shared client includes the status in its error when reading the
	// provider's error body fails before it can construct an APIStatusError.
	for current := err; current != nil; current = errors.Unwrap(current) {
		if rest, ok := strings.CutPrefix(current.Error(), "API request failed with status "); ok {
			code, _, _ := strings.Cut(rest, ";")
			if n, parseErr := strconv.Atoi(code); parseErr == nil {
				return isTemporaryStatus(n)
			}
		}
	}
	var networkErr net.Error
	var embeddingErr memoryQueryEmbeddingError
	// Some embedding drivers return untyped provider failures. Retry the
	// failed call while configuration errors keep the optional recall fallback.
	return errors.As(err, &embeddingErr) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		(errors.As(err, &networkErr) && networkErr.Timeout())
}

// GetConsolidation reports the consolidation state of one memory.
func (s *MemoryService) GetConsolidation(ctx context.Context, memoryID string) (map[string]interface{}, error) {
	memory, err := s.memoryWithAccess(ctx, memoryID, permission.OperationRead)
	if err != nil {
		return nil, err
	}
	return s.readConsolidation(ctx, memory)
}

// RequestConsolidation queues a consolidation pass for one memory. It is the
// manual entry point; extraction queues the same pass on its own.
func (s *MemoryService) RequestConsolidation(ctx context.Context, memoryID string) (map[string]interface{}, error) {
	memory, err := s.memoryWithAccess(ctx, memoryID, permission.OperationUpdate)
	if err != nil {
		return nil, err
	}
	mem := formatRetDataFromMemory(memory)
	if err := NewMemoryMessageService(s).requestMemoryConsolidation(ctx, mem); err != nil {
		return nil, fmt.Errorf("memory: schedule consolidation: %w", err)
	}
	return s.readConsolidation(ctx, memory)
}

// ResetConsolidation clears the rows a failed pass marked and queues the memory
// again. It is the manual exit from "this row cannot be merged": without it a
// marked row is skipped forever and the memory can never pick it up.
func (s *MemoryService) ResetConsolidation(ctx context.Context, memoryID string) (map[string]interface{}, error) {
	memory, err := s.memoryWithAccess(ctx, memoryID, permission.OperationUpdate)
	if err != nil {
		return nil, err
	}
	if s.docEngine == nil {
		return nil, errors.New("message store is not initialized")
	}
	mem := formatRetDataFromMemory(memory)
	indexNames := memoryRowIndexNames(mem, s.docEngine)
	if len(indexNames) == 0 {
		return nil, errors.New("memory: no index for the memory's rows")
	}
	// Clearing the mark is the whole reset: this column is the only failure
	// signal (see memoryRowFailed), so the rows become mergeable again at once.
	// The document stores remove the field: `exists` is the predicate both the
	// skip and the failed-row count use, and an empty string still exists there.
	// OceanBase and SeekDB also use removal because their exists check tests
	// for NULL. The other column-backed engines use an empty string.
	clearing := map[string]interface{}{"consolidation_failed_at": ""}
	if engineType := s.docEngine.GetType(); engineType == "elasticsearch" || engineType == "opensearch" || engine.IsOceanBaseFamily(engineType) {
		clearing = map[string]interface{}{"remove": "consolidation_failed_at"}
	}
	if err := s.docEngine.UpdateChunks(ctx,
		map[string]interface{}{
			"memory_id": []string{mem.ID},
			"exists":    "consolidation_failed_at",
		},
		clearing,
		indexNames[0], mem.ID); err != nil {
		return nil, fmt.Errorf("memory: reset consolidation failures for %s: %w", mem.ID, err)
	}
	if err := NewMemoryMessageService(s).requestConsolidation(ctx, mem.ID, consolidationReset); err != nil {
		return nil, fmt.Errorf("memory: schedule consolidation: %w", err)
	}
	return s.readConsolidation(ctx, memory)
}

// The messages page keeps its best-effort projection. Status and manual
// endpoints must distinguish a missing state from a failed read.
func (s *MemoryService) consolidationView(ctx context.Context, memory *entity.Memory) map[string]any {
	view, _ := s.readConsolidation(ctx, memory)
	return view
}

func (s *MemoryService) readConsolidation(ctx context.Context, memory *entity.Memory) (map[string]interface{}, error) {
	view := map[string]interface{}{
		"status":          string(entity.MemoryConsolidationIdle),
		"consolidated_at": nil,
		"attempt_count":   0,
		"last_error":      "",
		"failed_rows":     int64(0),
	}
	if s == nil || s.db == nil || memory == nil {
		return view, errors.New("memory: cannot read consolidation without a memory and database")
	}
	state, err := dao.NewMemoryConsolidationDAO().Get(ctx, s.db, memory.ID)
	if err != nil {
		return view, err
	}
	failed, countErr := s.countConsolidationFailures(ctx, memory)
	view["failed_rows"] = failed
	if state == nil {
		return view, countErr
	}
	view["status"] = string(state.Status)
	view["attempt_count"] = state.AttemptCount
	view["last_error"] = state.LastError
	if state.ConsolidatedAt != nil {
		view["consolidated_at"] = state.ConsolidatedAt.Format(memoryTimeLayout)
	}
	return view, countErr
}

// countConsolidationFailures counts the rows a pass marked and gave up on. The
// existence test is the one filter every engine answers on the failure column
// without a range, so the count stays a single bounded query.
func (s *MemoryService) countConsolidationFailures(ctx context.Context, memory *entity.Memory) (int64, error) {
	if s == nil || s.docEngine == nil || memory == nil {
		return 0, errors.New("message store is not initialized")
	}
	result, err := s.docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames:   memorySearchIndexNames([]*entity.Memory{memory}, s.docEngine),
		Limit:        1,
		SelectFields: []string{"id"},
		Filter: map[string]interface{}{
			"memory_id": []string{memory.ID},
			"exists":    "consolidation_failed_at",
			"status":    1,
			"must_not":  []interface{}{map[string]interface{}{"exists": "forget_at"}},
		},
		MatchExprs: []interface{}{},
	})
	if err != nil {
		return 0, err
	}
	if result == nil {
		return 0, errors.New("memory: missing failed-row count")
	}
	return result.Total, nil
}

// listMemoryObservations lists the observations consolidation produced, newest
// first. They are not tied to one raw message, so the message list shows them
// separately.
func (s *MemoryService) listMemoryObservations(ctx context.Context, memory *entity.Memory, limit int) ([]map[string]interface{}, error) {
	if s == nil || s.docEngine == nil || s.db == nil || memory == nil {
		return nil, nil
	}
	// No state row means consolidation never ran for this memory, so the
	// observation columns may not even exist yet on an older store. Skipping the
	// query keeps the message page working for such a memory.
	state, err := dao.NewMemoryConsolidationDAO().Get(ctx, s.db, memory.ID)
	if err != nil {
		return nil, err
	}
	if state == nil {
		return []map[string]interface{}{}, nil
	}
	if limit <= 0 {
		limit = 50
	}
	req := &enginetypes.SearchRequest{
		IndexNames: memorySearchIndexNames([]*entity.Memory{memory}, s.docEngine),
		Limit:      limit,
		SelectFields: []string{
			"id", "message_id", "meta", "content", "valid_at", "consolidated_at", "status",
		},
		Filter: map[string]interface{}{
			"memory_id":    []string{memory.ID},
			"message_type": []string{memoryObservationType},
			"status":       1,
			"must_not": []interface{}{
				map[string]interface{}{"exists": "forget_at"},
				map[string]interface{}{"exists": "invalid_at"},
			},
		},
		MatchExprs: []interface{}{},
		OrderBy:    (&enginetypes.OrderByExpr{}).Desc("valid_at").Desc("message_id"),
	}
	result, err := s.docEngine.Search(ctx, req)
	if err != nil {
		return nil, err
	}
	if result == nil || len(result.Chunks) == 0 {
		return []map[string]interface{}{}, nil
	}
	observations := make([]map[string]interface{}, 0, len(result.Chunks))
	for _, chunk := range result.Chunks {
		meta := decodeMemoryRowMeta(chunk["meta"])
		observations = append(observations, map[string]interface{}{
			"id":              memoryStringParam(chunk["id"]),
			"message_id":      memoryInt64Param(chunk["message_id"]),
			"message_type":    memoryObservationType,
			"merge_group":     meta.MergeGroup,
			"content":         memoryStringParam(chunk["content"]),
			"observation_key": meta.ObservationKey,
			"proof_count":     len(meta.SourceMessageIDs),
			"source_count":    len(meta.SourceMessageIDs),
			"history":         meta.History,
			"valid_at":        memoryStringParam(chunk["valid_at"]),
			"consolidated_at": memoryStringParam(chunk["consolidated_at"]),
			"status":          chunk["status"],
		})
	}
	return observations, nil
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
