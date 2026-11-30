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
// the second pass that reads every stored row a memory has not merged yet,
// together with the observations it already holds, and lets the model rewrite
// those observations: a restated fact adds evidence to the observation that
// already says it, a changed value updates the sentence, a new subject creates a
// new observation, and chatter is dropped. Every source row is stamped with
// consolidated_at (and, in its meta, the observation it landed in) so a retry
// only reads the rows that are still unconsolidated.
//
// Storage is scheme-neutral: a row carries a bucket (rows are only merged
// with rows that share it), a pass stamp and a JSON meta. A new memory pipeline adds
// bucket values and meta keys, never a column.
//
// Scheduling is a durable memory task of kind "consolidate": the per-memory
// memory_consolidation row only carries the state the UI reports
// (idle/pending/running/failed + consolidated_at + last_error).
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/permission"
)

const (
	// memoryConsolidationBatchSize bounds one pass. Consolidation is incremental:
	// each pass merges the oldest unconsolidated rows, and the next pass (queued by
	// the next extraction) picks up where this one stopped.
	memoryConsolidationBatchSize = 200
	// memoryConsolidationObservationLimit bounds the observation context handed
	// to the model. The model merges by key, so the most recent observations are
	// the ones a new statement can restate or change.
	memoryConsolidationObservationLimit = 60
	// memoryObservationType is the message_type consolidation writes. It is a
	// derived row type, not a memory pipeline: a memory is never configured to
	// "extract observations".
	memoryObservationType = "observation"
	// memoryDefaultConsolidationMission scopes what an observation tracks when the
	// memory carries no system prompt of its own.
	memoryDefaultConsolidationMission = "Track anything notable in the stored rows — names, numbers, dates, places, events, decisions, claims, relationships, and recurring patterns — and keep one observation per subject and attribute."
)

// The pathways extraction stamps on a stored row. Consolidation merges one
// pathway per pass, and an observation inherits the pathway of the rows it
// merges, so a fact is never rewritten from an experience.
const (
	// memoryPathwayFact is world truth: what is or was true.
	memoryPathwayFact = "fact"
	// memoryPathwayExperience is what the agent or the user went through.
	memoryPathwayExperience = "experience"
	// memoryPathwayEpisode is one event that happened.
	memoryPathwayEpisode = "episode"
	// memoryPathwayProcedure is a repeatable way of doing something.
	memoryPathwayProcedure = "procedure"
)

// memoryConsolidationChat calls the memory's chat model with one system and one
// user message. It is a field so tests can answer without a provider.
type memoryConsolidationChat func(ctx context.Context, mem *CreateMemoryResponse, systemPrompt, userPrompt string) (string, error)

// consolidationSourceRow is one stored fact/note waiting to be merged.
type consolidationSourceRow struct {
	ID          string
	MessageID   int64
	MessageType string
	// Pathway is the row's grouping bucket: the memory kind it states (fact,
	// experience, episode, procedure). One consolidation pass merges one bucket
	// only, so a fact is never rewritten into an experience or vice versa. It is
	// stored in the generic `bucket` column.
	Pathway   string
	Content   string
	ValidAt   string
	InvalidAt string
	// Meta is the row's own state as stored before this pass. Stamping a merged
	// row adds the observation id to it; the fact's classification, temporal
	// detail and entities must survive, because nothing else keeps them.
	Meta memoryRowMeta
}

// memoryRowMeta is the per-row state the memory pipelines and the consolidation pass
// keep on a row. It is stored as JSON in the generic `meta` column, so a new
// memory pipeline adds keys here instead of a column. Nothing in it is ever
// filtered server-side: the two values the engine must filter on — the grouping
// bucket and the pass stamp — are columns (bucket, consolidated_at).
type memoryRowMeta struct {
	// ObservationID is set on a source row merged into an observation.
	ObservationID string `json:"observation_id,omitempty"`
	// ObservationKey is an observation's stable identity.
	ObservationKey string `json:"observation_key,omitempty"`
	// ObservationScopes are the scopes an observation covers.
	ObservationScopes []string `json:"observation_scopes,omitempty"`
	// SourceMessageIDs is an observation's evidence.
	SourceMessageIDs []int64 `json:"source_ids,omitempty"`

	// The classification and detail a fact row was extracted with. Consolidation
	// reads only the bucket, so these carry the statement's context for recall and
	// display instead of needing columns.
	FactType    string   `json:"fact_type,omitempty"`
	FactKind    string   `json:"fact_kind,omitempty"`
	When        string   `json:"when,omitempty"`
	Where       string   `json:"where,omitempty"`
	Who         string   `json:"who,omitempty"`
	Why         string   `json:"why,omitempty"`
	OccurredEnd string   `json:"occurred_end,omitempty"`
	Entities    []string `json:"entities,omitempty"`

	// Evidence is the source wording the pipeline quoted behind the statement.
	// Without it a recalled row can only be trusted, not checked: the statement
	// is the model's sentence, the evidence is what the conversation said.
	Evidence string `json:"evidence,omitempty"`
	// EntityKeys are the canonical keys of the entities the row mentions. The
	// entity rows carry the reverse direction (their source message ids), which
	// is the join the entity network traverses; keys live in meta because a
	// memory index has no array column.
	EntityKeys []string `json:"entity_keys,omitempty"`
	// Supersedes lists the earlier statements this row replaces, verbatim. The
	// replaced rows are stamped invalid at ingest instead of at read time.
	Supersedes []string `json:"supersedes,omitempty"`
	// SupersededBy is the message id of the row that replaced this one.
	SupersededBy string `json:"superseded_by,omitempty"`
	// CausedBy lists the statements from the same extraction that caused this
	// one; the causal links are derived from it.
	CausedBy []string `json:"caused_by,omitempty"`

	// FirstSeen and LastSeen bound an entity row's mention interval.
	FirstSeen string `json:"first_seen,omitempty"`
	LastSeen  string `json:"last_seen,omitempty"`

	// The endpoint of a link row (memory_links carries the same four values as
	// its own columns; here they ride in meta because the index has none).
	LinkFrom   int64   `json:"link_from,omitempty"`
	LinkTo     int64   `json:"link_to,omitempty"`
	LinkType   string  `json:"link_type,omitempty"`
	LinkWeight float64 `json:"link_weight,omitempty"`
}

