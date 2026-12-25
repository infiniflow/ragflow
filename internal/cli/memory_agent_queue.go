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

package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"ragflow/internal/memoryagent"
)

const (
	agentBatchPending     = "pending"
	agentBatchRetry       = "retry"
	agentBatchPaused      = "paused"
	agentBatchFrozen      = "frozen"
	agentBatchQuarantined = "quarantined"

	agentReminderText = "RAGFlow Memory is available for this session. Use memory_search_facts for extracted facts and observations, memory_search_messages for raw conversation records, and memory_read_record to read a complete record. Repeat the recall after compaction."
)

type agentHostObservation struct {
	Host        string `json:"host"`
	EventCount  int    `json:"event_count"`
	LastEventAt string `json:"last_event_at"`
	LastEvent   string `json:"last_event,omitempty"`
}

type agentQueueMetrics struct {
	HookSamples          int     `json:"hook_samples,omitempty"`
	HookTotalMs          float64 `json:"hook_total_ms,omitempty"`
	HookMaxMs            float64 `json:"hook_max_ms,omitempty"`
	UploadConfirmSamples int     `json:"upload_confirm_samples,omitempty"`
	UploadConfirmTotalMs float64 `json:"upload_confirm_total_ms,omitempty"`
	UploadConfirmMaxMs   float64 `json:"upload_confirm_max_ms,omitempty"`
}

type agentPendingTool struct {
	ToolUseID string         `json:"tool_use_id"`
	ToolName  string         `json:"tool_name"`
	ToolInput map[string]any `json:"tool_input,omitempty"`
}

type agentPendingToolList []agentPendingTool

func (l *agentPendingToolList) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		*l = nil
		return nil
	}
	if trimmed[0] == '[' {
		var list []agentPendingTool
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return err
		}
		*l = list
		return nil
	}
	var legacy map[string]agentPendingTool
	if err := json.Unmarshal(trimmed, &legacy); err != nil {
		return err
	}
	keys := make([]string, 0, len(legacy))
	for key := range legacy {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]agentPendingTool, 0, len(keys))
	for _, key := range keys {
		out = append(out, legacy[key])
	}
	*l = out
	return nil
}

type agentPendingToolResult struct {
	ToolUseID    string         `json:"tool_use_id"`
	ToolName     string         `json:"tool_name,omitempty"`
	ToolInput    map[string]any `json:"tool_input,omitempty"`
	ToolResponse any            `json:"tool_response,omitempty"`
	IsError      bool           `json:"is_error,omitempty"`
}

type agentPendingSubagent struct {
	AgentID   string   `json:"agent_id"`
	AgentType string   `json:"agent_type,omitempty"`
	Task      string   `json:"task,omitempty"`
	Evidence  []string `json:"evidence,omitempty"`
}

type agentInFlightTurn struct {
	TurnID              string                          `json:"turn_id"`
	ConversationAt      string                          `json:"conversation_at"`
	LastActivityAt      string                          `json:"last_activity_at"`
	UserInputs          []string                        `json:"user_inputs,omitempty"`
	Progress            []string                        `json:"progress,omitempty"`
	Attachments         []memoryagent.Attachment        `json:"attachments,omitempty"`
	PendingTools        agentPendingToolList            `json:"pending_tools,omitempty"`
	PendingToolResults  []agentPendingToolResult        `json:"pending_tool_results,omitempty"`
	PendingSubagents    map[string]agentPendingSubagent `json:"pending_subagents,omitempty"`
	RawExecution        []memoryagent.ExecutionItem     `json:"raw_execution,omitempty"`
	ExecutionOmitted    int                             `json:"execution_omitted,omitempty"`
	CandidateResponse   string                          `json:"candidate_response,omitempty"`
	CandidateValid      bool                            `json:"candidate_valid,omitempty"`
	CandidateAt         string                          `json:"candidate_at,omitempty"`
	ExplicitInterrupted bool                            `json:"explicit_interrupted,omitempty"`
	InterruptedAt       string                          `json:"interrupted_at,omitempty"`
	SeenEvents          map[string]bool                 `json:"seen_events,omitempty"`
	Promoted            bool                            `json:"promoted,omitempty"`
}

type agentReadyTurn struct {
	TurnID string           `json:"turn_id"`
	Turn   memoryagent.Turn `json:"turn"`
}

type agentSessionBuffer struct {
	Key                      string                        `json:"key"`
	BaseURL                  string                        `json:"base_url"`
	InstanceID               string                        `json:"instance_id,omitempty"`
	MemoryID                 string                        `json:"memory_id"`
	PrincipalID              string                        `json:"principal_id,omitempty"`
	AgentID                  string                        `json:"agent_id"`
	SessionID                string                        `json:"session_id"`
	Host                     string                        `json:"host,omitempty"`
	CWD                      string                        `json:"cwd,omitempty"`
	TurnCount                int                           `json:"turn_count"`
	CapturedTurnSeq          int                           `json:"captured_turn_seq,omitempty"`
	CompactedPendingReminder bool                          `json:"compacted_pending_reminder,omitempty"`
	LastRemindedTurnID       string                        `json:"last_reminded_turn_id,omitempty"`
	SeenTurns                map[string]bool               `json:"seen_turns,omitempty"`
	CompletedTurns           map[string]bool               `json:"completed_turns,omitempty"`
	ActiveTurns              map[string]*agentInFlightTurn `json:"active_turns,omitempty"`
	ActiveTurnOrder          []string                      `json:"active_turn_order,omitempty"`
	ReadyTurns               []agentReadyTurn              `json:"ready_turns,omitempty"`
	LastEnqueuedAt           string                        `json:"last_enqueued_at,omitempty"`
	UpdatedAt                string                        `json:"updated_at,omitempty"`
}

type agentQueueState struct {
	Version                int                              `json:"version"`
	HostObservations       map[string]*agentHostObservation `json:"host_observations,omitempty"`
	Sessions               map[string]*agentSessionBuffer   `json:"sessions,omitempty"`
	DroppedIncompleteCount int                              `json:"dropped_incomplete_count,omitempty"`
	SkippedEmptyCount      int                              `json:"skipped_empty_count,omitempty"`
	CapacityPaused         bool                             `json:"capacity_paused,omitempty"`
	LastUploadAt           string                           `json:"last_upload_at,omitempty"`
	LastError              string                           `json:"last_error,omitempty"`
	Metrics                agentQueueMetrics                `json:"metrics,omitempty"`
}

type agentSealedBatch struct {
	BatchID        string          `json:"batch_id"`
	IdempotencyKey string          `json:"idempotency_key"`
	BaseURL        string          `json:"base_url"`
	InstanceID     string          `json:"instance_id,omitempty"`
	MemoryID       string          `json:"memory_id"`
	PrincipalID    string          `json:"principal_id,omitempty"`
	UserID         string          `json:"user_id,omitempty"`
	AgentID        string          `json:"agent_id"`
	SessionID      string          `json:"session_id"`
	Host           string          `json:"host,omitempty"`
	State          string          `json:"state"`
	Reason         string          `json:"reason,omitempty"`
	SealTrigger    string          `json:"seal_trigger,omitempty"`
	TurnCount      int             `json:"turn_count"`
	PayloadBytes   int             `json:"payload_bytes"`
	CreatedAt      string          `json:"created_at"`
	SealedAt       string          `json:"sealed_at"`
	LastAttemptAt  string          `json:"last_attempt_at,omitempty"`
	NextRetryAt    string          `json:"next_retry_at,omitempty"`
	Attempts       int             `json:"attempts,omitempty"`
	LastError      string          `json:"last_error,omitempty"`
	RawID          string          `json:"raw_id,omitempty"`
	ClaimOwner     string          `json:"claim_owner,omitempty"`
	ClaimedAt      string          `json:"claimed_at,omitempty"`
	Request        json.RawMessage `json:"request"`
}