// empty reports whether the row carries no state worth storing.
func (m memoryRowMeta) empty() bool {
	return m.ObservationID == "" && m.ObservationKey == "" && len(m.ObservationScopes) == 0 &&
		len(m.SourceMessageIDs) == 0 && m.FactType == "" && m.FactKind == "" && m.When == "" &&
		m.Where == "" && m.Who == "" && m.Why == "" && m.OccurredEnd == "" && len(m.Entities) == 0 &&
		m.Evidence == "" && len(m.EntityKeys) == 0 && len(m.Supersedes) == 0 &&
		m.SupersededBy == "" && len(m.CausedBy) == 0 && m.FirstSeen == "" && m.LastSeen == "" &&
		m.LinkFrom == 0 && m.LinkTo == 0 && m.LinkType == "" && m.LinkWeight == 0
}

// encodeMemoryRowMeta renders a row's state for the `meta` column. An
// unencodable meta loses the state, not the row: the caller still writes the
// bucket, the stamp and the content.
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

// newObservationMeta is the state of an observation row: its stable key, the
// scopes it covers and the messages that support it.
func newObservationMeta(key string, scopes []string, sourceMessageIDs []int64) memoryRowMeta {
	return memoryRowMeta{
		ObservationKey:    key,
		ObservationScopes: scopes,
		SourceMessageIDs:  sourceMessageIDs,
	}
}

// consolidationPathwayFromContent recovers the pathway of a row written before
// extraction stamped it: such a row may carry the compiled entity as JSON, whose
// "type" is the pathway. A row that is not JSON, or names no known pathway, is
// world truth — an experience, episode or procedure always names itself.
func consolidationPathwayFromContent(content string) string {
	var envelope struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal([]byte(content), &envelope); err == nil {
		switch kind := strings.ToLower(strings.TrimSpace(envelope.Type)); kind {
		case memoryPathwayFact, memoryPathwayExperience, memoryPathwayEpisode, memoryPathwayProcedure:
			return kind
		}
	}
	return memoryPathwayFact
}

// consolidationObservation is one observation the memory already holds.
type consolidationObservation struct {
	ID               string
	Pathway          string
	Key              string
	Text             string
	Scopes           []string
	ProofCount       int
	SourceMessageIDs []int64
}

// plannedObservation is one observation the model returned, resolved against
// the rows and observations it was shown.
type plannedObservation struct {
	Key              string
	Pathway          string
	Text             string
	Scopes           []string
	SourceMessageIDs []int64
	Existing         *consolidationObservation
}