type agentQueueStore struct {
	rootDir    string
	batchesDir string
	statePath  string
	lockPath   string
}

func openAgentQueueStore(env MemoryCLIEnv) (*agentQueueStore, error) {
	root, err := resolveMemoryAgentStateDir(env)
	if err != nil {
		return nil, err
	}
	batches := filepath.Join(root, "batches")
	if err := ensurePrivateDir(batches); err != nil {
		return nil, err
	}
	return &agentQueueStore{
		rootDir:    root,
		batchesDir: batches,
		statePath:  filepath.Join(root, "state.json"),
		lockPath:   filepath.Join(root, "lock"),
	}, nil
}

func (q *agentQueueStore) withLock(fn func(state *agentQueueState) error) error {
	unlock, err := lockMemoryAgentFile(q.lockPath)
	if err != nil {
		return err
	}
	defer unlock()
	state, err := q.loadStateLocked()
	if err != nil {
		return err
	}
	if err := fn(state); err != nil {
		return err
	}
	return q.saveStateLocked(state)
}

func (q *agentQueueStore) loadStateLocked() (*agentQueueState, error) {
	state := &agentQueueState{Version: 1, HostObservations: map[string]*agentHostObservation{}, Sessions: map[string]*agentSessionBuffer{}}
	data, err := os.ReadFile(q.statePath)
	if err != nil {
		if os.IsNotExist(err) {
			return state, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return state, nil
	}
	if err := json.Unmarshal(data, state); err != nil {
		return nil, fmt.Errorf("corrupt local hook state: %w", err)
	}
	if state.Version <= 0 {
		state.Version = 1
	}
	if state.HostObservations == nil {
		state.HostObservations = map[string]*agentHostObservation{}
	}
	if state.Sessions == nil {
		state.Sessions = map[string]*agentSessionBuffer{}
	}
	for _, sess := range state.Sessions {
		if sess == nil {
			continue
		}
		if sess.SeenTurns == nil {
			sess.SeenTurns = map[string]bool{}
		}
		if sess.CompletedTurns == nil {
			sess.CompletedTurns = map[string]bool{}
		}
		if sess.ActiveTurns == nil {
			sess.ActiveTurns = map[string]*agentInFlightTurn{}
		}
		for _, turn := range sess.ActiveTurns {
			if turn.SeenEvents == nil {
				turn.SeenEvents = map[string]bool{}
			}
		}
	}
	return state, nil
}

func (q *agentQueueStore) saveStateLocked(state *agentQueueState) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return atomicWritePrivateFile(q.rootDir, q.statePath, data)
}

func safeAgentBatchID(id string) bool {
	if len(id) < 8 || len(id) > 80 {
		return false
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func (q *agentQueueStore) saveBatchLocked(b *agentSealedBatch) error {
	if !safeAgentBatchID(b.BatchID) {
		return errors.New("invalid batch id")
	}
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return atomicWritePrivateFile(q.batchesDir, filepath.Join(q.batchesDir, b.BatchID+".json"), data)
}

func (q *agentQueueStore) loadBatchLocked(batchID string) (*agentSealedBatch, error) {
	if !safeAgentBatchID(batchID) {
		return nil, errors.New("invalid batch_id")
	}
	path := filepath.Join(q.batchesDir, batchID+".json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("batch %s not found or unsafe permissions", batchID)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var b agentSealedBatch
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, err
	}
	return &b, nil
}

func (q *agentQueueStore) deleteBatchLocked(batchID string) error {
	if !safeAgentBatchID(batchID) {
		return errors.New("invalid batch_id")
	}
	return removeIfExists(filepath.Join(q.batchesDir, batchID+".json"))
}

func (q *agentQueueStore) listBatchesLocked() ([]*agentSealedBatch, error) {
	entries, err := os.ReadDir(q.batchesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []*agentSealedBatch
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		if b, err := q.loadBatchLocked(id); err == nil {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SealedAt != out[j].SealedAt {
			return out[i].SealedAt < out[j].SealedAt
		}
		return out[i].BatchID < out[j].BatchID
	})
	return out, nil
}

func (q *agentQueueStore) totalUsageBytesLocked() int64 {
	var total int64
	if info, err := os.Stat(q.statePath); err == nil {
		total += info.Size()
	}
	if entries, err := os.ReadDir(q.batchesDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			if info, err := entry.Info(); err == nil {
				total += info.Size()
			}
		}
	}
	return total
}

func agentEventFingerprint(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:12])
}

type agentHookSettings struct {
	Config        *memoryagent.FileConfig
	Target        memoryagent.HostTarget
	BaseURL       string
	AgentID       string
	UserID        string
	RemindEnabled bool
}

type agentIngestResult struct {
	Captured        bool
	SealedBatchIDs  []string
	ShouldWakeFlush bool
	ReminderText    string
	SkippedReason   string
}

func agentSessionKey(host, memoryID, sessionID string) string {
	return host + "::" + memoryID + "::" + sessionID
}

func ensureAgentSession(state *agentQueueState, key, baseURL, memoryID, host, sessionID, agentID, cwd string) *agentSessionBuffer {
	sess := state.Sessions[key]
	if sess == nil {
		sess = &agentSessionBuffer{
			Key: key, Host: host, MemoryID: memoryID, SessionID: sessionID,
			SeenTurns: map[string]bool{}, CompletedTurns: map[string]bool{},
			ActiveTurns: map[string]*agentInFlightTurn{},
		}
		state.Sessions[key] = sess
	}
	if baseURL != "" {
		sess.BaseURL = baseURL
	}
	if agentID != "" {
		sess.AgentID = agentID
	}
	if cwd != "" {
		sess.CWD = cwd
	}
	if sess.SeenTurns == nil {
		sess.SeenTurns = map[string]bool{}
	}
	if sess.CompletedTurns == nil {
		sess.CompletedTurns = map[string]bool{}
	}
	if sess.ActiveTurns == nil {
		sess.ActiveTurns = map[string]*agentInFlightTurn{}
	}
	return sess
}

func agentEventTime(ev *memoryagent.Event, now time.Time) time.Time {
	if ev != nil && strings.TrimSpace(ev.Timestamp) != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(ev.Timestamp)); err == nil {
			return parsed.In(time.Local)
		}
		if parsed, err := memoryagent.ParseTimestamp(ev.Timestamp); err == nil {
			return parsed
		}
	}
	return now
}

func agentConversationAt(ev *memoryagent.Event, now time.Time) string {
	if ev != nil && strings.TrimSpace(ev.Timestamp) != "" {
		if _, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(ev.Timestamp)); err == nil {
			return strings.TrimSpace(ev.Timestamp)
		}
		if parsed, err := memoryagent.ParseTimestamp(ev.Timestamp); err == nil {
			return parsed.Format(time.RFC3339Nano)
		}
	}
	return now.Format(time.RFC3339Nano)
}

func agentParseTime(value string) (time.Time, bool) {
	if parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(value)); err == nil {
		return parsed, true
	}
	if parsed, err := memoryagent.ParseTimestamp(value); err == nil {
		return parsed, true
	}
	return time.Time{}, false
}

func agentRemoveFromOrder(order *[]string, target string) {
	out := (*order)[:0]
	for _, id := range *order {
		if id != target {
			out = append(out, id)
		}
	}
	*order = out
}

func agentFinalizeTurn(turn *agentInFlightTurn, sess *agentSessionBuffer) (memoryagent.Turn, bool) {
	if turn == nil {
		return memoryagent.Turn{}, false
	}
	agentFlushPendingToolEvents(turn, sess)
	userInput := strings.Join(turn.UserInputs, "\n")
	attachments := append([]memoryagent.Attachment(nil), turn.Attachments...)
	execution, omitted := memoryagent.CompactExecution(turn.RawExecution, 200)
	omitted += turn.ExecutionOmitted
	out := memoryagent.Turn{
		UserInput:        userInput,
		AgentResponse:    "",
		Progress:         append([]string(nil), turn.Progress...),
		ConversationAt:   turn.ConversationAt,
		Execution:        execution,
		ExecutionOmitted: omitted,
		Attachments:      attachments,
	}
	if turn.CandidateValid && strings.TrimSpace(turn.CandidateResponse) != "" {
		out.AgentResponse = turn.CandidateResponse
		out.TurnStatus = memoryagent.TurnStatusCompleted
	} else if turn.ExplicitInterrupted && len(execution) > 0 {
		out.TurnStatus = memoryagent.TurnStatusInterrupted
	} else {
		return memoryagent.Turn{}, false
	}
	if err := memoryagent.ValidateTurn(out, 0); err != nil {
		return memoryagent.Turn{}, false
	}
	return memoryagent.RedactTurn(out), true
}

func agentExecutionSession(sess, target *agentSessionBuffer) *agentSessionBuffer {
	if target != nil {
		return target
	}
	return sess
}

func agentCWDForTurn(sess *agentSessionBuffer) string {
	if sess == nil {
		return ""
	}
	return sess.CWD
}

func agentAppendToolExecution(turn *agentInFlightTurn, sess *agentSessionBuffer, host string, pending agentPendingTool, result agentPendingToolResult, hasResult bool) {
	if turn == nil {
		return
	}
	toolName := strings.TrimSpace(pending.ToolName)
	if toolName == "" {
		toolName = strings.TrimSpace(result.ToolName)
	}
	toolInput := pending.ToolInput
	if len(toolInput) == 0 && len(result.ToolInput) > 0 {
		toolInput = result.ToolInput
	}
	var toolResult any
	isError := false
	if hasResult {
		toolResult = result.ToolResponse
		isError = result.IsError
	}
	items := memoryagent.ExtractExecution(memoryagent.ToolEvent{
		Host: host, CWD: agentCWDForTurn(sess), ToolName: toolName, ToolInput: toolInput,
		ToolResult: toolResult, IsError: isError, ResultMissing: !hasResult,
	})
	turn.RawExecution = append(turn.RawExecution, items...)
}

func agentTakePendingTool(turn *agentInFlightTurn, toolUseID, toolName, host string, sess *agentSessionBuffer) bool {
	if turn == nil || len(turn.PendingTools) == 0 {
		return false
	}
	index := -1
	for i, pending := range turn.PendingTools {
		if toolUseID != "" {
			if pending.ToolUseID != toolUseID {
				continue
			}
			if toolName != "" && pending.ToolName != "" && !strings.EqualFold(pending.ToolName, toolName) {
				continue
			}
			index = i
			break
		}
		if len(turn.PendingTools) == 1 && (toolName == "" || pending.ToolName == "" || strings.EqualFold(pending.ToolName, toolName)) {
			index = 0
			break
		}
	}
	if index < 0 {
		return false
	}
	pending := turn.PendingTools[index]
	if len(turn.PendingToolResults) == 0 {
		return false
	}
	for i, result := range turn.PendingToolResults {
		if toolUseID != "" && result.ToolUseID != toolUseID {
			continue
		}
		if toolUseID == "" && result.ToolUseID != "" {
			continue
		}
		if pending.ToolName != "" && result.ToolName != "" && !strings.EqualFold(pending.ToolName, result.ToolName) {
			continue
		}
		turn.PendingTools = append(turn.PendingTools[:index], turn.PendingTools[index+1:]...)
		turn.PendingToolResults = append(turn.PendingToolResults[:i], turn.PendingToolResults[i+1:]...)
		agentAppendToolExecution(turn, sess, host, pending, result, true)
		return true
	}
	return false
}

func agentTakePendingToolResult(turn *agentInFlightTurn, sess *agentSessionBuffer, host string, result agentPendingToolResult) bool {
	if turn == nil || len(turn.PendingTools) == 0 {
		return false
	}
	toolName := strings.TrimSpace(result.ToolName)
	index := -1
	for i, pending := range turn.PendingTools {
		if result.ToolUseID != "" {
			if pending.ToolUseID != result.ToolUseID {
				continue
			}
		} else if len(turn.PendingTools) != 1 {
			continue
		}
		if toolName != "" && pending.ToolName != "" && !strings.EqualFold(toolName, pending.ToolName) {
			continue
		}
		index = i
		break
	}
	if index < 0 {
		return false
	}
	pending := turn.PendingTools[index]
	turn.PendingTools = append(turn.PendingTools[:index], turn.PendingTools[index+1:]...)
	agentAppendToolExecution(turn, sess, host, pending, result, true)
	return true
}

func agentFlushPendingToolEvents(turn *agentInFlightTurn, sess *agentSessionBuffer) {
	if turn == nil {
		return
	}
	for _, pending := range turn.PendingTools {
		agentAppendToolExecution(turn, sess, "", pending, agentPendingToolResult{}, false)
	}
	for _, result := range turn.PendingToolResults {
		toolName := strings.TrimSpace(result.ToolName)
		if toolName == "" {
			toolName = "unknown_tool"
		}
		items := memoryagent.ExtractExecution(memoryagent.ToolEvent{
			CWD: agentCWDForTurn(sess), ToolName: toolName, ToolInput: result.ToolInput,
			ToolResult: result.ToolResponse, IsError: result.IsError,
		})
		turn.RawExecution = append(turn.RawExecution, items...)
	}
	turn.PendingTools = nil
	turn.PendingToolResults = nil
}

func agentTurnAt(turn *agentInFlightTurn) time.Time {
	if at, ok := agentParseTime(turn.LastActivityAt); ok {
		return at
	}
	if at, ok := agentParseTime(turn.ConversationAt); ok {
		return at
	}
	return time.Time{}
}

func agentExpireIncompleteLocked(state *agentQueueState, now time.Time, expiryHours int) {
	if expiryHours <= 0 {
		expiryHours = memoryagent.DefaultIncompleteExpireHrs
	}
	cutoff := now.Add(-time.Duration(expiryHours) * time.Hour)
	for key, sess := range state.Sessions {
		if sess == nil {
			continue
		}
		for _, turnID := range append([]string(nil), sess.ActiveTurnOrder...) {
			turn := sess.ActiveTurns[turnID]
			if turn == nil {
				agentRemoveFromOrder(&sess.ActiveTurnOrder, turnID)
				continue
			}
			at := agentTurnAt(turn)
			if !at.IsZero() && at.Before(cutoff) {
				// A completed/interrupted turn already has a valid outcome: promote
				// it to ready and let normal idle flushing seal it instead of
				// dropping valid evidence as an incomplete temporary record.
				if finalized, ok := agentFinalizeTurn(turn, sess); ok {
					turn.Promoted = true
					sess.CompletedTurns[turn.TurnID] = true
					delete(sess.ActiveTurns, turnID)
					agentRemoveFromOrder(&sess.ActiveTurnOrder, turnID)
					sess.ReadyTurns = append(sess.ReadyTurns, agentReadyTurn{TurnID: turn.TurnID, Turn: finalized})
					sess.LastEnqueuedAt = now.Format(time.RFC3339)
					continue
				}
				delete(sess.ActiveTurns, turnID)
				agentRemoveFromOrder(&sess.ActiveTurnOrder, turnID)
				state.DroppedIncompleteCount++
			}
		}
		if len(sess.ActiveTurns) == 0 && len(sess.ReadyTurns) == 0 && !sess.CompactedPendingReminder && sess.LastRemindedTurnID == "" && len(sess.SeenTurns) == 0 {
			delete(state.Sessions, key)
		}
	}
}