// requestMemoryConsolidation marks a memory as having rows to merge and queues
// one durable consolidation task when none is active. It is best-effort: a
// failure here must never fail the extraction that just succeeded, because the
// next extraction retries it.
func (s *MemoryMessageService) requestMemoryConsolidation(ctx context.Context, mem *CreateMemoryResponse) {
	if s == nil || s.memories == nil || s.memories.db == nil || mem == nil {
		return
	}
	if s.memoryTaskDAO == nil {
		s.memoryTaskDAO = dao.NewMemoryTaskDAO()
	}
	now := memoryNow()
	if err := dao.NewMemoryConsolidationDAO().Request(ctx, s.memories.db, mem.ID, now); err != nil {
		common.Warn(fmt.Sprintf("memory: request consolidation for %s failed: %v", mem.ID, err))
		return
	}
	existing, err := s.memoryTaskDAO.FindActiveByMemory(ctx, s.memories.db, mem.ID, entity.MemoryTaskKindConsolidate)
	if err != nil {
		common.Warn(fmt.Sprintf("memory: look up active consolidation task for %s failed: %v", mem.ID, err))
		return
	}
	if existing != nil {
		return
	}

	taskID := newUUIDString()
	progressMsg := "Queued memory consolidation."
	digest := "consolidate"
	beginAt := now
	task := &entity.Task{
		ID:          taskID,
		DocID:       mem.ID,
		TaskType:    common.TaskTypeMemory,
		Progress:    0,
		ProgressMsg: &progressMsg,
		BeginAt:     &beginAt,
		Digest:      &digest,
	}
	memoryTask := &entity.MemoryTask{
		TaskID:   taskID,
		MemoryID: mem.ID,
		Kind:     entity.MemoryTaskKindConsolidate,
		SourceID: 0,
		Input:    entity.JSONMap{"memory_id": mem.ID},
		State:    entity.MemoryTaskStatePending,
	}
	if err := s.insertMemoryTask(ctx, task, memoryTask); err != nil {
		common.Warn(fmt.Sprintf("memory: queue consolidation task for %s failed: %v", mem.ID, err))
		return
	}
	if err := publishMemoryTaskWakeup(ctx, s.taskPublisher, s.tierResolver, mem.TenantID, taskID); err != nil {
		common.Warn(fmt.Sprintf("memory: publish consolidation task %s failed: %v", taskID, err))
	}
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
	if s.memories == nil {
		return errors.New("memory: memory service is not initialized")
	}
	mem, err := s.memories.getMemoryConfig(ctx, task.MemoryID)
	if err != nil {
		return classifyMemoryTaskDependencyError(err)
	}
	ctx = permission.WithIdentity(ctx, mem.Memory.UserID, mem.Memory.TenantID)
	ctx = permission.WithTenantID(ctx, mem.TenantID)

	if s.consolidationChat == nil {
		s.consolidationChat = s.chatForConsolidation
	}
	now := memoryNow()
	stateDAO := dao.NewMemoryConsolidationDAO()
	acquired, err := stateDAO.MarkRunning(ctx, s.memories.db, mem.ID, task.TaskID, now)
	if err != nil {
		return fmt.Errorf("memory: claim consolidation state for %s: %w", mem.ID, err)
	}
	if !acquired {
		// Another pass holds the memory. Its pass will also merge the rows that
		// queued this task, so this one completes without repeating the work.
		return s.completeConsolidationTask(ctx, task, leaseOwner, "Consolidation already in progress.", now)
	}

	rows, err := s.memories.loadUnconsolidatedRows(ctx, mem)
	if err != nil {
		_ = stateDAO.MarkFailed(ctx, s.memories.db, mem.ID, err.Error(), now)
		return fmt.Errorf("memory: load rows for consolidation: %w", err)
	}
	if len(rows) == 0 {
		if err := stateDAO.MarkConsolidated(ctx, s.memories.db, mem.ID, now); err != nil {
			return fmt.Errorf("memory: mark %s consolidated: %w", mem.ID, err)
		}
		return s.completeConsolidationTask(ctx, task, leaseOwner, "Nothing to consolidate.", now)
	}

	// The batch is single-pathway (firstPathwayBatch); an observation inherits
	// the pathway of the rows it merges, so only that pathway's observations are
	// candidates for this pass.
	pathway := rows[0].Pathway
	observations, err := s.memories.loadObservations(ctx, mem, pathway)
	if err != nil {
		_ = stateDAO.MarkFailed(ctx, s.memories.db, mem.ID, err.Error(), now)
		return fmt.Errorf("memory: load observations: %w", err)
	}

	systemPrompt, userPrompt := buildConsolidationPrompt(mem, rows, observations)
	reply, err := s.consolidationChat(ctx, mem, systemPrompt, userPrompt)
	if err != nil {
		_ = stateDAO.MarkFailed(ctx, s.memories.db, mem.ID, err.Error(), now)
		if errors.Is(err, errModelConfigUnavailable) || errors.Is(err, permission.ErrPermissionDenied) {
			// A missing or forbidden model never fixes itself; the durable task
			// must fail instead of burning its retry budget.
			return fmt.Errorf("%w: consolidation for %s: %v", errPermanentMemoryTask, mem.ID, err)
		}
		return fmt.Errorf("memory: consolidation chat call: %w", err)
	}
	plans, err := parseConsolidationResponse(reply, rows, observations)
	if err != nil {
		_ = stateDAO.MarkFailed(ctx, s.memories.db, mem.ID, err.Error(), now)
		return fmt.Errorf("memory: parse consolidation reply: %w", err)
	}
	if err := s.applyConsolidation(ctx, mem, rows, plans, now); err != nil {
		_ = stateDAO.MarkFailed(ctx, s.memories.db, mem.ID, err.Error(), now)
		return fmt.Errorf("memory: apply consolidation: %w", err)
	}

	// The pass merges one batch. When more rows arrived while it ran, the memory
	// stays pending and the next task picks them up; otherwise it is idle.
	more, err := s.memories.hasUnconsolidatedRows(ctx, mem)
	if err != nil {
		_ = stateDAO.MarkFailed(ctx, s.memories.db, mem.ID, err.Error(), now)
		return fmt.Errorf("memory: check remaining rows: %w", err)
	}
	if more {
		if err := stateDAO.MarkPending(ctx, s.memories.db, mem.ID, now); err != nil {
			return fmt.Errorf("memory: mark %s pending: %w", mem.ID, err)
		}
		if err := s.completeConsolidationTask(ctx, task, leaseOwner,
			fmt.Sprintf("Consolidated %d row(s); more rows are queued.", len(rows)), now); err != nil {
			return err
		}
		s.requestMemoryConsolidation(ctx, mem)
		return nil
	}
	if err := stateDAO.MarkConsolidated(ctx, s.memories.db, mem.ID, now); err != nil {
		return fmt.Errorf("memory: mark %s consolidated: %w", mem.ID, err)
	}
	return s.completeConsolidationTask(ctx, task, leaseOwner,
		fmt.Sprintf("Consolidated %d row(s) into %d observation(s).", len(rows), len(plans)), now)
}