func (q *agentQueueStore) ingestEvent(now time.Time, ev *memoryagent.Event, settings agentHookSettings) (*agentIngestResult, error) {
	started := time.Now()
	res := &agentIngestResult{}
	if ev == nil {
		return res, nil
	}
	host := ev.Host
	if host == "" {
		host = memoryagent.HostCodex
	}
	agentID := settings.AgentID
	if agentID == "" {
		agentID = "agent"
	}
	cfg := settings.Config
	err := q.withLock(func(state *agentQueueState) error {
		obs := state.HostObservations[host]
		if obs == nil {
			obs = &agentHostObservation{Host: host}
			state.HostObservations[host] = obs
		}
		obs.EventCount++
		obs.LastEventAt = now.Format(time.RFC3339)
		obs.LastEvent = ev.HookEventName

		if cfg != nil {
			agentExpireIncompleteLocked(state, now, cfg.IncompleteExpiryHours)
		} else {
			agentExpireIncompleteLocked(state, now, memoryagent.DefaultIncompleteExpireHrs)
		}

		sessionID := strings.TrimSpace(ev.SessionID)
		if sessionID == "" {
			res.SkippedReason = "missing_session_id"
			return nil
		}
		targetMemoryID := strings.TrimSpace(settings.Target.MemoryID)
		remindersOn := settings.RemindEnabled && settings.Target.ReadEnabled() && targetMemoryID != ""
		sessKeyReminder := ""
		if targetMemoryID != "" {
			sessKeyReminder = agentSessionKey(host, targetMemoryID, sessionID)
		}
		isSubagentInternal := strings.TrimSpace(ev.AgentID) != "" &&
			ev.HookEventName != memoryagent.EventSubagentStart &&
			ev.HookEventName != memoryagent.EventSubagentStop

		// Compaction markers are tracked independently of capture so Read Only
		// sessions still receive the post-compaction recall reminder.
		if !isSubagentInternal && sessKeyReminder != "" &&
			(ev.HookEventName == memoryagent.EventPreCompact || ev.HookEventName == memoryagent.EventPostCompact ||
				(ev.HookEventName == memoryagent.EventSessionStart && ev.Source == "compact")) {
			sess := ensureAgentSession(state, sessKeyReminder, settings.BaseURL, targetMemoryID, host, sessionID, agentID, ev.CWD)
			sess.CompactedPendingReminder = true
			sess.UpdatedAt = now.Format(time.RFC3339)
		}

		// Resolve a stable turn id for unnamed prompts and assign reminders.
		explicitTurnID := strings.TrimSpace(ev.TurnID)
		resolvedPromptTurnID := explicitTurnID
		if !isSubagentInternal && ev.HookEventName == memoryagent.EventUserPrompt && resolvedPromptTurnID == "" && sessKeyReminder != "" {
			if existing := state.Sessions[sessKeyReminder]; existing != nil {
				reused := ""
				if len(existing.ActiveTurnOrder) > 0 {
					lastID := existing.ActiveTurnOrder[len(existing.ActiveTurnOrder)-1]
					if last := existing.ActiveTurns[lastID]; last != nil && !last.CandidateValid && !last.ExplicitInterrupted {
						fp := agentPromptFingerprint(lastID, memoryagent.RedactText(ev.Prompt), ev.EventSeq, ev.Attachments)
						if last.SeenEvents[fp] {
							reused = lastID
						}
					}
				}
				if reused != "" {
					resolvedPromptTurnID = reused
				} else {
					seq := existing.CapturedTurnSeq
					if existing.TurnCount > seq {
						seq = existing.TurnCount
					}
					resolvedPromptTurnID = fmt.Sprintf("turn-%d", seq+1)
				}
			} else {
				resolvedPromptTurnID = "turn-1"
			}
		}

		if !isSubagentInternal && ev.HookEventName == memoryagent.EventUserPrompt && remindersOn && sessKeyReminder != "" {
			sess := ensureAgentSession(state, sessKeyReminder, settings.BaseURL, targetMemoryID, host, sessionID, agentID, ev.CWD)
			turnID := resolvedPromptTurnID
			if turnID == "" {
				turnID = fmt.Sprintf("turn-%d", sess.TurnCount+1)
			}
			if explicitTurnID == "" || !sess.CompletedTurns[explicitTurnID] {
				if !sess.SeenTurns[turnID] {
					sess.SeenTurns[turnID] = true
					sess.TurnCount++
				}
				if sess.LastRemindedTurnID != turnID {
					if sess.TurnCount == 1 || sess.CompactedPendingReminder {
						sess.LastRemindedTurnID = turnID
						sess.CompactedPendingReminder = false
						res.ReminderText = agentReminderText
					}
				}
			}
		}

		if !settings.Target.CaptureEnabled() {
			res.SkippedReason = "capture_disabled"
			return nil
		}
		if targetMemoryID == "" {
			res.SkippedReason = "target_missing"
			return nil
		}

		usage := q.totalUsageBytesLocked()
		isDrain := ev.HookEventName == memoryagent.EventStop || ev.HookEventName == memoryagent.EventInterrupt || ev.HookEventName == memoryagent.EventSessionEnd
		maxBytes := int64(memoryagent.DefaultQueueMaxBytes)
		if cfg != nil && cfg.QueueMaxBytes > 0 {
			maxBytes = cfg.QueueMaxBytes
		}
		if usage >= maxBytes {
			state.CapacityPaused = true
			if !isDrain {
				res.SkippedReason = "queue_capacity_full"
				return nil
			}
		} else if state.CapacityPaused {
			state.CapacityPaused = false
		}

		sessKey := agentSessionKey(host, targetMemoryID, sessionID)
		sess := ensureAgentSession(state, sessKey, settings.BaseURL, targetMemoryID, host, sessionID, agentID, ev.CWD)
		if strings.TrimSpace(sess.PrincipalID) == "" {
			sess.PrincipalID = settings.UserID
		}
		if strings.TrimSpace(sess.InstanceID) == "" && cfg != nil {
			sess.InstanceID = strings.TrimSpace(cfg.LocalInstanceID)
		}
		sess.UpdatedAt = now.Format(time.RFC3339)
		idleDur := time.Duration(memoryagent.DefaultFlushIdleMinutes) * time.Minute
		if cfg != nil && cfg.FlushIdleMinutes > 0 {
			idleDur = time.Duration(cfg.FlushIdleMinutes) * time.Minute
		}

		if ev.HookEventName == memoryagent.EventUserPrompt && !isSubagentInternal {
			// On a target switch, seal completed old-memory turns immediately;
			// unfinished old turns stay bound to their old memory until done.
			for _, other := range state.Sessions {
				if other == nil || other.Host != host || other.SessionID != sessionID || other.MemoryID == targetMemoryID {
					continue
				}
				// A completed turn below the batch threshold may still be
				// sitting in ActiveTurns with CandidateValid set (no later
				// prompt on the old library promoted it). Promote only
				// finalized turns; genuinely in-flight turns stay active.
				promoteFinalizedActiveTurnsLocked(other)
				if len(other.ReadyTurns) > 0 {
					sealed, err := q.sealAllReadyLocked(state, other, settings, "target_switch", now)
					if err != nil {
						return err
					}
					res.SealedBatchIDs = append(res.SealedBatchIDs, sealed...)
					res.ShouldWakeFlush = res.ShouldWakeFlush || len(sealed) > 0
				}
			}
			sealed, err := q.sealIdleSessionLocked(state, sess, settings, now, idleDur)
			if err != nil {
				return err
			}
			res.SealedBatchIDs = append(res.SealedBatchIDs, sealed...)
			res.ShouldWakeFlush = res.ShouldWakeFlush || len(sealed) > 0
		}

		drainSealed := func(ids []string) {
			res.SealedBatchIDs = append(res.SealedBatchIDs, ids...)
			if len(ids) > 0 {
				res.ShouldWakeFlush = true
			}
		}

		switch ev.HookEventName {
		case memoryagent.EventSessionStart:
			res.Captured = true

		case memoryagent.EventPreCompact, memoryagent.EventPostCompact:
			res.Captured = true

		case memoryagent.EventUserPrompt:
			if isSubagentInternal {
				if turn, _, ok := agentRouteTurn(state, host, sessionID, explicitTurnID); ok && turn != nil {
					if turn.PendingSubagents != nil {
						if p, exists := turn.PendingSubagents[ev.AgentID]; exists && p.Task == "" {
							p.Task = memoryagent.RedactAndTruncate(ev.Prompt, 200)
							turn.PendingSubagents[ev.AgentID] = p
						}
					}
				}
				res.SkippedReason = "subagent_prompt"
				return nil
			}
			// An explicit turn id already active in another memory keeps its old
			// binding; a completed turn is ignored.
			if explicitTurnID != "" {
				if existingSess, existingTurn, status := agentLookupTurn(state, host, sessionID, explicitTurnID); status == "active" {
					sess = existingSess
					_ = existingTurn
				} else if status == "completed" {
					res.SkippedReason = "duplicate_completed_turn"
					return nil
				}
			}
			prompt := memoryagent.RedactText(ev.Prompt)
			ats := ev.Attachments
			if strings.TrimSpace(prompt) == "" && len(ats) == 0 {
				state.SkippedEmptyCount++
				res.SkippedReason = "empty_user_input"
				return nil
			}
			turnID := explicitTurnID
			if turnID == "" {
				if len(sess.ActiveTurnOrder) > 0 {
					lastID := sess.ActiveTurnOrder[len(sess.ActiveTurnOrder)-1]
					if last := sess.ActiveTurns[lastID]; last != nil && !last.CandidateValid && !last.ExplicitInterrupted {
						fp := agentPromptFingerprint(lastID, prompt, ev.EventSeq, ats)
						if last.SeenEvents[fp] {
							res.Captured = last.mergeAttachments(ats)
							return nil
						}
					}
				}
				sess.CapturedTurnSeq++
				turnID = fmt.Sprintf("turn-%d", sess.CapturedTurnSeq)
				for sess.CompletedTurns[turnID] || sess.ActiveTurns[turnID] != nil {
					sess.CapturedTurnSeq++
					turnID = fmt.Sprintf("turn-%d", sess.CapturedTurnSeq)
				}
			}
			if _, active := sess.ActiveTurns[turnID]; !active {
				if explicitTurnID != "" && !sess.SeenTurns[turnID] {
					sess.CapturedTurnSeq++
				}
				if sealed, err := q.promoteOtherQualifiedTurnsLocked(state, sess, turnID, settings, now); err != nil {
					return err
				} else {
					drainSealed(sealed)
				}
			}
			sess.SeenTurns[turnID] = true
			turn := sess.ActiveTurns[turnID]
			if turn == nil {
				turn = &agentInFlightTurn{
					TurnID: turnID, ConversationAt: agentConversationAt(ev, now),
					LastActivityAt:   agentActivityStamp(ev, now),
					PendingSubagents: map[string]agentPendingSubagent{}, SeenEvents: map[string]bool{},
				}
				sess.ActiveTurns[turnID] = turn
				sess.ActiveTurnOrder = append(sess.ActiveTurnOrder, turnID)
			}
			fp := agentPromptFingerprint(turnID, prompt, ev.EventSeq, ats)
			if turn.SeenEvents[fp] {
				res.Captured = turn.mergeAttachments(ats)
				return nil
			}
			turn.SeenEvents[fp] = true
			if strings.TrimSpace(prompt) != "" {
				turn.UserInputs = append(turn.UserInputs, prompt)
			}
			turn.mergeAttachments(ats)
			turn.CandidateValid = false
			turn.Progress = nil
			turn.LastActivityAt = agentActivityStamp(ev, now)
			res.Captured = true

		case memoryagent.EventPreTool:
			if isSubagentInternal {
				if turn, _, ok := agentRouteTurn(state, host, sessionID, explicitTurnID); ok && turn != nil && turn.PendingSubagents != nil {
					if p, exists := turn.PendingSubagents[ev.AgentID]; exists && len(p.Evidence) < 8 {
						redacted := memoryagent.RedactValue(ev.ToolInput)
						inputJSON, _ := json.Marshal(redacted)
						evidence := memoryagent.RedactAndTruncate(ev.ToolName+" "+string(inputJSON), 180)
						if strings.TrimSpace(evidence) != "" {
							p.Evidence = append(p.Evidence, evidence)
							turn.PendingSubagents[ev.AgentID] = p
						}
					}
				}
				res.SkippedReason = "subagent_internal_tool"
				return nil
			}
			turn, targetSess, ok := agentRouteTurn(state, host, sessionID, explicitTurnID)
			if !ok || turn == nil {
				return nil
			}
			if targetSess != nil {
				targetSess.UpdatedAt = now.Format(time.RFC3339)
			}
			redacted := memoryagent.RedactValue(ev.ToolInput)
			toolInput, _ := redacted.(map[string]any)
			inputJSON, _ := json.Marshal(toolInput)
			fp := agentEventFingerprint("pre", turn.TurnID, ev.ToolUseID, ev.ToolName, string(inputJSON))
			if turn.SeenEvents[fp] {
				return nil
			}
			turn.SeenEvents[fp] = true
			turn.CandidateValid = false
			turn.LastActivityAt = agentActivityStamp(ev, now)
			pending := agentPendingTool{ToolUseID: ev.ToolUseID, ToolName: ev.ToolName, ToolInput: toolInput}
			turn.PendingTools = append(turn.PendingTools, pending)
			agentTakePendingTool(turn, ev.ToolUseID, ev.ToolName, host, agentExecutionSession(sess, targetSess))
			res.Captured = true

		case memoryagent.EventPostTool:
			if isSubagentInternal {
				if turn, _, ok := agentRouteTurn(state, host, sessionID, explicitTurnID); ok && turn != nil && turn.PendingSubagents != nil {
					if p, exists := turn.PendingSubagents[ev.AgentID]; exists && len(p.Evidence) < 8 {
						result, _ := json.Marshal(memoryagent.RedactValue(ev.ToolResponse))
						evidence := memoryagent.RedactAndTruncate(ev.ToolName+" result "+string(result), 180)
						if strings.TrimSpace(evidence) != "" {
							p.Evidence = append(p.Evidence, evidence)
							turn.PendingSubagents[ev.AgentID] = p
						}
					}
				}
				res.SkippedReason = "subagent_internal_tool"
				return nil
			}
			turn, targetSess, ok := agentRouteTurn(state, host, sessionID, explicitTurnID)
			if !ok || turn == nil {
				return nil
			}
			if targetSess != nil {
				targetSess.UpdatedAt = now.Format(time.RFC3339)
			}
			respJSON, _ := json.Marshal(ev.ToolResponse)
			fp := agentEventFingerprint("post", turn.TurnID, ev.ToolUseID, ev.ToolName, string(respJSON))
			if turn.SeenEvents[fp] {
				return nil
			}
			turn.SeenEvents[fp] = true
			turn.CandidateValid = false
			turn.LastActivityAt = agentActivityStamp(ev, now)
			result := agentPendingToolResult{
				ToolUseID: ev.ToolUseID, ToolName: ev.ToolName, ToolInput: ev.ToolInput,
				ToolResponse: ev.ToolResponse, IsError: ev.IsError,
			}
			if !agentTakePendingToolResult(turn, agentExecutionSession(sess, targetSess), host, result) {
				turn.PendingToolResults = append(turn.PendingToolResults, result)
			}
			res.Captured = true

		case memoryagent.EventSubagentStart:
			turn, targetSess, ok := agentRouteTurn(state, host, sessionID, explicitTurnID)
			if !ok || turn == nil {
				return nil
			}
			if targetSess != nil {
				targetSess.UpdatedAt = now.Format(time.RFC3339)
			}
			fp := agentEventFingerprint("substart", turn.TurnID, ev.AgentID, ev.AgentType)
			if turn.SeenEvents[fp] {
				return nil
			}
			turn.SeenEvents[fp] = true
			turn.CandidateValid = false
			turn.LastActivityAt = agentActivityStamp(ev, now)
			if turn.PendingSubagents == nil {
				turn.PendingSubagents = map[string]agentPendingSubagent{}
			}
			turn.PendingSubagents[ev.AgentID] = agentPendingSubagent{AgentID: ev.AgentID, AgentType: ev.AgentType}
			res.Captured = true

		case memoryagent.EventSubagentStop:
			turn, targetSess, ok := agentRouteTurn(state, host, sessionID, explicitTurnID)
			if !ok || turn == nil {
				return nil
			}
			if targetSess != nil {
				targetSess.UpdatedAt = now.Format(time.RFC3339)
			}
			summary := memoryagent.RedactAndTruncate(ev.LastAssistantMessage, 300)
			fp := agentEventFingerprint("substop", turn.TurnID, ev.AgentID, ev.AgentType, summary)
			if turn.SeenEvents[fp] {
				return nil
			}
			turn.SeenEvents[fp] = true
			turn.CandidateValid = false
			turn.LastActivityAt = agentActivityStamp(ev, now)
			agentType := ev.AgentType
			task := ""
			evidence := ""
			if turn.PendingSubagents != nil {
				if p, exists := turn.PendingSubagents[ev.AgentID]; exists {
					if agentType == "" {
						agentType = p.AgentType
					}
					task = p.Task
					evidence = strings.Join(p.Evidence, "\n")
					delete(turn.PendingSubagents, ev.AgentID)
				}
			}
			if agentType == "" {
				agentType = "subagent"
			}
			turn.RawExecution = append(turn.RawExecution, memoryagent.RedactExecutionItem(memoryagent.ExecutionItem{
				Type: "subagent", AgentType: agentType, Task: task, Status: "completed", Summary: summary, Output: evidence,
			}))
			res.Captured = true

		case memoryagent.EventStop:
			turn, targetSess, ok := agentRouteTurn(state, host, sessionID, explicitTurnID)
			if !ok || turn == nil {
				return nil
			}
			if targetSess != nil {
				targetSess.UpdatedAt = now.Format(time.RFC3339)
				sess = targetSess
			}
			reply := memoryagent.RedactText(ev.LastAssistantMessage)
			fp := agentEventFingerprint("stop", turn.TurnID, reply)
			if turn.SeenEvents[fp] {
				return nil
			}
			turn.SeenEvents[fp] = true
			if strings.TrimSpace(reply) != "" {
				turn.CandidateResponse = reply
				turn.CandidateValid = true
				if len(ev.Progress) > 0 {
					turn.Progress = turn.Progress[:0]
					for _, p := range ev.Progress {
						if redacted := memoryagent.RedactText(p); strings.TrimSpace(redacted) != "" {
							turn.Progress = append(turn.Progress, redacted)
						}
					}
				}
				turn.CandidateAt = now.Format(time.RFC3339)
				turn.LastActivityAt = agentActivityStamp(ev, now)
				sess.LastEnqueuedAt = now.Format(time.RFC3339)
				res.Captured = true
				if finalized, ok := agentFinalizeTurn(turn, sess); ok {
					thresholds := agentBatchThresholds(cfg)
					turnRunes := memoryagent.EstimateTurnRunes(finalized)
					curRunes := 0
					for _, ready := range sess.ReadyTurns {
						curRunes += memoryagent.EstimateTurnRunes(ready.Turn)
					}
					hit := len(sess.ReadyTurns)+1 >= thresholds.turns || curRunes+turnRunes >= thresholds.chars || turnRunes >= thresholds.chars
					if configMemoryChanged(cfg, sess.Host, sess.MemoryID) || hit {
						turn.Promoted = true
						sess.CompletedTurns[turn.TurnID] = true
						delete(sess.ActiveTurns, turn.TurnID)
						agentRemoveFromOrder(&sess.ActiveTurnOrder, turn.TurnID)
						sess.ReadyTurns = append(sess.ReadyTurns, agentReadyTurn{TurnID: turn.TurnID, Turn: finalized})
						trigger := "threshold"
						if configMemoryChanged(cfg, sess.Host, sess.MemoryID) {
							trigger = "target_switch"
						}
						sealed, err := q.sealAllReadyLocked(state, sess, settings, trigger, now)
						if err != nil {
							return err
						}
						drainSealed(sealed)
					}
				}
			}

		case memoryagent.EventInterrupt:
			turn, targetSess, ok := agentRouteTurn(state, host, sessionID, explicitTurnID)
			if !ok || turn == nil {
				return nil
			}
			fp := agentEventFingerprint("interrupt", turn.TurnID)
			if turn.SeenEvents[fp] {
				return nil
			}
			turn.SeenEvents[fp] = true
			turn.ExplicitInterrupted = true
			turn.CandidateValid = false
			turn.InterruptedAt = now.Format(time.RFC3339)
			turn.LastActivityAt = agentActivityStamp(ev, now)
			if targetSess != nil {
				sess = targetSess
				sess.UpdatedAt = now.Format(time.RFC3339)
			}
			if len(turn.RawExecution) > 0 {
				sess.LastEnqueuedAt = now.Format(time.RFC3339)
			}
			res.Captured = true

		case memoryagent.EventSessionEnd:
			for _, other := range state.Sessions {
				if other == nil || other.Host != host || other.SessionID != sessionID {
					continue
				}
				if cfg == nil || cfg.SessionEndFlushEnabled() {
					sealed, err := q.promoteAndSealSessionEndLocked(state, other, settings, now)
					if err != nil {
						return err
					}
					drainSealed(sealed)
				}
			}
			if cfg == nil || cfg.SessionEndFlushEnabled() {
				for key, other := range state.Sessions {
					if other == nil || other.Host != host || other.SessionID != sessionID {
						continue
					}
					state.DroppedIncompleteCount += len(other.ActiveTurns)
					delete(state.Sessions, key)
				}
			}
			res.Captured = true
		}

		// Hook latency metric.
		durMs := float64(time.Since(started).Microseconds()) / 1000.0
		state.Metrics.HookSamples++
		state.Metrics.HookTotalMs += durMs
		if durMs > state.Metrics.HookMaxMs {
			state.Metrics.HookMaxMs = durMs
		}
		return nil
	})
	return res, err
}

func agentActivityStamp(ev *memoryagent.Event, now time.Time) string {
	if ev != nil && strings.TrimSpace(ev.Timestamp) != "" {
		if _, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(ev.Timestamp)); err == nil {
			return strings.TrimSpace(ev.Timestamp)
		}
	}
	return now.Format(time.RFC3339)
}

func agentPromptFingerprint(turnID, prompt string, seq int, atts []memoryagent.Attachment) string {
	// A later delivery may enrich the same text with more attachments.
	if prompt == "" && seq == 0 {
		encoded, _ := json.Marshal(atts)
		return agentEventFingerprint("attachments", turnID, string(encoded))
	}
	return agentEventFingerprint("prompt", turnID, prompt, strconv.Itoa(seq))
}

func (turn *agentInFlightTurn) mergeAttachments(atts []memoryagent.Attachment) bool {
	before := len(turn.Attachments)
	for _, att := range atts {
		if !slices.Contains(turn.Attachments, att) {
			turn.Attachments = append(turn.Attachments, att)
		}
	}
	return len(turn.Attachments) != before
}

// agentLookupTurn searches all buffers for the same host+session and turn id.
func agentLookupTurn(state *agentQueueState, host, sessionID, turnID string) (*agentSessionBuffer, *agentInFlightTurn, string) {
	for _, sess := range state.Sessions {
		if sess == nil || sess.Host != host || sess.SessionID != sessionID {
			continue
		}
		if turn := sess.ActiveTurns[turnID]; turn != nil {
			return sess, turn, "active"
		}
		if sess.CompletedTurns[turnID] {
			return sess, nil, "completed"
		}
	}
	return nil, nil, ""
}