// completeConsolidationTask closes the durable task after the pass committed.
func (s *MemoryMessageService) completeConsolidationTask(ctx context.Context, task *entity.MemoryTask, leaseOwner, progressMsg string, now time.Time) error {
	completed, err := s.memoryTaskDAO.CompleteConsolidation(ctx, s.memories.db, task.TaskID, leaseOwner, progressMsg, now)
	if err != nil {
		return fmt.Errorf("memory: complete consolidation task %s: %w", task.TaskID, err)
	}
	if !completed {
		return fmt.Errorf("memory: consolidation task %s lost its lease before completion", task.TaskID)
	}
	return nil
}

// loadUnconsolidatedRows reads the oldest fact/note rows a memory has not merged
// yet. Observations themselves are excluded: they are the output of this pass,
// never its input.
func (s *MemoryService) loadUnconsolidatedRows(ctx context.Context, mem *CreateMemoryResponse) ([]consolidationSourceRow, error) {
	if s == nil || s.docEngine == nil {
		return nil, errors.New("message store is not initialized")
	}
	req := &enginetypes.SearchRequest{
		IndexNames:   []string{MemoryIndexName(mem.TenantID)},
		Limit:        memoryConsolidationBatchSize,
		SelectFields: []string{"id", "message_id", "message_type", "bucket", "content", "valid_at", "invalid_at", "meta"},
		Filter: map[string]interface{}{
			"memory_id":    []string{mem.ID},
			"message_type": consolidationSourceTypes(),
			"status":       1,
			"must_not":     map[string]interface{}{"exists": "consolidated_at"},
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
		row := consolidationSourceRow{
			ID:          memoryStringParam(chunk["id"]),
			MessageType: memoryStringParam(chunk["message_type"]),
			Content:     memoryStringParam(chunk["content"]),
			ValidAt:     memoryStringParam(chunk["valid_at"]),
			InvalidAt:   memoryStringParam(chunk["invalid_at"]),
			MessageID:   memoryInt64Param(chunk["message_id"]),
			Meta:        decodeMemoryRowMeta(chunk["meta"]),
		}
		if row.MessageID == 0 {
			row.MessageID = messageIDFromDocID(row.ID)
		}
		if row.ID == "" || row.MessageID == 0 || strings.TrimSpace(row.Content) == "" {
			continue
		}
		row.Pathway = memoryStringParam(chunk["bucket"])
		if row.Pathway == "" {
			// A row stored before extraction stamped its bucket: recover it from
			// the compiled entity when the content is still that JSON.
			row.Pathway = consolidationPathwayFromContent(row.Content)
		}
		rows = append(rows, row)
	}
	// Merge one pathway per pass. A batch that mixed world facts with experiences
	// would let the model write "I deployed it" into the same observation as
	// "the service runs v2", which is exactly the merge hindsight keeps apart.
	// Rows of the other pathways stay unconsolidated and are picked up by the
	// next pass, which the queue already schedules.
	return firstPathwayBatch(rows), nil
}

// firstPathwayBatch keeps the rows that share the first row's pathway. The
// remaining rows are left unconsolidated on purpose: the caller's queue picks
// them up in the next pass.
func firstPathwayBatch(rows []consolidationSourceRow) []consolidationSourceRow {
	if len(rows) == 0 {
		return nil
	}
	pathway := rows[0].Pathway
	batch := make([]consolidationSourceRow, 0, len(rows))
	for _, row := range rows {
		if row.Pathway == pathway {
			batch = append(batch, row)
		}
	}
	return batch
}

// hasUnconsolidatedRows reports whether the pass left rows behind, so the
// caller can queue the next batch instead of reporting the memory as idle.
func (s *MemoryService) hasUnconsolidatedRows(ctx context.Context, mem *CreateMemoryResponse) (bool, error) {
	if s == nil || s.docEngine == nil {
		return false, errors.New("message store is not initialized")
	}
	req := &enginetypes.SearchRequest{
		IndexNames:   []string{MemoryIndexName(mem.TenantID)},
		Limit:        1,
		SelectFields: []string{"id"},
		Filter: map[string]interface{}{
			"memory_id":    []string{mem.ID},
			"message_type": consolidationSourceTypes(),
			"status":       1,
			"must_not":     map[string]interface{}{"exists": "consolidated_at"},
		},
		MatchExprs: []interface{}{},
		OrderBy:    (&enginetypes.OrderByExpr{}).Asc("message_id"),
	}
	result, err := s.docEngine.Search(ctx, req)
	if err != nil {
		return false, err
	}
	return result != nil && len(result.Chunks) > 0, nil
}

// loadObservations reads the observations of one pathway the model may rewrite.
// The pathway filter is what keeps the two buckets apart: a fact batch never sees
// an experience observation, so it cannot restate or rewrite one.
func (s *MemoryService) loadObservations(ctx context.Context, mem *CreateMemoryResponse, pathway string) ([]consolidationObservation, error) {
	if s == nil || s.docEngine == nil {
		return nil, errors.New("message store is not initialized")
	}
	req := &enginetypes.SearchRequest{
		IndexNames:   []string{MemoryIndexName(mem.TenantID)},
		Limit:        memoryConsolidationObservationLimit,
		SelectFields: []string{"id", "bucket", "meta", "content"},
		Filter: map[string]interface{}{
			"memory_id":    []string{mem.ID},
			"message_type": []string{memoryObservationType},
			"bucket":       []string{pathway},
			"status":       1,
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
	observations := make([]consolidationObservation, 0, len(result.Chunks))
	for _, chunk := range result.Chunks {
		meta := decodeMemoryRowMeta(chunk["meta"])
		observation := consolidationObservation{
			ID:               memoryStringParam(chunk["id"]),
			Pathway:          memoryStringParam(chunk["bucket"]),
			Key:              meta.ObservationKey,
			Text:             memoryStringParam(chunk["content"]),
			Scopes:           meta.ObservationScopes,
			ProofCount:       len(meta.SourceMessageIDs),
			SourceMessageIDs: meta.SourceMessageIDs,
		}
		if observation.ID == "" || strings.TrimSpace(observation.Text) == "" {
			continue
		}
		if observation.Key == "" {
			observation.Key = observationKeyFromText(observation.Text)
		}
		observations = append(observations, observation)
	}
	return observations, nil
}

// applyConsolidation writes the model's observations and stamps the rows they
// were built from. Both halves are idempotent: an observation is matched by key
// (or by identical text), and a row's consolidated_at is written once.
func (s *MemoryMessageService) applyConsolidation(ctx context.Context, mem *CreateMemoryResponse, rows []consolidationSourceRow, plans []plannedObservation, now time.Time) error {
	rowIDs := make(map[string]struct{}, len(rows))
	rowMeta := make(map[string]memoryRowMeta, len(rows))
	for _, row := range rows {
		rowIDs[row.ID] = struct{}{}
		rowMeta[row.ID] = row.Meta
	}

	stamp := now.Format(memoryTimeLayout)
	assigned := make(map[string]string) // source doc id -> observation doc id
	for _, plan := range plans {
		sourceIDs := make([]string, 0, len(plan.SourceMessageIDs))
		sourceMessages := make([]int64, 0, len(plan.SourceMessageIDs))
		for _, messageID := range plan.SourceMessageIDs {
			docID := fmt.Sprintf("%s_%d", mem.ID, messageID)
			if _, ok := rowIDs[docID]; !ok {
				continue
			}
			sourceIDs = append(sourceIDs, docID)
			sourceMessages = append(sourceMessages, messageID)
		}
		text := strings.TrimSpace(plan.Text)
		if len(sourceIDs) == 0 || text == "" {
			continue
		}
		observationID := ""
		if plan.Existing != nil {
			// The rewrite keeps every scope the observation already covered: the
			// model sees the key, not the stored scopes, so replacing them would
			// lose history.
			merged := mergeMessageIDs(plan.Existing.SourceMessageIDs, sourceMessages)
			scopes := mergeScopes(plan.Existing.Scopes, plan.Scopes)
			updates := map[string]interface{}{
				"content":         text,
				"bucket":          plan.Pathway,
				"meta":            encodeMemoryRowMeta(newObservationMeta(plan.Key, scopes, merged)),
				"consolidated_at": stamp,
			}
			if err := s.memories.docEngine.UpdateChunks(ctx,
				map[string]interface{}{"id": plan.Existing.ID}, updates,
				MemoryIndexName(mem.TenantID), mem.ID); err != nil {
				return fmt.Errorf("update observation %s: %w", plan.Existing.ID, err)
			}
			observationID = plan.Existing.ID
		} else {
			messageID := generateRawMessageID(ctx, s.kvrocksClient)
			docID := fmt.Sprintf("%s_%d", mem.ID, messageID)
			message := map[string]any{
				"id":              docID,
				"message_id":      messageID,
				"message_type":    memoryObservationType,
				"source_id":       0,
				"memory_id":       mem.ID,
				"user_id":         mem.Memory.UserID,
				"agent_id":        "",
				"session_id":      "",
				"content":         text,
				"valid_at":        stamp,
				"invalid_at":      nil,
				"forget_at":       nil,
				"status":          true,
				"bucket":          plan.Pathway,
				"meta":            encodeMemoryRowMeta(newObservationMeta(plan.Key, plan.Scopes, sourceMessages)),
				"consolidated_at": stamp,
			}
			if err := s.saveMessageRows(ctx, mem, []map[string]any{message}); err != nil {
				return fmt.Errorf("insert observation %s: %w", plan.Key, err)
			}
			observationID = docID
		}
		for _, docID := range sourceIDs {
			assigned[docID] = observationID
		}
	}

	// Rows the model dropped as chatter are considered too: they were shown to
	// the model, so stamping them stops them from being re-sent every pass.
	unassigned := make([]consolidationSourceRow, 0, len(rows))
	for _, row := range rows {
		if _, ok := assigned[row.ID]; !ok {
			unassigned = append(unassigned, row)
		}
	}
	byObservation := make(map[string][]string, len(assigned))
	for docID, observationID := range assigned {
		byObservation[observationID] = append(byObservation[observationID], docID)
	}
	for observationID, ids := range byObservation {
		// The stamp adds the observation id to each row's own state instead of
		// replacing it: the fact's classification, occurrence window and entities
		// live nowhere else, so overwriting meta would erase them the moment the
		// row is consolidated. Rows of one observation differ, so group by the
		// encoded state and write one update per distinct value.
		byMeta := make(map[string][]string, len(ids))
		for _, docID := range ids {
			meta := rowMeta[docID]
			meta.ObservationID = observationID
			encoded := encodeMemoryRowMeta(meta)
			byMeta[encoded] = append(byMeta[encoded], docID)
		}
		for encoded, groupIDs := range byMeta {
			if err := s.memories.docEngine.UpdateChunks(ctx,
				map[string]interface{}{"id": groupIDs},
				map[string]interface{}{
					"consolidated_at": stamp,
					"meta":            encoded,
				}, MemoryIndexName(mem.TenantID), mem.ID); err != nil {
				return fmt.Errorf("stamp consolidated rows: %w", err)
			}
		}
	}
	return s.markRowsConsolidated(ctx, mem, unassigned, now)
}

// saveMessageRows stores rows through the injected writer (production:
// embedAndSaveMessages).
func (s *MemoryMessageService) saveMessageRows(ctx context.Context, mem *CreateMemoryResponse, messages []map[string]any) error {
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
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	if err := s.memories.docEngine.UpdateChunks(ctx,
		map[string]interface{}{"id": ids},
		map[string]interface{}{
			"consolidated_at": now.Format(memoryTimeLayout),
		}, MemoryIndexName(mem.TenantID), mem.ID); err != nil {
		return fmt.Errorf("stamp consolidated rows: %w", err)
	}
	return nil
}

// consolidationSourceTypes are the stored row types consolidation merges: the
// extraction pipelines, never observations or raw conversations.
func consolidationSourceTypes() []string {
	return []string{"memory_notes", "memory_facts"}
}

// buildConsolidationPrompt renders the mission, the observations the model may
// rewrite, and the new rows. The output contract is JSON only.
func buildConsolidationPrompt(mem *CreateMemoryResponse, rows []consolidationSourceRow, observations []consolidationObservation) (string, string) {
	// The memory description states what this memory is for; the extraction
	// system prompt is an output contract for extraction and would fight the
	// observation schema here.
	mission := memoryDefaultConsolidationMission
	if mem != nil && mem.Memory.Description != nil {
		if custom := strings.TrimSpace(*mem.Memory.Description); custom != "" {
			mission = custom
		}
	}

	pathway := memoryPathwayFact
	if len(rows) > 0 {
		pathway = rows[0].Pathway
	}
	system := strings.Join([]string{
		"You consolidate a memory bank into observations.",
		"",
		"An observation is one durable statement about a subject and one attribute: what is true, who or what is involved, and how it stands now. Rows arrive one message at a time; an observation is the merged, current understanding of those rows.",
		"",
		"Rules:",
		"- Only use the rows below. Never invent facts, names, numbers or dates.",
		"- Each observation has a stable ASCII kebab-case key describing subject and attribute, e.g. \"alice-employer\" or \"project-atlas-deadline\".",
		"- When the new rows talk about the same subject and attribute as an EXISTING observation, reuse that observation's key exactly and rewrite its text to the current state. Keep a changed old value as history in the same sentence (\"... ; previously ...\").",
		"- A row that only restates what an existing observation already says adds no new text: list its id under that observation and leave the text as it is.",
		"- A row with no lasting knowledge (greeting, thanks, small talk, a momentary screen state) goes into \"dropped\".",
		"- Every input row id must appear exactly once: either under an observation's source_ids or in dropped.",
		"- Reuse an existing observation only when it describes the same subject and attribute.",
		"- " + consolidationMergeInstruction(pathway),
		"- Write each observation in the language of its source rows; never translate.",
		"",
		"Return JSON only, with this shape:",
		`{"observations":[{"key":"alice-employer","text":"Alice works at Acme (since 2024); previously at Initech.","scopes":["career"],"source_ids":[12,19]}],"dropped":[7]}`,
	}, "\n")

	var user strings.Builder
	user.WriteString("## Mission\n")
	user.WriteString(mission)
	user.WriteString("\n\n## Existing observations\n")
	if len(observations) == 0 {
		user.WriteString("(none)\n")
	}
	for _, observation := range observations {
		user.WriteString(fmt.Sprintf("- key: %s | proof_count: %d | text: %s\n",
			observation.Key, observation.ProofCount, oneLine(observation.Text)))
	}
	user.WriteString("\n## New rows\n")
	for _, row := range rows {
		user.WriteString(fmt.Sprintf("- id: %d | type: %s | valid_at: %s",
			row.MessageID, row.Pathway, row.ValidAt))
		if row.InvalidAt != "" {
			user.WriteString(fmt.Sprintf(" | invalid_at: %s", row.InvalidAt))
		}
		user.WriteString(" | text: ")
		user.WriteString(oneLine(row.Content))
		user.WriteString("\n")
	}
	return system, user.String()
}

// consolidationMergeInstruction tells the model what one pathway's observations
// state. A pass merges one pathway, so the instruction is fixed for the whole
// reply; an unknown pathway is treated as world truth.
func consolidationMergeInstruction(pathway string) string {
	switch pathway {
	case memoryPathwayExperience:
		return "These rows and observations are experiences: what the agent or the user went through. State the action and its outcome; never turn an experience into a general truth about the world."
	case memoryPathwayEpisode:
		return "These rows and observations are episodes: events that happened. State what happened, when, who took part and how it ended."
	case memoryPathwayProcedure:
		return "These rows and observations are procedures: a repeatable way of doing something. State the goal and the ordered steps; never merge a one-off event into it."
	default:
		return "These rows and observations are world facts: what is or was true. State the current state of the world; never write what someone did or felt about it."
	}
}

// parseConsolidationResponse turns the model reply into planned observations,
// resolving each against the rows and observations that were shown. Unknown row
// ids are dropped, so a hallucinated id cannot invent evidence.
func parseConsolidationResponse(reply string, rows []consolidationSourceRow, observations []consolidationObservation) ([]plannedObservation, error) {
	payload := extractJSONObject(reply)
	if payload == "" {
		return nil, errors.New("reply contains no JSON object")
	}
	var wire struct {
		Observations []struct {
			Key       string   `json:"key"`
			Text      string   `json:"text"`
			Scopes    []string `json:"scopes"`
			SourceIDs []any    `json:"source_ids"`
		} `json:"observations"`
	}
	if err := json.Unmarshal([]byte(payload), &wire); err != nil {
		return nil, fmt.Errorf("decode reply: %w", err)
	}

	knownRows := make(map[int64]struct{}, len(rows))
	for _, row := range rows {
		knownRows[row.MessageID] = struct{}{}
	}
	// Every row in a batch shares one pathway, and so does every observation
	// the model is shown; the plan carries it so the written observation keeps
	// the bucket it belongs to.
	pathway := memoryPathwayFact
	if len(rows) > 0 {
		pathway = rows[0].Pathway
	}
	byKey := make(map[string]*consolidationObservation, len(observations))
	byText := make(map[string]*consolidationObservation, len(observations))
	for i := range observations {
		byKey[normalizeObservationKey(observations[i].Key)] = &observations[i]
		byText[normalizeFactText(observations[i].Text)] = &observations[i]
	}

	plans := make([]plannedObservation, 0, len(wire.Observations))
	planIndex := make(map[string]int, len(wire.Observations))
	for _, item := range wire.Observations {
		text := strings.TrimSpace(item.Text)
		if text == "" {
			continue
		}
		key := normalizeObservationKey(item.Key)
		if key == "" {
			key = observationKeyFromText(text)
		}
		sourceIDs := make([]int64, 0, len(item.SourceIDs))
		seen := make(map[int64]struct{}, len(item.SourceIDs))
		for _, raw := range item.SourceIDs {
			id := anyInt64(raw)
			if id == 0 {
				continue
			}
			if _, ok := knownRows[id]; !ok {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			sourceIDs = append(sourceIDs, id)
		}
		if len(sourceIDs) == 0 {
			continue
		}
		existing := byKey[key]
		if existing == nil {
			existing = byText[normalizeFactText(text)]
		}
		scopes := make([]string, 0, len(item.Scopes))
		for _, scope := range item.Scopes {
			if scope = strings.TrimSpace(scope); scope != "" {
				scopes = append(scopes, scope)
			}
		}
		if at, ok := planIndex[key]; ok {
			// The reply mentioned the same key twice: merge both into one
			// observation instead of inserting a duplicate row.
			plans[at].SourceMessageIDs = mergeMessageIDs(plans[at].SourceMessageIDs, sourceIDs)
			plans[at].Scopes = mergeScopes(plans[at].Scopes, scopes)
			continue
		}
		planIndex[key] = len(plans)
		plans = append(plans, plannedObservation{
			Key:              key,
			Pathway:          pathway,
			Text:             text,
			Scopes:           scopes,
			SourceMessageIDs: sourceIDs,
			Existing:         existing,
		})
	}
	return plans, nil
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

// mergeScopes unions two scope lists, keeping first-seen order.
func mergeScopes(existing, incoming []string) []string {
	seen := make(map[string]struct{}, len(existing)+len(incoming))
	merged := make([]string, 0, len(existing)+len(incoming))
	for _, list := range [][]string{existing, incoming} {
		for _, scope := range list {
			if _, dup := seen[scope]; dup {
				continue
			}
			seen[scope] = struct{}{}
			merged = append(merged, scope)
		}
	}
	return merged
}

// nonNilStrings renders a nil slice as an empty JSON array, so a consumer that
// reads `.length` on the list never sees null.
func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// oneLine collapses whitespace so one row cannot break the prompt's list shape.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// extractJSONObject returns the first JSON object in a model reply, tolerating
// code fences and surrounding prose.
func extractJSONObject(reply string) string {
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
	case float64:
		return int64(typed)
	case json.Number:
		parsed, _ := typed.Int64()
		return parsed
	}
	return 0
}

// chatForConsolidation is the production chat invoker: the memory's own chat
// model, through the model factory and the provider-group failover.
func (s *MemoryMessageService) chatForConsolidation(ctx context.Context, mem *CreateMemoryResponse, systemPrompt, userPrompt string) (string, error) {
	if mem == nil {
		return "", errors.New("memory: nil memory config")
	}
	llmRef := mem.LLMID
	if mem.TenantLLMID != nil && *mem.TenantLLMID != "" {
		llmRef = *mem.TenantLLMID
	}
	if strings.TrimSpace(llmRef) == "" {
		return "", fmt.Errorf("%w: memory %s has no chat model", errModelConfigUnavailable, mem.ID)
	}
	messages := []models.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userPrompt},
	}
	jsonMode := true
	temperature := 0.0
	config := &models.ChatConfig{JSONMode: &jsonMode, Temperature: &temperature}
	answer := ""
	err := dao.InvokeWithGroupFailover(ctx, s.memories.db, mem.TenantID, entity.ModelTypeChat, llmRef,
		func(ctx context.Context) (*models.ChatModel, error) {
			return NewModelFactory().NewChatModel(permission.WithTenantID(ctx, mem.TenantID), llmRef)
		}, nil,
		func(ctx context.Context, chatModel *models.ChatModel) error {
			resp, callErr := chatModel.ChatWithMessages(ctx, messages, config, nil)
			if callErr != nil {
				return callErr
			}
			if resp == nil || resp.Answer == nil || strings.TrimSpace(*resp.Answer) == "" {
				return fmt.Errorf("%w: consolidation reply is empty", errMemoryChatCall)
			}
			answer = *resp.Answer
			return nil
		}, nil)
	if err != nil {
		return "", err
	}
	return answer, nil
}

// GetConsolidation reports the consolidation state of one memory.
func (s *MemoryService) GetConsolidation(ctx context.Context, memoryID string) (map[string]interface{}, error) {
	memory, err := s.memoryWithAccess(ctx, memoryID, permission.OperationRead)
	if err != nil {
		return nil, err
	}
	return s.consolidationView(ctx, memory), nil
}

// RequestConsolidation queues a consolidation pass for one memory. It is the
// manual entry point; extraction queues the same pass on its own.
func (s *MemoryService) RequestConsolidation(ctx context.Context, memoryID string) (map[string]interface{}, error) {
	memory, err := s.memoryWithAccess(ctx, memoryID, permission.OperationUpdate)
	if err != nil {
		return nil, err
	}
	mem := formatRetDataFromMemory(memory)
	NewMemoryMessageService(s).requestMemoryConsolidation(ctx, mem)
	return s.consolidationView(ctx, memory), nil
}

// consolidationView renders the stored state, or the idle default before the
// first pass.
func (s *MemoryService) consolidationView(ctx context.Context, memory *entity.Memory) map[string]interface{} {
	view := map[string]interface{}{
		"status":          string(entity.MemoryConsolidationIdle),
		"consolidated_at": nil,
		"attempt_count":   0,
		"last_error":      "",
	}
	if s == nil || s.db == nil || memory == nil {
		return view
	}
	state, err := dao.NewMemoryConsolidationDAO().Get(ctx, s.db, memory.ID)
	if err != nil || state == nil {
		return view
	}
	view["status"] = string(state.Status)
	view["attempt_count"] = state.AttemptCount
	view["last_error"] = state.LastError
	if state.ConsolidatedAt != nil {
		view["consolidated_at"] = state.ConsolidatedAt.Format(memoryTimeLayout)
	}
	return view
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
		IndexNames: []string{MemoryIndexName(memory.TenantID)},
		Limit:      limit,
		SelectFields: []string{
			"id", "message_id", "bucket", "meta", "content", "valid_at", "consolidated_at", "status",
		},
		Filter: map[string]interface{}{
			"memory_id":    []string{memory.ID},
			"message_type": []string{memoryObservationType},
			"status":       1,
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
			"id":                 memoryStringParam(chunk["id"]),
			"message_id":         memoryInt64Param(chunk["message_id"]),
			"message_type":       memoryObservationType,
			"pathway":            memoryStringParam(chunk["bucket"]),
			"content":            memoryStringParam(chunk["content"]),
			"observation_key":    meta.ObservationKey,
			"observation_scopes": nonNilStrings(meta.ObservationScopes),
			"proof_count":        len(meta.SourceMessageIDs),
			"source_count":       len(meta.SourceMessageIDs),
			"valid_at":           memoryStringParam(chunk["valid_at"]),
			"consolidated_at":    memoryStringParam(chunk["consolidated_at"]),
			"status":             chunk["status"],
		})
	}
	return observations, nil
}