// agentRouteTurn resolves the unique buffer owning the event's turn. Explicit
// turn IDs never fall back to the current target memory.
func agentRouteTurn(state *agentQueueState, host, sessionID, turnID string) (*agentInFlightTurn, *agentSessionBuffer, bool) {
	if turnID != "" {
		sess, turn, status := agentLookupTurn(state, host, sessionID, turnID)
		if status == "active" {
			return turn, sess, true
		}
		return nil, nil, false
	}
	// Without a turn id the event is attributable only while this host+session
	// has a single memory buffer. Once a target switch leaves an old-memory
	// buffer beside the new one, a late/replayed old Stop or tool event is
	// indistinguishable from the new active turn and must not be written into
	// the new library. Explicit turn ids still route through agentLookupTurn.
	var foundTurn *agentInFlightTurn
	var foundSess *agentSessionBuffer
	buffers := 0
	count := 0
	for _, sess := range state.Sessions {
		if sess == nil || sess.Host != host || sess.SessionID != sessionID {
			continue
		}
		buffers++
		for _, id := range sess.ActiveTurnOrder {
			if turn := sess.ActiveTurns[id]; turn != nil {
				foundTurn = turn
				foundSess = sess
				count++
			}
		}
	}
	if buffers == 1 && count == 1 {
		return foundTurn, foundSess, true
	}
	return nil, nil, false
}

type agentThresholds struct {
	turns int
	chars int
}

func agentBatchThresholds(cfg *memoryagent.FileConfig) agentThresholds {
	t := agentThresholds{turns: memoryagent.DefaultFlushTurns, chars: memoryagent.DefaultFlushChars}
	if cfg != nil {
		if cfg.FlushTurns > 0 {
			t.turns = cfg.FlushTurns
		}
		if cfg.FlushChars > 0 {
			t.chars = cfg.FlushChars
		}
	}
	return t
}

func configMemoryChanged(cfg *memoryagent.FileConfig, host, memoryID string) bool {
	if cfg == nil {
		return false
	}
	target, ok := memoryTargetForHost(cfg, host)
	if !ok || strings.TrimSpace(target.MemoryID) == "" {
		return false
	}
	return target.MemoryID != memoryID
}

func memoryTargetForHost(cfg *memoryagent.FileConfig, host string) (memoryagent.HostTarget, bool) {
	canonical, err := memoryagent.NormalizeHost(host)
	if err != nil {
		return memoryagent.HostTarget{}, false
	}
	target, ok := cfg.Hosts[canonical]
	if ok && target.Mode == "" && strings.TrimSpace(target.MemoryID) != "" {
		target.Mode = memoryagent.ModeReadCapture
	}
	return target, ok
}

// promoteFinalizedActiveTurnsLocked moves completed or interrupted turns that
// already carry a valid outcome into ReadyTurns. Unfinished turns remain in
// ActiveTurns bound to their session's memory.
func promoteFinalizedActiveTurnsLocked(sess *agentSessionBuffer) {
	if sess == nil {
		return
	}
	for _, turnID := range append([]string(nil), sess.ActiveTurnOrder...) {
		turn := sess.ActiveTurns[turnID]
		if turn == nil {
			agentRemoveFromOrder(&sess.ActiveTurnOrder, turnID)
			continue
		}
		finalized, ok := agentFinalizeTurn(turn, sess)
		if !ok {
			continue
		}
		turn.Promoted = true
		sess.CompletedTurns[turnID] = true
		delete(sess.ActiveTurns, turnID)
		agentRemoveFromOrder(&sess.ActiveTurnOrder, turnID)
		sess.ReadyTurns = append(sess.ReadyTurns, agentReadyTurn{TurnID: turnID, Turn: finalized})
	}
}

func (q *agentQueueStore) promoteOtherQualifiedTurnsLocked(state *agentQueueState, sess *agentSessionBuffer, currentTurnID string, settings agentHookSettings, now time.Time) ([]string, error) {
	var sealed []string
	for _, turnID := range append([]string(nil), sess.ActiveTurnOrder...) {
		if turnID == currentTurnID {
			continue
		}
		turn := sess.ActiveTurns[turnID]
		if turn == nil {
			agentRemoveFromOrder(&sess.ActiveTurnOrder, turnID)
			continue
		}
		finalized, ok := agentFinalizeTurn(turn, sess)
		if !ok {
			continue
		}
		turn.Promoted = true
		sess.CompletedTurns[turnID] = true
		delete(sess.ActiveTurns, turnID)
		agentRemoveFromOrder(&sess.ActiveTurnOrder, turnID)
		sess.ReadyTurns = append(sess.ReadyTurns, agentReadyTurn{TurnID: turnID, Turn: finalized})
	}
	if len(sess.ReadyTurns) > 0 {
		thresholds := agentBatchThresholds(settings.Config)
		chars := 0
		for _, ready := range sess.ReadyTurns {
			chars += memoryagent.EstimateTurnRunes(ready.Turn)
		}
		trigger := ""
		if len(sess.ReadyTurns) >= thresholds.turns || chars >= thresholds.chars {
			trigger = "threshold"
		} else if configMemoryChanged(settings.Config, sess.Host, sess.MemoryID) {
			trigger = "target_switch"
		}
		if trigger != "" {
			ids, err := q.sealAllReadyLocked(state, sess, settings, trigger, now)
			if err != nil {
				return sealed, err
			}
			sealed = append(sealed, ids...)
		}
	}
	return sealed, nil
}

func (q *agentQueueStore) sealIdleSessionLocked(state *agentQueueState, sess *agentSessionBuffer, settings agentHookSettings, now time.Time, idleDur time.Duration) ([]string, error) {
	if sess == nil || len(sess.ReadyTurns) == 0 {
		if sess == nil || len(sess.ActiveTurns) == 0 {
			return nil, nil
		}
	}
	var anchor time.Time
	if at, ok := agentParseTime(sess.LastEnqueuedAt); ok && at.After(anchor) {
		anchor = at
	}
	if at, ok := agentParseTime(sess.UpdatedAt); ok && at.After(anchor) {
		anchor = at
	}
	for _, turn := range sess.ActiveTurns {
		if at := agentTurnAt(turn); at.After(anchor) {
			anchor = at
		}
	}
	if anchor.IsZero() {
		return nil, nil
	}
	if now.Sub(anchor) < idleDur {
		return nil, nil
	}
	for _, turnID := range append([]string(nil), sess.ActiveTurnOrder...) {
		turn := sess.ActiveTurns[turnID]
		if turn == nil {
			agentRemoveFromOrder(&sess.ActiveTurnOrder, turnID)
			continue
		}
		finalized, ok := agentFinalizeTurn(turn, sess)
		if !ok {
			continue
		}
		turn.Promoted = true
		sess.CompletedTurns[turnID] = true
		delete(sess.ActiveTurns, turnID)
		agentRemoveFromOrder(&sess.ActiveTurnOrder, turnID)
		sess.ReadyTurns = append(sess.ReadyTurns, agentReadyTurn{TurnID: turnID, Turn: finalized})
	}
	if len(sess.ReadyTurns) == 0 {
		return nil, nil
	}
	return q.sealAllReadyLocked(state, sess, settings, "idle", now)
}

// sealIdleBatchesLocked scans all buffers for idle-expired ready turns.
func (q *agentQueueStore) sealIdleBatchesLocked(state *agentQueueState, settings agentHookSettings, now time.Time) ([]string, error) {
	var all []string
	idleDur := time.Duration(memoryagent.DefaultFlushIdleMinutes) * time.Minute
	if settings.Config != nil && settings.Config.FlushIdleMinutes > 0 {
		idleDur = time.Duration(settings.Config.FlushIdleMinutes) * time.Minute
	}
	for _, sess := range state.Sessions {
		if sess == nil || sess.MemoryID == "" {
			continue
		}
		sessionSettings := settings
		if settings.Config != nil {
			if target, ok := memoryTargetForHost(settings.Config, sess.Host); ok {
				sessionSettings.Target = target
				if strings.TrimSpace(target.UserID) != "" {
					sessionSettings.UserID = target.UserID
				} else if strings.TrimSpace(settings.Config.Identity) != "" {
					sessionSettings.UserID = settings.Config.Identity
				}
			}
		}
		ids, err := q.sealIdleSessionLocked(state, sess, sessionSettings, now, idleDur)
		if err != nil {
			return all, err
		}
		all = append(all, ids...)
	}
	return all, nil
}

func (q *agentQueueStore) promoteAndSealSessionEndLocked(state *agentQueueState, sess *agentSessionBuffer, settings agentHookSettings, now time.Time) ([]string, error) {
	for _, turnID := range append([]string(nil), sess.ActiveTurnOrder...) {
		turn := sess.ActiveTurns[turnID]
		if turn == nil {
			continue
		}
		finalized, ok := agentFinalizeTurn(turn, sess)
		if !ok {
			continue
		}
		turn.Promoted = true
		sess.CompletedTurns[turnID] = true
		delete(sess.ActiveTurns, turnID)
		agentRemoveFromOrder(&sess.ActiveTurnOrder, turnID)
		sess.ReadyTurns = append(sess.ReadyTurns, agentReadyTurn{TurnID: turnID, Turn: finalized})
	}
	if len(sess.ReadyTurns) == 0 {
		return nil, nil
	}
	return q.sealAllReadyLocked(state, sess, settings, "session_end", now)
}

func (q *agentQueueStore) sealAllReadyLocked(state *agentQueueState, sess *agentSessionBuffer, settings agentHookSettings, trigger string, now time.Time) ([]string, error) {
	if sess == nil || len(sess.ReadyTurns) == 0 {
		return nil, nil
	}
	maxBytes := memoryagent.MaxCaptureRequest
	if settings.Config != nil && settings.Config.MaxRequestBytes > 0 && settings.Config.MaxRequestBytes < maxBytes {
		maxBytes = settings.Config.MaxRequestBytes
	}
	batches := make([][]agentReadyTurn, 0, len(sess.ReadyTurns))
	// First try one batch if it fits; otherwise split into turns that fit.
	all := append([]agentReadyTurn(nil), sess.ReadyTurns...)
	single := buildAgentBatchRequest(sess, settings, all)
	if singleBytes, _ := json.Marshal(single); len(singleBytes) <= maxBytes {
		batches = append(batches, all)
	} else {
		var current []agentReadyTurn
		for _, ready := range all {
			candidate := append(append([]agentReadyTurn(nil), current...), ready)
			encoded, _ := json.Marshal(buildAgentBatchRequest(sess, settings, candidate))
			if len(encoded) <= maxBytes {
				current = candidate
				continue
			}
			if len(current) > 0 {
				batches = append(batches, current)
				current = nil
			}
			singleTurn, _ := json.Marshal(buildAgentBatchRequest(sess, settings, []agentReadyTurn{ready}))
			if len(singleTurn) <= maxBytes {
				current = []agentReadyTurn{ready}
			} else {
				batches = append(batches, []agentReadyTurn{ready})
			}
		}
		if len(current) > 0 {
			batches = append(batches, current)
		}
	}
	var sealed []string
	for _, group := range batches {
		request := buildAgentBatchRequest(sess, settings, group)
		requestBytes, err := json.Marshal(request)
		if err != nil {
			return sealed, err
		}
		batchID, idemKey := agentBatchIdentity(sess, group)
		instanceID := strings.TrimSpace(sess.InstanceID)
		if instanceID == "" && settings.Config != nil {
			instanceID = strings.TrimSpace(settings.Config.LocalInstanceID)
		}
		principalID := strings.TrimSpace(sess.PrincipalID)
		if principalID == "" {
			principalID = settings.UserID
		}
		batch := &agentSealedBatch{
			BatchID: batchID, IdempotencyKey: idemKey,
			BaseURL: settings.BaseURL, InstanceID: instanceID, MemoryID: sess.MemoryID,
			PrincipalID: principalID, UserID: request.UserID,
			AgentID: sess.AgentID, SessionID: sess.SessionID, Host: sess.Host,
			State: agentBatchPending, SealTrigger: trigger,
			TurnCount: len(group), PayloadBytes: len(requestBytes),
			CreatedAt: now.Format(time.RFC3339), SealedAt: now.Format(time.RFC3339),
			Request: requestBytes,
		}
		if batch.BaseURL == "" && sess.BaseURL != "" {
			batch.BaseURL = sess.BaseURL
		}
		if len(requestBytes) > maxBytes {
			batch.State = agentBatchQuarantined
			batch.Reason = "request_exceeds_max_bytes"
			batch.LastError = memoryagent.RedactDiagnostic(fmt.Sprintf("captured batch is %d bytes; limit is %d", len(requestBytes), maxBytes))
		}
		if _, err := q.loadBatchLocked(batchID); err == nil {
			// Deterministic identity already exists; keep its frozen state and
			// metadata, only clearing the buffer copies.
		} else {
			if err := q.saveBatchLocked(batch); err != nil {
				return sealed, err
			}
		}
		sealed = append(sealed, batchID)
	}
	sess.ReadyTurns = nil
	sess.LastEnqueuedAt = now.Format(time.RFC3339)
	sess.UpdatedAt = now.Format(time.RFC3339)
	return sealed, nil
}

func buildAgentBatchRequest(sess *agentSessionBuffer, settings agentHookSettings, turns []agentReadyTurn) *memoryagent.CaptureRequest {
	messages := make([]memoryagent.Turn, 0, len(turns))
	for _, t := range turns {
		messages = append(messages, t.Turn)
	}
	userID := strings.TrimSpace(sess.PrincipalID)
	if userID == "" {
		userID = settings.UserID
	}
	if userID == "" {
		userID = settings.Target.UserID
	}
	_, idemKey := agentBatchIdentity(sess, turns)
	return &memoryagent.CaptureRequest{
		IdempotencyKey: idemKey,
		Host:           sess.Host,
		UserID:         userID,
		AgentID:        sess.AgentID,
		SessionID:      sess.SessionID,
		Messages:       messages,
	}
}

func agentBatchIdentity(sess *agentSessionBuffer, turns []agentReadyTurn) (string, string) {
	parts := []string{sess.Host, sess.MemoryID, sess.SessionID}
	for _, t := range turns {
		encoded, _ := json.Marshal(t.Turn)
		sum := sha256.Sum256(encoded)
		parts = append(parts, t.TurnID, hex.EncodeToString(sum[:8]))
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	hexSum := hex.EncodeToString(sum[:])
	batchID := "b-" + hexSum[:24]
	idemKey := "batch:" + hexSum[24:56]
	return batchID, idemKey
}

func agentBatchBytes(encoded []byte, maxBytes int) error {
	if maxBytes <= 0 {
		maxBytes = memoryagent.MaxCaptureRequest
	}
	if len(encoded) > maxBytes {
		return fmt.Errorf("batch is %d bytes; limit is %d", len(encoded), maxBytes)
	}
	return nil
}

func agentTruncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return memoryagent.TruncateRunes(s, n)
}

func agentIntFromString(s string) int {
	v, _ := strconv.Atoi(strings.TrimSpace(s))
	return v
}
